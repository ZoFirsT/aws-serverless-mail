package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesevents"
)

func setEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("BUCKET_NAME", "mail-bucket")
	t.Setenv("ALARM_TOPIC_ARN", "arn:aws:sns:ap-southeast-1:000000000000:alarms")
	t.Setenv("AWS_REGION", "ap-southeast-1")
}

func TestNewHandler_RequiresItsSettings(t *testing.T) {
	for _, name := range []string{"TABLE_NAME", "BUCKET_NAME", "ALARM_TOPIC_ARN"} {
		t.Run(name, func(t *testing.T) {
			setEnv(t)
			t.Setenv(name, "")

			if _, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
				t.Error("newHandler() returned nil error")
			}
		})
	}
}

func TestNewHandler_WiresTheStoreBucketAndTopic(t *testing.T) {
	setEnv(t)

	h, err := newHandler(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err != nil {
		t.Fatalf("newHandler() error: %v", err)
	}
	p := h.Processor
	notifier, ok := p.Notifier.(sesevents.SNSNotifier)
	if !ok || notifier.TopicARN != "arn:aws:sns:ap-southeast-1:000000000000:alarms" || p.Store == nil || p.Objects == nil {
		t.Errorf("processor = %+v", p)
	}
}
