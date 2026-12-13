package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func deliverN(t *testing.T, s *Store, userID string, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("%s-ses-%d", userID, i)
		if _, err := s.Deliver(context.Background(), delivery(userID, id, "<"+id+"@example.com>")); err != nil {
			t.Fatalf("Deliver(%s): %v", id, err)
		}
	}
}

func TestListFolders_ReturnsTheSystemFoldersInOrderWithCounts(t *testing.T) {
	s, _ := newTestStore(t)
	user := createTestUser(t, s, "alice@company-a.com")
	deliverN(t, s, user.ID, 2)

	folders, err := s.ListFolders(context.Background(), user.ID)

	if err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	var ids []string
	for _, f := range folders {
		ids = append(ids, f.ID)
	}
	if fmt.Sprint(ids) != "[inbox sent drafts junk trash archive]" {
		t.Fatalf("folder IDs = %v, want the system folders in order", ids)
	}
	inbox := folders[0]
	if inbox.Name != "Inbox" || inbox.Role != "inbox" || inbox.Total != 2 || inbox.Unseen != 2 || inbox.SizeBytes != 2000 {
		t.Errorf("inbox = %+v, want Inbox with 2 unseen messages of 2000 bytes", inbox)
	}
}

func TestListFolders_UnknownUserHasNone(t *testing.T) {
	s, _ := newTestStore(t)

	folders, err := s.ListFolders(context.Background(), "nobody")

	if err != nil || len(folders) != 0 {
		t.Errorf("ListFolders = %v, %v; want none", folders, err)
	}
}

func TestListMessages_PagesNewestFirst(t *testing.T) {
	s, _ := newTestStore(t)
	user := createTestUser(t, s, "alice@company-a.com")
	deliverN(t, s, user.ID, 5)
	ctx := context.Background()

	first, err := s.ListMessages(ctx, user.ID, "inbox", 0, 2)
	if err != nil {
		t.Fatalf("ListMessages page 1: %v", err)
	}
	second, err := s.ListMessages(ctx, user.ID, "inbox", first.NextUID, 2)
	if err != nil {
		t.Fatalf("ListMessages page 2: %v", err)
	}
	last, err := s.ListMessages(ctx, user.ID, "inbox", second.NextUID, 2)
	if err != nil {
		t.Fatalf("ListMessages page 3: %v", err)
	}

	got := fmt.Sprint(uids(first.Messages), uids(second.Messages), uids(last.Messages))
	if got != "[5 4] [3 2] [1]" {
		t.Errorf("pages = %s, want [5 4] [3 2] [1]", got)
	}
	if first.NextUID != 4 || last.NextUID != 0 {
		t.Errorf("NextUID = %d then %d, want 4 then 0", first.NextUID, last.NextUID)
	}
	m := first.Messages[0]
	if m.Folder != "inbox" || m.Subject != "Hello "+user.ID+"-ses-5" || len(m.From) != 1 || m.Snippet == "" || m.ModSeq == 0 {
		t.Errorf("message = %+v, want the summary of the fifth delivery", m)
	}
	if m.SESMessageID != user.ID+"-ses-5" || m.BlobKey != "inbound/"+user.ID+"-ses-5" {
		t.Errorf("message keys = %q, %q; want the SES ID and blob key", m.SESMessageID, m.BlobKey)
	}
}

func TestListMessages_SeesOnlyTheGivenUsersMailbox(t *testing.T) {
	s, _ := newTestStore(t)
	alice := createTestUser(t, s, "alice@company-a.com")
	bob := createTestUser(t, s, "bob@company-a.com")
	deliverN(t, s, alice.ID, 2)
	deliverN(t, s, bob.ID, 1)

	page, err := s.ListMessages(context.Background(), bob.ID, "inbox", 0, 50)

	if err != nil || len(page.Messages) != 1 || page.Messages[0].SESMessageID != bob.ID+"-ses-1" {
		t.Errorf("ListMessages(bob) = %+v, %v; want only bob's message", page, err)
	}
}

func TestListMessages_DoesNotMixFoldersWithACommonPrefix(t *testing.T) {
	s, _ := newTestStore(t)
	user := createTestUser(t, s, "alice@company-a.com")
	deliverN(t, s, user.ID, 1)

	page, err := s.ListMessages(context.Background(), user.ID, "inb", 0, 50)

	if err != nil || len(page.Messages) != 0 {
		t.Errorf("ListMessages(inb) = %+v, %v; want nothing from inbox", page, err)
	}
}

func TestGetMessage_FoundAndMissing(t *testing.T) {
	s, _ := newTestStore(t)
	user := createTestUser(t, s, "alice@company-a.com")
	deliverN(t, s, user.ID, 1)
	ctx := context.Background()

	m, err := s.GetMessage(ctx, user.ID, "inbox", 1)
	if err != nil || m == nil || m.UID != 1 || m.SESMessageID != user.ID+"-ses-1" {
		t.Fatalf("GetMessage = %+v, %v; want UID 1", m, err)
	}
	missing, err := s.GetMessage(ctx, user.ID, "inbox", 2)
	if err != nil || missing != nil {
		t.Errorf("GetMessage(missing) = %+v, %v; want nil, nil", missing, err)
	}
}

func TestMailboxReads_RejectBadKeys(t *testing.T) {
	s := New(nil, "table") // never reached: validation fails first
	ctx := context.Background()

	checks := map[string]error{}
	_, checks["ListFolders empty user"] = s.ListFolders(ctx, "")
	_, checks["ListMessages folder with #"] = s.ListMessages(ctx, "u1", "in#box", 0, 10)
	_, checks["ListMessages zero limit"] = s.ListMessages(ctx, "u1", "inbox", 0, 0)
	_, checks["ListMessages negative cursor"] = s.ListMessages(ctx, "u1", "inbox", -1, 10)
	_, checks["GetMessage zero UID"] = s.GetMessage(ctx, "u1", "inbox", 0)
	_, checks["GetMessage user with #"] = s.GetMessage(ctx, "u#1", "inbox", 1)
	for name, err := range checks {
		if !errors.Is(err, ErrInvalidKey) {
			t.Errorf("%s: error = %v, want ErrInvalidKey", name, err)
		}
	}
}

func uids(list []Message) []int64 {
	out := make([]int64, 0, len(list))
	for _, m := range list {
		out = append(out, m.UID)
	}
	return out
}
