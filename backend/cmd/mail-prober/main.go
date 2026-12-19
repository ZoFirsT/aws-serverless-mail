// Command mail-prober sends a message to the platform's own domain every hour,
// so that an alarm can tell when mail stops arriving (internal/probe). The CDK
// inbound stack sets its one setting, PROBE_FROM, the platform's address.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/probe"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	prober, err := newProber(context.Background())
	if err != nil {
		log.Error("mail-prober cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(func(ctx context.Context) error {
		if err := prober.Run(ctx); err != nil {
			log.ErrorContext(ctx, "probe not sent", "error", err)
			return err
		}
		return nil
	})
}

func newProber(ctx context.Context) (probe.Prober, error) {
	from := os.Getenv("PROBE_FROM")
	if from == "" {
		return probe.Prober{}, errors.New("PROBE_FROM must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return probe.Prober{}, fmt.Errorf("load AWS config: %w", err)
	}
	return probe.Prober{Client: sesv2.NewFromConfig(cfg), From: from, Now: time.Now}, nil
}
