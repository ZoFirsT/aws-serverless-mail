package notify

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/webpush"
)

type fakeSQS struct {
	sent []*sqs.SendMessageInput
	err  error
}

func (f *fakeSQS) SendMessage(_ context.Context, in *sqs.SendMessageInput, _ ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	f.sent = append(f.sent, in)
	return &sqs.SendMessageOutput{}, f.err
}

type fakeStore struct {
	devices  []store.PushDevice
	settings store.NotificationSettings
	message  *store.Message
	err      error
	removed  []string
}

func (f *fakeStore) PushDevices(context.Context, string) ([]store.PushDevice, error) {
	return f.devices, f.err
}

func (f *fakeStore) RemovePushDevice(_ context.Context, _, id string) error {
	f.removed = append(f.removed, id)
	return nil
}

func (f *fakeStore) GetNotificationSettings(context.Context, string) (store.NotificationSettings, error) {
	return f.settings, nil
}

func (f *fakeStore) GetMessage(context.Context, string, string, int64) (*store.Message, error) {
	return f.message, nil
}

// fakePush answers by endpoint.
type fakePush struct {
	mu      sync.Mutex
	answers map[string]error
	sent    map[string]string
}

func (f *fakePush) Send(_ context.Context, to webpush.Subscription, message []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sent == nil {
		f.sent = map[string]string{}
	}
	f.sent[to.Endpoint] = string(message)
	return f.answers[to.Endpoint]
}

func newMail() *fakeStore {
	return &fakeStore{
		devices: []store.PushDevice{{ID: "phone", Endpoint: "phone"}, {ID: "laptop", Endpoint: "laptop"}},
		message: &store.Message{Subject: "Lunch <today>", From: []mailparse.Address{{Name: "Bob", Email: "bob@example.com"}}},
	}
}

var noon = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// handle runs the notifier on one event and says whether SQS tries it again.
func handle(t *testing.T, s Store, p Pusher, body string) bool {
	t.Helper()
	n := Notifier{Store: s, Push: p, Now: func() time.Time { return noon }, Log: slog.New(slog.DiscardHandler)}
	res, err := n.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{{MessageId: "m1", Body: body}}})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	return len(res.BatchItemFailures) > 0
}

const event = `{"userId":"u1","folder":"inbox","uid":7}`

func TestQueue_CarriesIDsOnly(t *testing.T) {
	client := &fakeSQS{}

	if err := (Queue{SQS: client, URL: "queue"}).Notify(context.Background(), "u1", routing.FolderInbox, 7); err != nil {
		t.Fatal(err)
	}

	if got := client.sent[0]; aws.ToString(got.QueueUrl) != "queue" || aws.ToString(got.MessageBody) != event {
		t.Errorf("sent %s to %s", aws.ToString(got.MessageBody), aws.ToString(got.QueueUrl))
	}
	if err := (Queue{SQS: &fakeSQS{err: errors.New("down")}}).Notify(context.Background(), "u1", routing.FolderInbox, 7); err == nil {
		t.Error("a queue that is down is no error")
	}
}

func TestHandle_TellsEveryDevice(t *testing.T) {
	s, p := newMail(), &fakePush{}

	if again := handle(t, s, p, event); again {
		t.Error("the event is tried again")
	}

	const want = `{"uid":7,"from":"Bob","subject":"Lunch <today>"}`
	if len(p.sent) != 2 || p.sent["phone"] != want || p.sent["laptop"] != want {
		t.Errorf("sent %v, want %s to both", p.sent, want)
	}
}

func TestHandle_SaysOnlyWhatTheUserAllows(t *testing.T) {
	hidden := newMail()
	hidden.settings.HideSubject = true
	nameless := newMail()
	nameless.message.From[0].Name = ""
	senderless := newMail()
	senderless.message.From = nil
	tricky := newMail()
	tricky.message.From[0].Name, tricky.message.Subject = "Bank\u202e\r\n", " a\tb\x00 \u2066c "
	long := newMail()
	long.message.Subject = strings.Repeat("ก", 5000)
	for name, tc := range map[string]struct {
		store *fakeStore
		check func(payload) bool
	}{
		"hidden":          {hidden, func(p payload) bool { return p == payload{UID: 7} }},
		"no name":         {nameless, func(p payload) bool { return p.From == "bob@example.com" }},
		"no sender":       {senderless, func(p payload) bool { return p.From == "" && p.Subject != "" }},
		"hidden controls": {tricky, func(p payload) bool { return p.From == "Bank" && p.Subject == "a b c" }},
		"a long subject":  {long, func(p payload) bool { return p.Subject == strings.Repeat("ก", maxSubjectChars) }},
	} {
		p := &fakePush{}
		handle(t, tc.store, p, event)
		var got payload
		if err := json.Unmarshal([]byte(p.sent["phone"]), &got); err != nil || !tc.check(got) {
			t.Errorf("%s: sent %s, %v", name, p.sent["phone"], err)
		}
	}
}

func TestHandle_StaysQuiet(t *testing.T) {
	for name, change := range map[string]func(*fakeStore){
		"no devices":      func(s *fakeStore) { s.devices = nil },
		"moved meanwhile": func(s *fakeStore) { s.message = nil },
		"read meanwhile":  func(s *fakeStore) { s.message.Flags = []string{`\Seen`} },
		"quiet hours":     func(s *fakeStore) { s.settings.Quiet = store.QuietHours{From: "11:00", To: "13:00", Zone: "UTC"} },
		"other senders":   func(s *fakeStore) { s.settings.OnlyFrom = []string{"boss@example.com"} },
	} {
		s, p := newMail(), &fakePush{}
		change(s)
		if again := handle(t, s, p, event); again || len(p.sent) != 0 {
			t.Errorf("%s: sent %v, again %v", name, p.sent, again)
		}
	}
}

func TestHandle_ForgetsADeviceThatIsGone(t *testing.T) {
	s := newMail()

	again := handle(t, s, &fakePush{answers: map[string]error{"phone": webpush.ErrGone}}, event)

	if again || !slices.Equal(s.removed, []string{"phone"}) {
		t.Errorf("removed %v, again %v", s.removed, again)
	}
}

// Another try would notify the devices that got it a second time.
func TestHandle_TriesAgainOnlyIfNoDeviceGotIt(t *testing.T) {
	down, refused := webpush.ErrUnavailable, webpush.ErrRefused
	for name, tc := range map[string]struct {
		phone, laptop error
		want          bool
	}{
		"both down":             {down, down, true},
		"one down":              {down, nil, false},
		"one down, one refuses": {down, refused, true},
		"both refuse":           {refused, refused, false},
	} {
		s := newMail()
		if again := handle(t, s, &fakePush{answers: map[string]error{"phone": tc.phone, "laptop": tc.laptop}}, event); again != tc.want || len(s.removed) != 0 {
			t.Errorf("%s: again = %v, want %v; removed %v", name, again, tc.want, s.removed)
		}
	}
}

func TestHandle_BadEventsAndErrors(t *testing.T) {
	if again := handle(t, newMail(), &fakePush{}, "not json"); again {
		t.Error("an event nobody can read is tried again")
	}
	broken := newMail()
	broken.err = errors.New("table down")
	if again := handle(t, broken, &fakePush{}, event); !again {
		t.Error("an event is lost when the table is down")
	}
}
