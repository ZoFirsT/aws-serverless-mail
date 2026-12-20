package autoreply

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeSettings struct {
	vacation store.Vacation
	claimed  map[string]bool
	counted  int
	limit    int
	released []string
	err      error
	claimErr error
	name     string
	nameErr  error
}

func (f *fakeSettings) GetSenderName(_ context.Context, _ string) (string, error) {
	return f.name, f.nameErr
}

func (f *fakeSettings) GetVacation(_ context.Context, _ string) (store.Vacation, error) {
	return f.vacation, f.err
}

func (f *fakeSettings) ClaimAutoReply(_ context.Context, userID, sender string, window time.Duration) (bool, error) {
	if f.claimErr != nil || window != Window {
		return false, errors.Join(f.claimErr, errors.New("claim refused"))
	}
	key := userID + "|" + strings.ToLower(sender)
	if f.claimed[key] {
		return false, nil
	}
	f.claimed[key] = true
	return true, nil
}

func (f *fakeSettings) ReleaseAutoReply(_ context.Context, userID, sender string) error {
	delete(f.claimed, userID+"|"+strings.ToLower(sender))
	f.released = append(f.released, sender)
	return nil
}

func (f *fakeSettings) CountAutoReply(_ context.Context, _ string, limit int) (bool, error) {
	if limit != DailyLimit {
		return false, errors.New("wrong limit")
	}
	f.counted++
	return f.limit == 0 || f.counted <= f.limit, nil
}

type fakeDirectory struct{ status routing.DomainStatus }

func (d fakeDirectory) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	return &routing.Domain{Name: name, Status: d.status}, nil
}

func (d fakeDirectory) GetAddress(_ context.Context, email string) (*routing.AddressEntry, error) {
	if email != "bob@example.net" {
		return nil, nil
	}
	return &routing.AddressEntry{Email: email, Type: routing.AddressUser, UserID: "u1"}, nil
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

var now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func responder(v store.Vacation) (Responder, *fakeSettings, *fakeOutbox) {
	settings := &fakeSettings{vacation: v, claimed: map[string]bool{}}
	outbox := &fakeOutbox{}
	r := Responder{
		Settings: settings, Directory: fakeDirectory{status: routing.DomainActive}, Outbox: outbox,
		Now: func() time.Time { return now }, NewID: func() string { return "01AUTOREPLY" },
	}
	return r, settings, outbox
}

var away = store.Vacation{Enabled: true, Text: "Away until the 3rd."}

func TestRespond_QueuesOneMarkedReplyPerSender(t *testing.T) {
	r, settings, outbox := responder(away)

	first, err := r.Respond(context.Background(), "u1", incoming())
	again, _ := r.Respond(context.Background(), "u1", incoming())

	if err != nil || first != Sent || again != Recent {
		t.Fatalf("outcomes %q then %q, err %v", first, again, err)
	}
	if len(outbox.jobs) != 1 || settings.counted != 1 {
		t.Fatalf("queued %d, counted %d; want 1 and 1", len(outbox.jobs), settings.counted)
	}
	job := outbox.jobs[0]
	if job.ID != "01AUTOREPLY" || job.UserID != "u1" || job.From != "bob@example.net" || !job.Auto ||
		len(job.Recipients) != 1 || job.Recipients[0] != "alice@example.org" || !job.SubmittedAt.Equal(now) {
		t.Errorf("job = %+v", job)
	}
	raw := string(outbox.raw[0])
	for _, want := range []string{"Auto-Submitted: auto-replied", "Message-Id: <01AUTOREPLY@example.net>", "Subject: Automatic reply"} {
		if !strings.Contains(raw, want) {
			t.Errorf("raw has no %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "Chosen by the sender") {
		t.Errorf("the incoming subject is echoed")
	}
}

func TestRespond_RepliesUnderTheUsersSenderName(t *testing.T) {
	r, settings, outbox := responder(away)
	settings.name = "Bob Example"

	got, err := r.Respond(context.Background(), "u1", incoming())

	if err != nil || got != Sent {
		t.Fatalf("Respond = %q, %v", got, err)
	}
	if raw := string(outbox.raw[0]); !strings.Contains(raw, `From: "Bob Example" <bob@example.net>`) {
		t.Errorf("From lacks the name:\n%s", raw)
	}
	if job := outbox.jobs[0]; job.From != "bob@example.net" {
		t.Errorf("job.From = %q, want the bare address", job.From)
	}
}

func TestRespond_AnUnreadableSenderNameClaimsNothing(t *testing.T) {
	r, settings, outbox := responder(away)
	settings.nameErr = errors.New("throttled")

	_, err := r.Respond(context.Background(), "u1", incoming())

	if !errors.Is(err, settings.nameErr) || len(settings.claimed) != 0 || len(outbox.jobs) != 0 {
		t.Errorf("err = %v, claimed %v, queued %d; want the store's error and nothing done", err, settings.claimed, len(outbox.jobs))
	}
}

func TestRespond_ChecksEverythingItCanBeforeClaiming(t *testing.T) {
	cases := []struct {
		name   string
		v      store.Vacation
		dir    routing.DomainStatus
		change func(*Incoming)
		want   Outcome
	}{
		{"not started", store.Vacation{Enabled: true, Text: "x", Start: now.Add(time.Hour)}, routing.DomainActive, nil, Off},
		{"list mail", away, routing.DomainActive, func(in *Incoming) { in.Message.Automated = "list" }, "list"},
		{"a catch-all address", away, routing.DomainActive, func(in *Incoming) {
			in.Recipient = "anyone@example.net"
			in.Message.To = []mailparse.Address{{Email: "anyone@example.net"}}
		}, NotSendable},
		{"a suspended domain", away, routing.DomainSuspended, nil, NotSendable},
		{"no text", store.Vacation{Enabled: true}, routing.DomainActive, nil, Invalid},
	}
	for _, c := range cases {
		r, settings, outbox := responder(c.v)
		r.Directory = fakeDirectory{status: c.dir}
		in := incoming()
		msg := *in.Message
		in.Message = &msg
		if c.change != nil {
			c.change(&in)
		}

		got, err := r.Respond(context.Background(), "u1", in)

		if err != nil || got != c.want || len(settings.claimed) != 0 || len(outbox.jobs) != 0 {
			t.Errorf("%s: %q, %v, claimed %v, queued %d; want %q and nothing claimed", c.name, got, err, settings.claimed, len(outbox.jobs), c.want)
		}
	}
}

func TestRespond_GivesTheClaimBackWhenTheReplyIsNotQueued(t *testing.T) {
	r, settings, _ := responder(away)
	settings.limit = 1
	settings.counted = 1
	if got, err := r.Respond(context.Background(), "u1", incoming()); got != Limit || err != nil {
		t.Errorf("over the daily limit: %q, %v", got, err)
	}
	if len(settings.claimed) != 0 || len(settings.released) != 1 {
		t.Errorf("claimed %v, released %v; want the claim given back", settings.claimed, settings.released)
	}

	r, settings, outbox := responder(away)
	outbox.err = errors.New("queue down")
	if _, err := r.Respond(context.Background(), "u1", incoming()); err == nil || !strings.Contains(err.Error(), "queue down") {
		t.Errorf("a queue failure: err = %v", err)
	}
	if len(settings.claimed) != 0 {
		t.Errorf("claimed %v after a failed queue", settings.claimed)
	}
}

func TestRespond_ReturnsReadAndClaimFailures(t *testing.T) {
	r, settings, _ := responder(away)
	settings.err = errors.New("table down")
	if _, err := r.Respond(context.Background(), "u1", incoming()); err == nil {
		t.Errorf("a settings failure is not returned")
	}
	r, settings, _ = responder(away)
	settings.claimErr = errors.New("table down")
	if _, err := r.Respond(context.Background(), "u1", incoming()); err == nil {
		t.Errorf("a claim failure is not returned")
	}
}
