package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// route is one request and the handler (Lambda function) that serves it.
type route struct {
	fn     string
	method string
	path   string
	body   string
}

func (w *world) handlerFor(fn string) http.Handler {
	return map[string]http.Handler{"reads": w.reads, "users": w.users, "domains": w.domains, "mailbox": w.mailbox}[fn]
}

// domainRoutes are every admin route that names a domain, aimed at d.
func domainRoutes(d string) []route {
	base := "/api/admin/domains/" + d
	return []route{
		{"reads", http.MethodGet, base, ""},
		{"reads", http.MethodGet, base + "/users", ""},
		{"reads", http.MethodGet, base + "/aliases", ""},
		{"reads", http.MethodGet, base + "/audit", ""},
		{"reads", http.MethodPut, base + "/aliases/team", `{"targets":["bob@` + domainB + `"]}`},
		{"reads", http.MethodDelete, base + "/aliases/team", ""},
		{"users", http.MethodPost, base + "/users", `{"local":"mallory"}`},
		{"users", http.MethodPost, base + "/users/bob/invite", `{}`},
		{"users", http.MethodPatch, base + "/users/bob", `{"status":"SUSPENDED"}`},
		{"domains", http.MethodPatch, base, `{"catchAll":"bob@` + d + `"}`},
	}
}

// TestTenantIsolation_ADomainAdminCannotReachAnotherDomain aims every admin
// route at domain B as domain A's admin. Each answers 404, the same as for a
// domain that is not hosted, and nothing in the table changes.
func TestTenantIsolation_ADomainAdminCannotReachAnotherDomain(t *testing.T) {
	w := newWorld(t)
	w.deliver(t, w.bob, "for bob")
	before := w.snapshot(t)

	for _, r := range domainRoutes(domainB) {
		got := call(t, w.handlerFor(r.fn), w.adminA, r.method, r.path, r.body)
		if got.status != http.StatusNotFound || got.errorCode() != "not_found" {
			t.Errorf("%s %s as A's admin = %d %s, want 404 not_found", r.method, r.path, got.status, got.body)
		}
		missing := call(t, w.handlerFor(r.fn), w.adminA, r.method, strings.Replace(r.path, domainB, "unhosted.example", 1), r.body)
		if missing.body != got.body {
			t.Errorf("%s %s: another domain's answer %s differs from an unhosted domain's %s", r.method, r.path, got.body, missing.body)
		}
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Errorf("the table changed: %d items before, %d after", len(before), len(after))
	}
	if len(w.logins.asked) != 0 {
		t.Errorf("Cognito was asked about %v", w.logins.asked)
	}
}

// TestTenantIsolation_ADomainAdminListsOnlyTheirDomain checks the one admin
// route that names no domain.
func TestTenantIsolation_ADomainAdminListsOnlyTheirDomain(t *testing.T) {
	w := newWorld(t)

	got := call(t, w.reads, w.adminA, http.MethodGet, "/api/admin/domains", "")
	if got.status != http.StatusOK || !strings.Contains(got.body, domainA) || strings.Contains(got.body, domainB) {
		t.Errorf("A's admin lists %d %s; want only %s", got.status, got.body, domainA)
	}
	all := call(t, w.reads, w.super, http.MethodGet, "/api/admin/domains", "")
	if !strings.Contains(all.body, domainA) || !strings.Contains(all.body, domainB) {
		t.Errorf("the super admin lists %s; want both domains", all.body)
	}
}

// TestTenantIsolation_ADomainAdminCannotPointAnAliasAtAnotherDomain: an
// alias on A that delivers to B would read B's mail without touching B.
func TestTenantIsolation_ADomainAdminCannotPointAnAliasAtAnotherDomain(t *testing.T) {
	w := newWorld(t)
	before := w.snapshot(t)

	got := call(t, w.reads, w.adminA, http.MethodPut, "/api/admin/domains/"+domainA+"/aliases/team", `{"targets":["`+w.bob.email+`"]}`)
	if got.status < 400 {
		t.Errorf("alias on A to B's user as A's admin = %d %s, want refused", got.status, got.body)
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("the refused alias changed the table")
	}
	ok := call(t, w.reads, w.super, http.MethodPut, "/api/admin/domains/"+domainA+"/aliases/team", `{"targets":["`+w.bob.email+`"]}`)
	if ok.status != http.StatusOK {
		t.Errorf("the same alias as the super admin = %d %s, want 200", ok.status, ok.body)
	}
}

// TestTenantIsolation_TheOwnAdminAndTheSuperAdminCanReachTheDomain shows the
// 404s above come from the scope, not from broken routes.
func TestTenantIsolation_TheOwnAdminAndTheSuperAdminCanReachTheDomain(t *testing.T) {
	w := newWorld(t)
	for _, admin := range []person{w.adminB, w.super} {
		for _, path := range []string{"", "/users", "/aliases", "/audit"} {
			got := call(t, w.reads, admin, http.MethodGet, "/api/admin/domains/"+domainB+path, "")
			if got.status != http.StatusOK {
				t.Errorf("GET %s as %s = %d %s, want 200", path, admin.email, got.status, got.body)
			}
		}
	}
	users := call(t, w.reads, w.adminB, http.MethodGet, "/api/admin/domains/"+domainB+"/users", "")
	if strings.Contains(users.body, w.alice.email) {
		t.Errorf("B's user list shows A's user: %s", users.body)
	}
}

// TestTenantIsolation_AUserCannotUseAdminRoutes: a user gets 403 on every
// admin route, their own domain's included.
func TestTenantIsolation_AUserCannotUseAdminRoutes(t *testing.T) {
	w := newWorld(t)
	before := w.snapshot(t)
	routes := append(domainRoutes(domainA), route{"reads", http.MethodGet, "/api/admin/domains", ""},
		route{"domains", http.MethodPost, "/api/admin/domains", `{"name":"new.example"}`})
	for _, r := range routes {
		got := call(t, w.handlerFor(r.fn), w.alice, r.method, r.path, r.body)
		if got.status != http.StatusForbidden {
			t.Errorf("%s %s as a user = %d %s, want 403", r.method, r.path, got.status, got.body)
		}
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("a user's admin request changed the table")
	}
}

// TestTenantIsolation_OnlyASuperAdminAddsOrProvisionsDomains covers the
// super-admin routes, which a domain admin of any domain is refused.
func TestTenantIsolation_OnlyASuperAdminAddsOrProvisionsDomains(t *testing.T) {
	w := newWorld(t)
	before := w.snapshot(t)
	for _, r := range []route{
		{"domains", http.MethodPost, "/api/admin/domains", `{"name":"new.example"}`},
		{"domains", http.MethodPost, "/api/admin/domains/" + domainA + "/identity", ""},
		{"domains", http.MethodPatch, "/api/admin/domains/" + domainA, `{"status":"SUSPENDED"}`},
		{"domains", http.MethodPatch, "/api/admin/domains/" + domainA, `{"aliasOf":"` + domainB + `"}`},
	} {
		got := call(t, w.handlerFor(r.fn), w.adminA, r.method, r.path, r.body)
		if got.status != http.StatusForbidden {
			t.Errorf("%s %s %s as A's admin = %d %s, want 403", r.method, r.path, r.body, got.status, got.body)
		}
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("a refused super-admin request changed the table")
	}
}

// TestTenantIsolation_AUserReadsOnlyTheirOwnMail: mail routes take the user
// from the token, so another user's UID names the caller's own mailbox.
func TestTenantIsolation_AUserReadsOnlyTheirOwnMail(t *testing.T) {
	w := newWorld(t)
	alicesOnly := w.deliver(t, w.alice, "alice one")
	w.deliver(t, w.bob, "bob one")
	bobsSecond := w.deliver(t, w.bob, "bob two")
	before := w.snapshot(t)
	path := fmt.Sprintf("/api/messages/inbox/%d", bobsSecond)

	for _, r := range []route{
		{"reads", http.MethodGet, path, ""},
		{"reads", http.MethodGet, path + "/raw", ""},
		{"mailbox", http.MethodPatch, path, `{"seen":true}`},
		{"mailbox", http.MethodPost, path + "/move", `{"folder":"trash"}`},
		{"mailbox", http.MethodDelete, path, ""},
	} {
		got := call(t, w.handlerFor(r.fn), w.alice, r.method, r.path, r.body)
		if got.status != http.StatusNotFound {
			t.Errorf("%s %s (Bob's UID) as Alice = %d %s, want 404", r.method, r.path, got.status, got.body)
		}
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("Alice's requests for Bob's UID changed the table")
	}
	own := call(t, w.reads, w.alice, http.MethodGet, fmt.Sprintf("/api/messages/inbox/%d", alicesOnly), "")
	if own.status != http.StatusOK || !strings.Contains(own.body, "alice one") {
		t.Errorf("Alice's own message = %d %s; want 200 with her subject", own.status, own.body)
	}
	list := call(t, w.reads, w.alice, http.MethodGet, "/api/folders/inbox/messages", "")
	if !strings.Contains(list.body, "alice one") || strings.Contains(list.body, "bob ") {
		t.Errorf("Alice's inbox = %s; want only her message", list.body)
	}
	search := call(t, w.reads, w.alice, http.MethodGet, "/api/folders/inbox/search?q=bob", "")
	if search.status != http.StatusOK || strings.Contains(search.body, "bob one") || strings.Contains(search.body, "bob two") {
		t.Errorf("Alice's search for bob = %d %s; want none of Bob's mail", search.status, search.body)
	}
	for _, key := range w.blobs.read {
		if strings.Contains(key, w.bob.userID) {
			t.Errorf("Bob's object %s was read for Alice", key)
		}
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
	before := w.snapshot(t)

	writes := map[string]error{
		"PutAlias":    w.db.PutAlias(ctx, adminA, "sales@"+domainB, []string{w.bob.email}),
		"DeleteAlias": w.db.DeleteAlias(ctx, adminA, "team@"+domainB),
	}
	_, err := w.db.CreateUser(ctx, adminA, store.NewUser{Email: "mallory@" + domainB})
	writes["CreateUser"] = err
	for name, err := range writes {
		if !errors.Is(err, store.ErrActorNotAllowed) {
			t.Errorf("%s on B as A's admin = %v, want ErrActorNotAllowed", name, err)
		}
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("refused store writes changed the table")
	}
}
