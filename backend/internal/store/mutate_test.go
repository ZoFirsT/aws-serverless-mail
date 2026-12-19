package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

func boolP(v bool) *bool { return &v }

// mailbox hosts company-a.com, makes bob and delivers two inbox messages.
func mailbox(t *testing.T) (*Store, *dynamodb.Client, string) {
	t.Helper()
	s, client := newTestStore(t)
	host(t, s, "company-a.com")
	user := mustCreateUser(t, s, "bob@company-a.com", 0)
	for _, id := range []string{"ses-1", "ses-2"} {
		if _, err := s.Deliver(context.Background(), delivery(user.ID, id, id+"@example.com")); err != nil {
			t.Fatalf("Deliver %s: %v", id, err)
		}
	}
	return s, client, user.ID
}

func counter(t *testing.T, client *dynamodb.Client, table, pk, sk, attr string) string {
	t.Helper()
	return number(t, getItem(t, client, table, pk, sk), attr)
}

func stateModSeq(t *testing.T, client *dynamodb.Client, table, userID string) int64 {
	t.Helper()
	v, _ := strconv.ParseInt(counter(t, client, table, "USR#"+userID, "#STATE", "modseq"), 10, 64)
	return v
}

func TestSetFlags_MarksSeenAndKeepsTheUnreadCountRight(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	before := stateModSeq(t, client, s.table, uid)

	m, err := s.SetFlags(ctx, uid, "inbox", 1, FlagChange{Seen: boolP(true)})

	if err != nil {
		t.Fatalf("SetFlags: %v", err)
	}
	if !slices.Equal(m.Flags, []string{`\Seen`}) || m.ModSeq != before+1 {
		t.Errorf("message = flags %v, modseq %d; want [\\Seen], %d", m.Flags, m.ModSeq, before+1)
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#inbox", "unseen"); got != "1" {
		t.Errorf("unseen = %s, want 1", got)
	}
	item := getItem(t, client, s.table, "USR#"+uid, "MSG#inbox#0000000001")
	if gsi, _ := item["GSI2SK"].(*types.AttributeValueMemberS); gsi == nil || gsi.Value != "MOD#"+pad(before+1) {
		t.Errorf("GSI2SK = %v, want the new modseq", item["GSI2SK"])
	}
	if got := stateModSeq(t, client, s.table, uid); got != before+1 {
		t.Errorf("state modseq = %d, want %d", got, before+1)
	}
}

func TestSetFlags_RemovesTheLastFlagAndCountsItUnreadAgain(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	if _, err := s.SetFlags(ctx, uid, "inbox", 1, FlagChange{Seen: boolP(true)}); err != nil {
		t.Fatal(err)
	}

	m, err := s.SetFlags(ctx, uid, "inbox", 1, FlagChange{Seen: boolP(false)})

	if err != nil || len(m.Flags) != 0 {
		t.Fatalf("SetFlags = %+v, %v; want no flags", m.Flags, err)
	}
	if _, ok := getItem(t, client, s.table, "USR#"+uid, "MSG#inbox#0000000001")["flags"]; ok {
		t.Error("an empty flags attribute was kept; a string set cannot be empty")
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#inbox", "unseen"); got != "2" {
		t.Errorf("unseen = %s, want 2", got)
	}
}

func TestSetFlags_FlaggedLeavesTheUnreadCountAndANoOpWritesNothing(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()

	m, err := s.SetFlags(ctx, uid, "inbox", 2, FlagChange{Flagged: boolP(true)})
	if err != nil || !slices.Equal(m.Flags, []string{`\Flagged`}) {
		t.Fatalf("SetFlags flagged = %v, %v", m.Flags, err)
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#inbox", "unseen"); got != "2" {
		t.Errorf("unseen = %s, want 2", got)
	}
	before := stateModSeq(t, client, s.table, uid)
	again, err := s.SetFlags(ctx, uid, "inbox", 2, FlagChange{Flagged: boolP(true), Seen: boolP(false)})

	if err != nil || again.ModSeq != m.ModSeq || stateModSeq(t, client, s.table, uid) != before {
		t.Errorf("a change to nothing wrote: modseq %d -> %d, %v", m.ModSeq, again.ModSeq, err)
	}
}

func TestMutations_FindOnlyTheUsersOwnMessages(t *testing.T) {
	s, _, uid := mailbox(t)
	ctx := context.Background()
	other := mustCreateUser(t, s, "eve@company-a.com", 0)

	checks := map[string]error{
		"flags of a missing message":        ignoreMessage(s.SetFlags(ctx, uid, "inbox", 99, FlagChange{Seen: boolP(true)})),
		"flags of another user's message":   ignoreMessage(s.SetFlags(ctx, other.ID, "inbox", 1, FlagChange{Seen: boolP(true)})),
		"move of another user's message":    ignoreMessage(s.MoveMessage(ctx, other.ID, "inbox", 1, "archive")),
		"expunge of another user's message": s.ExpungeMessage(ctx, other.ID, "inbox", 1),
	}
	for name, err := range checks {
		if !errors.Is(err, ErrNoSuchMessage) {
			t.Errorf("%s = %v, want ErrNoSuchMessage", name, err)
		}
	}
}

func ignoreMessage(_ Message, err error) error { return err }

func TestMoveMessage_GivesANewUIDAndMovesTheCounters(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	before := stateModSeq(t, client, s.table, uid)

	moved, err := s.MoveMessage(ctx, uid, "inbox", 2, "archive")

	if err != nil {
		t.Fatalf("MoveMessage: %v", err)
	}
	if moved.Folder != "archive" || moved.UID != 1 || moved.Subject != "Hello ses-2" || moved.ModSeq != before+1 {
		t.Errorf("moved = %+v", moved)
	}
	if getItem(t, client, s.table, "USR#"+uid, "MSG#inbox#0000000002") != nil {
		t.Error("the message is still in the inbox")
	}
	copyItem := getItem(t, client, s.table, "USR#"+uid, "MSG#archive#0000000001")
	if _, ok := copyItem["searchText"]; !ok || copyItem["blobKey"] == nil {
		t.Errorf("the moved item lost attributes: %v", copyItem)
	}
	for folder, want := range map[string][3]string{"inbox": {"1", "1", "1000"}, "archive": {"1", "1", "1000"}} {
		f := getItem(t, client, s.table, "USR#"+uid, "FLD#"+folder)
		got := [3]string{number(t, f, "total"), number(t, f, "unseen"), number(t, f, "sizeBytes")}
		if got != want {
			t.Errorf("%s total/unseen/size = %v, want %v", folder, got, want)
		}
	}
	tomb := getItem(t, client, s.table, "USR#"+uid, "TMB#"+pad(before+1))
	if tomb == nil || number(t, tomb, "uid") != "2" {
		t.Errorf("tombstone = %v, want UID 2 of the inbox", tomb)
	}
}

func TestMoveMessage_RefusesAMissingFolderOrTheSameFolder(t *testing.T) {
	s, _, uid := mailbox(t)
	ctx := context.Background()

	if _, err := s.MoveMessage(ctx, uid, "inbox", 1, "nowhere"); !errors.Is(err, ErrNoSuchFolder) {
		t.Errorf("move to a missing folder = %v, want ErrNoSuchFolder", err)
	}
	if _, err := s.MoveMessage(ctx, uid, "inbox", 1, "inbox"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("move to the same folder = %v, want ErrInvalidKey", err)
	}
}

func TestExpungeMessage_FreesTheSpaceAndLeavesATombstone(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	before := stateModSeq(t, client, s.table, uid)

	if err := s.ExpungeMessage(ctx, uid, "inbox", 1); err != nil {
		t.Fatalf("ExpungeMessage: %v", err)
	}

	if getItem(t, client, s.table, "USR#"+uid, "MSG#inbox#0000000001") != nil {
		t.Error("the message is still there")
	}
	if got := counter(t, client, s.table, "USR#"+uid, "#STATE", "usedBytes"); got != "1000" {
		t.Errorf("usedBytes = %s, want 1000", got)
	}
	if got := counter(t, client, s.table, "BLOB#inbound/ses-1", "#", "refs"); got != "0" {
		t.Errorf("blob refs = %s, want 0", got)
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#inbox", "total"); got != "1" {
		t.Errorf("inbox total = %s, want 1", got)
	}
	if getItem(t, client, s.table, "USR#"+uid, "TMB#"+pad(before+1)) == nil {
		t.Error("no tombstone")
	}
	if err := s.ExpungeMessage(ctx, uid, "inbox", 1); !errors.Is(err, ErrNoSuchMessage) {
		t.Errorf("a second expunge = %v, want ErrNoSuchMessage", err)
	}
}

func TestSetFlags_ConcurrentChangesAllLandWithIncreasingModSeqs(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	before := stateModSeq(t, client, s.table, uid)
	changes := []FlagChange{{Seen: boolP(true)}, {Flagged: boolP(true)}}

	var wg sync.WaitGroup
	errs := make([]error, len(changes))
	for i, c := range changes {
		wg.Go(func() { _, errs[i] = s.SetFlags(ctx, uid, "inbox", 1, c) })
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent SetFlags: %v", err)
		}
	}
	m, _ := s.GetMessage(ctx, uid, "inbox", 1)
	if !slices.Equal(m.Flags, []string{`\Flagged`, `\Seen`}) || stateModSeq(t, client, s.table, uid) != before+2 {
		t.Errorf("flags %v, state modseq %d; want both flags and %d", m.Flags, stateModSeq(t, client, s.table, uid), before+2)
	}
}

func TestMoveMessage_KeepsTheFlagsAndCountsASeenMessage(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	if _, err := s.SetFlags(ctx, uid, "inbox", 1, FlagChange{Seen: boolP(true), Flagged: boolP(true)}); err != nil {
		t.Fatal(err)
	}

	moved, err := s.MoveMessage(ctx, uid, "inbox", 1, "archive")

	if err != nil || !slices.Equal(moved.Flags, []string{`\Flagged`, `\Seen`}) {
		t.Fatalf("moved = %v, %v; want both flags kept", moved.Flags, err)
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#inbox", "unseen"); got != "1" {
		t.Errorf("inbox unseen = %s, want 1 (the moved message was read)", got)
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#archive", "unseen"); got != "0" {
		t.Errorf("archive unseen = %s, want 0", got)
	}
}

func TestMutations_OneOfTwoConcurrentMovesWins(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, to := range []string{"archive", "trash"} {
		wg.Go(func() { _, errs[i] = s.MoveMessage(ctx, uid, "inbox", 1, to) })
	}
	wg.Wait()

	won, lost := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, ErrNoSuchMessage):
			lost++
		default:
			t.Fatalf("concurrent move: %v", err)
		}
	}
	archive := counter(t, client, s.table, "USR#"+uid, "FLD#archive", "total")
	trash := counter(t, client, s.table, "USR#"+uid, "FLD#trash", "total")
	if won != 1 || lost != 1 || archive+trash != "10" && archive+trash != "01" {
		t.Errorf("won %d, lost %d, archive %s, trash %s; want exactly one copy", won, lost, archive, trash)
	}
}

func TestExpungeMessage_WorksWithoutABlobItemAndLeavesAnExpiringTombstone(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	if _, err := client.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: &s.table, Key: itemKey("BLOB#inbound/ses-1", "#")}); err != nil {
		t.Fatal(err)
	}
	before := stateModSeq(t, client, s.table, uid)

	if err := s.ExpungeMessage(ctx, uid, "inbox", 1); err != nil {
		t.Fatalf("ExpungeMessage without a blob item: %v", err)
	}

	if getItem(t, client, s.table, "BLOB#inbound/ses-1", "#") != nil {
		t.Error("a blob item was created with negative references")
	}
	tomb := getItem(t, client, s.table, "USR#"+uid, "TMB#"+pad(before+1))
	if _, ok := tomb["expiresAt"].(*types.AttributeValueMemberN); !ok {
		t.Errorf("tombstone = %v, want an expiresAt", tomb)
	}
	if got := counter(t, client, s.table, "USR#"+uid, "FLD#inbox", "unseen"); got != "1" {
		t.Errorf("inbox unseen = %s, want 1 (an unread message was expunged)", got)
	}
}

func TestMutations_AMissingFolderIsAnErrorNotARetry(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	if _, err := client.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: &s.table, Key: itemKey("USR#"+uid, "FLD#inbox")}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.SetFlags(ctx, uid, "inbox", 1, FlagChange{Seen: boolP(true)}); !errors.Is(err, ErrNoSuchFolder) {
		t.Errorf("SetFlags = %v, want ErrNoSuchFolder", err)
	}
	if err := s.ExpungeMessage(ctx, uid, "inbox", 1); !errors.Is(err, ErrNoSuchFolder) {
		t.Errorf("ExpungeMessage = %v, want ErrNoSuchFolder", err)
	}
}

// A message counts from when it entered the folder, not from when it arrived.
func TestListExpired_CountsFromTheMoveAndStopsAtTheFirstNewerMessage(t *testing.T) {
	s, _, uid := mailbox(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i, message := range []int64{1, 2} {
		s.now = func() time.Time { return start.AddDate(0, 0, 10*i) }
		if _, err := s.MoveMessage(ctx, uid, "inbox", message, "trash"); err != nil {
			t.Fatalf("MoveMessage: %v", err)
		}
	}

	for _, tc := range []struct {
		name   string
		before time.Time
		limit  int32
		want   []int64
	}{
		{"none is old enough", start, 10, []int64{}},
		{"only the first", start.AddDate(0, 0, 5), 10, []int64{1}},
		{"both", start.AddDate(0, 0, 11), 10, []int64{1, 2}},
		{"one page", start.AddDate(0, 0, 11), 1, []int64{1}},
	} {
		got, err := s.ListExpired(ctx, uid, "trash", tc.before, tc.limit)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: ListExpired = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}

// Late mail, such as a redriven queue's, gets its 30 days too: its own date
// does not count.
func TestListExpired_CountsFromTheDeliveryNotFromTheMailsDate(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	user := mustCreateUser(t, s, "bob@company-a.com", 0)
	delivered := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return delivered }
	d := delivery(user.ID, "ses-late", "late@example.com")
	d.Folder, d.InternalDate = routing.FolderJunk, delivered.AddDate(-1, 0, 0)
	if _, err := s.Deliver(ctx, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	for before, want := range map[time.Time][]int64{delivered: {}, delivered.Add(time.Second): {1}} {
		if got, err := s.ListExpired(ctx, user.ID, "junk", before, 10); err != nil || !slices.Equal(got, want) {
			t.Errorf("ListExpired before %v = %v, %v; want %v", before, got, err, want)
		}
	}
}

// Messages from before enteredAt was recorded are never guessed to be old:
// they go once a message that entered after them is old.
func TestListExpired_KeepsAMessageWithoutATimeUntilALaterOneIsOld(t *testing.T) {
	s, client, uid := mailbox(t)
	ctx := context.Background()
	entered := s.now() // the test store's clock stands still
	if _, err := client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &s.table, Key: itemKey("USR#"+uid, "MSG#inbox#0000000001"), UpdateExpression: aws.String("REMOVE enteredAt"),
	}); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}

	if got, err := s.ListExpired(ctx, uid, "inbox", entered.Add(time.Hour), 1); err != nil || len(got) != 0 {
		t.Errorf("alone: %v, %v; want it kept", got, err)
	}
	if got, err := s.ListExpired(ctx, uid, "inbox", entered.Add(-time.Hour), 10); err != nil || len(got) != 0 {
		t.Errorf("before a newer message: %v, %v; want both kept", got, err)
	}
	if got, err := s.ListExpired(ctx, uid, "inbox", entered.Add(time.Hour), 10); err != nil || !slices.Equal(got, []int64{1, 2}) {
		t.Errorf("before an old message: %v, %v; want both", got, err)
	}
}

func TestListExpired_RefusesABadKeyOrLimit(t *testing.T) {
	s := New(nil, "t")
	for _, tc := range []struct {
		user, folder string
		limit        int32
	}{{"", "trash", 1}, {"u", "tr#ash", 1}, {"u", "trash", 0}} {
		if _, err := s.ListExpired(context.Background(), tc.user, tc.folder, time.Now(), tc.limit); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ListExpired(%+v) = %v, want ErrInvalidKey", tc, err)
		}
	}
}
