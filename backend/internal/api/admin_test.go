package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeAdmin hosts example.com (with DKIM tokens) and example.org (without),
// and records every domain it was asked about.
type fakeAdmin struct {
	domains  map[string]store.DomainInfo
	err      error
	askedFor []string
	cursor   string
	limit    int
}

func newAdmin() *fakeAdmin {
	tokens := []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)}
	return &fakeAdmin{domains: map[string]store.DomainInfo{
		"example.com": {Domain: routing.Domain{Name: "example.com", Status: routing.DomainActive, Type: routing.DomainPrimary}, DNS: store.DomainDNS{DKIMTokens: tokens}},
		"example.org": {Domain: routing.Domain{Name: "example.org", Status: routing.DomainPendingDNS, Type: routing.DomainPrimary}},
	}}
}

func (f *fakeAdmin) ListDomains(context.Context) ([]store.DomainInfo, error) {
	f.askedFor = append(f.askedFor, "*")
	if f.err != nil {
		return nil, f.err
	}
	return []store.DomainInfo{f.domains["example.com"], f.domains["example.org"]}, nil
}

func (f *fakeAdmin) GetDomainInfo(_ context.Context, name string) (*store.DomainInfo, error) {
	f.askedFor = append(f.askedFor, name)
	if f.err != nil {
		return nil, f.err
	}
	info, ok := f.domains[name]
	if !ok {
		return nil, nil
	}
	return &info, nil
}

func (f *fakeAdmin) ListUsers(_ context.Context, domain, cursor string, limit int) (store.UserPage, error) {
	f.askedFor = append(f.askedFor, domain)
	f.cursor, f.limit = cursor, limit
	if f.err != nil {
		return store.UserPage{}, f.err
	}
	if strings.Contains(cursor, "#") {
		return store.UserPage{}, store.ErrInvalidPage
	}
	return store.UserPage{
		Users:      []store.UserSummary{{UserID: "u-bob", Email: "bob@" + domain, Role: auth.RoleDomainAdmin, Status: auth.StatusActive, QuotaBytes: 100, UsedBytes: 7, SignIn: true}},
		NextCursor: "bob",
	}, nil
}

func (f *fakeAdmin) ListAliases(_ context.Context, domain string) ([]store.Alias, error) {
	f.askedFor = append(f.askedFor, domain)
	if f.err != nil {
		return nil, f.err
	}
	return []store.Alias{{Email: "team@" + domain, Targets: []string{"bob@" + domain}}}, nil
}

// Principals: alice is a USER and bob a DOMAIN_ADMIN on example.com;
// root is a SUPER_ADMIN on example.net.
const (
	userSub        = "sub-alice"
	domainAdminSub = "sub-bob"
	superAdminSub  = "sub-root"
)

func TestAdmin_AUserIsForbidden(t *testing.T) {
	f := newFixture()

	for _, path := range []string{"/api/admin/domains", "/api/admin/domains/example.com", "/api/admin/domains/example.com/users"} {
		rec := f.get(t, path, userSub)

		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
			t.Errorf("GET %s as a user = %d %s, want 403 forbidden", path, rec.Code, rec.Body)
		}
	}
	if len(f.admin.askedFor) != 0 {
		t.Errorf("the directory was read for a user: %v", f.admin.askedFor)
	}
}

func TestAdmin_ListDomainsByRole(t *testing.T) {
	f := newFixture()

	all := decode(t, f.get(t, "/api/admin/domains", superAdminSub))["data"].([]any)
	own := decode(t, f.get(t, "/api/admin/domains", domainAdminSub))["data"].([]any)

	if len(all) != 2 || all[1].(map[string]any)["status"] != "PENDING_DNS" {
		t.Errorf("super admin domains = %v, want both", all)
	}
	if len(own) != 1 || own[0].(map[string]any)["name"] != "example.com" {
		t.Errorf("domain admin domains = %v, want only example.com", own)
	}
}

func TestAdmin_ADomainAdminCannotSeeAnotherDomain(t *testing.T) {
	f := newFixture()

	for _, path := range []string{"/api/admin/domains/example.org", "/api/admin/domains/example.org/users", "/api/admin/domains/example.org/aliases"} {
		rec := f.get(t, path, domainAdminSub)

		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s as another domain's admin = %d, want 404", path, rec.Code)
		}
	}
	if len(f.admin.askedFor) != 0 {
		t.Errorf("another domain was read: %v", f.admin.askedFor)
	}
}

func TestAdmin_DomainShowsItsDNSRecordsAndBINDFile(t *testing.T) {
	f := newFixture()

	body := decode(t, f.get(t, "/api/admin/domains/example.com", domainAdminSub))

	data := body["data"].(map[string]any)
	dns := data["dns"].(map[string]any)
	records := dns["records"].([]any)
	first := records[0].(map[string]any)
	if len(records) != 8 || first["type"] != "MX" || first["priority"] != float64(10) {
		t.Errorf("records = %v, want 8 starting with the inbound MX", records)
	}
	if bind, _ := dns["bind"].(string); !strings.Contains(bind, "_domainkey.example.com.") {
		t.Errorf("bind file = %q", bind)
	}
	if data["domain"].(map[string]any)["name"] != "example.com" {
		t.Errorf("domain = %v", data["domain"])
	}
}

func TestAdmin_DomainWithoutDKIMTokensHasNoRecordsYet(t *testing.T) {
	f := newFixture()

	body := decode(t, f.get(t, "/api/admin/domains/example.org", superAdminSub))

	if body["data"].(map[string]any)["dns"] != nil || body["meta"].(map[string]any)["dnsPending"] != true {
		t.Errorf("body = %v, want dns null and meta.dnsPending", body)
	}
}

func TestAdmin_MissingDomainIsNotFound(t *testing.T) {
	f := newFixture()

	if rec := f.get(t, "/api/admin/domains/nowhere.com", superAdminSub); rec.Code != http.StatusNotFound {
		t.Errorf("missing domain = %d, want 404", rec.Code)
	}
}

func TestAdmin_ListUsersPassesThePage(t *testing.T) {
	f := newFixture()

	body := decode(t, f.get(t, "/api/admin/domains/example.com/users?cursor=alice&limit=20", domainAdminSub))

	users := body["data"].([]any)
	bob := users[0].(map[string]any)
	if bob["email"] != "bob@example.com" || bob["role"] != "DOMAIN_ADMIN" || bob["signIn"] != true || bob["usedBytes"] != float64(7) {
		t.Errorf("users = %v", users)
	}
	if body["meta"].(map[string]any)["nextCursor"] != "bob" || f.admin.cursor != "alice" || f.admin.limit != 20 {
		t.Errorf("meta = %v, asked cursor %q limit %d", body["meta"], f.admin.cursor, f.admin.limit)
	}
}

func TestAdmin_ListAliases(t *testing.T) {
	f := newFixture()

	aliases := decode(t, f.get(t, "/api/admin/domains/example.com/aliases", superAdminSub))["data"].([]any)

	alias := aliases[0].(map[string]any)
	if alias["email"] != "team@example.com" || len(alias["targets"].([]any)) != 1 {
		t.Errorf("aliases = %v", aliases)
	}
}

func TestAdmin_RejectsBadInput(t *testing.T) {
	f := newFixture()

	for _, path := range []string{
		"/api/admin/domains/Example.COM", "/api/admin/domains/not_a_domain/users",
		"/api/admin/domains/example.com/users?limit=0", "/api/admin/domains/example.com/users?cursor=a%23b",
	} {
		if rec := f.get(t, path, superAdminSub); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400", path, rec.Code)
		}
	}
}

func TestAdmin_StoreErrorsAreUnavailable(t *testing.T) {
	f := newFixture()
	f.admin.err = errors.New("dynamodb down")

	rec := f.get(t, "/api/admin/domains", superAdminSub)

	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "dynamodb") {
		t.Errorf("store error = %d %s, want a bare 503", rec.Code, rec.Body)
	}
}
