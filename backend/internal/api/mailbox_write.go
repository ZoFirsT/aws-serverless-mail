package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// trashFolder is where a delete moves a message; a delete there is final.
const trashFolder = string(routing.FolderTrash)

// Changes changes the signed-in user's own messages (#21). The store builds
// every key from the user's ID, so another user's message is not found.
type Changes interface {
	SetFlags(ctx context.Context, userID, folder string, uid int64, c store.FlagChange) (store.Message, error)
	MoveMessage(ctx context.Context, userID, from string, uid int64, to string) (store.Message, error)
	ExpungeMessage(ctx context.Context, userID, folder string, uid int64) error
}

type flagsRequest struct {
	Seen    *bool `json:"seen"`
	Flagged *bool `json:"flagged"`
}

type moveRequest struct {
	Folder string `json:"folder"`
}

// registerChanges serves the routes of the mailbox function: its role may
// change mail, which the webmail function's may not.
func (s Server) registerChanges(mux *http.ServeMux) {
	mux.HandleFunc("PATCH /api/messages/{folder}/{uid}", s.setFlags)
	mux.HandleFunc("POST /api/messages/{folder}/{uid}/move", s.moveMessage)
	mux.HandleFunc("DELETE /api/messages/{folder}/{uid}", s.deleteMessage)
	mux.HandleFunc("POST /api/messages/{folder}/bulk", s.bulk)
	if s.ForwardingEdits != nil && s.Forwardings != nil && s.Codes.Outbox != nil {
		mux.HandleFunc("PUT /api/settings/forwarding", s.startForwarding)
		mux.HandleFunc("POST /api/settings/forwarding/verify", s.verifyForwarding)
		mux.HandleFunc("DELETE /api/settings/forwarding", s.stopForwarding)
	}
	if s.VacationEdits != nil {
		mux.HandleFunc("PUT /api/settings/vacation", s.setVacation)
	}
	if s.SignatureEdits != nil {
		mux.HandleFunc("PUT /api/settings/signature", s.setSignature)
	}
	if s.SenderNameEdits != nil {
		mux.HandleFunc("PUT /api/settings/sender-name", s.setSenderName)
	}
	if s.Notifications != nil {
		s.registerNotifications(mux)
	}
	if s.Drafts != nil {
		mux.HandleFunc("POST /api/drafts", s.saveDraft)
		mux.HandleFunc("DELETE /api/drafts/{uid}", s.discardDraft)
	}
}

func (s Server) setFlags(w http.ResponseWriter, r *http.Request) {
	folder, uid, ok := messageKey(w, r)
	if !ok {
		return
	}
	var req flagsRequest
	if !readBody(w, r, &req) {
		return
	}
	if req.Seen == nil && req.Flagged == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "set seen, flagged or both")
		return
	}
	m, err := s.Changes.SetFlags(r.Context(), principalFrom(r.Context()).UserID, folder, uid,
		store.FlagChange{Seen: req.Seen, Flagged: req.Flagged})
	s.answerChange(w, r, m, err)
}

func (s Server) moveMessage(w http.ResponseWriter, r *http.Request) {
	folder, uid, ok := messageKey(w, r)
	if !ok {
		return
	}
	var req moveRequest
	if !readBody(w, r, &req) {
		return
	}
	if !validFolderID(req.Folder) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid destination folder")
		return
	}
	m, err := s.Changes.MoveMessage(r.Context(), principalFrom(r.Context()).UserID, folder, uid, req.Folder)
	s.answerChange(w, r, m, err)
}

// deleteMessage moves a message to the trash; one already there is deleted
// for good (204). A draft in Drafts is deleted for good at once, with its
// objects (#18): a draft in the trash would keep its Bcc in S3.
func (s Server) deleteMessage(w http.ResponseWriter, r *http.Request) {
	folder, uid, ok := messageKey(w, r)
	if !ok {
		return
	}
	m, err := s.deleteOne(r.Context(), principalFrom(r.Context()).UserID, folder, uid)
	switch {
	case err != nil:
		s.failChange(w, r, err)
	case m == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusOK, envelope{Data: *m})
	}
}

// deleteOne deletes one message as DELETE does: the message in the trash,
// or nil when it is gone for good.
func (s Server) deleteOne(ctx context.Context, userID, folder string, uid int64) (*store.Message, error) {
	if folder == string(store.DraftsFolder) && s.Drafts != nil {
		if err := s.Drafts.Discard(ctx, userID, uid); !errors.Is(err, store.ErrNoSuchMessage) {
			return nil, err // discarded, or failed
		}
	}
	if folder != trashFolder {
		m, err := s.Changes.MoveMessage(ctx, userID, folder, uid, trashFolder)
		if err != nil {
			return nil, err
		}
		return &m, nil
	}
	return nil, s.Changes.ExpungeMessage(ctx, userID, folder, uid)
}

func (s Server) answerChange(w http.ResponseWriter, r *http.Request, m store.Message, err error) {
	if err != nil {
		s.failChange(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: m})
}

func (s Server) failChange(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNoSuchMessage):
		writeError(w, http.StatusNotFound, "not_found", "no such message")
	case errors.Is(err, store.ErrNoSuchFolder):
		writeError(w, http.StatusBadRequest, "bad_request", "no such folder")
	case errors.Is(err, store.ErrContention):
		writeError(w, http.StatusServiceUnavailable, "busy", "the mailbox is busy; try again")
	default:
		s.fail(w, r, err)
	}
}

// messageKey reads the folder and UID of the path, or answers 400.
func messageKey(w http.ResponseWriter, r *http.Request) (string, int64, bool) {
	folder, okFolder := folderParam(r)
	uid, err := strconv.ParseUint(r.PathValue("uid"), 10, 32)
	if !okFolder || err != nil || uid == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid folder or UID")
		return "", 0, false
	}
	return folder, int64(uid), true
}

func validFolderID(folder string) bool {
	return folder != "" && len(folder) <= maxFolderIDLength && !strings.ContainsAny(folder, "#/")
}
