package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeDirectory knows alice (u-alice) and bob (u-bob) on example.com.
type fakeDirectory struct {
	principals map[string]*auth.Principal
	domains    map[string]routing.DomainStatus
	err        error
	calls      int
}

func newDirectory() *fakeDirectory {
	return &fakeDirectory{
		principals: map[string]*auth.Principal{
			"sub-alice": {Sub: "sub-alice", UserID: "u-alice", Email: "alice@example.com", Domain: "example.com", Role: auth.RoleUser, Status: auth.StatusActive},
			"sub-bob":   {Sub: "sub-bob", UserID: "u-bob", Email: "bob@example.com", Domain: "example.com", Role: auth.RoleDomainAdmin, Status: auth.StatusActive},
			"sub-root":  {Sub: "sub-root", UserID: "u-root", Email: "root@example.net", Domain: "example.net", Role: auth.RoleSuperAdmin, Status: auth.StatusActive},
		},
		domains: map[string]routing.DomainStatus{"example.com": routing.DomainActive, "example.net": routing.DomainActive},
	}
}

func (f *fakeDirectory) GetPrincipal(_ context.Context, sub string) (*auth.Principal, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	p, ok := f.principals[sub]
	if !ok {
		return nil, nil
	}
	clone := *p
	return &clone, nil
}

func (f *fakeDirectory) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	status, ok := f.domains[name]
	if !ok {
		return nil, nil
	}
	return &routing.Domain{Name: name, Status: status, Type: routing.DomainPrimary}, nil
}

// fakeMailbox stores messages per user ID and records every user ID it was asked for.
type fakeMailbox struct {
	messages map[string][]store.Message
	err      error
	panic    bool
	askedFor []string
	before   int64
	limit    int32
}

func newMailbox() *fakeMailbox {
	msg := func(uid int64, subject string) store.Message {
		return store.Message{
			Folder: "inbox", UID: uid, Subject: subject, ThreadID: "t1", InternalDate: "2026-12-13T09:00:00Z",
			From: []mailparse.Address{{Email: "carol@example.net"}}, Snippet: "hi",
			SESMessageID: "ses-" + subject, BlobKey: "inbound/ses-" + subject,
		}
	}
	return &fakeMailbox{messages: map[string][]store.Message{
		"u-alice": {msg(2, "alice-2"), msg(1, "alice-1")},
		"u-bob":   {msg(1, "bob-1")},
	}}
}

func (f *fakeMailbox) ListFolders(_ context.Context, userID string) ([]store.Folder, error) {
	f.askedFor = append(f.askedFor, userID)
	if f.panic {
		panic("boom")
	}
	if f.err != nil {
		return nil, f.err
	}
	return []store.Folder{{ID: "inbox", Name: "Inbox", Role: "inbox", Total: int64(len(f.messages[userID]))}}, nil
}

func (f *fakeMailbox) ListMessages(_ context.Context, userID, folder string, beforeUID int64, limit int32) (store.MessagePage, error) {
	f.askedFor = append(f.askedFor, userID)
	f.before, f.limit = beforeUID, limit
	if f.err != nil {
		return store.MessagePage{}, f.err
	}
	var page store.MessagePage
	for _, m := range f.messages[userID] {
		if m.Folder == folder && (beforeUID == 0 || m.UID < beforeUID) && len(page.Messages) < int(limit) {
			page.Messages = append(page.Messages, m)
		}
	}
	if len(page.Messages) == int(limit) {
		page.NextUID = page.Messages[len(page.Messages)-1].UID
	}
	return page, nil
}

func (f *fakeMailbox) GetMessage(_ context.Context, userID, folder string, uid int64) (*store.Message, error) {
	f.askedFor = append(f.askedFor, userID)
	if f.err != nil {
		return nil, f.err
	}
	for _, m := range f.messages[userID] {
		if m.Folder == folder && m.UID == uid {
			return &m, nil
		}
	}
	return nil, nil
}

type fakeBlobs struct {
	parsed    map[string]string
	tooLarge  bool
	err       error
	presigned []string
}

func (f *fakeBlobs) ReadParsed(_ context.Context, key string) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.tooLarge {
		return nil, ErrTooLarge
	}
	body, ok := f.parsed[key]
	if !ok {
		return nil, ErrNotFound
	}
	return []byte(body), nil
}

func (f *fakeBlobs) PresignDownload(_ context.Context, key string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.presigned = append(f.presigned, key)
	return "https://bucket.example/" + key + "?sig=x", nil
}

const (
	testClientID = "web-client"
	testIssuer   = "https://cognito-idp.ap-southeast-1.amazonaws.com/pool-1"
)

// accessClaims are the claims of an access token for the web client.
func accessClaims(sub string) map[string]string {
	return map[string]string{"sub": sub, "token_use": "access", "client_id": testClientID, "iss": testIssuer}
}

const testHostsEndpoint = "d111111abcdef8.cloudfront.net"

var testHosts = DomainHosts{Endpoint: testHostsEndpoint, WebHost: "webmail.example.org"}

type fixture struct {
	dir     *fakeDirectory
	mailbox *fakeMailbox
	blobs   *fakeBlobs
	admin   *fakeAdmin
	users   *fakeUsers
	logins  *fakeLogins
	domains *fakeDomains
	// identities is SES, as the domain-management API sees it.
	identities *fakeIdentities
	checks     *fakeChecks
	logs       *strings.Builder
	handler    http.Handler
	// usersHandler is the user-management API (its own function in AWS).
	usersHandler http.Handler
	// domainsHandler is the domain-management API (its own function in AWS).
	domainsHandler http.Handler
	now            time.Time
}

func newFixture() *fixture {
	f := &fixture{
		dir: newDirectory(), mailbox: newMailbox(), admin: newAdmin(), users: newUsers(), logins: &fakeLogins{},
		logs:  &strings.Builder{},
		blobs: &fakeBlobs{parsed: map[string]string{"parsed/ses-alice-1.json": `{"subject":"alice-1","text":"hello"}`}},
		now:   time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC),
	}
	f.domains = &fakeDomains{admin: f.admin, dns: map[string]store.DomainDNS{}}
	f.identities = &fakeIdentities{admin: f.admin}
	f.checks = &fakeChecks{admin: f.admin}
	principals := NewPrincipalCache(f.dir, time.Minute)
	principals.now = func() time.Time { return f.now }
	log := slog.New(slog.NewJSONHandler(f.logs, nil))
	f.handler = Server{
		Principals: principals, Mailbox: f.mailbox, Blobs: f.blobs, Admin: f.admin, SendAs: f.admin, Region: "ap-southeast-1", Hosts: testHosts,
		ClientID: testClientID, Issuer: testIssuer, Log: log,
	}.Handler()
	f.usersHandler = Server{
		Principals: principals, Admin: f.admin, Users: f.users, Logins: f.logins, Region: "ap-southeast-1", Hosts: testHosts,
		ClientID: testClientID, Issuer: testIssuer, Log: log,
	}.Handler()
	f.domainsHandler = Server{
		Principals: principals, Admin: f.admin, Domains: f.domains, Identities: f.identities, Checks: f.checks, Region: "ap-southeast-1", Hosts: testHosts,
		ClientID: testClientID, Issuer: testIssuer, Log: log,
	}.Handler()
	return f
}

// get sends a GET as the Cognito user sub, with an access token's claims.
func (f *fixture) get(t *testing.T, path, sub string) *httptest.ResponseRecorder {
	t.Helper()
	return f.doWith(t, httptest.NewRequest(http.MethodGet, path, nil), accessClaims(sub))
}

func (f *fixture) doWith(t *testing.T, req *http.Request, claims map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	if claims != nil {
		req = req.WithContext(WithClaims(req.Context(), claims))
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v: %s", err, rec.Body.String())
	}
	return body
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	e, _ := decode(t, rec)["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func TestMe_ReturnsThePrincipalFromTheTable(t *testing.T) {
	f := newFixture()

	rec := f.get(t, "/api/me", "sub-bob")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	data, _ := decode(t, rec)["data"].(map[string]any)
	want := map[string]any{"userId": "u-bob", "email": "bob@example.com", "domain": "example.com", "role": "DOMAIN_ADMIN"}
	for k, v := range want {
		if data[k] != v {
			t.Errorf("data[%s] = %v, want %v", k, data[k], v)
		}
	}
}

func TestResponses_AreJSONAndNeverCached(t *testing.T) {
	f := newFixture()

	rec := f.get(t, "/api/me", "sub-alice")

	for header, want := range map[string]string{
		"Content-Type": "application/json", "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

func TestAuthentication(t *testing.T) {
	access := accessClaims
	with := func(key, value string) map[string]string {
		claims := accessClaims("sub-alice")
		claims[key] = value
		return claims
	}
	tests := []struct {
		name     string
		claims   map[string]string
		setup    func(*fixture)
		wantCode int
		wantErr  string
	}{
		{name: "no claims", wantCode: http.StatusUnauthorized, wantErr: "unauthorized"},
		{name: "no sub", claims: with("sub", ""), wantCode: http.StatusUnauthorized, wantErr: "unauthorized"},
		{name: "ID token", claims: with("token_use", "id"), wantCode: http.StatusUnauthorized, wantErr: "unauthorized"},
		{name: "token of another app client", claims: with("client_id", "other-client"), wantCode: http.StatusUnauthorized, wantErr: "unauthorized"},
		{name: "token of another pool", claims: with("iss", "https://cognito-idp.ap-southeast-1.amazonaws.com/other"), wantCode: http.StatusUnauthorized, wantErr: "unauthorized"},
		{name: "unknown sub", claims: access("sub-mallory"), wantCode: http.StatusForbidden, wantErr: "account_inactive"},
		{
			name: "suspended user", claims: access("sub-alice"),
			setup:    func(f *fixture) { f.dir.principals["sub-alice"].Status = auth.StatusSuspended },
			wantCode: http.StatusForbidden, wantErr: "account_inactive",
		},
		{
			name: "suspended domain", claims: access("sub-alice"),
			setup:    func(f *fixture) { f.dir.domains["example.com"] = routing.DomainSuspended },
			wantCode: http.StatusForbidden, wantErr: "account_inactive",
		},
		{
			name: "table unavailable", claims: access("sub-alice"),
			setup:    func(f *fixture) { f.dir.err = errors.New("throttled") },
			wantCode: http.StatusServiceUnavailable, wantErr: "unavailable",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			if tt.setup != nil {
				tt.setup(f)
			}

			rec := f.doWith(t, httptest.NewRequest(http.MethodGet, "/api/folders", nil), tt.claims)

			if rec.Code != tt.wantCode || errorCode(t, rec) != tt.wantErr {
				t.Errorf("got %d %q, want %d %q: %s", rec.Code, errorCode(t, rec), tt.wantCode, tt.wantErr, rec.Body)
			}
			if len(f.mailbox.askedFor) != 0 {
				t.Errorf("mailbox was read for %v before the principal was allowed", f.mailbox.askedFor)
			}
		})
	}
}

func TestAuthentication_IgnoresClaimsAndHeadersOtherThanSub(t *testing.T) {
	f := newFixture()
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("X-User-Id", "u-bob")

	claims := accessClaims("sub-alice")
	claims["custom:domain"], claims["cognito:groups"] = "other.com", "SUPER_ADMIN"
	rec := f.doWith(t, req, claims)

	data, _ := decode(t, rec)["data"].(map[string]any)
	if data["userId"] != "u-alice" || data["role"] != "USER" || data["domain"] != "example.com" {
		t.Errorf("me = %v, want alice's own record from the table", data)
	}
}

func TestPrincipalCache_ReusesALookupForItsTTL(t *testing.T) {
	f := newFixture()

	f.get(t, "/api/me", "sub-alice")
	f.get(t, "/api/me", "sub-alice")
	f.now = f.now.Add(59 * time.Second)
	f.get(t, "/api/me", "sub-alice")
	if f.dir.calls != 1 {
		t.Fatalf("directory calls within the TTL = %d, want 1", f.dir.calls)
	}
	f.dir.principals["sub-alice"].Status = auth.StatusSuspended
	f.now = f.now.Add(2 * time.Second)
	rec := f.get(t, "/api/me", "sub-alice")

	if rec.Code != http.StatusForbidden || f.dir.calls != 2 {
		t.Errorf("after the TTL: status %d, calls %d; want 403 after a new lookup", rec.Code, f.dir.calls)
	}
}

func TestPrincipalCache_CachesDenialsBriefly(t *testing.T) {
	f := newFixture()
	f.dir.principals["sub-alice"].Status = auth.StatusSuspended
	f.get(t, "/api/me", "sub-alice")
	f.dir.principals["sub-alice"].Status = auth.StatusActive

	again := f.get(t, "/api/me", "sub-alice")
	f.now = f.now.Add(denialTTL + time.Second)
	later := f.get(t, "/api/me", "sub-alice")

	if again.Code != http.StatusForbidden || later.Code != http.StatusOK || f.dir.calls != 2 {
		t.Errorf("statuses %d then %d after %d lookups; want 403 from the cache, then 200 after one more lookup",
			again.Code, later.Code, f.dir.calls)
	}
}

func TestPrincipalCache_DoesNotCacheDirectoryErrors(t *testing.T) {
	f := newFixture()
	f.dir.err = errors.New("throttled")
	f.get(t, "/api/me", "sub-alice")
	f.dir.err = nil

	rec := f.get(t, "/api/me", "sub-alice")

	if rec.Code != http.StatusOK {
		t.Errorf("status after the table recovered = %d, want 200", rec.Code)
	}
}

func TestPrincipalCache_StaysBounded(t *testing.T) {
	c := NewPrincipalCache(newDirectory(), time.Minute)
	for i := range maxCachedPrincipals + 10 {
		c.put(string(rune('a'+i%26))+string(rune(i)), &auth.Principal{})
	}

	if n := len(c.entries); n > maxCachedPrincipals {
		t.Errorf("cache holds %d entries, want at most %d", n, maxCachedPrincipals)
	}
}

func TestFolders_ListsThePrincipalsFolders(t *testing.T) {
	f := newFixture()

	rec := f.get(t, "/api/folders", "sub-alice")

	data, _ := decode(t, rec)["data"].([]any)
	if rec.Code != http.StatusOK || len(data) != 1 {
		t.Fatalf("got %d %s, want one folder", rec.Code, rec.Body)
	}
	if folder, _ := data[0].(map[string]any); folder["id"] != "inbox" || folder["total"] != float64(2) {
		t.Errorf("folder = %v, want alice's inbox with 2 messages", folder)
	}
}

func TestMessages_PagesWithACursor(t *testing.T) {
	f := newFixture()

	first := f.get(t, "/api/folders/inbox/messages?limit=1", "sub-alice")
	meta, _ := decode(t, first)["meta"].(map[string]any)
	cursor, _ := meta["nextCursor"].(string)
	second := f.get(t, "/api/folders/inbox/messages?limit=1&cursor="+cursor, "sub-alice")

	subjects := func(rec *httptest.ResponseRecorder) []string {
		var out []string
		list, _ := decode(t, rec)["data"].([]any)
		for _, m := range list {
			subject, _ := m.(map[string]any)["subject"].(string)
			out = append(out, subject)
		}
		return out
	}
	if got := strings.Join(append(subjects(first), subjects(second)...), ","); got != "alice-2,alice-1" {
		t.Errorf("subjects = %s, want alice-2,alice-1", got)
	}
	if cursor == "" {
		t.Error("first page has no nextCursor")
	}
}

func TestMessages_LastPageHasNoCursor(t *testing.T) {
	f := newFixture()

	rec := f.get(t, "/api/folders/inbox/messages", "sub-alice")

	if meta, _ := decode(t, rec)["meta"].(map[string]any); meta["nextCursor"] != nil {
		t.Errorf("meta = %v, want no nextCursor", meta)
	}
}

func TestMessages_DefaultsAndCapsTheLimit(t *testing.T) {
	f := newFixture()

	f.get(t, "/api/folders/inbox/messages", "sub-alice")
	if f.mailbox.limit != defaultPageSize || f.mailbox.before != 0 {
		t.Errorf("default page: limit %d before %d, want limit %d from the start", f.mailbox.limit, f.mailbox.before, defaultPageSize)
	}
	f.get(t, "/api/folders/inbox/messages?limit=100000", "sub-alice")
	if f.mailbox.limit != maxPageSize {
		t.Errorf("capped limit = %d, want %d", f.mailbox.limit, maxPageSize)
	}
}

func TestMessages_DoNotLeakStorageKeys(t *testing.T) {
	f := newFixture()

	rec := f.get(t, "/api/folders/inbox/messages", "sub-alice")

	if body := rec.Body.String(); strings.Contains(body, "ses-") || strings.Contains(body, "inbound/") {
		t.Errorf("response exposes storage keys: %s", body)
	}
}

func TestBadRequests(t *testing.T) {
	for _, path := range []string{
		"/api/folders/inbox/messages?cursor=abc",
		"/api/folders/inbox/messages?cursor=0",
		"/api/folders/inbox/messages?cursor=-1",
		"/api/folders/inbox/messages?limit=0",
		"/api/folders/inbox/messages?limit=x",
		"/api/folders/in%23box/messages",
		"/api/messages/inbox/0",
		"/api/messages/inbox/abc",
		"/api/messages/inbox/99999999999",
		"/api/messages/in%23box/1/raw",
	} {
		t.Run(path, func(t *testing.T) {
			f := newFixture()

			rec := f.get(t, path, "sub-alice")

			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "bad_request" {
				t.Errorf("got %d %s, want 400 bad_request", rec.Code, rec.Body)
			}
		})
	}
}

func TestGetMessage_ReturnsTheSummaryAndParsedBody(t *testing.T) {
	f := newFixture()

	rec := f.get(t, "/api/messages/inbox/1", "sub-alice")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	data, _ := decode(t, rec)["data"].(map[string]any)
	message, _ := data["message"].(map[string]any)
	body, _ := data["body"].(map[string]any)
	if message["subject"] != "alice-1" || body["text"] != "hello" {
		t.Errorf("data = %v, want alice-1 with its parsed body", data)
	}
}

func TestGetMessage_IncludesTheRecipientsDeliveryStates(t *testing.T) {
	f := newFixture()
	at := time.Date(2026, 12, 15, 9, 18, 5, 0, time.UTC)
	f.mailbox.messages["u-alice"][1].Delivery = map[string]store.RecipientState{
		"carol@example.org": {Status: store.DeliveryBounced, At: at, Detail: "5.1.1 user unknown"},
	}

	rec := f.get(t, "/api/messages/inbox/1", "sub-alice")

	data, _ := decode(t, rec)["data"].(map[string]any)
	message, _ := data["message"].(map[string]any)
	carol, _ := message["delivery"].(map[string]any)["carol@example.org"].(map[string]any)
	if carol["status"] != "bounced" || carol["at"] != "2026-12-15T09:18:05Z" || carol["detail"] != "5.1.1 user unknown" {
		t.Errorf("delivery = %v", message["delivery"])
	}
}

func TestGetMessage_LeavesOutABodyThatIsTooLarge(t *testing.T) {
	f := newFixture()
	f.blobs.tooLarge = true

	rec := f.get(t, "/api/messages/inbox/1", "sub-alice")

	resp := decode(t, rec)
	data, _ := resp["data"].(map[string]any)
	meta, _ := resp["meta"].(map[string]any)
	if rec.Code != http.StatusOK || data["body"] != nil || meta["bodyTooLarge"] != true {
		t.Errorf("got %d %v, want 200 with no body and bodyTooLarge", rec.Code, resp)
	}
}

// IDOR: a request names a folder and a UID only. The mailbox is always the
// principal's, so another user's message is simply not found.
func TestMessages_AnotherUsersMessageIsNotFound(t *testing.T) {
	f := newFixture()

	get := f.get(t, "/api/messages/inbox/2", "sub-bob")
	raw := f.get(t, "/api/messages/inbox/2/raw", "sub-bob")

	if get.Code != http.StatusNotFound || raw.Code != http.StatusNotFound || errorCode(t, get) != "not_found" {
		t.Errorf("bob reading alice's UID 2: get %d, raw %d; want 404, 404", get.Code, raw.Code)
	}
	for _, id := range f.mailbox.askedFor {
		if id != "u-bob" {
			t.Errorf("mailbox read for %q while serving bob", id)
		}
	}
	if len(f.blobs.presigned) != 0 {
		t.Errorf("presigned %v for bob", f.blobs.presigned)
	}
}

func TestRaw_ReturnsAShortLivedDownloadLink(t *testing.T) {
	f := newFixture()

	rec := f.get(t, "/api/messages/inbox/1/raw", "sub-alice")

	data, _ := decode(t, rec)["data"].(map[string]any)
	if rec.Code != http.StatusOK || data["url"] != "https://bucket.example/inbound/ses-alice-1?sig=x" || data["expiresIn"] != float64(300) {
		t.Errorf("got %d %v, want 200 with the presigned link for 300 s", rec.Code, data)
	}
	if rec.Header().Get("Location") != "" {
		t.Errorf("Location = %q, want no redirect", rec.Header().Get("Location"))
	}
}

func TestStorageErrors_AreUnavailableAndLogged(t *testing.T) {
	for _, path := range []string{"/api/folders", "/api/folders/inbox/messages", "/api/messages/inbox/1", "/api/messages/inbox/1/raw"} {
		t.Run(path, func(t *testing.T) {
			f := newFixture()
			f.mailbox.err = errors.New("dynamodb throttled")

			rec := f.get(t, path, "sub-alice")

			if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "throttled") {
				t.Errorf("got %d %s, want 503 without the cause", rec.Code, rec.Body)
			}
			if !strings.Contains(f.logs.String(), "dynamodb throttled") {
				t.Errorf("logs do not explain the failure: %s", f.logs)
			}
		})
	}
}

func TestBlobErrors_AreUnavailable(t *testing.T) {
	for _, path := range []string{"/api/messages/inbox/1", "/api/messages/inbox/1/raw"} {
		t.Run(path, func(t *testing.T) {
			f := newFixture()
			f.blobs.err = errors.New("s3 down")

			rec := f.get(t, path, "sub-alice")

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("got %d, want 503", rec.Code)
			}
		})
	}
}

func TestGetMessage_MissingParsedBodyStillReturnsTheSummary(t *testing.T) {
	f := newFixture()
	f.blobs.parsed = map[string]string{}

	rec := f.get(t, "/api/messages/inbox/1", "sub-alice")

	resp := decode(t, rec)
	data, _ := resp["data"].(map[string]any)
	meta, _ := resp["meta"].(map[string]any)
	if rec.Code != http.StatusOK || data["body"] != nil || meta["bodyMissing"] != true || data["message"] == nil {
		t.Errorf("got %d %v, want 200 with the summary and bodyMissing", rec.Code, resp)
	}
}

func TestGetMessage_BrokenParsedBodyIsAnError(t *testing.T) {
	f := newFixture()
	f.blobs.parsed["parsed/ses-alice-1.json"] = `{"text":`

	rec := f.get(t, "/api/messages/inbox/1", "sub-alice")

	if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "unavailable" {
		t.Errorf("got %d %s, want 503 unavailable", rec.Code, rec.Body)
	}
}

func TestPanics_BecomeAJSONError(t *testing.T) {
	f := newFixture()
	f.mailbox.panic = true

	rec := f.get(t, "/api/folders", "sub-alice")

	if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "internal" {
		t.Errorf("got %d %s, want 500 internal", rec.Code, rec.Body)
	}
	if !strings.Contains(f.logs.String(), "panic") {
		t.Errorf("logs do not report the panic: %s", f.logs)
	}
}

func TestUnknownRoute_IsAJSONNotFound(t *testing.T) {
	f := newFixture()

	rec := f.get(t, "/api/nope", "sub-alice")

	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Errorf("got %d %s, want 404 not_found", rec.Code, rec.Body)
	}
}

func TestAccessLog_HasIDsButNoEmailOrSubject(t *testing.T) {
	f := newFixture()

	f.get(t, "/api/messages/inbox/1", "sub-alice")

	logs := f.logs.String()
	for _, want := range []string{`"userId":"u-alice"`, `"status":200`, `"route":"GET /api/messages/{folder}/{uid}"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("access log lacks %s: %s", want, logs)
		}
	}
	if strings.Contains(logs, "@") || strings.Contains(logs, "alice-1") {
		t.Errorf("access log has an email or a subject: %s", logs)
	}
}

func TestLimitParam_CapsLargeLimitsAndRejectsBadOnes(t *testing.T) {
	tests := []struct {
		in     string
		want   int32
		wantOK bool
	}{
		{"", defaultPageSize, true},
		{"7", 7, true},
		{"100000", maxPageSize, true},
		// Past int32 and int64: capped, never wrapped to a small or negative size.
		{"4294967297", maxPageSize, true},
		{"99999999999999999999", maxPageSize, true},
		{"-99999999999999999999", 0, false},
		{"0", 0, false},
		{"-3", 0, false},
		{"x", 0, false},
	}
	for _, tt := range tests {
		got, ok := limitParam(tt.in)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("limitParam(%q) = %d, %v; want %d, %v", tt.in, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestNeedsFreshPrincipal(t *testing.T) {
	cases := []struct {
		method, pattern string
		want            bool
	}{
		{http.MethodGet, "GET /api/folders", false},
		{http.MethodHead, "GET /api/folders", false},
		{http.MethodGet, "GET /api/messages/{folder}/{uid}", false},
		{http.MethodGet, "", false}, // no such route: nothing is read
		{http.MethodGet, "GET /api/messages/{folder}/{uid}/raw", true},
		{http.MethodGet, "GET /api/messages/{folder}/{uid}/parts/{part}", true},
		{http.MethodGet, "GET /api/admin/domains", true},
		{http.MethodHead, "GET /api/admin/domains", true},
		{http.MethodPost, "POST /api/send", true},
		{http.MethodDelete, "DELETE /api/drafts/{uid}", true},
		{http.MethodPut, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.pattern, func(t *testing.T) {
			if got := needsFreshPrincipal(tc.method, tc.pattern); got != tc.want {
				t.Errorf("needsFreshPrincipal = %v, want %v", got, tc.want)
			}
		})
	}
}
