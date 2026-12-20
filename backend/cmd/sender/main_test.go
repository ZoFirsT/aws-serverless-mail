package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/newmail"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
)

func setEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("BUCKET_NAME", "mail-bucket")
	t.Setenv("CONFIGURATION_SET", "aws-serverless-mail")
	t.Setenv("OUTBOUND_QUEUE_URL", "https://sqs.ap-southeast-1.amazonaws.com/123456789012/aws-serverless-mail-outbound")
	t.Setenv("NOTICE_QUEUE_URL", "https://sqs.ap-southeast-1.amazonaws.com/123456789012/aws-serverless-mail-notices")
	t.Setenv("MAX_RECEIVES", "5")
	t.Setenv("AWS_REGION", "ap-southeast-1")
}

func TestNewHandler_RequiresItsSettings(t *testing.T) {
	for _, name := range []string{"TABLE_NAME", "BUCKET_NAME", "CONFIGURATION_SET", "OUTBOUND_QUEUE_URL", "NOTICE_QUEUE_URL", "MAX_RECEIVES"} {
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
	if !ok || mailer.ConfigurationSet != "aws-serverless-mail" || h.Sender.Mailboxes == nil || h.Sender.Objects == nil || h.MaxReceives != 5 {
		t.Errorf("sender = %+v", h.Sender)
	}
}

func TestNewHandler_OffersLocalDeliveriesToRepliesAndForwarding(t *testing.T) {
	setEnv(t)

	h, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err != nil {
		t.Fatalf("newHandler() error: %v", err)
	}
	offers, ok := h.Sender.Arrivals.(newmail.Offers)
	if !ok || offers.Replies == nil || offers.Forwards == nil || offers.Service != "Sender" {
		t.Errorf("arrivals = %#v, want replies and forwarding, counted as the Sender", h.Sender.Arrivals)
	}
}
