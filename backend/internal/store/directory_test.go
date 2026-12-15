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

func primary(name string) routing.Domain {
	return routing.Domain{Name: name, Status: routing.DomainActive, Type: routing.DomainPrimary}
}

func TestCreateDomain_RegistersItAndNeverOverwrites(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	suspended := routing.Domain{Name: "company-a.com", Status: routing.DomainSuspended, Type: routing.DomainPrimary}

	if err := s.CreateDomain(ctx, testActor, suspended); err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}
	err := s.CreateDomain(ctx, testActor, primary("company-a.com"))

	if !errors.Is(err, ErrDomainExists) {
		t.Fatalf("second CreateDomain error = %v, want ErrDomainExists", err)
	}
	// #47: adding the domain again must not lift its suspension.
	if got, _ := s.GetDomain(ctx, "company-a.com"); got == nil || got.Status != routing.DomainSuspended {
		t.Errorf("domain after the refused create = %+v, want it still SUSPENDED", got)
	}
}

func TestSetDomainDNS_RejectsBadNames(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.SetDomainDNS(context.Background(), testActor, "a#b.com", DomainDNS{}); !errors.Is(err, ErrInvalidDomain) {
		t.Errorf("SetDomainDNS(bad name) error = %v, want ErrInvalidDomain", err)
	}
}

func TestCreateDomain_RejectsBadNames(t *testing.T) {
	s, _ := newTestStore(t)
	for _, name := range []string{"", "Company-A.com", "a#b.com", "nodot", " spaced.com"} {
		if err := s.CreateDomain(context.Background(), testActor, primary(name)); !errors.Is(err, ErrInvalidDomain) {
			t.Errorf("CreateDomain(%q) error = %v, want ErrInvalidDomain", name, err)
		}
	}
}

func TestListDomains_ReturnsEveryDomainWithItsDNSDetails(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	for _, name := range []string{"zeta.com", "alpha.com"} {
		if err := s.CreateDomain(ctx, testActor, primary(name)); err != nil {
			t.Fatalf("CreateDomain(%s): %v", name, err)
		}
	}
	if err := s.SetDomainDNS(ctx, testActor, "alpha.com", DomainDNS{DKIMTokens: []string{"t1", "t2", "t3"}, MailFromLabel: "bounce"}); err != nil {
		t.Fatalf("SetDomainDNS: %v", err)
	}

	got, err := s.ListDomains(ctx)

	if err != nil {
		t.Fatalf("ListDomains: %v", err)
	}
	want := []DomainInfo{
		{Domain: primary("alpha.com"), DNS: DomainDNS{DKIMTokens: []string{"t1", "t2", "t3"}, MailFromLabel: "bounce"}},
		{Domain: primary("zeta.com")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ListDomains() = %+v\nwant %+v", got, want)
	}
	if info, err := s.GetDomainInfo(ctx, "alpha.com"); err != nil || !reflect.DeepEqual(info, &want[0]) {
		t.Errorf("GetDomainInfo() = %+v, %v", info, err)
	}
	if err := s.SetDomainDNS(ctx, testActor, "missing.com", DomainDNS{}); !errors.Is(err, ErrNoSuchDomain) {
		t.Errorf("SetDomainDNS(missing) error = %v, want ErrNoSuchDomain", err)
	}
}

func TestListUsers_ShowsEachMailboxWithItsSignIn(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	alice := mustCreateUser(t, s, "alice@company-a.com", 5000)
	bob := mustCreateUser(t, s, "bob@company-a.com", 0)
	mustCreateUser(t, s, "carol@company-b.com", 0)
	link := auth.Link{Sub: "sub-alice", UserID: alice.ID, Email: alice.Email, Domain: "company-a.com", Role: auth.RoleDomainAdmin}
	if err := s.LinkPrincipal(ctx, testActor, link); err != nil {
		t.Fatalf("LinkPrincipal: %v", err)
	}

	page, err := s.ListUsers(ctx, "company-a.com", "", 50)

	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	want := []UserSummary{
		{UserID: alice.ID, Email: "alice@company-a.com", Role: auth.RoleDomainAdmin, Status: auth.StatusActive, QuotaBytes: 5000, SignIn: true},
		{UserID: bob.ID, Email: "bob@company-a.com"},
	}
	if !reflect.DeepEqual(page.Users, want) || page.NextCursor != "" {
		t.Errorf("ListUsers() = %+v next %q\nwant %+v", page.Users, page.NextCursor, want)
	}
}

func TestListUsers_PagesByLocalPart(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	for _, email := range []string{"a@company-a.com", "b@company-a.com", "c@company-a.com"} {
		mustCreateUser(t, s, email, 0)
	}

	first, err := s.ListUsers(ctx, "company-a.com", "", 2)
	if err != nil {
		t.Fatalf("ListUsers page 1: %v", err)
	}
	second, err := s.ListUsers(ctx, "company-a.com", first.NextCursor, 2)
	if err != nil {
		t.Fatalf("ListUsers page 2: %v", err)
	}

	if emails(first.Users) != "a@company-a.com,b@company-a.com" || first.NextCursor != "b" {
		t.Errorf("page 1 = %s next %q", emails(first.Users), first.NextCursor)
	}
	if emails(second.Users) != "c@company-a.com" || second.NextCursor != "" {
		t.Errorf("page 2 = %s next %q", emails(second.Users), second.NextCursor)
	}
	// A full last page has no cursor, so the client never fetches an empty page.
	if exact, err := s.ListUsers(ctx, "company-a.com", "", 3); err != nil || exact.NextCursor != "" || len(exact.Users) != 3 {
		t.Errorf("exact page = %+v, %v; want 3 users and no cursor", exact, err)
	}
}

func TestListUsers_IgnoresASignInThatPointsElsewhere(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	alice := mustCreateUser(t, s, "alice@company-a.com", 0)
	// A stale entry: its sub now belongs to another mailbox.
	putRaw(t, client, s.table, map[string]string{"PK": "DOM#company-a.com", "SK": "USR#alice", "userId": alice.ID, "email": alice.Email, "cognitoSub": "sub-x"})
	putRaw(t, client, s.table, map[string]string{"PK": "SUB#sub-x", "SK": "#", "userId": "someone-else", "role": "SUPER_ADMIN", "status": "ACTIVE"})

	page, err := s.ListUsers(ctx, "company-a.com", "", 10)

	if err != nil || len(page.Users) != 1 || page.Users[0].SignIn || page.Users[0].Role != "" {
		t.Errorf("ListUsers() = %+v, %v; want alice without a sign-in", page.Users, err)
	}
}

func TestCreateUserAndPutAlias_NeedAHostedDomain(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	_, userErr := s.CreateUser(ctx, testActor, NewUser{Email: "alice@nowhere.com"})
	aliasErr := s.PutAlias(ctx, testActor, "team@nowhere.com", []string{"alice@company-a.com"})

	if !errors.Is(userErr, ErrNoSuchDomain) || !errors.Is(aliasErr, ErrNoSuchDomain) {
		t.Errorf("CreateUser error = %v, PutAlias error = %v; want ErrNoSuchDomain", userErr, aliasErr)
	}
	if entry, _ := s.GetAddress(ctx, "alice@nowhere.com"); entry != nil {
		t.Errorf("address written on an unhosted domain: %+v", entry)
	}
}

func TestPutAlias_IndexesItAndNeverReplacesAMailbox(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	mustCreateUser(t, s, "alice@company-a.com", 0)

	if err := s.PutAlias(ctx, testActor, "team@company-a.com", []string{"alice@company-a.com"}); err != nil {
		t.Fatalf("PutAlias: %v", err)
	}
	if err := s.PutAlias(ctx, testActor, "team@company-a.com", []string{"alice@company-a.com", "x@else.com", "alice@company-a.com"}); err != nil {
		t.Fatalf("PutAlias (update targets): %v", err)
	}
	// From the review of #45: an alias must never take over a mailbox's address.
	err := s.PutAlias(ctx, testActor, "alice@company-a.com", []string{"evil@else.com"})

	if !errors.Is(err, ErrAddressTaken) {
		t.Errorf("PutAlias over a mailbox error = %v, want ErrAddressTaken", err)
	}
	if entry, _ := s.GetAddress(ctx, "alice@company-a.com"); entry == nil || entry.Type != routing.AddressUser {
		t.Errorf("mailbox address after the refused alias = %+v", entry)
	}
	aliases, err := s.ListAliases(ctx, "company-a.com")
	want := []Alias{{Email: "team@company-a.com", Targets: []string{"alice@company-a.com", "x@else.com"}}}
	if err != nil || !reflect.DeepEqual(aliases, want) {
		t.Errorf("ListAliases() = %+v, %v; want %+v", aliases, err, want)
	}
	if err := s.PutAlias(ctx, testActor, "team@company-a.com", nil); !errors.Is(err, ErrInvalidAlias) {
		t.Errorf("PutAlias without targets error = %v, want ErrInvalidAlias", err)
	}
}

func TestReindex_IndexesDataWrittenBeforeTheIndexExisted(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	// What mailctl wrote before this change: no registry and no DOM# entries.
	putRaw(t, client, s.table, map[string]string{"PK": "DOM#old.com", "SK": "#META", "status": "ACTIVE", "type": "PRIMARY"})
	putRaw(t, client, s.table, map[string]string{"PK": "ADDR#ann@old.com", "SK": "#", "type": "USER", "userId": "u-ann"})
	putRaw(t, client, s.table, map[string]string{"PK": "USR#u-ann", "SK": "#STATE", "email": "ann@old.com", "cognitoSub": "sub-ann"})
	putRaw(t, client, s.table, map[string]string{"PK": "ADDR#info@old.com", "SK": "#", "type": "ALIAS"})
	setTargets(t, client, s.table, "ADDR#info@old.com", "ann@old.com")
	// Mailbox and alias entries where they lived before they had their own partitions.
	putRaw(t, client, s.table, map[string]string{"PK": "DOM#old.com", "SK": "ALS#info", "email": "info@old.com"})
	putRaw(t, client, s.table, map[string]string{"PK": "DOM#old.com", "SK": "USR#ann", "email": "ann@old.com", "userId": "u-ann"})

	first, err := s.Reindex(ctx, client)
	if err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	second, err := s.Reindex(ctx, client)
	if err != nil {
		t.Fatalf("second Reindex: %v", err)
	}

	if first != (ReindexResult{Domains: 1, Users: 1, Aliases: 1, Moved: 2}) || second != (ReindexResult{}) {
		t.Errorf("Reindex() = %+v then %+v; want 1/1/1 and 2 moved, then nothing", first, second)
	}
	if entry := getItem(t, client, s.table, "MBX#old.com", "ann"); stringAttr(entry, "cognitoSub") != "sub-ann" {
		t.Errorf("MBX# entry = %v, want the sign-in from #STATE", entry)
	}
	for _, sk := range []string{"ALS#info", "USR#ann"} {
		if legacy := getItem(t, client, s.table, "DOM#old.com", sk); legacy != nil {
			t.Errorf("legacy entry %s still there: %v", sk, legacy)
		}
	}
	domains, _ := s.ListDomains(ctx)
	users, _ := s.ListUsers(ctx, "old.com", "", 50)
	aliases, _ := s.ListAliases(ctx, "old.com")
	if len(domains) != 1 || emails(users.Users) != "ann@old.com" || len(aliases) != 1 || aliases[0].Targets[0] != "ann@old.com" {
		t.Errorf("after Reindex: domains %+v users %+v aliases %+v", domains, users.Users, aliases)
	}
}

// host makes sure the domain is hosted, as CreateUser and PutAlias require.
func host(t *testing.T, s *Store, name string) {
	t.Helper()
	if err := s.CreateDomain(context.Background(), testActor, primary(name)); err != nil && !errors.Is(err, ErrDomainExists) {
		t.Fatalf("CreateDomain(%s): %v", name, err)
	}
}

func mustCreateUser(t *testing.T, s *Store, email string, quota int64) User {
	t.Helper()
	_, domain, _ := strings.Cut(email, "@")
	host(t, s, domain)
	u, err := s.CreateUser(context.Background(), testActor, NewUser{Email: email, QuotaBytes: quota})
	if err != nil {
		t.Fatalf("CreateUser(%s): %v", email, err)
	}
	return u
}

func emails(users []UserSummary) string {
	out := ""
	for i, u := range users {
		if i > 0 {
			out += ","
		}
		out += u.Email
	}
	return out
}

func putRaw(t *testing.T, client *dynamodb.Client, table string, attrs map[string]string) {
	t.Helper()
	item := map[string]types.AttributeValue{}
	for k, v := range attrs {
		item[k] = &types.AttributeValueMemberS{Value: v}
	}
	if _, err := client.PutItem(context.Background(), &dynamodb.PutItemInput{TableName: aws.String(table), Item: item}); err != nil {
		t.Fatalf("PutItem: %v", err)
	}
}

func setTargets(t *testing.T, client *dynamodb.Client, table, pk string, targets ...string) {
	t.Helper()
	list := make([]types.AttributeValue, len(targets))
	for i, target := range targets {
		list[i] = &types.AttributeValueMemberS{Value: target}
	}
	_, err := client.UpdateItem(context.Background(), &dynamodb.UpdateItemInput{
		TableName:                 aws.String(table),
		Key:                       map[string]types.AttributeValue{"PK": &types.AttributeValueMemberS{Value: pk}, "SK": &types.AttributeValueMemberS{Value: "#"}},
		UpdateExpression:          aws.String("SET targets = :t"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":t": &types.AttributeValueMemberL{Value: list}},
	})
	if err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}
}

func TestReindex_CountsAddressesItCannotIndex(t *testing.T) {
	s, client := newTestStore(t)
	putRaw(t, client, s.table, map[string]string{"PK": "ADDR#no-at-sign", "SK": "#", "type": "USER", "userId": "u-x"})
	putRaw(t, client, s.table, map[string]string{"PK": "ADDR#odd@old.com", "SK": "#", "type": "FORWARD"})
	putRaw(t, client, s.table, map[string]string{"PK": "ADDR#nobody@old.com", "SK": "#", "type": "USER"})

	got, err := s.Reindex(context.Background(), client)

	if err != nil || got != (ReindexResult{Skipped: 3}) {
		t.Errorf("Reindex() = %+v, %v; want 3 skipped", got, err)
	}
}
