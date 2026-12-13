package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	defaultPageSize int32 = 50
	maxPageSize     int32 = 100
	// maxFolderIDLength bounds a folder ID taken from the path.
	maxFolderIDLength = 64
)

// Authorizer returns the principal of a Cognito user, or auth.ErrNotActive.
type Authorizer interface {
	Authorize(ctx context.Context, sub string) (auth.Principal, error)
}

// Mailbox is the part of the store the API reads.
type Mailbox interface {
	ListFolders(ctx context.Context, userID string) ([]store.Folder, error)
	ListMessages(ctx context.Context, userID, folder string, beforeUID int64, limit int32) (store.MessagePage, error)
	GetMessage(ctx context.Context, userID, folder string, uid int64) (*store.Message, error)
}

// Blobs reads stored mail.
type Blobs interface {
	ReadParsed(ctx context.Context, key string) ([]byte, error)
	PresignDownload(ctx context.Context, key string) (string, error)
}

// Server holds the API's dependencies.
type Server struct {
	Principals Authorizer
	Mailbox    Mailbox
	Blobs      Blobs
	Log        *slog.Logger
}

// Handler returns the API. Every route needs an allowed principal, and every
// read is keyed by that principal's user ID, never by anything else in the
// request, so one user cannot name another user's mail (IDOR).
func (s Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("GET /api/folders", s.folders)
	mux.HandleFunc("GET /api/folders/{folder}/messages", s.messages)
	mux.HandleFunc("GET /api/messages/{folder}/{uid}", s.message)
	mux.HandleFunc("GET /api/messages/{folder}/{uid}/raw", s.raw)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such route")
	})
	return s.accessLog(s.authenticate(mux))
}

type principalKey struct{}

func principalFrom(ctx context.Context) auth.Principal {
	p, _ := ctx.Value(principalKey{}).(auth.Principal)
	return p
}

// requestInfo collects what the access log reports about one request.
type requestInfo struct {
	userID string
	route  string
	status int
}

type requestInfoKey struct{}

// authenticate trusts only the sub of an access token the authorizer
// verified. Role, domain and status come from the table.
func (s Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := ClaimsFrom(r.Context())
		sub := claims["sub"]
		if sub == "" || claims["token_use"] != "access" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "an access token is required")
			return
		}
		p, err := s.Principals.Authorize(r.Context(), sub)
		if errors.Is(err, auth.ErrNotActive) {
			s.Log.InfoContext(r.Context(), "request denied", "sub", sub, "reason", err.Error())
			writeError(w, http.StatusForbidden, "forbidden", "this account cannot use the API")
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		info, _ := r.Context().Value(requestInfoKey{}).(*requestInfo)
		if info != nil {
			info.userID = p.UserID
		}
		req := r.WithContext(context.WithValue(r.Context(), principalKey{}, p))
		next.ServeHTTP(w, req)
		if info != nil {
			info.route = req.Pattern // set by the mux on the request it served
		}
	})
}

// accessLog logs one line per request with IDs only, never emails or mail
// content (ADR-013), and sets the headers every response carries.
func (s Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &requestInfo{status: http.StatusOK}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		r = r.WithContext(context.WithValue(r.Context(), requestInfoKey{}, info))
		next.ServeHTTP(&statusWriter{ResponseWriter: w, info: info}, r)
		s.Log.InfoContext(r.Context(), "request",
			"requestId", RequestIDFrom(r.Context()), "route", info.route, "status", info.status,
			"userId", info.userID, "ms", time.Since(start).Milliseconds())
	})
}

type statusWriter struct {
	http.ResponseWriter
	info *requestInfo
}

func (w *statusWriter) WriteHeader(status int) {
	w.info.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (s Server) me(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	writeJSON(w, http.StatusOK, envelope{Data: map[string]string{
		"userId": p.UserID, "email": p.Email, "domain": p.Domain, "role": string(p.Role),
	}})
}

func (s Server) folders(w http.ResponseWriter, r *http.Request) {
	folders, err := s.Mailbox.ListFolders(r.Context(), principalFrom(r.Context()).UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: nonNil(folders)})
}

func (s Server) messages(w http.ResponseWriter, r *http.Request) {
	folder, okFolder := folderParam(r)
	cursor, okCursor := cursorParam(r.URL.Query().Get("cursor"))
	limit, okLimit := limitParam(r.URL.Query().Get("limit"))
	if !okFolder || !okCursor || !okLimit {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid folder, cursor or limit")
		return
	}
	page, err := s.Mailbox.ListMessages(r.Context(), principalFrom(r.Context()).UserID, folder, cursor, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	meta := map[string]any{}
	if page.NextUID > 0 {
		meta["nextCursor"] = strconv.FormatInt(page.NextUID, 10)
	}
	writeJSON(w, http.StatusOK, envelope{Data: nonNil(page.Messages), Meta: meta})
}

func (s Server) message(w http.ResponseWriter, r *http.Request) {
	m, ok := s.findMessage(w, r)
	if !ok {
		return
	}
	body, err := s.Blobs.ReadParsed(r.Context(), "parsed/"+m.SESMessageID+".json")
	meta := map[string]any{}
	switch {
	case errors.Is(err, ErrTooLarge):
		meta["bodyTooLarge"] = true
	case err != nil:
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{
		Data: map[string]any{"message": m, "body": json.RawMessage(nullIfEmpty(body))},
		Meta: meta,
	})
}

func (s Server) raw(w http.ResponseWriter, r *http.Request) {
	m, ok := s.findMessage(w, r)
	if !ok {
		return
	}
	url, err := s.Blobs.PresignDownload(r.Context(), m.BlobKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, url, http.StatusFound)
}

// findMessage loads the principal's message named by the path, or writes the
// error response and returns false.
func (s Server) findMessage(w http.ResponseWriter, r *http.Request) (*store.Message, bool) {
	folder, okFolder := folderParam(r)
	uid, err := strconv.ParseUint(r.PathValue("uid"), 10, 32)
	if !okFolder || err != nil || uid == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid folder or UID")
		return nil, false
	}
	m, err := s.Mailbox.GetMessage(r.Context(), principalFrom(r.Context()).UserID, folder, int64(uid))
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if m == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such message")
		return nil, false
	}
	return m, true
}

// fail logs an unexpected error and answers without its details.
func (s Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrInvalidKey) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid request")
		return
	}
	s.Log.ErrorContext(r.Context(), "request failed", "requestId", RequestIDFrom(r.Context()), "error", err)
	writeError(w, http.StatusServiceUnavailable, "unavailable", "try again later")
}

func folderParam(r *http.Request) (string, bool) {
	folder := r.PathValue("folder")
	ok := folder != "" && len(folder) <= maxFolderIDLength && !strings.ContainsAny(folder, "#/")
	return folder, ok
}

// cursorParam reads the UID to continue below; empty starts at the newest.
func cursorParam(v string) (int64, bool) {
	if v == "" {
		return 0, true
	}
	uid, err := strconv.ParseUint(v, 10, 32)
	return int64(uid), err == nil && uid > 0
}

func limitParam(v string) (int32, bool) {
	if v == "" {
		return defaultPageSize, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, false
	}
	return int32(min(n, int(maxPageSize))), true
}

type envelope struct {
	Data  any            `json:"data,omitempty"`
	Meta  map[string]any `json:"meta,omitempty"`
	Error *apiError      `json:"error,omitempty"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, envelope{Error: &apiError{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, v envelope) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func nonNil[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

func nullIfEmpty(b []byte) []byte {
	if len(b) == 0 {
		return []byte("null")
	}
	return b
}
