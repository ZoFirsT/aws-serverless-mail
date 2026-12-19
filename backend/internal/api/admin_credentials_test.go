package api

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func TestInviteUser_GivesAnExistingCognitoUserANewTemporaryPassword(t *testing.T) {
	// A retried invite: the first try made the Cognito user, but its password was lost.
	f := newFixture()
	f.logins.exists = true

	rec := f.sendUser(t, http.MethodPost, usersPath+"/carol/invite", `{}`, domainAdminSub)

	data, _ := decode(t, rec)["data"].(map[string]any)
	if rec.Code != http.StatusOK || data["temporaryPassword"] != "Temp-reset-2" {
		t.Errorf("invite = %d, want 200 with the new temporary password", rec.Code)
	}
	if !reflect.DeepEqual(f.logins.passwords, []string{"carol@example.com"}) || len(f.users.links) != 1 {
		t.Errorf("passwords reset for %v, links %+v", f.logins.passwords, f.users.links)
	}
	if !reflect.DeepEqual(f.logins.signedOut, []string{"carol@example.com"}) {
		t.Errorf("signed out %v, want carol: whoever had the old password may still be signed in", f.logins.signedOut)
	}
}

func TestInviteUser_NeverResetsASignInItCouldNotLink(t *testing.T) {
	// The Cognito user belongs to another mailbox, whose password must survive.
	f := newFixture()
	f.logins.exists = true
	f.users.linkErr = store.ErrPrincipalConflict

	rec := f.sendUser(t, http.MethodPost, usersPath+"/carol/invite", `{}`, domainAdminSub)

	if rec.Code != http.StatusConflict || len(f.logins.passwords) != 0 {
		t.Errorf("invite = %d %s; passwords reset for %v, want none", rec.Code, rec.Body, f.logins.passwords)
	}
}

func TestInviteUser_SaysToResetWhenTheNewPasswordFails(t *testing.T) {
	// The sign-in is linked by then, so Invite would answer 409: Reset password finishes it.
	cases := map[string]func(*fakeLogins){
		"the reset fails":    func(l *fakeLogins) { l.resetErr = errors.New("cognito down") },
		"the sign-out fails": func(l *fakeLogins) { l.signOutErr = errors.New("cognito down") },
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			f.logins.exists = true
			fail(f.logins)

			rec := f.sendUser(t, http.MethodPost, usersPath+"/carol/invite", `{}`, domainAdminSub)

			if rec.Code != http.StatusBadGateway || errorCode(t, rec) != "reset_failed" {
				t.Errorf("invite = %d %s, want 502 reset_failed", rec.Code, rec.Body)
			}
		})
	}
}

func TestResetPassword_AnswersATemporaryPasswordOnceAndEndsSessions(t *testing.T) {
	f := newFixture()

	rec := f.sendUser(t, http.MethodPost, usersPath+"/alice/password-reset", `{}`, domainAdminSub)

	data, _ := decode(t, rec)["data"].(map[string]any)
	if rec.Code != http.StatusOK || data["temporaryPassword"] != "Temp-reset-2" || data["email"] != "alice@example.com" {
		t.Fatalf("password reset = %d, want 200 with the temporary password", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if !reflect.DeepEqual(f.users.resets, []string{"user.password_reset alice@example.com"}) {
		t.Errorf("audited %v", f.users.resets)
	}
	if want := (store.Actor{UserID: "u-bob", Email: "bob@example.com", Sub: domainAdminSub}); f.users.actors[0] != want {
		t.Errorf("actor %+v, want %+v", f.users.actors[0], want)
	}
	if !reflect.DeepEqual(f.logins.signedOut, []string{"alice@example.com"}) || len(f.logins.totps) != 0 {
		t.Errorf("signed out %v, authenticators removed %v", f.logins.signedOut, f.logins.totps)
	}
}

func TestResetTotp_RemovesTheAuthenticatorAndEndsSessions(t *testing.T) {
	f := newFixture()

	rec := f.sendUser(t, http.MethodPost, usersPath+"/alice/totp-reset", `{}`, domainAdminSub)

	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "temporaryPassword") {
		t.Errorf("authenticator reset = %d, want 200 and no password", rec.Code)
	}
	if !reflect.DeepEqual(f.users.resets, []string{"user.totp_reset alice@example.com"}) ||
		!reflect.DeepEqual(f.logins.totps, []string{"alice@example.com"}) ||
		!reflect.DeepEqual(f.logins.signedOut, []string{"alice@example.com"}) || len(f.logins.passwords) != 0 {
		t.Errorf("audited %v, removed %v, signed out %v, passwords %v", f.users.resets, f.logins.totps, f.logins.signedOut, f.logins.passwords)
	}
}

func TestResets_Rules(t *testing.T) {
	cases := []struct {
		name, local, sub string
		status           int
	}{
		{"a domain admin resets a super admin", "boss", domainAdminSub, http.StatusForbidden},
		{"a super admin resets a super admin", "boss", superAdminSub, http.StatusForbidden},
		{"an admin resets itself", "bob", domainAdminSub, http.StatusForbidden},
		{"a super admin resets a domain admin", "bob", superAdminSub, http.StatusOK},
		{"a mailbox without a sign-in", "carol", domainAdminSub, http.StatusConflict},
		{"a missing mailbox", "nobody", domainAdminSub, http.StatusNotFound},
		{"a bad local part", "a..b", domainAdminSub, http.StatusBadRequest},
		{"a user", "alice", userSub, http.StatusForbidden},
	}
	for _, route := range []string{"password-reset", "totp-reset"} {
		for _, tc := range cases {
			t.Run(route+": "+tc.name, func(t *testing.T) {
				f := newFixture()

				rec := f.sendUser(t, http.MethodPost, usersPath+"/"+tc.local+"/"+route, `{}`, tc.sub)

				touched := len(f.users.resets) + len(f.logins.passwords) + len(f.logins.totps) + len(f.logins.signedOut)
				if rec.Code != tc.status || (tc.status != http.StatusOK) != (touched == 0) {
					t.Errorf("%d %s, %d changes; want %d", rec.Code, rec.Body, touched, tc.status)
				}
			})
		}
	}
}

func TestResets_TouchNothingWhenTheAuditEntryCannotBeWritten(t *testing.T) {
	cases := map[error]int{
		store.ErrActorNotAllowed: http.StatusForbidden,
		store.ErrUserChanged:     http.StatusConflict,
		store.ErrBusy:            http.StatusConflict,
	}
	for err, status := range cases {
		for _, route := range []string{"password-reset", "totp-reset"} {
			t.Run(route+": "+err.Error(), func(t *testing.T) {
				f := newFixture()
				f.users.resetErr = err

				rec := f.sendUser(t, http.MethodPost, usersPath+"/alice/"+route, `{}`, domainAdminSub)

				if rec.Code != status || len(f.logins.passwords)+len(f.logins.totps)+len(f.logins.signedOut) != 0 {
					t.Errorf("%d %s, want %d and Cognito untouched", rec.Code, rec.Body, status)
				}
			})
		}
	}
}

func TestResets_SayToRepeatWhenCognitoFails(t *testing.T) {
	cases := map[string]func(*fakeLogins){
		"the reset fails":    func(l *fakeLogins) { l.resetErr = errors.New("cognito down") },
		"the sign-out fails": func(l *fakeLogins) { l.signOutErr = errors.New("cognito down") },
	}
	for name, fail := range cases {
		for _, route := range []string{"password-reset", "totp-reset"} {
			t.Run(route+": "+name, func(t *testing.T) {
				f := newFixture()
				fail(f.logins)

				rec := f.sendUser(t, http.MethodPost, usersPath+"/alice/"+route, `{}`, domainAdminSub)

				if rec.Code != http.StatusBadGateway || errorCode(t, rec) != "reset_failed" || strings.Contains(rec.Body.String(), "Temp-") {
					t.Errorf("%d, want 502 reset_failed and no password", rec.Code)
				}
			})
		}
	}
}
