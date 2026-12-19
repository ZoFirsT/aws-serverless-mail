package store

import (
	"context"
	"errors"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

func TestRecordReset_WritesAnAuditEntryForEachKind(t *testing.T) {
	for _, action := range []string{AuditPasswordReset, AuditTotpReset} {
		t.Run(action, func(t *testing.T) {
			s, _ := newTestStore(t)
			host(t, s, "company-a.com")
			linkedUser(t, s, auth.RoleUser)

			err := s.RecordReset(context.Background(), testActor, "alice@company-a.com", action, auth.RoleUser)

			if err != nil {
				t.Fatalf("RecordReset: %v", err)
			}
			if got := auditActions(t, s)[0]; got != action+" alice@company-a.com " {
				t.Errorf("newest audit entry = %q", got)
			}
		})
	}
}

func TestRecordReset_Refuses(t *testing.T) {
	cases := []struct {
		name, email, action string
		expect              auth.Role
		want                error
	}{
		{"a missing mailbox", "nobody@company-a.com", AuditPasswordReset, auth.RoleUser, ErrNoSuchUser},
		{"a mailbox with no sign-in", "bob@company-a.com", AuditPasswordReset, auth.RoleUser, ErrNoSignIn},
		{"a role that changed since it was read", "alice@company-a.com", AuditPasswordReset, auth.RoleDomainAdmin, ErrUserChanged},
		{"a super admin", "alice@company-a.com", AuditPasswordReset, auth.RoleSuperAdmin, ErrInvalidChange},
		{"another action", "alice@company-a.com", AuditUserUpdate, auth.RoleUser, ErrInvalidChange},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			host(t, s, "company-a.com")
			linkedUser(t, s, auth.RoleUser)
			createTestUser(t, s, "bob@company-a.com")
			before := len(auditActions(t, s))

			err := s.RecordReset(context.Background(), testActor, tc.email, tc.action, tc.expect)

			if !errors.Is(err, tc.want) || len(auditActions(t, s)) != before {
				t.Errorf("RecordReset = %v, want %v and no audit entry", err, tc.want)
			}
		})
	}
}

func TestRecordReset_ChecksTheActor(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	linkedUser(t, s, auth.RoleUser)
	suspended := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusSuspended)

	err := s.RecordReset(context.Background(), suspended, "alice@company-a.com", AuditPasswordReset, auth.RoleUser)

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Errorf("RecordReset by a suspended admin = %v, want ErrActorNotAllowed", err)
	}
	if err := s.RecordReset(context.Background(), Actor{}, "alice@company-a.com", AuditPasswordReset, auth.RoleUser); !errors.Is(err, ErrInvalidActor) {
		t.Errorf("RecordReset with no actor = %v, want ErrInvalidActor", err)
	}
}

func TestRecordReset_RefusesTheActorsOwnSignIn(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	user := linkedUser(t, s, auth.RoleDomainAdmin)

	err := s.RecordReset(context.Background(), Actor{UserID: user.ID, Email: user.Email, Sub: "sub-a"}, user.Email, AuditTotpReset, auth.RoleDomainAdmin)

	if !errors.Is(err, ErrInvalidChange) {
		t.Errorf("RecordReset of the actor's own sign-in = %v, want ErrInvalidChange", err)
	}
}
