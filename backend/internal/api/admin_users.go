package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// AdminUsers is the part of the store the user write routes use (#15).
type AdminUsers interface {
	CreateUser(ctx context.Context, by store.Actor, u store.NewUser) (store.User, error)
	LinkPrincipal(ctx context.Context, by store.Actor, l auth.Link) error
	GetUser(ctx context.Context, email string) (store.UserSummary, error)
	UpdateUser(ctx context.Context, by store.Actor, email string, c store.UserChange) error
	RecordReset(ctx context.Context, by store.Actor, email, action string, expectRole auth.Role) error
	DeleteUser(ctx context.Context, by store.Actor, d store.Deletion) (sub string, err error)
	IsDeletedSignIn(ctx context.Context, sub string) (bool, error)
}

// Logins creates, resets, signs out and deletes the Cognito users of mailboxes.
type Logins interface {
	CreateLogin(ctx context.Context, email, domain string) (cognito.Login, error)
	ResetPassword(ctx context.Context, email string) (string, error)
	ResetTotp(ctx context.Context, email string) error
	SignOut(ctx context.Context, email string) error
	DeleteLogin(ctx context.Context, sub string) error
}

// errForbiddenChange carries why an admin may not make a change; its text
// is the 403 message.
type errForbiddenChange struct{ reason string }

func (e errForbiddenChange) Error() string { return e.reason }

var (
	errSetQuota        = errForbiddenChange{"only a super admin sets a mailbox quota"}
	errGrantSuperAdmin = errForbiddenChange{"only an operator (mailctl) grants or changes the super admin role"}
	errTouchSuperAdmin = errForbiddenChange{"only a super admin changes a super admin's mailbox, and only its quota"}
	errChangeSelf      = errForbiddenChange{"you cannot change your own role or status"}
	errResetSuperAdmin = errForbiddenChange{"only an operator resets a super admin's sign-in"}
	errResetSelf       = errForbiddenChange{"you cannot reset your own sign-in here"}
	errDeleteSuper     = errForbiddenChange{"a super admin's mailbox cannot be deleted; an operator changes the role first"}
	errDeleteSelf      = errForbiddenChange{"you cannot delete your own mailbox"}
)

type newUserRequest struct {
	Local      string `json:"local"`
	Role       string `json:"role"`
	QuotaBytes *int64 `json:"quotaBytes"`
}

type inviteRequest struct {
	Role string `json:"role"`
}

type userChangeRequest struct {
	Role       string `json:"role"`
	Status     string `json:"status"`
	QuotaBytes *int64 `json:"quotaBytes"`
}

// createUser makes a mailbox, then its sign-in. If the sign-in fails, the
// mailbox stays and the invite route finishes the job.
func (s Server) createUser(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	var req newUserRequest
	if !readBody(w, r, &req) {
		return
	}
	viewer := principalFrom(r.Context())
	role, err := grantableRole(req.Role, auth.RoleUser)
	quota := int64(store.DefaultQuotaBytes)
	switch {
	case !store.ValidLocalPart(req.Local) || (req.QuotaBytes != nil && *req.QuotaBytes < 0):
		err = store.ErrInvalidChange
	case err == nil && req.QuotaBytes != nil && viewer.Role != auth.RoleSuperAdmin:
		err = errSetQuota
	case req.QuotaBytes != nil:
		quota = *req.QuotaBytes
	}
	if err != nil {
		s.failUser(w, r, err)
		return
	}
	user, err := s.Users.CreateUser(r.Context(), actorOf(viewer), store.NewUser{
		Email: req.Local + "@" + info.Domain.Name, QuotaBytes: quota,
	})
	if err != nil {
		s.failUser(w, r, err)
		return
	}
	s.finishInvite(w, r, user.ID, user.Email, info.Domain.Name, role, http.StatusCreated)
}

// inviteUser creates the sign-in of a mailbox that has none, such as one
// whose creation could not reach Cognito. An empty role makes a USER.
func (s Server) inviteUser(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	email, ok := localAddress(r, info)
	var req inviteRequest
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid mailbox name")
		return
	}
	if !readBody(w, r, &req) {
		return
	}
	role, err := grantableRole(req.Role, "")
	if err != nil {
		s.failUser(w, r, err)
		return
	}
	target, err := s.Users.GetUser(r.Context(), email)
	if err != nil {
		s.failUser(w, r, err)
		return
	}
	if target.SignIn {
		writeError(w, http.StatusConflict, "has_sign_in", "the mailbox already has a sign-in")
		return
	}
	s.finishInvite(w, r, target.UserID, email, info.Domain.Name, role, http.StatusOK)
}

// finishInvite creates the Cognito user, links it and answers with the user
// and the temporary password to pass on.
func (s Server) finishInvite(w http.ResponseWriter, r *http.Request, userID, email, domain string, role auth.Role, status int) {
	ctx := r.Context()
	login, err := s.newLogin(ctx, email, domain)
	if err == nil {
		err = s.Users.LinkPrincipal(ctx, actorOf(principalFrom(ctx)), auth.Link{
			Sub: login.Sub, UserID: userID, Email: email, Domain: domain, Role: role,
		})
	}
	switch {
	case errors.Is(err, store.ErrPrincipalConflict):
		writeError(w, http.StatusConflict, "sign_in_taken",
			"the sign-in belongs to another mailbox; an operator must resolve it (mailctl user invite says how)")
		return
	case errors.Is(err, store.ErrActorNotAllowed), errors.Is(err, store.ErrBusy), errors.Is(err, store.ErrNoSuchUser):
		s.failUser(w, r, err)
		return
	case err != nil:
		s.Log.ErrorContext(ctx, "invite failed", "requestId", RequestIDFrom(ctx), "userId", userID, "error", err)
		writeError(w, http.StatusBadGateway, "invite_failed",
			"the mailbox exists, but its sign-in could not be created; retry with POST …/users/{local}/invite")
		return
	}
	password := login.TemporaryPassword
	if !login.Created {
		// A retry: the password of the first try was never shown. Only after the
		// link, which refuses a Cognito user that belongs to another mailbox.
		if password, err = s.Logins.ResetPassword(ctx, email); err == nil {
			err = s.Logins.SignOut(ctx, email)
		}
		if err != nil {
			s.failReset(w, r, userID, err)
			return
		}
	}
	s.writeCredential(w, r, email, password, status)
}

// newLogin creates the Cognito user of a mailbox, or finds the one a first try
// made. One that a deleted mailbox left at this address is replaced: its old
// owner may still have a session, and its authenticator app is theirs.
func (s Server) newLogin(ctx context.Context, email, domain string) (cognito.Login, error) {
	login, err := s.Logins.CreateLogin(ctx, email, domain)
	if err != nil || login.Created {
		return login, err
	}
	deleted, err := s.Users.IsDeletedSignIn(ctx, login.Sub)
	if err != nil || !deleted {
		return login, err
	}
	if err := s.Logins.DeleteLogin(ctx, login.Sub); err != nil {
		return cognito.Login{}, err
	}
	return s.Logins.CreateLogin(ctx, email, domain)
}

// updateUser changes a mailbox's role, status or quota. Suspending also ends
// the user's sessions; if that fails, repeating the request finishes it.
func (s Server) updateUser(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	email, ok := localAddress(r, info)
	var req userChangeRequest
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid mailbox name")
		return
	}
	if !readBody(w, r, &req) {
		return
	}
	change, err := req.change()
	if err != nil {
		s.failUser(w, r, err)
		return
	}
	target, err := s.Users.GetUser(r.Context(), email)
	if err == nil {
		err = checkUserChange(principalFrom(r.Context()), target, change)
	}
	if err != nil {
		s.failUser(w, r, err)
		return
	}
	change.ExpectRole = target.Role
	if err := s.Users.UpdateUser(r.Context(), actorOf(principalFrom(r.Context())), email, change); err != nil {
		s.failUser(w, r, err)
		return
	}
	if change.Status == auth.StatusSuspended {
		if err := s.Logins.SignOut(r.Context(), email); err != nil {
			s.Log.ErrorContext(r.Context(), "sign-out failed", "requestId", RequestIDFrom(r.Context()), "userId", target.UserID, "error", err)
			writeError(w, http.StatusBadGateway, "signout_failed",
				"the user is suspended, but its sessions could not be ended; repeat the request")
			return
		}
	}
	s.writeUser(w, r, email, http.StatusOK)
}

// change checks the request's values; the store checks them again.
func (req userChangeRequest) change() (store.UserChange, error) {
	role, err := grantableRole(req.Role, "")
	if err != nil {
		return store.UserChange{}, err
	}
	status := auth.Status(req.Status)
	badStatus := status != "" && status != auth.StatusActive && status != auth.StatusSuspended
	empty := role == "" && status == "" && req.QuotaBytes == nil
	if badStatus || empty || (req.QuotaBytes != nil && *req.QuotaBytes < 0) {
		return store.UserChange{}, store.ErrInvalidChange
	}
	return store.UserChange{Role: role, Status: status, QuotaBytes: req.QuotaBytes}, nil
}

// grantableRole reads a role the API may grant: USER or DOMAIN_ADMIN. An
// empty role is fallback.
func grantableRole(raw string, fallback auth.Role) (auth.Role, error) {
	role := auth.Role(raw)
	switch {
	case raw == "":
		return fallback, nil
	case role == auth.RoleSuperAdmin:
		return "", errGrantSuperAdmin
	case !role.Valid():
		return "", store.ErrInvalidChange
	}
	return role, nil
}

// checkUserChange applies the rules beyond the domain scope: a super admin's
// mailbox is the operator's, and nobody changes their own role or status.
func checkUserChange(viewer auth.Principal, target store.UserSummary, c store.UserChange) error {
	touchesPrincipal := c.Role != "" || c.Status != ""
	switch {
	case c.QuotaBytes != nil && viewer.Role != auth.RoleSuperAdmin:
		return errSetQuota
	case target.Role == auth.RoleSuperAdmin && (viewer.Role != auth.RoleSuperAdmin || touchesPrincipal):
		return errTouchSuperAdmin
	case touchesPrincipal && target.UserID == viewer.UserID:
		return errChangeSelf
	case touchesPrincipal && !target.SignIn:
		return store.ErrNoSignIn
	}
	return nil
}

// checkReset applies the same rules to a password or authenticator reset. Admins
// change their own sign-in themselves, and a super admin's is the operator's.
func checkReset(viewer auth.Principal, target store.UserSummary) error {
	switch {
	case target.Role == auth.RoleSuperAdmin:
		return errResetSuperAdmin
	case target.UserID == viewer.UserID:
		return errResetSelf
	case !target.SignIn:
		return store.ErrNoSignIn
	}
	return nil
}

func (s Server) writeUser(w http.ResponseWriter, r *http.Request, email string, status int) {
	u, err := s.Users.GetUser(r.Context(), email)
	if err != nil {
		s.failUser(w, r, err)
		return
	}
	writeJSON(w, status, envelope{Data: toUserView(u)})
}

func (s Server) failUser(w http.ResponseWriter, r *http.Request, err error) {
	var forbidden errForbiddenChange
	switch {
	case errors.As(err, &forbidden):
		writeError(w, http.StatusForbidden, "forbidden", forbidden.reason)
	case errors.Is(err, store.ErrInvalidChange), errors.Is(err, store.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "bad_request", "invalid mailbox name, role, status or quota")
	case errors.Is(err, store.ErrNoSuchUser):
		writeError(w, http.StatusNotFound, "not_found", "no such mailbox")
	case errors.Is(err, store.ErrNoSignIn):
		writeError(w, http.StatusConflict, "no_sign_in", "the mailbox has no sign-in yet; invite it first")
	case errors.Is(err, store.ErrUserChanged):
		writeError(w, http.StatusConflict, "changed", "the user changed since it was read; reload and try again")
	default:
		s.failWrite(w, r, err)
	}
}
