package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/drafts"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// Drafts keeps the messages the signed-in user is writing (#18).
type Drafts interface {
	Save(ctx context.Context, userID string, m outbound.Message, replaces int64) (store.SavedDraft, error)
	Discard(ctx context.Context, userID string, uid int64) error
}

// draftRequest is a message being written; replaces is the UID of the
// draft it takes the place of, or zero for a new draft.
type draftRequest struct {
	sendRequest
	Replaces int64 `json:"replaces"`
}

type draftView struct {
	UID    int64 `json:"uid"`
	ModSeq int64 `json:"modseq"`
	// Attachments are the saved draft's files as its parts, which the next
	// save names in forward (#86), each with the ref it came from.
	Attachments []savedPart `json:"attachments"`
}

type savedPart struct {
	mailparse.Attachment
	From string `json:"from,omitempty"`
}

func savedParts(saved store.SavedDraft) []savedPart {
	parts := make([]savedPart, len(saved.Attachments))
	for i, a := range saved.Attachments {
		parts[i] = savedPart{Attachment: a}
		if len(saved.Sources) == len(saved.Attachments) {
			parts[i].From = saved.Sources[i]
		}
	}
	return parts
}

// saveDraft stores a draft in the Drafts folder and answers 201 with its UID,
// which the next save of the same draft names in replaces.
func (s Server) saveDraft(w http.ResponseWriter, r *http.Request) {
	var req draftRequest
	if !readBodyUpTo(w, r, &req, maxSendBodyBytes) {
		return
	}
	if req.Replaces < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid draft to replace")
		return
	}
	saved, err := s.Drafts.Save(r.Context(), principalFrom(r.Context()).UserID, req.message(), req.Replaces)
	if err != nil {
		s.failDraft(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, envelope{Data: draftView{UID: saved.UID, ModSeq: saved.ModSeq, Attachments: savedParts(saved)}})
}

// discardDraft deletes a draft for good (204), as once it has been sent.
func (s Server) discardDraft(w http.ResponseWriter, r *http.Request) {
	uid, err := strconv.ParseUint(r.PathValue("uid"), 10, 32)
	if err != nil || uid == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid UID")
		return
	}
	if err := s.Drafts.Discard(r.Context(), principalFrom(r.Context()).UserID, int64(uid)); err != nil {
		s.failDraft(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// failDraft maps a refusal to what the user can do about it. Validation
// errors name the field, never an address, so they are safe to show.
func (s Server) failDraft(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, outbound.ErrInvalidMessage):
		writeError(w, http.StatusBadRequest, "bad_request", strings.TrimPrefix(err.Error(), "outbound: "))
	case errors.Is(err, outbound.ErrFromNotAllowed):
		writeError(w, http.StatusForbidden, "forbidden", "you may not write as this address")
	case errors.Is(err, store.ErrNoSuchMessage), errors.Is(err, store.ErrNoSuchUser):
		writeError(w, http.StatusNotFound, "not_found", "no such draft")
	case errors.Is(err, store.ErrQuotaExceeded):
		writeError(w, http.StatusInsufficientStorage, "mailbox_full", "your mailbox is full; delete some mail to save drafts")
	case errors.Is(err, drafts.ErrReplaced):
		writeError(w, http.StatusConflict, "draft_replaced", "this draft was replaced in another window")
	case errors.Is(err, outbound.ErrAttachmentGone):
		writeError(w, http.StatusGone, "attachment_gone", "an attachment is no longer there; attach it again")
	default:
		s.failChange(w, r, err)
	}
}
