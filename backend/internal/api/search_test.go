package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeSearch struct {
	user, folder string
	terms        []string
	before       int64
	limit        int32
	page         store.SearchPage
	err          error
}

func (f *fakeSearch) SearchMessages(_ context.Context, userID, folder string, terms []string, beforeUID int64, limit int32) (store.SearchPage, error) {
	f.user, f.folder, f.terms, f.before, f.limit = userID, folder, terms, beforeUID, limit
	return f.page, f.err
}

func searchFixture() (*fakeSearch, http.Handler) {
	f := newFixture()
	search := &fakeSearch{page: store.SearchPage{
		Messages: []store.Message{{Folder: "inbox", UID: 7, Subject: "Quarterly report", Flags: []string{}}},
		NextUID:  5, Scanned: 200,
	}}
	h := Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Mailbox: f.mailbox, Blobs: f.blobs, Search: search,
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
	return search, h
}

func TestSearch_FindsTheUsersMessagesByEveryWord(t *testing.T) {
	search, h := searchFixture()

	rec := getPart(t, h, "/api/folders/inbox/search?q="+url.QueryEscape("  Report  รายงาน report ")+"&cursor=9&limit=20", "sub-alice")

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if search.user != "u-alice" || search.folder != "inbox" || !slices.Equal(search.terms, []string{"report", "รายงาน"}) ||
		search.before != 9 || search.limit != 20 {
		t.Errorf("searched %+v", search)
	}
	body := decode(t, rec)
	data, _ := body["data"].([]any)
	meta, _ := body["meta"].(map[string]any)
	if len(data) != 1 || meta["nextCursor"] != "5" || meta["scanned"] != float64(200) {
		t.Errorf("body = %v", body)
	}
}

func TestSearch_RefusesQueriesItCannotRun(t *testing.T) {
	search, h := searchFixture()
	for _, q := range []string{"", "   ", "a", strings.Repeat("x", 101), "a b c d e f g", "\xff\xfe"} {
		rec := getPart(t, h, "/api/folders/inbox/search?q="+url.QueryEscape(q), "sub-alice")

		if rec.Code != http.StatusBadRequest {
			t.Errorf("q=%q: status %d, want 400", q, rec.Code)
		}
	}
	for _, path := range []string{"/api/folders/in%23box/search?q=hi", "/api/folders/inbox/search?q=hi&cursor=x"} {
		if rec := getPart(t, h, path, "sub-alice"); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", path, rec.Code)
		}
	}
	if search.user != "" {
		t.Errorf("searched %+v, want nothing", search)
	}
}

func TestSearch_SaysWhenItFails(t *testing.T) {
	search, h := searchFixture()
	search.err = errors.New("table down")

	if rec := getPart(t, h, "/api/folders/inbox/search?q=hi", "sub-alice"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", rec.Code)
	}
}

func TestSearch_CountsALongThaiWordInCharacters(t *testing.T) {
	search, h := searchFixture()
	thai := strings.Repeat("ก", 100) // 300 bytes, 100 characters

	if rec := getPart(t, h, "/api/folders/inbox/search?q="+url.QueryEscape(thai), "sub-alice"); rec.Code != http.StatusOK || len(search.terms) != 1 {
		t.Errorf("status %d, terms %d; want a 100-character Thai word searched", rec.Code, len(search.terms))
	}
}
