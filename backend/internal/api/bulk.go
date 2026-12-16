package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// maxBulkMessages bounds one bulk request: each change is its own
	// transaction on the user's modseq, run one after another (#75).
	maxBulkMessages = 50
	// bulkDeadlineMargin leaves the function time to answer: what is left
	// undone when it runs out is reported so, and the client asks again.
	bulkDeadlineMargin = 1500 * time.Millisecond
	// bulkBusyLimit stops a request whose mailbox stays busy: each busy change
	// has already used all its retries, so the rest would too.
	bulkBusyLimit = 2
)

type bulkRequest struct {
	UIDs    []int64 `json:"uids"`
	Action  string  `json:"action"`
	Seen    *bool   `json:"seen"`
	Flagged *bool   `json:"flagged"`
	To      string  `json:"to"`
}

type bulkDone struct {
	UID     int64          `json:"uid"`
	Message *store.Message `json:"message,omitempty"`
}

type bulkFailed struct {
	UID   int64  `json:"uid"`
	Error string `json:"error"`
}

type bulkResult struct {
	Done   []bulkDone   `json:"done"`
	Failed []bulkFailed `json:"failed"`
}

// bulk marks, moves or deletes up to 50 messages of one folder, each as its
// single-message route would, and says which were done and which failed.
func (s Server) bulk(w http.ResponseWriter, r *http.Request) {
	folder, ok := folderParam(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid folder")
		return
	}
	var req bulkRequest
	if !readBody(w, r, &req) {
		return
	}
	uids, ok := req.validate()
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request",
			"give 1 to 50 UIDs and an action: flags (seen, flagged), move (to) or delete")
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: s.runBulk(r, folder, uids, req)})
}

// runBulk changes the messages in turn. Each change must finish before the
// margin, so the answer is always written; one cut short may or may not have
// happened (unknown), and the ones not started are not_done.
func (s Server) runBulk(r *http.Request, folder string, uids []int64, req bulkRequest) bulkResult {
	ctx := r.Context()
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline.Add(-bulkDeadlineMargin))
		defer cancel()
	}
	userID := principalFrom(r.Context()).UserID
	result := bulkResult{Done: []bulkDone{}, Failed: []bulkFailed{}}
	busy := 0
	for _, uid := range uids {
		if ctx.Err() != nil || busy >= bulkBusyLimit {
			result.Failed = append(result.Failed, bulkFailed{UID: uid, Error: "not_done"})
			continue
		}
		m, err := s.bulkOne(ctx, userID, folder, uid, req)
		if err != nil {
			code := s.bulkError(r, folder, uid, err)
			if code == "busy" {
				busy++
			}
			result.Failed = append(result.Failed, bulkFailed{UID: uid, Error: code})
			continue
		}
		busy = 0
		result.Done = append(result.Done, bulkDone{UID: uid, Message: m})
	}
	return result
}

// validate returns the distinct UIDs in their order, if the request can run.
func (req bulkRequest) validate() ([]int64, bool) {
	switch req.Action {
	case "flags":
		if req.Seen == nil && req.Flagged == nil {
			return nil, false
		}
	case "move":
		if !validFolderID(req.To) {
			return nil, false
		}
	case "delete":
	default:
		return nil, false
	}
	seen := map[int64]bool{}
	uids := make([]int64, 0, len(req.UIDs))
	for _, uid := range req.UIDs {
		if uid <= 0 || uid > math.MaxUint32 {
			return nil, false
		}
		if !seen[uid] {
			seen[uid] = true
			uids = append(uids, uid)
		}
	}
	return uids, len(uids) > 0 && len(uids) <= maxBulkMessages
}

func (s Server) bulkOne(ctx context.Context, userID, folder string, uid int64, req bulkRequest) (*store.Message, error) {
	switch req.Action {
	case "flags":
		m, err := s.Changes.SetFlags(ctx, userID, folder, uid, store.FlagChange{Seen: req.Seen, Flagged: req.Flagged})
		return &m, err
	case "move":
		m, err := s.Changes.MoveMessage(ctx, userID, folder, uid, req.To)
		return &m, err
	default:
		return s.deleteOne(ctx, userID, folder, uid)
	}
}

// bulkError is the code of one message's failure; an unexpected one is
// logged (IDs only) and answered without its details.
func (s Server) bulkError(r *http.Request, folder string, uid int64, err error) string {
	switch {
	case errors.Is(err, store.ErrNoSuchMessage):
		return "not_found"
	case errors.Is(err, store.ErrNoSuchFolder):
		return "no_such_folder"
	case errors.Is(err, store.ErrContention):
		return "busy"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "unknown" // cut short: it may have been written
	default:
		s.Log.ErrorContext(r.Context(), "bulk change failed", "requestId", RequestIDFrom(r.Context()),
			"folder", folder, "uid", uid, "error", err)
		return "error"
	}
}
