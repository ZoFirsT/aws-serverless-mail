package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
)

func draft(userID, id string, size int64) Delivery {
	return Delivery{
		UserID: userID, SESMessageID: "draft-" + id, BlobKey: "drafts/" + id, Size: size,
		InternalDate: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC),
		Message: &mailparse.Message{
			MessageID: "draft-" + id + "@company-a.com", Subject: "Plans " + id,
			From: []mailparse.Address{{Email: "bob@company-a.com"}}, Text: "draft " + id, Snippet: "draft " + id,
		},
	}
}

func TestSaveDraft_StoresANewDraftReadAndMarked(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()

	saved, err := s.SaveDraft(ctx, draft(uid, "d1", 300), 0)

	if err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if saved.UID != 1 || saved.Replaced != nil {
		t.Errorf("saved = %+v, want UID 1 replacing nothing", saved)
	}
	m, err := s.GetMessage(ctx, uid, "drafts", 1)
	if err != nil {
		t.Fatalf("GetMessage: %v", err)
	}
	if !slices.Equal(m.Flags, []string{`\Draft`, `\Seen`}) || m.Subject != "Plans d1" {
		t.Errorf("draft = %+v, want flags [\\Draft \\Seen]", m)
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#drafts", "unseen"); got != "0" {
		t.Errorf("drafts unseen = %s, want 0", got)
	}
}

func TestSaveDraft_ReplacesTheOldDraftInOneChange(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	if _, err := s.SaveDraft(ctx, draft(uid, "d1", 300), 0); err != nil {
		t.Fatalf("first save: %v", err)
	}
	before := stateModSeq(t, client, s.table, uid)

	saved, err := s.SaveDraft(ctx, draft(uid, "d2", 500), 1)

	if err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if saved.UID != 2 || saved.ModSeq != before+2 {
		t.Errorf("saved = %+v, want UID 2 at modseq %d", saved, before+2)
	}
	if saved.Replaced == nil || saved.Replaced.BlobKey != "drafts/d1" || saved.Replaced.SESMessageID != "draft-d1" {
		t.Errorf("replaced = %+v, want the first draft", saved.Replaced)
	}
	if getItem(t, client, s.table, "USR#"+uid, "MSG#drafts#0000000001") != nil {
		t.Error("the old draft is still there")
	}
	if getItem(t, client, s.table, "USR#"+uid, "TMB#"+pad(before+1)) == nil {
		t.Error("no tombstone for the old draft")
	}
	// Two inbox messages of 1000 bytes, and the new draft.
	if got := counter(t, client, s.table, "USR#"+uid, "#STATE", "usedBytes"); got != "2500" {
		t.Errorf("usedBytes = %s, want 2500", got)
	}
	for attr, want := range map[string]string{"total": "1", "sizeBytes": "500", "lastUid": "2"} {
		if got := counter(t, client, s.table, "USR#"+uid, "FLD#drafts", attr); got != want {
			t.Errorf("drafts %s = %s, want %s", attr, got, want)
		}
	}
	if got := counter(t, client, s.table, "BLOB#drafts/d1", "#", "refs"); got != "0" {
		t.Errorf("old blob refs = %s, want 0", got)
	}
}

func TestSaveDraft_ReplacesOnlyADraft(t *testing.T) {
	s, _, uid := mailbox(t)
	ctx := context.Background()
	// A received message moved to Drafts is not a draft.
	if _, err := s.MoveMessage(ctx, uid, "inbox", 1, "drafts"); err != nil {
		t.Fatalf("MoveMessage: %v", err)
	}

	_, err := s.SaveDraft(ctx, draft(uid, "d1", 300), 1)

	if !errors.Is(err, ErrNoSuchMessage) {
		t.Errorf("SaveDraft over a received message = %v, want ErrNoSuchMessage", err)
	}
	if _, err := s.SaveDraft(ctx, draft(uid, "d2", 300), 9); !errors.Is(err, ErrNoSuchMessage) {
		t.Errorf("SaveDraft over a missing draft = %v, want ErrNoSuchMessage", err)
	}
}

func TestSaveDraft_KeepsToTheQuota(t *testing.T) {
	s, client, _ := mailbox(t)
	ctx := context.Background()
	user := mustCreateUser(t, s, "carol@company-a.com", 1000)
	if _, err := s.SaveDraft(ctx, draft(user.ID, "d1", 600), 0); err != nil {
		t.Fatalf("first save: %v", err)
	}

	_, err := s.SaveDraft(ctx, draft(user.ID, "d2", 1100), 1)

	if !errors.Is(err, ErrQuotaExceeded) {
		t.Errorf("a draft over the quota = %v, want ErrQuotaExceeded", err)
	}
	// A larger draft that still fits, once the old one's space is given back.
	if _, err := s.SaveDraft(ctx, draft(user.ID, "d3", 900), 1); err != nil {
		t.Errorf("a draft within the quota: %v", err)
	}
	if got := counter(t, client, s.table, "USR#"+user.ID, "#STATE", "usedBytes"); got != "900" {
		t.Errorf("usedBytes = %s, want 900", got)
	}
}

func TestSaveDraft_RefusesABadDelivery(t *testing.T) {
	s, _, uid := mailbox(t)
	d := draft(uid, "d1", 300)
	d.BlobKey = ""

	if _, err := s.SaveDraft(context.Background(), d, 1); !errors.Is(err, ErrInvalidDelivery) {
		t.Errorf("SaveDraft = %v, want ErrInvalidDelivery", err)
	}
}

func TestDiscardDraft_DeletesTheDraftForGood(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	if _, err := s.SaveDraft(ctx, draft(uid, "d1", 300), 0); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	gone, err := s.DiscardDraft(ctx, uid, 1)

	if err != nil {
		t.Fatalf("DiscardDraft: %v", err)
	}
	if gone.BlobKey != "drafts/d1" || gone.SESMessageID != "draft-d1" {
		t.Errorf("discarded = %+v, want the draft", gone)
	}
	if getItem(t, client, s.table, "USR#"+uid, "MSG#drafts#0000000001") != nil {
		t.Error("the draft is still there")
	}
	if got := counter(t, client, s.table, "USR#"+uid, "#STATE", "usedBytes"); got != "2000" {
		t.Errorf("usedBytes = %s, want 2000", got)
	}
	if _, err := s.DiscardDraft(ctx, uid, 1); !errors.Is(err, ErrNoSuchMessage) {
		t.Errorf("a second discard = %v, want ErrNoSuchMessage", err)
	}
}

func TestDiscardDraft_LeavesAReceivedMessageAlone(t *testing.T) {
	s, _, uid := mailbox(t)
	ctx := context.Background()
	if _, err := s.MoveMessage(ctx, uid, "inbox", 1, "drafts"); err != nil {
		t.Fatalf("MoveMessage: %v", err)
	}

	if _, err := s.DiscardDraft(ctx, uid, 1); !errors.Is(err, ErrNoSuchMessage) {
		t.Errorf("DiscardDraft of a received message = %v, want ErrNoSuchMessage", err)
	}
}

func TestSaveDraft_AStaleReplaceReplacesTheNewestDraft(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	if _, err := s.SaveDraft(ctx, draft(uid, "d1", 300), 0); err != nil {
		t.Fatalf("first save: %v", err)
	}
	// Two saves that both replace draft 1: a retry whose first try went in, or two tabs.
	if _, err := s.SaveDraft(ctx, draft(uid, "d2", 300), 1); err != nil {
		t.Fatalf("second save: %v", err)
	}

	saved, err := s.SaveDraft(ctx, draft(uid, "d3", 300), 1)

	if err != nil {
		t.Fatalf("stale save: %v", err)
	}
	if saved.UID != 3 || saved.Replaced == nil || saved.Replaced.UID != 2 {
		t.Errorf("saved = %+v, want UID 3 in place of draft 2", saved)
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#drafts", "total"); got != "1" {
		t.Errorf("drafts total = %s, want 1", got)
	}
	// Discarding by the first UID finds the newest draft too.
	if gone, err := s.DiscardDraft(ctx, uid, 1); err != nil || gone.UID != 3 {
		t.Errorf("DiscardDraft(1) = %+v, %v; want draft 3 gone", gone, err)
	}
}

func TestSaveDraft_ConcurrentSavesOfOneDraftLeaveOneDraft(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	if _, err := s.SaveDraft(ctx, draft(uid, "d0", 300), 0); err != nil {
		t.Fatalf("first save: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.SaveDraft(ctx, draft(uid, "c"+strconv.Itoa(i), 300), 1)
		}()
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("save %d: %v", i, err)
		}
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#drafts", "total"); got != "1" {
		t.Errorf("drafts total = %s, want 1", got)
	}
}

func TestSaveDraft_ReplacingAnUnreadDraftKeepsTheUnreadCount(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	if _, err := s.SaveDraft(ctx, draft(uid, "d1", 300), 0); err != nil {
		t.Fatalf("first save: %v", err)
	}
	if _, err := s.SetFlags(ctx, uid, "drafts", 1, FlagChange{Seen: boolP(false)}); err != nil {
		t.Fatalf("SetFlags: %v", err)
	}

	if _, err := s.SaveDraft(ctx, draft(uid, "d2", 300), 1); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	if got := counter(t, client, s.table, "USR#"+uid, "FLD#drafts", "unseen"); got != "0" {
		t.Errorf("drafts unseen = %s, want 0", got)
	}
}
