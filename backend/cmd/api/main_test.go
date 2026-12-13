package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
)

func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNewServer_RequiresTheTableAndTheBucket(t *testing.T) {
	for name, env := range map[string][2]string{
		"no table":  {"", "mail-bucket"},
		"no bucket": {"aws-serverless-mail-data", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TABLE_NAME", env[0])
			t.Setenv("BUCKET_NAME", env[1])

			if _, err := newServer(context.Background(), discardLog()); err == nil {
				t.Error("newServer() returned nil error")
			}
		})
	}
}

func TestNewServer_WiresEveryDependency(t *testing.T) {
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("BUCKET_NAME", "mail-bucket")
	t.Setenv("AWS_REGION", "ap-southeast-1")

	s, err := newServer(context.Background(), discardLog())

	if err != nil {
		t.Fatalf("newServer() error: %v", err)
	}
	if s.Principals == nil || s.Mailbox == nil || s.Log == nil {
		t.Errorf("server not fully wired: %+v", s)
	}
	blobs, ok := s.Blobs.(api.S3Blobs)
	if !ok || blobs.Bucket != "mail-bucket" || blobs.Client == nil || blobs.Presigner == nil || blobs.MaxBodyBytes != maxBodyBytes {
		t.Errorf("blobs = %+v, want S3 blobs for mail-bucket", s.Blobs)
	}
}
