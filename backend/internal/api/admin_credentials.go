package api

import (
	"context"
	"net/http"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// credentialView is a mailbox with the temporary password of its sign-in. The
// password is in this one answer only: it is never stored or logged, and every
// answer of the API is no-store.
type credentialView struct {
	userView
	TemporaryPassword string `json:"temporaryPassword"`
}

// resetPassword gives a user a new temporary password and ends its sessions.
func (s Server) resetPassword(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	var password string
	email, ok := s.reset(w, r, info, store.AuditPasswordReset, func(ctx context.Context, email string) (err error) {
		password, err = s.Logins.ResetPassword(ctx, email)
		return err
	})
	if ok {
		s.writeCredential(w, r, email, password, http.StatusOK)
	}
}

// resetTotp removes a user's authenticator app, for a lost or new phone, and
// ends its sessions. Cognito asks for a new one at the next sign-in.
func (s Server) resetTotp(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	if email, ok := s.reset(w, r, info, store.AuditTotpReset, s.Logins.ResetTotp); ok {
		s.writeUser(w, r, email, http.StatusOK)
	}
}

// reset checks and records a reset, changes Cognito, then ends the user's
// sessions. It answers the request itself unless it reports ok. Repeating a
// failed one is safe.
func (s Server) reset(w http.ResponseWriter, r *http.Request, info store.DomainInfo, action string, change func(context.Context, string) error) (string, bool) {
	email, ok := localAddress(r, info)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid mailbox name")
		return "", false
	}
	ctx, viewer := r.Context(), principalFrom(r.Context())
	target, err := s.Users.GetUser(ctx, email)
	if err == nil {
		err = checkReset(viewer, target)
	}
	if err == nil {
		err = s.Users.RecordReset(ctx, actorOf(viewer), email, action, target.Role)
	}
	if err != nil {
		s.failUser(w, r, err)
		return "", false
	}
	if err = change(ctx, email); err == nil {
		err = s.Logins.SignOut(ctx, email)
	}
	if err != nil {
		s.failReset(w, r, target.UserID, err)
		return "", false
	}
	return email, true
}

func (s Server) failReset(w http.ResponseWriter, r *http.Request, userID string, err error) {
	s.Log.ErrorContext(r.Context(), "reset failed", "requestId", RequestIDFrom(r.Context()), "userId", userID, "error", err)
	writeError(w, http.StatusBadGateway, "reset_failed", "the sign-in could not be reset completely; repeat the reset")
}

func (s Server) writeCredential(w http.ResponseWriter, r *http.Request, email, password string, status int) {
	u, err := s.Users.GetUser(r.Context(), email)
	if err != nil {
		s.failUser(w, r, err)
		return
	}
	writeJSON(w, status, envelope{Data: credentialView{userView: toUserView(u), TemporaryPassword: password}})
}
