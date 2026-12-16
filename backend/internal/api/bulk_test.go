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

func bulkOutcome(t *testing.T, body map[string]any) (done []map[string]any, failed []map[string]any) {
	t.Helper()
	data, _ := body["data"].(map[string]any)
	for _, d := range data["done"].([]any) {
		done = append(done, d.(map[string]any))
	}
	for _, f := range data["failed"].([]any) {
		failed = append(failed, f.(map[string]any))
	}
	return done, failed
}

func TestBulk_MarksSeveralMessagesAndReportsEachOne(t *testing.T) {
	_, changes, h := changesFixture()
	changes.failUID = map[int64]error{8: store.ErrNoSuchMessage}

	rec := change(t, h, http.MethodPost, "/api/messages/inbox/bulk", `{"uids": [7, 8, 9, 7], "action": "flags", "seen": true}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if len(changes.calls) != 3 || changes.calls[0].seen != "on" || changes.calls[2].uid != 9 {
		t.Errorf("calls = %+v; want 7, 8 and 9 once each", changes.calls)
	}
	for _, c := range changes.calls {
		if c.user != "u-alice" {
			t.Errorf("changed %+v for someone else", c)
		}
	}
	done, failed := bulkOutcome(t, decode(t, rec))
	if len(done) != 2 || done[0]["uid"] != float64(7) || done[0]["message"] == nil {
		t.Errorf("done = %v", done)
	}
	if len(failed) != 1 || failed[0]["uid"] != float64(8) || failed[0]["error"] != "not_found" {
		t.Errorf("failed = %v", failed)
	}
}

func TestBulk_MovesAndDeletes(t *testing.T) {
	_, changes, h := changesFixture()

	moved := change(t, h, http.MethodPost, "/api/messages/inbox/bulk", `{"uids": [1, 2], "action": "move", "to": "archive"}`)
	trashed := change(t, h, http.MethodPost, "/api/messages/inbox/bulk", `{"uids": [3], "action": "delete"}`)
	expunged := change(t, h, http.MethodPost, "/api/messages/trash/bulk", `{"uids": [4], "action": "delete"}`)

	if moved.Code != http.StatusOK || trashed.Code != http.StatusOK || expunged.Code != http.StatusOK {
		t.Fatalf("statuses = %d, %d, %d", moved.Code, trashed.Code, expunged.Code)
	}
	want := []changeCall{
		{op: "move", user: "u-alice", folder: "inbox", uid: 1, to: "archive"},
		{op: "move", user: "u-alice", folder: "inbox", uid: 2, to: "archive"},
		{op: "move", user: "u-alice", folder: "inbox", uid: 3, to: "trash"},
		{op: "expunge", user: "u-alice", folder: "trash", uid: 4},
	}
	if fmt.Sprint(changes.calls) != fmt.Sprint(want) {
		t.Errorf("calls = %+v, want %+v", changes.calls, want)
	}
	done, _ := bulkOutcome(t, decode(t, expunged))
	if len(done) != 1 || done[0]["message"] != nil {
		t.Errorf("expunged done = %v; want the UID without a message", done)
	}
}

func TestBulk_RefusesRequestsItCannotRun(t *testing.T) {
	_, changes, h := changesFixture()
	tooMany := make([]string, maxBulkMessages+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprint(i + 1)
	}
	for _, body := range []string{
		`{"uids": [], "action": "delete"}`,
		`{"uids": [` + strings.Join(tooMany, ",") + `], "action": "delete"}`,
		`{"uids": [0], "action": "delete"}`,
		`{"uids": [1], "action": "explode"}`,
		`{"uids": [1], "action": "flags"}`,
		`{"uids": [1], "action": "move"}`,
		`{"uids": [1], "action": "move", "to": "bad#folder"}`,
		`{"uids": [4294967296], "action": "delete"}`,
	} {
		if rec := change(t, h, http.MethodPost, "/api/messages/inbox/bulk", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, rec.Code)
		}
	}
	if rec := change(t, h, http.MethodPost, "/api/messages/in%23box/bulk", `{"uids": [1], "action": "delete"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("bad folder: status %d, want 400", rec.Code)
	}
	if len(changes.calls) != 0 {
		t.Errorf("calls = %+v, want none", changes.calls)
	}
}

func TestBulk_ReportsAnUnexpectedFailureWithoutItsDetails(t *testing.T) {
	f, changes, h := changesFixture()
	changes.failUID = map[int64]error{2: errors.New("table on fire"), 3: store.ErrContention}

	rec := change(t, h, http.MethodPost, "/api/messages/inbox/bulk", `{"uids": [1, 2, 3], "action": "delete"}`)

	_, failed := bulkOutcome(t, decode(t, rec))
	if rec.Code != http.StatusOK || len(failed) != 2 || failed[0]["error"] != "error" || failed[1]["error"] != "busy" {
		t.Errorf("status %d, failed %v", rec.Code, failed)
	}
	if strings.Contains(rec.Body.String(), "fire") || !strings.Contains(f.logs.String(), "table on fire") {
		t.Errorf("the detail must be logged, not answered: body %s", rec.Body)
	}
}

func TestBulk_StopsBeforeTheFunctionRunsOutOfTime(t *testing.T) {
	_, changes, h := changesFixture()
	req := httptest.NewRequest(http.MethodPost, "/api/messages/inbox/bulk", strings.NewReader(`{"uids": [1, 2], "action": "delete"}`))
	req.Header.Set("Content-Type", "application/json")
	ctx, cancel := context.WithDeadline(WithClaims(req.Context(), accessClaims(userSub)), time.Now().Add(time.Second))
	defer cancel()
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req.WithContext(ctx))

	done, failed := bulkOutcome(t, decode(t, rec))
	if rec.Code != http.StatusOK || len(done) != 0 || len(failed) != 2 || failed[0]["error"] != "not_done" || len(changes.calls) != 0 {
		t.Errorf("status %d, done %v, failed %v, calls %v; want both left undone", rec.Code, done, failed, changes.calls)
	}
}

func TestBulk_GivesUpOnABusyMailboxAndLeavesTheRestUndone(t *testing.T) {
	_, changes, h := changesFixture()
	changes.failUID = map[int64]error{1: store.ErrContention, 2: store.ErrContention}

	rec := change(t, h, http.MethodPost, "/api/messages/inbox/bulk", `{"uids": [1, 2, 3, 4], "action": "delete"}`)

	_, failed := bulkOutcome(t, decode(t, rec))
	codes := []string{}
	for _, f := range failed {
		codes = append(codes, f["error"].(string))
	}
	if len(changes.calls) != 2 || fmt.Sprint(codes) != "[busy busy not_done not_done]" {
		t.Errorf("calls %d, codes %v; want two tries, then the rest not done", len(changes.calls), codes)
	}
}

func TestBulk_AnswersEvenWhenAChangeRunsIntoTheDeadline(t *testing.T) {
	f, changes, h := changesFixture()
	changes.stall = map[int64]bool{2: true}
	req := httptest.NewRequest(http.MethodPost, "/api/messages/inbox/bulk", strings.NewReader(`{"uids": [1, 2, 3], "action": "move", "to": "archive"}`))
	req.Header.Set("Content-Type", "application/json")
	ctx, cancel := context.WithDeadline(WithClaims(req.Context(), accessClaims(userSub)), time.Now().Add(bulkDeadlineMargin+100*time.Millisecond))
	defer cancel()
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req.WithContext(ctx))

	done, failed := bulkOutcome(t, decode(t, rec))
	if rec.Code != http.StatusOK || len(done) != 1 || len(failed) != 2 || failed[0]["error"] != "unknown" || failed[1]["error"] != "not_done" {
		t.Errorf("status %d, done %v, failed %v; want 1 done, 2 unknown, 3 not done", rec.Code, done, failed)
	}
	if strings.Contains(f.logs.String(), "bulk change failed") {
		t.Errorf("a change cut short is not an error to log: %s", f.logs)
	}
}

func TestBulk_DiscardsDraftsAndTrashesTheRest(t *testing.T) {
	f := newFixture()
	drafts := &fakeDrafts{}
	changes := &fakeChanges{}
	h := Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Changes: changes, Drafts: drafts,
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()

	rec := change(t, h, http.MethodPost, "/api/messages/drafts/bulk", `{"uids": [5], "action": "delete"}`)

	done, _ := bulkOutcome(t, decode(t, rec))
	if rec.Code != http.StatusOK || drafts.uid != 5 || len(changes.calls) != 0 || len(done) != 1 || done[0]["message"] != nil {
		t.Errorf("status %d, discarded %d, calls %+v, done %v; want draft 5 gone for good", rec.Code, drafts.uid, changes.calls, done)
	}
}

func TestBulk_AcceptsFiftyDistinctUIDsAndTheLargestUID(t *testing.T) {
	_, changes, h := changesFixture()
	uids := make([]string, 0, maxBulkMessages+1)
	for i := 1; i <= maxBulkMessages; i++ {
		uids = append(uids, fmt.Sprint(i))
	}
	uids = append(uids, "1") // a repeat does not count

	rec := change(t, h, http.MethodPost, "/api/messages/inbox/bulk", `{"uids": [`+strings.Join(uids, ",")+`], "action": "flags", "flagged": true}`)
	big := change(t, h, http.MethodPost, "/api/messages/inbox/bulk", `{"uids": [4294967295], "action": "flags", "seen": false}`)

	if rec.Code != http.StatusOK || big.Code != http.StatusOK || len(changes.calls) != maxBulkMessages+1 {
		t.Errorf("statuses %d, %d; calls %d", rec.Code, big.Code, len(changes.calls))
	}
	if last := changes.calls[len(changes.calls)-1]; last.seen != "off" || last.flagged != "-" {
		t.Errorf("last call = %+v", last)
	}
}
