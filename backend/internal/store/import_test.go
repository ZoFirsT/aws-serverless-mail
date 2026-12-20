package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func imported(userID, id string) Delivery {
	d := delivery(userID, id, id+"@example.com")
	d.Imported = true
	return d
}

func TestDeliver_AnImportedMessageIsRememberedForGood(t *testing.T) {
	s, client, userID := mailbox(t)

	if _, err := s.Deliver(context.Background(), imported(userID, "import-1")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	marker := getItem(t, client, s.table, "USR#"+userID, "DLV#import-1")
	if marker == nil || marker["expiresAt"] != nil {
		t.Errorf("marker of an imported message = %v, want one that never expires", marker)
	}
	if received := getItem(t, client, s.table, "USR#"+userID, "DLV#ses-1"); received["expiresAt"] == nil {
		t.Error("marker of received mail does not expire")
	}
}

func TestDeliver_KeepsTheStar(t *testing.T) {
	s, _, userID := mailbox(t)
	d := imported(userID, "import-1")
	d.Seen, d.Flagged = true, true

	got, err := s.Deliver(context.Background(), d)
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	m, err := s.GetMessage(context.Background(), userID, "inbox", got.UID)
	if err != nil || m == nil || !slices.Equal(m.Flags, []string{`\Flagged`, `\Seen`}) {
		t.Errorf("message = %+v, %v; want it read and starred", m, err)
	}
}

func TestImportState_KnowsWhatWasImportedAndTheSpaceLeft(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	user := mustCreateUser(t, s, "bob@company-a.com", 200_000)
	// More than one batch, and one that the user deleted since.
	var ids []string
	for i := range maxBatchKeys + 5 {
		ids = append(ids, fmt.Sprintf("import-%d", i))
	}
	for _, id := range []string{ids[0], ids[maxBatchKeys+1]} {
		if _, err := s.Deliver(context.Background(), imported(user.ID, id)); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}

	got, err := s.ImportState(context.Background(), user.ID, ids)
	if err != nil {
		t.Fatalf("ImportState: %v", err)
	}

	if len(got.Imported) != 2 || !got.Imported[ids[0]] || !got.Imported[ids[maxBatchKeys+1]] {
		t.Errorf("imported = %v, want the two that were delivered", got.Imported)
	}
	if got.UsedBytes != 2000 || got.QuotaBytes != 200_000 {
		t.Errorf("space = %d of %d, want 2000 of 200000", got.UsedBytes, got.QuotaBytes)
	}
}

func TestImportState_NeedsAMailbox(t *testing.T) {
	s, _ := newTestStore(t)

	if _, err := s.ImportState(context.Background(), "nobody", nil); !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("error = %v, want ErrNoSuchUser", err)
	}
	if _, err := s.ImportState(context.Background(), "a#b", nil); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("error = %v, want ErrInvalidKey", err)
	}
}

func TestEnsureFolder_AddsAFolderOnceUnderItsOwnName(t *testing.T) {
	s, client, userID := mailbox(t)
	ctx := context.Background()

	for range 2 {
		if err := s.EnsureFolder(ctx, userID, "f-1", "ลูกค้า/2025"); err != nil {
			t.Fatalf("EnsureFolder: %v", err)
		}
		d := imported(userID, "import-1")
		d.Folder = "f-1"
		if _, err := s.Deliver(ctx, d); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}

	folders, err := s.ListFolders(ctx, userID)
	if err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	last := folders[len(folders)-1]
	if last.ID != "f-1" || last.Name != "ลูกค้า/2025" || last.Role != "" || last.Total != 1 {
		t.Errorf("last folder = %+v, want the new one with its message and no role", last)
	}
	if _, ok := getItem(t, client, s.table, "USR#"+userID, "FLD#f-1")["uidValidity"].(*types.AttributeValueMemberN); !ok {
		t.Error("the folder has no uidValidity")
	}
}

func TestEnsureFolder_LeavesAnExistingFolderAlone(t *testing.T) {
	s, client, userID := mailbox(t)

	if err := s.EnsureFolder(context.Background(), userID, "inbox", "Something else"); err != nil {
		t.Fatalf("EnsureFolder: %v", err)
	}

	if got := counter(t, client, s.table, "USR#"+userID, "FLD#inbox", "total"); got != "2" {
		t.Errorf("inbox total = %s, want 2", got)
	}
	if err := s.EnsureFolder(context.Background(), userID, "a#b", "x"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("error = %v, want ErrInvalidKey", err)
	}
}

func TestRecordImport_IsInTheAuditLog(t *testing.T) {
	s, _, _ := mailbox(t)
	ctx := context.Background()

	if err := s.RecordImport(ctx, SystemActor("mailctl"), "bob@company-a.com", 12, 3456); err != nil {
		t.Fatalf("RecordImport: %v", err)
	}

	page, err := s.ListAudit(ctx, "company-a.com", "", 10)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	i := slices.IndexFunc(page.Entries, func(e AuditEntry) bool { return e.Action == AuditMailImport })
	if i < 0 || page.Entries[i].Target != "bob@company-a.com" || !slices.Equal(page.Entries[i].Detail, []string{"messages=12", "bytes=3456"}) {
		t.Errorf("audit = %+v", page.Entries)
	}
	if err := s.RecordImport(ctx, SystemActor("mailctl"), "nobody@company-a.com", 1, 1); err == nil {
		t.Error("no error for a mailbox that does not exist")
	}
}
