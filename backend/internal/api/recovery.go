package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/onetimecode"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// Password recovery (#114): a user confirms an address outside the platform,
// and someone who forgot the password gets a code there. The right code ends
// every session and gives a temporary password, which Cognito makes them
// replace at the sign-in that follows, still with their authenticator app.
const (
	// maxRecoveryStarts bounds the codes one user may send a day to confirm
	// an address, so nobody can keep mailing codes to someone else's.
	maxRecoveryStarts = 5
	// maxResetCodes bounds the reset codes mailed for one user a day. Anyone
	// can ask for them, so past it the user needs an admin, or tomorrow.
	maxResetCodes = 5
)

// Recoveries is the part of the store password recovery uses.
type Recoveries interface {
	GetRecovery(ctx context.Context, userID string) (store.Recovery, error)
	StartRecovery(ctx context.Context, userID, address, code string) (store.Recovery, error)
	VerifyRecovery(ctx context.Context, userID, code string) (bool, error)
	RemoveRecovery(ctx context.Context, userID string) error
	CountRecoveryStart(ctx context.Context, userID string, limit int) (bool, error)
	// GetDomain keeps an address on the platform out: its owner may be
	// locked out too.
	GetDomain(ctx context.Context, name string) (*routing.Domain, error)

	SignInOf(ctx context.Context, email string) (sub string, err error)
	CountResetCode(ctx context.Context, userID string, limit int) (bool, error)
	PutResetCode(ctx context.Context, userID string, r store.Recovery, code string) error
	RedeemResetCode(ctx context.Context, p auth.Principal, r store.Recovery, code string) (bool, error)
}

// PlatformMail sends a message from the platform's own address.
type PlatformMail interface {
	Send(ctx context.Context, to, subject, text string) error
}

func (s Server) registerRecovery(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/recovery", s.recovery)
	mux.HandleFunc("PUT /api/settings/recovery", s.startRecovery)
	mux.HandleFunc("POST /api/settings/recovery/verify", s.verifyRecovery)
	mux.HandleFunc("DELETE /api/settings/recovery", s.removeRecovery)
}

// withPublicRecovery adds the two routes for someone who is not signed in;
// every other request goes to next, which needs a sign-in.
func (s Server) withPublicRecovery(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/recovery/code", s.public(s.requestResetCode))
	mux.HandleFunc("POST /api/recovery/password", s.public(s.redeemResetCode))
	mux.Handle("/", next)
	return mux
}

// public serves a request without a sign-in. Its answer takes at least
// RecoveryTime, so that how long it takes does not tell whether an account
// exists; Lambda sends an answer only once its handler returns.
func (s Server) public(handle http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		least := time.NewTimer(s.RecoveryTime)
		defer least.Stop()
		if info, _ := r.Context().Value(requestInfoKey{}).(*requestInfo); info != nil {
			info.route = r.Pattern
		}
		handle(w, r)
		select {
		case <-least.C:
		case <-r.Context().Done():
		}
	}
}

// account is a user who can recover a forgotten password.
type account struct {
	auth.Principal
	recovery store.Recovery
}

func (a *account) userID() string {
	if a == nil {
		return ""
	}
	return a.UserID
}

// recoverable finds the account of an address: nil when nobody has it, when
// they may not sign in now, or when they confirmed no recovery address. The
// caller must not let the answer show which.
func (s Server) recoverable(ctx context.Context, email string) (*account, error) {
	sub, err := s.Recoveries.SignInOf(ctx, email)
	if errors.Is(err, store.ErrNoSuchUser) || errors.Is(err, store.ErrNoSignIn) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := s.Principals.AuthorizeFresh(ctx, sub)
	if errors.Is(err, auth.ErrNotActive) || (err == nil && p.Email != email) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r, err := s.Recoveries.GetRecovery(ctx, p.UserID)
	if err != nil || !r.Verified {
		return nil, err
	}
	return &account{Principal: p, recovery: r}, nil
}

// requestResetCode mails a code to the recovery address of an account. The
// answer is the same whether there is such an account or not, and so is its
// time: the work for an account ends when RecoveryTime does, done or not.
func (s Server) requestResetCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if !readBody(w, r, &req) {
		return
	}
	email, ok := plainAddress(w, req.Email)
	if !ok {
		return
	}
	ctx, cancel := r.Context(), context.CancelFunc(func() {})
	if s.RecoveryTime > 0 {
		ctx, cancel = context.WithTimeout(ctx, s.RecoveryTime)
	}
	defer cancel()
	a, err := s.recoverable(ctx, email)
	if err != nil && ctx.Err() == nil {
		s.fail(w, r, err)
		return
	}
	if a != nil {
		err = s.mailResetCode(ctx, *a)
	}
	if err != nil {
		// An error here would tell that the account exists; an alarm watches
		// this message instead (infra/lib/recovery.ts).
		s.Log.ErrorContext(ctx, "reset code not sent", "requestId", RequestIDFrom(ctx), "userId", a.userID(), "error", err)
	}
	writeJSON(w, http.StatusAccepted, envelope{Data: map[string]any{}})
}

func (s Server) mailResetCode(ctx context.Context, a account) error {
	ok, err := s.Recoveries.CountResetCode(ctx, a.UserID, maxResetCodes)
	if err != nil {
		return err
	}
	if !ok {
		s.Log.InfoContext(ctx, "no more reset codes today", "userId", a.UserID)
		return nil
	}
	code := onetimecode.New()
	if err := s.Recoveries.PutResetCode(ctx, a.UserID, a.recovery, code); err != nil {
		return err
	}
	l := resetLetter(a.Email, code)
	return s.Mail.Send(ctx, a.recovery.Address, l.subject, l.text)
}

// redeemResetCode takes a code for a temporary password. The app signs in
// with it at once, and Cognito asks for the new password, so that this API
// never sees the one the user chooses.
func (s Server) redeemResetCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if !readBody(w, r, &req) {
		return
	}
	email, ok := plainAddress(w, req.Email)
	if !ok {
		return
	}
	ctx := r.Context()
	a, err := s.recoverable(ctx, email)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	code, ok := onetimecode.Parse(req.Code)
	if ok = ok && a != nil; ok {
		ok, err = s.Recoveries.RedeemResetCode(ctx, a.Principal, a.recovery, code)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "wrong_code", "the code is wrong, used up or expired; ask for a new one")
		return
	}
	password, err := s.Logins.ResetPassword(ctx, a.Email)
	if err == nil {
		err = s.Logins.SignOut(ctx, a.Email)
	}
	if err != nil {
		s.Log.ErrorContext(ctx, "recover password", "requestId", RequestIDFrom(ctx), "userId", a.UserID, "error", err)
		writeError(w, http.StatusBadGateway, "recovery_failed", "the password could not be reset; ask for a new code")
		return
	}
	s.Log.InfoContext(ctx, "password recovered", "requestId", RequestIDFrom(ctx), "userId", a.UserID)
	s.tell(ctx, a.UserID, a.Email, resetDoneLetter(a.Email))
	writeJSON(w, http.StatusOK, envelope{Data: map[string]string{"temporaryPassword": password}})
}

// tell sends a notice. What it tells about has happened, so a notice that
// cannot be sent is only logged.
func (s Server) tell(ctx context.Context, userID, to string, l letter) {
	if err := s.Mail.Send(ctx, to, l.subject, l.text); err != nil {
		s.Log.WarnContext(ctx, "recovery notice not sent", "requestId", RequestIDFrom(ctx), "userId", userID, "error", err)
	}
}

type recoveryView struct {
	Address  string `json:"address,omitempty"`
	Verified bool   `json:"verified"`
	Pending  bool   `json:"pending"`
}

func viewRecovery(r store.Recovery) recoveryView {
	return recoveryView{Address: r.Address, Verified: r.Verified, Pending: r.Pending}
}

func (s Server) recovery(w http.ResponseWriter, r *http.Request) {
	current, err := s.Recoveries.GetRecovery(r.Context(), principalFrom(r.Context()).UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: viewRecovery(current)})
}

// startRecovery sends a code to a new address outside the platform, which
// replaces the one before at once: whoever changes it may have lost the old.
func (s Server) startRecovery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Address string `json:"address"`
	}
	if !readBody(w, r, &req) {
		return
	}
	address, ok := plainAddress(w, req.Address)
	if !ok {
		return
	}
	ctx, p := r.Context(), principalFrom(r.Context())
	_, domain, _ := strings.Cut(address, "@")
	hosted, err := s.Recoveries.GetDomain(ctx, domain)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if hosted != nil {
		writeError(w, http.StatusBadRequest, "recovery_hosted", "use an address outside this platform")
		return
	}
	ok, err = s.Recoveries.CountRecoveryStart(ctx, p.UserID, maxRecoveryStarts)
	if err == nil && !ok {
		writeError(w, http.StatusTooManyRequests, "too_many", "too many confirmation codes today; try again tomorrow")
		return
	}
	var started store.Recovery
	if err == nil {
		started, err = s.replaceRecovery(ctx, p, address)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: viewRecovery(started)})
}

func (s Server) replaceRecovery(ctx context.Context, p auth.Principal, address string) (store.Recovery, error) {
	before, err := s.Recoveries.GetRecovery(ctx, p.UserID)
	if err != nil {
		return store.Recovery{}, err
	}
	// The code goes out first: an address that cannot get one replaces nothing.
	code := onetimecode.New()
	l := confirmLetter(p.Email, code)
	if err := s.Mail.Send(ctx, address, l.subject, l.text); err != nil {
		return store.Recovery{}, fmt.Errorf("send the confirmation code: %w", err)
	}
	started, err := s.Recoveries.StartRecovery(ctx, p.UserID, address, code)
	if err != nil {
		return store.Recovery{}, err
	}
	if before.Verified && before.Address != address {
		s.tell(ctx, p.UserID, before.Address, recoveryEndedLetter(p.Email))
	}
	return started, nil
}

func (s Server) verifyRecovery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !readBody(w, r, &req) {
		return
	}
	code, ok := onetimecode.Parse(req.Code)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "the code is twelve letters and digits")
		return
	}
	ctx, p := r.Context(), principalFrom(r.Context())
	ok, err := s.Recoveries.VerifyRecovery(ctx, p.UserID, code)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "wrong_code", "the code is wrong, used up or expired; ask for a new one")
		return
	}
	current, err := s.Recoveries.GetRecovery(ctx, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.tell(ctx, p.UserID, p.Email, recoverySetLetter(p.Email, current.Address))
	writeJSON(w, http.StatusOK, envelope{Data: viewRecovery(current)})
}

func (s Server) removeRecovery(w http.ResponseWriter, r *http.Request) {
	ctx, p := r.Context(), principalFrom(r.Context())
	before, err := s.Recoveries.GetRecovery(ctx, p.UserID)
	if err == nil {
		err = s.Recoveries.RemoveRecovery(ctx, p.UserID)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if before.Verified {
		l := recoveryEndedLetter(p.Email)
		s.tell(ctx, p.UserID, before.Address, l)
		s.tell(ctx, p.UserID, p.Email, l)
	}
	w.WriteHeader(http.StatusNoContent)
}

// plainAddress reads one bare address in lowercase, its domain in ASCII, and
// answers the request itself when it is not one.
func plainAddress(w http.ResponseWriter, typed string) (string, bool) {
	address := outbound.ASCIIEmail(strings.ToLower(strings.TrimSpace(typed)))
	if !outbound.IsAddress(address) {
		writeError(w, http.StatusBadRequest, "not_an_address", "give one plain email address")
		return "", false
	}
	return address, true
}
