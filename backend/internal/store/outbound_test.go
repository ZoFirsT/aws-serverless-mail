package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestDeliver_ASeenCopyIsNotCountedUnread(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user := mustCreateUser(t, s, "bob@company-a.com", 0)
	d := delivery(user.ID, "out-1", "m1@company-a.com")
	d.Folder, d.Seen = "sent", true

	if _, err := s.Deliver(ctx, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	folder := getItem(t, client, s.table, "USR#"+user.ID, "FLD#sent")
	if number(t, folder, "total") != "1" || number(t, folder, "unseen") != "0" {
		t.Errorf("sent folder = %v, want total 1 and unseen 0", folder)
	}
	msg := getItem(t, client, s.table, "USR#"+user.ID, "MSG#sent#0000000001")
	flags, _ := msg["flags"].(*types.AttributeValueMemberSS)
	if flags == nil || len(flags.Value) != 1 || flags.Value[0] != `\Seen` {
		t.Errorf("flags = %v, want [\\Seen]", msg["flags"])
	}
}

func TestDeliver_ASecondCopyInTheSameMailboxIsNotADuplicate(t *testing.T) {
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	ctx := context.Background()
	user := mustCreateUser(t, s, "bob@company-a.com", 0)
	inbox := delivery(user.ID, "out-1", "m1@company-a.com")
	sent := inbox
	sent.Folder, sent.Seen, sent.Copy = "sent", true, "sent"

	if _, err := s.Deliver(ctx, inbox); err != nil {
		t.Fatalf("Deliver inbox: %v", err)
	}
	got, err := s.Deliver(ctx, sent)
	if err != nil || got.Duplicate {
		t.Fatalf("Deliver sent copy = %+v, %v; want a new copy", got, err)
	}
	again, err := s.Deliver(ctx, sent)

	if err != nil || !again.Duplicate {
		t.Errorf("Deliver sent copy again = %+v, %v; want Duplicate", again, err)
	}
	if getItem(t, client, s.table, "USR#"+user.ID, "MSG#sent#0000000001") == nil {
		t.Error("sent copy missing")
	}
}

func TestDeliver_RejectsACopyNameWithAHash(t *testing.T) {
	s, _ := newTestStore(t)
	d := delivery("u1", "out-1", "m1@company-a.com")
	d.Copy = "a#b"

	if _, err := s.Deliver(context.Background(), d); !errors.Is(err, ErrInvalidDelivery) {
		t.Errorf("Deliver = %v, want ErrInvalidDelivery", err)
	}
}

func TestCountSend_StopsAtTheDailyLimits(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	limits := SendLimits{PerUser: 5, PerDomain: 8}

	if err := s.CountSend(ctx, "u1", "company-a.com", 3, limits); err != nil {
		t.Fatalf("first CountSend: %v", err)
	}
	if err := s.CountSend(ctx, "u1", "company-a.com", 2, limits); err != nil {
		t.Fatalf("CountSend up to the user limit: %v", err)
	}
	if err := s.CountSend(ctx, "u1", "company-a.com", 1, limits); !errors.Is(err, ErrSendLimit) {
		t.Errorf("CountSend past the user limit = %v, want ErrSendLimit", err)
	}
	if err := s.CountSend(ctx, "u2", "company-a.com", 3, limits); err != nil {
		t.Fatalf("another user, within the domain limit: %v", err)
	}
	if err := s.CountSend(ctx, "u3", "company-a.com", 1, limits); !errors.Is(err, ErrSendLimit) {
		t.Errorf("CountSend past the domain limit = %v, want ErrSendLimit", err)
	}

	day := s.now().UTC().Format(time.DateOnly)
	user := getItem(t, client, s.table, "SNDC#USR#u1", day)
	if number(t, user, "count") != "5" {
		t.Errorf("user count = %v, want 5 (a refused send counts nothing)", user)
	}
	if _, ok := user["expiresAt"].(*types.AttributeValueMemberN); !ok {
		t.Errorf("user counter has no expiresAt: %v", user)
	}
	if got := number(t, getItem(t, client, s.table, "SNDC#DOM#company-a.com", day), "count"); got != "8" {
		t.Errorf("domain count = %s, want 8", got)
	}
}

func TestCountSend_RefusesMoreThanALimitAtOnceAndBadInput(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	limits := SendLimits{PerUser: 5, PerDomain: 8}

	if err := s.CountSend(ctx, "u1", "company-a.com", 6, limits); !errors.Is(err, ErrSendLimit) {
		t.Errorf("CountSend over the limit at once = %v, want ErrSendLimit", err)
	}
	for _, bad := range []struct {
		user, domain string
		n            int
	}{{"", "company-a.com", 1}, {"u1", "a#b", 1}, {"u1", "company-a.com", 0}} {
		if err := s.CountSend(ctx, bad.user, bad.domain, bad.n, limits); err == nil || errors.Is(err, ErrSendLimit) {
			t.Errorf("CountSend(%q, %q, %d) = %v, want an input error", bad.user, bad.domain, bad.n, err)
		}
	}
}

func TestMarkSent_RemembersTheSESMessage(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	id, err := s.SentAs(ctx, "out-1")
	if err != nil || id != "" {
		t.Fatalf("SentAs before = %q, %v; want empty", id, err)
	}
	if err := s.MarkSent(ctx, SentRecord{ID: "out-1", SESMessageID: "ses-123", UserID: "u1", Domain: "company-a.com", Recipients: []string{"a@b.co"}}); err != nil {
		t.Fatalf("MarkSent: %v", err)
	}
	id, err = s.SentAs(ctx, "out-1")

	if err != nil || id != "ses-123" {
		t.Errorf("SentAs after = %q, %v; want ses-123", id, err)
	}
}

func TestRefundSend_GivesTheCountBack(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	limits := SendLimits{PerUser: 5, PerDomain: 8}
	if err := s.CountSend(ctx, "u1", "company-a.com", 5, limits); err != nil {
		t.Fatalf("CountSend: %v", err)
	}

	if err := s.RefundSend(ctx, "u1", "company-a.com", 3); err != nil {
		t.Fatalf("RefundSend: %v", err)
	}

	day := s.now().UTC().Format(time.DateOnly)
	if got := number(t, getItem(t, client, s.table, "SNDC#USR#u1", day), "count"); got != "2" {
		t.Errorf("user count = %s, want 2", got)
	}
	if err := s.CountSend(ctx, "u1", "company-a.com", 3, limits); err != nil {
		t.Errorf("CountSend after the refund: %v", err)
	}
	if err := s.RefundSend(ctx, "", "company-a.com", 1); err == nil {
		t.Error("RefundSend accepted an empty user")
	}
}
