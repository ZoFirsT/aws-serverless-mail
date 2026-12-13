package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

func TestNewHandler_RequiresTableAndBucket(t *testing.T) {
	t.Setenv("TABLE_NAME", "")
	t.Setenv("BUCKET_NAME", "store")

	if _, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Error("newHandler() without TABLE_NAME returned nil error")
	}
}

func TestNewHandler_WiresTheProcessor(t *testing.T) {
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("BUCKET_NAME", "store")
	t.Setenv("AWS_REGION", "ap-southeast-1")

	h, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err != nil {
		t.Fatalf("newHandler() error: %v", err)
	}
	if h.Processor == nil || h.Processor.Mailboxes == nil || h.Processor.Objects == nil || h.Processor.Bouncer == nil {
		t.Errorf("handler not fully wired: %+v", h.Processor)
	}
}
