package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// maxBodyBytes caps a request body; admin requests are small.
const maxBodyBytes = 16 << 10

// errBodyTooLarge and errNotJSON tell decodeBody's callers which status to send.
var (
	errBodyTooLarge = errors.New("api: body too large")
	errNotJSON      = errors.New("api: body is not JSON")
)

// auditView is one audit entry. A change a platform administrator (a super
// admin of another domain, or mailctl) made is shown to a domain admin as
// byPlatform, without who it was.
type auditView struct {
	At         string   `json:"at"`
	ActorID    string   `json:"actorId,omitempty"`
	ActorEmail string   `json:"actorEmail,omitempty"`
	ByPlatform bool     `json:"byPlatform,omitempty"`
	Action     string   `json:"action"`
	Target     string   `json:"target"`
	Detail     []string `json:"detail,omitempty"`
}

type aliasRequest struct {
	Targets []string `json:"targets"`
}

// putAlias creates an alias or replaces its targets. A domain admin may only
// forward to its own domain; a super admin may forward anywhere.
func (s Server) putAlias(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	email, ok := localAddress(r, info)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid alias name")
		return
	}
	var req aliasRequest
	if !readBody(w, r, &req) {
		return
	}
	p := principalFrom(r.Context())
	targets, err := normalizeTargets(req.Targets, p, info.Domain.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Admin.PutAlias(r.Context(), actorOf(p), email, targets); err != nil {
		s.failWrite(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: aliasView{Email: email, Targets: targets}})
}

func (s Server) deleteAlias(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	email, ok := localAddress(r, info)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid alias")
		return
	}
	if err := s.Admin.DeleteAlias(r.Context(), actorOf(principalFrom(r.Context())), email); err != nil {
		s.failWrite(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s Server) audit(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	limit, ok := limitParam(r.URL.Query().Get("limit"))
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid limit")
		return
	}
	page, err := s.Admin.ListAudit(r.Context(), info.Domain.Name, r.URL.Query().Get("cursor"), int(min(limit, store.MaxAuditPage)))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	viewer := principalFrom(r.Context())
	views := make([]auditView, len(page.Entries))
	for i, e := range page.Entries {
		views[i] = toAuditView(e, viewer, info.Domain.Name)
	}
	var meta map[string]any
	if page.NextCursor != "" {
		meta = map[string]any{"nextCursor": page.NextCursor}
	}
	writeJSON(w, http.StatusOK, envelope{Data: views, Meta: meta})
}

func toAuditView(e store.AuditEntry, viewer auth.Principal, domain string) auditView {
	v := auditView{
		At: e.At.UTC().Format(time.RFC3339Nano), ActorID: e.ActorID, ActorEmail: e.ActorEmail,
		Action: e.Action, Target: e.Target, Detail: e.Detail,
	}
	_, actorDomain, _ := strings.Cut(e.ActorEmail, "@")
	if viewer.Role != auth.RoleSuperAdmin && actorDomain != domain {
		v.ActorID, v.ActorEmail, v.ByPlatform = "", "", true
	}
	return v
}

// localAddress builds the address of an alias or mailbox from the {local}
// path value, which must pass the store's allow-list (lowercase letters, digits and . _ + -).
func localAddress(r *http.Request, info store.DomainInfo) (string, bool) {
	local := r.PathValue("local")
	if !store.ValidLocalPart(local) {
		return "", false
	}
	return local + "@" + info.Domain.Name, true
}

// normalizeTargets trims and lowercases the targets, and keeps a domain
// admin's targets on its own domain. The store checks the rest.
func normalizeTargets(raw []string, p auth.Principal, domain string) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("an alias needs at least one target")
	}
	targets := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for i, t := range raw {
		target := strings.ToLower(strings.TrimSpace(t))
		_, targetDomain, ok := strings.Cut(target, "@")
		if !ok || targetDomain == "" {
			return nil, fmt.Errorf("target %d is not an address", i+1)
		}
		if p.Role != auth.RoleSuperAdmin && targetDomain != domain {
			return nil, fmt.Errorf("target %d is not on %s; only a super admin may forward to another domain", i+1, domain)
		}
		if !seen[target] {
			seen[target] = true
			targets = append(targets, target)
		}
	}
	return targets, nil
}

func actorOf(p auth.Principal) store.Actor {
	return store.Actor{UserID: p.UserID, Email: p.Email, Sub: p.Sub}
}

// readBody decodes the request body into v, or writes the error response
// (415, 413 or 400) and returns false.
func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBodyUpTo(w, r, v, maxBodyBytes)
}

// readBodyUpTo is readBody with its own size limit, for the larger bodies
// of a message to send.
func readBodyUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	err := decodeBody(w, r, v, limit)
	switch {
	case err == nil:
		return true
	case errors.Is(err, errNotJSON):
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "send application/json")
	case errors.Is(err, errBodyTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the body is too large")
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "the body must be one JSON object with known fields")
	}
	return false
}

// decodeBody reads exactly one JSON object with known fields, at most limit
// bytes long, sent as application/json.
func decodeBody(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errNotJSON
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return errBodyTooLarge
		}
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("api: more than one JSON value")
	}
	return nil
}

// failWrite answers the errors a write expects with what the client can fix,
// and anything else as fail does.
func (s Server) failWrite(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrActorNotAllowed):
		writeError(w, http.StatusForbidden, "rights_changed", "your admin rights changed; sign in again")
	case errors.Is(err, store.ErrBusy):
		writeError(w, http.StatusConflict, "busy", "another change to the same mailbox, alias or domain was in progress; try again")
	case errors.Is(err, store.ErrAddressTaken):
		writeError(w, http.StatusConflict, "address_taken", "the address is already in use")
	case errors.Is(err, store.ErrInvalidAlias), errors.Is(err, store.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "bad_request", "invalid alias or targets")
	case errors.Is(err, store.ErrNoSuchDomain), errors.Is(err, store.ErrNoSuchAlias):
		writeError(w, http.StatusNotFound, "not_found", "no such alias, or the domain is not hosted or is suspended")
	default:
		s.fail(w, r, err)
	}
}
