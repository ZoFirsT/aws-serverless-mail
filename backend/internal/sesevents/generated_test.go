package sesevents

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// sentKind makes the fixture's message one the platform sent for the user, to
// one address.
func (f *fixture) sentKind(kind store.SentKind) {
	rec := f.store.sent["01OUT"]
	rec.Kind, rec.Recipients = kind, []string{"carol@example.org"}
	f.store.sent["01OUT"] = rec
	f.store.forwardTo = "carol@example.org"
	// There is no Sent copy to find, however long one waits.
	f.store.recordErr = store.ErrNoSentCopy
}

func complaint() map[string]any {
	return map[string]any{"complaint": map[string]any{
		"feedbackId": "fb-2", "timestamp": sentAt.Add(time.Minute).Format(time.RFC3339Nano),
		"complainedRecipients": []map[string]string{{"emailAddress": "carol@example.org"}},
	}}
}

func TestProcess_MailNoUserWroteIsCountedButNotMarkedOrReported(t *testing.T) {
	delivery := map[string]any{"delivery": map[string]any{"recipients": []string{"carol@example.org"}}}
	for _, kind := range []store.SentKind{store.SentReply, store.SentCode} {
		f := newFixture()
		f.sentKind(kind)
		for name, detail := range map[string]map[string]any{"Delivery": delivery, "Bounce": bounce("Permanent", "NoEmail")} {
			if err := f.p.Process(context.Background(), event(t, name, detail)); err != nil {
				t.Errorf("%s of a %s: %v; want it done at once, not waiting for a Sent copy", name, kind, err)
			}
		}
		if f.store.totals.Bounced != 1 {
			t.Errorf("%s: bounces counted = %d, want 1", kind, f.store.totals.Bounced)
		}
		if len(f.store.delivered) != 0 || len(f.store.stops) != 0 {
			t.Errorf("%s: reports %d, stops %v; want neither", kind, len(f.store.delivered), f.store.stops)
		}
	}
}

func TestProcess_ABounceFromADeadForwardingAddressTurnsForwardingOff(t *testing.T) {
	for _, c := range []struct {
		name, eventType string
		detail          map[string]any
		status          string
		want            store.ForwardingStop
	}{
		{"no such address", "Bounce", bounce("Permanent", "NoEmail"), "", store.ForwardingRefused},
		{"on the suppression list", "Bounce", bounce("Permanent", "OnAccountSuppressionList"), "", store.ForwardingRefused},
		{"no such user, said by its status", "Bounce", bounce("Permanent", "General"), "5.1.1", store.ForwardingRefused},
		{"a mailbox turned off", "Bounce", bounce("Permanent", "General"), "5.2.1", store.ForwardingRefused},
		{"a domain that takes no mail", "Bounce", bounce("Permanent", "General"), "5.1.10", store.ForwardingRefused},
		{"reported as spam", "Complaint", complaint(), "", store.ForwardingComplained},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture()
			f.sentKind(store.SentForward)
			e := event(t, c.eventType, c.detail)
			if c.status != "" {
				e.Detail.Bounce.BouncedRecipients[0].Status = c.status
			}

			for range 2 {
				if err := f.p.Process(context.Background(), e); err != nil {
					t.Fatalf("Process: %v", err)
				}
			}

			if len(f.store.stops) == 0 || f.store.stops[0] != c.want {
				t.Fatalf("stops = %v, want %q", f.store.stops, c.want)
			}
			if len(f.store.delivered) != 2 || f.store.delivered[0].SESMessageID != f.store.delivered[1].SESMessageID {
				t.Fatalf("notices = %+v; want one, under the same ID each time", f.store.delivered)
			}
			notice := f.store.delivered[0]
			if notice.UserID != "u-hello" || notice.Message.Subject != "Forwarding has stopped" ||
				!strings.Contains(notice.Message.Text, "carol@example.org") {
				t.Errorf("notice = %+v", notice.Message)
			}
			if strings.Contains(f.logs.String(), "@") {
				t.Errorf("an address reached the logs: %s", f.logs)
			}
		})
	}
}

// TestProcess_ARefusedCopyDoesNotTurnForwardingOff: the address is fine, and
// refused this one message or cannot take it now.
func TestProcess_ARefusedCopyDoesNotTurnForwardingOff(t *testing.T) {
	for name, c := range map[string]struct{ bounceType, subType, status string }{
		"looks like spam": {"Permanent", "General", "5.7.1"},
		// 5.1.7 and 5.1.8 are about the sender's address, not this one.
		"a sender it does not like":   {"Permanent", "General", "5.1.8"},
		"a sender address it refuses": {"Permanent", "General", "5.1.7"},
		"mailbox full":                {"Transient", "MailboxFull", "4.2.2"},
		"over quota":                  {"Permanent", "General", "5.2.2"},
		"greylisted":                  {"Transient", "General", "4.1.1"},
	} {
		f := newFixture()
		f.sentKind(store.SentForward)
		e := event(t, "Bounce", bounce(c.bounceType, c.subType))
		e.Detail.Bounce.BouncedRecipients[0].Status = c.status

		if err := f.p.Process(context.Background(), e); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if len(f.store.stops) != 0 || len(f.store.delivered) != 0 {
			t.Errorf("%s: stops %v, notices %d; want forwarding left on", name, f.store.stops, len(f.store.delivered))
		}
	}
}

func TestProcess_AForwardThatIsNotTheUsersAddressAnyMoreStopsNothing(t *testing.T) {
	f := newFixture()
	f.sentKind(store.SentForward)
	f.store.forwardTo = "new@example.org"

	if err := f.p.Process(context.Background(), event(t, "Bounce", bounce("Permanent", "NoEmail"))); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if len(f.store.delivered) != 0 {
		t.Errorf("notices = %d, want none", len(f.store.delivered))
	}

	busy := errors.New("table busy")
	f.store.stopErr = busy
	if err := f.p.Process(context.Background(), event(t, "Bounce", bounce("Permanent", "NoEmail"))); !errors.Is(err, busy) {
		t.Errorf("Process = %v, want the store's error, to try again", err)
	}
}
