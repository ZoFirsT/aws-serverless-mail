package api

import (
	"context"
	"fmt"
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
		Entries: []store.AuditEntry{
			{
				At: time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC), ActorID: "u-bob", ActorEmail: "bob@" + domain,
				Action: store.AuditAliasPut, Target: "team@" + domain, Detail: []string{"bob@" + domain},
			},
			{
				At: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC), ActorID: "u-root", ActorEmail: "root@example.net",
				Action: store.AuditAliasDelete, Target: "old@" + domain,
			},
		},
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
		by: store.Actor{UserID: "u-bob", Email: "bob@example.com", Sub: domainAdminSub}, email: "team@example.com",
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
	const path = "/api/admin/domains/example.com/aliases/team"
	cases := []struct {
		name, path, contentType, body string
		status                        int
	}{
		{"upper-case local part", "/api/admin/domains/example.com/aliases/Team", "application/json", `{"targets":["bob@example.com"]}`, http.StatusBadRequest},
		{"local part with @", "/api/admin/domains/example.com/aliases/a@b", "application/json", `{"targets":["bob@example.com"]}`, http.StatusBadRequest},
		{"local part with a quote", "/api/admin/domains/example.com/aliases/a%22b", "application/json", `{"targets":["bob@example.com"]}`, http.StatusBadRequest},
		{"local part with a double dot", "/api/admin/domains/example.com/aliases/a..b", "application/json", `{"targets":["bob@example.com"]}`, http.StatusBadRequest},
		{"no targets", path, "application/json", `{"targets":[]}`, http.StatusBadRequest},
		{"target without @", path, "application/json", `{"targets":["bob"]}`, http.StatusBadRequest},
		{"unknown field", path, "application/json", `{"targets":["bob@example.com"],"admin":true}`, http.StatusBadRequest},
		{"not JSON", path, "application/json", `targets=bob`, http.StatusBadRequest},
		{"two objects", path, "application/json", `{"targets":["bob@example.com"]}{}`, http.StatusBadRequest},
		{"form content type", path, "application/x-www-form-urlencoded", `{"targets":["bob@example.com"]}`, http.StatusUnsupportedMediaType},
		{"no content type", path, "", `{"targets":["bob@example.com"]}`, http.StatusUnsupportedMediaType},
		{"too large", path, "application/json", `{"targets":["` + strings.Repeat("a", maxBodyBytes) + `@example.com"]}`, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			req := httptest.NewRequest(http.MethodPut, tc.path, strings.NewReader(tc.body))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}

			rec := f.doWith(t, req, accessClaims(superAdminSub))

			if rec.Code != tc.status || len(f.admin.writes) != 0 {
				t.Errorf("%d %s, writes %+v; want %d and no write", rec.Code, rec.Body, f.admin.writes, tc.status)
			}
		})
	}
}

func TestPutAlias_DropsRepeatedTargets(t *testing.T) {
	f := newFixture()

	rec := f.send(t, http.MethodPut, "/api/admin/domains/example.com/aliases/team", `{"targets":["bob@example.com","BOB@example.com"]}`, superAdminSub)

	if rec.Code != http.StatusOK || len(f.admin.writes) != 1 || len(f.admin.writes[0].targets) != 1 {
		t.Errorf("PUT with a repeated target = %d %s; writes %+v", rec.Code, rec.Body, f.admin.writes)
	}
}

func TestPutAlias_MapsStoreErrors(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{store.ErrAddressTaken, http.StatusConflict, "address_taken"},
		{store.ErrInvalidAlias, http.StatusBadRequest, "bad_request"},
		{store.ErrInvalidEmail, http.StatusBadRequest, "bad_request"},
		{store.ErrNoSuchDomain, http.StatusNotFound, "not_found"},
		{store.ErrNoSuchAlias, http.StatusNotFound, "not_found"},
		{fmt.Errorf("%w: conflict", store.ErrBusy), http.StatusConflict, "busy"},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			f := newFixture()
			f.admin.writeErr = tc.err

			rec := f.send(t, http.MethodPut, "/api/admin/domains/example.com/aliases/team", `{"targets":["bob@example.com"]}`, superAdminSub)

			if rec.Code != tc.status || errorCode(t, rec) != tc.code {
				t.Errorf("%d %s, want %d %s", rec.Code, rec.Body, tc.status, tc.code)
			}
		})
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

func TestAdminRoutes_ReadThePrincipalAgain(t *testing.T) {
	f := newFixture()
	// A GET caches bob as a domain admin; then he is demoted.
	f.get(t, "/api/folders", domainAdminSub)
	f.dir.principals[domainAdminSub].Role = auth.RoleUser
	f.admin.askedFor = nil

	reads := []string{
		"/api/admin/domains", "/api/admin/domains/example.com", "/api/admin/domains/example.com/users",
		"/api/admin/domains/example.com/aliases", "/api/admin/domains/example.com/audit",
	}
	for _, path := range reads {
		if rec := f.get(t, path, domainAdminSub); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s after the demotion = %d, want 403", path, rec.Code)
		}
	}
	if len(f.admin.askedFor) != 0 {
		t.Errorf("the table was read for %v", f.admin.askedFor)
	}
	write := f.send(t, http.MethodDelete, "/api/admin/domains/example.com/aliases/team", "", domainAdminSub)
	if write.Code != http.StatusForbidden || len(f.admin.writes) != 0 {
		t.Errorf("write after demotion = %d, writes %+v; want 403 and no write", write.Code, f.admin.writes)
	}
}

func TestListAudit(t *testing.T) {
	f := newFixture()

	body := decode(t, f.get(t, "/api/admin/domains/example.com/audit?cursor=c0&limit=5", domainAdminSub))

	entries := body["data"].([]any)
	entry := entries[0].(map[string]any)
	if entry["at"] != "2026-12-15T09:30:00Z" || entry["action"] != "alias.put" || entry["actorEmail"] != "bob@example.com" ||
		entry["target"] != "team@example.com" || len(entry["detail"].([]any)) != 1 {
		t.Errorf("entry = %v", entry)
	}
	// A platform admin's change shows no name to a domain admin.
	platform := entries[1].(map[string]any)
	if platform["byPlatform"] != true || platform["actorEmail"] != nil || platform["actorId"] != nil {
		t.Errorf("platform entry for a domain admin = %v", platform)
	}
	if body["meta"].(map[string]any)["nextCursor"] != "c1" || f.admin.cursor != "c0" || f.admin.limit != 5 {
		t.Errorf("meta = %v, asked %q %d", body["meta"], f.admin.cursor, f.admin.limit)
	}
	asSuper := decode(t, f.get(t, "/api/admin/domains/example.com/audit", superAdminSub))["data"].([]any)[1].(map[string]any)
	if asSuper["actorEmail"] != "root@example.net" || asSuper["byPlatform"] != nil {
		t.Errorf("platform entry for a super admin = %v", asSuper)
	}
	if rec := f.get(t, "/api/admin/domains/example.com/audit", userSub); rec.Code != http.StatusForbidden {
		t.Errorf("audit as a user = %d, want 403", rec.Code)
	}
}
