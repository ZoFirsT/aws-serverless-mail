package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

var rootActor = store.Actor{UserID: "u-root", Email: "root@example.net", Sub: superAdminSub}

// fakeDomains writes into the admin fake's domains, so the reads after a
// write see it.
type fakeDomains struct {
	admin      *fakeAdmin
	created    []routing.Domain
	dns        map[string]store.DomainDNS
	changes    []domainUpdate
	onboarding [][2]routing.DomainStatus
	actors     []store.Actor
	createErr  error
	dnsErr     error
	updateErr  error
	deleteErr  error
}

// DeleteDomain runs the cleanup first, as the store does.
func (f *fakeDomains) DeleteDomain(ctx context.Context, by store.Actor, name string, cleanup func(context.Context) error) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	if err := cleanup(ctx); err != nil {
		return err
	}
	f.actors = append(f.actors, by)
	delete(f.admin.domains, name)
	return nil
}

type domainUpdate struct {
	name   string
	change store.DomainChange
}

func (f *fakeDomains) CreateDomain(_ context.Context, by store.Actor, d routing.Domain) error {
	if f.createErr != nil {
		return f.createErr
	}
	if _, ok := f.admin.domains[d.Name]; ok {
		return store.ErrDomainExists
	}
	f.actors = append(f.actors, by)
	f.created = append(f.created, d)
	f.admin.domains[d.Name] = store.DomainInfo{Domain: d}
	return nil
}

func (f *fakeDomains) SetDomainDNS(_ context.Context, by store.Actor, name string, dns store.DomainDNS) error {
	if f.dnsErr != nil {
		return f.dnsErr
	}
	f.actors = append(f.actors, by)
	f.dns[name] = dns
	info := f.admin.domains[name]
	info.DNS = dns
	f.admin.domains[name] = info
	return nil
}

func (f *fakeDomains) UpdateDomain(_ context.Context, by store.Actor, name string, c store.DomainChange) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	if c.AliasOf != nil && *c.AliasOf != "" && name == "example.com" {
		return store.ErrDomainInUse // the fake's one domain with mailboxes
	}
	f.actors = append(f.actors, by)
	f.changes = append(f.changes, domainUpdate{name: name, change: c})
	info := f.admin.domains[name]
	if c.Status != nil {
		info.Domain.Status = *c.Status
	}
	if c.AliasOf != nil {
		info.Domain.AliasOf = *c.AliasOf
		info.Domain.Type = routing.DomainPrimary
		if *c.AliasOf != "" {
			info.Domain.Type = routing.DomainAlias
		}
	}
	if c.CatchAll != nil {
		info.Domain.CatchAll = *c.CatchAll
	}
	if c.SendingPaused != nil {
		info.Domain.SendingPaused = *c.SendingPaused
	}
	f.admin.domains[name] = info
	return nil
}

type fakeIdentities struct {
	provisioned  []string
	asked        []string
	verified     bool
	provisionErr error
	deleted      []string
	deleteErr    error
	verifiedErr  error
	// admin and hostedFirst record whether the domain was stored before SES was called.
	admin       *fakeAdmin
	hostedFirst []bool
}

var testDNS = store.DomainDNS{
	DKIMTokens:    []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)},
	MailFromLabel: "bounce",
}

func (f *fakeIdentities) Provision(_ context.Context, domain string) (store.DomainDNS, error) {
	f.provisioned = append(f.provisioned, domain)
	if f.admin != nil {
		_, hosted := f.admin.domains[domain]
		f.hostedFirst = append(f.hostedFirst, hosted)
	}
	if f.provisionErr != nil {
		return store.DomainDNS{}, f.provisionErr
	}
	return testDNS, nil
}

func (f *fakeIdentities) Delete(_ context.Context, domain string) error {
	f.deleted = append(f.deleted, domain)
	return f.deleteErr
}

func (f *fakeIdentities) Verified(_ context.Context, domain string) (bool, error) {
	f.asked = append(f.asked, domain)
	return f.verified, f.verifiedErr
}

func (f *fixture) sendDomain(t *testing.T, method, path, body, sub string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(WithClaims(req.Context(), accessClaims(sub)))
	rec := httptest.NewRecorder()
	f.domainsHandler.ServeHTTP(rec, req)
	return rec
}

// withDNS gives a domain the DKIM tokens SES gave it.
func withDNS(f *fixture, name string) {
	info := f.admin.domains[name]
	info.DNS = testDNS
	f.admin.domains[name] = info
}

func suspend(f *fixture, name string) {
	info := f.admin.domains[name]
	info.Domain.Status = routing.DomainSuspended
	f.admin.domains[name] = info
}

func TestDomainsHandler_ServesOnlyTheDomainWrites(t *testing.T) {
	f := newFixture()

	onWebmail := f.send(t, http.MethodPost, "/api/admin/domains", `{"name":"new.com"}`, superAdminSub)
	mail := f.sendDomain(t, http.MethodGet, "/api/folders", "", superAdminSub)
	reads := f.sendDomain(t, http.MethodGet, "/api/admin/domains", "", superAdminSub)

	for name, rec := range map[string]*httptest.ResponseRecorder{"webmail POST domain": onWebmail, "mail": mail, "admin reads": reads} {
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: status = %d, want it not served", name, rec.Code)
		}
	}
	if len(f.domains.created) != 0 {
		t.Errorf("created %v, want nothing", f.domains.created)
	}
}

func TestCreateDomain_AddsItPendingWithItsSESIdentity(t *testing.T) {
	f := newFixture()

	rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains", `{"name":" New-Domain.COM. "}`, superAdminSub)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body)
	}
	want := []routing.Domain{{Name: "new-domain.com", Status: routing.DomainPendingDNS, Type: routing.DomainPrimary}}
	if !reflect.DeepEqual(f.domains.created, want) || !reflect.DeepEqual(f.identities.provisioned, []string{"new-domain.com"}) {
		t.Errorf("created %+v, provisioned %v; want new-domain.com pending, with its identity", f.domains.created, f.identities.provisioned)
	}
	if !reflect.DeepEqual(f.identities.hostedFirst, []bool{false}) {
		t.Errorf("domain stored before SES = %v, want SES first", f.identities.hostedFirst)
	}
	if !reflect.DeepEqual(f.domains.dns["new-domain.com"], testDNS) {
		t.Errorf("stored DNS = %+v, want %+v", f.domains.dns["new-domain.com"], testDNS)
	}
	for _, by := range f.domains.actors {
		if by != rootActor {
			t.Errorf("actor = %+v, want %+v", by, rootActor)
		}
	}
	data, _ := decode(t, rec)["data"].(map[string]any)
	domain, _ := data["domain"].(map[string]any)
	dns, _ := data["dns"].(map[string]any)
	if domain["status"] != "PENDING_DNS" || dns == nil || !strings.Contains(dns["bind"].(string), "bounce.new-domain.com") {
		t.Errorf("data = %v, want the pending domain and its DNS records", data)
	}
}

func TestCreateDomain_Refusals(t *testing.T) {
	cases := []struct {
		name, body, sub string
		setup           func(*fixture)
		wantCode        int
		wantErr         string
	}{
		{"domain admin", `{"name":"new.com"}`, domainAdminSub, nil, http.StatusForbidden, "forbidden"},
		{"user", `{"name":"new.com"}`, userSub, nil, http.StatusForbidden, "forbidden"},
		{"bad name", `{"name":"not a domain"}`, superAdminSub, nil, http.StatusBadRequest, "bad_request"},
		{"no name", `{}`, superAdminSub, nil, http.StatusBadRequest, "bad_request"},
		{"unknown field", `{"name":"new.com","status":"ACTIVE"}`, superAdminSub, nil, http.StatusBadRequest, "bad_request"},
		{"already hosted", `{"name":"example.org"}`, superAdminSub, nil, http.StatusConflict, "domain_exists"},
		{"the MAIL FROM of a hosted domain", `{"name":"bounce.example.com"}`, superAdminSub, nil, http.StatusConflict, "reserved"},
		{
			"table unavailable", `{"name":"new.com"}`, superAdminSub,
			func(f *fixture) { f.admin.err = errors.New("table unavailable") }, http.StatusServiceUnavailable, "unavailable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			if tc.setup != nil {
				tc.setup(f)
			}

			rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains", tc.body, tc.sub)

			if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantErr {
				t.Errorf("status = %d %q, want %d %q: %s", rec.Code, errorCode(t, rec), tc.wantCode, tc.wantErr, rec.Body)
			}
			if len(f.identities.provisioned) != 0 {
				t.Errorf("provisioned %v, want no SES call", f.identities.provisioned)
			}
		})
	}
}

func TestCreateDomain_StoresNothingWhenSESRefuses(t *testing.T) {
	denied := &smithy.GenericAPIError{Code: "AccessDeniedException"}
	cases := []struct {
		name     string
		err      error
		wantCode int
		wantErr  string
		wantLog  string
	}{
		{"SES fails", &smithy.GenericAPIError{Code: "TooManyRequestsException"}, http.StatusBadGateway, "identity_failed", "TooManyRequestsException"},
		{"identity of another workload", fmt.Errorf("%w: %w", sesidentity.ErrNotManaged, denied), http.StatusConflict, "identity_exists", "AccessDeniedException"},
		{"unsupported identity", fmt.Errorf("%w: BYODKIM", sesidentity.ErrUnsupported), http.StatusConflict, "identity_unsupported", "none"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.identities.provisionErr = tc.err

			rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains", `{"name":"new.com"}`, superAdminSub)

			if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantErr {
				t.Errorf("status = %d %q, want %d %q", rec.Code, errorCode(t, rec), tc.wantCode, tc.wantErr)
			}
			if _, ok := f.admin.domains["new.com"]; ok || len(f.domains.created) != 0 {
				t.Errorf("domain stored = %v, want nothing stored", ok)
			}
			if logs := f.logs.String(); !strings.Contains(logs, tc.wantLog) || strings.Contains(logs, "new.com") {
				t.Errorf("logs = %s, want %s and no domain", logs, tc.wantLog)
			}
		})
	}
}

func TestCreateDomain_StoreFailures(t *testing.T) {
	cases := []struct {
		name      string
		createErr error
		wantCode  int
		wantErr   string
	}{
		{"added meanwhile by someone else", store.ErrDomainExists, http.StatusConflict, "domain_exists"},
		{"admin rights gone", store.ErrActorNotAllowed, http.StatusForbidden, "rights_changed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.domains.createErr = tc.createErr

			rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains", `{"name":"new.com"}`, superAdminSub)

			if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantErr {
				t.Errorf("status = %d %q, want %d %q", rec.Code, errorCode(t, rec), tc.wantCode, tc.wantErr)
			}
		})
	}
}

func TestCreateDomain_StoreFailureAfterSESIsFinishedByTheIdentityRoute(t *testing.T) {
	f := newFixture()
	f.domains.dnsErr = errors.New("table unavailable")

	rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains", `{"name":"new.com"}`, superAdminSub)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body)
	}
	if _, ok := f.admin.domains["new.com"]; !ok {
		t.Fatal("the domain row is gone, want it kept for the identity route")
	}
	f.domains.dnsErr = nil
	retry := f.sendDomain(t, http.MethodPost, "/api/admin/domains/new.com/identity", `{}`, superAdminSub)
	if retry.Code != http.StatusOK || !reflect.DeepEqual(f.domains.dns["new.com"], testDNS) {
		t.Errorf("retry status = %d, DNS %+v; want 200 with the DNS stored", retry.Code, f.domains.dns["new.com"])
	}
}

func TestCreateDomain_ARetryAfterAStoreFailureTakesUpTheIdentity(t *testing.T) {
	f := newFixture()
	f.domains.createErr = errors.New("table unavailable")
	if rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains", `{"name":"new.com"}`, superAdminSub); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("first status = %d, want 503", rec.Code)
	}
	f.domains.createErr = nil

	rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains", `{"name":"new.com"}`, superAdminSub)

	if rec.Code != http.StatusCreated || !reflect.DeepEqual(f.identities.provisioned, []string{"new.com", "new.com"}) {
		t.Errorf("status = %d, provisioned %v; want 201 after setting up the identity again", rec.Code, f.identities.provisioned)
	}
}

func TestProvisionDomain_RetriesTheSESSetup(t *testing.T) {
	f := newFixture()

	rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains/example.org/identity", `{}`, superAdminSub)

	if rec.Code != http.StatusOK || !reflect.DeepEqual(f.identities.provisioned, []string{"example.org"}) {
		t.Errorf("status = %d, provisioned %v; want 200 for example.org: %s", rec.Code, f.identities.provisioned, rec.Body)
	}
	if denied := f.sendDomain(t, http.MethodPost, "/api/admin/domains/example.com/identity", `{}`, domainAdminSub); denied.Code != http.StatusForbidden {
		t.Errorf("domain admin retry status = %d, want 403", denied.Code)
	}
}

func TestUpdateDomain_DomainAdminSetsTheCatchAll(t *testing.T) {
	f := newFixture()

	rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.com", `{"catchAll":" Info@Example.com "}`, domainAdminSub)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	want := []domainUpdate{{name: "example.com", change: store.DomainChange{CatchAll: strPtr("info@example.com"), ExpectStatus: routing.DomainActive}}}
	if !reflect.DeepEqual(f.domains.changes, want) {
		t.Errorf("changes = %+v, want %+v", f.domains.changes, want)
	}
	data, _ := decode(t, rec)["data"].(map[string]any)
	if domain, _ := data["domain"].(map[string]any); domain["catchAll"] != "info@example.com" {
		t.Errorf("data = %v, want the new catch-all", data)
	}
}

func strPtr(s string) *string { return &s }

func TestUpdateDomain_StatusRules(t *testing.T) {
	cases := []struct {
		name       string
		domain     string
		body       string
		setup      func(*fixture)
		wantCode   int
		wantErr    string
		wantStatus routing.DomainStatus // after the request
		wantAsked  bool                 // asked SES whether it is verified
	}{
		{"suspend an active domain", "example.com", `{"status":"SUSPENDED"}`, nil, http.StatusOK, "", routing.DomainSuspended, false},
		{"lift a suspension", "example.com", `{"status":"ACTIVE"}`, func(f *fixture) { suspend(f, "example.com") }, http.StatusOK, "", routing.DomainActive, false},
		{"activate a verified domain", "example.org", `{"status":"ACTIVE"}`, func(f *fixture) { f.identities.verified = true }, http.StatusOK, "", routing.DomainActive, true},
		{"activate an unverified domain", "example.org", `{"status":"ACTIVE"}`, nil, http.StatusConflict, "not_verified", routing.DomainPendingDNS, true},
		{
			"activate a domain whose identity is not ours", "example.org", `{"status":"ACTIVE"}`,
			func(f *fixture) { f.identities.verifiedErr = sesidentity.ErrNotManaged }, http.StatusConflict, "identity_exists", routing.DomainPendingDNS, true,
		},
		{
			"SES unavailable", "example.org", `{"status":"ACTIVE"}`,
			func(f *fixture) { f.identities.verifiedErr = errors.New("throttled") }, http.StatusBadGateway, "ses_unavailable", routing.DomainPendingDNS, true,
		},
		{
			"activate a domain without an identity", "example.org", `{"status":"ACTIVE"}`,
			func(f *fixture) { f.identities.verifiedErr = sesidentity.ErrNoIdentity }, http.StatusConflict, "no_identity", routing.DomainPendingDNS, true,
		},
		{
			"activate a domain whose DKIM tokens are not stored", "example.org", `{"status":"ACTIVE"}`,
			func(f *fixture) {
				f.identities.verified = true
				info := f.admin.domains["example.org"]
				info.DNS = store.DomainDNS{}
				f.admin.domains["example.org"] = info
			}, http.StatusConflict, "no_identity", routing.DomainPendingDNS, false,
		},
		{"suspend a pending domain", "example.org", `{"status":"SUSPENDED"}`, nil, http.StatusConflict, "not_active", routing.DomainPendingDNS, false},
		{"a status set by the checks", "example.com", `{"status":"FAILED"}`, nil, http.StatusBadRequest, "bad_request", routing.DomainActive, false},
		{"nothing to change", "example.com", `{}`, nil, http.StatusBadRequest, "bad_request", routing.DomainActive, false},
		{"the same status", "example.com", `{"status":"ACTIVE"}`, nil, http.StatusOK, "", routing.DomainActive, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			withDNS(f, "example.org")
			if tc.setup != nil {
				tc.setup(f)
			}
			before := f.admin.domains[tc.domain].Domain.Status

			rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/"+tc.domain, tc.body, superAdminSub)

			if rec.Code != tc.wantCode || (tc.wantErr != "" && errorCode(t, rec) != tc.wantErr) {
				t.Fatalf("status = %d %q, want %d %q: %s", rec.Code, errorCode(t, rec), tc.wantCode, tc.wantErr, rec.Body)
			}
			if got := f.admin.domains[tc.domain].Domain.Status; got != tc.wantStatus {
				t.Errorf("domain status = %s, want %s", got, tc.wantStatus)
			}
			if (len(f.identities.asked) > 0) != tc.wantAsked {
				t.Errorf("asked SES = %v, want %v", f.identities.asked, tc.wantAsked)
			}
			for _, c := range f.domains.changes {
				if c.change.ExpectStatus != before {
					t.Errorf("ExpectStatus = %s, want %s", c.change.ExpectStatus, before)
				}
			}
		})
	}
}

func TestUpdateDomain_SameStatusWritesNothing(t *testing.T) {
	f := newFixture()

	f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.com", `{"status":"ACTIVE"}`, superAdminSub)

	if len(f.domains.changes) != 0 {
		t.Errorf("changes = %+v, want none", f.domains.changes)
	}
}

func TestUpdateDomain_Refusals(t *testing.T) {
	cases := []struct {
		name, body, sub string
		setup           func(*fixture)
		wantCode        int
		wantErr         string
	}{
		{"domain admin changes the status", `{"status":"SUSPENDED"}`, domainAdminSub, nil, http.StatusForbidden, "forbidden"},
		{"user", `{"catchAll":"info@example.com"}`, userSub, nil, http.StatusForbidden, "forbidden"},
		{
			"domain admin on a suspended domain", `{"catchAll":"info@example.com"}`, domainAdminSub,
			func(f *fixture) { suspend(f, "example.com") }, http.StatusForbidden, "forbidden",
		},
		{"catch-all on another domain", `{"catchAll":"info@example.org"}`, domainAdminSub, nil, http.StatusBadRequest, "bad_request"},
		{"catch-all that is not an address", `{"catchAll":"example.com"}`, domainAdminSub, nil, http.StatusBadRequest, "bad_request"},
		{
			"catch-all that does not exist", `{"catchAll":"nobody@example.com"}`, domainAdminSub,
			func(f *fixture) { f.domains.updateErr = store.ErrNoSuchAddress }, http.StatusBadRequest, "no_such_address",
		},
		{
			"changed since read", `{"catchAll":"info@example.com"}`, domainAdminSub,
			func(f *fixture) { f.domains.updateErr = store.ErrDomainChanged }, http.StatusConflict, "changed",
		},
		{
			"another change in progress", `{"catchAll":"info@example.com"}`, domainAdminSub,
			func(f *fixture) { f.domains.updateErr = store.ErrBusy }, http.StatusConflict, "busy",
		},
		{
			"admin rights gone", `{"catchAll":"info@example.com"}`, domainAdminSub,
			func(f *fixture) { f.domains.updateErr = store.ErrActorNotAllowed }, http.StatusForbidden, "rights_changed",
		},
		{
			"store says invalid", `{"catchAll":"info@example.com"}`, domainAdminSub,
			func(f *fixture) { f.domains.updateErr = store.ErrInvalidChange }, http.StatusBadRequest, "bad_request",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			if tc.setup != nil {
				tc.setup(f)
			}

			rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.com", tc.body, tc.sub)

			if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantErr {
				t.Errorf("status = %d %q, want %d %q: %s", rec.Code, errorCode(t, rec), tc.wantCode, tc.wantErr, rec.Body)
			}
		})
	}
}

func TestUpdateDomain_SuperAdminChangesASuspendedDomainsCatchAll(t *testing.T) {
	f := newFixture()
	suspend(f, "example.com")

	rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.com", `{"catchAll":""}`, superAdminSub)

	if rec.Code != http.StatusOK || len(f.domains.changes) != 1 || *f.domains.changes[0].change.CatchAll != "" {
		t.Errorf("status = %d, changes %+v; want the catch-all cleared", rec.Code, f.domains.changes)
	}
}

func TestCreateDomain_BounceOfAnotherDomainIsAnOrdinaryName(t *testing.T) {
	f := newFixture()

	// bounce.<a domain not hosted here> is an ordinary name.
	if ok := f.sendDomain(t, http.MethodPost, "/api/admin/domains", `{"name":"bounce.other.com"}`, superAdminSub); ok.Code != http.StatusCreated {
		t.Errorf("bounce.other.com status = %d, want 201", ok.Code)
	}
}

func TestProvisionDomain_DomainGoneMeanwhile(t *testing.T) {
	f := newFixture()
	f.domains.dnsErr = store.ErrNoSuchDomain

	rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains/example.org/identity", `{}`, superAdminSub)

	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no such domain") {
		t.Errorf("status = %d: %s, want 404 no such domain", rec.Code, rec.Body)
	}
}

func TestUpdateDomain_SuperAdminMakesAnAliasDomain(t *testing.T) {
	f := newFixture() // example.org has no mailboxes in the fake

	rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.org", `{"aliasOf":" Example.com "}`, superAdminSub)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	want := []domainUpdate{{name: "example.org", change: store.DomainChange{AliasOf: strPtr("example.com"), ExpectStatus: routing.DomainPendingDNS, ExpectAliasOf: strPtr("")}}}
	if !reflect.DeepEqual(f.domains.changes, want) {
		t.Errorf("changes = %+v, want %+v", f.domains.changes, want)
	}
	data, _ := decode(t, rec)["data"].(map[string]any)
	if domain, _ := data["domain"].(map[string]any); domain["aliasOf"] != "example.com" {
		t.Errorf("data = %v, want the alias target", data)
	}
}

func TestUpdateDomain_AliasRefusals(t *testing.T) {
	// example.org has no mailboxes in the fake; example.com has.
	cases := []struct {
		name, domain, body, sub string
		setup                   func(*fixture)
		wantCode                int
		wantErr                 string
	}{
		{"domain admin", "example.com", `{"aliasOf":"example.org"}`, domainAdminSub, nil, http.StatusForbidden, "forbidden"},
		{"itself", "example.org", `{"aliasOf":"example.org"}`, superAdminSub, nil, http.StatusBadRequest, "bad_request"},
		{"not a hostname", "example.org", `{"aliasOf":"not a name"}`, superAdminSub, nil, http.StatusBadRequest, "bad_request"},
		{"a domain with mailboxes", "example.com", `{"aliasOf":"example.org"}`, superAdminSub, nil, http.StatusConflict, "domain_in_use"},
		{
			"a target that is not a hosted primary domain", "example.org", `{"aliasOf":"example.net"}`, superAdminSub,
			func(f *fixture) { f.domains.updateErr = store.ErrBadAliasTarget }, http.StatusBadRequest, "bad_alias_target",
		},
		{
			"a catch-all on an alias domain", "example.net", `{"catchAll":"info@example.net"}`, superAdminSub,
			func(f *fixture) { aliasDomain(f, "example.net", "example.com") }, http.StatusBadRequest, "bad_request",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			if tc.setup != nil {
				tc.setup(f)
			}

			rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/"+tc.domain, tc.body, tc.sub)

			if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantErr {
				t.Errorf("status = %d %q, want %d %q: %s", rec.Code, errorCode(t, rec), tc.wantCode, tc.wantErr, rec.Body)
			}
			if f.domains.updateErr == nil && len(f.domains.changes) != 0 {
				t.Errorf("changes = %+v, want none", f.domains.changes)
			}
		})
	}
}

func aliasDomain(f *fixture, name, target string) {
	f.admin.domains[name] = store.DomainInfo{Domain: routing.Domain{
		Name: name, Status: routing.DomainActive, Type: routing.DomainAlias, AliasOf: target,
	}}
}

func TestUpdateDomain_AliasAsItIsWritesNothing(t *testing.T) {
	f := newFixture()

	rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.com", `{"aliasOf":""}`, superAdminSub)

	if rec.Code != http.StatusOK || len(f.domains.changes) != 0 {
		t.Errorf("status = %d, changes = %+v; want 200 and nothing written", rec.Code, f.domains.changes)
	}
}

func (f *fakeDomains) SetOnboardingStatus(_ context.Context, by store.Actor, name string, from, to routing.DomainStatus) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	f.actors = append(f.actors, by)
	f.onboarding = append(f.onboarding, [2]routing.DomainStatus{from, to})
	info := f.admin.domains[name]
	info.Domain.Status = to
	f.admin.domains[name] = info
	return nil
}

func TestUpdateDomain_SuperAdminChecksAFailedDomainAgain(t *testing.T) {
	f := newFixture()
	failed := f.admin.domains["example.org"]
	failed.Domain.Status = routing.DomainFailed
	f.admin.domains["example.org"] = failed

	rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.org", `{"status":"VERIFYING"}`, superAdminSub)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if want := [][2]routing.DomainStatus{{routing.DomainFailed, routing.DomainVerifying}}; !reflect.DeepEqual(f.domains.onboarding, want) {
		t.Errorf("onboarding moves = %v, want %v", f.domains.onboarding, want)
	}
}

func TestUpdateDomain_CheckAgainRefusals(t *testing.T) {
	cases := []struct {
		name, body, sub string
		failed          bool
		wantCode        int
	}{
		{"a domain admin", `{"status":"VERIFYING"}`, domainAdminSub, true, http.StatusForbidden},
		{"a domain that has not failed", `{"status":"VERIFYING"}`, superAdminSub, false, http.StatusConflict},
		{"with another change", `{"status":"VERIFYING","catchAll":""}`, superAdminSub, true, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			if tc.failed {
				info := f.admin.domains["example.com"]
				info.Domain.Status = routing.DomainFailed
				f.admin.domains["example.com"] = info
			}

			rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.com", tc.body, tc.sub)

			if rec.Code != tc.wantCode || len(f.domains.onboarding) != 0 {
				t.Errorf("status = %d, moves %v; want %d and none: %s", rec.Code, f.domains.onboarding, tc.wantCode, rec.Body)
			}
		})
	}
}

func pauseSending(f *fixture, name string) {
	info := f.admin.domains[name]
	info.Domain.SendingPaused = true
	f.admin.domains[name] = info
}

func TestUpdateDomain_SuperAdminPausesAndResumesSending(t *testing.T) {
	cases := []struct {
		name, body string
		paused     bool // before
		want       bool
		writes     int
	}{
		{"pause", `{"sendingPaused":true}`, false, true, 1},
		{"resume", `{"sendingPaused":false}`, true, false, 1},
		{"already sending", `{"sendingPaused":false}`, false, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			if tc.paused {
				pauseSending(f, "example.com")
			}

			rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.com", tc.body, superAdminSub)

			if rec.Code != http.StatusOK || len(f.domains.changes) != tc.writes {
				t.Fatalf("PATCH = %d %s, %d writes; want 200 and %d", rec.Code, rec.Body, len(f.domains.changes), tc.writes)
			}
			if got := f.admin.domains["example.com"].Domain; got.SendingPaused != tc.want || got.Status != routing.DomainActive {
				t.Errorf("domain = %+v, want ACTIVE, paused %v", got, tc.want)
			}
			if strings.Contains(rec.Body.String(), `"sendingPaused":true`) != tc.want {
				t.Errorf("answer = %s, want paused %v", rec.Body, tc.want)
			}
		})
	}
}

func TestUpdateDomain_ADomainAdminCannotResumeSending(t *testing.T) {
	f := newFixture()
	pauseSending(f, "example.com")

	rec := f.sendDomain(t, http.MethodPatch, "/api/admin/domains/example.com", `{"sendingPaused":false}`, domainAdminSub)

	if rec.Code != http.StatusForbidden || len(f.domains.changes) != 0 {
		t.Errorf("PATCH = %d %s, want 403 and no write", rec.Code, rec.Body)
	}
}

func TestDeleteDomain_RemovesTheIdentityAndTheDomain(t *testing.T) {
	cases := map[string]error{
		"its identity":                    nil,
		"an identity already gone":        sesidentity.ErrNoIdentity,
		"an identity that is not ours":    sesidentity.ErrNotManaged,
		"an identity IAM hides, wrapping": fmt.Errorf("%w: %w", sesidentity.ErrNotManaged, &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "example.org"}),
	}
	for name, sesErr := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			f.identities.deleteErr = sesErr

			rec := f.sendDomain(t, http.MethodDelete, "/api/admin/domains/example.org", "", superAdminSub)

			if _, left := f.admin.domains["example.org"]; rec.Code != http.StatusNoContent || left {
				t.Errorf("DELETE = %d %s, still hosted %v; want 204 and gone", rec.Code, rec.Body, left)
			}
			if !reflect.DeepEqual(f.identities.deleted, []string{"example.org"}) || !reflect.DeepEqual(f.domains.actors, []store.Actor{rootActor}) {
				t.Errorf("identities %v by %v", f.identities.deleted, f.domains.actors)
			}
			if strings.Contains(f.logs.String(), "example.org") {
				t.Errorf("logs name the domain: %s", f.logs)
			}
			if logged := strings.Contains(f.logs.String(), "no SES identity of ours"); logged != (sesErr != nil) {
				t.Errorf("logged a missing identity: %v, with SES answering %v", logged, sesErr)
			}
		})
	}
}

func TestDeleteDomain_Refusals(t *testing.T) {
	cases := []struct {
		name, path, sub string
		setup           func(*fixture)
		status          int
		code            string
	}{
		{"a domain in use", "example.org", superAdminSub, func(f *fixture) { f.domains.deleteErr = store.ErrDomainInUse }, http.StatusConflict, "domain_in_use"},
		{"someone else is changing it", "example.org", superAdminSub, func(f *fixture) { f.domains.deleteErr = store.ErrBusy }, http.StatusConflict, "busy"},
		{"SES fails", "example.org", superAdminSub, func(f *fixture) { f.identities.deleteErr = errors.New("ses is down") }, http.StatusBadGateway, "ses_unavailable"},
		{"a domain that is not here", "nowhere.org", superAdminSub, func(*fixture) {}, http.StatusNotFound, "not_found"},
		{"a domain admin, of its own domain", "example.com", domainAdminSub, func(*fixture) {}, http.StatusForbidden, "forbidden"},
		{"a user", "example.com", userSub, func(*fixture) {}, http.StatusForbidden, "forbidden"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			tc.setup(f)
			before := len(f.admin.domains)

			rec := f.sendDomain(t, http.MethodDelete, "/api/admin/domains/"+tc.path, "", tc.sub)

			if rec.Code != tc.status || errorCode(t, rec) != tc.code || len(f.admin.domains) != before {
				t.Errorf("DELETE = %d %s, %d domains; want %d %s and no change", rec.Code, rec.Body, len(f.admin.domains), tc.status, tc.code)
			}
		})
	}
}
