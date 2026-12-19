package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

func nothing(context.Context) error { return nil }

func TestDeleteDomain_RemovesAnEmptyDomainAndAuditsIt(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	cleaned := false

	err := s.DeleteDomain(ctx, testActor, "company-b.com", func(ctx context.Context) error {
		cleaned = true
		if _, err := s.CreateUser(ctx, testActor, NewUser{Email: "late@company-b.com"}); !errors.Is(err, ErrNoSuchDomain) {
			t.Errorf("CreateUser during the cleanup = %v, want ErrNoSuchDomain", err)
		}
		return nil
	})

	if err != nil || !cleaned {
		t.Fatalf("DeleteDomain = %v, cleaned %v", err, cleaned)
	}
	if d, err := s.GetDomain(ctx, "company-b.com"); d != nil || err != nil {
		t.Errorf("GetDomain = %+v, %v; want it gone", d, err)
	}
	left, err := s.ListDomains(ctx)
	if err != nil || len(left) != 2 {
		t.Errorf("ListDomains = %+v, %v; want the other two", left, err)
	}
	page, err := s.ListAudit(ctx, "company-b.com", "", 1)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Action != AuditDomainDelete || page.Entries[0].ActorID != testActor.UserID {
		t.Errorf("audit = %+v, %v; want the deletion", page.Entries, err)
	}
	// The name is free again.
	if err := s.CreateDomain(ctx, testActor, routing.Domain{Name: "company-b.com", Status: routing.DomainPendingDNS, Type: routing.DomainPrimary}); err != nil {
		t.Errorf("CreateDomain after the deletion = %v", err)
	}
}

func TestDeleteDomain_KeepsADomainInUse(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	mustCreateUser(t, s, "alice@company-a.com", 0)
	if err := s.UpdateDomain(ctx, testActor, "company-c.com", aliasOf("company-b.com")); err != nil {
		t.Fatalf("UpdateDomain: %v", err)
	}

	for _, name := range []string{"company-a.com", "company-b.com"} {
		err := s.DeleteDomain(ctx, testActor, name, func(context.Context) error {
			t.Errorf("%s: cleaned up a domain in use", name)
			return nil
		})

		if !errors.Is(err, ErrDomainInUse) {
			t.Errorf("DeleteDomain(%s) = %v, want ErrDomainInUse", name, err)
		}
		if d, _ := s.GetDomain(ctx, name); d == nil {
			t.Errorf("%s is gone", name)
		}
	}
	// The alias itself is empty, and goes.
	if err := s.DeleteDomain(ctx, testActor, "company-c.com", nothing); err != nil {
		t.Errorf("DeleteDomain of the alias = %v", err)
	}
}

func TestDeleteDomain_AFailedCleanupKeepsTheDomain(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	sesDown := errors.New("ses is down")

	err := s.DeleteDomain(ctx, testActor, "company-b.com", func(context.Context) error { return sesDown })

	if !errors.Is(err, sesDown) {
		t.Errorf("DeleteDomain = %v, want the cleanup's error", err)
	}
	if left, err := s.ListDomains(ctx); err != nil || len(left) != 3 {
		t.Errorf("ListDomains = %+v, %v; want all three", left, err)
	}
	if _, err := s.CreateUser(ctx, testActor, NewUser{Email: "new@company-b.com"}); err != nil {
		t.Errorf("CreateUser after the failure = %v, want the domain as before", err)
	}
}

// TestDeleteDomain_ASecondTryFinishesOneThatLostItsHold: the cleanup is done,
// but the hold ran out under it and the domain stays. Trying again finishes.
func TestDeleteDomain_ASecondTryFinishesOneThatLostItsHold(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	cleanups := 0

	err := s.DeleteDomain(ctx, testActor, "company-b.com", func(ctx context.Context) error {
		cleanups++
		_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
			TableName: aws.String(s.table), Key: itemKey("DOM#company-b.com", domainMetaSK),
			UpdateExpression: aws.String("REMOVE emptyingSince"),
		})
		return err
	})

	if !errors.Is(err, ErrDomainChanged) {
		t.Fatalf("DeleteDomain without its hold = %v, want ErrDomainChanged", err)
	}
	if left, err := s.ListDomains(ctx); err != nil || len(left) != 3 {
		t.Errorf("ListDomains = %+v, %v; want all three", left, err)
	}
	err = s.DeleteDomain(ctx, testActor, "company-b.com", func(context.Context) error { cleanups++; return nil })
	if err != nil || cleanups != 2 {
		t.Errorf("the second try = %v after %d cleanups, want it done", err, cleanups)
	}
	if d, err := s.GetDomain(ctx, "company-b.com"); d != nil || err != nil {
		t.Errorf("GetDomain = %+v, %v; want it gone", d, err)
	}
}

func TestDeleteDomain_OnlyForASuperAdmin(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	by := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive)

	err := s.DeleteDomain(ctx, by, "company-a.com", func(context.Context) error {
		t.Error("cleaned up for a domain admin")
		return nil
	})

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Errorf("DeleteDomain = %v, want ErrActorNotAllowed", err)
	}
}

// TestDeleteDomain_TheDomainCheckerCannotBringItBack: the checker works from
// a list it read before, and its writes must not create the item again.
func TestDeleteDomain_TheDomainCheckerCannotBringItBack(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	if err := s.DeleteDomain(ctx, testActor, "company-b.com", nothing); err != nil {
		t.Fatalf("DeleteDomain: %v", err)
	}

	if _, err := s.MarkChecking(ctx, "company-b.com", time.Now()); !errors.Is(err, ErrNoSuchDomain) {
		t.Errorf("MarkChecking = %v, want ErrNoSuchDomain", err)
	}
	if err := s.RecordDNSCheck(ctx, "company-b.com", DNSCheck{At: time.Now()}); !errors.Is(err, ErrNoSuchDomain) {
		t.Errorf("RecordDNSCheck = %v, want ErrNoSuchDomain", err)
	}
	if err := s.SetOnboardingStatus(ctx, DomainCheckerActor(), "company-b.com", routing.DomainPendingDNS, routing.DomainVerifying); !errors.Is(err, ErrDomainChanged) {
		t.Errorf("SetOnboardingStatus = %v, want ErrDomainChanged", err)
	}
	if err := s.SetDomainDNS(ctx, testActor, "company-b.com", DomainDNS{}); err == nil {
		t.Error("SetDomainDNS wrote to a deleted domain")
	}
	if d, _ := s.GetDomainInfo(ctx, "company-b.com"); d != nil {
		t.Errorf("domain = %+v, want it gone", d)
	}
}
