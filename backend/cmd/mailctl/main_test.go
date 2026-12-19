package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeStore struct {
	domains   []routing.Domain
	users     []store.NewUser
	addresses []routing.AddressEntry
	links     []auth.Link
	existing  map[string]*auth.Principal // sub -> principal already stored
	linkErr   error
	reindexed store.ReindexResult
	scanner   store.Scanner
	dns       map[string]store.DomainDNS
}

func (f *fakeStore) SetDomainDNS(_ context.Context, by store.Actor, name string, dns store.DomainDNS) error {
	if by != operator {
		return fmt.Errorf("actor = %+v, want mailctl", by)
	}
	if d, _ := f.GetDomain(context.Background(), name); d == nil {
		return store.ErrNoSuchDomain
	}
	if f.dns == nil {
		f.dns = map[string]store.DomainDNS{}
	}
	f.dns[name] = dns
	return nil
}

// fakeIdentities stands in for SES.
type fakeIdentities struct {
	dns store.DomainDNS
	err error
}

func (f fakeIdentities) DomainDNS(context.Context, string) (store.DomainDNS, error) {
	return f.dns, f.err
}

func (f *fakeStore) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	for _, d := range f.domains {
		if d.Name == name {
			return &d, nil
		}
	}
	return nil, nil
}

// withDomains returns a store that already has these domains.
func withDomains(names ...string) *fakeStore {
	f := &fakeStore{}
	for _, name := range names {
		f.domains = append(f.domains, routing.Domain{Name: name, Status: routing.DomainActive, Type: routing.DomainPrimary})
	}
	return f
}

// CreateDomain mirrors the store: it never replaces a domain.
func (f *fakeStore) CreateDomain(ctx context.Context, by store.Actor, d routing.Domain) error {
	if by != operator {
		return fmt.Errorf("actor = %+v, want mailctl", by)
	}
	if old, _ := f.GetDomain(ctx, d.Name); old != nil {
		return fmt.Errorf("%w: %s", store.ErrDomainExists, d.Name)
	}
	f.domains = append(f.domains, d)
	return nil
}

func (f *fakeStore) Reindex(_ context.Context, scanner store.Scanner) (store.ReindexResult, error) {
	f.scanner = scanner
	return f.reindexed, nil
}

func (f *fakeStore) CreateUser(_ context.Context, by store.Actor, u store.NewUser) (store.User, error) {
	if by != operator {
		return store.User{}, fmt.Errorf("actor %+v, want the operator", by)
	}
	f.users = append(f.users, u)
	return store.User{ID: "u1", Email: strings.ToLower(u.Email)}, nil
}

func (f *fakeStore) PutAlias(_ context.Context, by store.Actor, email string, targets []string) error {
	if by != operator {
		return fmt.Errorf("actor %+v, want the operator", by)
	}
	f.addresses = append(f.addresses, routing.AddressEntry{Email: email, Type: routing.AddressAlias, Targets: targets})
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

// LinkPrincipal mirrors the store: it never changes a status, and an empty
// role keeps the stored one.
func (f *fakeStore) LinkPrincipal(_ context.Context, by store.Actor, l auth.Link) error {
	if by != operator {
		return fmt.Errorf("actor %+v, want the operator", by)
	}
	f.links = append(f.links, l)
	if f.linkErr != nil {
		return f.linkErr
	}
	p := auth.Principal{Sub: l.Sub, UserID: l.UserID, Email: l.Email, Domain: l.Domain, Role: l.Role, Status: auth.StatusActive}
	if old := f.existing[l.Sub]; old != nil {
		p.Status = old.Status
		if p.Role == "" {
			p.Role = old.Role
		}
	}
	if p.Role == "" {
		p.Role = auth.RoleUser
	}
	if f.existing == nil {
		f.existing = map[string]*auth.Principal{}
	}
	f.existing[l.Sub] = &p
	return nil
}

// fakeLogins stands in for Cognito.
type fakeLogins struct {
	result cognito.Login
	err    error
	calls  [][2]string // email, domain
}

func (f *fakeLogins) CreateLogin(_ context.Context, email, domain string) (cognito.Login, error) {
	f.calls = append(f.calls, [2]string{email, domain})
	return f.result, f.err
}

func runWith(t *testing.T, s *fakeStore, l *fakeLogins, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(context.Background(), args, &out, func(context.Context) (services, error) {
		return services{store: s, logins: l, scanner: fakeScanner{}, identities: fakeIdentities{dns: store.DomainDNS{DKIMTokens: testTokens, MailFromLabel: "bounce"}}}, nil
	})
	return out.String(), err
}

// fakeScanner is never called: the fake store does not scan.
type fakeScanner struct{ store.Scanner }

func newLogins() *fakeLogins {
	return &fakeLogins{result: cognito.Login{Sub: "sub-1", Created: true, TemporaryPassword: "Temp-first-1"}}
}

func TestRun_DomainAdd(t *testing.T) {
	s := &fakeStore{}

	out, err := runWith(t, s, newLogins(), "domain", "add", "--catch-all", "Info@Example.com", "Example.com")

	want := []routing.Domain{{Name: "example.com", Status: routing.DomainActive, Type: routing.DomainPrimary, CatchAll: "info@example.com"}}
	if err != nil || !reflect.DeepEqual(s.domains, want) || !strings.Contains(out, "ACTIVE") {
		t.Errorf("err=%v domains=%+v out=%q", err, s.domains, out)
	}
}

func TestRun_DomainAddNeverReplacesADomain(t *testing.T) {
	s := &fakeStore{domains: []routing.Domain{{Name: "example.com", Status: routing.DomainSuspended, Type: routing.DomainPrimary}}}

	_, err := runWith(t, s, newLogins(), "domain", "add", "example.com")

	if !errors.Is(err, store.ErrDomainExists) || !strings.Contains(err.Error(), "unchanged") {
		t.Errorf("domain add on an existing domain: err = %v", err)
	}
	if len(s.domains) != 1 || s.domains[0].Status != routing.DomainSuspended {
		t.Errorf("domains = %+v, want the suspension kept", s.domains)
	}
}

func TestRun_DomainDNSSyncStoresWhatSESHas(t *testing.T) {
	s := withDomains("example.com")

	out, err := runWith(t, s, newLogins(), "domain", "dns-sync", "Example.com")

	want := store.DomainDNS{DKIMTokens: testTokens, MailFromLabel: "bounce"}
	if err != nil || !reflect.DeepEqual(s.dns["example.com"], want) || out != "domain example.com: stored 3 DKIM tokens and MAIL FROM label \"bounce\"\n" {
		t.Errorf("dns-sync: err = %v, dns = %+v, out = %q", err, s.dns, out)
	}
}

func TestRun_DomainDNSSyncStoresNothingTheTableCannotShow(t *testing.T) {
	s := withDomains("example.com")
	var out bytes.Buffer

	err := run(context.Background(), []string{"domain", "dns-sync", "example.com"}, &out, func(context.Context) (services, error) {
		bad := fakeIdentities{dns: store.DomainDNS{DKIMTokens: []string{"x", "y", "z"}, MailFromLabel: "bounce"}}
		return services{store: s, logins: newLogins(), identities: bad}, nil
	})

	if err == nil || len(s.dns) != 0 {
		t.Errorf("dns-sync with bad tokens: err = %v, stored %+v", err, s.dns)
	}
}

func TestRun_DomainDNSSyncNeedsAHostedDomain(t *testing.T) {
	_, err := runWith(t, &fakeStore{}, newLogins(), "domain", "dns-sync", "example.com")

	if !errors.Is(err, store.ErrNoSuchDomain) {
		t.Errorf("dns-sync on a missing domain: err = %v, want ErrNoSuchDomain", err)
	}
}

func TestRun_DirectoryReindexReportsWhatItIndexed(t *testing.T) {
	s := &fakeStore{reindexed: store.ReindexResult{Domains: 1, Users: 2, Aliases: 3, Skipped: 4, Moved: 5}}

	out, err := runWith(t, s, newLogins(), "directory", "reindex")

	want := "indexed 1 domains, 2 mailboxes and 3 aliases; moved 5 legacy directory entries; skipped 4 malformed addresses\n"
	if err != nil || out != want || s.scanner == nil {
		t.Errorf("directory reindex: err = %v, out = %q, scanner = %v", err, out, s.scanner)
	}
}

func TestRun_UserAddConvertsQuotaAndCreatesTheSignIn(t *testing.T) {
	s, l := withDomains("example.com"), newLogins()

	out, err := runWith(t, s, l, "user", "add", "--quota-mb", "5", "Hello@Example.com")

	if err != nil || len(s.users) != 1 || s.users[0].QuotaBytes != 5*bytesPerMB {
		t.Fatalf("err=%v users=%+v", err, s.users)
	}
	if !reflect.DeepEqual(l.calls, [][2]string{{"hello@example.com", "example.com"}}) {
		t.Errorf("CreateLogin calls = %v", l.calls)
	}
	want := []auth.Link{{Sub: "sub-1", UserID: "u1", Email: "hello@example.com", Domain: "example.com", Role: auth.RoleUser}}
	if !reflect.DeepEqual(s.links, want) {
		t.Errorf("links = %+v, want %+v", s.links, want)
	}
	if !strings.Contains(out, "ACTIVE as USER") || !strings.Contains(out, "temporary password: Temp-first-1") {
		t.Errorf("output does not give the temporary password")
	}
}

func TestRun_UserAddWithRole(t *testing.T) {
	s := withDomains("example.com")

	if _, err := runWith(t, s, newLogins(), "user", "add", "--role", "domain-admin", "admin@example.com"); err != nil {
		t.Fatalf("user add: %v", err)
	}

	if len(s.links) != 1 || s.links[0].Role != auth.RoleDomainAdmin {
		t.Errorf("links = %+v, want one DOMAIN_ADMIN", s.links)
	}
}

func TestRun_UserAddAndInviteNeedAKnownDomain(t *testing.T) {
	mailbox := []routing.AddressEntry{{Email: "hello@nowhere.com", Type: routing.AddressUser, UserID: "u7"}}
	for _, args := range [][]string{
		{"user", "add", "hello@nowhere.com"},
		{"user", "invite", "hello@nowhere.com"},
	} {
		s, l := withDomains("example.com"), newLogins()
		s.addresses = mailbox

		_, err := runWith(t, s, l, args...)

		if err == nil || !strings.Contains(err.Error(), "mailctl domain add nowhere.com") {
			t.Errorf("run(%q) error = %v, want a domain hint", args, err)
		}
		if len(s.users) != 0 || len(l.calls) != 0 {
			t.Errorf("run(%q) created users=%d Cognito calls=%d; want none", args, len(s.users), len(l.calls))
		}
	}
}

func TestRun_UserAddSaysHowToRetryWhenCognitoFails(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "default role", args: []string{"user", "add", "hello@example.com"}, want: "`mailctl user invite hello@example.com`"},
		{name: "admin role", args: []string{"user", "add", "--role", "super_admin", "hello@example.com"}, want: "`mailctl user invite --role SUPER_ADMIN hello@example.com`"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := withDomains("example.com")

			out, err := runWith(t, s, &fakeLogins{err: errors.New("user pool not found")}, tt.args...)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want the retry hint %s", err, tt.want)
			}
			if !strings.Contains(out, "created") || len(s.links) != 0 {
				t.Errorf("out=%q links=%+v; want the mailbox reported and no principal", out, s.links)
			}
		})
	}
}

func TestRun_ConflictSaysHowToRecoverInsteadOfRetrying(t *testing.T) {
	for _, args := range [][]string{
		{"user", "add", "hello@example.com"},
		{"user", "invite", "hello@example.com"},
	} {
		s := withDomains("example.com")
		s.linkErr = fmt.Errorf("%w: mailbox u1 is linked to another Cognito user", store.ErrPrincipalConflict)
		if args[1] == "invite" {
			s.addresses = []routing.AddressEntry{{Email: "hello@example.com", Type: routing.AddressUser, UserID: "u1"}}
		}

		_, err := runWith(t, s, newLogins(), args...)

		if !errors.Is(err, store.ErrPrincipalConflict) {
			t.Fatalf("run(%q) error = %v, want ErrPrincipalConflict", args, err)
		}
		if strings.Contains(err.Error(), "retry with") {
			t.Errorf("run(%q) suggests a retry that cannot work: %v", args, err)
		}
	}
}

func TestRun_UserInviteLinksAnExistingMailbox(t *testing.T) {
	s := withDomains("example.com")
	s.addresses = []routing.AddressEntry{{Email: "hello@example.com", Type: routing.AddressUser, UserID: "u7"}}
	l := &fakeLogins{result: cognito.Login{Sub: "sub-7"}}

	out, err := runWith(t, s, l, "user", "invite", "--role", "SUPER_ADMIN", "Hello@Example.com")

	want := []auth.Link{{Sub: "sub-7", UserID: "u7", Email: "hello@example.com", Domain: "example.com", Role: auth.RoleSuperAdmin}}
	if err != nil || !reflect.DeepEqual(s.links, want) {
		t.Errorf("err=%v links=%+v", err, s.links)
	}
	if !strings.Contains(out, "existing") {
		t.Errorf("output does not say the Cognito user already existed: %q", out)
	}
}

func TestRun_UserInviteKeepsTheStoredRoleAndSuspension(t *testing.T) {
	s := withDomains("example.com")
	s.addresses = []routing.AddressEntry{{Email: "hello@example.com", Type: routing.AddressUser, UserID: "u7"}}
	s.existing = map[string]*auth.Principal{"sub-7": {Sub: "sub-7", UserID: "u7", Role: auth.RoleDomainAdmin, Status: auth.StatusSuspended}}
	l := &fakeLogins{result: cognito.Login{Sub: "sub-7"}}

	out, err := runWith(t, s, l, "user", "invite", "hello@example.com")

	if err != nil {
		t.Fatalf("user invite: %v", err)
	}
	if len(s.links) != 1 || s.links[0].Role != "" {
		t.Errorf("links = %+v, want one link that keeps the role", s.links)
	}
	if !strings.Contains(out, "SUSPENDED as DOMAIN_ADMIN") {
		t.Errorf("output does not show the stored status and role: %q", out)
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
		{"alias", "add", "only-one-arg"}, {"directory", "reindex", "extra"}, {"domain", "dns-sync"}, {"domain", "dns-sync", "a.com", "b.com"}, {"alias", "add", "a@b.c", " , "}, {"widget", "add", "x"}, {"dns"},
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
