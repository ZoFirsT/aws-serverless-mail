package api

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeAdmin hosts example.com (with DKIM tokens) and example.org (without),
// and records every domain it was asked about.
type fakeAdmin struct {
	domains  map[string]store.DomainInfo
	err      error // every call fails
	listErr  error // only ListUsers and ListAliases fail
	askedFor []string
	cursor   string
	limit    int
	writes   []aliasWrite
	writeErr error
	// aliases replaces the default list (team@ → bob@) when set.
	aliases []store.Alias
	// names are the users' sender names, by user ID.
	names   map[string]string
	nameErr error
}

func (f *fakeAdmin) GetSenderName(_ context.Context, userID string) (string, error) {
	return f.names[userID], f.nameErr
}

func (f *fakeAdmin) PutSenderName(_ context.Context, userID, name string) error {
	if f.nameErr != nil {
		return f.nameErr
	}
	f.names = map[string]string{userID: name}
	return nil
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
	names := slices.Sorted(maps.Keys(f.domains))
	list := make([]store.DomainInfo, len(names))
	for i, name := range names {
		list[i] = f.domains[name]
	}
	return list, nil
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
	if f.err != nil || f.listErr != nil {
		return store.UserPage{}, errors.Join(f.err, f.listErr)
	}
	if domain == "example.org" {
		return store.UserPage{}, nil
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
	if f.err != nil || f.listErr != nil {
		return nil, errors.Join(f.err, f.listErr)
	}
	if domain == "example.org" {
		return nil, nil
	}
	if f.aliases != nil {
		return f.aliases, nil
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

	for _, path := range []string{"/api/admin/domains", "/api/admin/domains/example.com", "/api/admin/domains/example.com/users", "/api/admin/domains/example.com/aliases"} {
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

func TestAdmin_MissingDomainIsNotFoundOnEveryRoute(t *testing.T) {
	f := newFixture()

	for _, path := range []string{"/api/admin/domains/nowhere.com", "/api/admin/domains/nowhere.com/users", "/api/admin/domains/nowhere.com/aliases"} {
		missing := f.get(t, path, superAdminSub)
		foreign := f.get(t, strings.Replace(path, "nowhere.com", "example.org", 1), domainAdminSub)

		if missing.Code != http.StatusNotFound || missing.Body.String() != foreign.Body.String() {
			t.Errorf("GET %s = %d %s; another domain's = %s; want the same 404", path, missing.Code, missing.Body, foreign.Body)
		}
	}
}

func TestAdmin_DomainAdminWithoutItsDomainSeesAnEmptyList(t *testing.T) {
	f := newFixture()
	delete(f.admin.domains, "example.com")

	rec := f.get(t, "/api/admin/domains", domainAdminSub)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("domains = %d %s, want an empty list", rec.Code, rec.Body)
	}
}

func TestAdmin_EmptyListsAreArrays(t *testing.T) {
	f := newFixture()

	for _, path := range []string{"/api/admin/domains/example.org/users", "/api/admin/domains/example.org/aliases"} {
		rec := f.get(t, path, superAdminSub)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"data":[]`) {
			t.Errorf("GET %s = %d %s, want data []", path, rec.Code, rec.Body)
		}
	}
}

func TestAdmin_BadDKIMTokensAreAnInternalError(t *testing.T) {
	f := newFixture()
	info := f.admin.domains["example.com"]
	info.DNS.DKIMTokens = []string{"short"}
	f.admin.domains["example.com"] = info

	rec := f.get(t, "/api/admin/domains/example.com", superAdminSub)

	if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "internal" {
		t.Errorf("bad tokens = %d %s, want 500 internal", rec.Code, rec.Body)
	}
}

func TestAdmin_UserPageSize(t *testing.T) {
	cases := []struct {
		query string
		want  int
	}{{"", 50}, {"?limit=1000", store.MaxUserPage}, {"?limit=7", 7}}
	for _, tc := range cases {
		f := newFixture()

		f.get(t, "/api/admin/domains/example.com/users"+tc.query, domainAdminSub)

		if f.admin.limit != tc.want {
			t.Errorf("users%s asked for %d, want %d", tc.query, f.admin.limit, tc.want)
		}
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

	aliases := decode(t, f.get(t, "/api/admin/domains/example.com/aliases", domainAdminSub))["data"].([]any)

	alias := aliases[0].(map[string]any)
	if alias["email"] != "team@example.com" || len(alias["targets"].([]any)) != 1 {
		t.Errorf("aliases = %v", aliases)
	}
}

func TestAdmin_RejectsBadInput(t *testing.T) {
	f := newFixture()

	for _, path := range []string{
		"/api/admin/domains/Example.COM", "/api/admin/domains/not_a_domain/users", "/api/admin/domains/example.com.",
		"/api/admin/domains/a%2Fb.com/aliases",
		"/api/admin/domains/example.com/users?limit=0", "/api/admin/domains/example.com/users?cursor=a%23b",
	} {
		if rec := f.get(t, path, superAdminSub); rec.Code != http.StatusBadRequest || errorCode(t, rec) != "bad_request" {
			t.Errorf("GET %s = %d %s, want 400 bad_request", path, rec.Code, rec.Body)
		}
	}
}

func TestAdmin_StoreErrorsAreUnavailable(t *testing.T) {
	cases := []struct {
		path, sub string
		listOnly  bool
	}{
		{"/api/admin/domains", superAdminSub, false},
		{"/api/admin/domains", domainAdminSub, false},
		{"/api/admin/domains/example.com", superAdminSub, false},
		{"/api/admin/domains/example.com/users", superAdminSub, true},
		{"/api/admin/domains/example.com/aliases", superAdminSub, true},
	}
	for _, tc := range cases {
		f := newFixture()
		if tc.listOnly {
			f.admin.listErr = errors.New("dynamodb down")
		} else {
			f.admin.err = errors.New("dynamodb down")
		}

		rec := f.get(t, tc.path, tc.sub)

		if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "dynamodb") {
			t.Errorf("GET %s as %s with a store error = %d %s, want a bare 503", tc.path, tc.sub, rec.Code, rec.Body)
		}
	}
}

func TestServer_WithoutAnAdminDirectoryHasNoAdminRoutes(t *testing.T) {
	f := newFixture()
	f.handler = Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Mailbox: f.mailbox, Blobs: f.blobs,
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()

	if rec := f.get(t, "/api/admin/domains", superAdminSub); rec.Code != http.StatusNotFound {
		t.Errorf("admin route without a directory = %d, want 404", rec.Code)
	}
}
