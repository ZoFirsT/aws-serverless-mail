package forwarding

import (
	"context"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeSettings struct {
	fwd      store.Forwarding
	claimed  map[string]bool
	released []string
	counted  int
	limit    int
	err      error
	// undone holds the contexts of what was given back.
	undone []context.Context
}

func (f *fakeSettings) GetForwarding(context.Context, string) (store.Forwarding, error) {
	return f.fwd, f.err
}

func (f *fakeSettings) ClaimForward(_ context.Context, userID, key string, window time.Duration) (bool, error) {
	if window != DedupeWindow {
		return false, errors.New("wrong window")
	}
	if f.claimed[userID+"|"+key] {
		return false, nil
	}
	f.claimed[userID+"|"+key] = true
	return true, nil
}

func (f *fakeSettings) ReleaseForward(ctx context.Context, userID, key string) error {
	f.undone = append(f.undone, ctx)
	delete(f.claimed, userID+"|"+key)
	f.released = append(f.released, key)
	return nil
}

func (f *fakeSettings) CountForward(_ context.Context, _ string, limit int) (bool, error) {
	if limit != DailyLimit {
		return false, errors.New("wrong limit")
	}
	f.counted++
	return f.limit == 0 || f.counted <= f.limit, nil
}

func (f *fakeSettings) RefundForward(ctx context.Context, _ string) error {
	f.undone = append(f.undone, ctx)
	f.counted--
	return nil
}

type fakeObjects struct{ raw string }

func (f fakeObjects) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	if key != "inbound/ses1" {
		return nil, 0, errors.New("no such object")
	}
	return io.NopCloser(strings.NewReader(f.raw)), int64(len(f.raw)), nil
}

type fakeOutbox struct {
	jobs []outbound.Job
	raw  [][]byte
	err  error
}

func (f *fakeOutbox) Put(_ context.Context, job outbound.Job, raw []byte) error {
	if f.err != nil {
		return f.err
	}
	f.jobs, f.raw = append(f.jobs, job), append(f.raw, raw)
	return nil
}

var (
	now      = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	verified = store.Forwarding{Address: "me@elsewhere.org", Verified: true}
	genuine  = routing.Verdicts{SPF: "PASS", DKIM: "PASS", DMARC: "PASS", Spam: "PASS", Virus: "PASS"}
)

func incoming() Incoming {
	return Incoming{
		Mailbox: "bob@example.net", Folder: routing.FolderInbox, Verdicts: genuine, RawKey: "inbound/ses1", SESMessageID: "ses1",
		Message: &mailparse.Message{MessageID: "m1@example.org", Subject: "Lunch?", From: []mailparse.Address{{Email: "alice@example.org"}}},
	}
}

func forwarder(fwd store.Forwarding) (Forwarder, *fakeSettings, *fakeOutbox) {
	settings := &fakeSettings{fwd: fwd, claimed: map[string]bool{}}
	outbox := &fakeOutbox{}
	return Forwarder{
		Settings: settings, Objects: fakeObjects{raw: original}, Outbox: outbox,
		Now: func() time.Time { return now },
	}, settings, outbox
}

func TestForward_QueuesTheRewrittenCopyForTheVerifiedAddressOnce(t *testing.T) {
	f, settings, outbox := forwarder(verified)

	first, err := f.Forward(context.Background(), "u1", incoming())
	again, _ := f.Forward(context.Background(), "u1", incoming())

	if err != nil || first != Sent || again != Duplicate {
		t.Fatalf("outcomes %q then %q, err %v", first, again, err)
	}
	if len(outbox.jobs) != 1 || settings.counted != 1 {
		t.Fatalf("queued %d, counted %d", len(outbox.jobs), settings.counted)
	}
	job := outbox.jobs[0]
	if job.ID != copyID("u1", "me@elsewhere.org", "ses1") || !strings.HasPrefix(job.ID, outbound.ShortLivedPrefix) || job.UserID != "u1" || job.From != "bob@example.net" || !job.Forward || job.Auto ||
		len(job.Recipients) != 1 || job.Recipients[0] != "me@elsewhere.org" {
		t.Errorf("job = %+v", job)
	}
	msg, err := mailparse.Parse(strings.NewReader(string(outbox.raw[0])))
	if err != nil || len(msg.From) != 1 || msg.From[0].Email != "bob@example.net" || !strings.HasSuffix(msg.From[0].Name, " via example.net") ||
		len(msg.Forwarded) != 1 || msg.Forwarded[0] != Marker("u1") {
		t.Errorf("copy = %+v, %v", msg, err)
	}
}

func TestForward_SkipsWhatItMustNotSend(t *testing.T) {
	cases := []struct {
		name   string
		fwd    store.Forwarding
		change func(*Incoming)
		want   Outcome
	}{
		{"off", store.Forwarding{}, nil, Off},
		{"not verified", store.Forwarding{Address: "me@elsewhere.org", Pending: true}, nil, Off},
		{"junk", verified, func(in *Incoming) { in.Folder = routing.FolderJunk }, "folder"},
		{"spam", verified, func(in *Incoming) { in.Verdicts.Spam = "FAIL" }, "unverified"},
		{"DMARC fail", verified, func(in *Incoming) { in.Verdicts.DMARC = "FAIL" }, "unverified"},
		{"no DMARC", verified, func(in *Incoming) { in.Verdicts.DMARC = "GRAY" }, "unverified"},
		{"spam unsure", verified, func(in *Incoming) { in.Verdicts.Spam = "GRAY" }, "unverified"},
		{"its copy back, marker stripped", verified, func(in *Incoming) {
			in.Message.From = []mailparse.Address{{Name: "Alice via example.net", Email: "BOB@example.net"}}
		}, "loop"},
		{"unparsed", verified, func(in *Incoming) { in.Message = nil }, "unparsed"},
		{"its own copy back", verified, func(in *Incoming) { in.Message.Forwarded = []string{"zz", Marker("u1")} }, "loop"},
	}
	for _, c := range cases {
		f, settings, outbox := forwarder(c.fwd)
		in := incoming()
		msg := *in.Message
		in.Message = &msg
		if c.change != nil {
			c.change(&in)
		}

		got, err := f.Forward(context.Background(), "u1", in)

		if err != nil || got != c.want || len(outbox.jobs) != 0 || len(settings.claimed) != 0 {
			t.Errorf("%s: %q, %v, queued %d, claimed %v; want %q", c.name, got, err, len(outbox.jobs), settings.claimed, c.want)
		}
	}
	// Another user's marker is not a loop for this one.
	f, _, _ := forwarder(verified)
	in := incoming()
	in.Message.Forwarded = []string{Marker("u2")}
	if got, _ := f.Forward(context.Background(), "u1", in); got != Sent {
		t.Errorf("another forwarder's copy: %q", got)
	}
}

func TestForward_GivesTheClaimBackWhenTheCopyIsNotQueued(t *testing.T) {
	f, settings, _ := forwarder(verified)
	settings.limit = 1
	settings.counted = 1
	if got, err := f.Forward(context.Background(), "u1", incoming()); got != Limit || err != nil {
		t.Errorf("over the daily limit: %q, %v", got, err)
	}
	if len(settings.claimed) != 0 {
		t.Errorf("claimed %v after the limit", settings.claimed)
	}

	f, _, _ = forwarder(verified)
	f.Objects = fakeObjects{raw: "Subject: no From\r\n\r\nbody"}
	if got, err := f.Forward(context.Background(), "u1", incoming()); got != Unforwardable || err != nil {
		t.Errorf("a message that cannot be rewritten: %q, %v", got, err)
	}

	f, settings, outbox := forwarder(verified)
	outbox.err = errors.New("queue down")
	if _, err := f.Forward(context.Background(), "u1", incoming()); err == nil || len(settings.claimed) != 0 || settings.counted != 0 {
		t.Errorf("a queue failure: err %v, claimed %v, counted %d", err, settings.claimed, settings.counted)
	}
	outbox.err = nil
	if got, err := f.Forward(context.Background(), "u1", incoming()); got != Sent || err != nil {
		t.Errorf("the retry: %q, %v", got, err)
	}

	f, settings, _ = forwarder(verified)
	if got, _ := f.Forward(context.Background(), "u1", incoming()); got != Sent || !settings.claimed["u1|ses:ses1"] {
		t.Errorf("%q, claimed %v; want the SES ID as the key, which a sender cannot choose", got, settings.claimed)
	}
	f, settings, _ = forwarder(verified)
	f.Objects = fakeObjects{raw: "Subject: no From\r\n\r\nbody"}
	_, _ = f.Forward(context.Background(), "u1", incoming())
	if settings.counted != 0 {
		t.Errorf("mail that cannot be forwarded used %d of the day's copies", settings.counted)
	}
}

// TestForward_GivesTheClaimBackEvenWhenItRanOutOfTime: a claim left behind
// would make the retry take the copy for sent.
func TestForward_GivesTheClaimBackEvenWhenItRanOutOfTime(t *testing.T) {
	f, settings, outbox := forwarder(verified)
	ctx, cancel := context.WithCancel(context.Background())
	outbox.err = context.Canceled
	cancel()

	_, err := f.Forward(ctx, "u1", incoming())

	if !errors.Is(err, context.Canceled) || len(settings.undone) != 2 {
		t.Fatalf("Forward = %v, gave back %d things; want the claim and the count", err, len(settings.undone))
	}
	for _, c := range settings.undone {
		if _, bounded := c.Deadline(); !bounded {
			t.Error("gave something back with no time limit")
		}
	}
	if len(settings.claimed) != 0 || settings.counted != 0 {
		t.Errorf("claimed %v, counted %d after the failure", settings.claimed, settings.counted)
	}
}

// TestCopyID_IsTheSameForARetry: if the first try did reach the queue after
// all, the sender finds the second one sent already.
func TestCopyID_IsTheSameForARetry(t *testing.T) {
	const to = "me@elsewhere.org"
	first, again := copyID("u1", to, "ses1"), copyID("u1", to, "ses1")
	// Another address gets its own copy: the user may change it before a retry.
	if first != again || first == copyID("u2", to, "ses1") || first == copyID("u1", to, "ses2") || first == copyID("u1", "new@elsewhere.org", "ses1") {
		t.Errorf("copy IDs %q, %q", first, again)
	}
	if !regexp.MustCompile(`^TMP[0-9a-f]{32}$`).MatchString(first) {
		t.Errorf("copyID = %q, want a short-lived outbound ID", first)
	}
}

func TestMarker_IsStableAndPerUser(t *testing.T) {
	first, again := Marker("u1"), Marker("u1")
	if first != again || first == Marker("u2") || !markerPattern.MatchString(first) {
		t.Errorf("markers %q, %q", Marker("u1"), Marker("u2"))
	}
}
