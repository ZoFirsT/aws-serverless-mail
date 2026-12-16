package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// maxSearchTerms bounds the filter of one search.
	maxSearchTerms = 5
	// maxSearchTermRunes is longer than anything worth typing into a box.
	maxSearchTermRunes = 100
	// minSearchRunes keeps a lone letter from matching nearly everything.
	minSearchRunes = 2
)

// Searcher finds a user's messages by words (#23, ADR-009 phase 1).
type Searcher interface {
	SearchMessages(ctx context.Context, userID, folder string, terms []string, beforeUID int64, limit int32) (store.SearchPage, error)
}

// search answers the messages of a folder whose subject, addresses or text
// hold every word of q, newest first. meta.nextCursor goes on below; a page
// may be short, or empty, while older mail is still to be read.
func (s Server) search(w http.ResponseWriter, r *http.Request) {
	folder, okFolder := folderParam(r)
	cursor, okCursor := cursorParam(r.URL.Query().Get("cursor"))
	limit, okLimit := limitParam(r.URL.Query().Get("limit"))
	terms, okTerms := searchTerms(r.URL.Query().Get("q"))
	if !okFolder || !okCursor || !okLimit || !okTerms {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid folder, cursor, limit or search (2 to 100 characters, at most 5 words)")
		return
	}
	page, err := s.Search.SearchMessages(r.Context(), principalFrom(r.Context()).UserID, folder, terms, cursor, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	meta := map[string]any{"scanned": page.Scanned}
	if page.NextUID > 0 {
		meta["nextCursor"] = strconv.FormatInt(page.NextUID, 10)
	}
	writeJSON(w, http.StatusOK, envelope{Data: nonNil(page.Messages), Meta: meta})
}

// searchTerms splits q into its distinct lowercase words, as the search
// text is kept.
func searchTerms(q string) ([]string, bool) {
	// Checked before lowercasing, which would turn bad bytes into U+FFFD.
	if !utf8.ValidString(q) {
		return nil, false
	}
	q = strings.ToLower(strings.TrimSpace(q))
	if utf8.RuneCountInString(q) < minSearchRunes {
		return nil, false
	}
	var terms []string
	for _, word := range strings.Fields(q) {
		if utf8.RuneCountInString(word) > maxSearchTermRunes {
			return nil, false
		}
		if !slices.Contains(terms, word) {
			terms = append(terms, word)
		}
	}
	return terms, len(terms) <= maxSearchTerms
}
