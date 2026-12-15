package outbound

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type senderFixture struct {
	sender    *Sender
	mailboxes *fakeMailboxes
	objects   *fakeObjects
	mailer    *fakeMailer
	logs      *bytes.Buffer
	job       Job
	raw       []byte
}

func newSender(t *testing.T, recipients ...string) senderFixture {
	t.Helper()
	raw, err := Build(sample(), "01OUT@company-a.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f := senderFixture{
		mailboxes: &fakeMailboxes{fakeDirectory: newDirectory()},
		objects:   &fakeObjects{blobs: map[string][]byte{OutboxPrefix + "01OUT": raw}},
		mailer:    &fakeMailer{},
		logs:      &bytes.Buffer{},
		raw:       raw,
		job: Job{
			ID: "01OUT", UserID: "u-hello", From: "hello@company-a.com", Recipients: recipients,
			SubmittedAt: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC),
		},
	}
	f.sender = &Sender{
		Mailboxes: f.mailboxes, Objects: f.objects, Mailer: f.mailer,
		Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}
	return f
}

func folders(list []store.Delivery) []string {
	out := make([]string, len(list))
	for i, d := range list {
		out[i] = d.UserID + "/" + string(d.Folder)
	}
	return out
}

func TestSend_DeliversLocallySendsTheRestThroughSESAndKeepsASentCopy(t *testing.T) {
	f := newSender(t, "alice@example.org", "carol@company-a.com", "secret@example.org")

	if err := f.sender.Send(context.Background(), f.job); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(f.mailer.calls) != 1 {
		t.Fatalf("SES calls = %d, want 1", len(f.mailer.calls))
	}
	call := f.mailer.calls[0]
	if call.from != "hello@company-a.com" || !reflect.DeepEqual(call.to, []string{"alice@example.org", "secret@example.org"}) || !bytes.Equal(call.raw, f.raw) {
		t.Errorf("SES got from %q, to %v", call.from, call.to)
	}
	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-carol/inbox", "u-hello/sent"}) {
		t.Errorf("deliveries = %v, want carol's inbox, then hello's Sent", got)
	}
	local, sent := f.mailboxes.delivered[0], f.mailboxes.delivered[1]
	if local.SESMessageID != "01OUT" || local.BlobKey != OutboxPrefix+"01OUT" || local.Seen || local.Message.Subject != "สวัสดี: plans" {
		t.Errorf("local copy = %+v", local)
	}
	if !sent.Seen || sent.Copy != "sent" || sent.Size != int64(len(f.raw)) || !sent.InternalDate.Equal(f.job.SubmittedAt) {
		t.Errorf("sent copy = %+v", sent)
	}
	if _, ok := f.objects.json["parsed/01OUT.json"]; !ok {
		t.Error("the parsed message was not saved for the readers")
	}
	if f.mailboxes.sent["01OUT"] != "ses-x" {
		t.Errorf("SES message not recorded: %v", f.mailboxes.sent)
	}
}

func TestSend_ExpandsALocalAliasAndSkipsSESWhenAllAreLocal(t *testing.T) {
	f := newSender(t, "sales@company-a.com")

	if err := f.sender.Send(context.Background(), f.job); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(f.mailer.calls) != 0 {
		t.Errorf("SES was called for local recipients only")
	}
	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-hello/inbox", "u-carol/inbox", "u-hello/sent"}) {
		t.Errorf("deliveries = %v", got)
	}
}

func TestSend_DoesNotSendTwiceOnARetry(t *testing.T) {
	f := newSender(t, "alice@example.org")
	f.mailboxes.sent = map[string]string{"01OUT": "ses-before"}

	if err := f.sender.Send(context.Background(), f.job); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(f.mailer.calls) != 0 {
		t.Error("SES got a message it had taken before")
	}
	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-hello/sent"}) {
		t.Errorf("deliveries = %v, want the Sent copy", got)
	}
}

func TestSend_ReportsUnknownAndFullLocalMailboxesWithoutFailing(t *testing.T) {
	f := newSender(t, "nobody@company-a.com", "carol@company-a.com", "boss@company-b.com")
	f.mailboxes.full = map[string]bool{"u-carol": true}

	if err := f.sender.Send(context.Background(), f.job); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(f.mailer.calls) != 0 {
		t.Error("mail for hosted domains went to SES")
	}
	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-hello/sent"}) {
		t.Errorf("deliveries = %v, want only the Sent copy", got)
	}
	logs := f.logs.String()
	if !strings.Contains(logs, `"undeliverable":2`) || !strings.Contains(logs, `"full":1`) {
		t.Errorf("logs = %s, want 2 undeliverable and 1 full", logs)
	}
	if strings.Contains(logs, "@") {
		t.Errorf("logs name an address: %s", logs)
	}
}

func TestSend_KeepsTheMessageSentWhenTheSendersMailboxIsFull(t *testing.T) {
	f := newSender(t, "alice@example.org")
	f.mailboxes.full = map[string]bool{"u-hello": true}

	if err := f.sender.Send(context.Background(), f.job); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(f.mailer.calls) != 1 || !strings.Contains(f.logs.String(), "no Sent copy") {
		t.Errorf("SES calls = %d, logs = %s", len(f.mailer.calls), f.logs)
	}
}

func TestSend_ReturnsFailuresSoTheQueueRetries(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*senderFixture)
	}{
		{"the raw message cannot be read", func(f *senderFixture) { f.objects.err = errors.New("s3 down") }},
		{"SES fails", func(f *senderFixture) { f.mailer.err = errors.New("throttled") }},
		{"a local delivery fails", func(f *senderFixture) { f.mailboxes.deliverErr = errors.New("table down") }},
		{"the directory fails", func(f *senderFixture) { f.mailboxes.err = errors.New("table down") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSender(t, "alice@example.org", "carol@company-a.com")
			tc.setup(&f)

			if err := f.sender.Send(context.Background(), f.job); err == nil {
				t.Error("Send = nil, want an error for SQS to retry")
			}
		})
	}
}

func TestSend_RefusesAJobThatCannotBeTrusted(t *testing.T) {
	for name, change := range map[string]func(*Job){
		"no id":            func(j *Job) { j.ID = "" },
		"an id with a key": func(j *Job) { j.ID = "../x" },
		"no user":          func(j *Job) { j.UserID = "" },
		"no recipients":    func(j *Job) { j.Recipients = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := newSender(t, "alice@example.org")
			change(&f.job)

			if err := f.sender.Send(context.Background(), f.job); !errors.Is(err, ErrInvalidJob) {
				t.Errorf("Send = %v, want ErrInvalidJob", err)
			}
		})
	}
}

var _ routing.Directory = (*fakeMailboxes)(nil)
