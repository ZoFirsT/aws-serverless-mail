package autoreply

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeSettings struct {
	vacation store.Vacation
	claimed  map[string]bool
	err      error
}

func (f *fakeSettings) GetVacation(_ context.Context, _ string) (store.Vacation, error) {
	return f.vacation, f.err
}

func (f *fakeSettings) ClaimAutoReply(_ context.Context, userID, sender string, window time.Duration) (bool, error) {
	if window != Window {
		return false, errors.New("wrong window")
	}
	key := userID + "|" + strings.ToLower(sender)
	if f.claimed[key] {
		return false, nil
	}
	f.claimed[key] = true
	return true, nil
}

type fakeLimits struct {
	counted int
	err     error
}

func (f *fakeLimits) CountSend(_ context.Context, _, domain string, n int, _ store.SendLimits) error {
	if domain != "example.net" {
		return errors.New("wrong domain")
	}
	f.counted += n
	return f.err
}

type fakeOutbox struct {
	jobs []outbound.Job
	raw  [][]byte
	err  error
}

func (f *fakeOutbox) Put(_ context.Context, job outbound.Job, raw []byte) error {
	f.jobs, f.raw = append(f.jobs, job), append(f.raw, raw)
	return f.err
}

var now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func responder(v store.Vacation) (Responder, *fakeSettings, *fakeLimits, *fakeOutbox) {
	settings := &fakeSettings{vacation: v, claimed: map[string]bool{}}
	limits, outbox := &fakeLimits{}, &fakeOutbox{}
	r := Responder{
		Settings: settings, Limits: limits, Outbox: outbox, SendLimits: store.SendLimits{PerUser: 10, PerDomain: 100},
		Now: func() time.Time { return now }, NewID: func() string { return "01AUTOREPLY" },
	}
	return r, settings, limits, outbox
}

var away = store.Vacation{Enabled: true, Text: "Away until the 3rd."}

func TestRespond_QueuesOneMarkedReplyPerSender(t *testing.T) {
	r, _, limits, outbox := responder(away)

	first, err := r.Respond(context.Background(), "u1", incoming())
	again, _ := r.Respond(context.Background(), "u1", incoming())

	if err != nil || first != Sent || again != "recent" {
		t.Fatalf("outcomes %q then %q, err %v", first, again, err)
	}
	if len(outbox.jobs) != 1 || limits.counted != 1 {
		t.Fatalf("queued %d, counted %d; want 1 and 1", len(outbox.jobs), limits.counted)
	}
	job := outbox.jobs[0]
	if job.ID != "01AUTOREPLY" || job.UserID != "u1" || job.From != "bob@example.net" || !job.Auto ||
		len(job.Recipients) != 1 || job.Recipients[0] != "alice@example.org" || !job.SubmittedAt.Equal(now) {
		t.Errorf("job = %+v", job)
	}
	raw := string(outbox.raw[0])
	if !strings.Contains(raw, "Auto-Submitted: auto-replied") || !strings.Contains(raw, "Message-Id: <01AUTOREPLY@example.net>") {
		t.Errorf("raw =\n%s", raw)
	}
}

func TestRespond_DoesNothingWhenOffSkippedOrOverTheLimit(t *testing.T) {
	r, _, _, _ := responder(store.Vacation{Enabled: true, Text: "x", Start: now.Add(time.Hour)})
	if got, err := r.Respond(context.Background(), "u1", incoming()); got != "off" || err != nil {
		t.Errorf("not started: %q, %v", got, err)
	}

	r, _, _, _ = responder(away)
	junk := incoming()
	junk.Message.Automated = "list"
	if got, _ := r.Respond(context.Background(), "u1", junk); got != "list" {
		t.Errorf("list mail: %q", got)
	}

	r, _, limits, outbox := responder(away)
	limits.err = store.ErrSendLimit
	if got, err := r.Respond(context.Background(), "u1", incoming()); got != "limit" || err != nil {
		t.Errorf("over the limit: %q, %v", got, err)
	}
	if len(outbox.jobs) != 0 {
		t.Errorf("queued %d", len(outbox.jobs))
	}
}

func TestRespond_ReturnsFailures(t *testing.T) {
	r, settings, _, _ := responder(away)
	settings.err = errors.New("table down")
	if _, err := r.Respond(context.Background(), "u1", incoming()); err == nil {
		t.Errorf("a settings failure is not returned")
	}

	r, _, _, outbox := responder(away)
	outbox.err = errors.New("queue down")
	if _, err := r.Respond(context.Background(), "u1", incoming()); err == nil {
		t.Errorf("a queue failure is not returned")
	}
}
