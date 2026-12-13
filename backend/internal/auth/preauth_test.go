package auth

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

func preAuthEvent(attrs map[string]string, userNotFound bool) events.CognitoEventUserPoolsPreAuthentication {
	var e events.CognitoEventUserPoolsPreAuthentication
	e.TriggerSource = "PreAuthentication_Authentication"
	e.UserName = "sub-1"
	e.Request.UserAttributes = attrs
	e.Request.UserNotFound = userNotFound
	return e
}

func signInAttrs() map[string]string {
	return map[string]string{"sub": "sub-1", "email": "alice@example.com", "custom:domain": "example.com"}
}

func newPreAuth(dir Directory) (PreAuthHandler, *bytes.Buffer) {
	var logs bytes.Buffer
	return PreAuthHandler{Dir: dir, Log: slog.New(slog.NewJSONHandler(&logs, nil))}, &logs
}

func TestPreAuth_AllowsAnActiveUser(t *testing.T) {
	h, _ := newPreAuth(directoryWith(activePrincipal(), routing.DomainActive))
	in := preAuthEvent(signInAttrs(), false)

	out, err := h.Handle(context.Background(), in)

	if err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if out.UserName != in.UserName || out.TriggerSource != in.TriggerSource {
		t.Errorf("Handle() changed the event: %+v", out)
	}
}

func TestPreAuth_LetsCognitoRejectUnknownUsers(t *testing.T) {
	// With PreventUserExistenceErrors, Cognito calls the trigger for unknown
	// users too. Denying here would answer differently from a wrong password.
	h, _ := newPreAuth(fakeDirectory{err: errors.New("must not be called")})

	if _, err := h.Handle(context.Background(), preAuthEvent(nil, true)); err != nil {
		t.Errorf("Handle(userNotFound) error = %v, want nil", err)
	}
}

func TestPreAuth_DeniesASuspendedUserWithAGenericMessage(t *testing.T) {
	p := activePrincipal()
	p.Status = StatusSuspended
	h, logs := newPreAuth(directoryWith(p, routing.DomainActive))

	_, err := h.Handle(context.Background(), preAuthEvent(signInAttrs(), false))

	if !errors.Is(err, ErrNotActive) {
		t.Fatalf("Handle() error = %v, want ErrNotActive", err)
	}
	if strings.Contains(err.Error(), "suspended") || strings.Contains(err.Error(), "example.com") {
		t.Errorf("error shown to the client says too much: %q", err)
	}
	if !strings.Contains(logs.String(), "sub-1") || strings.Contains(logs.String(), "alice@") {
		t.Errorf("log must name the sub and no email address: %s", logs)
	}
}

func TestPreAuth_DeniesAUserWithoutASub(t *testing.T) {
	h, _ := newPreAuth(directoryWith(activePrincipal(), routing.DomainActive))
	attrs := signInAttrs()
	delete(attrs, "sub")

	if _, err := h.Handle(context.Background(), preAuthEvent(attrs, false)); !errors.Is(err, ErrNotActive) {
		t.Errorf("Handle() error = %v, want ErrNotActive", err)
	}
}

func TestPreAuth_FailsClosedWhenTheDirectoryFails(t *testing.T) {
	h, logs := newPreAuth(fakeDirectory{err: errors.New("throttled")})

	_, err := h.Handle(context.Background(), preAuthEvent(signInAttrs(), false))

	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Handle() error = %v, want ErrUnavailable", err)
	}
	if strings.Contains(err.Error(), "throttled") {
		t.Errorf("internal error leaked to the client: %q", err)
	}
	if !strings.Contains(logs.String(), "throttled") {
		t.Errorf("internal error not logged: %s", logs)
	}
}
