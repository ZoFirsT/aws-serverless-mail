package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const rawMessage = "From: Alice <alice@example.com>\r\nTo: bob@company-a.com\r\nSubject: Lunch?\r\n" +
	"Message-ID: <lunch-1@example.com>\r\n\r\nAre you free at noon?\r\n"

var receivedAt = time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)

// --- fakes ---

type fakeMailboxes struct {
	domains    map[string]*routing.Domain
	addresses  map[string]*routing.AddressEntry
	ingested   map[string]bool
	deliveries []store.Delivery
	deliverErr map[string]error
	lookupErr  error
	markErr    error
	claims     map[string]bool
	duplicate  map[string]bool
}

func newMailboxes() *fakeMailboxes {
	return &fakeMailboxes{
		domains: map[string]*routing.Domain{
			"company-a.com": {Name: "company-a.com", Status: routing.DomainActive, Type: routing.DomainPrimary},
		},
		addresses: map[string]*routing.AddressEntry{
			"bob@company-a.com":   {Email: "bob@company-a.com", Type: routing.AddressUser, UserID: "u-bob"},
			"carol@company-a.com": {Email: "carol@company-a.com", Type: routing.AddressUser, UserID: "u-carol"},
		},
		ingested:   map[string]bool{},
		deliverErr: map[string]error{},
		claims:     map[string]bool{},
	}
}

func (f *fakeMailboxes) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	return f.domains[name], f.lookupErr
}

func (f *fakeMailboxes) GetAddress(_ context.Context, email string) (*routing.AddressEntry, error) {
	return f.addresses[email], f.lookupErr
}

func (f *fakeMailboxes) WasIngested(_ context.Context, id string) (bool, error) {
	return f.ingested[id], nil
}

func (f *fakeMailboxes) MarkIngested(_ context.Context, id string) error {
	if f.markErr != nil {
		return f.markErr
	}
	f.ingested[id] = true
	return nil
}

func (f *fakeMailboxes) ClaimBounce(_ context.Context, id string) (bool, error) {
	if f.claims[id] {
		return false, nil
	}
	f.claims[id] = true
	return true, nil
}

func (f *fakeMailboxes) Deliver(_ context.Context, d store.Delivery) (store.Delivered, error) {
	if err := f.deliverErr[d.UserID]; err != nil {
		return store.Delivered{}, err
	}
	if f.duplicate[d.UserID] {
		return store.Delivered{Duplicate: true}, nil
	}
	f.deliveries = append(f.deliveries, d)
	return store.Delivered{UID: int64(len(f.deliveries))}, nil
}

type fakeObjects struct {
	objects  map[string][]byte
	json     map[string][]byte
	deleted  []string
	unrouted map[string]bool
	getErr   error
	reader   io.Reader // overrides the object body when set
}

func newObjects() *fakeObjects {
	return &fakeObjects{objects: map[string][]byte{"inbound/ses1": []byte(rawMessage)}, json: map[string][]byte{}, unrouted: map[string]bool{}}
}

func (f *fakeObjects) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	if f.getErr != nil {
		return nil, 0, f.getErr
	}
	data, ok := f.objects[key]
	if !ok {
		return nil, 0, errors.New("no such key")
	}
	if f.reader != nil {
		return io.NopCloser(f.reader), int64(len(data)), nil
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
}

func (f *fakeObjects) MarkUnrouted(_ context.Context, key string) error {
	f.unrouted[key] = true
	return nil
}

func (f *fakeObjects) ClearUnrouted(_ context.Context, key string) error {
	delete(f.unrouted, key)
	return nil
}

func (f *fakeObjects) PutJSON(_ context.Context, key string, v any) error {
	data, err := json.Marshal(v)
	f.json[key] = data
	return err
}

func (f *fakeObjects) Delete(_ context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	return nil
}

type fakeBouncer struct {
	bounces []Bounce
	err     error
}

func (f *fakeBouncer) Bounce(_ context.Context, b Bounce) error {
	f.bounces = append(f.bounces, b)
	return f.err
}

type fixture struct {
	mailboxes *fakeMailboxes
	objects   *fakeObjects
	bouncer   *fakeBouncer
	processor *Processor
}

func newFixture() fixture {
	f := fixture{mailboxes: newMailboxes(), objects: newObjects(), bouncer: &fakeBouncer{}}
	f.processor = &Processor{
		Mailboxes: f.mailboxes, Objects: f.objects, Bouncer: f.bouncer,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Bucket: "b", Prefix: "inbound/",
	}
	return f
}

func notification(recipients []string, spf, dmarc, spam, virus string) Notification {
	n := Notification{NotificationType: "Received"}
	n.Receipt.Timestamp = receivedAt
	n.Receipt.Recipients = recipients
	n.Receipt.SPFVerdict.Status, n.Receipt.DMARCVerdict.Status = spf, dmarc
	n.Receipt.SpamVerdict.Status, n.Receipt.VirusVerdict.Status = spam, virus
	n.Receipt.Action.Type, n.Receipt.Action.BucketName, n.Receipt.Action.ObjectKey = "S3", "b", "inbound/ses1"
	n.Mail.MessageID = "ses1"
	n.Mail.CommonHeaders.Subject = "Lunch?"
	return n
}

func clean(recipients ...string) Notification {
	return notification(recipients, "PASS", "PASS", "PASS", "PASS")
}

// --- notification parsing ---

const sesJSON = `{"notificationType":"Received",
 "receipt":{"timestamp":"2026-12-13T03:00:00.000Z","recipients":["bob@company-a.com"],
  "spamVerdict":{"status":"PASS"},"virusVerdict":{"status":"PASS"},"spfVerdict":{"status":"PASS"},
  "dkimVerdict":{"status":"PASS"},"dmarcVerdict":{"status":"GRAY"},
  "action":{"type":"S3","topicArn":"arn:aws:sns:ap-southeast-1:111122223333:t","bucketName":"b","objectKey":"inbound/ses1"}},
 "mail":{"timestamp":"2026-12-13T03:00:00.000Z","source":"alice@example.com","messageId":"ses1",
  "commonHeaders":{"from":["Alice <alice@example.com>"],"subject":"Lunch?"}}}`

func TestParseNotification_RawAndSNSWrapped(t *testing.T) {
	envelope, _ := json.Marshal(map[string]string{"Type": "Notification", "Message": sesJSON})
	for name, body := range map[string]string{"raw": sesJSON, "SNS envelope": string(envelope)} {
		t.Run(name, func(t *testing.T) {
			n, err := ParseNotification(body)

			if err != nil {
				t.Fatalf("ParseNotification() error: %v", err)
			}
			if n.Mail.MessageID != "ses1" || n.Receipt.Action.ObjectKey != "inbound/ses1" {
				t.Errorf("ids = %q, %q", n.Mail.MessageID, n.Receipt.Action.ObjectKey)
			}
			want := routing.Verdicts{SPF: "PASS", DKIM: "PASS", DMARC: "GRAY", Spam: "PASS", Virus: "PASS"}
			if got := n.Verdicts(); got != want {
				t.Errorf("Verdicts() = %+v, want %+v", got, want)
			}
			if !n.Receipt.Timestamp.Equal(receivedAt) || !reflect.DeepEqual(n.Receipt.Recipients, []string{"bob@company-a.com"}) {
				t.Errorf("receipt = %+v", n.Receipt)
			}
		})
	}
}

func TestParseNotification_RejectsUnusableNotifications(t *testing.T) {
	tests := map[string]string{
		"not JSON":                        "{",
		"not a receipt":                   strings.Replace(sesJSON, `"Received"`, `"Bounce"`, 1),
		"not an S3 action":                strings.Replace(sesJSON, `"type":"S3"`, `"type":"Lambda"`, 1),
		"missing object key":              strings.Replace(sesJSON, `"objectKey":"inbound/ses1"`, `"objectKey":""`, 1),
		"message ID with path characters": strings.Replace(sesJSON, `"messageId":"ses1"`, `"messageId":"..%2Fx"`, 1),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseNotification(body); !errors.Is(err, ErrInvalidNotification) {
				t.Errorf("ParseNotification() error = %v, want ErrInvalidNotification", err)
			}
		})
	}
}

// --- processing ---

func TestProcess_DeliversParsedMessageToEachMailbox(t *testing.T) {
	f := newFixture()

	err := f.processor.Process(context.Background(), clean("bob@company-a.com", "carol@company-a.com"))

	if err != nil {
		t.Fatalf("Process() error: %v", err)
	}
	if len(f.mailboxes.deliveries) != 2 {
		t.Fatalf("deliveries = %+v", f.mailboxes.deliveries)
	}
	d := f.mailboxes.deliveries[0]
	if d.UserID != "u-bob" || d.Folder != routing.FolderInbox || d.SESMessageID != "ses1" ||
		d.BlobKey != "inbound/ses1" || d.Size != int64(len(rawMessage)) || !d.InternalDate.Equal(receivedAt) {
		t.Errorf("delivery = %+v", d)
	}
	if d.Message == nil || d.Message.Subject != "Lunch?" || d.Message.Snippet != "Are you free at noon?" {
		t.Errorf("parsed message = %+v", d.Message)
	}
	if _, ok := f.objects.json["parsed/ses1.json"]; !ok {
		t.Error("parsed/ses-1.json was not written")
	}
	if !f.mailboxes.ingested["ses1"] || len(f.objects.deleted) != 0 || len(f.bouncer.bounces) != 0 {
		t.Errorf("ingested=%v deleted=%v bounces=%v", f.mailboxes.ingested, f.objects.deleted, f.bouncer.bounces)
	}
}

func TestProcess_SpamGoesToJunk(t *testing.T) {
	f := newFixture()

	err := f.processor.Process(context.Background(), notification([]string{"bob@company-a.com"}, "PASS", "PASS", "FAIL", "PASS"))

	if err != nil || len(f.mailboxes.deliveries) != 1 || f.mailboxes.deliveries[0].Folder != routing.FolderJunk {
		t.Errorf("err=%v deliveries=%+v; want one copy in Junk", err, f.mailboxes.deliveries)
	}
}

func TestProcess_SkipsMessagesAlreadyIngested(t *testing.T) {
	f := newFixture()
	f.mailboxes.ingested["ses1"] = true

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com")); err != nil {
		t.Fatalf("Process() error: %v", err)
	}
	if len(f.mailboxes.deliveries) != 0 {
		t.Errorf("delivered again: %+v", f.mailboxes.deliveries)
	}
}

func TestProcess_VirusDeletesTheRawMessage(t *testing.T) {
	f := newFixture()

	err := f.processor.Process(context.Background(), notification([]string{"bob@company-a.com"}, "PASS", "PASS", "PASS", "FAIL"))

	if err != nil {
		t.Fatalf("Process() error: %v", err)
	}
	if len(f.mailboxes.deliveries) != 0 || !reflect.DeepEqual(f.objects.deleted, []string{"inbound/ses1"}) {
		t.Errorf("deliveries=%v deleted=%v", f.mailboxes.deliveries, f.objects.deleted)
	}
	if !f.mailboxes.ingested["ses1"] {
		t.Error("virus message not marked ingested")
	}
}

// The alarm on mail that stops arriving counts these (#114).
func TestProcess_CountsAProbeAndKeepsNothingOfIt(t *testing.T) {
	f := newFixture()
	var logs strings.Builder
	f.processor.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	n := clean("mail-probe+20261219t0830@company-a.com")
	n.Mail.CommonHeaders.From = []string{"no-reply@company-a.com"}

	for range 2 {
		if err := f.processor.Process(context.Background(), n); err != nil {
			t.Fatalf("Process() error: %v", err)
		}
	}

	if got := strings.Count(logs.String(), `"ProbesReceived":1`); got != 1 {
		t.Errorf("counted %d times, want once: %s", got, logs.String())
	}
	if !reflect.DeepEqual(f.objects.deleted, []string{"inbound/ses1"}) || len(f.mailboxes.deliveries) != 0 || len(f.bouncer.bounces) != 0 {
		t.Errorf("deleted %v, delivered %v, bounced %v; want only the raw message deleted", f.objects.deleted, f.mailboxes.deliveries, f.bouncer.bounces)
	}
}

func TestProcess_AForgedProbeDoesNotCount(t *testing.T) {
	f := newFixture()
	var logs strings.Builder
	f.processor.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	n := notification([]string{"mail-probe+1@company-a.com"}, "PASS", "FAIL", "PASS", "PASS")
	n.Mail.CommonHeaders.From = []string{"no-reply@company-a.com"}

	if err := f.processor.Process(context.Background(), n); err != nil {
		t.Fatalf("Process() error: %v", err)
	}

	if strings.Contains(logs.String(), "ProbesReceived") {
		t.Errorf("a forged probe would hide an outage: %s", logs.String())
	}
}

func TestProcess_UnknownRecipientIsBouncedAndRawDeleted(t *testing.T) {
	f := newFixture()

	if err := f.processor.Process(context.Background(), clean("ghost@company-a.com")); err != nil {
		t.Fatalf("Process() error: %v", err)
	}

	want := []Bounce{{
		SESMessageID: "ses1", Sender: "MAILER-DAEMON@company-a.com",
		Recipients: []BouncedRecipient{{Email: "ghost@company-a.com", Reason: ReasonDoesNotExist}},
	}}
	if !reflect.DeepEqual(f.bouncer.bounces, want) {
		t.Errorf("bounces = %+v, want %+v", f.bouncer.bounces, want)
	}
	if len(f.objects.deleted) != 0 || !f.objects.unrouted["inbound/ses1"] {
		t.Errorf("deleted=%v unrouted=%v; mail for nobody is tagged for expiry, not deleted", f.objects.deleted, f.objects.unrouted)
	}
}

func TestProcess_ForgedSenderIsNotBounced(t *testing.T) {
	f := newFixture()

	err := f.processor.Process(context.Background(), notification([]string{"ghost@company-a.com"}, "FAIL", "PASS", "PASS", "PASS"))

	if err != nil || len(f.bouncer.bounces) != 0 {
		t.Errorf("err=%v bounces=%v; want no backscatter", err, f.bouncer.bounces)
	}
}

func TestProcess_DMARCFailureIsNotBounced(t *testing.T) {
	f := newFixture()

	err := f.processor.Process(context.Background(), notification([]string{"ghost@company-a.com"}, "PASS", "FAIL", "PASS", "PASS"))

	if err != nil || len(f.bouncer.bounces) != 0 {
		t.Errorf("err=%v bounces=%v; a spoofed sender must not get a bounce", err, f.bouncer.bounces)
	}
}

func TestProcess_FullMailboxIsBouncedOthersStillDelivered(t *testing.T) {
	f := newFixture()
	f.mailboxes.deliverErr["u-bob"] = store.ErrQuotaExceeded

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com", "carol@company-a.com")); err != nil {
		t.Fatalf("Process() error: %v", err)
	}

	if len(f.mailboxes.deliveries) != 1 || f.mailboxes.deliveries[0].UserID != "u-carol" {
		t.Errorf("deliveries = %+v", f.mailboxes.deliveries)
	}
	if len(f.bouncer.bounces) != 1 || f.bouncer.bounces[0].Recipients[0] != (BouncedRecipient{Email: "bob@company-a.com", Reason: ReasonExceededQuota}) {
		t.Errorf("bounces = %+v", f.bouncer.bounces)
	}
}

func TestProcess_UnreadableMessageIsStillDelivered(t *testing.T) {
	f := newFixture()
	f.objects.objects["inbound/ses1"] = []byte("garbage without a header separator \x00")

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com")); err != nil {
		t.Fatalf("Process() error: %v", err)
	}

	if len(f.mailboxes.deliveries) != 1 {
		t.Fatalf("deliveries = %+v; an unreadable message must not be dropped", f.mailboxes.deliveries)
	}
	msg := f.mailboxes.deliveries[0].Message
	if msg.Subject != "Lunch?" || len(msg.Warnings) == 0 {
		t.Errorf("fallback message = %+v, want the SES subject and a warning", msg)
	}
}

func TestProcess_TransientErrorsAreReturnedAndNotMarked(t *testing.T) {
	tests := map[string]func(*fixture){
		"directory": func(f *fixture) { f.mailboxes.lookupErr = errors.New("throttled") },
		"S3 read":   func(f *fixture) { f.objects.getErr = errors.New("timeout") },
		"delivery":  func(f *fixture) { f.mailboxes.deliverErr["u-bob"] = errors.New("conflict") },
	}
	for name, breakIt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			breakIt(&f)

			err := f.processor.Process(context.Background(), clean("bob@company-a.com"))

			if err == nil || f.mailboxes.ingested["ses1"] {
				t.Errorf("err=%v ingested=%v; want an error and no marker so SQS retries", err, f.mailboxes.ingested["ses1"])
			}
		})
	}
}

func TestProcess_BounceFailureDoesNotFailTheMessage(t *testing.T) {
	f := newFixture()
	f.bouncer.err = errors.New("message too old to bounce")

	err := f.processor.Process(context.Background(), clean("ghost@company-a.com"))

	if err != nil || !f.mailboxes.ingested["ses1"] {
		t.Errorf("err=%v ingested=%v; a failed bounce is logged, not retried", err, f.mailboxes.ingested["ses1"])
	}
}

func TestProcess_MissingUserStateIsRetriedThenDeadLettered(t *testing.T) {
	f := newFixture()
	f.mailboxes.deliverErr["u-bob"] = store.ErrNoSuchUser

	err := f.processor.Process(context.Background(), clean("bob@company-a.com"))

	if !errors.Is(err, store.ErrNoSuchUser) || f.mailboxes.ingested["ses1"] {
		t.Errorf("err=%v ingested=%v; want the error so it reaches the DLQ and alarm", err, f.mailboxes.ingested["ses1"])
	}
}

func TestProcess_RejectsObjectsOutsideTheMessage(t *testing.T) {
	tests := map[string]func(*Notification){
		"other message's key": func(n *Notification) { n.Receipt.Action.ObjectKey = "inbound/victim" },
		"parsed output key":   func(n *Notification) { n.Receipt.Action.ObjectKey = "parsed/ses1.json" },
		"other bucket":        func(n *Notification) { n.Receipt.Action.BucketName = "attacker" },
	}
	for name, forge := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			n := notification([]string{"bob@company-a.com"}, "PASS", "PASS", "PASS", "FAIL") // virus path deletes
			forge(&n)

			err := f.processor.Process(context.Background(), n)

			if !errors.Is(err, ErrInvalidNotification) || len(f.objects.deleted) != 0 || len(f.mailboxes.deliveries) != 0 {
				t.Errorf("err=%v deleted=%v deliveries=%d", err, f.objects.deleted, len(f.mailboxes.deliveries))
			}
		})
	}
}

func TestProcess_StreamErrorIsRetriedNotTreatedAsUnreadable(t *testing.T) {
	f := newFixture()
	f.objects.reader = io.MultiReader(strings.NewReader("From: a@example.com\r\n"), errReader{errors.New("connection reset")})

	err := f.processor.Process(context.Background(), clean("bob@company-a.com"))

	if err == nil || len(f.mailboxes.deliveries) != 0 {
		t.Errorf("err=%v deliveries=%+v; a dropped connection must be retried", err, f.mailboxes.deliveries)
	}
}

func TestProcess_RetryAfterMarkFailureBouncesOnlyOnce(t *testing.T) {
	f := newFixture()
	f.mailboxes.markErr = errors.New("throttled")
	n := clean("ghost@company-a.com")

	if err := f.processor.Process(context.Background(), n); err == nil {
		t.Fatal("first attempt should fail on MarkIngested")
	}
	f.mailboxes.markErr = nil
	if err := f.processor.Process(context.Background(), n); err != nil {
		t.Fatalf("retry: %v", err)
	}

	if len(f.bouncer.bounces) != 1 {
		t.Errorf("bounces sent = %d, want 1", len(f.bouncer.bounces))
	}
}

func TestProcess_BouncesPerDomainNamingTheAddressedRecipient(t *testing.T) {
	f := newFixture()
	f.mailboxes.domains["company-b.com"] = &routing.Domain{Name: "company-b.com", Status: routing.DomainActive, Type: routing.DomainPrimary}
	f.mailboxes.addresses["sales@company-a.com"] = &routing.AddressEntry{Email: "sales@company-a.com", Type: routing.AddressAlias, Targets: []string{"bob@company-a.com"}}
	f.mailboxes.deliverErr["u-bob"] = store.ErrQuotaExceeded

	err := f.processor.Process(context.Background(), clean("sales@company-a.com", "ghost@company-b.com"))

	if err != nil {
		t.Fatalf("Process() error: %v", err)
	}
	want := []Bounce{
		{SESMessageID: "ses1", Sender: "MAILER-DAEMON@company-b.com", Recipients: []BouncedRecipient{{Email: "ghost@company-b.com", Reason: ReasonDoesNotExist}}},
		{SESMessageID: "ses1", Sender: "MAILER-DAEMON@company-a.com", Recipients: []BouncedRecipient{{Email: "sales@company-a.com", Reason: ReasonExceededQuota}}},
	}
	if !reflect.DeepEqual(f.bouncer.bounces, want) {
		t.Errorf("bounces =\n %+v\nwant\n %+v", f.bouncer.bounces, want)
	}
}

func TestProcess_DeliveryClearsAnEarlierUnroutedTag(t *testing.T) {
	f := newFixture()
	f.objects.unrouted["inbound/ses1"] = true

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com")); err != nil {
		t.Fatalf("Process() error: %v", err)
	}
	if f.objects.unrouted["inbound/ses1"] {
		t.Error("delivered message is still tagged for expiry")
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// --- SQS handler ---

func TestHandler_ReportsOnlyFailedRecordsAndDropsInvalidOnes(t *testing.T) {
	f := newFixture()
	f.mailboxes.deliverErr["u-carol"] = errors.New("throttled")
	h := Handler{Processor: f.processor, Log: f.processor.Log}
	failing := strings.Replace(strings.Replace(sesJSON, `"bob@company-a.com"`, `"carol@company-a.com"`, 1), "ses1", "ses2", 2)
	event := events.SQSEvent{Records: []events.SQSMessage{
		{MessageId: "good", Body: sesJSON},
		{MessageId: "invalid", Body: "not json"},
		{MessageId: "failing", Body: failing},
	}}
	f.objects.objects["inbound/ses2"] = []byte(rawMessage)

	resp, err := h.Handle(context.Background(), event)

	if err != nil {
		t.Fatalf("Handle() error: %v", err)
	}
	want := []events.SQSBatchItemFailure{{ItemIdentifier: "failing"}}
	if !reflect.DeepEqual(resp.BatchItemFailures, want) {
		t.Errorf("BatchItemFailures = %+v, want %+v", resp.BatchItemFailures, want)
	}
	if len(f.mailboxes.deliveries) != 1 {
		t.Errorf("good record not delivered: %+v", f.mailboxes.deliveries)
	}
}

func TestHandler_NearTheDeadlineReturnsTheRestOfTheBatch(t *testing.T) {
	f := newFixture()
	h := Handler{Processor: f.processor}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	event := events.SQSEvent{Records: []events.SQSMessage{{MessageId: "a", Body: sesJSON}, {MessageId: "b", Body: sesJSON}}}

	resp, _ := h.Handle(ctx, event)

	if len(resp.BatchItemFailures) != 2 || len(f.mailboxes.deliveries) != 0 {
		t.Errorf("failures=%+v deliveries=%d; want both records returned unprocessed", resp.BatchItemFailures, len(f.mailboxes.deliveries))
	}
}

type panickingMailboxes struct{ *fakeMailboxes }

func (panickingMailboxes) WasIngested(context.Context, string) (bool, error) { panic("boom") }

func TestHandler_APanicFailsOnlyThatRecord(t *testing.T) {
	f := newFixture()
	f.processor.Mailboxes = panickingMailboxes{f.mailboxes}
	h := Handler{Processor: f.processor, Log: f.processor.Log}

	resp, err := h.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{{MessageId: "p", Body: sesJSON}}})

	if err != nil || len(resp.BatchItemFailures) != 1 {
		t.Errorf("err=%v failures=%+v", err, resp.BatchItemFailures)
	}
}

func TestFallbackMessage_UsesSESHeaders(t *testing.T) {
	n := clean("bob@company-a.com")
	n.Mail.CommonHeaders.From = []string{"Alice <alice@example.com>"}

	msg := fallbackMessage(n, errors.New("bad MIME"))

	want := []mailparse.Address{{Name: "Alice", Email: "alice@example.com"}}
	if !reflect.DeepEqual(msg.From, want) || msg.Subject != "Lunch?" || msg.Snippet == "" {
		t.Errorf("fallbackMessage() = %+v", msg)
	}
}

func TestProcess_CountsWhatItDidAsMetrics(t *testing.T) {
	f := newFixture()
	var logs strings.Builder
	f.processor.Log = slog.New(slog.NewJSONHandler(&logs, nil))

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com", "carol@company-a.com")); err != nil {
		t.Fatalf("Process: %v", err)
	}

	for _, want := range []string{`"_aws":`, `"Service":"Ingest"`, `"MessagesStored":1`, `"MailboxDeliveries":2`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs have no %s: %s", want, logs.String())
		}
	}
}

func TestProcess_CountsAMessageOnlyOnceItIsDone(t *testing.T) {
	f := newFixture()
	var logs strings.Builder
	f.processor.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	f.mailboxes.markErr = errors.New("table down")

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com")); err == nil {
		t.Fatal("Process succeeded, want the mark error")
	}

	if strings.Contains(logs.String(), `"_aws":`) {
		t.Errorf("counted a message that will be retried: %s", logs.String())
	}
}
