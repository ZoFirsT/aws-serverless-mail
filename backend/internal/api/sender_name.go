package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
)

// SenderNameWriter saves the name shown with the user's address on mail they
// send. The mailbox function has it, as it does SignatureWriter; the webmail
// function reads the name with the user's identities (SendAsDirectory).
type SenderNameWriter interface {
	PutSenderName(ctx context.Context, userID, name string) error
}

// senderName is both the request and the answer.
type senderName struct {
	Name string `json:"name"`
}

// setSenderName saves the name with single spaces and none around it; an
// empty one clears it.
func (s Server) setSenderName(w http.ResponseWriter, r *http.Request) {
	var req senderName
	if !readBody(w, r, &req) {
		return
	}
	name := strings.Join(strings.Fields(req.Name), " ")
	if outbound.CheckName(name) != nil || strings.ContainsFunc(name, hiddenRune) {
		writeError(w, http.StatusBadRequest, "bad_request", "a sender name is at most 64 characters, with no hidden characters or \"=?\"")
		return
	}
	if err := s.SenderNameEdits.PutSenderName(r.Context(), principalFrom(r.Context()).UserID, name); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: senderName{Name: name}})
}
