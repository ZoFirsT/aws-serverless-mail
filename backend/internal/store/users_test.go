package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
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
		"domain.create company-a.com status=ACTIVE",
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
		{"granting super admin", true, "alice@company-a.com", UserChange{Role: auth.RoleSuperAdmin, ExpectRole: auth.RoleUser}, ErrInvalidChange},
		{"suspending a super admin", true, "alice@company-a.com", UserChange{Status: auth.StatusSuspended, ExpectRole: auth.RoleSuperAdmin}, ErrInvalidChange},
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

// adminOf links bob@company-a.com (sub-bob) as an admin with role and status,
// and returns the actor it acts as.
func adminOf(t *testing.T, s *Store, role auth.Role, status auth.Status) Actor {
	t.Helper()
	bob := createTestUser(t, s, "bob@company-a.com")
	mustLink(t, s, auth.Link{Sub: "sub-bob", UserID: bob.ID, Email: bob.Email, Domain: "company-a.com", Role: role})
	if status != auth.StatusActive {
		setStatus(t, s, "sub-bob", status)
	}
	return Actor{UserID: bob.ID, Email: bob.Email, Sub: "sub-bob"}
}

func setStatus(t *testing.T, s *Store, sub string, status auth.Status) {
	t.Helper()
	_, err := s.db.UpdateItem(context.Background(), &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey("SUB#"+sub, "#"),
		UpdateExpression:          aws.String("SET #status = :s"),
		ExpressionAttributeNames:  map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":s": str(string(status))},
	})
	if err != nil {
		t.Fatalf("set status: %v", err)
	}
}

func TestWrites_CheckTheActorInTheSameTransaction(t *testing.T) {
	cases := []struct {
		name   string
		role   auth.Role
		status auth.Status
		want   error
	}{
		{"an active domain admin", auth.RoleDomainAdmin, auth.StatusActive, nil},
		{"a suspended domain admin", auth.RoleDomainAdmin, auth.StatusSuspended, ErrActorNotAllowed},
		{"a demoted admin", auth.RoleUser, auth.StatusActive, ErrActorNotAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			ctx := context.Background()
			by := adminOf(t, s, tc.role, tc.status)
			linkedUser(t, s, auth.RoleUser)

			errs := []error{
				s.PutAlias(ctx, by, "team@company-a.com", []string{"x@company-a.com"}),
				s.UpdateUser(ctx, by, "alice@company-a.com", UserChange{Status: auth.StatusSuspended, ExpectRole: auth.RoleUser}),
			}
			_, createErr := s.CreateUser(ctx, by, NewUser{Email: "dave@company-a.com", QuotaBytes: DefaultQuotaBytes})
			errs = append(errs, createErr)

			for i, err := range errs {
				if !errors.Is(err, tc.want) {
					t.Errorf("write %d error = %v, want %v", i, err, tc.want)
				}
			}
		})
	}
}

func TestWrites_RefuseAnAdminOfAnotherDomain(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-b.com")
	by := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive)

	err := s.PutAlias(ctx, by, "team@company-b.com", []string{"x@company-b.com"})

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Errorf("PutAlias on another domain = %v, want ErrActorNotAllowed", err)
	}
}

func TestUpdateUser_TwoAdminsCannotDemoteEachOther(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	bob := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive)
	alice := linkedUser(t, s, auth.RoleDomainAdmin)
	aliceActor := Actor{UserID: alice.ID, Email: alice.Email, Sub: "sub-a"}
	demote := UserChange{Role: auth.RoleUser, ExpectRole: auth.RoleDomainAdmin}

	first := s.UpdateUser(ctx, bob, "alice@company-a.com", demote)
	second := s.UpdateUser(ctx, aliceActor, "bob@company-a.com", demote)

	if first != nil || !errors.Is(second, ErrActorNotAllowed) {
		t.Errorf("demotions = %v then %v; want the second refused", first, second)
	}
}

func TestUpdateUser_RefusesTheActorsOwnPrincipal(t *testing.T) {
	s, _ := newTestStore(t)
	bob := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive)

	err := s.UpdateUser(context.Background(), bob, "bob@company-a.com", UserChange{Role: auth.RoleUser, ExpectRole: auth.RoleDomainAdmin})

	if !errors.Is(err, ErrInvalidChange) {
		t.Errorf("UpdateUser(self) = %v, want ErrInvalidChange", err)
	}
}

func TestUpdateUser_AFailedRoleCheckWritesNoQuota(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	linkedUser(t, s, auth.RoleUser)

	err := s.UpdateUser(ctx, testActor, "alice@company-a.com", UserChange{
		Status: auth.StatusSuspended, QuotaBytes: int64p(1), ExpectRole: auth.RoleDomainAdmin,
	})

	got, _ := s.GetUser(ctx, "alice@company-a.com")
	if !errors.Is(err, ErrUserChanged) || got.QuotaBytes != 0 || got.Status != auth.StatusActive {
		t.Errorf("UpdateUser = %v; user %+v; want ErrUserChanged and nothing written", err, got)
	}
}

func TestUpdateUser_QuotaAloneLeavesThePrincipal(t *testing.T) {
	s, _ := newTestStore(t)
	linkedUser(t, s, auth.RoleDomainAdmin)

	if err := s.UpdateUser(context.Background(), testActor, "alice@company-a.com", UserChange{QuotaBytes: int64p(7)}); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}

	if p := mustPrincipal(t, s); p.Role != auth.RoleDomainAdmin || p.Status != auth.StatusActive {
		t.Errorf("principal = %+v, want it unchanged", p)
	}
}

// Every path that sends mail for a user reads the address, not the principal.
func TestUpdateUser_ASuspensionShowsOnTheAddressUntilItIsLifted(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	linkedUser(t, s, auth.RoleUser)
	suspended := func() bool {
		t.Helper()
		entry, err := s.GetAddress(ctx, "alice@company-a.com")
		if err != nil || entry == nil || entry.Type != routing.AddressUser || entry.UserID == "" {
			t.Fatalf("GetAddress = %+v, %v", entry, err)
		}
		return entry.Suspended
	}
	if suspended() {
		t.Fatal("a new user's address is suspended")
	}

	for _, step := range []struct {
		change UserChange
		want   bool
	}{
		{UserChange{Status: auth.StatusSuspended, ExpectRole: auth.RoleUser}, true},
		{UserChange{Role: auth.RoleDomainAdmin, ExpectRole: auth.RoleUser}, true}, // a role change leaves it
		{UserChange{Status: auth.StatusActive, ExpectRole: auth.RoleDomainAdmin}, false},
	} {
		if err := s.UpdateUser(ctx, testActor, "alice@company-a.com", step.change); err != nil {
			t.Fatalf("UpdateUser(%+v): %v", step.change, err)
		}
		if got := suspended(); got != step.want {
			t.Errorf("after %+v: suspended = %v, want %v", step.change, got, step.want)
		}
	}
}
