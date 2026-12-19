package outbound

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/mail"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

var hello = Author{UserID: "u-hello"}

func newSubmitter() (Submitter, *fakeDirectory, *fakeLimits, *fakeOutbox) {
	dir, limits, outbox := newDirectory(), &fakeLimits{}, &fakeOutbox{}
	return Submitter{
		Directory: dir, Limits: limits, Outbox: outbox,
		SendLimits: store.SendLimits{PerUser: 200, PerDomain: 1000},
		Now:        func() time.Time { return time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC) },
		NewID:      func() string { return "01OUT" },
	}, dir, limits, outbox
}

func TestSubmit_QueuesTheBuiltMessageWithItsEnvelope(t *testing.T) {
	s, _, limits, outbox := newSubmitter()

	receipt, err := s.Submit(context.Background(), hello, sample())

	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if receipt.ID != "01OUT" || receipt.MessageID != "<01OUT@company-a.com>" {
		t.Errorf("receipt = %+v", receipt)
	}
	want := Job{
		ID: "01OUT", UserID: "u-hello", From: "hello@company-a.com",
		Recipients:  []string{"alice@example.org", "carol@company-a.com", "secret@example.org"},
		SubmittedAt: s.Now(),
	}
	if len(outbox.jobs) != 1 || !reflect.DeepEqual(outbox.jobs[0], want) {
		t.Errorf("jobs = %+v, want %+v", outbox.jobs, want)
	}
	msg, err := mailparse.Parse(bytes.NewReader(outbox.raw["01OUT"]))
	if err != nil || msg.MessageID != "01OUT@company-a.com" || msg.Subject != "สวัสดี: plans" {
		t.Errorf("queued message = %+v, %v", msg, err)
	}
	if !reflect.DeepEqual(limits.calls, []countCall{{"u-hello", "company-a.com", 3}}) {
		t.Errorf("counted = %+v, want 3 recipients for u-hello on company-a.com", limits.calls)
	}
}

func TestSubmit_SendsAsAnAliasThatForwardsToTheUser(t *testing.T) {
	s, _, _, outbox := newSubmitter()
	m := sample()
	m.From = mail.Address{Name: "Sales", Address: "Sales@company-a.com"}

	if _, err := s.Submit(context.Background(), hello, m); err != nil {
		t.Fatalf("Submit as an alias of the user: %v", err)
	}
	if outbox.jobs[0].From != "sales@company-a.com" {
		t.Errorf("envelope sender = %q, want the alias", outbox.jobs[0].From)
	}
}

func TestSubmit_MatchesAliasTargetsWhateverTheirCase(t *testing.T) {
	s, dir, _, _ := newSubmitter()
	dir.addresses["info@company-a.com"] = &routing.AddressEntry{Type: routing.AddressAlias, Targets: []string{" Hello@Company-A.com "}}
	m := sample()
	m.From = mail.Address{Address: "info@company-a.com"}

	if _, err := s.Submit(context.Background(), hello, m); err != nil {
		t.Errorf("Submit as an alias with a mixed-case target: %v", err)
	}
}

func TestSubmit_GivesTheCountBackWhenQueueingFails(t *testing.T) {
	s, _, limits, outbox := newSubmitter()
	outbox.err = errOutbox

	if _, err := s.Submit(context.Background(), hello, sample()); !errors.Is(err, errOutbox) {
		t.Fatalf("Submit = %v, want the outbox error", err)
	}
	if !reflect.DeepEqual(limits.refunded, []countCall{{"u-hello", "company-a.com", 3}}) {
		t.Errorf("refunded = %+v, want the 3 recipients back", limits.refunded)
	}
}

func TestSubmit_RefusesOthersAddressesAndInactiveDomains(t *testing.T) {
	cases := []struct {
		name   string
		from   string
		author Author
		want   error
	}{
		{"another user's mailbox", "carol@company-a.com", hello, ErrFromNotAllowed},
		{"an alias that does not forward to the user", "ops@company-a.com", hello, ErrFromNotAllowed},
		{"an address that does not exist", "nobody@company-a.com", hello, ErrFromNotAllowed},
		{"another domain", "boss@company-b.com", hello, ErrFromNotAllowed},
		{"a suspended domain", "boss@company-b.com", Author{UserID: "u-boss"}, ErrDomainNotActive},
		{"an alias whose target is the user on another domain", "team@company-b.com", hello, ErrFromNotAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, dir, limits, outbox := newSubmitter()
			dir.addresses["team@company-b.com"] = &routing.AddressEntry{Type: routing.AddressAlias, Targets: []string{"hello@company-a.com"}}
			m := sample()
			m.From = mail.Address{Address: tc.from}

			_, err := s.Submit(context.Background(), tc.author, m)

			if !errors.Is(err, tc.want) {
				t.Errorf("Submit = %v, want %v", err, tc.want)
			}
			if len(limits.calls) != 0 || len(outbox.jobs) != 0 {
				t.Error("a refused message was counted or queued")
			}
		})
	}
}

func TestSubmit_StopsBeforeQueueingWhenSomethingFails(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*Submitter, *fakeDirectory, *fakeLimits, *fakeOutbox, *Message)
		want  error
	}{
		{"an invalid message", func(_ *Submitter, _ *fakeDirectory, _ *fakeLimits, _ *fakeOutbox, m *Message) {
			m.To, m.Cc, m.Bcc = nil, nil, nil
		}, ErrInvalidMessage},
		{"the daily limit", func(_ *Submitter, _ *fakeDirectory, l *fakeLimits, _ *fakeOutbox, _ *Message) {
			l.err = store.ErrSendLimit
		}, store.ErrSendLimit},
		{"the directory", func(_ *Submitter, d *fakeDirectory, _ *fakeLimits, _ *fakeOutbox, _ *Message) { d.err = errDirectory }, errDirectory},
		{"the outbox", func(_ *Submitter, _ *fakeDirectory, _ *fakeLimits, o *fakeOutbox, _ *Message) { o.err = errOutbox }, errOutbox},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, dir, limits, outbox := newSubmitter()
			m := sample()
			tc.setup(&s, dir, limits, outbox, &m)

			_, err := s.Submit(context.Background(), hello, m)

			if !errors.Is(err, tc.want) {
				t.Errorf("Submit = %v, want %v", err, tc.want)
			}
			if len(outbox.jobs) != 0 {
				t.Error("a failed submission was queued")
			}
		})
	}
}

var (
	errDirectory = errors.New("directory down")
	errOutbox    = errors.New("queue down")
)

// fakeSendKeys keeps claims as the store does, without the timing.
type fakeSendKeys struct {
	claims       map[string]store.SendClaim
	fingerprints map[string]string
	released     []string
	claimErr     error
	finishErr    error
	// endedLive tells whether each finish or release ran on a live context.
	endedLive []bool
}

func (k *fakeSendKeys) ClaimSend(_ context.Context, userID, key, newID, fp string) (store.SendClaim, error) {
	if k.claimErr != nil {
		return store.SendClaim{}, k.claimErr
	}
	if k.claims == nil {
		k.claims, k.fingerprints = map[string]store.SendClaim{}, map[string]string{}
	}
	name := userID + "/" + key
	if held, ok := k.claims[name]; ok {
		if k.fingerprints[name] != fp {
			return store.SendClaim{}, store.ErrKeyReused
		}
		return held, nil
	}
	k.claims[name], k.fingerprints[name] = store.SendClaim{ID: newID, Token: 7}, fp
	return k.claims[name], nil
}

func (k *fakeSendKeys) FinishSend(ctx context.Context, userID, key string, token int64, messageID string) error {
	k.endedLive = append(k.endedLive, ctx.Err() == nil)
	if k.finishErr != nil {
		return k.finishErr
	}
	name := userID + "/" + key
	held := k.claims[name]
	if held.Token != token {
		return errors.New("not the holder")
	}
	k.claims[name] = store.SendClaim{ID: held.ID, MessageID: messageID, Done: true}
	return nil
}

func (k *fakeSendKeys) ReleaseSend(ctx context.Context, userID, key string, _ int64) error {
	k.endedLive = append(k.endedLive, ctx.Err() == nil)
	k.released = append(k.released, userID+"/"+key)
	return nil
}

const testKey = "6f1c2b0e-8d4a-4f7e-9a51-2c3d4e5f6a7b"

func withKeys() (Submitter, *fakeSendKeys, *fakeLimits, *fakeOutbox) {
	s, _, limits, outbox := newSubmitter()
	keys := &fakeSendKeys{}
	s.SendKeys = keys
	return s, keys, limits, outbox
}

func TestSubmit_ARepeatedKeyAnswersWithTheFirstMessage(t *testing.T) {
	s, _, limits, outbox := withKeys()
	author := Author{UserID: "u-hello", IdempotencyKey: testKey}
	first, err := s.Submit(context.Background(), author, sample())
	if err != nil {
		t.Fatalf("first Submit: %v", err)
	}
	s.NewID = func() string { return "01SECOND" }

	again, err := s.Submit(context.Background(), author, sample())

	if err != nil || again != first {
		t.Errorf("second Submit = %+v, %v; want %+v", again, err, first)
	}
	if len(outbox.jobs) != 1 || len(limits.calls) != 1 {
		t.Errorf("queued %d, counted %d; want the message queued and counted once", len(outbox.jobs), len(limits.calls))
	}
}

func TestSubmit_ARetryAfterAFailureQueuesTheSameID(t *testing.T) {
	s, keys, _, outbox := withKeys()
	author := Author{UserID: "u-hello", IdempotencyKey: testKey}
	outbox.err = errors.New("queue down")
	if _, err := s.Submit(context.Background(), author, sample()); err == nil {
		t.Fatal("first Submit succeeded, want the queue error")
	}
	if len(keys.released) != 1 {
		t.Fatalf("released = %v, want the claim given up", keys.released)
	}
	outbox.err = nil
	s.NewID = func() string { return "01SECOND" }

	receipt, err := s.Submit(context.Background(), author, sample())

	if err != nil || receipt.ID != "01OUT" || outbox.jobs[0].ID != "01OUT" {
		t.Errorf("retry = %+v, %v; want the first ID, 01OUT", receipt, err)
	}
}

func TestSubmit_RefusesASendStillInProgress(t *testing.T) {
	s, keys, _, outbox := withKeys()
	keys.claimErr = store.ErrSendInProgress

	_, err := s.Submit(context.Background(), Author{UserID: "u-hello", IdempotencyKey: testKey}, sample())

	if !errors.Is(err, store.ErrSendInProgress) || len(outbox.jobs) != 0 {
		t.Errorf("Submit = %v, queued %d; want ErrSendInProgress and nothing queued", err, len(outbox.jobs))
	}
}

func TestSubmit_AnswersEvenWhenTheKeyCannotBeMarkedDone(t *testing.T) {
	s, keys, _, outbox := withKeys()
	keys.finishErr = errors.New("table down")

	receipt, err := s.Submit(context.Background(), Author{UserID: "u-hello", IdempotencyKey: testKey}, sample())

	// The message is queued; a retry would queue it under the same ID, which the sender sends once.
	if err != nil || receipt.ID != "01OUT" || len(outbox.jobs) != 1 {
		t.Errorf("Submit = %+v, %v; want the receipt", receipt, err)
	}
}

func TestSubmit_RefusesAMalformedKey(t *testing.T) {
	s, keys, _, outbox := withKeys()
	for _, key := range []string{"short", "has space in it 1234567", "a#b-0123456789abcdef", string(make([]byte, 65))} {
		_, err := s.Submit(context.Background(), Author{UserID: "u-hello", IdempotencyKey: key}, sample())

		if !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("Submit with key %q = %v, want ErrInvalidMessage", key, err)
		}
	}
	if len(keys.claims) != 0 || len(outbox.jobs) != 0 {
		t.Errorf("claims %v, jobs %d; want none", keys.claims, len(outbox.jobs))
	}
}

func TestSubmit_ChecksTheMessageBeforeClaimingTheKey(t *testing.T) {
	s, keys, _, _ := withKeys()
	m := sample()
	m.To, m.Cc, m.Bcc = nil, nil, nil

	if _, err := s.Submit(context.Background(), Author{UserID: "u-hello", IdempotencyKey: testKey}, m); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("Submit = %v, want ErrInvalidMessage", err)
	}
	if len(keys.claims) != 0 {
		t.Errorf("claims = %v, want none for a message that cannot be sent", keys.claims)
	}
}

func TestSubmit_RefusesAKeyUsedForAnotherMessage(t *testing.T) {
	s, _, _, outbox := withKeys()
	author := Author{UserID: "u-hello", IdempotencyKey: testKey}
	if _, err := s.Submit(context.Background(), author, sample()); err != nil {
		t.Fatalf("first Submit: %v", err)
	}
	edited := sample()
	edited.Subject = "edited"

	_, err := s.Submit(context.Background(), author, edited)

	if !errors.Is(err, store.ErrKeyReused) || len(outbox.jobs) != 1 {
		t.Errorf("Submit = %v, queued %d; want ErrKeyReused and only the first message", err, len(outbox.jobs))
	}
}

func TestSubmit_ClaimsNoKeyForASenderItMayNotUse(t *testing.T) {
	s, keys, _, _ := withKeys()
	m := sample()
	m.From = mail.Address{Address: "someone@company-a.com"}

	if _, err := s.Submit(context.Background(), Author{UserID: "u-hello", IdempotencyKey: testKey}, m); !errors.Is(err, ErrFromNotAllowed) {
		t.Fatalf("Submit = %v, want ErrFromNotAllowed", err)
	}
	if len(keys.claims) != 0 {
		t.Errorf("claims = %v, want none", keys.claims)
	}
}

func TestSubmit_EndsTheClaimEvenWhenTheRequestIsCancelled(t *testing.T) {
	s, keys, _, outbox := withKeys()
	ctx, cancel := context.WithCancel(context.Background())
	outbox.err = errors.New("queue down")
	outbox.onPut = cancel

	if _, err := s.Submit(ctx, Author{UserID: "u-hello", IdempotencyKey: testKey}, sample()); err == nil {
		t.Fatal("Submit succeeded, want the queue error")
	}
	if !reflect.DeepEqual(keys.endedLive, []bool{true}) {
		t.Errorf("endedLive = %v, want the release on a live context", keys.endedLive)
	}
}

func withFiles() (Submitter, *fakeLimits, *fakeOutbox) {
	s, _, limits, outbox := newSubmitter()
	s.Files = newFiles()
	return s, limits, outbox
}

func TestSubmit_SendsTheForwardedAndUploadedFiles(t *testing.T) {
	s, _, outbox := withFiles()
	m := sample()
	m.Attachments = []Attachment{{Filename: "notes.txt", ContentType: "text/plain", Ref: UploadRefPrefix + uploadID}}
	m.Forward = &Forward{Folder: "inbox", UID: 7, Parts: []string{"2"}}

	if _, err := s.Submit(context.Background(), hello, m); err != nil {
		t.Fatalf("Submit: %v", err)
	}

	msg, err := mailparse.Parse(bytes.NewReader(outbox.raw["01OUT"]))
	if err != nil || len(msg.Attachments) != 2 {
		t.Fatalf("queued message attachments = %+v, %v", msg, err)
	}
	if msg.Attachments[0].Filename != "report.pdf" || msg.Attachments[1].Filename != "notes.txt" {
		t.Errorf("attachments = %+v, want the forwarded file, then the upload", msg.Attachments)
	}
}

func TestSubmit_QueuesNothingWhenAFileIsGone(t *testing.T) {
	s, limits, outbox := withFiles()
	m := sample()
	m.Attachments = []Attachment{{Filename: "notes.txt", ContentType: "text/plain", Ref: UploadRefPrefix + "01JFQ8Z5T3E6V9W2X4Y7A1B0CE"}}

	_, err := s.Submit(context.Background(), hello, m)

	if !errors.Is(err, ErrAttachmentGone) || len(outbox.jobs) != 0 || len(limits.calls) != 0 {
		t.Errorf("Submit = %v, queued %d, counted %d; want ErrAttachmentGone and nothing done", err, len(outbox.jobs), len(limits.calls))
	}
}

func TestSubmit_RefusesAForwardedFileSESWouldRefuse(t *testing.T) {
	s, _, outbox := withFiles()
	s.Files = S3Files{
		Blobs:    fakeBlobs{"inbound/m1": strings.Replace(forwarded, "report.pdf", "setup.exe", 1)},
		Messages: fakeMessages{"u-hello/inbox/7": {BlobKey: "inbound/m1"}},
	}
	m := sample()
	m.Forward = &Forward{Folder: "inbox", UID: 7, Parts: []string{"2"}}

	if _, err := s.Submit(context.Background(), hello, m); !errors.Is(err, ErrInvalidMessage) || len(outbox.jobs) != 0 {
		t.Errorf("Submit = %v, queued %d; want ErrInvalidMessage", err, len(outbox.jobs))
	}
}

func TestSubmit_RefusesFilesWhereNoneCanBeRead(t *testing.T) {
	s, _, _, _ := newSubmitter()
	m := sample()
	m.Attachments = []Attachment{{Filename: "notes.txt", ContentType: "text/plain", Ref: UploadRefPrefix + uploadID}}

	if _, err := s.Submit(context.Background(), hello, m); !errors.Is(err, ErrInvalidMessage) {
		t.Errorf("Submit = %v, want ErrInvalidMessage", err)
	}
}

func TestSubmit_CountsWhatItQueuedAsMetrics(t *testing.T) {
	s, _, _ := withFiles()
	var logs bytes.Buffer
	s.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	m := sample()
	m.Attachments = []Attachment{{Filename: "notes.txt", ContentType: "text/plain", Ref: UploadRefPrefix + uploadID}}

	if _, err := s.Submit(context.Background(), hello, m); err != nil {
		t.Fatalf("Submit: %v", err)
	}

	for _, want := range []string{`"Service":"Submit"`, `"MessagesQueued":1`, `"Recipients":3`, `"AttachmentBytes":10`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs have no %s: %s", want, logs.String())
		}
	}
}

// The sender checks this again for every queued job: mail a user wrote, an
// automatic reply or a forwarded copy.
func TestMaySendAs_RefusesASuspendedUserAndAPausedDomain(t *testing.T) {
	ctx := context.Background()
	dir := newDirectory()
	dir.addresses["hello@company-a.com"].Suspended = true
	for _, from := range []string{"hello@company-a.com", "sales@company-a.com"} {
		if err := MaySendAs(ctx, dir, "u-hello", from); !errors.Is(err, ErrFromNotAllowed) {
			t.Errorf("a suspended user as %s: %v, want ErrFromNotAllowed", from, err)
		}
	}
	if err := MaySendAs(ctx, dir, "u-carol", "sales@company-a.com"); err != nil {
		t.Errorf("another member of the alias: %v", err)
	}

	dir.domains["company-a.com"].SendingPaused = true
	err := MaySendAs(ctx, dir, "u-carol", "carol@company-a.com")
	if !errors.Is(err, ErrSendingPaused) || !errors.Is(err, ErrDomainNotActive) {
		t.Errorf("a paused domain: %v, want ErrSendingPaused, also an inactive domain to older callers", err)
	}
}
