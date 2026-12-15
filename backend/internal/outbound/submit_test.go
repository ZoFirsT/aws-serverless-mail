package outbound

import (
	"bytes"
	"context"
	"errors"
	"net/mail"
	"reflect"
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
