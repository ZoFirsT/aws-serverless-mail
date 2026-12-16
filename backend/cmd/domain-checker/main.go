// Command domain-checker is the domain onboarding check (#16): an
// EventBridge schedule runs it every five minutes, and it moves the domains
// being set up along (internal/onboarding). Configuration comes from the
// environment, which the CDK API stack sets: TABLE_NAME, and NOTICE_FROM,
// the platform address that tells admins (none: nobody is told).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/onboarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// lookupTimeout bounds one DNS-over-HTTPS lookup.
const lookupTimeout = 5 * time.Second

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	checker, err := newChecker(context.Background(), log)
	if err != nil {
		log.Error("domain-checker cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(func(ctx context.Context) error {
		_, err := checker.Run(ctx)
		return err
	})
}

func newChecker(ctx context.Context, log *slog.Logger) (onboarding.Checker, error) {
	table := os.Getenv("TABLE_NAME")
	if table == "" {
		return onboarding.Checker{}, errors.New("TABLE_NAME must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return onboarding.Checker{}, fmt.Errorf("load AWS config: %w", err)
	}
	ses := sesv2.NewFromConfig(cfg)
	checker := onboarding.Checker{
		Domains:    store.New(dynamodb.NewFromConfig(cfg), table),
		Identities: sesidentity.Identities{Client: ses},
		DNS:        onboarding.DoH{URL: onboarding.DefaultDoHURL, Client: &http.Client{Timeout: lookupTimeout}},
		Region:     cfg.Region,
		Now:        time.Now,
		Log:        log,
	}
	if from := os.Getenv("NOTICE_FROM"); from != "" {
		checker.Notifier = onboarding.SESNotifier{Client: ses, From: from}
	}
	return checker, nil
}
