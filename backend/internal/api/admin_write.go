package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// maxBodyBytes caps a request body; admin requests are small.
	maxBodyBytes   = 16 << 10
	maxLocalLength = 64
)

type auditView struct {
	At         string `json:"at"`
	ActorID    string `json:"actorId"`
	ActorEmail string `json:"actorEmail"`
	Action     string `json:"action"`
	Target     string `json:"target"`
}

type aliasRequest struct {
	Targets []string `json:"targets"`
}

// putAlias creates an alias or replaces its targets. A domain admin may only
// forward to its own domain; a super admin may forward anywhere.
func (s Server) putAlias(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	email, ok := aliasAddress(r, info)
	var req aliasRequest
	if !ok || !decodeBody(w, r, &req) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid alias or body")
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
	email, ok := aliasAddress(r, info)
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
	views := make([]auditView, len(page.Entries))
	for i, e := range page.Entries {
		views[i] = auditView{
			At: e.At.UTC().Format(time.RFC3339Nano), ActorID: e.ActorID, ActorEmail: e.ActorEmail, Action: e.Action, Target: e.Target,
		}
	}
	var meta map[string]any
	if page.NextCursor != "" {
		meta = map[string]any{"nextCursor": page.NextCursor}
	}
	writeJSON(w, http.StatusOK, envelope{Data: views, Meta: meta})
}

// aliasAddress builds the alias address from the {local} path value, which
// must already be lowercase and hold nothing that belongs in a key or header.
func aliasAddress(r *http.Request, info store.DomainInfo) (string, bool) {
	local := r.PathValue("local")
	bad := strings.ContainsFunc(local, func(c rune) bool {
		return c <= ' ' || c == 0x7f || strings.ContainsRune("@#/\\", c) || (c >= 'A' && c <= 'Z')
	})
	if local == "" || len(local) > maxLocalLength || bad {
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
	targets := make([]string, len(raw))
	for i, t := range raw {
		target := strings.ToLower(strings.TrimSpace(t))
		_, targetDomain, ok := strings.Cut(target, "@")
		if !ok || targetDomain == "" {
			return nil, fmt.Errorf("target %d is not an address", i+1)
		}
		if p.Role != auth.RoleSuperAdmin && targetDomain != domain {
			return nil, fmt.Errorf("target %d is not on %s; only a super admin may forward to another domain", i+1, domain)
		}
		targets[i] = target
	}
	return targets, nil
}

func actorOf(p auth.Principal) store.Actor {
	return store.Actor{UserID: p.UserID, Email: p.Email}
}

// decodeBody reads exactly one JSON object with known fields, at most
// maxBodyBytes long.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return false
	}
	_, err := dec.Token()
	return errors.Is(err, io.EOF)
}

// failWrite answers the errors a write expects with what the client can fix,
// and anything else as fail does.
func (s Server) failWrite(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrAddressTaken):
		writeError(w, http.StatusConflict, "conflict", "the address is already in use")
	case errors.Is(err, store.ErrInvalidAlias), errors.Is(err, store.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "bad_request", "invalid alias or targets")
	case errors.Is(err, store.ErrNoSuchDomain), errors.Is(err, store.ErrNoSuchAlias):
		writeError(w, http.StatusNotFound, "not_found", "no such alias or domain")
	default:
		s.fail(w, r, err)
	}
}
