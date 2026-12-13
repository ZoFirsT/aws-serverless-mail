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

// SignInGuard is the Cognito pre token generation trigger (event V1, which the
// Lite plan allows). Cognito runs it after the password and MFA checks and
// again on every token refresh; a returned error stops the tokens. Cognito
// shows that error's text to the client, so errors are generic and the reason
// goes to the log (by sub only).
//
// Tokens already issued stay valid until they expire, so the API must also
// check the principal on each request (architecture section 7).
type SignInGuard struct {
	Dir Directory
	Log *slog.Logger
}

// Handle allows or denies one token issue. It never changes the claims: an
// allowed event goes back as it came.
func (g SignInGuard) Handle(ctx context.Context, event events.CognitoEventUserPoolsPreTokenGen) (events.CognitoEventUserPoolsPreTokenGen, error) {
	sub := event.Request.UserAttributes["sub"]
	if sub == "" {
		g.Log.WarnContext(ctx, "sign-in denied", "reason", "no sub attribute", "trigger", event.TriggerSource)
		return events.CognitoEventUserPoolsPreTokenGen{}, ErrNotActive
	}
	err := CheckSignIn(ctx, g.Dir, sub, event.Request.UserAttributes["custom:domain"])
	switch {
	case errors.Is(err, ErrNotActive):
		g.Log.InfoContext(ctx, "sign-in denied", "sub", sub, "reason", err.Error(), "trigger", event.TriggerSource)
		return events.CognitoEventUserPoolsPreTokenGen{}, ErrNotActive
	case err != nil:
		g.Log.ErrorContext(ctx, "sign-in check failed", "sub", sub, "error", err, "trigger", event.TriggerSource)
		return events.CognitoEventUserPoolsPreTokenGen{}, ErrUnavailable
	default:
		return event, nil
	}
}
