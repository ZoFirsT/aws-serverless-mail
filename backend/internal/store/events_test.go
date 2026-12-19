package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

// sentMessage stores the Sent copy of outbound message out1 for a new user,
// as the sender does.
func sentMessage(t *testing.T) (*Store, *dynamodb.Client, string) {
	t.Helper()
	const id = "out1"
	s, client, user := mailbox(t)
	d := delivery(user, id, "<"+id+"@company-a.com>")
	d.Folder, d.Seen, d.Copy = "sent", true, "sent"
	d.BlobKey = "outbound/" + id
	if _, err := s.Deliver(context.Background(), d); err != nil {
		t.Fatalf("Deliver Sent copy: %v", err)
	}
	return s, client, user
}

func TestMarkSent_RecordsWhoSentItToWhomAndWhen(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	in := SentRecord{
		ID: "out1", SESMessageID: "ses-1", UserID: "u1", Domain: "company-a.com",
		Recipients: []string{"carol@example.org", "dave@example.org"}, Kind: SentForward,
	}

	if err := s.MarkSent(ctx, in); err != nil {
		t.Fatalf("MarkSent: %v", err)
	}
	got, found, err := s.GetSent(ctx, "out1")

	want := in
	want.SentAt = now
	if err != nil || !found || !reflect.DeepEqual(got, want) {
		t.Errorf("GetSent = %+v, %v, %v; want %+v", got, found, err, want)
	}
	if sesID, _ := s.SentAs(ctx, "out1"); sesID != "ses-1" {
		t.Errorf("SentAs = %q, want ses-1", sesID)
	}
	if _, found, err := s.GetSent(ctx, "out2"); found || err != nil {
		t.Errorf("GetSent of an unknown ID = %v, %v; want not found", found, err)
	}
}

func TestMarkSent_RejectsBadRecords(t *testing.T) {
	s, _ := newTestStore(t)
	good := SentRecord{ID: "out1", SESMessageID: "ses-1", UserID: "u1", Domain: "d", Recipients: []string{"a@b.co"}}
	cases := map[string]func(*SentRecord){
		"a hash in the ID":  func(r *SentRecord) { r.ID = "a#b" },
		"no SES message ID": func(r *SentRecord) { r.SESMessageID = "" },
		"no recipients":     func(r *SentRecord) { r.Recipients = nil },
		"too many":          func(r *SentRecord) { r.Recipients = make([]string, maxSentRecipients+1) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			r := good
			change(&r)
			if err := s.MarkSent(context.Background(), r); !errors.Is(err, ErrInvalidKey) {
				t.Errorf("MarkSent = %v, want ErrInvalidKey", err)
			}
		})
	}
}

func TestRecordDelivery_SetsRecipientStatesAndBumpsTheModSeq(t *testing.T) {
	s, client, user := sentMessage(t)
	ctx := context.Background()
	before := stateModSeq(t, client, s.table, user)
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	msg, err := s.RecordDelivery(ctx, user, "out1", map[string]RecipientState{
		"carol@example.org": {Status: DeliveryDelivered, At: at},
		"dave@example.org":  {Status: DeliveryBounced, At: at, Detail: "5.1.1 user unknown"},
	})

	if err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	if msg.Folder != "sent" || msg.ModSeq != before+1 {
		t.Errorf("message = folder %q modseq %d, want sent and %d", msg.Folder, msg.ModSeq, before+1)
	}
	stored, err := s.GetMessage(ctx, user, "sent", msg.UID)
	if err != nil {
		t.Fatalf("GetMessage: %v", err)
	}
	if got := stored.Delivery["dave@example.org"]; got.Status != DeliveryBounced || got.Detail != "5.1.1 user unknown" || !got.At.Equal(at) {
		t.Errorf("dave = %+v, want bounced with its detail", got)
	}
	if got := stored.Delivery["carol@example.org"].Status; got != DeliveryDelivered {
		t.Errorf("carol = %q, want delivered", got)
	}
	if stateModSeq(t, client, s.table, user) != before+1 {
		t.Error("the user's modseq did not move with the message's")
	}
}

func TestRecordDelivery_KeepsTheStrongerStateAndWritesNothingForNoChange(t *testing.T) {
	s, client, user := sentMessage(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	if _, err := s.RecordDelivery(ctx, user, "out1", map[string]RecipientState{
		"carol@example.org": {Status: DeliveryComplained, At: at},
	}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	modseq := stateModSeq(t, client, s.table, user)

	// A delivery that arrives after the complaint does not undo it.
	msg, err := s.RecordDelivery(ctx, user, "out1", map[string]RecipientState{
		"carol@example.org": {Status: DeliveryDelivered, At: at.Add(time.Minute)},
	})

	if err != nil || msg.Delivery["carol@example.org"].Status != DeliveryComplained {
		t.Errorf("RecordDelivery = %+v, %v; want carol still complained", msg.Delivery, err)
	}
	if stateModSeq(t, client, s.table, user) != modseq {
		t.Error("a change to nothing bumped the modseq")
	}
}

func TestRecordDelivery_CutsALongDetail(t *testing.T) {
	s, _, user := sentMessage(t)
	long := make([]byte, 1000)
	for i := range long {
		long[i] = 'x'
	}

	msg, err := s.RecordDelivery(context.Background(), user, "out1", map[string]RecipientState{
		"carol@example.org": {Status: DeliveryBounced, At: time.Now(), Detail: string(long) + "\r\nend"},
	})

	if err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	if got := msg.Delivery["carol@example.org"].Detail; len(got) > maxDeliveryDetailBytes {
		t.Errorf("detail is %d bytes, want at most %d", len(got), maxDeliveryDetailBytes)
	}
}

func TestRecordDelivery_ErrorsWhenTheCopyIsMissingOrMoved(t *testing.T) {
	s, _, user := sentMessage(t)
	ctx := context.Background()
	state := map[string]RecipientState{"carol@example.org": {Status: DeliveryDelivered, At: time.Now()}}

	if _, err := s.RecordDelivery(ctx, user, "out2", state); !errors.Is(err, ErrNoSentCopy) {
		t.Errorf("RecordDelivery of an unknown message = %v, want ErrNoSentCopy", err)
	}
	if _, err := s.MoveMessage(ctx, user, "sent", 1, "archive"); err != nil {
		t.Fatalf("MoveMessage: %v", err)
	}
	if _, err := s.RecordDelivery(ctx, user, "out1", state); !errors.Is(err, ErrNoSuchMessage) {
		t.Errorf("RecordDelivery of a moved copy = %v, want ErrNoSuchMessage", err)
	}
}

func TestRecordDelivery_RejectsBadInput(t *testing.T) {
	s, _, user := sentMessage(t)
	ctx := context.Background()
	cases := map[string]map[string]RecipientState{
		"no recipients":  {},
		"unknown status": {"carol@example.org": {Status: "lost", At: time.Now()}},
		"empty address":  {"": {Status: DeliveryDelivered, At: time.Now()}},
	}
	for name, states := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := s.RecordDelivery(ctx, user, "out1", states); !errors.Is(err, ErrInvalidChange) {
				t.Errorf("RecordDelivery = %v, want ErrInvalidChange", err)
			}
		})
	}
	if _, err := s.RecordDelivery(ctx, "a#b", "out1", map[string]RecipientState{
		"carol@example.org": {Status: DeliveryDelivered, At: time.Now()},
	}); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("RecordDelivery with a bad user = %v, want ErrInvalidKey", err)
	}
}

func TestCountEvent_CountsEachEventOnceAndSumsTheWindow(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	for _, e := range []struct {
		id  string
		day time.Time
		c   DomainEvents
	}{
		{"e1", now, DomainEvents{Sent: 10}},
		{"e2", now.Add(-24 * time.Hour), DomainEvents{Sent: 5, Bounced: 2}},
		{"e3", now, DomainEvents{Complained: 1}},
		{"e4", now.Add(-10 * 24 * time.Hour), DomainEvents{Sent: 100, Bounced: 50}}, // outside the window
	} {
		counted, err := s.CountEvent(ctx, e.id, "company-a.com", e.day, e.c)
		if err != nil || !counted {
			t.Fatalf("CountEvent %s = %v, %v", e.id, counted, err)
		}
	}

	again, err := s.CountEvent(ctx, "e1", "company-a.com", now, DomainEvents{Sent: 10})
	if err != nil || again {
		t.Errorf("CountEvent of a seen event = %v, %v; want not counted", again, err)
	}
	got, err := s.DomainEventTotals(ctx, "company-a.com", 7)

	want := DomainEvents{Sent: 15, Bounced: 2, Complained: 1}
	if err != nil || got != want {
		t.Errorf("DomainEventTotals = %+v, %v; want %+v", got, err, want)
	}
}

func TestCountEvent_RejectsBadInput(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	if _, err := s.CountEvent(ctx, "", "company-a.com", time.Now(), DomainEvents{Sent: 1}); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("CountEvent without an ID = %v, want ErrInvalidKey", err)
	}
	if _, err := s.CountEvent(ctx, "e1", "a#b", time.Now(), DomainEvents{Sent: 1}); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("CountEvent with a bad domain = %v, want ErrInvalidKey", err)
	}
	if _, err := s.CountEvent(ctx, "e1", "company-a.com", time.Now(), DomainEvents{Sent: -1}); !errors.Is(err, ErrInvalidChange) {
		t.Errorf("CountEvent with a negative count = %v, want ErrInvalidChange", err)
	}
	if _, err := s.DomainEventTotals(ctx, "company-a.com", 0); !errors.Is(err, ErrInvalidChange) {
		t.Errorf("DomainEventTotals over 0 days = %v, want ErrInvalidChange", err)
	}
}
