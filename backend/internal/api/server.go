package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	AuthorizeFresh(ctx context.Context, sub string) (auth.Principal, error)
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
	// Parts, with Blobs, serves attachments for download (#85).
	Parts Parts
	// Search, with Mailbox, finds messages by words (#23).
	Search Searcher
	// Feed, with Mailbox, says what changed since a modseq (#75).
	Feed  ChangeFeed
	Admin AdminDirectory
	// Users and Logins make this the user-management API: it serves only the
	// user write routes, from its own function and role, and needs Admin
	// (to read the domain). Without them it is the webmail API.
	Users  AdminUsers
	Logins Logins
	// Domains and Identities make this the domain-management API: only the
	// domain write routes, from its own function and role, which may write
	// domains and the project's SES identities. It needs Admin too. Checks
	// looks a domain's DNS records up when an admin asks (#16).
	Domains    AdminDomains
	Identities Identities
	Checks     DomainChecks
	// Sends queues messages; only the send function has it (#19).
	Sends Sends
	// Uploads, served with Sends, lets users upload files to send (#18).
	Uploads Uploads
	// SendAs lists the aliases a webmail user may send as (#18), and reads their sender name.
	SendAs SendAsDirectory
	// Signatures reads the user's signature (#18), for the webmail function.
	Signatures SignatureReader
	// Changes changes the user's messages; only the mailbox function has it (#21).
	Changes Changes
	// SignatureEdits saves the user's signature; the mailbox function has it.
	SignatureEdits SignatureWriter
	// SenderNameEdits saves the user's sender name; the mailbox function has it.
	SenderNameEdits SenderNameWriter
	// Vacations reads the user's automatic reply (#23), for the webmail function.
	Vacations VacationReader
	// VacationEdits saves it; the mailbox function has it.
	VacationEdits VacationWriter
	// Forwardings reads where the user forwards (#23), for the webmail
	// function; the mailbox function has it too, to answer a verification.
	Forwardings ForwardingReader
	// ForwardingEdits and Codes set and verify forwarding; the mailbox function has them.
	ForwardingEdits ForwardingEditor
	Codes           CodeSender
	// Notifications keeps the devices that show the user's new mail (#28), and
	// PushPublicKey is the key they subscribe with; the mailbox function has them.
	Notifications Notifications
	PushPublicKey string
	// Drafts saves and discards the user's drafts; the mailbox function has it.
	Drafts Drafts
	// Recoveries, Logins and Mail make this the password-recovery API (#114),
	// from its own function and role: the only one that also serves people
	// who are not signed in. RecoveryTime is the least time such an answer takes.
	Recoveries   Recoveries
	Mail         PlatformMail
	RecoveryTime time.Duration
	// Region is the SES region, for the DNS records a domain must publish.
	Region string
	// Hosts is for the optional records of a domain's own web names.
	Hosts DomainHosts
	// ClientID and Issuer are the web app client and the user pool. The JWT
	// authorizer checks them too; checking again fails closed if it is ever
	// misconfigured.
	ClientID string
	Issuer   string
	Log      *slog.Logger
}

// Handler returns the API. Every route needs an allowed principal, except the
// two of password recovery for someone who cannot sign in. Mail reads
// are keyed by that principal's user ID, never by anything else in the
// request, so one user cannot name another user's mail (IDOR). Admin reads
// name a domain, which must be in the caller's scope (admin.go).
func (s Server) Handler() http.Handler {
	mux := http.NewServeMux()
	switch {
	case s.Users != nil && s.Logins != nil && s.Admin != nil:
		s.registerUsers(mux)
	case s.Domains != nil && s.Identities != nil && s.Checks != nil && s.Admin != nil:
		s.registerDomains(mux)
	case s.Sends != nil:
		s.registerSend(mux)
	case s.Changes != nil:
		s.registerChanges(mux)
	case s.Recoveries != nil:
		s.registerRecovery(mux)
	default:
		mux.HandleFunc("GET /api/me", s.me)
		mux.HandleFunc("GET /api/folders", s.folders)
		mux.HandleFunc("GET /api/folders/{folder}/messages", s.messages)
		mux.HandleFunc("GET /api/messages/{folder}/{uid}", s.message)
		mux.HandleFunc("GET /api/messages/{folder}/{uid}/raw", s.raw)
		if s.Parts != nil {
			mux.HandleFunc("GET /api/messages/{folder}/{uid}/parts/{part}", s.part)
		}
		if s.Search != nil {
			mux.HandleFunc("GET /api/folders/{folder}/search", s.search)
		}
		if s.Feed != nil {
			mux.HandleFunc("GET /api/changes", s.changes)
		}
		if s.SendAs != nil {
			mux.HandleFunc("GET /api/identities", s.identities)
		}
		if s.Signatures != nil {
			mux.HandleFunc("GET /api/settings/signature", s.signature)
		}
		if s.Vacations != nil {
			mux.HandleFunc("GET /api/settings/vacation", s.vacation)
		}
		if s.Forwardings != nil {
			mux.HandleFunc("GET /api/settings/forwarding", s.forwarding)
		}
		if s.Admin != nil {
			s.registerAdmin(mux)
		}
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such route")
	})
	if s.Recoveries != nil {
		return s.accessLog(s.withPublicRecovery(s.authenticate(mux)))
	}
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
	wrote  bool
}

type requestInfoKey struct{}

// authenticate trusts only the sub of an access token the authorizer
// verified. Role, domain and status come from the table.
func (s Server) authenticate(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := ClaimsFrom(r.Context())
		sub := claims["sub"]
		if sub == "" || claims["token_use"] != "access" || s.ClientID == "" ||
			claims["client_id"] != s.ClientID || claims["iss"] != s.Issuer {
			writeError(w, http.StatusUnauthorized, "unauthorized", "an access token is required")
			return
		}
		authorize := s.Principals.Authorize
		if _, pattern := mux.Handler(r); needsFreshPrincipal(r.Method, pattern) {
			authorize = s.Principals.AuthorizeFresh
		}
		p, err := authorize(r.Context(), sub)
		if errors.Is(err, auth.ErrNotActive) {
			s.Log.InfoContext(r.Context(), "request denied", "sub", sub, "reason", err.Error())
			writeError(w, http.StatusForbidden, "account_inactive", "this account cannot use the API")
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
		mux.ServeHTTP(w, req)
		if info != nil {
			info.route = req.Pattern // set by the mux on the request it served
		}
	})
}

// needsFreshPrincipal tells which requests must see a demotion or suspension
// at once, not within the cache's TTL: every change, every admin route, and
// the reads that hand out a link, which keeps working after the cache expires.
func needsFreshPrincipal(method, pattern string) bool {
	if method != http.MethodGet && method != http.MethodHead {
		return true
	}
	return strings.Contains(pattern, " /api/admin/") ||
		strings.HasSuffix(pattern, "/raw") || strings.HasSuffix(pattern, "/parts/{part}")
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
		sw := &statusWriter{ResponseWriter: w, info: info}
		s.serveRecovered(sw, r, next)
		s.Log.InfoContext(r.Context(), "request",
			"requestId", RequestIDFrom(r.Context()), "route", info.route, "status", info.status,
			"userId", info.userID, "ms", time.Since(start).Milliseconds())
	})
}

// serveRecovered turns a panic into a logged 500, with the request ID.
func (s Server) serveRecovered(w *statusWriter, r *http.Request, next http.Handler) {
	defer func() {
		if v := recover(); v != nil {
			s.Log.ErrorContext(r.Context(), "panic", "requestId", RequestIDFrom(r.Context()), "value", fmt.Sprint(v))
			if !w.info.wrote {
				writeError(w, http.StatusInternalServerError, "internal", "try again later")
			}
		}
	}()
	next.ServeHTTP(w, r)
}

type statusWriter struct {
	http.ResponseWriter
	info *requestInfo
}

func (w *statusWriter) WriteHeader(status int) {
	if !w.info.wrote {
		w.info.status, w.info.wrote = status, true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.info.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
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
	case errors.Is(err, ErrNotFound):
		// The summary is still useful; the raw message can be downloaded.
		s.Log.WarnContext(r.Context(), "parsed body missing", "requestId", RequestIDFrom(r.Context()), "uid", m.UID)
		meta["bodyMissing"] = true
	case err != nil:
		s.fail(w, r, err)
		return
	case !json.Valid(body):
		s.fail(w, r, fmt.Errorf("api: parsed body of UID %d is not valid JSON", m.UID))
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
	// A link, not a redirect: a fetch with a bearer token cannot follow a
	// redirect to S3, and the app navigates to the link instead.
	writeJSON(w, http.StatusOK, envelope{Data: map[string]any{"url": url, "expiresIn": int(downloadTTL.Seconds())}})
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
	if errors.Is(err, store.ErrInvalidKey) || errors.Is(err, store.ErrInvalidPage) || errors.Is(err, store.ErrInvalidDomain) ||
		errors.Is(err, store.ErrInvalidCursor) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid request")
		return
	}
	if errors.Is(err, context.Canceled) {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "try again later")
		return // the client left; nothing to investigate
	}
	s.Log.ErrorContext(r.Context(), "request failed", "requestId", RequestIDFrom(r.Context()), "error", err)
	writeError(w, http.StatusServiceUnavailable, "unavailable", "try again later")
}

func folderParam(r *http.Request) (string, bool) {
	folder := r.PathValue("folder")
	return folder, validFolderID(folder)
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
	// Parsed into 32 bits, so the conversion below cannot wrap; a limit past
	// that range comes back as the largest int32 and is capped like any other.
	n, err := strconv.ParseInt(v, 10, 32)
	if errors.Is(err, strconv.ErrRange) && n > 0 {
		err = nil
	}
	if err != nil || n <= 0 {
		return 0, false
	}
	return int32(min(n, int64(maxPageSize))), true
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

// internalErrorBody is sent when a response cannot be encoded.
const internalErrorBody = `{"error":{"code":"internal","message":"try again later"}}`

func writeJSON(w http.ResponseWriter, status int, v envelope) {
	body, err := json.Marshal(v)
	if err != nil {
		status, body = http.StatusInternalServerError, []byte(internalErrorBody)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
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
