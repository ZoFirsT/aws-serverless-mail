package store

import (
	"context"
	"errors"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

func TestLinkPrincipal_OnlyTheOperatorGrantsTheSuperAdminRole(t *testing.T) {
	s, _ := newTestStore(t)
	by := adminOf(t, s, auth.RoleSuperAdmin, auth.StatusActive)
	user := createTestUser(t, s, "alice@company-a.com")

	err := s.LinkPrincipal(context.Background(), by, linkFor(user, "sub-a", auth.RoleSuperAdmin))

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Errorf("LinkPrincipal(SUPER_ADMIN) by a super admin = %v, want ErrActorNotAllowed", err)
	}
	if p, _ := s.GetPrincipal(context.Background(), "sub-a"); p != nil {
		t.Errorf("principal = %+v, want none", p)
	}
}

func TestLinkPrincipal_AnAdminDoesNotChangeASuperAdmin(t *testing.T) {
	s, _ := newTestStore(t)
	by := adminOf(t, s, auth.RoleSuperAdmin, auth.StatusActive)
	user := linkedUser(t, s, auth.RoleSuperAdmin)

	err := s.LinkPrincipal(context.Background(), by, linkFor(user, "sub-a", auth.RoleUser))

	if !errors.Is(err, ErrPrincipalConflict) {
		t.Errorf("LinkPrincipal over a super admin = %v, want ErrPrincipalConflict", err)
	}
	if p := mustPrincipal(t, s); p.Role != auth.RoleSuperAdmin {
		t.Errorf("role = %s, want SUPER_ADMIN kept", p.Role)
	}
}

func TestLinkPrincipal_TheLastActiveSuperAdminKeepsTheRole(t *testing.T) {
	cases := []struct {
		name  string
		other auth.Status // of a second super admin; "" for none
		role  auth.Role
		want  error
	}{
		{"the only super admin", "", auth.RoleUser, ErrLastSuperAdmin},
		{"the other one is suspended", auth.StatusSuspended, auth.RoleDomainAdmin, ErrLastSuperAdmin},
		{"another one is active", auth.StatusActive, auth.RoleUser, nil},
		{"a link that keeps the role", "", "", nil},
		{"a link that repeats the role", "", auth.RoleSuperAdmin, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			user := linkedUser(t, s, auth.RoleSuperAdmin)
			if tc.other != "" {
				adminOf(t, s, auth.RoleSuperAdmin, tc.other)
			}

			err := s.LinkPrincipal(context.Background(), testActor, linkFor(user, "sub-a", tc.role))

			if !errors.Is(err, tc.want) {
				t.Errorf("LinkPrincipal(%q) = %v, want %v", tc.role, err, tc.want)
			}
			if p := mustPrincipal(t, s); tc.want != nil && p.Role != auth.RoleSuperAdmin {
				t.Errorf("role = %s, want SUPER_ADMIN kept", p.Role)
			}
		})
	}
}

// A suspended super admin holds no power, so lowering its role locks no one out.
func TestLinkPrincipal_ASuspendedSuperAdminIsLowered(t *testing.T) {
	s, _ := newTestStore(t)
	user := linkedUser(t, s, auth.RoleSuperAdmin)
	setStatus(t, s, "sub-a", auth.StatusSuspended)

	if err := s.LinkPrincipal(context.Background(), testActor, linkFor(user, "sub-a", auth.RoleUser)); err != nil {
		t.Errorf("LinkPrincipal = %v, want the role lowered", err)
	}
}
