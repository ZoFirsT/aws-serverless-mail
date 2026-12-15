package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

func int64p(v int64) *int64 { return &v }

// linkedUser creates alice@company-a.com and links it to Cognito user sub-a.
func linkedUser(t *testing.T, s *Store, role auth.Role) User {
	t.Helper()
	user := createTestUser(t, s, "alice@company-a.com")
	mustLink(t, s, linkFor(user, "sub-a", role))
	return user
}

func auditActions(t *testing.T, s *Store) []string {
	t.Helper()
	page, err := s.ListAudit(context.Background(), "company-a.com", "", MaxAuditPage)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	actions := make([]string, len(page.Entries))
	for i, e := range page.Entries {
		actions[i] = e.Action + " " + e.Target + " " + strings.Join(e.Detail, ",")
	}
	return actions
}

func TestCreateUserAndLink_AreAudited(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")

	user, err := s.CreateUser(context.Background(), testActor, NewUser{Email: "alice@company-a.com", QuotaBytes: 500})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	mustLink(t, s, linkFor(user, "sub-a", auth.RoleDomainAdmin))

	want := []string{
		"user.link alice@company-a.com role=DOMAIN_ADMIN",
		"user.create alice@company-a.com quotaBytes=500",
	}
	if got := auditActions(t, s); !reflect.DeepEqual(got, want) {
		t.Errorf("audit = %q, want %q", got, want)
	}
}

func TestCreateUser_WritesTheMailboxEntryInItsOwnPartition(t *testing.T) {
	s, client := newTestStore(t)

	user := mustCreateUser(t, s, "alice@company-a.com", 0)

	entry := getItem(t, client, s.table, "MBX#company-a.com", "alice")
	if stringAttr(entry, "userId") != user.ID || getItem(t, client, s.table, "DOM#company-a.com", "USR#alice") != nil {
		t.Errorf("MBX# entry = %v; the DOM# entry must not exist", entry)
	}
}

func TestGetUser(t *testing.T) {
	s, _ := newTestStore(t)
	user := linkedUser(t, s, auth.RoleDomainAdmin)

	got, err := s.GetUser(context.Background(), "alice@company-a.com")

	want := UserSummary{UserID: user.ID, Email: user.Email, Role: auth.RoleDomainAdmin, Status: auth.StatusActive, SignIn: true}
	if err != nil || got != want {
		t.Errorf("GetUser = %+v, %v; want %+v", got, err, want)
	}
	if _, err := s.GetUser(context.Background(), "nobody@company-a.com"); !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("GetUser(missing) error = %v, want ErrNoSuchUser", err)
	}
	if _, err := s.GetUser(context.Background(), "Bad@company-a.com"); !errors.Is(err, ErrInvalidEmail) {
		t.Errorf("GetUser(bad) error = %v, want ErrInvalidEmail", err)
	}
}

func TestUpdateUser_ChangesRoleStatusAndQuotaWithAnAuditEntry(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	linkedUser(t, s, auth.RoleUser)

	err := s.UpdateUser(ctx, testActor, "alice@company-a.com", UserChange{
		Role: auth.RoleDomainAdmin, Status: auth.StatusSuspended, QuotaBytes: int64p(2048), ExpectRole: auth.RoleUser,
	})
	if err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}

	got, _ := s.GetUser(ctx, "alice@company-a.com")
	if got.Role != auth.RoleDomainAdmin || got.Status != auth.StatusSuspended || got.QuotaBytes != 2048 {
		t.Errorf("after UpdateUser: %+v", got)
	}
	if p := mustPrincipal(t, s); p.Role != auth.RoleDomainAdmin || p.Status != auth.StatusSuspended {
		t.Errorf("principal = %+v", p)
	}
	actions := auditActions(t, s)
	if actions[0] != "user.update alice@company-a.com role=DOMAIN_ADMIN,status=SUSPENDED,quotaBytes=2048" {
		t.Errorf("latest audit entry = %q", actions[0])
	}
}

func TestUpdateUser_QuotaAloneNeedsNoSignIn(t *testing.T) {
	s, _ := newTestStore(t)
	mustCreateUser(t, s, "alice@company-a.com", 0)

	err := s.UpdateUser(context.Background(), testActor, "alice@company-a.com", UserChange{QuotaBytes: int64p(10)})

	got, _ := s.GetUser(context.Background(), "alice@company-a.com")
	if err != nil || got.QuotaBytes != 10 {
		t.Errorf("UpdateUser(quota) = %v; user %+v", err, got)
	}
}

func TestUpdateUser_Refuses(t *testing.T) {
	cases := []struct {
		name   string
		linked bool
		email  string
		change UserChange
		want   error
	}{
		{"role of a mailbox without a sign-in", false, "alice@company-a.com", UserChange{Role: auth.RoleDomainAdmin, ExpectRole: auth.RoleUser}, ErrNoSignIn},
		{"a role that changed since it was read", true, "alice@company-a.com", UserChange{Status: auth.StatusSuspended, ExpectRole: auth.RoleDomainAdmin}, ErrUserChanged},
		{"a missing mailbox", true, "nobody@company-a.com", UserChange{QuotaBytes: int64p(1)}, ErrNoSuchUser},
		{"no change", true, "alice@company-a.com", UserChange{}, ErrInvalidChange},
		{"an unknown role", true, "alice@company-a.com", UserChange{Role: "OWNER", ExpectRole: auth.RoleUser}, ErrInvalidChange},
		{"an unknown status", true, "alice@company-a.com", UserChange{Status: "GONE", ExpectRole: auth.RoleUser}, ErrInvalidChange},
		{"a role change without the role it expects", true, "alice@company-a.com", UserChange{Role: auth.RoleDomainAdmin}, ErrInvalidChange},
		{"a negative quota", true, "alice@company-a.com", UserChange{QuotaBytes: int64p(-1)}, ErrInvalidChange},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			if tc.linked {
				linkedUser(t, s, auth.RoleUser)
			} else {
				mustCreateUser(t, s, "alice@company-a.com", 0)
			}
			before := len(auditActions(t, s))

			err := s.UpdateUser(context.Background(), testActor, tc.email, tc.change)

			if !errors.Is(err, tc.want) || len(auditActions(t, s)) != before {
				t.Errorf("UpdateUser error = %v, want %v, and no new audit entry", err, tc.want)
			}
		})
	}
}

func TestUpdateUser_NeedsAnActor(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.UpdateUser(context.Background(), Actor{}, "alice@company-a.com", UserChange{QuotaBytes: int64p(1)}); !errors.Is(err, ErrInvalidActor) {
		t.Errorf("UpdateUser without an actor = %v, want ErrInvalidActor", err)
	}
}
