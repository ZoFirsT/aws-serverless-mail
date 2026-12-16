package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeChangeFeed struct {
	user, cursor string
	since        int64
	limit        int32
	page         store.ChangePage
	current      int64
	err          error
}

func (f *fakeChangeFeed) CurrentModSeq(_ context.Context, userID string) (int64, error) {
	f.user = userID
	return f.current, f.err
}

func (f *fakeChangeFeed) Changes(_ context.Context, userID string, since int64, cursor string, limit int32) (store.ChangePage, error) {
	f.user, f.since, f.cursor, f.limit = userID, since, cursor, limit
	return f.page, f.err
}

func changeFeedFixture() (*fakeChangeFeed, http.Handler) {
	f := newFixture()
	changes := &fakeChangeFeed{page: store.ChangePage{
		Messages: []store.Message{{Folder: "inbox", UID: 7, Subject: "Hello", Flags: []string{}, ModSeq: 41}},
		Removed:  []store.Removed{{Folder: "inbox", UID: 3, ModSeq: 42}},
		ModSeq:   42,
		Cursor:   "next-page",
	}}
	h := Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Mailbox: f.mailbox, Blobs: f.blobs, Feed: changes,
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
	return changes, h
}

func TestChangeFeed_AnswersTheUsersChangesWithTheNextModseqAndCursor(t *testing.T) {
	changes, h := changeFeedFixture()

	rec := getPart(t, h, "/api/changes?since=40&cursor=abc&limit=20", "sub-alice")

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if changes.user != "u-alice" || changes.since != 40 || changes.cursor != "abc" || changes.limit != 20 {
		t.Errorf("asked %+v", changes)
	}
	body := decode(t, rec)
	data, _ := body["data"].(map[string]any)
	messages, _ := data["messages"].([]any)
	removed, _ := data["removed"].([]any)
	meta, _ := body["meta"].(map[string]any)
	if len(messages) != 1 || len(removed) != 1 || meta["modseq"] != float64(42) || meta["nextCursor"] != "next-page" {
		t.Errorf("body = %v", body)
	}
	if gone, _ := removed[0].(map[string]any); gone["folder"] != "inbox" || gone["uid"] != float64(3) {
		t.Errorf("removed = %v", removed)
	}
}

func TestChangeFeed_EmptyListsAndNoCursorWhenUpToDate(t *testing.T) {
	changes, h := changeFeedFixture()
	changes.page = store.ChangePage{ModSeq: 42}

	rec := getPart(t, h, "/api/changes?since=42", "sub-alice")

	body := decode(t, rec)
	data, _ := body["data"].(map[string]any)
	meta, _ := body["meta"].(map[string]any)
	if rec.Code != http.StatusOK || data["messages"] == nil || data["removed"] == nil || meta["nextCursor"] != nil || changes.limit != defaultPageSize {
		t.Errorf("status %d, body %v, limit %d", rec.Code, body, changes.limit)
	}
}

func TestChangeFeed_RefusesBadInput(t *testing.T) {
	changes, h := changeFeedFixture()
	for _, query := range []string{"since=", "since=-1", "since=x", "since=1&limit=0", "cursor=abc"} {
		if rec := getPart(t, h, "/api/changes?"+query, "sub-alice"); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", query, rec.Code)
		}
	}
	if changes.user != "" {
		t.Errorf("asked %+v, want nothing", changes)
	}
}

func TestChangeFeed_SaysABadCursorIsBadAndAFailureIsAFailure(t *testing.T) {
	changes, h := changeFeedFixture()
	changes.err = fmt.Errorf("wrapped: %w", store.ErrInvalidCursor)
	if rec := getPart(t, h, "/api/changes?since=1&cursor=zzz", "sub-alice"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad cursor: status %d, want 400", rec.Code)
	}
	changes.err = errors.New("table down")
	if rec := getPart(t, h, "/api/changes?since=1", "sub-alice"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("failure: status %d, want 503", rec.Code)
	}
}

func TestChangeFeed_WithoutSinceGivesTheCurrentModseqToStartFrom(t *testing.T) {
	changes, h := changeFeedFixture()
	changes.current = 77

	rec := getPart(t, h, "/api/changes", "sub-alice")

	body := decode(t, rec)
	data, _ := body["data"].(map[string]any)
	meta, _ := body["meta"].(map[string]any)
	messages, _ := data["messages"].([]any)
	if rec.Code != http.StatusOK || changes.user != "u-alice" || meta["modseq"] != float64(77) || messages == nil || len(messages) != 0 {
		t.Errorf("status %d, body %v", rec.Code, body)
	}
	if changes.limit != 0 {
		t.Errorf("read changes too: %+v", changes)
	}
}

func TestChangeFeed_CapsTheLimitAndTakesTheUserOnlyFromTheToken(t *testing.T) {
	changes, h := changeFeedFixture()

	rec := getPart(t, h, "/api/changes?since=1&limit=100000&user=u-bob", "sub-alice")

	if rec.Code != http.StatusOK || changes.user != "u-alice" || changes.limit != maxPageSize {
		t.Errorf("status %d, asked %+v; want alice and the page cap", rec.Code, changes)
	}
}
