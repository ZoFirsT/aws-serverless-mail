package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// ChangeFeed reads what changed in a user's mailbox after a modseq (#75).
type ChangeFeed interface {
	Changes(ctx context.Context, userID string, since int64, cursor string, limit int32) (store.ChangePage, error)
	CurrentModSeq(ctx context.Context, userID string) (int64, error)
}

// changes answers the messages that changed after since, as they are now,
// and the ones that left a folder. meta.nextCursor continues the same read;
// once there is none, meta.modseq is the since of the next call. Without
// since, it answers only the current modseq, to start from.
func (s Server) changes(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if !query.Has("since") && !query.Has("cursor") {
		s.currentModSeq(w, r)
		return
	}
	since, err := strconv.ParseInt(query.Get("since"), 10, 64)
	limit, okLimit := limitParam(query.Get("limit"))
	if err != nil || since < 0 || !okLimit {
		writeError(w, http.StatusBadRequest, "bad_request", "since (a modseq, with any cursor) or limit is invalid")
		return
	}
	page, err := s.Feed.Changes(r.Context(), principalFrom(r.Context()).UserID, since, query.Get("cursor"), limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	meta := map[string]any{"modseq": page.ModSeq}
	if page.Cursor != "" {
		meta["nextCursor"] = page.Cursor
	}
	data := map[string]any{"messages": nonNil(page.Messages), "removed": nonNil(page.Removed)}
	writeJSON(w, http.StatusOK, envelope{Data: data, Meta: meta})
}

func (s Server) currentModSeq(w http.ResponseWriter, r *http.Request) {
	modseq, err := s.Feed.CurrentModSeq(r.Context(), principalFrom(r.Context()).UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data := map[string]any{"messages": []store.Message{}, "removed": []store.Removed{}}
	writeJSON(w, http.StatusOK, envelope{Data: data, Meta: map[string]any{"modseq": modseq}})
}
