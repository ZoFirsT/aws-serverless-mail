package outbound

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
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
	lastTry   bool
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

// send stores the fixture's envelope, as the submitter would, and sends it.
func (f *senderFixture) send() error {
	envelope, _ := json.Marshal(f.job)
	f.objects.blobs[envelopeKey(f.job.ID)] = envelope
	return f.sender.Send(context.Background(), f.job.ID, f.lastTry)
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

	if err := f.send(); err != nil {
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
	want := []store.SentRecord{{
		ID: "01OUT", SESMessageID: "ses-x", UserID: "u-hello", Domain: "company-a.com",
		Recipients: []string{"alice@example.org", "secret@example.org"},
	}}
	if !reflect.DeepEqual(f.mailboxes.records, want) {
		t.Errorf("SES message recorded as %+v, want %+v", f.mailboxes.records, want)
	}
	if call.id != "01OUT" {
		t.Errorf("SES call for %q, want the outbound ID", call.id)
	}
}

func TestSend_ExpandsALocalAliasAndSkipsSESWhenAllAreLocal(t *testing.T) {
	f := newSender(t, "sales@company-a.com")

	if err := f.send(); err != nil {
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

	if err := f.send(); err != nil {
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

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(f.mailer.calls) != 0 {
		t.Error("mail for hosted domains went to SES")
	}
	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-hello/sent", "u-hello/inbox"}) {
		t.Fatalf("deliveries = %v, want the Sent copy, then a report in the sender's Inbox", got)
	}
	report := f.mailboxes.delivered[1]
	if report.SESMessageID != "dsn-01OUT"+senderReportSuffix || report.BlobKey != DSNPrefix+"dsn-01OUT"+senderReportSuffix || f.objects.blobs[report.BlobKey] == nil {
		t.Errorf("report = %+v", report)
	}
	for _, want := range []string{"nobody@company-a.com", "carol@company-a.com", "boss@company-b.com", "5.2.2"} {
		if !strings.Contains(report.Message.Text, want) {
			t.Errorf("report text has no %q:\n%s", want, report.Message.Text)
		}
	}
	if len(report.Message.InReplyTo) != 1 || report.Message.InReplyTo[0] != "01OUT@company-a.com" {
		t.Errorf("report In-Reply-To = %v, want the message", report.Message.InReplyTo)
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

	if err := f.send(); err != nil {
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

			if err := f.send(); err == nil {
				t.Error("Send = nil, want an error for SQS to retry")
			}
		})
	}
}

func TestSend_RefusesAJobThatCannotBeTrusted(t *testing.T) {
	for name, change := range map[string]func(*senderFixture){
		"no user":                func(f *senderFixture) { f.job.UserID = "" },
		"no recipients":          func(f *senderFixture) { f.job.Recipients = nil },
		"an uppercase recipient": func(f *senderFixture) { f.job.Recipients = []string{"Alice@example.org"} },
		"a bad recipient":        func(f *senderFixture) { f.job.Recipients = []string{"alice@[1.2.3.4]"} },
		"a From not in the message": func(f *senderFixture) {
			f.job.From = "sales@company-a.com"
		},
		"another user's address": func(f *senderFixture) { f.job.UserID = "u-carol" },
		"a user suspended since": func(f *senderFixture) {
			f.mailboxes.addresses["hello@company-a.com"].Suspended = true
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSender(t, "alice@example.org")
			change(&f)

			if err := f.send(); !errors.Is(err, ErrInvalidJob) {
				t.Errorf("Send = %v, want ErrInvalidJob", err)
			}
			if len(f.mailer.calls) != 0 || len(f.mailboxes.delivered) != 0 {
				t.Error("an untrusted job was sent or delivered")
			}
		})
	}
}

func TestSend_RefusesABadIDOrAnEnvelopeForAnotherMessage(t *testing.T) {
	f := newSender(t, "alice@example.org")
	if err := f.sender.Send(context.Background(), "../x", false); !errors.Is(err, ErrInvalidJob) {
		t.Errorf("Send(bad id) = %v, want ErrInvalidJob", err)
	}
	other, _ := json.Marshal(Job{ID: "02OUT"})
	f.objects.blobs[envelopeKey("01OUT")] = other
	if err := f.sender.Send(context.Background(), "01OUT", false); !errors.Is(err, ErrInvalidJob) {
		t.Errorf("Send(envelope for another id) = %v, want ErrInvalidJob", err)
	}
	f.objects.blobs[envelopeKey("01OUT")] = []byte("not json")
	if err := f.sender.Send(context.Background(), "01OUT", false); !errors.Is(err, ErrInvalidJob) {
		t.Errorf("Send(junk envelope) = %v, want ErrInvalidJob", err)
	}
}

func TestSend_KeepsTheSentCopyAndReportsWhenSESRefusesForGood(t *testing.T) {
	f := newSender(t, "alice@example.org")
	f.mailer.err = fmt.Errorf("%w: MessageRejected", ErrRejected)

	if err := f.send(); err != nil {
		t.Fatalf("Send = %v, want no retry for a permanent refusal", err)
	}
	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-hello/sent", "u-hello/inbox"}) {
		t.Fatalf("deliveries = %v, want the Sent copy, then a report: SES sends no event for a refusal", got)
	}
	report := f.mailboxes.delivered[1].Message.Text
	for _, want := range []string{"alice@example.org", "5.7.1", "MessageRejected"} {
		if !strings.Contains(report, want) {
			t.Errorf("report text has no %q:\n%s", want, report)
		}
	}
	if !strings.Contains(f.logs.String(), `"sesError":"MessageRejected"`) {
		t.Errorf("logs = %s", f.logs)
	}
}

// The user was told "sent" when the message was queued: they must learn that
// it never left, and keep the text.
func TestSend_TellsTheSenderWhenTheDomainMayNoLongerSend(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*routing.Domain)
		want   string
	}{
		"sending paused since":   {func(d *routing.Domain) { d.SendingPaused = true }, "sending is paused"},
		"domain suspended since": {func(d *routing.Domain) { d.Status = routing.DomainSuspended }, "not active"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSender(t, "alice@example.org", "carol@company-a.com")
			tc.change(f.mailboxes.domains["company-a.com"])

			if err := f.send(); !errors.Is(err, ErrInvalidJob) {
				t.Fatalf("Send = %v, want ErrInvalidJob: a retry cannot help", err)
			}
			if got := folders(f.mailboxes.delivered); len(f.mailer.calls) != 0 || !reflect.DeepEqual(got, []string{"u-hello/sent", "u-hello/inbox"}) {
				t.Fatalf("SES calls %d, deliveries %v; want nothing sent, the copy kept and a report", len(f.mailer.calls), got)
			}
			report := f.mailboxes.delivered[1].Message.Text
			for _, want := range []string{"alice@example.org", "carol@company-a.com", "5.7.1", tc.want} {
				if !strings.Contains(report, want) {
					t.Errorf("report has no %q:\n%s", want, report)
				}
			}
		})
	}
}

// An earlier try reached SES, then failed on the Sent copy; the domain was
// paused before this one.
func TestSend_DoesNotReportARefusalOfAMessageSESAlreadyHas(t *testing.T) {
	f := newSender(t, "alice@example.org")
	f.mailboxes.deliverErr = errors.New("table down")
	if err := f.send(); err == nil || len(f.mailer.calls) != 1 {
		t.Fatalf("first try = %v with %d SES calls, want it sent and then failed", err, len(f.mailer.calls))
	}
	f.mailboxes.deliverErr = nil
	f.mailboxes.domains["company-a.com"].SendingPaused = true

	if err := f.send(); !errors.Is(err, ErrInvalidJob) {
		t.Fatalf("second try = %v, want ErrInvalidJob", err)
	}

	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-hello/sent"}) || len(f.mailer.calls) != 1 {
		t.Errorf("deliveries = %v, SES calls %d; want only the Sent copy", got, len(f.mailer.calls))
	}
}

func TestSend_ReportsNothingForARefusedAutomaticMessage(t *testing.T) {
	f := newSender(t, "alice@example.org")
	reply := Message{From: sample().From, To: []mail.Address{{Address: "alice@example.org"}}, Subject: "Automatic reply", Text: "Away.", AutoReply: true}
	raw, err := Build(reply, "01OUT@company-a.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.objects.blobs[OutboxPrefix+"01OUT"] = raw
	f.job.Auto = true
	f.mailboxes.domains["company-a.com"].SendingPaused = true

	if err := f.send(); !errors.Is(err, ErrInvalidJob) || len(f.mailboxes.delivered) != 0 {
		t.Errorf("Send = %v, deliveries %v; want it dropped quietly", err, folders(f.mailboxes.delivered))
	}
}

func TestSend_RetriesWhenTheReportOfARefusalCannotBeStored(t *testing.T) {
	f := newSender(t, "alice@example.org")
	f.mailboxes.domains["company-a.com"].SendingPaused = true
	f.mailboxes.deliverErr = errors.New("table down")

	if err := f.send(); err == nil || errors.Is(err, ErrInvalidJob) {
		t.Errorf("Send = %v, want an error the queue retries", err)
	}
}

// After the last try the message would go to the dead-letter queue, and its
// sender would never know.
func TestSend_TellsTheSenderWhenSESStillFailsOnTheLastTry(t *testing.T) {
	f := newSender(t, "alice@example.org", "carol@company-a.com")
	f.mailer.err = fmt.Errorf("%w: TooManyRequestsException", errNotAccepted)
	f.lastTry = true

	if err := f.send(); err != nil {
		t.Fatalf("Send = %v, want the job finished", err)
	}
	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-carol/inbox", "u-hello/sent", "u-hello/inbox"}) {
		t.Fatalf("deliveries = %v, want the local copy, the Sent copy and a report", got)
	}
	report := f.mailboxes.delivered[2].Message.Text
	if !strings.Contains(report, "alice@example.org") || !strings.Contains(report, "4.4.7") || strings.Contains(report, "carol@company-a.com") {
		t.Errorf("report = %s; want only the recipient SES did not take", report)
	}
	for _, want := range []string{`"GaveUp":1`, "TooManyRequestsException"} {
		if !strings.Contains(f.logs.String(), want) {
			t.Errorf("logs have no %s: %s", want, f.logs)
		}
	}
}

// Not knowing whether SES has the message, the sender must not say it failed.
func TestSend_LeavesAnyOtherFailureOfTheLastTryToTheOperators(t *testing.T) {
	for name, change := range map[string]func(*senderFixture){
		"the table is down":  func(f *senderFixture) { f.mailboxes.deliverErr = errors.New("table down") },
		"SES did not answer": func(f *senderFixture) { f.mailer.err = sesError(errors.New("connection reset")) },
	} {
		f := newSender(t, "alice@example.org")
		change(&f)
		f.lastTry = true

		if err := f.send(); err == nil {
			t.Errorf("%s: Send = nil, want an error that moves the job to the dead-letter queue", name)
		}
	}
}

func TestSend_ARetryDeliversTheReportOnce(t *testing.T) {
	f := newSender(t, "nobody@company-a.com")

	for range 2 {
		if err := f.send(); err != nil {
			t.Fatalf("Send: %v", err)
		}
	}

	var reports int
	for _, d := range f.mailboxes.delivered {
		if d.SESMessageID == "dsn-01OUT"+senderReportSuffix {
			reports++
		}
	}
	if reports != 2 || len(f.objects.blobs) == 0 {
		t.Errorf("report deliveries = %d, want the same report ID each time, which the store keeps once", reports)
	}
}

func TestSend_AFullSendersMailboxLosesOnlyTheReport(t *testing.T) {
	f := newSender(t, "nobody@company-a.com")
	f.mailboxes.full = map[string]bool{"u-hello": true}

	if err := f.send(); err != nil {
		t.Fatalf("Send = %v, want nil: the message went out", err)
	}
	if !strings.Contains(f.logs.String(), "no delivery report") {
		t.Errorf("logs = %s, want the lost report logged", f.logs)
	}
}

func TestSend_ARecordTheStoreRefusesDoesNotSendTwice(t *testing.T) {
	f := newSender(t, "alice@example.org")
	f.mailboxes.markErr = store.ErrInvalidKey

	if err := f.send(); err != nil {
		t.Fatalf("Send = %v, want nil: SES has the message, a retry would send it again", err)
	}
	if !strings.Contains(f.logs.String(), "SES message not recorded") {
		t.Errorf("logs = %s, want the lost record logged", f.logs)
	}
}

func TestSend_RetriesTheSentMarkerRatherThanSendingTwice(t *testing.T) {
	f := newSender(t, "alice@example.org")
	f.mailboxes.markFails = 2

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(f.mailer.calls) != 1 || f.mailboxes.sent["01OUT"] == "" {
		t.Errorf("SES calls = %d, marker %v", len(f.mailer.calls), f.mailboxes.sent)
	}
}

func TestSend_CountsAMailboxDeletedMeanwhileAsUndeliverable(t *testing.T) {
	f := newSender(t, "carol@company-a.com", "alice@example.org")
	f.mailboxes.gone = map[string]bool{"u-carol": true}

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(f.mailer.calls) != 1 || !strings.Contains(f.logs.String(), `"undeliverable":1`) {
		t.Errorf("SES calls = %d, logs = %s", len(f.mailer.calls), f.logs)
	}
}

func TestSend_RefusesAMessageOverTheSizeLimit(t *testing.T) {
	f := newSender(t, "alice@example.org")
	f.objects.blobs[OutboxPrefix+"01OUT"] = bytes.Repeat([]byte("x"), maxRawBytes+1)

	if err := f.send(); !errors.Is(err, ErrInvalidJob) {
		t.Errorf("Send = %v, want ErrInvalidJob", err)
	}
}

var _ routing.Directory = (*fakeMailboxes)(nil)

func TestSend_CountsWhatItSentAsMetrics(t *testing.T) {
	f := newSender(t, "alice@example.org", "carol@company-a.com")

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}

	for _, want := range []string{`"Service":"Sender"`, `"MessagesSent":1`, `"LocalCopies":1`} {
		if !strings.Contains(f.logs.String(), want) {
			t.Errorf("logs have no %s: %s", want, f.logs.String())
		}
	}
}

func TestSend_AnAutomaticReplyKeepsNoSentCopyAndGetsNoReport(t *testing.T) {
	f := newSender(t, "alice@example.org")
	reply := Message{From: sample().From, To: []mail.Address{{Address: "alice@example.org"}}, Subject: "Automatic reply", Text: "Away.", AutoReply: true}
	raw, err := Build(reply, "01OUT@company-a.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.objects.blobs[OutboxPrefix+"01OUT"] = raw
	f.job.Auto = true

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(f.mailer.calls) != 1 || len(f.mailboxes.delivered) != 0 {
		t.Errorf("SES calls %d, deliveries %v; want the reply sent and nothing stored", len(f.mailer.calls), folders(f.mailboxes.delivered))
	}
}

func TestSend_RefusesAnAutoJobThatIsNotAnAutomaticReply(t *testing.T) {
	// The sample message has no Auto-Submitted header.
	f := newSender(t, "alice@example.org")
	f.job.Auto = true
	if err := f.send(); !errors.Is(err, ErrInvalidJob) || len(f.mailer.calls) != 0 {
		t.Errorf("a plain message as an Auto job: err %v, SES calls %d", err, len(f.mailer.calls))
	}

	two := newSender(t, "alice@example.org", "carol@example.org")
	reply := Message{From: sample().From, To: []mail.Address{{Address: "alice@example.org"}, {Address: "carol@example.org"}}, Subject: "x", Text: "x", AutoReply: true}
	raw, _ := Build(reply, "01OUT@company-a.com", time.Now())
	two.objects.blobs[OutboxPrefix+"01OUT"] = raw
	two.job.Auto = true
	if err := two.send(); !errors.Is(err, ErrInvalidJob) {
		t.Errorf("an Auto job to two recipients: err %v", err)
	}
}

type fakeForwardings map[string]store.Forwarding

func (f fakeForwardings) GetForwarding(_ context.Context, userID string) (store.Forwarding, error) {
	return f[userID], nil
}

func forwardSender(t *testing.T, to string, fwd store.Forwarding) senderFixture {
	t.Helper()
	f := newSender(t, to)
	f.sender.Forwardings = fakeForwardings{"u-hello": fwd}
	f.job.Forward = true
	return f
}

func TestSend_AForwardGoesOnlyToTheUsersVerifiedAddressAndKeepsNoCopy(t *testing.T) {
	f := forwardSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Verified: true})

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(f.mailer.calls) != 1 || f.mailer.calls[0].to[0] != "me@elsewhere.org" || len(f.mailboxes.delivered) != 0 {
		t.Errorf("SES calls %v, deliveries %v; want the copy sent and nothing stored", f.mailer.calls, folders(f.mailboxes.delivered))
	}
}

func TestSend_RefusesAForwardToAnyOtherAddress(t *testing.T) {
	for name, f := range map[string]senderFixture{
		"not the address":   forwardSender(t, "victim@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Verified: true}),
		"not verified":      forwardSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Pending: true}),
		"forwarding is off": forwardSender(t, "me@elsewhere.org", store.Forwarding{}),
	} {
		if err := f.send(); !errors.Is(err, ErrInvalidJob) || len(f.mailer.calls) != 0 {
			t.Errorf("%s: err %v, SES calls %d", name, err, len(f.mailer.calls))
		}
	}
	two := forwardSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Verified: true})
	two.job.Recipients = []string{"me@elsewhere.org", "x@elsewhere.org"}
	if err := two.send(); !errors.Is(err, ErrInvalidJob) {
		t.Errorf("a forward to two: err %v", err)
	}
	hosted := forwardSender(t, "carol@company-a.com", store.Forwarding{Address: "carol@company-a.com", Verified: true})
	if err := hosted.send(); !errors.Is(err, ErrInvalidJob) {
		t.Errorf("a forward to a hosted domain: err %v", err)
	}
	none := forwardSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Verified: true})
	none.sender.Forwardings = nil
	if err := none.send(); !errors.Is(err, ErrInvalidJob) {
		t.Errorf("a sender that cannot check forwarding: err %v", err)
	}
}

func TestBuild_MarksAGeneratedMessage(t *testing.T) {
	m := Message{From: sample().From, To: []mail.Address{{Address: "me@elsewhere.org"}}, Subject: "Confirm", Text: "123456", AutoGenerated: true}

	raw, err := Build(m, "g1@company-a.com", time.Now())

	if err != nil || !strings.Contains(string(raw), "Auto-Submitted: auto-generated\r\n") {
		t.Errorf("Build = %v:\n%s", err, raw)
	}
}

func confirmSender(t *testing.T, to string, fwd store.Forwarding, generated bool) senderFixture {
	t.Helper()
	f := newSender(t, to)
	m := Message{From: sample().From, To: []mail.Address{{Address: to}}, Subject: "Confirm", Text: "12345678", AutoGenerated: generated}
	raw, err := Build(m, "01OUT@company-a.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.objects.blobs[OutboxPrefix+"01OUT"] = raw
	f.sender.Forwardings = fakeForwardings{"u-hello": fwd}
	f.job.Confirm = true
	return f
}

func TestSend_AConfirmationCodeGoesOnlyToTheAddressWaitingForIt(t *testing.T) {
	ok := confirmSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Pending: true}, true)
	if err := ok.send(); err != nil || len(ok.mailer.calls) != 1 || len(ok.mailboxes.delivered) != 0 {
		t.Fatalf("the code: err %v, SES calls %d, deliveries %d", err, len(ok.mailer.calls), len(ok.mailboxes.delivered))
	}
	for name, f := range map[string]senderFixture{
		"another address": confirmSender(t, "victim@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Pending: true}, true),
		"nothing pending": confirmSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Verified: true}, true),
		"not marked":      confirmSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Pending: true}, false),
	} {
		if err := f.send(); !errors.Is(err, ErrInvalidJob) || len(f.mailer.calls) != 0 {
			t.Errorf("%s: err %v, SES calls %d", name, err, len(f.mailer.calls))
		}
	}
}

// fakeArrivals records what the sender offered for automatic replies and
// forwarding (#23).
type fakeArrivals struct {
	offered []routing.Arrival
	err     error
}

func (f *fakeArrivals) Offer(_ context.Context, a routing.Arrival, _ *slog.Logger) error {
	f.offered = append(f.offered, a)
	return f.err
}

func TestSend_OffersEachNewLocalInboxDeliveryLikeMailFromOutside(t *testing.T) {
	f := newSender(t, "carol@company-a.com", "alice@example.org")
	arrivals := &fakeArrivals{}
	f.sender.Arrivals = arrivals

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}

	// Only carol's Inbox copy: not the remote recipient, not hello's Sent copy.
	if len(arrivals.offered) != 1 {
		t.Fatalf("offered %d arrivals, want carol's only: %+v", len(arrivals.offered), arrivals.offered)
	}
	a := arrivals.offered[0]
	wantTarget := routing.Target{UserID: "u-carol", Email: "carol@company-a.com", Folder: routing.FolderInbox, Recipient: "carol@company-a.com"}
	if a.Target != wantTarget || a.ReturnPath != "hello@company-a.com" || a.Verdicts != clean ||
		a.RawKey != OutboxPrefix+"01OUT" || a.MessageID != "01OUT" || a.Message == nil || a.Message.Subject != "สวัสดี: plans" {
		t.Errorf("arrival = %+v, want carol's Inbox, from hello, clean verdicts, the outbox copy and the outbound ID", a)
	}
}

func TestSend_OffersEachMailboxAnAliasReaches(t *testing.T) {
	f := newSender(t, "sales@company-a.com")
	arrivals := &fakeArrivals{}
	f.sender.Arrivals = arrivals

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}

	var users []string
	for _, a := range arrivals.offered {
		users = append(users, a.Target.UserID)
		if a.Target.Recipient != "sales@company-a.com" {
			t.Errorf("arrival for %s came to %q, want the alias", a.Target.UserID, a.Target.Recipient)
		}
	}
	if !reflect.DeepEqual(users, []string{"u-hello", "u-carol"}) {
		t.Errorf("offered to %v, want both mailboxes behind the alias", users)
	}
}

// TestSend_AFailedOfferIsTriedAgainAfterTheRestIsDone: forwarding a local
// copy failed. Everything else still happens, and the retry offers the copy
// again: forwarding itself sends a message once.
func TestSend_AFailedOfferIsTriedAgainAfterTheRestIsDone(t *testing.T) {
	f := newSender(t, "carol@company-a.com", "alice@example.org")
	down := errors.New("queue down")
	arrivals := &fakeArrivals{err: down}
	f.sender.Arrivals = arrivals

	err := f.send()

	if !errors.Is(err, down) {
		t.Fatalf("Send = %v, want the failed offer, so that the queue tries again", err)
	}
	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-carol/inbox", "u-hello/sent"}) || len(f.mailer.calls) != 1 {
		t.Errorf("deliveries %v, SES calls %d; want carol's copy, the Sent copy and one send", got, len(f.mailer.calls))
	}

	arrivals.err = nil
	f.mailboxes.stored = map[string]bool{"u-carol": true, "u-hello": true}
	if err := f.send(); err != nil || len(arrivals.offered) != 2 || arrivals.offered[0].Again || !arrivals.offered[1].Again || len(f.mailer.calls) != 1 {
		t.Errorf("the retry = %v, offers %d, SES calls %d; want the copy offered again and nothing sent twice", err, len(arrivals.offered), len(f.mailer.calls))
	}
}

func TestSend_RecordsWhatKindOfMailSESTook(t *testing.T) {
	forward := forwardSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Verified: true})
	code := confirmSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Pending: true}, true)
	written := newSender(t, "alice@example.org")
	for name, c := range map[string]struct {
		f    senderFixture
		want store.SentKind
	}{"a forward": {forward, store.SentForward}, "a code": {code, store.SentCode}, "a user's mail": {written, ""}} {
		if err := c.f.send(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := c.f.mailboxes.records; len(got) != 1 || got[0].Kind != c.want {
			t.Errorf("%s was recorded as %+v, want kind %q", name, got, c.want)
		}
	}
}

// TestSend_RefusesAShortLivedIDForMailSomeoneKeeps: the bucket deletes the
// objects of a short-lived ID after a month, so a copy in a mailbox must
// never point at them.
func TestSend_RefusesAShortLivedIDForMailSomeoneKeeps(t *testing.T) {
	const id = ShortLivedPrefix + "01OUT"
	f := newSender(t, "carol@company-a.com")
	f.job.ID = id
	f.objects.blobs[OutboxPrefix+id] = f.objects.blobs[OutboxPrefix+"01OUT"]
	if err := f.send(); !errors.Is(err, ErrInvalidJob) || len(f.mailboxes.delivered) != 0 {
		t.Errorf("a user's mail under a short-lived ID: err %v, deliveries %d", err, len(f.mailboxes.delivered))
	}

	fwd := forwardSender(t, "me@elsewhere.org", store.Forwarding{Address: "me@elsewhere.org", Verified: true})
	fwd.job.ID = id
	fwd.objects.blobs[OutboxPrefix+id] = fwd.objects.blobs[OutboxPrefix+"01OUT"]
	if err := fwd.send(); err != nil || len(fwd.mailer.calls) != 1 {
		t.Errorf("a forward under a short-lived ID: err %v, SES calls %d", err, len(fwd.mailer.calls))
	}
}

func TestSend_DoesNotOfferAFullMailbox(t *testing.T) {
	f := newSender(t, "carol@company-a.com")
	f.mailboxes.full = map[string]bool{"u-carol": true}
	arrivals := &fakeArrivals{}
	f.sender.Arrivals = arrivals

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(arrivals.offered) != 0 {
		t.Errorf("offered a message that was not stored: %+v", arrivals.offered)
	}
}

func TestSend_NeverOffersAnAutomaticReply(t *testing.T) {
	// An away user answering another away user must not start a loop (RFC 3834).
	f := newSender(t, "carol@company-a.com")
	reply := Message{From: sample().From, To: []mail.Address{{Address: "carol@company-a.com"}}, Subject: "Automatic reply", Text: "Away.", AutoReply: true}
	raw, err := Build(reply, "01OUT@company-a.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.objects.blobs[OutboxPrefix+"01OUT"] = raw
	f.job.Auto = true
	arrivals := &fakeArrivals{}
	f.sender.Arrivals = arrivals

	if err := f.send(); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if got := folders(f.mailboxes.delivered); !reflect.DeepEqual(got, []string{"u-carol/inbox"}) {
		t.Errorf("deliveries = %v, want the reply in carol's Inbox", got)
	}
	if len(arrivals.offered) != 0 {
		t.Errorf("offered an automatic reply: %+v", arrivals.offered)
	}
}
