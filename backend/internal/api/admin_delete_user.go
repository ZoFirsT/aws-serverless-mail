package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// maxNamedUses is how many addresses a refused deletion names.
const maxNamedUses = 5

// deleteUser deletes a mailbox for good, then its sign-in in Cognito. The
// request names the mailbox by its ID as well: the address is free at once, so
// a repeated request could otherwise delete a new mailbox that has it by then.
// For the same reason a mailbox with another ID is answered as gone, with a code
// of its own: a client that lost the first answer knows then that it is done.
func (s Server) deleteUser(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	email, ok := localAddress(r, info)
	userID := r.URL.Query().Get("userId")
	if !ok || userID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid mailbox name, or no userId")
		return
	}
	ctx, viewer := r.Context(), principalFrom(r.Context())
	target, err := s.Users.GetUser(ctx, email)
	if err == nil && target.UserID != userID {
		err = store.ErrNoSuchUser
	}
	if err == nil {
		err = checkDelete(viewer, target)
	}
	var sub string
	if err == nil {
		sub, err = s.Users.DeleteUser(ctx, actorOf(viewer), store.Deletion{Email: email, UserID: userID, ExpectRole: target.Role})
	}
	var used store.MailboxInUseError
	switch {
	case errors.As(err, &used):
		writeError(w, http.StatusConflict, "mailbox_in_use", namedUses(used, viewer, info.Domain.Name))
	case errors.Is(err, store.ErrNoSuchUser):
		writeError(w, http.StatusNotFound, "mailbox_gone", "this mailbox does not exist, or not any more")
	case err != nil:
		s.failUser(w, r, err)
	default:
		s.deleteLogin(ctx, userID, sub)
		w.WriteHeader(http.StatusNoContent)
	}
}

// deleteLogin deletes the Cognito user of a deleted mailbox. A failure is not
// the admin's to repair: the API refuses that sign-in already, and the daily
// purge deletes it.
func (s Server) deleteLogin(ctx context.Context, userID, sub string) {
	if sub == "" {
		return
	}
	if err := s.Logins.DeleteLogin(ctx, sub); err != nil {
		s.Log.ErrorContext(ctx, "deleting a sign-in failed; the daily purge will do it",
			"requestId", RequestIDFrom(ctx), "userId", userID, "error", err)
	}
}

// checkDelete keeps an admin from deleting the mailbox they are signed in to,
// and leaves a super admin's to the operator.
func checkDelete(viewer auth.Principal, target store.UserSummary) error {
	switch {
	case target.UserID == viewer.UserID:
		return errDeleteSelf
	case target.Role == auth.RoleSuperAdmin:
		return errDeleteSuper
	}
	return nil
}

// namedUses lists what still delivers to the mailbox, for the admin to change
// first. An alias of a domain the viewer does not manage is not named.
func namedUses(used store.MailboxInUseError, viewer auth.Principal, domain string) string {
	var names []string
	if used.CatchAll {
		names = append(names, "the catch-all of "+domain)
	}
	elsewhere := false
	for _, alias := range used.Aliases {
		if viewer.Role == auth.RoleSuperAdmin || strings.HasSuffix(alias, "@"+domain) {
			names = append(names, alias)
		} else {
			elsewhere = true
		}
	}
	if elsewhere {
		names = append(names, "an alias on another domain")
	}
	if len(names) <= maxNamedUses {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNamedUses], ", "), len(names)-maxNamedUses)
}
