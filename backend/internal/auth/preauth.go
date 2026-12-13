package auth

import (
	"context"
	"errors"
	"log/slog"

	"github.com/aws/aws-lambda-go/events"
)

// ErrUnavailable denies a sign-in when the directory cannot be read, so an
// outage fails closed. Its text reaches the client.
var ErrUnavailable = errors.New("sign-in is unavailable, try again later")

// PreAuthHandler is the Cognito pre-authentication trigger. Cognito runs it
// before it checks the password and shows a returned error's text to the
// client, so errors are generic and the reason goes to the log (by sub only).
//
// Cognito does not run it when a session is refreshed, so the API must also
// check the principal on each request (architecture section 7).
type PreAuthHandler struct {
	Dir Directory
	Log *slog.Logger
}

// Handle allows or denies one sign-in attempt.
func (h PreAuthHandler) Handle(ctx context.Context, event events.CognitoEventUserPoolsPreAuthentication) (events.CognitoEventUserPoolsPreAuthentication, error) {
	// Unknown users reach the trigger when PreventUserExistenceErrors is on.
	// Cognito rejects them like a wrong password; denying here would not.
	if event.Request.UserNotFound {
		return event, nil
	}
	sub := event.Request.UserAttributes["sub"]
	if sub == "" {
		h.Log.WarnContext(ctx, "sign-in denied", "reason", "no sub attribute", "trigger", event.TriggerSource)
		return event, ErrNotActive
	}
	err := CheckSignIn(ctx, h.Dir, sub, event.Request.UserAttributes["custom:domain"])
	switch {
	case errors.Is(err, ErrNotActive):
		h.Log.InfoContext(ctx, "sign-in denied", "sub", sub, "reason", err.Error())
		return event, ErrNotActive
	case err != nil:
		h.Log.ErrorContext(ctx, "sign-in check failed", "sub", sub, "error", err)
		return event, ErrUnavailable
	default:
		return event, nil
	}
}
