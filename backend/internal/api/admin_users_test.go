package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeUsers holds the mailboxes of example.com: alice (USER), bob
// (DOMAIN_ADMIN, the domain admin's own mailbox), boss (SUPER_ADMIN) and
// carol (no sign-in yet).
type fakeUsers struct {
	users     map[string]store.UserSummary
	created   []store.NewUser
	links     []auth.Link
	updates   []userUpdate
	actors    []store.Actor
	createErr error
	linkErr   error
	updateErr error
	resets    []string // action and email, in order
	resetErr  error
	deletes   []store.Deletion
	deleteErr error
	deleted   []string // subs of the deleted mailboxes' Cognito users
}

type userUpdate struct {
	email  string
	change store.UserChange
}

func newUsers() *fakeUsers {
	signedIn := func(id, email string, role auth.Role) store.UserSummary {
		return store.UserSummary{UserID: id, Email: email, Role: role, Status: auth.StatusActive, SignIn: true}
	}
	return &fakeUsers{users: map[string]store.UserSummary{
		"alice@example.com": signedIn("u-alice", "alice@example.com", auth.RoleUser),
		"bob@example.com":   signedIn("u-bob", "bob@example.com", auth.RoleDomainAdmin),
		"boss@example.com":  signedIn("u-boss", "boss@example.com", auth.RoleSuperAdmin),
		"carol@example.com": {UserID: "u-carol", Email: "carol@example.com"},
	}}
}

func (f *fakeUsers) CreateUser(_ context.Context, by store.Actor, u store.NewUser) (store.User, error) {
	if f.createErr != nil {
		return store.User{}, f.createErr
	}
	f.actors = append(f.actors, by)
	f.created = append(f.created, u)
	f.users[u.Email] = store.UserSummary{UserID: "u-new", Email: u.Email, QuotaBytes: u.QuotaBytes}
	return store.User{ID: "u-new", Email: u.Email}, nil
}

func (f *fakeUsers) LinkPrincipal(_ context.Context, by store.Actor, l auth.Link) error {
	if f.linkErr != nil {
		return f.linkErr
	}
	f.actors = append(f.actors, by)
	f.links = append(f.links, l)
	u := f.users[l.Email]
	u.Role, u.Status, u.SignIn = l.Role, auth.StatusActive, true
	if u.Role == "" {
		u.Role = auth.RoleUser
	}
	f.users[l.Email] = u
	return nil
}

func (f *fakeUsers) GetUser(_ context.Context, email string) (store.UserSummary, error) {
	u, ok := f.users[email]
	if !ok {
		return store.UserSummary{}, store.ErrNoSuchUser
	}
	return u, nil
}

func (f *fakeUsers) UpdateUser(_ context.Context, by store.Actor, email string, c store.UserChange) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	f.actors = append(f.actors, by)
	f.updates = append(f.updates, userUpdate{email, c})
	return nil
}

func (f *fakeUsers) RecordReset(_ context.Context, by store.Actor, email, action string, _ auth.Role) error {
	if f.resetErr != nil {
		return f.resetErr
	}
	f.actors = append(f.actors, by)
	f.resets = append(f.resets, action+" "+email)
	return nil
}

func (f *fakeUsers) DeleteUser(_ context.Context, by store.Actor, d store.Deletion) (string, error) {
	if f.deleteErr != nil {
		return "", f.deleteErr
	}
	f.actors = append(f.actors, by)
	f.deletes = append(f.deletes, d)
	signIn := f.users[d.Email].SignIn
	delete(f.users, d.Email)
	if !signIn {
		return "", nil
	}
	return "sub-of-" + d.UserID, nil
}

func (f *fakeUsers) IsDeletedSignIn(_ context.Context, sub string) (bool, error) {
	return slices.Contains(f.deleted, sub), nil
}

type fakeLogins struct {
	deleted    []string // subs
	deleteErr  error
	created    []string
	signedOut  []string
	passwords  []string // emails whose password was reset
	totps      []string // emails whose authenticator was removed
	exists     bool     // the Cognito user is there already (a retried invite)
	createErr  error
	signOutErr error
	resetErr   error
}

func (f *fakeLogins) CreateLogin(_ context.Context, email, domain string) (cognito.Login, error) {
	if f.createErr != nil {
		return cognito.Login{}, f.createErr
	}
	f.created = append(f.created, email+" "+domain)
	if f.exists {
		return cognito.Login{Sub: "sub-old"}, nil
	}
	return cognito.Login{Sub: "sub-new", Created: true, TemporaryPassword: "Temp-first-1"}, nil
}

func (f *fakeLogins) ResetPassword(_ context.Context, email string) (string, error) {
	if f.resetErr != nil {
		return "", f.resetErr
	}
	f.passwords = append(f.passwords, email)
	return "Temp-reset-2", nil
}

func (f *fakeLogins) ResetTotp(_ context.Context, email string) error {
	if f.resetErr != nil {
		return f.resetErr
	}
	f.totps = append(f.totps, email)
	return nil
}

func (f *fakeLogins) SignOut(_ context.Context, email string) error {
	if f.signOutErr != nil {
		return f.signOutErr
	}
	f.signedOut = append(f.signedOut, email)
	return nil
}

func (f *fakeLogins) DeleteLogin(_ context.Context, sub string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deleted = append(f.deleted, sub)
	f.exists = false
	return nil
}

const usersPath = "/api/admin/domains/example.com/users"

// sendUser sends a JSON request to the user-management API.
func (f *fixture) sendUser(t *testing.T, method, path, body, sub string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if claims := accessClaims(sub); claims != nil {
		req = req.WithContext(WithClaims(req.Context(), claims))
	}
	rec := httptest.NewRecorder()
	f.usersHandler.ServeHTTP(rec, req)
	return rec
}

func TestHandlers_ServeOnlyTheirOwnRoutes(t *testing.T) {
	f := newFixture()

	onWebmail := f.send(t, http.MethodPost, usersPath, `{"local":"dave"}`, superAdminSub)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/folders", nil)
	f.usersHandler.ServeHTTP(rec, req.WithContext(WithClaims(req.Context(), accessClaims(userSub))))

	if onWebmail.Code != http.StatusNotFound || rec.Code != http.StatusNotFound {
		t.Errorf("user route on the webmail API = %d, mail route on the user API = %d; want 404 for both", onWebmail.Code, rec.Code)
	}
}

func TestCreateUser_ADomainAdminCreatesAMailboxWithItsSignIn(t *testing.T) {
	f := newFixture()

	rec := f.sendUser(t, http.MethodPost, usersPath, `{"local":"dave","role":"DOMAIN_ADMIN"}`, domainAdminSub)

	if rec.Code != http.StatusCreated {
		t.Fatalf("POST users = %d %s", rec.Code, rec.Body)
	}
	if want := []store.NewUser{{Email: "dave@example.com", QuotaBytes: store.DefaultQuotaBytes}}; !reflect.DeepEqual(f.users.created, want) {
		t.Errorf("created %+v, want %+v", f.users.created, want)
	}
	if want := []string{"dave@example.com example.com"}; !reflect.DeepEqual(f.logins.created, want) {
		t.Errorf("logins %v, want %v", f.logins.created, want)
	}
	want := []auth.Link{{Sub: "sub-new", UserID: "u-new", Email: "dave@example.com", Domain: "example.com", Role: auth.RoleDomainAdmin}}
	if !reflect.DeepEqual(f.users.links, want) {
		t.Errorf("links %+v, want %+v", f.users.links, want)
	}
	for _, a := range f.users.actors {
		if a != (store.Actor{UserID: "u-bob", Email: "bob@example.com", Sub: domainAdminSub}) {
			t.Errorf("actor %+v, want bob", a)
		}
	}
	data := decode(t, rec)["data"].(map[string]any)
	if data["temporaryPassword"] != "Temp-first-1" {
		t.Error("the answer has no temporary password for the admin to pass on")
	}
	if data["email"] != "dave@example.com" || data["role"] != "DOMAIN_ADMIN" || data["signIn"] != true {
		t.Errorf("data = %v", data)
	}
}

func TestCreateUser_ASuperAdminSetsTheQuotaAndMakesAUserByDefault(t *testing.T) {
	f := newFixture()

	rec := f.sendUser(t, http.MethodPost, usersPath, `{"local":"dave","quotaBytes":0}`, superAdminSub)

	if rec.Code != http.StatusCreated || len(f.users.links) != 1 || f.users.links[0].Role != auth.RoleUser {
		t.Errorf("POST users = %d %s; links %+v", rec.Code, rec.Body, f.users.links)
	}
	if len(f.users.created) != 1 || f.users.created[0].QuotaBytes != 0 {
		t.Errorf("created %+v, want an unlimited quota", f.users.created)
	}
}

func TestCreateUser_Refuses(t *testing.T) {
	cases := []struct {
		name, path, body, sub string
		status                int
	}{
		{"super admin role from a domain admin", usersPath, `{"local":"dave","role":"SUPER_ADMIN"}`, domainAdminSub, http.StatusForbidden},
		{"super admin role from a super admin", usersPath, `{"local":"dave","role":"SUPER_ADMIN"}`, superAdminSub, http.StatusForbidden},
		{"an unknown role", usersPath, `{"local":"dave","role":"OWNER"}`, domainAdminSub, http.StatusBadRequest},
		{"a bad local part", usersPath, `{"local":"Dave"}`, domainAdminSub, http.StatusBadRequest},
		{"no local part", usersPath, `{}`, domainAdminSub, http.StatusBadRequest},
		{"a negative quota", usersPath, `{"local":"dave","quotaBytes":-1}`, superAdminSub, http.StatusBadRequest},
		{"a quota from a domain admin", usersPath, `{"local":"dave","quotaBytes":0}`, domainAdminSub, http.StatusForbidden},
		{"a user", usersPath, `{"local":"dave"}`, userSub, http.StatusForbidden},
		{"another domain", "/api/admin/domains/example.org/users", `{"local":"dave"}`, domainAdminSub, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()

			rec := f.sendUser(t, http.MethodPost, tc.path, tc.body, tc.sub)

			if rec.Code != tc.status || len(f.users.created) != 0 || len(f.logins.created) != 0 {
				t.Errorf("%d %s, created %+v; want %d and nothing created", rec.Code, rec.Body, f.users.created, tc.status)
			}
		})
	}
}

func TestCreateUser_SaysHowToRetryWhenTheSignInFails(t *testing.T) {
	f := newFixture()
	f.logins.createErr = errors.New("cognito down")

	rec := f.sendUser(t, http.MethodPost, usersPath, `{"local":"dave"}`, domainAdminSub)

	if rec.Code != http.StatusBadGateway || errorCode(t, rec) != "invite_failed" || len(f.users.created) != 1 || len(f.users.links) != 0 {
		t.Errorf("POST users = %d %s; created %+v links %+v", rec.Code, rec.Body, f.users.created, f.users.links)
	}
}

func TestCreateUser_MapsStoreErrors(t *testing.T) {
	cases := []struct {
		err    error
		status int
	}{
		{store.ErrAddressTaken, http.StatusConflict},
		{store.ErrNoSuchDomain, http.StatusNotFound},
		{store.ErrInvalidEmail, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			f := newFixture()
			f.users.createErr = tc.err

			rec := f.sendUser(t, http.MethodPost, usersPath, `{"local":"dave"}`, domainAdminSub)

			if rec.Code != tc.status || len(f.logins.created) != 0 {
				t.Errorf("%d %s, want %d and no sign-in", rec.Code, rec.Body, tc.status)
			}
		})
	}
}

func TestInviteUser_CreatesTheMissingSignIn(t *testing.T) {
	f := newFixture()

	rec := f.sendUser(t, http.MethodPost, usersPath+"/carol/invite", `{}`, domainAdminSub)

	want := []auth.Link{{Sub: "sub-new", UserID: "u-carol", Email: "carol@example.com", Domain: "example.com"}}
	if rec.Code != http.StatusOK || !reflect.DeepEqual(f.users.links, want) {
		t.Errorf("invite = %d %s; links %+v, want %+v", rec.Code, rec.Body, f.users.links, want)
	}
}

func TestInviteUser_Refuses(t *testing.T) {
	cases := []struct {
		name, local, body string
		status            int
	}{
		{"a mailbox that has a sign-in", "alice", `{}`, http.StatusConflict},
		{"a missing mailbox", "nobody", `{}`, http.StatusNotFound},
		{"a bad local part", "a..b", `{}`, http.StatusBadRequest},
		{"the super admin role", "carol", `{"role":"SUPER_ADMIN"}`, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()

			rec := f.sendUser(t, http.MethodPost, usersPath+"/"+tc.local+"/invite", tc.body, domainAdminSub)

			if rec.Code != tc.status || len(f.logins.created) != 0 {
				t.Errorf("%d %s, want %d and no sign-in", rec.Code, rec.Body, tc.status)
			}
		})
	}
}

func TestInviteUser_MapsLinkFailures(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{errors.New("throttled"), http.StatusBadGateway, "invite_failed"},
		{store.ErrPrincipalConflict, http.StatusConflict, "sign_in_taken"},
		{store.ErrActorNotAllowed, http.StatusForbidden, "rights_changed"},
		{store.ErrBusy, http.StatusConflict, "busy"},
		{store.ErrNoSuchUser, http.StatusNotFound, "not_found"}, // deleted meanwhile
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			f := newFixture()
			f.users.linkErr = tc.err

			rec := f.sendUser(t, http.MethodPost, usersPath+"/carol/invite", `{}`, domainAdminSub)

			if rec.Code != tc.status || errorCode(t, rec) != tc.code {
				t.Errorf("invite = %d %s, want %d %s", rec.Code, rec.Body, tc.status, tc.code)
			}
		})
	}
}

func TestUpdateUser_SuspendingAUserEndsItsSessions(t *testing.T) {
	f := newFixture()

	rec := f.sendUser(t, http.MethodPatch, usersPath+"/alice", `{"status":"SUSPENDED"}`, domainAdminSub)

	want := []userUpdate{{"alice@example.com", store.UserChange{Status: auth.StatusSuspended, ExpectRole: auth.RoleUser}}}
	if rec.Code != http.StatusOK || !reflect.DeepEqual(f.users.updates, want) {
		t.Errorf("PATCH = %d %s; updates %+v, want %+v", rec.Code, rec.Body, f.users.updates, want)
	}
	if !reflect.DeepEqual(f.logins.signedOut, []string{"alice@example.com"}) {
		t.Errorf("signed out %v, want alice", f.logins.signedOut)
	}
}

func TestUpdateUser_ChangesRoleAndQuotaWithoutSigningOut(t *testing.T) {
	f := newFixture()

	rec := f.sendUser(t, http.MethodPatch, usersPath+"/alice", `{"role":"DOMAIN_ADMIN","status":"ACTIVE","quotaBytes":5}`, superAdminSub)

	quota := int64(5)
	want := []userUpdate{{"alice@example.com", store.UserChange{
		Role: auth.RoleDomainAdmin, Status: auth.StatusActive, QuotaBytes: &quota, ExpectRole: auth.RoleUser,
	}}}
	if rec.Code != http.StatusOK || !reflect.DeepEqual(f.users.updates, want) || len(f.logins.signedOut) != 0 {
		t.Errorf("PATCH = %d %s; updates %+v; signed out %v", rec.Code, rec.Body, f.users.updates, f.logins.signedOut)
	}
}

func TestUpdateUser_Rules(t *testing.T) {
	cases := []struct {
		name, local, body, sub string
		status                 int
	}{
		{"grant super admin", "alice", `{"role":"SUPER_ADMIN"}`, superAdminSub, http.StatusForbidden},
		{"a domain admin touches a super admin", "boss", `{"quotaBytes":1}`, domainAdminSub, http.StatusForbidden},
		{"a super admin changes a super admin's role", "boss", `{"role":"USER"}`, superAdminSub, http.StatusForbidden},
		{"a super admin changes a super admin's quota", "boss", `{"quotaBytes":1}`, superAdminSub, http.StatusOK},
		{"an admin changes its own role", "bob", `{"role":"USER"}`, domainAdminSub, http.StatusForbidden},
		{"an admin suspends itself", "bob", `{"status":"SUSPENDED"}`, domainAdminSub, http.StatusForbidden},
		{"a domain admin changes a quota", "alice", `{"quotaBytes":1}`, domainAdminSub, http.StatusForbidden},
		{"a domain admin changes its own quota", "bob", `{"quotaBytes":0}`, domainAdminSub, http.StatusForbidden},
		{"a super admin suspends a domain admin", "bob", `{"status":"SUSPENDED"}`, superAdminSub, http.StatusOK},
		{"a role for a mailbox without a sign-in", "carol", `{"role":"DOMAIN_ADMIN"}`, domainAdminSub, http.StatusConflict},
		{"the quota of a mailbox without a sign-in", "carol", `{"quotaBytes":1}`, superAdminSub, http.StatusOK},
		{"a missing mailbox", "nobody", `{"quotaBytes":1}`, domainAdminSub, http.StatusNotFound},
		{"nothing to change", "alice", `{}`, domainAdminSub, http.StatusBadRequest},
		{"an unknown role", "alice", `{"role":"OWNER"}`, domainAdminSub, http.StatusBadRequest},
		{"an unknown status", "alice", `{"status":"GONE"}`, domainAdminSub, http.StatusBadRequest},
		{"a negative quota", "alice", `{"quotaBytes":-5}`, superAdminSub, http.StatusBadRequest},
		{"a user", "alice", `{"quotaBytes":1}`, userSub, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()

			rec := f.sendUser(t, http.MethodPatch, usersPath+"/"+tc.local, tc.body, tc.sub)

			if rec.Code != tc.status || (tc.status != http.StatusOK) != (len(f.users.updates) == 0) {
				t.Errorf("%d %s, updates %+v; want %d", rec.Code, rec.Body, f.users.updates, tc.status)
			}
		})
	}
}

func TestUpdateUser_SaysToRepeatWhenTheSignOutFails(t *testing.T) {
	f := newFixture()
	f.logins.signOutErr = errors.New("cognito down")

	rec := f.sendUser(t, http.MethodPatch, usersPath+"/alice", `{"status":"SUSPENDED"}`, domainAdminSub)

	if rec.Code != http.StatusBadGateway || errorCode(t, rec) != "signout_failed" || len(f.users.updates) != 1 {
		t.Errorf("PATCH = %d %s; updates %+v", rec.Code, rec.Body, f.users.updates)
	}
}

func TestUpdateUser_MapsStoreErrors(t *testing.T) {
	cases := []struct {
		err    error
		status int
	}{
		{store.ErrUserChanged, http.StatusConflict},
		{store.ErrNoSignIn, http.StatusConflict},
		{store.ErrInvalidChange, http.StatusBadRequest},
		{store.ErrNoSuchUser, http.StatusNotFound},
		{store.ErrActorNotAllowed, http.StatusForbidden},
		{errors.New("throttled"), http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			f := newFixture()
			f.users.updateErr = tc.err

			rec := f.sendUser(t, http.MethodPatch, usersPath+"/alice", `{"status":"SUSPENDED"}`, domainAdminSub)

			if rec.Code != tc.status || len(f.logins.signedOut) != 0 {
				t.Errorf("%d %s, want %d and no sign-out", rec.Code, rec.Body, tc.status)
			}
		})
	}
}
