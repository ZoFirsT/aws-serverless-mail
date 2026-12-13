package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNewHandler_RequiresTheTable(t *testing.T) {
	t.Setenv("TABLE_NAME", "")

	if _, err := newHandler(context.Background(), discardLog()); err == nil {
		t.Error("newHandler() without TABLE_NAME returned nil error")
	}
}

func TestNewHandler_WiresTheDirectory(t *testing.T) {
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("AWS_REGION", "ap-southeast-1")

	h, err := newHandler(context.Background(), discardLog())

	if err != nil {
		t.Fatalf("newHandler() error: %v", err)
	}
	if h.Dir == nil || h.Log == nil {
		t.Errorf("handler not fully wired: %+v", h)
	}
}
