package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestChanges_FromTheStartListsEveryMessageInModseqOrder(t *testing.T) {
	s, user := searchBox(t, "one", "two", "three")

	page, err := s.Changes(context.Background(), user, 0, "", 50)

	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if got := uids(page.Messages); !slices.Equal(got, []int64{1, 2, 3}) || len(page.Removed) != 0 {
		t.Errorf("messages %v, removed %v; want [1 2 3] and none", got, page.Removed)
	}
	if page.ModSeq != 3 || page.Cursor != "" {
		t.Errorf("modseq %d, cursor %q; want 3 and no cursor", page.ModSeq, page.Cursor)
	}
}

func TestChanges_SinceAModseqShowsFlagsMovesAndDeletes(t *testing.T) {
	s, user := searchBox(t, "one", "two", "three")
	ctx := context.Background()
	seen := true
	if _, err := s.SetFlags(ctx, user, "inbox", 1, FlagChange{Seen: &seen}); err != nil {
		t.Fatalf("SetFlags: %v", err)
	}
	if _, err := s.MoveMessage(ctx, user, "inbox", 2, "archive"); err != nil {
		t.Fatalf("MoveMessage: %v", err)
	}
	if err := s.ExpungeMessage(ctx, user, "inbox", 3); err != nil {
		t.Fatalf("ExpungeMessage: %v", err)
	}

	page, err := s.Changes(ctx, user, 3, "", 50)

	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	var got []string
	for _, m := range page.Messages {
		got = append(got, m.Folder)
	}
	if !slices.Equal(got, []string{"inbox", "archive"}) || !slices.Contains(page.Messages[0].Flags, "\\Seen") {
		t.Errorf("messages = %+v; want inbox 1 seen, then the moved copy in archive", page.Messages)
	}
	want := []Removed{{Folder: "inbox", UID: 2, ModSeq: 5}, {Folder: "inbox", UID: 3, ModSeq: 6}}
	if !slices.Equal(page.Removed, want) {
		t.Errorf("removed = %+v, want %+v", page.Removed, want)
	}
	if page.ModSeq != 6 {
		t.Errorf("modseq = %d, want 6", page.ModSeq)
	}
	// Nothing newer: the same modseq comes back, so the client keeps it.
	if again, err := s.Changes(ctx, user, 6, "", 50); err != nil || len(again.Messages)+len(again.Removed) != 0 || again.ModSeq != 6 {
		t.Errorf("no changes = %+v, %v", again, err)
	}
}

func TestChanges_PagesWithACursorWithoutLosingAChangeThatSharesAModseq(t *testing.T) {
	s, user := searchBox(t, "one")
	ctx := context.Background()
	// A move writes a tombstone and the new copy under the same modseq.
	if _, err := s.MoveMessage(ctx, user, "inbox", 1, "archive"); err != nil {
		t.Fatalf("MoveMessage: %v", err)
	}

	var messages []Message
	var removed []Removed
	cursor, last := "", int64(0)
	for range 5 {
		page, err := s.Changes(ctx, user, 1, cursor, 1)
		if err != nil {
			t.Fatalf("Changes: %v", err)
		}
		messages, removed = append(messages, page.Messages...), append(removed, page.Removed...)
		cursor, last = page.Cursor, page.ModSeq
		if cursor == "" {
			break
		}
	}

	if len(messages) != 1 || len(removed) != 1 || last != 2 || cursor != "" {
		t.Errorf("collected %d messages and %d removed, modseq %d, cursor %q; want 1, 1, 2 and done", len(messages), len(removed), last, cursor)
	}
}

func TestChanges_RefusesAnotherUsersCursorAndBadInput(t *testing.T) {
	s, user := searchBox(t, "one", "two")
	ctx := context.Background()
	page, err := s.Changes(ctx, user, 0, "", 1)
	if err != nil || page.Cursor == "" {
		t.Fatalf("first page = %+v, %v; want a cursor", page, err)
	}
	other := mustCreateUser(t, s, "eve@company-a.com", 0)

	if _, err := s.Changes(ctx, other.ID, 0, page.Cursor, 1); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("another user's cursor: err = %v, want ErrInvalidCursor", err)
	}
	forged := func(pk, sk, g string) string {
		raw, _ := json.Marshal(changesCursor{PK: pk, SK: sk, GSI2SK: g})
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	for name, cursor := range map[string]string{
		"garbage":         "not-a-cursor",
		"too long":        strings.Repeat("a", maxChangesCursorLength+1),
		"not a change":    forged("USR#"+user, "FLD#inbox", "MOD#"+pad(1)),
		"bad modseq":      forged("USR#"+user, "MSG#inbox#0000000001", "MOD#99999999999999999999"),
		"unpadded modseq": forged("USR#"+user, "MSG#inbox#0000000001", "MOD#1"),
		"negative modseq": forged("USR#"+user, "MSG#inbox#0000000001", "MOD#-00000000000001"),
	} {
		if _, err := s.Changes(ctx, user, 0, cursor, 1); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%s cursor: err = %v, want ErrInvalidCursor", name, err)
		}
	}
	if _, err := s.Changes(ctx, "bad#id", 0, "", 1); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("bad user: err = %v, want ErrInvalidKey", err)
	}
	if _, err := s.Changes(ctx, user, -1, "", 1); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("negative modseq: err = %v, want ErrInvalidKey", err)
	}
}

func TestCurrentModSeq_IsTheUsersLatestChange(t *testing.T) {
	s, user := searchBox(t, "one", "two")
	ctx := context.Background()

	got, err := s.CurrentModSeq(ctx, user)

	if err != nil || got != 2 {
		t.Errorf("CurrentModSeq = %d, %v; want 2", got, err)
	}
	if _, err := s.CurrentModSeq(ctx, "bad#id"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("bad user: err = %v, want ErrInvalidKey", err)
	}
	if _, err := s.CurrentModSeq(ctx, "nobody"); !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("unknown user: err = %v, want ErrNoSuchUser", err)
	}
}
