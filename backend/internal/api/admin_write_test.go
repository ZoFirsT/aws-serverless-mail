package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type aliasWrite struct {
	by      store.Actor
	email   string
	targets []string
	deleted bool
}

func (f *fakeAdmin) PutAlias(_ context.Context, by store.Actor, email string, targets []string) error {
	f.writes = append(f.writes, aliasWrite{by: by, email: email, targets: targets})
	return f.writeErr
}

func (f *fakeAdmin) DeleteAlias(_ context.Context, by store.Actor, email string) error {
	f.writes = append(f.writes, aliasWrite{by: by, email: email, deleted: true})
	return f.writeErr
}

func (f *fakeAdmin) ListAudit(_ context.Context, domain, cursor string, limit int) (store.AuditPage, error) {
	f.askedFor = append(f.askedFor, domain)
	f.cursor, f.limit = cursor, limit
	if f.err != nil {
		return store.AuditPage{}, f.err
	}
	return store.AuditPage{
		Entries: []store.AuditEntry{{
			At: time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC), ActorID: "u-bob", ActorEmail: "bob@" + domain,
			Action: store.AuditAliasPut, Target: "team@" + domain,
		}},
		NextCursor: "c1",
	}, nil
}

// send makes a request with a body as the Cognito user sub.
func (f *fixture) send(t *testing.T, method, path, body, sub string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return f.doWith(t, req, accessClaims(sub))
}

func TestPutAlias_ADomainAdminSetsAnAliasOnItsDomain(t *testing.T) {
	f := newFixture()

	rec := f.send(t, http.MethodPut, "/api/admin/domains/example.com/aliases/team", `{"targets":[" Bob@Example.com ","alice@example.com"]}`, domainAdminSub)

	want := []aliasWrite{{
		by: store.Actor{UserID: "u-bob", Email: "bob@example.com"}, email: "team@example.com",
		targets: []string{"bob@example.com", "alice@example.com"},
	}}
	if rec.Code != http.StatusOK || !reflect.DeepEqual(f.admin.writes, want) {
		t.Fatalf("PUT alias = %d %s; writes %+v", rec.Code, rec.Body, f.admin.writes)
	}
	alias := decode(t, rec)["data"].(map[string]any)
	if alias["email"] != "team@example.com" || len(alias["targets"].([]any)) != 2 {
		t.Errorf("response = %v", alias)
	}
}

func TestPutAlias_OnlyASuperAdminTargetsAnotherDomain(t *testing.T) {
	f := newFixture()
	body := `{"targets":["someone@example.org"]}`

	asDomainAdmin := f.send(t, http.MethodPut, "/api/admin/domains/example.com/aliases/team", body, domainAdminSub)
	asSuperAdmin := f.send(t, http.MethodPut, "/api/admin/domains/example.com/aliases/team", body, superAdminSub)

	if asDomainAdmin.Code != http.StatusBadRequest || errorCode(t, asDomainAdmin) != "bad_request" {
		t.Errorf("domain admin, foreign target = %d %s, want 400", asDomainAdmin.Code, asDomainAdmin.Body)
	}
	if asSuperAdmin.Code != http.StatusOK || len(f.admin.writes) != 1 {
		t.Errorf("super admin, foreign target = %d %s; writes %+v", asSuperAdmin.Code, asSuperAdmin.Body, f.admin.writes)
	}
}

func TestPutAlias_RejectsBadRequests(t *testing.T) {
	cases := []struct{ name, path, body string }{
		{"upper-case local part", "/api/admin/domains/example.com/aliases/Team", `{"targets":["bob@example.com"]}`},
		{"local part with @", "/api/admin/domains/example.com/aliases/a@b", `{"targets":["bob@example.com"]}`},
		{"no targets", "/api/admin/domains/example.com/aliases/team", `{"targets":[]}`},
		{"target without @", "/api/admin/domains/example.com/aliases/team", `{"targets":["bob"]}`},
		{"unknown field", "/api/admin/domains/example.com/aliases/team", `{"targets":["bob@example.com"],"admin":true}`},
		{"not JSON", "/api/admin/domains/example.com/aliases/team", `targets=bob`},
		{"two objects", "/api/admin/domains/example.com/aliases/team", `{"targets":["bob@example.com"]}{}`},
		{"too large", "/api/admin/domains/example.com/aliases/team", `{"targets":["` + strings.Repeat("a", maxBodyBytes) + `@example.com"]}`},
	}
	for _, tc := range cases {
		f := newFixture()

		rec := f.send(t, http.MethodPut, tc.path, tc.body, superAdminSub)

		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "bad_request" || len(f.admin.writes) != 0 {
			t.Errorf("%s: %d %s, writes %+v; want 400 and no write", tc.name, rec.Code, rec.Body, f.admin.writes)
		}
	}
}

func TestPutAlias_MapsStoreErrors(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{store.ErrAddressTaken, http.StatusConflict, "conflict"},
		{store.ErrInvalidAlias, http.StatusBadRequest, "bad_request"},
		{store.ErrNoSuchDomain, http.StatusNotFound, "not_found"},
	}
	for _, tc := range cases {
		f := newFixture()
		f.admin.writeErr = tc.err

		rec := f.send(t, http.MethodPut, "/api/admin/domains/example.com/aliases/team", `{"targets":["bob@example.com"]}`, superAdminSub)

		if rec.Code != tc.status || errorCode(t, rec) != tc.code {
			t.Errorf("store error %v = %d %s, want %d %s", tc.err, rec.Code, rec.Body, tc.status, tc.code)
		}
	}
}

func TestDeleteAlias(t *testing.T) {
	f := newFixture()

	rec := f.send(t, http.MethodDelete, "/api/admin/domains/example.com/aliases/team", "", domainAdminSub)

	if rec.Code != http.StatusNoContent || len(f.admin.writes) != 1 || !f.admin.writes[0].deleted || f.admin.writes[0].email != "team@example.com" {
		t.Errorf("DELETE alias = %d %s; writes %+v", rec.Code, rec.Body, f.admin.writes)
	}
	f.admin.writeErr = store.ErrNoSuchAlias
	if rec := f.send(t, http.MethodDelete, "/api/admin/domains/example.com/aliases/team", "", domainAdminSub); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE missing alias = %d, want 404", rec.Code)
	}
}

func TestAliasWrites_FollowTheReadRules(t *testing.T) {
	f := newFixture()
	body := `{"targets":["bob@example.org"]}`

	asUser := f.send(t, http.MethodPut, "/api/admin/domains/example.com/aliases/team", body, userSub)
	otherDomain := f.send(t, http.MethodPut, "/api/admin/domains/example.org/aliases/team", body, domainAdminSub)
	deleteOther := f.send(t, http.MethodDelete, "/api/admin/domains/example.org/aliases/team", "", domainAdminSub)

	if asUser.Code != http.StatusForbidden || otherDomain.Code != http.StatusNotFound || deleteOther.Code != http.StatusNotFound || len(f.admin.writes) != 0 {
		t.Errorf("user %d, other domain %d / %d, writes %+v", asUser.Code, otherDomain.Code, deleteOther.Code, f.admin.writes)
	}
}

func TestWrites_ReadThePrincipalAgain(t *testing.T) {
	f := newFixture()
	// A GET caches bob as a domain admin; then he is demoted.
	f.get(t, "/api/admin/domains", domainAdminSub)
	f.dir.principals[domainAdminSub].Role = auth.RoleUser

	read := f.get(t, "/api/admin/domains", domainAdminSub)
	write := f.send(t, http.MethodDelete, "/api/admin/domains/example.com/aliases/team", "", domainAdminSub)

	if read.Code != http.StatusOK {
		t.Errorf("cached read = %d, want 200 until the cache expires", read.Code)
	}
	if write.Code != http.StatusForbidden || len(f.admin.writes) != 0 {
		t.Errorf("write after demotion = %d, writes %+v; want 403 and no write", write.Code, f.admin.writes)
	}
}

func TestListAudit(t *testing.T) {
	f := newFixture()

	body := decode(t, f.get(t, "/api/admin/domains/example.com/audit?cursor=c0&limit=5", domainAdminSub))

	entry := body["data"].([]any)[0].(map[string]any)
	if entry["at"] != "2026-12-15T09:30:00Z" || entry["action"] != "alias.put" || entry["actorEmail"] != "bob@example.com" || entry["target"] != "team@example.com" {
		t.Errorf("entry = %v", entry)
	}
	if body["meta"].(map[string]any)["nextCursor"] != "c1" || f.admin.cursor != "c0" || f.admin.limit != 5 {
		t.Errorf("meta = %v, asked %q %d", body["meta"], f.admin.cursor, f.admin.limit)
	}
	if rec := f.get(t, "/api/admin/domains/example.com/audit", userSub); rec.Code != http.StatusForbidden {
		t.Errorf("audit as a user = %d, want 403", rec.Code)
	}
}
