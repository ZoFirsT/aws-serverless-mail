package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func setEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("USER_POOL_ID", "ap-southeast-1_pool")
	t.Setenv("CLIENT_ID", "web-client")
	t.Setenv("NOTICE_FROM", "noreply@example.net")
	t.Setenv("AWS_REGION", "ap-southeast-1")
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestNewServer_RequiresItsSettings(t *testing.T) {
	for _, name := range []string{"TABLE_NAME", "USER_POOL_ID", "CLIENT_ID", "NOTICE_FROM"} {
		t.Run(name, func(t *testing.T) {
			setEnv(t)
			t.Setenv(name, "")

			if _, err := newServer(context.Background(), discardLog()); err == nil {
				t.Error("newServer() returned nil error")
			}
		})
	}
}

func TestNewServer_IsPasswordRecoveryAndNothingElse(t *testing.T) {
	setEnv(t)

	s, err := newServer(context.Background(), discardLog())

	if err != nil {
		t.Fatalf("newServer() error: %v", err)
	}
	if s.Recoveries == nil || s.Logins == nil || s.Mail == nil || s.Mailbox != nil || s.Blobs != nil || s.Admin != nil || s.Users != nil {
		t.Errorf("server = %+v, want recoveries, logins and mail, and no mailbox or admin access", s)
	}
	if s.Issuer != "https://cognito-idp.ap-southeast-1.amazonaws.com/ap-southeast-1_pool" {
		t.Errorf("issuer = %q", s.Issuer)
	}
	// Everything but the two public routes needs a sign-in.
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings/recovery", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /api/settings/recovery with no sign-in = %d", rec.Code)
	}
}
