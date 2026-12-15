package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
)

func setEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("USER_POOL_ID", "ap-southeast-1_pool")
	t.Setenv("CLIENT_ID", "web-client")
	t.Setenv("BUCKET_NAME", "mail-bucket")
	t.Setenv("OUTBOUND_QUEUE_URL", "https://sqs.ap-southeast-1.amazonaws.com/1/outbound")
	t.Setenv("SEND_LIMIT_PER_USER", "200")
	t.Setenv("SEND_LIMIT_PER_DOMAIN", "1000")
	t.Setenv("AWS_REGION", "ap-southeast-1")
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestNewServer_RequiresItsSettings(t *testing.T) {
	for name, value := range map[string]string{
		"TABLE_NAME": "", "USER_POOL_ID": "", "CLIENT_ID": "", "BUCKET_NAME": "", "OUTBOUND_QUEUE_URL": "",
		"SEND_LIMIT_PER_USER": "0", "SEND_LIMIT_PER_DOMAIN": "many",
	} {
		t.Run(name, func(t *testing.T) {
			setEnv(t)
			t.Setenv(name, value)

			if _, err := newServer(context.Background(), discardLog()); err == nil {
				t.Error("newServer() returned nil error")
			}
		})
	}
	t.Run("a domain limit below the user limit", func(t *testing.T) {
		setEnv(t)
		t.Setenv("SEND_LIMIT_PER_DOMAIN", "100")
		if _, err := newServer(context.Background(), discardLog()); err == nil {
			t.Error("newServer() returned nil error")
		}
	})
}

func TestNewServer_IsTheSendAPI(t *testing.T) {
	setEnv(t)

	s, err := newServer(context.Background(), discardLog())

	if err != nil {
		t.Fatalf("newServer() error: %v", err)
	}
	submitter, ok := s.Sends.(outbound.Submitter)
	if !ok || submitter.SendLimits.PerUser != 200 || submitter.SendLimits.PerDomain != 1000 || submitter.NewID() == "" {
		t.Errorf("sends = %+v", s.Sends)
	}
	if s.Mailbox != nil || s.Blobs != nil || s.Admin != nil || s.Users != nil {
		t.Errorf("server = %+v, want only the send route", s)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/folders", nil))
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/folders = %d", rec.Code)
	}
}
