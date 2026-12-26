package sesevents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

var sentAt = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

type fakeStore struct {
	sent       map[string]store.SentRecord
	preRecord  store.SentRecord
	states     map[string]store.RecipientState
	recordErr  error
	counted    map[string]store.DomainEvents
	days       []time.Time
	totals     store.DomainEvents
	domain     *routing.Domain
	updates    []store.DomainChange
	updatedBy  store.Actor
	updateErr  error
	delivered  []store.Delivery
	deliverErr error
	// forwardTo is where the user forwards; stops are the calls that asked to end it.
	forwardTo string
	stops     []store.ForwardingStop
	stopErr   error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		sent: map[string]store.SentRecord{
			"01OUT": {
				ID: "01OUT", SESMessageID: "ses-1", UserID: "u-hello", Domain: "company-a.com",
				Recipients: []string{"carol@example.org", "dave@example.org"}, SentAt: sentAt,
			},
		},
		counted: map[string]store.DomainEvents{},
		// Recorded before the sender kept recipients (#20).
		preRecord: store.SentRecord{ID: "01PRE", SESMessageID: "ses-1", UserID: "u-hello"},
		domain:    &routing.Domain{Name: "company-a.com", Status: routing.DomainActive},
	}
}

func (s *fakeStore) GetSent(_ context.Context, id string) (store.SentRecord, bool, error) {
	if id == s.preRecord.ID {
		return s.preRecord, true, nil
	}
	r, ok := s.sent[id]
	return r, ok, nil
}

func (s *fakeStore) RecordDelivery(_ context.Context, userID, id string, states map[string]store.RecipientState) (store.Message, error) {
	if s.recordErr != nil {
		return store.Message{}, s.recordErr
	}
	if s.states == nil {
		s.states = map[string]store.RecipientState{}
	}
	for k, v := range states {
		s.states[userID+"/"+id+"/"+k] = v
	}
	return store.Message{}, nil
}

func (s *fakeStore) CountEvent(_ context.Context, eventID, _ string, day time.Time, c store.DomainEvents) (bool, error) {
	s.days = append(s.days, day)
	if _, seen := s.counted[eventID]; seen {
		return false, nil
	}
	s.counted[eventID] = c
	s.totals.Sent += c.Sent
	s.totals.Bounced += c.Bounced
	s.totals.Complained += c.Complained
	return true, nil
}

func (s *fakeStore) DomainEventTotals(context.Context, string, int) (store.DomainEvents, error) {
	return s.totals, nil
}

func (s *fakeStore) GetDomain(context.Context, string) (*routing.Domain, error) {
	return s.domain, nil
}

func (s *fakeStore) UpdateDomain(_ context.Context, by store.Actor, _ string, c store.DomainChange) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	s.updatedBy = by
	s.updates = append(s.updates, c)
	return nil
}

func (s *fakeStore) Deliver(_ context.Context, d store.Delivery) (store.Delivered, error) {
	if s.deliverErr != nil {
		return store.Delivered{}, s.deliverErr
	}
	s.delivered = append(s.delivered, d)
	return store.Delivered{UID: 1}, nil
}

// StopForwardingTo answers as the store does: the same stop every time.
func (s *fakeStore) StopForwardingTo(_ context.Context, userID, address string, at time.Time, why store.ForwardingStop) (store.Forwarding, bool, error) {
	if s.stopErr != nil || userID != "u-hello" || address != s.forwardTo || !at.Equal(sentAt) {
		return store.Forwarding{}, false, s.stopErr
	}
	s.stops = append(s.stops, why)
	return store.Forwarding{Address: address, Stopped: s.stops[0], UpdatedAt: sentAt.Add(time.Hour)}, true, nil
}

type fakeObjects struct{ keys []string }

func (o *fakeObjects) Put(_ context.Context, key string, _ []byte, _ string) error {
	o.keys = append(o.keys, key)
	return nil
}

func (o *fakeObjects) PutJSON(_ context.Context, key string, _ any) error {
	o.keys = append(o.keys, key)
	return nil
}

type fakeNotifier struct {
	subjects []string
	err      error
}

func (n *fakeNotifier) Notify(_ context.Context, subject, _ string) error {
	n.subjects = append(n.subjects, subject)
	return n.err
}

type fixture struct {
	p        *Processor
	store    *fakeStore
	objects  *fakeObjects
	notifier *fakeNotifier
	logs     *bytes.Buffer
}

func newFixture() fixture {
	f := fixture{store: newFakeStore(), objects: &fakeObjects{}, notifier: &fakeNotifier{}, logs: &bytes.Buffer{}}
	f.p = &Processor{
		Store: f.store, Objects: f.objects, Notifier: f.notifier,
		Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
		Now: func() time.Time { return sentAt.Add(time.Minute) },
	}
	return f
}

// event builds an SES event as EventBridge delivers it.
func event(t *testing.T, eventType string, detail map[string]any) Envelope {
	t.Helper()
	d := map[string]any{
		"eventType": eventType,
		"mail": map[string]any{
			"timestamp":   sentAt.Format(time.RFC3339Nano),
			"messageId":   "ses-1",
			"source":      "hello@company-a.com",
			"destination": []string{"carol@example.org", "dave@example.org"},
			"tags":        map[string][]string{"outbound-id": {"01OUT"}, "ses:configuration-set": {"aws-serverless-mail"}},
			"commonHeaders": map[string]any{
				"subject": "Plans", "messageId": "<01OUT@company-a.com>",
			},
		},
	}
	for k, v := range detail {
		d[k] = v
	}
	raw, err := json.Marshal(map[string]any{
		"id": "eb-" + eventType, "source": "aws.ses", "detail-type": "SES event", "detail": d,
	})
	if err != nil {
		t.Fatal(err)
	}
	var e Envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func bounce(bounceType, subType string) map[string]any {
	return map[string]any{"bounce": map[string]any{
		"bounceType": bounceType, "bounceSubType": subType, "feedbackId": "fb-1",
		"timestamp": sentAt.Add(time.Minute).Format(time.RFC3339Nano),
		"bouncedRecipients": []map[string]string{
			{"emailAddress": "carol@example.org", "status": "5.1.1", "diagnosticCode": "smtp; 550 5.1.1 user unknown"},
		},
	}}
}

func TestProcess_SendCountsTheRecipientsForTheDomain(t *testing.T) {
	f := newFixture()

	if err := f.p.Process(context.Background(), event(t, "Send", map[string]any{"send": map[string]any{}})); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(f.store.counted) != 1 || f.store.totals != (store.DomainEvents{Sent: 2}) {
		t.Errorf("counted %v, totals %+v; want 2 sent", f.store.counted, f.store.totals)
	}
	if len(f.store.states) != 0 || len(f.store.delivered) != 0 {
		t.Error("a send event changed the Sent copy or delivered a report")
	}
}

func TestProcess_DeliveryAndDelayMarkTheSentCopy(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	delivered := event(t, "Delivery", map[string]any{"delivery": map[string]any{
		"timestamp": sentAt.Add(time.Minute).Format(time.RFC3339Nano), "recipients": []string{"carol@example.org"},
		"smtpResponse": "250 2.0.0 OK",
	}})
	delayed := event(t, "DeliveryDelay", map[string]any{"deliveryDelay": map[string]any{
		"timestamp": sentAt.Add(time.Minute).Format(time.RFC3339Nano), "delayType": "MailboxFull",
		"delayedRecipients": []map[string]string{{"emailAddress": "dave@example.org", "status": "4.2.2", "diagnosticCode": "mailbox full"}},
	}})

	for _, e := range []Envelope{delivered, delayed} {
		if err := f.p.Process(ctx, e); err != nil {
			t.Fatalf("Process %s: %v", e.Detail.EventType, err)
		}
	}

	if got := f.store.states["u-hello/01OUT/carol@example.org"]; got.Status != store.DeliveryDelivered || got.Detail != "250 2.0.0 OK" {
		t.Errorf("carol = %+v, want delivered", got)
	}
	if got := f.store.states["u-hello/01OUT/dave@example.org"]; got.Status != store.DeliveryDelayed || got.Detail != "4.2.2 mailbox full" {
		t.Errorf("dave = %+v, want delayed", got)
	}
	if len(f.store.counted) != 0 || len(f.store.delivered) != 0 {
		t.Error("deliveries counted or reported")
	}
}

func TestProcess_APermanentBounceMarksCountsAndReports(t *testing.T) {
	f := newFixture()

	if err := f.p.Process(context.Background(), event(t, "Bounce", bounce("Permanent", "NoEmail"))); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if got := f.store.states["u-hello/01OUT/carol@example.org"]; got.Status != store.DeliveryBounced || !strings.Contains(got.Detail, "user unknown") {
		t.Errorf("carol = %+v, want bounced", got)
	}
	if f.store.totals != (store.DomainEvents{Bounced: 1}) {
		t.Errorf("totals = %+v, want 1 bounce", f.store.totals)
	}
	if len(f.store.delivered) != 1 {
		t.Fatalf("reports delivered = %d, want 1", len(f.store.delivered))
	}
	report := f.store.delivered[0]
	if report.UserID != "u-hello" || report.Folder != routing.FolderInbox || !strings.HasPrefix(report.SESMessageID, "dsn-01OUT-") ||
		report.Message.Subject != "Undeliverable: Plans" {
		t.Errorf("report = %+v", report)
	}
	if strings.Contains(f.logs.String(), "@example.org") || strings.Contains(f.logs.String(), "hello@") {
		t.Errorf("an address reached the logs: %s", f.logs.String())
	}
}

func TestProcess_ASameBounceTwiceIsCountedOnceAndReportedUnderOneID(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	e := event(t, "Bounce", bounce("Permanent", "General"))

	for range 2 {
		if err := f.p.Process(ctx, e); err != nil {
			t.Fatalf("Process: %v", err)
		}
	}

	if f.store.totals.Bounced != 1 {
		t.Errorf("bounces counted = %d, want 1", f.store.totals.Bounced)
	}
	if len(f.store.delivered) != 2 || f.store.delivered[0].SESMessageID != f.store.delivered[1].SESMessageID {
		t.Error("the report ID changed between attempts; the store could not deliver it once")
	}
}

func TestProcess_CountsAndReportsARecipientOnceWhateverTheFeedbackID(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	first := event(t, "Bounce", bounce("Permanent", "General"))
	second := event(t, "Bounce", bounce("Permanent", "General"))
	second.Detail.Bounce.FeedbackID = "fb-replayed"

	for _, e := range []Envelope{first, second} {
		if err := f.p.Process(ctx, e); err != nil {
			t.Fatalf("Process: %v", err)
		}
	}

	if f.store.totals.Bounced != 1 {
		t.Errorf("bounces counted = %d, want carol once", f.store.totals.Bounced)
	}
	if len(f.store.delivered) != 2 || f.store.delivered[0].SESMessageID != f.store.delivered[1].SESMessageID {
		t.Error("a second feedback ID for the same recipient made a second report")
	}
}

func TestProcess_IgnoresRecipientsTheMessageWasNotSentTo(t *testing.T) {
	f := newFixture()
	b := bounce("Permanent", "General")
	b["bounce"].(map[string]any)["bouncedRecipients"] = []map[string]string{
		{"emailAddress": "mallory@example.net", "status": "5.1.1"},
		{"emailAddress": "Carol@Example.org", "status": "5.1.1"},
	}

	if err := f.p.Process(context.Background(), event(t, "Bounce", b)); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if _, ok := f.store.states["u-hello/01OUT/mallory@example.net"]; ok {
		t.Error("a recipient the message was not sent to got a state")
	}
	if _, ok := f.store.states["u-hello/01OUT/carol@example.org"]; !ok {
		t.Error("carol, in another case, got no state")
	}
	if f.store.totals.Bounced != 1 {
		t.Errorf("bounces counted = %d, want 1", f.store.totals.Bounced)
	}
}

func TestProcess_CountsOnTheDayTheSenderRecorded(t *testing.T) {
	f := newFixture()
	e := event(t, "Send", nil)
	e.Detail.Mail.Timestamp = sentAt.Add(30 * 24 * time.Hour)

	if err := f.p.Process(context.Background(), e); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(f.store.days) != 1 || !f.store.days[0].Equal(sentAt) {
		t.Errorf("counted on %v, want the recorded %v", f.store.days, sentAt)
	}
}

func TestProcess_TransientAndSuppressedBouncesAreReportedButNotCounted(t *testing.T) {
	for _, tc := range []struct{ bounceType, subType string }{
		{"Transient", "MailboxFull"},
		{"Permanent", "OnAccountSuppressionList"},
	} {
		t.Run(tc.bounceType+"/"+tc.subType, func(t *testing.T) {
			f := newFixture()
			if err := f.p.Process(context.Background(), event(t, "Bounce", bounce(tc.bounceType, tc.subType))); err != nil {
				t.Fatalf("Process: %v", err)
			}
			if f.store.totals.Bounced != 0 {
				t.Errorf("bounces counted = %d, want 0", f.store.totals.Bounced)
			}
			if len(f.store.delivered) != 1 {
				t.Errorf("reports = %d, want 1", len(f.store.delivered))
			}
		})
	}
}

func TestProcess_AComplaintIsMarkedAndCountedWithoutAReport(t *testing.T) {
	f := newFixture()
	e := event(t, "Complaint", map[string]any{"complaint": map[string]any{
		"feedbackId": "fb-2", "timestamp": sentAt.Add(time.Hour).Format(time.RFC3339Nano),
		"complainedRecipients": []map[string]string{{"emailAddress": "carol@example.org"}},
	}})

	if err := f.p.Process(context.Background(), e); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if got := f.store.states["u-hello/01OUT/carol@example.org"]; got.Status != store.DeliveryComplained {
		t.Errorf("carol = %+v, want complained", got)
	}
	if f.store.totals.Complained != 1 || len(f.store.delivered) != 0 {
		t.Errorf("totals %+v, reports %d; want 1 complaint and no report", f.store.totals, len(f.store.delivered))
	}
}

func TestProcess_ARejectMarksEveryRecipientAndReports(t *testing.T) {
	f := newFixture()
	e := event(t, "Reject", map[string]any{"reject": map[string]any{"reason": "Bad content"}})

	if err := f.p.Process(context.Background(), e); err != nil {
		t.Fatalf("Process: %v", err)
	}

	for _, rcpt := range []string{"carol@example.org", "dave@example.org"} {
		if got := f.store.states["u-hello/01OUT/"+rcpt]; got.Status != store.DeliveryRejected || got.Detail != "Bad content" {
			t.Errorf("%s = %+v, want rejected", rcpt, got)
		}
	}
	if len(f.store.delivered) != 1 || len(f.store.counted) != 0 {
		t.Errorf("reports %d, counted %v; want one report and no count", len(f.store.delivered), f.store.counted)
	}
}

func TestProcess_OtherEventTypesAreIgnored(t *testing.T) {
	f := newFixture()

	if err := f.p.Process(context.Background(), event(t, "Open", nil)); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(f.store.counted)+len(f.store.states)+len(f.store.delivered) != 0 {
		t.Error("an open event changed something")
	}
}

func TestProcess_DropsEventsItCannotTrust(t *testing.T) {
	cases := map[string]func(*Envelope){
		"not from SES":        func(e *Envelope) { e.Source = "custom.app" },
		"no outbound ID":      func(e *Envelope) { e.Detail.Mail.Tags = nil },
		"a bad outbound ID":   func(e *Envelope) { e.Detail.Mail.Tags["outbound-id"] = []string{"a#b"} },
		"another SES message": func(e *Envelope) { e.Detail.Mail.MessageID = "ses-other" },
		"no SES message ID":   func(e *Envelope) { e.Detail.Mail.MessageID = "" },
		"an old unknown send": func(e *Envelope) {
			e.Detail.Mail.Tags["outbound-id"] = []string{"01OLD"}
			e.Detail.Mail.Timestamp = sentAt.Add(-time.Hour)
		},
		"an unknown send from the future": func(e *Envelope) {
			e.Detail.Mail.Tags["outbound-id"] = []string{"01NEW"}
			e.Detail.Mail.Timestamp = sentAt.Add(24 * time.Hour)
		},
		"a record from before events": func(e *Envelope) { e.Detail.Mail.Tags["outbound-id"] = []string{"01PRE"} },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			e := event(t, "Bounce", bounce("Permanent", "General"))
			change(&e)
			err := f.p.Process(context.Background(), e)
			if !errors.Is(err, ErrInvalidEvent) {
				t.Errorf("Process = %v, want ErrInvalidEvent", err)
			}
			if len(f.store.counted)+len(f.store.states)+len(f.store.delivered) != 0 {
				t.Error("an untrusted event changed something")
			}
		})
	}
}

func TestProcess_RetriesWhileTheSenderHasNotCaughtUp(t *testing.T) {
	f := newFixture()
	delivery := map[string]any{"delivery": map[string]any{"recipients": []string{"carol@example.org"}}}
	e := event(t, "Delivery", delivery)
	e.Detail.Mail.Tags["outbound-id"] = []string{"01NEW"}

	if err := f.p.Process(context.Background(), e); !errors.Is(err, ErrNotYet) {
		t.Errorf("Process before SNT# = %v, want ErrNotYet", err)
	}
	f.store.recordErr = store.ErrNoSentCopy
	if err := f.p.Process(context.Background(), event(t, "Delivery", delivery)); !errors.Is(err, ErrNotYet) {
		t.Errorf("Process before the Sent copy = %v, want ErrNotYet", err)
	}
}

func TestProcess_GoesOnWithoutTheSentCopyOnceItIsLateOrGone(t *testing.T) {
	for name, tc := range map[string]struct {
		err error
		now time.Time
	}{
		"never kept": {store.ErrNoSentCopy, sentAt.Add(time.Hour)},
		"moved":      {store.ErrNoSuchMessage, sentAt.Add(time.Minute)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			f.store.recordErr = tc.err
			f.p.Now = func() time.Time { return tc.now }
			if err := f.p.Process(context.Background(), event(t, "Bounce", bounce("Permanent", "General"))); err != nil {
				t.Fatalf("Process = %v, want nil", err)
			}
			if f.store.totals.Bounced != 1 || len(f.store.delivered) != 1 {
				t.Error("the count or the report was lost with the Sent copy")
			}
		})
	}
}

func TestProcess_AFullMailboxSkipsTheReport(t *testing.T) {
	f := newFixture()
	f.store.deliverErr = store.ErrQuotaExceeded

	if err := f.p.Process(context.Background(), event(t, "Bounce", bounce("Permanent", "General"))); err != nil {
		t.Errorf("Process = %v, want nil", err)
	}
	f.store.deliverErr = errors.New("table down")
	if err := f.p.Process(context.Background(), event(t, "Bounce", bounce("Permanent", "General"))); err == nil {
		t.Error("Process with the table down = nil, want an error to retry")
	}
}

func TestProcess_PausesSendingOverTheBounceRateOnce(t *testing.T) {
	f := newFixture()
	// The fixture counts the event itself: this bounce is the one that reaches the limit.
	f.store.totals = store.DomainEvents{Sent: minRateVolume, Bounced: minBounces - 1}
	ctx := context.Background()

	if err := f.p.Process(ctx, event(t, "Bounce", bounce("Permanent", "General"))); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(f.store.updates) != 1 {
		t.Fatalf("domain updates = %d, want 1", len(f.store.updates))
	}
	u := f.store.updates[0]
	// Only sending stops: the domain keeps its status, so it still receives mail and its users sign in.
	if u.Status != nil || u.SendingPaused == nil || !*u.SendingPaused || u.ExpectStatus != routing.DomainActive || f.store.updatedBy != platformActor() {
		t.Errorf("update = %+v by %+v", u, f.store.updatedBy)
	}
	// The operator's notice names the product and the domain.
	if len(f.notifier.subjects) != 1 || f.notifier.subjects[0] != "Paravion: sending paused for company-a.com" {
		t.Errorf("notices = %v", f.notifier.subjects)
	}

	f.store.domain = &routing.Domain{Name: "company-a.com", Status: routing.DomainActive, SendingPaused: true}
	e := event(t, "Bounce", bounce("Permanent", "General"))
	e.Detail.Bounce.FeedbackID = "fb-other"
	if err := f.p.Process(ctx, e); err != nil {
		t.Fatalf("Process again: %v", err)
	}
	if len(f.store.updates) != 1 || len(f.notifier.subjects) != 1 {
		t.Error("a paused domain was paused or announced again")
	}
}

func TestProcess_DoesNotJudgeASmallVolumeALowRateOrAFewFailures(t *testing.T) {
	for name, totals := range map[string]store.DomainEvents{
		"small volume":      {Sent: minRateVolume - 2, Bounced: 50},
		"low rate":          {Sent: 1000, Bounced: 10, Complained: 1},
		"one complaint":     {Sent: minRateVolume, Complained: 1},
		"two complaints":    {Sent: minRateVolume, Complained: 2},
		"a few bad bounces": {Sent: minRateVolume, Bounced: minBounces - 2},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			f.store.totals = totals
			if err := f.p.Process(context.Background(), event(t, "Bounce", bounce("Permanent", "General"))); err != nil {
				t.Fatalf("Process: %v", err)
			}
			if len(f.store.updates) != 0 {
				t.Error("sending paused")
			}
		})
	}
}

func TestProcess_PausesOverTheComplaintRateAndSurvivesANoticeFailure(t *testing.T) {
	f := newFixture()
	f.store.totals = store.DomainEvents{Sent: 1000, Complained: 2}
	f.notifier.err = errors.New("sns down")
	e := event(t, "Complaint", map[string]any{"complaint": map[string]any{
		"feedbackId": "fb-3", "complainedRecipients": []map[string]string{{"emailAddress": "carol@example.org"}},
	}})

	if err := f.p.Process(context.Background(), e); err != nil {
		t.Fatalf("Process = %v, want nil: sending is paused", err)
	}

	if len(f.store.updates) != 1 {
		t.Error("sending not paused at 3 complaints in 1000")
	}
	if !strings.Contains(f.logs.String(), "notice") {
		t.Error("the failed notice was not logged")
	}
}

func TestProcess_ALostRaceOnTheDomainIsNotAnError(t *testing.T) {
	f := newFixture()
	f.store.totals = store.DomainEvents{Sent: 100, Bounced: 20}
	f.store.updateErr = store.ErrDomainChanged

	if err := f.p.Process(context.Background(), event(t, "Bounce", bounce("Permanent", "General"))); err != nil {
		t.Errorf("Process = %v, want nil", err)
	}
	if len(f.notifier.subjects) != 0 {
		t.Error("announced a pause that did not happen")
	}
}
