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
	t.Setenv("BUCKET_NAME", "aws-serverless-mail-store")
	t.Setenv("OUTBOUND_QUEUE_URL", "https://sqs.ap-southeast-1.amazonaws.com/111122223333/q")
	t.Setenv("PUSH_PUBLIC_KEY", "public")
	t.Setenv("AWS_REGION", "ap-southeast-1")
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestNewServer_RequiresItsSettings(t *testing.T) {
	for _, name := range []string{"TABLE_NAME", "USER_POOL_ID", "CLIENT_ID", "BUCKET_NAME", "OUTBOUND_QUEUE_URL", "PUSH_PUBLIC_KEY"} {
		t.Run(name, func(t *testing.T) {
			setEnv(t)
			t.Setenv(name, "")

			if _, err := newServer(context.Background(), discardLog()); err == nil {
				t.Error("newServer() returned nil error")
			}
		})
	}
}

func TestNewServer_IsTheMailboxChangesAPI(t *testing.T) {
	setEnv(t)

	s, err := newServer(context.Background(), discardLog())

	if err != nil {
		t.Fatalf("newServer() error: %v", err)
	}
	if s.Changes == nil || s.Drafts == nil || s.SignatureEdits == nil || s.SenderNameEdits == nil || s.Mailbox != nil || s.Blobs != nil || s.Admin != nil || s.Sends != nil {
		t.Errorf("server = %+v, want only the mailbox changes", s)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/folders", nil))
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/folders = %d", rec.Code)
	}
}
