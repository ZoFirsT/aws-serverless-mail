package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// testActor is a system actor, so a test needs no linked admin.
var testActor = Actor{UserID: "u-admin", Email: "admin@company-a.com", system: true}

func TestPutAlias_RecordsWhoChangedIt(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")

	if err := s.PutAlias(ctx, testActor, "team@company-a.com", []string{"x@company-a.com"}); err != nil {
		t.Fatalf("PutAlias: %v", err)
	}
	// The newest entry; the oldest is the domain's creation.
	page, err := s.ListAudit(ctx, "company-a.com", "", 1)

	want := []AuditEntry{{
		At: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC), ActorID: "u-admin", ActorEmail: "admin@company-a.com",
		Action: AuditAliasPut, Target: "team@company-a.com", Detail: []string{"x@company-a.com"},
	}}
	if err != nil || !reflect.DeepEqual(page.Entries, want) {
		t.Errorf("ListAudit() = %+v, %v\nwant %+v", page.Entries, err, want)
	}
}

func TestDeleteAlias_RemovesTheAliasAndItsEntry(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	mustCreateUser(t, s, "alice@company-a.com", 0)
	if err := s.PutAlias(ctx, testActor, "team@company-a.com", []string{"alice@company-a.com"}); err != nil {
		t.Fatalf("PutAlias: %v", err)
	}

	if err := s.DeleteAlias(ctx, testActor, "team@company-a.com"); err != nil {
		t.Fatalf("DeleteAlias: %v", err)
	}

	if entry, _ := s.GetAddress(ctx, "team@company-a.com"); entry != nil {
		t.Errorf("address still there: %+v", entry)
	}
	if aliases, _ := s.ListAliases(ctx, "company-a.com"); len(aliases) != 0 {
		t.Errorf("directory entry still there: %+v", aliases)
	}
	// Neither a missing alias nor a mailbox can be deleted as an alias.
	for _, email := range []string{"team@company-a.com", "alice@company-a.com"} {
		if err := s.DeleteAlias(ctx, testActor, email); !errors.Is(err, ErrNoSuchAlias) {
			t.Errorf("DeleteAlias(%s) error = %v, want ErrNoSuchAlias", email, err)
		}
	}
	page, _ := s.ListAudit(ctx, "company-a.com", "", 10)
	if len(page.Entries) != 4 || page.Entries[0].Action != AuditAliasDelete || page.Entries[1].Action != AuditAliasPut ||
		page.Entries[2].Action != AuditUserCreate || page.Entries[3].Action != AuditDomainCreate {
		t.Errorf("audit = %+v, want the delete, the put, the mailbox's creation, then the domain's", page.Entries)
	}
}

func TestListAudit_PagesNewestFirst(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	start := s.now()
	for i := range 3 {
		s.now = func() time.Time { return start.Add(time.Duration(i) * time.Minute) }
		if err := s.PutAlias(ctx, testActor, "team@company-a.com", []string{"x@company-a.com"}); err != nil {
			t.Fatalf("PutAlias %d: %v", i, err)
		}
	}

	first, err := s.ListAudit(ctx, "company-a.com", "", 2)
	if err != nil {
		t.Fatalf("ListAudit page 1: %v", err)
	}
	second, err := s.ListAudit(ctx, "company-a.com", first.NextCursor, 2)
	if err != nil {
		t.Fatalf("ListAudit page 2: %v", err)
	}

	if len(first.Entries) != 2 || !first.Entries[0].At.Equal(start.Add(2*time.Minute)) || first.NextCursor == "" {
		t.Errorf("page 1 = %+v next %q", first.Entries, first.NextCursor)
	}
	// The last page ends with the domain's creation.
	if len(second.Entries) != 2 || !second.Entries[0].At.Equal(start) || second.Entries[1].Action != AuditDomainCreate || second.NextCursor != "" {
		t.Errorf("page 2 = %+v next %q", second.Entries, second.NextCursor)
	}
}

func TestPutAlias_FailedWriteLeavesNoAuditEntry(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	mustCreateUser(t, s, "alice@company-a.com", 0)

	err := s.PutAlias(ctx, testActor, "alice@company-a.com", []string{"x@company-a.com"})

	page, _ := s.ListAudit(ctx, "company-a.com", "", 10)
	if !errors.Is(err, ErrAddressTaken) || len(page.Entries) != 2 || page.Entries[0].Action != AuditUserCreate {
		t.Errorf("PutAlias over a mailbox: err %v, audit %+v; want ErrAddressTaken and only the mailbox's and the domain's creation", err, page.Entries)
	}
}

func TestPutAlias_RefusesASuspendedDomain(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if err := s.CreateDomain(ctx, testActor, routing.Domain{Name: "company-a.com", Status: routing.DomainSuspended, Type: routing.DomainPrimary}); err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}

	err := s.PutAlias(ctx, testActor, "team@company-a.com", []string{"x@company-a.com"})

	if !errors.Is(err, ErrNoSuchDomain) {
		t.Errorf("PutAlias on a suspended domain error = %v, want ErrNoSuchDomain", err)
	}
}

func TestListAudit_RejectsACursorItDidNotIssue(t *testing.T) {
	s, _ := newTestStore(t)
	for _, cursor := range []string{"garbage", "2026-12-13T12:00:00.000000000Z", "2026-12-13T12:00:00Z#id", "2026-12-13T12:00:00.000000000Z#a#b"} {
		if _, err := s.ListAudit(context.Background(), "company-a.com", cursor, 10); !errors.Is(err, ErrInvalidPage) {
			t.Errorf("ListAudit(cursor %q) error = %v, want ErrInvalidPage", cursor, err)
		}
	}
}

func TestAudit_RejectsBadInput(t *testing.T) {
	s := New(&conflictDB{}, "t")
	ctx := context.Background()

	if err := s.PutAlias(ctx, Actor{}, "team@a.com", []string{"x@a.com"}); !errors.Is(err, ErrInvalidActor) {
		t.Errorf("PutAlias without an actor error = %v, want ErrInvalidActor", err)
	}
	if err := s.DeleteAlias(ctx, testActor, "Team@a.com"); !errors.Is(err, ErrInvalidAlias) {
		t.Errorf("DeleteAlias(upper case) error = %v, want ErrInvalidAlias", err)
	}
	if _, err := s.ListAudit(ctx, "a.com", "", 0); !errors.Is(err, ErrInvalidPage) {
		t.Errorf("ListAudit(limit 0) error = %v, want ErrInvalidPage", err)
	}
}
