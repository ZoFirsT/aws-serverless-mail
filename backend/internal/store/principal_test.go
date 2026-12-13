package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

func principalFor(user User, sub string, role auth.Role) auth.Principal {
	return auth.Principal{
		Sub: sub, UserID: user.ID, Email: user.Email, Domain: "company-a.com",
		Role: role, Status: auth.StatusActive,
	}
}

func createTestUser(t *testing.T, s *Store, email string) User {
	t.Helper()
	user, err := s.CreateUser(context.Background(), NewUser{Email: email})
	if err != nil {
		t.Fatalf("CreateUser(%s): %v", email, err)
	}
	return user
}

func stringAttr(item map[string]types.AttributeValue, attr string) string {
	if v, ok := item[attr].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func TestPutPrincipal_LinksTheMailboxAndRoundTrips(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	user := createTestUser(t, s, "alice@company-a.com")
	want := principalFor(user, "sub-a", auth.RoleDomainAdmin)

	if err := s.PutPrincipal(ctx, want); err != nil {
		t.Fatalf("PutPrincipal: %v", err)
	}
	got, err := s.GetPrincipal(ctx, "sub-a")

	if err != nil || !reflect.DeepEqual(got, &want) {
		t.Errorf("GetPrincipal = %+v, %v; want %+v", got, err, want)
	}
	state := getItem(t, client, s.table, "USR#"+user.ID, "#STATE")
	if sub := stringAttr(state, "cognitoSub"); sub != "sub-a" {
		t.Errorf("#STATE cognitoSub = %q, want sub-a", sub)
	}
}

func TestPutPrincipal_IsIdempotentAndCanChangeTheRole(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	user := createTestUser(t, s, "alice@company-a.com")

	for _, role := range []auth.Role{auth.RoleUser, auth.RoleSuperAdmin} {
		if err := s.PutPrincipal(ctx, principalFor(user, "sub-a", role)); err != nil {
			t.Fatalf("PutPrincipal(%s): %v", role, err)
		}
	}

	got, err := s.GetPrincipal(ctx, "sub-a")
	if err != nil || got == nil || got.Role != auth.RoleSuperAdmin {
		t.Errorf("GetPrincipal = %+v, %v; want role SUPER_ADMIN", got, err)
	}
}

func TestPutPrincipal_RejectsASecondLoginForTheSameMailbox(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	user := createTestUser(t, s, "alice@company-a.com")
	if err := s.PutPrincipal(ctx, principalFor(user, "sub-a", auth.RoleUser)); err != nil {
		t.Fatalf("PutPrincipal: %v", err)
	}

	err := s.PutPrincipal(ctx, principalFor(user, "sub-b", auth.RoleUser))

	if !errors.Is(err, ErrPrincipalConflict) {
		t.Errorf("second login error = %v, want ErrPrincipalConflict", err)
	}
	if got, _ := s.GetPrincipal(ctx, "sub-b"); got != nil {
		t.Errorf("rejected login was stored: %+v", got)
	}
}

func TestPutPrincipal_RejectsASubLinkedToAnotherMailbox(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	alice := createTestUser(t, s, "alice@company-a.com")
	bob := createTestUser(t, s, "bob@company-a.com")
	if err := s.PutPrincipal(ctx, principalFor(alice, "sub-a", auth.RoleUser)); err != nil {
		t.Fatalf("PutPrincipal: %v", err)
	}

	err := s.PutPrincipal(ctx, principalFor(bob, "sub-a", auth.RoleUser))

	if !errors.Is(err, ErrPrincipalConflict) {
		t.Errorf("reused sub error = %v, want ErrPrincipalConflict", err)
	}
	if sub := stringAttr(getItem(t, client, s.table, "USR#"+bob.ID, "#STATE"), "cognitoSub"); sub != "" {
		t.Errorf("bob was linked to %q although the transaction failed", sub)
	}
}

func TestPutPrincipal_UnknownMailbox(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	ghost := User{ID: "no-such-user", Email: "ghost@company-a.com"}

	err := s.PutPrincipal(ctx, principalFor(ghost, "sub-g", auth.RoleUser))

	if !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("PutPrincipal error = %v, want ErrNoSuchUser", err)
	}
	if got, _ := s.GetPrincipal(ctx, "sub-g"); got != nil {
		t.Errorf("principal for an unknown mailbox was stored: %+v", got)
	}
}

func TestGetPrincipal_Missing(t *testing.T) {
	s, _ := newTestStore(t)

	got, err := s.GetPrincipal(context.Background(), "nobody")

	if got != nil || err != nil {
		t.Errorf("GetPrincipal(missing) = %+v, %v; want nil, nil", got, err)
	}
}

func TestPutPrincipal_ValidatesBeforeWriting(t *testing.T) {
	db := &conflictDB{}
	s := New(db, "t")
	bad := principalFor(User{ID: "u1", Email: "alice@company-a.com"}, "", auth.RoleUser)

	err := s.PutPrincipal(context.Background(), bad)

	if !errors.Is(err, auth.ErrInvalidPrincipal) || db.txCalls != 0 {
		t.Errorf("PutPrincipal(invalid) = %v after %d writes; want ErrInvalidPrincipal and no write", err, db.txCalls)
	}
}

func TestPrincipalError(t *testing.T) {
	linked := map[string]types.AttributeValue{"PK": str("USR#u1"), "cognitoSub": str("sub-x")}
	tests := []struct {
		name string
		err  error
		want error
	}{
		{name: "sub taken", err: &types.TransactionCanceledException{CancellationReasons: reasons(conditionFailed, "None")}, want: ErrPrincipalConflict},
		{name: "no state item", err: &types.TransactionCanceledException{CancellationReasons: reasons("None", conditionFailed)}, want: ErrNoSuchUser},
		{
			name: "mailbox linked to another sub", want: ErrPrincipalConflict,
			err: &types.TransactionCanceledException{CancellationReasons: []types.CancellationReason{
				{Code: reasons("None")[0].Code}, {Code: reasons(conditionFailed)[0].Code, Item: linked},
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := principalError("u1", tt.err); !errors.Is(got, tt.want) {
				t.Errorf("principalError() = %v, want %v", got, tt.want)
			}
		})
	}

	other := errors.New("throttled")
	if got := principalError("u1", other); !errors.Is(got, other) || errors.Is(got, ErrPrincipalConflict) {
		t.Errorf("principalError(other) = %v, want the error wrapped", got)
	}
	if got := principalError("u1", nil); got != nil {
		t.Errorf("principalError(nil) = %v, want nil", got)
	}
}
