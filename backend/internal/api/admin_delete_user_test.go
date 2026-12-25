package api

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// deletePath asks for the mailbox by its address and its ID.
func deletePath(local string) string { return usersPath + "/" + local + "?userId=u-" + local }

func TestDeleteUser_DeletesTheMailboxThenItsSignIn(t *testing.T) {
	cases := map[string]struct {
		role auth.Role
		subs []string
	}{
		"alice": {auth.RoleUser, []string{"sub-of-u-alice"}},
		"carol": {"", nil}, // never invited
	}
	for local, want := range cases {
		t.Run(local, func(t *testing.T) {
			f := newFixture()

			rec := f.sendUser(t, http.MethodDelete, deletePath(local), "", domainAdminSub)

			if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
				t.Errorf("DELETE = %d %s, want 204", rec.Code, rec.Body)
			}
			deletion := store.Deletion{Email: local + "@example.com", UserID: "u-" + local, ExpectRole: want.role}
			if !reflect.DeepEqual(f.users.deletes, []store.Deletion{deletion}) || !reflect.DeepEqual(f.logins.deleted, want.subs) {
				t.Errorf("deleted mailboxes %+v, sign-ins %q", f.users.deletes, f.logins.deleted)
			}
			if len(f.users.actors) != 1 || f.users.actors[0].Sub != domainAdminSub {
				t.Errorf("actors = %+v, want the domain admin", f.users.actors)
			}
		})
	}
}

func TestDeleteUser_Rules(t *testing.T) {
	cases := []struct {
		name, path, sub string
		status          int
	}{
		{"an admin deletes its own mailbox", deletePath("bob"), domainAdminSub, http.StatusForbidden},
		{"a super admin deletes its own mailbox", deletePath("boss"), superAdminSub, http.StatusForbidden},
		{"a domain admin deletes a super admin", deletePath("boss"), domainAdminSub, http.StatusForbidden},
		{"a user", deletePath("alice"), userSub, http.StatusForbidden},
		{"a bad name", deletePath("Alice!"), domainAdminSub, http.StatusBadRequest},
		{"no mailbox ID", usersPath + "/alice", domainAdminSub, http.StatusBadRequest},
		{"no such mailbox", deletePath("nobody"), domainAdminSub, http.StatusNotFound},
		{"a super admin deletes a domain admin", deletePath("bob"), superAdminSub, http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()

			rec := f.sendUser(t, http.MethodDelete, tc.path, "", tc.sub)

			done := tc.status == http.StatusNoContent
			if rec.Code != tc.status || done != (len(f.users.deletes) == 1) || done != (len(f.logins.deleted) == 1) {
				t.Errorf("%d %s, deleted %+v and sign-ins %q; want %d", rec.Code, rec.Body, f.users.deletes, f.logins.deleted, tc.status)
			}
		})
	}
}

// The address is free at once, so a repeated request may find another mailbox
// there. It is not the one the admin agreed to lose.
func TestDeleteUser_ARepeatNeverDeletesANewMailboxAtTheAddress(t *testing.T) {
	f := newFixture()
	alice := f.users.users["alice@example.com"]
	if rec := f.sendUser(t, http.MethodDelete, deletePath("alice"), "", domainAdminSub); rec.Code != http.StatusNoContent {
		t.Fatalf("first DELETE = %d %s, want 204", rec.Code, rec.Body)
	}
	alice.UserID = "u-alice-2"
	f.users.users[alice.Email] = alice

	again := f.sendUser(t, http.MethodDelete, deletePath("alice"), "", domainAdminSub)

	if again.Code != http.StatusNotFound || errorCode(t, again) != "mailbox_gone" {
		t.Errorf("again = %d %s, want 404", again.Code, again.Body)
	}
	if _, kept := f.users.users[alice.Email]; !kept || len(f.logins.deleted) != 1 {
		t.Errorf("new mailbox kept = %v, sign-ins deleted %q; want it untouched", kept, f.logins.deleted)
	}
}

// The mailbox is gone and its sign-in opens nothing: what is left is the
// purge's work, not the admin's.
func TestDeleteUser_SucceedsWhenCognitoIsDown(t *testing.T) {
	f := newFixture()
	f.logins.deleteErr = errors.New("cognito down")

	rec := f.sendUser(t, http.MethodDelete, deletePath("alice"), "", domainAdminSub)

	if rec.Code != http.StatusNoContent || len(f.users.deletes) != 1 {
		t.Errorf("DELETE = %d %s, deleted %+v; want 204", rec.Code, rec.Body, f.users.deletes)
	}
}

// The old owner may still have a session, and the authenticator app is theirs.
func TestCreateUser_NeverReusesTheSignInOfADeletedMailbox(t *testing.T) {
	f := newFixture()
	f.logins.exists, f.users.deleted = true, []string{"sub-old"}

	rec := f.sendUser(t, http.MethodPost, usersPath, `{"local":"dave"}`, domainAdminSub)

	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), "Temp-first-1") {
		t.Errorf("POST = %d %s, want 201 with the new sign-in's password", rec.Code, rec.Body)
	}
	if !reflect.DeepEqual(f.logins.deleted, []string{"sub-old"}) || len(f.users.links) != 1 || f.users.links[0].Sub != "sub-new" {
		t.Errorf("deleted %q, links %+v; want the old sign-in deleted and a new one linked", f.logins.deleted, f.users.links)
	}
}

func TestCreateUser_FailsWhenTheOldSignInCannotBeDeleted(t *testing.T) {
	f := newFixture()
	f.logins.exists, f.users.deleted = true, []string{"sub-old"}
	f.logins.deleteErr = errors.New("cognito down")

	rec := f.sendUser(t, http.MethodPost, usersPath, `{"local":"dave"}`, domainAdminSub)

	if rec.Code != http.StatusBadGateway || errorCode(t, rec) != "invite_failed" || len(f.users.links) != 0 {
		t.Errorf("POST = %d %s, links %+v; want 502 invite_failed and no link", rec.Code, rec.Body, f.users.links)
	}
}

func TestDeleteUser_MapsStoreErrorsAndKeepsTheSignIn(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{store.ErrUserChanged, http.StatusConflict, "changed"},
		{store.ErrBusy, http.StatusConflict, "busy"},
		{store.ErrActorNotAllowed, http.StatusForbidden, "rights_changed"},
		{store.ErrNoSuchDomain, http.StatusNotFound, "not_found"},
		{store.ErrNoSuchUser, http.StatusNotFound, "mailbox_gone"},
		{store.MailboxInUseError{CatchAll: true}, http.StatusConflict, "mailbox_in_use"},
		{errors.New("throttled"), http.StatusServiceUnavailable, "unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			f := newFixture()
			f.users.deleteErr = tc.err

			rec := f.sendUser(t, http.MethodDelete, deletePath("alice"), "", domainAdminSub)

			if rec.Code != tc.status || errorCode(t, rec) != tc.code || len(f.logins.deleted) != 0 {
				t.Errorf("%d %s, sign-ins %q; want %d %s and the sign-in kept", rec.Code, rec.Body, f.logins.deleted, tc.status, tc.code)
			}
		})
	}
}

// A domain admin learns that another domain's alias points here, not which.
func TestDeleteUser_SaysWhatStillNeedsTheMailbox(t *testing.T) {
	used := store.MailboxInUseError{CatchAll: true, Aliases: []string{"team@example.com", "dmarc@example.org"}}
	many := store.MailboxInUseError{Aliases: []string{"a@example.com", "b@example.com", "c@example.com", "d@example.com", "e@example.com", "f@example.com", "g@example.com"}}
	cases := []struct {
		name string
		used store.MailboxInUseError
		sub  string
		want string
	}{
		{"to a super admin", used, superAdminSub, "the catch-all of example.com, team@example.com, dmarc@example.org"},
		{"to a domain admin", used, domainAdminSub, "the catch-all of example.com, team@example.com, an alias on another domain"},
		{"a long list", many, domainAdminSub, "a@example.com, b@example.com, c@example.com, d@example.com, e@example.com and 2 more"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.users.deleteErr = tc.used

			rec := f.sendUser(t, http.MethodDelete, deletePath("alice"), "", tc.sub)

			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"message":"`+tc.want+`"`) {
				t.Errorf("%d %s, want 409 with %q", rec.Code, rec.Body, tc.want)
			}
		})
	}
}
