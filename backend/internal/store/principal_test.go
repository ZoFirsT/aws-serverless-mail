package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

func linkFor(user User, sub string, role auth.Role) auth.Link {
	return auth.Link{Sub: sub, UserID: user.ID, Email: user.Email, Domain: "company-a.com", Role: role}
}

func createTestUser(t *testing.T, s *Store, email string) User {
	t.Helper()
	_, domain, _ := strings.Cut(email, "@")
	host(t, s, domain)
	user, err := s.CreateUser(context.Background(), testActor, NewUser{Email: email})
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

func mustLink(t *testing.T, s *Store, link auth.Link) {
	t.Helper()
	if err := s.LinkPrincipal(context.Background(), testActor, link); err != nil {
		t.Fatalf("LinkPrincipal(%+v): %v", link, err)
	}
}

// mustPrincipal reads the principal of the Cognito user sub-a.
func mustPrincipal(t *testing.T, s *Store) auth.Principal {
	t.Helper()
	got, err := s.GetPrincipal(context.Background(), "sub-a")
	if err != nil || got == nil {
		t.Fatalf("GetPrincipal(sub-a) = %+v, %v", got, err)
	}
	return *got
}

func TestLinkPrincipal_LinksTheMailboxAndRoundTrips(t *testing.T) {
	s, client := newTestStore(t)
	user := createTestUser(t, s, "alice@company-a.com")

	mustLink(t, s, linkFor(user, "sub-a", auth.RoleDomainAdmin))

	want := auth.Principal{
		Sub: "sub-a", UserID: user.ID, Email: user.Email, Domain: "company-a.com",
		Role: auth.RoleDomainAdmin, Status: auth.StatusActive,
	}
	if got := mustPrincipal(t, s); got != want {
		t.Errorf("GetPrincipal = %+v, want %+v", got, want)
	}
	state := getItem(t, client, s.table, "USR#"+user.ID, "#STATE")
	if sub := stringAttr(state, "cognitoSub"); sub != "sub-a" {
		t.Errorf("#STATE cognitoSub = %q, want sub-a", sub)
	}
}

func TestLinkPrincipal_EmptyRoleKeepsTheStoredRole(t *testing.T) {
	s, _ := newTestStore(t)
	user := createTestUser(t, s, "alice@company-a.com")

	mustLink(t, s, linkFor(user, "sub-a", ""))
	if got := mustPrincipal(t, s).Role; got != auth.RoleUser {
		t.Fatalf("new principal role = %q, want USER", got)
	}
	mustLink(t, s, linkFor(user, "sub-a", auth.RoleSuperAdmin))
	mustLink(t, s, linkFor(user, "sub-a", ""))

	if got := mustPrincipal(t, s).Role; got != auth.RoleSuperAdmin {
		t.Errorf("role after a link without a role = %q, want SUPER_ADMIN", got)
	}
}

func TestLinkPrincipal_NeverLiftsASuspension(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	user := createTestUser(t, s, "alice@company-a.com")
	mustLink(t, s, linkFor(user, "sub-a", auth.RoleUser))
	_, err := client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       itemKey("SUB#sub-a", "#"),
		UpdateExpression:          aws.String("SET #status = :suspended"),
		ExpressionAttributeNames:  map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":suspended": str(string(auth.StatusSuspended))},
	})
	if err != nil {
		t.Fatalf("suspend: %v", err)
	}

	mustLink(t, s, linkFor(user, "sub-a", auth.RoleDomainAdmin))

	got := mustPrincipal(t, s)
	if got.Status != auth.StatusSuspended || got.Role != auth.RoleDomainAdmin {
		t.Errorf("GetPrincipal = %+v, want SUSPENDED and DOMAIN_ADMIN", got)
	}
}

func TestLinkPrincipal_RejectsAnEmailThatIsNotTheMailboxs(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	user := createTestUser(t, s, "alice@company-a.com")
	other := auth.Link{Sub: "sub-x", UserID: user.ID, Email: "alice@company-b.com", Domain: "company-b.com", Role: auth.RoleUser}

	err := s.LinkPrincipal(ctx, testActor, other)

	if !errors.Is(err, ErrPrincipalConflict) {
		t.Errorf("error = %v, want ErrPrincipalConflict", err)
	}
	if strings.Contains(err.Error(), "@") {
		t.Errorf("error carries an email address: %v", err)
	}
	if got, _ := s.GetPrincipal(ctx, "sub-x"); got != nil {
		t.Errorf("rejected login was stored: %+v", got)
	}
	if sub := stringAttr(getItem(t, client, s.table, "USR#"+user.ID, "#STATE"), "cognitoSub"); sub != "" {
		t.Errorf("mailbox was linked to %q", sub)
	}
}

func TestLinkPrincipal_RejectsASecondLoginForTheSameMailbox(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	user := createTestUser(t, s, "alice@company-a.com")
	mustLink(t, s, linkFor(user, "sub-a", auth.RoleUser))

	err := s.LinkPrincipal(ctx, testActor, linkFor(user, "sub-b", auth.RoleUser))

	if !errors.Is(err, ErrPrincipalConflict) || !strings.Contains(err.Error(), "sub-a") {
		t.Errorf("second login error = %v, want ErrPrincipalConflict naming sub-a", err)
	}
	if got, _ := s.GetPrincipal(ctx, "sub-b"); got != nil {
		t.Errorf("rejected login was stored: %+v", got)
	}
}

func TestLinkPrincipal_RejectsASubLinkedToAnotherMailbox(t *testing.T) {
	s, client := newTestStore(t)
	alice := createTestUser(t, s, "alice@company-a.com")
	bob := createTestUser(t, s, "bob@company-a.com")
	mustLink(t, s, linkFor(alice, "sub-a", auth.RoleUser))

	err := s.LinkPrincipal(context.Background(), testActor, linkFor(bob, "sub-a", auth.RoleUser))

	if !errors.Is(err, ErrPrincipalConflict) {
		t.Errorf("reused sub error = %v, want ErrPrincipalConflict", err)
	}
	if sub := stringAttr(getItem(t, client, s.table, "USR#"+bob.ID, "#STATE"), "cognitoSub"); sub != "" {
		t.Errorf("bob was linked to %q although the transaction failed", sub)
	}
}

func TestLinkPrincipal_UnknownMailbox(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	ghost := User{ID: "no-such-user", Email: "ghost@company-a.com"}

	err := s.LinkPrincipal(ctx, testActor, linkFor(ghost, "sub-g", auth.RoleUser))

	if !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("LinkPrincipal error = %v, want ErrNoSuchUser", err)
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

func TestLinkPrincipal_ValidatesBeforeWriting(t *testing.T) {
	db := &conflictDB{}
	s := New(db, "t")
	bad := linkFor(User{ID: "u1", Email: "alice@company-a.com"}, "", auth.RoleUser)

	err := s.LinkPrincipal(context.Background(), testActor, bad)

	if !errors.Is(err, auth.ErrInvalidPrincipal) || db.txCalls != 0 {
		t.Errorf("LinkPrincipal(invalid) = %v after %d writes; want ErrInvalidPrincipal and no write", err, db.txCalls)
	}
}

func TestPrincipalError(t *testing.T) {
	link := auth.Link{Sub: "sub-a", UserID: "u1", Email: "alice@company-a.com"}
	state := func(email, sub string) map[string]types.AttributeValue {
		return map[string]types.AttributeValue{"PK": str("USR#u1"), "email": str(email), "cognitoSub": str(sub)}
	}
	stateFailed := func(item map[string]types.AttributeValue) error {
		return &types.TransactionCanceledException{CancellationReasons: []types.CancellationReason{
			{Code: reasons("None")[0].Code}, {Code: reasons(conditionFailed)[0].Code, Item: item},
		}}
	}
	tests := []struct {
		name    string
		err     error
		want    error
		wantMsg string
	}{
		{name: "sub taken", err: &types.TransactionCanceledException{CancellationReasons: reasons(conditionFailed, "None")}, want: ErrPrincipalConflict, wantMsg: "another mailbox"},
		{name: "no state item", err: stateFailed(nil), want: ErrNoSuchUser, wantMsg: "u1"},
		{name: "mailbox linked to another sub", err: stateFailed(state(link.Email, "sub-x")), want: ErrPrincipalConflict, wantMsg: "sub-x"},
		{name: "mailbox has another address", err: stateFailed(state("bob@company-a.com", "sub-a")), want: ErrPrincipalConflict, wantMsg: "address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := principalError(link, tt.err)

			if !errors.Is(got, tt.want) || !strings.Contains(got.Error(), tt.wantMsg) {
				t.Errorf("principalError() = %v, want %v mentioning %q", got, tt.want, tt.wantMsg)
			}
			if strings.Contains(got.Error(), "@") {
				t.Errorf("error carries an email address: %v", got)
			}
		})
	}

	other := errors.New("throttled")
	if got := principalError(link, other); !errors.Is(got, other) || errors.Is(got, ErrPrincipalConflict) {
		t.Errorf("principalError(other) = %v, want the error wrapped", got)
	}
	if got := principalError(link, nil); got != nil {
		t.Errorf("principalError(nil) = %v, want nil", got)
	}
}

func TestLinkPrincipal_DoesNotAdoptAnItemWithoutAStatus(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	user := createTestUser(t, s, "alice@company-a.com")
	_, err := client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table),
		Item:      map[string]types.AttributeValue{"PK": str("SUB#sub-a"), "SK": str("#"), "userId": str(user.ID)},
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	err = s.LinkPrincipal(ctx, testActor, linkFor(user, "sub-a", auth.RoleUser))

	if err == nil {
		t.Error("LinkPrincipal on an item without a status returned nil, want an error")
	}
	if got, _ := s.GetPrincipal(ctx, "sub-a"); got == nil || got.Status != "" {
		t.Errorf("GetPrincipal = %+v, want the item left without a status", got)
	}
}
