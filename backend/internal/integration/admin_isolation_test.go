package integration

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// route is one request and the Lambda function that serves it.
type route struct {
	fn     string
	method string
	path   string
	body   string
}

func (w *world) handlerFor(fn string) http.Handler {
	return map[string]http.Handler{
		"reads": w.reads, "users": w.users, "domains": w.domains, "mailbox": w.mailbox, "submit": w.submit,
	}[fn]
}

// carolsID stands in a path for the ID carol gets when a route creates her.
const carolsID = "CAROLS-ID"

// aim puts carol's ID into a path, once she is there.
func (w *world) aim(path, domain string) string {
	carol, err := w.db.GetUser(context.Background(), "carol@"+domain)
	if err != nil {
		return path
	}
	return strings.ReplaceAll(path, carolsID, carol.UserID)
}

// domainRoutes are every admin route that names a domain, aimed at d, in an
// order the domain's own admin can run them in one after another.
func domainRoutes(d string) []route {
	base := "/api/admin/domains/" + d
	return []route{
		{"reads", http.MethodGet, base, ""},
		{"reads", http.MethodGet, base + "/users", ""},
		{"reads", http.MethodGet, base + "/aliases", ""},
		{"reads", http.MethodGet, base + "/audit", ""},
		{"reads", http.MethodPut, base + "/aliases/team", `{"targets":["admin@` + d + `"]}`},
		{"reads", http.MethodDelete, base + "/aliases/team", ""},
		{"users", http.MethodPost, base + "/users", `{"local":"carol"}`},
		{"users", http.MethodPost, base + "/users/dave/invite", `{}`},
		{"users", http.MethodPost, base + "/users/bob/password-reset", `{}`},
		{"users", http.MethodPost, base + "/users/bob/totp-reset", `{}`},
		{"users", http.MethodPatch, base + "/users/carol", `{"status":"SUSPENDED"}`},
		{"users", http.MethodDelete, base + "/users/carol?userId=" + carolsID, ""},
		{"domains", http.MethodPatch, base, `{"catchAll":"admin@` + d + `"}`},
		{"domains", http.MethodPost, base + "/check", ""},
	}
}

// TestTenantIsolation_ADomainAdminCannotReachAnotherDomain aims every admin
// route at domain B as domain A's admin. Each answers the same 404 as for a
// domain that is not hosted, and nothing changes. Then B's own admin runs
// the same requests and each succeeds, so the 404s come from the scope.
func TestTenantIsolation_ADomainAdminCannotReachAnotherDomain(t *testing.T) {
	w := newWorld(t)
	w.deliver(t, w.bob, "for bob")
	before := w.snapshot(t)

	for _, r := range domainRoutes(domainB) {
		got := call(t, w.handlerFor(r.fn), w.adminA, r.method, r.path, r.body)
		if got.status != http.StatusNotFound || got.errorCode() != "not_found" {
			t.Errorf("%s %s as A's admin = %d %s, want 404 not_found", r.method, r.path, got.status, got.body)
		}
		unhosted := strings.ReplaceAll(r.path, domainB, "unhosted.example")
		missing := call(t, w.handlerFor(r.fn), w.adminA, r.method, unhosted, strings.ReplaceAll(r.body, domainB, "unhosted.example"))
		if missing.body != got.body {
			t.Errorf("%s %s: another domain's answer %s differs from an unhosted domain's %s", r.method, r.path, got.body, missing.body)
		}
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Errorf("the table changed: %d items before, %d after", len(before), len(after))
	}
	if asked := w.logins.askedAbout(); len(asked) != 0 {
		t.Errorf("Cognito was asked about %v", asked)
	}

	for _, r := range domainRoutes(domainB) {
		got := call(t, w.handlerFor(r.fn), w.adminB, r.method, w.aim(r.path, domainB), r.body)
		if got.status < 200 || got.status > 299 {
			t.Errorf("%s %s as B's own admin = %d %s, want 2xx", r.method, r.path, got.status, got.body)
		}
	}
}

// TestTenantIsolation_TheSuperAdminReachesEveryDomain: the super admin lives
// in domain C and still administers B.
func TestTenantIsolation_TheSuperAdminReachesEveryDomain(t *testing.T) {
	w := newWorld(t)
	for _, r := range domainRoutes(domainB) {
		got := call(t, w.handlerFor(r.fn), w.super, r.method, w.aim(r.path, domainB), r.body)
		if got.status < 200 || got.status > 299 {
			t.Errorf("%s %s as the super admin = %d %s, want 2xx", r.method, r.path, got.status, got.body)
		}
	}
	users := call(t, w.reads, w.super, http.MethodGet, "/api/admin/domains/"+domainB+"/users", "")
	if strings.Contains(users.body, w.alice.email) || !strings.Contains(users.body, w.bob.email) {
		t.Errorf("B's user list = %s; want B's users only", users.body)
	}
}

// TestTenantIsolation_ADomainAdminListsOnlyTheirDomain checks the one admin
// route that names no domain.
func TestTenantIsolation_ADomainAdminListsOnlyTheirDomain(t *testing.T) {
	w := newWorld(t)

	got := call(t, w.reads, w.adminA, http.MethodGet, "/api/admin/domains", "")
	if got.status != http.StatusOK || !strings.Contains(got.body, domainA) || strings.Contains(got.body, domainB) || strings.Contains(got.body, domainC) {
		t.Errorf("A's admin lists %d %s; want only %s", got.status, got.body, domainA)
	}
	all := call(t, w.reads, w.super, http.MethodGet, "/api/admin/domains", "")
	for _, d := range []string{domainA, domainB, domainC} {
		if !strings.Contains(all.body, d) {
			t.Errorf("the super admin's list %s lacks %s", all.body, d)
		}
	}
}

// TestTenantIsolation_ADomainAdminCannotPointAnAliasAtAnotherDomain: an
// alias on A that delivers to B's user would read B's mail without touching B.
func TestTenantIsolation_ADomainAdminCannotPointAnAliasAtAnotherDomain(t *testing.T) {
	w := newWorld(t)
	before := w.snapshot(t)
	path, body := "/api/admin/domains/"+domainA+"/aliases/team", `{"targets":["`+w.bob.email+`"]}`

	got := call(t, w.reads, w.adminA, http.MethodPut, path, body)
	if got.status != http.StatusBadRequest || got.errorCode() != "bad_request" {
		t.Errorf("alias on A to B's user as A's admin = %d %s, want 400 bad_request", got.status, got.body)
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("the refused alias changed the table")
	}
	if ok := call(t, w.reads, w.super, http.MethodPut, path, body); ok.status != http.StatusOK {
		t.Errorf("the same alias as the super admin = %d %s, want 200", ok.status, ok.body)
	}
}

// TestTenantIsolation_AUserCannotUseAdminRoutes: a user gets 403 on every
// admin route, their own domain's included.
func TestTenantIsolation_AUserCannotUseAdminRoutes(t *testing.T) {
	w := newWorld(t)
	before := w.snapshot(t)
	routes := append(domainRoutes(domainA),
		route{"reads", http.MethodGet, "/api/admin/domains", ""},
		route{"domains", http.MethodPost, "/api/admin/domains", `{"name":"new.example"}`},
		route{"domains", http.MethodPost, "/api/admin/domains/" + domainA + "/identity", ""},
		route{"domains", http.MethodDelete, "/api/admin/domains/" + domainA, ""})
	for _, r := range routes {
		got := call(t, w.handlerFor(r.fn), w.alice, r.method, r.path, r.body)
		if got.status != http.StatusForbidden || got.errorCode() != "forbidden" {
			t.Errorf("%s %s as a user = %d %s, want 403 forbidden", r.method, r.path, got.status, got.body)
		}
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("a user's admin request changed the table")
	}
}

// TestTenantIsolation_OnlyASuperAdminAddsOrProvisionsDomains covers the
// super-admin changes, which a domain admin is refused on their own domain.
func TestTenantIsolation_OnlyASuperAdminAddsOrProvisionsDomains(t *testing.T) {
	w := newWorld(t)
	before := w.snapshot(t)
	for _, r := range []route{
		{"domains", http.MethodPost, "/api/admin/domains", `{"name":"new.example"}`},
		{"domains", http.MethodPost, "/api/admin/domains/" + domainA + "/identity", ""},
		{"domains", http.MethodPatch, "/api/admin/domains/" + domainA, `{"status":"SUSPENDED"}`},
		{"domains", http.MethodPatch, "/api/admin/domains/" + domainA, `{"aliasOf":"` + domainB + `"}`},
		{"domains", http.MethodDelete, "/api/admin/domains/" + domainA, ""},
		{"domains", http.MethodDelete, "/api/admin/domains/" + domainB, ""},
	} {
		got := call(t, w.handlerFor(r.fn), w.adminA, r.method, r.path, r.body)
		if got.status != http.StatusForbidden || got.errorCode() != "forbidden" {
			t.Errorf("%s %s %s as A's admin = %d %s, want 403 forbidden", r.method, r.path, r.body, got.status, got.body)
		}
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("a refused super-admin request changed the table")
	}
}

// TestADomainWithMailboxesIsNotDeleted: not even a super admin takes a domain
// away from under its users, and its SES identity is not touched.
func TestADomainWithMailboxesIsNotDeleted(t *testing.T) {
	w := newWorld(t)
	before := w.snapshot(t)

	got := call(t, w.domains, w.super, http.MethodDelete, "/api/admin/domains/"+domainA, "")

	if got.status != http.StatusConflict || got.errorCode() != "domain_in_use" {
		t.Errorf("DELETE = %d %s, want 409 domain_in_use", got.status, got.body)
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("the refused deletion changed the table")
	}
}

// TestTenantIsolation_UnknownOrSuspendedCallersAreRefused: a token whose sub
// has no principal gets 403, and so does a suspended admin's, at once.
func TestTenantIsolation_UnknownOrSuspendedCallersAreRefused(t *testing.T) {
	w := newWorld(t)
	stranger := person{sub: "sub-nobody", email: "nobody@" + domainA}
	if got := call(t, w.reads, stranger, http.MethodGet, "/api/me", ""); got.status != http.StatusForbidden {
		t.Errorf("an unlinked sub = %d %s, want 403", got.status, got.body)
	}
	if got := call(t, w.reads, person{}, http.MethodGet, "/api/me", ""); got.status != http.StatusUnauthorized {
		t.Errorf("no sub = %d %s, want 401", got.status, got.body)
	}

	suspend := call(t, w.users, w.super, http.MethodPatch, "/api/admin/domains/"+domainB+"/users/admin", `{"status":"SUSPENDED"}`)
	if suspend.status != http.StatusOK {
		t.Fatalf("suspend B's admin = %d %s", suspend.status, suspend.body)
	}
	before := w.snapshot(t)
	got := call(t, w.reads, w.adminB, http.MethodPut, "/api/admin/domains/"+domainB+"/aliases/team", `{"targets":["`+w.bob.email+`"]}`)
	if got.status != http.StatusForbidden {
		t.Errorf("a suspended admin's write = %d %s, want 403", got.status, got.body)
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("a suspended admin's write changed the table")
	}
}

// TestTenantIsolation_TheStoreRefusesAnotherDomainsWrites is the second
// layer: even if a handler let a write through, the transaction checks the
// actor's principal in the table and refuses it.
func TestTenantIsolation_TheStoreRefusesAnotherDomainsWrites(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	adminA := store.Actor{UserID: w.adminA.userID, Email: w.adminA.email, Sub: w.adminA.sub}
	if err := w.db.PutAlias(ctx, seeder, "team@"+domainB, []string{w.bob.email}); err != nil {
		t.Fatalf("seed alias: %v", err)
	}
	dave, err := w.db.GetAddress(ctx, "dave@"+domainB)
	if err != nil || dave == nil {
		t.Fatalf("GetAddress dave: %v %v", dave, err)
	}
	before := w.snapshot(t)

	writes := []struct {
		name  string
		write func() error
	}{
		{"PutAlias", func() error { return w.db.PutAlias(ctx, adminA, "sales@"+domainB, []string{w.bob.email}) }},
		{"DeleteAlias", func() error { return w.db.DeleteAlias(ctx, adminA, "team@"+domainB) }},
		{"CreateUser", func() error {
			_, err := w.db.CreateUser(ctx, adminA, store.NewUser{Email: "mallory@" + domainB})
			return err
		}},
		{"UpdateUser", func() error {
			return w.db.UpdateUser(ctx, adminA, w.bob.email, store.UserChange{Status: auth.StatusSuspended, ExpectRole: auth.RoleUser})
		}},
		{"DeleteUser", func() error {
			_, err := w.db.DeleteUser(ctx, adminA, store.Deletion{Email: "dave@" + domainB, UserID: dave.UserID})
			return err
		}},
		{"UpdateDomain", func() error {
			catchAll := w.bob.email
			return w.db.UpdateDomain(ctx, adminA, domainB, store.DomainChange{CatchAll: &catchAll, ExpectStatus: routing.DomainActive})
		}},
		{"LinkPrincipal", func() error {
			return w.db.LinkPrincipal(ctx, adminA, auth.Link{Sub: "sub-mallory", UserID: dave.UserID, Email: dave.Email, Domain: domainB})
		}},
	}
	for _, c := range writes {
		if err := c.write(); !errors.Is(err, store.ErrActorNotAllowed) {
			t.Errorf("%s on B as A's admin = %v, want ErrActorNotAllowed", c.name, err)
		}
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("refused store writes changed the table")
	}
}

// TestTenantIsolation_DomainNamesAreCheckedBeforeTheScope: case, a trailing
// dot, percent-encoding or Unicode cannot make B's name slip past A's admin's
// scope and still find B. (Percent-encoding decodes to the same name, so it
// is the plain cross-domain case.)
func TestTenantIsolation_DomainNamesAreCheckedBeforeTheScope(t *testing.T) {
	w := newWorld(t)
	for _, name := range []string{"EXAMPLE.ORG", "Example.org", "example.org.", "%65xample.org", "ex%C3%A4mple.org"} {
		got := call(t, w.reads, w.adminA, http.MethodGet, "/api/admin/domains/"+name+"/users", "")
		if got.status != http.StatusBadRequest && got.status != http.StatusNotFound {
			t.Errorf("GET users of %q as A's admin = %d %s, want 400 or 404", name, got.status, got.body)
		}
		if strings.Contains(got.body, w.bob.email) {
			t.Errorf("GET users of %q as A's admin shows B's users: %s", name, got.body)
		}
	}
}
