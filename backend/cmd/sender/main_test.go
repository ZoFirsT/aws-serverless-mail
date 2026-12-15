package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
)

func setEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("BUCKET_NAME", "mail-bucket")
	t.Setenv("CONFIGURATION_SET", "aws-serverless-mail")
	t.Setenv("AWS_REGION", "ap-southeast-1")
}

func TestNewHandler_RequiresItsSettings(t *testing.T) {
	for _, name := range []string{"TABLE_NAME", "BUCKET_NAME", "CONFIGURATION_SET"} {
		t.Run(name, func(t *testing.T) {
			setEnv(t)
			t.Setenv(name, "")

			if _, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
				t.Error("newHandler() returned nil error")
			}
		})
	}
}

func TestNewHandler_SendsThroughSESWithTheConfigurationSet(t *testing.T) {
	setEnv(t)

	h, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err != nil {
		t.Fatalf("newHandler() error: %v", err)
	}
	mailer, ok := h.Sender.Mailer.(outbound.SESMailer)
	if !ok || mailer.ConfigurationSet != "aws-serverless-mail" || h.Sender.Mailboxes == nil || h.Sender.Objects == nil {
		t.Errorf("sender = %+v", h.Sender)
	}
}
