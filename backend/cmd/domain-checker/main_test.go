package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestNewChecker_RequiresTheTable(t *testing.T) {
	t.Setenv("TABLE_NAME", "")
	t.Setenv("AWS_REGION", "ap-southeast-1")

	if _, err := newChecker(context.Background(), discardLog()); err == nil {
		t.Error("newChecker() returned nil error")
	}
}

func TestNewChecker_TellsPeopleOnlyWithASender(t *testing.T) {
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("AWS_REGION", "ap-southeast-1")

	t.Setenv("NOTICE_FROM", "")
	c, err := newChecker(context.Background(), discardLog())
	if err != nil || c.Notifier != nil {
		t.Fatalf("newChecker without NOTICE_FROM = %+v, %v; want no notifier", c.Notifier, err)
	}

	t.Setenv("NOTICE_FROM", "noreply@example.org")
	c, err = newChecker(context.Background(), discardLog())
	if err != nil || c.Notifier == nil || c.Region != "ap-southeast-1" || c.DNS == nil || c.Now == nil {
		t.Fatalf("newChecker = %+v, %v; want a full checker", c, err)
	}
}
