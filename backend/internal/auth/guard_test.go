package auth

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

const refreshTrigger = "TokenGeneration_RefreshTokens"

func tokenEvent(source string, attrs map[string]string) events.CognitoEventUserPoolsPreTokenGen {
	var e events.CognitoEventUserPoolsPreTokenGen
	e.TriggerSource = source
	e.UserName = "sub-1"
	e.Request.UserAttributes = attrs
	return e
}

func signInAttrs() map[string]string {
	return map[string]string{"sub": "sub-1", "email": "alice@example.com", "custom:domain": "example.com"}
}

func newGuard(dir Directory) (SignInGuard, *bytes.Buffer) {
	var logs bytes.Buffer
	return SignInGuard{Dir: dir, Log: slog.New(slog.NewJSONHandler(&logs, nil))}, &logs
}

func TestSignInGuard_AllowsAnActiveUserWithoutChangingTheTokens(t *testing.T) {
	for _, source := range []string{"TokenGeneration_Authentication", "TokenGeneration_NewPasswordChallenge", refreshTrigger} {
		t.Run(source, func(t *testing.T) {
			g, _ := newGuard(directoryWith(activePrincipal(), routing.DomainActive))
			in := tokenEvent(source, signInAttrs())

			out, err := g.Handle(context.Background(), in)

			if err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if !reflect.DeepEqual(out, in) {
				t.Errorf("Handle() changed the event: %+v", out)
			}
		})
	}
}

func TestSignInGuard_DeniesASuspendedUserOnRefreshWithAGenericMessage(t *testing.T) {
	p := activePrincipal()
	p.Status = StatusSuspended
	g, logs := newGuard(directoryWith(p, routing.DomainActive))

	_, err := g.Handle(context.Background(), tokenEvent(refreshTrigger, signInAttrs()))

	if !errors.Is(err, ErrNotActive) || err.Error() != ErrNotActive.Error() {
		t.Fatalf("Handle() error = %q, want exactly %q", err, ErrNotActive)
	}
	for _, want := range []string{`"sub":"sub-1"`, `user status`, `SUSPENDED`, refreshTrigger} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log misses %q: %s", want, logs)
		}
	}
	if strings.Contains(logs.String(), "@") {
		t.Errorf("log carries an email address: %s", logs)
	}
}

func TestSignInGuard_DeniesAUserWithoutASub(t *testing.T) {
	g, logs := newGuard(directoryWith(activePrincipal(), routing.DomainActive))
	attrs := signInAttrs()
	delete(attrs, "sub")

	_, err := g.Handle(context.Background(), tokenEvent("TokenGeneration_Authentication", attrs))

	if !errors.Is(err, ErrNotActive) {
		t.Errorf("Handle() error = %v, want ErrNotActive", err)
	}
	if !strings.Contains(logs.String(), "no sub attribute") || strings.Contains(logs.String(), "@") {
		t.Errorf("log = %s", logs)
	}
}

func TestSignInGuard_FailsClosedWhenTheDirectoryFails(t *testing.T) {
	g, logs := newGuard(fakeDirectory{err: errors.New("throttled")})

	_, err := g.Handle(context.Background(), tokenEvent(refreshTrigger, signInAttrs()))

	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Handle() error = %v, want ErrUnavailable", err)
	}
	if strings.Contains(err.Error(), "throttled") {
		t.Errorf("internal error leaked to the client: %q", err)
	}
	if !strings.Contains(logs.String(), "throttled") || strings.Contains(logs.String(), "@") {
		t.Errorf("internal error not logged cleanly: %s", logs)
	}
}
