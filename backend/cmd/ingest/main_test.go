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
	t.Setenv("OUTBOUND_QUEUE_URL", "https://sqs.ap-southeast-1.amazonaws.com/111122223333/q")
	t.Setenv("SEND_LIMIT_PER_USER", "200")
	t.Setenv("SEND_LIMIT_PER_DOMAIN", "1000")
	t.Setenv("AWS_REGION", "ap-southeast-1")

	h, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err != nil {
		t.Fatalf("newHandler() error: %v", err)
	}
	if h.Processor == nil || h.Processor.Mailboxes == nil || h.Processor.Objects == nil || h.Processor.Bouncer == nil || h.Processor.Replies == nil {
		t.Errorf("handler not fully wired: %+v", h.Processor)
	}
}

func TestNewHandler_RequiresTheQueueAndSendLimits(t *testing.T) {
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("BUCKET_NAME", "store")
	t.Setenv("OUTBOUND_QUEUE_URL", "https://sqs.ap-southeast-1.amazonaws.com/111122223333/q")
	t.Setenv("SEND_LIMIT_PER_USER", "0")
	t.Setenv("SEND_LIMIT_PER_DOMAIN", "1000")

	if _, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Error("newHandler() with a zero send limit returned nil error")
	}
	t.Setenv("OUTBOUND_QUEUE_URL", "")
	if _, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Error("newHandler() without a queue returned nil error")
	}
}
