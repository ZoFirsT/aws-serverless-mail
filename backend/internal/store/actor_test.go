package store

import (
	"context"
	"errors"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// everyWrite is each change the store audits, on company-a.com, where
// linkedUser put alice. The domain admin may make those that are not super.
func everyWrite(s *Store, by Actor) map[string]func() error {
	ctx := context.Background()
	return map[string]func() error{
		"CreateDomain": func() error { return s.CreateDomain(ctx, by, primary("company-z.com")) },
		"SetDomainDNS": func() error { return s.SetDomainDNS(ctx, by, "company-a.com", DomainDNS{MailFromLabel: "bounce"}) },
		"UpdateDomain": func() error {
			return s.UpdateDomain(ctx, by, "company-a.com", DomainChange{CatchAll: stringP("alice@company-a.com"), ExpectStatus: routing.DomainActive})
		},
		"SetOnboardingStatus": func() error {
			return s.SetOnboardingStatus(ctx, by, "company-a.com", routing.DomainPendingDNS, routing.DomainVerifying)
		},
		"CreateUser": func() error {
			_, err := s.CreateUser(ctx, by, NewUser{Email: "dave@company-a.com", QuotaBytes: DefaultQuotaBytes})
			return err
		},
		"UpdateUser": func() error {
			return s.UpdateUser(ctx, by, "alice@company-a.com", UserChange{Status: auth.StatusSuspended, ExpectRole: auth.RoleUser})
		},
		"LinkPrincipal": func() error {
			return s.LinkPrincipal(ctx, by, auth.Link{Sub: "sub-x", UserID: "u-x", Email: "x@company-a.com", Domain: "company-a.com"})
		},
		"DeleteUser": func() error {
			_, err := s.DeleteUser(ctx, by, Deletion{Email: "alice@company-a.com", UserID: "u-x", ExpectRole: auth.RoleUser})
			return err
		},
		"RecordReset":  func() error { return s.RecordReset(ctx, by, "alice@company-a.com", AuditPasswordReset, auth.RoleUser) },
		"RecordImport": func() error { return s.RecordImport(ctx, by, "alice@company-a.com", 1, 1) },
		"PutAlias":     func() error { return s.PutAlias(ctx, by, "team@company-a.com", []string{"alice@company-a.com"}) },
		"DeleteAlias":  func() error { return s.DeleteAlias(ctx, by, "team@company-a.com") },
	}
}

func TestWrites_RefuseAPersonWithoutASignIn(t *testing.T) {
	s, _ := newTestStore(t)
	linkedUser(t, s, auth.RoleUser)
	before := auditActions(t, s)

	for name, write := range everyWrite(s, Actor{UserID: "u-admin", Email: "admin@company-a.com"}) {
		if err := write(); !errors.Is(err, ErrActorNotAllowed) {
			t.Errorf("%s by an actor without a Sub = %v, want ErrActorNotAllowed", name, err)
		}
	}

	if after := auditActions(t, s); len(after) != len(before) {
		t.Errorf("audit grew from %d to %d entries, want no change", len(before), len(after))
	}
}

func TestWrites_RefuseASystemActorThatCarriesASignIn(t *testing.T) {
	s, _ := newTestStore(t)
	linkedUser(t, s, auth.RoleUser)
	by := SystemActor("mailctl")
	by.Sub = "sub-a" // alice, who is no admin

	for name, write := range everyWrite(s, by) {
		if err := write(); !errors.Is(err, ErrActorNotAllowed) {
			t.Errorf("%s by a system actor with a Sub = %v, want ErrActorNotAllowed", name, err)
		}
	}
}

func TestSystemActor_IsTheAuthorInTheAuditLog(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	if err := s.CreateDomain(ctx, SystemActor("mailctl"), primary("company-a.com")); err != nil {
		t.Fatalf("CreateDomain by the operator: %v", err)
	}

	page, err := s.ListAudit(ctx, "company-a.com", "", 1)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].ActorID != "mailctl" || page.Entries[0].ActorEmail != "" {
		t.Errorf("audit = %+v, %v; want one entry by mailctl", page.Entries, err)
	}
}

func TestSystemActor_NeedsAName(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.CreateDomain(context.Background(), SystemActor(""), primary("company-a.com")); !errors.Is(err, ErrInvalidActor) {
		t.Errorf("CreateDomain by a nameless system actor = %v, want ErrInvalidActor", err)
	}
}

// The API refuses these before it calls the store; the store refuses them
// again, in the transaction, for a super admin demoted in between.
func TestWrites_OnlyASuperAdminGoesBeyondTheDomain(t *testing.T) {
	cases := []struct {
		name  string
		write func(s *Store, by Actor) error
	}{
		{"an alias to another domain", func(s *Store, by Actor) error {
			return s.PutAlias(context.Background(), by, "team@company-a.com", []string{"alice@company-a.com", "eve@elsewhere.example"})
		}},
		{"a quota", func(s *Store, by Actor) error {
			return s.UpdateUser(context.Background(), by, "alice@company-a.com", UserChange{QuotaBytes: int64p(0)})
		}},
		{"a quota with a status", func(s *Store, by Actor) error {
			return s.UpdateUser(context.Background(), by, "alice@company-a.com",
				UserChange{Status: auth.StatusSuspended, ExpectRole: auth.RoleUser, QuotaBytes: int64p(1 << 40)})
		}},
		{"a mailbox with its own quota", func(s *Store, by Actor) error {
			_, err := s.CreateUser(context.Background(), by, NewUser{Email: "dave@company-a.com", QuotaBytes: DefaultQuotaBytes + 1})
			return err
		}},
		{"an unlimited mailbox", func(s *Store, by Actor) error {
			_, err := s.CreateUser(context.Background(), by, NewUser{Email: "dave@company-a.com"})
			return err
		}},
	}
	for _, tc := range cases {
		for role, want := range map[auth.Role]error{auth.RoleDomainAdmin: ErrActorNotAllowed, auth.RoleSuperAdmin: nil} {
			t.Run(tc.name+" by a "+string(role), func(t *testing.T) {
				s, _ := newTestStore(t)
				linkedUser(t, s, auth.RoleUser)
				by := adminOf(t, s, role, auth.StatusActive)

				if err := tc.write(s, by); !errors.Is(err, want) {
					t.Errorf("error = %v, want %v", err, want)
				}
			})
		}
	}
}
