package main

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeStore struct {
	domains    []routing.Domain
	users      []store.NewUser
	addresses  []routing.AddressEntry
	principals []auth.Principal
	existing   map[string]*auth.Principal // sub -> principal already stored
}

func (f *fakeStore) PutDomain(_ context.Context, d routing.Domain) error {
	f.domains = append(f.domains, d)
	return nil
}

func (f *fakeStore) CreateUser(_ context.Context, u store.NewUser) (store.User, error) {
	f.users = append(f.users, u)
	return store.User{ID: "u1", Email: strings.ToLower(u.Email)}, nil
}

func (f *fakeStore) PutAddress(_ context.Context, a routing.AddressEntry) error {
	f.addresses = append(f.addresses, a)
	return nil
}

func (f *fakeStore) GetAddress(_ context.Context, email string) (*routing.AddressEntry, error) {
	for _, a := range f.addresses {
		if a.Email == email {
			return &a, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) GetPrincipal(_ context.Context, sub string) (*auth.Principal, error) {
	return f.existing[sub], nil
}

func (f *fakeStore) PutPrincipal(_ context.Context, p auth.Principal) error {
	f.principals = append(f.principals, p)
	return nil
}

// fakeLogins stands in for Cognito.
type fakeLogins struct {
	result login
	err    error
	calls  [][2]string // email, domain
}

func (f *fakeLogins) CreateLogin(_ context.Context, email, domain string) (login, error) {
	f.calls = append(f.calls, [2]string{email, domain})
	return f.result, f.err
}

func runWith(t *testing.T, s *fakeStore, l *fakeLogins, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(context.Background(), args, &out, func(context.Context) (services, error) {
		return services{store: s, logins: l}, nil
	})
	return out.String(), err
}

func newLogins() *fakeLogins {
	return &fakeLogins{result: login{Sub: "sub-1", Created: true}}
}

func TestRun_DomainAdd(t *testing.T) {
	s := &fakeStore{}

	out, err := runWith(t, s, newLogins(), "domain", "add", "--catch-all", "Info@Example.com", "Example.com")

	want := []routing.Domain{{Name: "example.com", Status: routing.DomainActive, Type: routing.DomainPrimary, CatchAll: "info@example.com"}}
	if err != nil || !reflect.DeepEqual(s.domains, want) || !strings.Contains(out, "ACTIVE") {
		t.Errorf("err=%v domains=%+v out=%q", err, s.domains, out)
	}
}

func TestRun_UserAddConvertsQuotaAndCreatesTheSignIn(t *testing.T) {
	s, l := &fakeStore{}, newLogins()

	out, err := runWith(t, s, l, "user", "add", "--quota-mb", "5", "Hello@Example.com")

	if err != nil || len(s.users) != 1 || s.users[0].QuotaBytes != 5*bytesPerMB {
		t.Fatalf("err=%v users=%+v", err, s.users)
	}
	if !reflect.DeepEqual(l.calls, [][2]string{{"hello@example.com", "example.com"}}) {
		t.Errorf("CreateLogin calls = %v", l.calls)
	}
	want := []auth.Principal{{Sub: "sub-1", UserID: "u1", Email: "hello@example.com", Domain: "example.com", Role: auth.RoleUser, Status: auth.StatusActive}}
	if !reflect.DeepEqual(s.principals, want) {
		t.Errorf("principals = %+v, want %+v", s.principals, want)
	}
	if !strings.Contains(out, "invitation") {
		t.Errorf("output does not mention the invitation: %q", out)
	}
}

func TestRun_UserAddWithRole(t *testing.T) {
	s := &fakeStore{}

	if _, err := runWith(t, s, newLogins(), "user", "add", "--role", "domain-admin", "admin@example.com"); err != nil {
		t.Fatalf("user add: %v", err)
	}

	if len(s.principals) != 1 || s.principals[0].Role != auth.RoleDomainAdmin {
		t.Errorf("principals = %+v, want one DOMAIN_ADMIN", s.principals)
	}
}

func TestRun_UserAddSaysHowToRetryWhenCognitoFails(t *testing.T) {
	s := &fakeStore{}
	l := &fakeLogins{err: errors.New("user pool not found")}

	out, err := runWith(t, s, l, "user", "add", "hello@example.com")

	if err == nil || !strings.Contains(err.Error(), "mailctl user invite hello@example.com") {
		t.Errorf("error = %v, want a retry hint", err)
	}
	if !strings.Contains(out, "created") || len(s.principals) != 0 {
		t.Errorf("out=%q principals=%+v; want the mailbox reported and no principal", out, s.principals)
	}
}

func TestRun_UserInviteLinksAnExistingMailbox(t *testing.T) {
	s := &fakeStore{addresses: []routing.AddressEntry{{Email: "hello@example.com", Type: routing.AddressUser, UserID: "u7"}}}
	l := &fakeLogins{result: login{Sub: "sub-7"}}

	out, err := runWith(t, s, l, "user", "invite", "--role", "SUPER_ADMIN", "Hello@Example.com")

	want := []auth.Principal{{Sub: "sub-7", UserID: "u7", Email: "hello@example.com", Domain: "example.com", Role: auth.RoleSuperAdmin, Status: auth.StatusActive}}
	if err != nil || !reflect.DeepEqual(s.principals, want) {
		t.Errorf("err=%v principals=%+v", err, s.principals)
	}
	if !strings.Contains(out, "existing") {
		t.Errorf("output does not say the Cognito user already existed: %q", out)
	}
}

func TestRun_UserInviteKeepsASuspension(t *testing.T) {
	s := &fakeStore{
		addresses: []routing.AddressEntry{{Email: "hello@example.com", Type: routing.AddressUser, UserID: "u7"}},
		existing:  map[string]*auth.Principal{"sub-7": {Sub: "sub-7", UserID: "u7", Status: auth.StatusSuspended}},
	}
	l := &fakeLogins{result: login{Sub: "sub-7"}}

	if _, err := runWith(t, s, l, "user", "invite", "hello@example.com"); err != nil {
		t.Fatalf("user invite: %v", err)
	}

	if len(s.principals) != 1 || s.principals[0].Status != auth.StatusSuspended {
		t.Errorf("principals = %+v, want the suspension kept", s.principals)
	}
}

func TestRun_UserInviteRejectsAddressesThatAreNotMailboxes(t *testing.T) {
	s := &fakeStore{addresses: []routing.AddressEntry{{Email: "team@example.com", Type: routing.AddressAlias, Targets: []string{"a@example.com"}}}}

	for _, email := range []string{"team@example.com", "nobody@example.com"} {
		l := newLogins()
		if _, err := runWith(t, s, l, "user", "invite", email); err == nil || len(l.calls) != 0 {
			t.Errorf("invite %s: err=%v Cognito calls=%d; want an error and no Cognito user", email, err, len(l.calls))
		}
	}
}

func TestRun_AliasAdd(t *testing.T) {
	s := &fakeStore{}

	_, err := runWith(t, s, newLogins(), "alias", "add", "Team@Example.com", "a@example.com, B@example.com")

	want := []routing.AddressEntry{{Email: "team@example.com", Type: routing.AddressAlias, Targets: []string{"a@example.com", "b@example.com"}}}
	if err != nil || !reflect.DeepEqual(s.addresses, want) {
		t.Errorf("err=%v addresses=%+v", err, s.addresses)
	}
}

func TestRun_DNSPrintsTheEightRecords(t *testing.T) {
	out, err := runWith(t, &fakeStore{}, newLogins(), "dns", "--dkim", strings.Repeat("a", 32)+","+strings.Repeat("b", 32)+","+strings.Repeat("c", 32), "--mail-from", "gossip", "example.com")

	if err != nil {
		t.Fatalf("dns: %v", err)
	}
	if lines := strings.Count(out, "\tIN\t"); lines != 8 {
		t.Errorf("printed %d records, want 8:\n%s", lines, out)
	}
	if !strings.Contains(out, "gossip.example.com.") {
		t.Errorf("MAIL FROM label not used:\n%s", out)
	}
}

func TestRun_RejectsBadUsage(t *testing.T) {
	for _, args := range [][]string{
		{}, {"domain"}, {"domain", "remove", "x.com"}, {"domain", "add"}, {"user", "add", "--quota-mb", "-1", "a@b.c"},
		{"user", "add", "--role", "root", "a@b.c"}, {"user", "invite"}, {"user", "invite", "--role", "root", "a@b.c"},
		{"alias", "add", "only-one-arg"}, {"alias", "add", "a@b.c", " , "}, {"widget", "add", "x"}, {"dns"},
	} {
		if _, err := runWith(t, &fakeStore{}, newLogins(), args...); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) error = %v, want errUsage", args, err)
		}
	}
}

func TestRun_DNSValidatesInput(t *testing.T) {
	if _, err := runWith(t, &fakeStore{}, newLogins(), "dns", "--dkim", "short", "example.com"); err == nil || errors.Is(err, errUsage) {
		t.Errorf("dns with bad tokens: err = %v, want a validation error", err)
	}
}
