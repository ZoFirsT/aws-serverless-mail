package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type changeCall struct {
	op, user, folder string
	uid              int64
	to               string
	seen, flagged    string
}

func flagText(b *bool) string {
	if b == nil {
		return "-"
	}
	if *b {
		return "on"
	}
	return "off"
}

type fakeChanges struct {
	calls []changeCall
	err   error
	// failUID fails the change of one message, for partial failures.
	failUID map[int64]error
	// stall makes a change wait for its context to end, as a slow one would.
	stall map[int64]bool
	ctx   context.Context
}

func (f *fakeChanges) errFor(uid int64) error {
	if f.stall[uid] && f.ctx != nil {
		<-f.ctx.Done()
		return f.ctx.Err()
	}
	if err, ok := f.failUID[uid]; ok {
		return err
	}
	return f.err
}

func (f *fakeChanges) SetFlags(_ context.Context, user, folder string, uid int64, c store.FlagChange) (store.Message, error) {
	f.calls = append(f.calls, changeCall{op: "flags", user: user, folder: folder, uid: uid, seen: flagText(c.Seen), flagged: flagText(c.Flagged)})
	return store.Message{Folder: folder, UID: uid, Flags: []string{`\Seen`}}, f.errFor(uid)
}

func (f *fakeChanges) MoveMessage(ctx context.Context, user, from string, uid int64, to string) (store.Message, error) {
	f.ctx = ctx
	f.calls = append(f.calls, changeCall{op: "move", user: user, folder: from, uid: uid, to: to})
	return store.Message{Folder: to, UID: 9}, f.errFor(uid)
}

func (f *fakeChanges) ExpungeMessage(_ context.Context, user, folder string, uid int64) error {
	f.calls = append(f.calls, changeCall{op: "expunge", user: user, folder: folder, uid: uid})
	return f.errFor(uid)
}

func changesFixture() (*fixture, *fakeChanges, http.Handler) {
	f := newFixture()
	changes := &fakeChanges{}
	h := Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Changes: changes, Region: "ap-southeast-1",
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
	return f, changes, h
}

func change(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req = req.WithContext(WithClaims(req.Context(), accessClaims(userSub)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestChanges_SetFlagsOfTheUsersOwnMessage(t *testing.T) {
	_, changes, h := changesFixture()

	rec := change(t, h, http.MethodPatch, "/api/messages/inbox/7", `{"seen": true, "flagged": false}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	want := changeCall{op: "flags", user: "u-alice", folder: "inbox", uid: 7, seen: "on", flagged: "off"}
	if len(changes.calls) != 1 || changes.calls[0] != want {
		t.Errorf("calls = %+v, want %+v", changes.calls, want)
	}
	data, _ := decode(t, rec)["data"].(map[string]any)
	if data["uid"] != float64(7) {
		t.Errorf("data = %v", data)
	}
}

func TestChanges_MoveAndDelete(t *testing.T) {
	_, changes, h := changesFixture()

	moved := change(t, h, http.MethodPost, "/api/messages/inbox/7/move", `{"folder": "archive"}`)
	trashed := change(t, h, http.MethodDelete, "/api/messages/inbox/8", "")
	expunged := change(t, h, http.MethodDelete, "/api/messages/trash/3", "")

	if moved.Code != http.StatusOK || trashed.Code != http.StatusOK || expunged.Code != http.StatusNoContent {
		t.Fatalf("statuses = %d, %d, %d", moved.Code, trashed.Code, expunged.Code)
	}
	want := []changeCall{
		{op: "move", user: "u-alice", folder: "inbox", uid: 7, to: "archive"},
		{op: "move", user: "u-alice", folder: "inbox", uid: 8, to: "trash"},
		{op: "expunge", user: "u-alice", folder: "trash", uid: 3},
	}
	for i, w := range want {
		if changes.calls[i] != w {
			t.Errorf("call %d = %+v, want %+v", i, changes.calls[i], w)
		}
	}
}

func TestChanges_AnswerEachRefusal(t *testing.T) {
	cases := []struct {
		err      error
		wantCode int
		wantErr  string
	}{
		{store.ErrNoSuchMessage, http.StatusNotFound, "not_found"},
		{store.ErrNoSuchFolder, http.StatusBadRequest, "bad_request"},
		{fmt.Errorf("%w: mailbox of u-alice", store.ErrContention), http.StatusServiceUnavailable, "busy"},
		{errors.New("table down"), http.StatusServiceUnavailable, "unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.wantErr+"/"+tc.err.Error(), func(t *testing.T) {
			_, changes, h := changesFixture()
			changes.err = tc.err

			rec := change(t, h, http.MethodPost, "/api/messages/inbox/7/move", `{"folder": "archive"}`)
			expunge := change(t, h, http.MethodDelete, "/api/messages/trash/7", "")

			if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantErr || expunge.Code != tc.wantCode {
				t.Errorf("status = %d %q (expunge %d), want %d %q", rec.Code, errorCode(t, rec), expunge.Code, tc.wantCode, tc.wantErr)
			}
		})
	}
}

func TestChanges_RefuseBadRequestsBeforeTheStore(t *testing.T) {
	_, changes, h := changesFixture()

	for name, req := range map[string][3]string{
		"no change":          {http.MethodPatch, "/api/messages/inbox/7", `{}`},
		"unknown flag":       {http.MethodPatch, "/api/messages/inbox/7", `{"deleted": true}`},
		"bad uid":            {http.MethodPatch, "/api/messages/inbox/0", `{"seen": true}`},
		"folder with a hash": {http.MethodPost, "/api/messages/inbox/7/move", `{"folder": "a#b"}`},
		"no destination":     {http.MethodPost, "/api/messages/inbox/7/move", `{}`},
		"bad folder in path": {http.MethodDelete, "/api/messages/a%23b/7", ""},
	} {
		if rec := change(t, h, req[0], req[1], req[2]); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}
	if len(changes.calls) != 0 {
		t.Errorf("bad requests reached the store: %+v", changes.calls)
	}
}

func TestChanges_OnlyTheMailboxFunctionServesThem(t *testing.T) {
	f, _, h := changesFixture()

	if rec := f.doWith(t, httptest.NewRequest(http.MethodDelete, "/api/messages/inbox/1", nil), accessClaims(userSub)); rec.Code != http.StatusNotFound {
		t.Errorf("webmail function: DELETE = %d, want 404", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/folders", nil).WithContext(WithClaims(context.Background(), accessClaims(userSub)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("mailbox function: GET /api/folders = %d, want 404", rec.Code)
	}
}
