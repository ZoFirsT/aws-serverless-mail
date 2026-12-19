package api

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// idempotencyKeyHeader carries a key the web app makes once per message,
// so a retried send queues it once (#18).
const idempotencyKeyHeader = "Idempotency-Key"

// retryInProgressSeconds is when a send still in progress is worth asking
// about again.
const retryInProgressSeconds = "5"

// maxSendBodyBytes allows outbound.MaxBodyBytes of text and HTML with room
// for JSON escaping and the headers.
const maxSendBodyBytes = 3 << 20

// Sends queues a message for sending (#19).
type Sends interface {
	Submit(ctx context.Context, author outbound.Author, m outbound.Message) (outbound.Receipt, error)
}

type addressJSON struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

type sendRequest struct {
	From        addressJSON      `json:"from"`
	To          []addressJSON    `json:"to"`
	Cc          []addressJSON    `json:"cc"`
	Bcc         []addressJSON    `json:"bcc"`
	Subject     string           `json:"subject"`
	Text        string           `json:"text"`
	HTML        string           `json:"html"`
	InReplyTo   string           `json:"inReplyTo"`
	References  []string         `json:"references"`
	Attachments []attachmentJSON `json:"attachments"`
	Forward     *forwardJSON     `json:"forward"`
}

// attachmentJSON names a file the user uploaded (POST /api/uploads).
type attachmentJSON struct {
	UploadID    string `json:"uploadId"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
}

// forwardJSON names the attachments of a message being forwarded.
type forwardJSON struct {
	Folder string   `json:"folder"`
	UID    int64    `json:"uid"`
	Parts  []string `json:"parts"`
}

type sendView struct {
	ID        string `json:"id"`
	MessageID string `json:"messageId"`
}

// registerSend serves the one route of the send function: its role may put
// messages in the outbox, which no other function may.
func (s Server) registerSend(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/send", s.send)
	if s.Uploads != nil {
		mux.HandleFunc("POST /api/uploads", s.startUpload)
	}
}

// send queues a message from the signed-in user and answers 202: the
// sender delivers it, and keeps the copy in Sent, shortly after.
func (s Server) send(w http.ResponseWriter, r *http.Request) {
	var req sendRequest
	if !readBodyUpTo(w, r, &req, maxSendBodyBytes) {
		return
	}
	p := principalFrom(r.Context())
	author := outbound.Author{UserID: p.UserID, IdempotencyKey: r.Header.Get(idempotencyKeyHeader)}
	receipt, err := s.Sends.Submit(r.Context(), author, req.message())
	if err != nil {
		s.failSend(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, envelope{Data: sendView{ID: receipt.ID, MessageID: receipt.MessageID}})
}

func (req sendRequest) message() outbound.Message {
	m := outbound.Message{
		From: mail.Address(req.From), To: addresses(req.To), Cc: addresses(req.Cc), Bcc: addresses(req.Bcc),
		Subject: req.Subject, Text: req.Text, HTML: req.HTML, InReplyTo: req.InReplyTo, References: req.References,
	}
	for _, a := range req.Attachments {
		m.Attachments = append(m.Attachments, outbound.Attachment{
			Filename: a.Filename, ContentType: a.ContentType, Ref: outbound.UploadRefPrefix + a.UploadID,
		})
	}
	if req.Forward != nil {
		m.Forward = &outbound.Forward{Folder: req.Forward.Folder, UID: req.Forward.UID, Parts: req.Forward.Parts}
	}
	return m
}

func addresses(list []addressJSON) []mail.Address {
	out := make([]mail.Address, len(list))
	for i, a := range list {
		out[i] = mail.Address{Name: a.Name, Address: outbound.ASCIIEmail(a.Address)}
	}
	return out
}

// failInvalidMessage says which part of a message is wrong. These errors name
// the field, never an address, so they are safe to show.
func failInvalidMessage(w http.ResponseWriter, err error) {
	writeError(w, http.StatusBadRequest, "invalid_message", invalidDetail(err))
}

// invalidDetail is an outbound.ErrInvalidMessage without its prefix: which
// part is wrong, and how.
func invalidDetail(err error) string {
	return strings.TrimPrefix(err.Error(), outbound.ErrInvalidMessage.Error()+": ")
}

// failSend maps a refusal to what the user can do about it. Validation
// errors name the field, never an address, so they are safe to show.
func (s Server) failSend(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, outbound.ErrInvalidMessage):
		failInvalidMessage(w, err)
	case errors.Is(err, outbound.ErrFromNotAllowed):
		writeError(w, http.StatusForbidden, "sender_not_allowed", "you may not send as this address")
	case errors.Is(err, outbound.ErrAttachmentGone):
		writeError(w, http.StatusGone, "attachment_gone", "an attachment is no longer there; attach it again")
	case errors.Is(err, outbound.ErrSendingPaused):
		writeError(w, http.StatusConflict, "sending_paused",
			"sending is paused for your domain because too much of its mail bounced or was reported as spam; ask your administrator")
	case errors.Is(err, outbound.ErrDomainNotActive):
		writeError(w, http.StatusConflict, "domain_inactive", "the sending domain is not active")
	case errors.Is(err, store.ErrSendInProgress):
		w.Header().Set("Retry-After", retryInProgressSeconds)
		writeError(w, http.StatusConflict, "in_progress", "this message is still being sent; wait a moment and check Sent")
	case errors.Is(err, store.ErrKeyReused):
		writeError(w, http.StatusUnprocessableEntity, "key_reused", "this send key belongs to another message; send it as a new message")
	case errors.Is(err, store.ErrSendLimit):
		writeError(w, http.StatusTooManyRequests, "send_limit", "the daily sending limit is reached; try again tomorrow")
	default:
		s.Log.ErrorContext(r.Context(), "send failed", "requestId", RequestIDFrom(r.Context()),
			"userId", principalFrom(r.Context()).UserID, "error", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "the message could not be queued; try again")
	}
}
