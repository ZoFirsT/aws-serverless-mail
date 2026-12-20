// Command notifier is the SQS-triggered Lambda that tells users' devices of
// new mail (internal/notify, architecture section 12). Configuration comes
// from the environment, which the CDK notifications stack sets.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"
	_ "time/tzdata" // quiet hours name a time zone; the runtime may have no zones

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/notify"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/vapidkey"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/webpush"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		log.Error("notifier cannot start", "error", err)
		os.Exit(1)
	}
	notifier, err := newNotifier(ctx, dynamodb.NewFromConfig(cfg), ssm.NewFromConfig(cfg), log)
	if err != nil {
		log.Error("notifier cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(notifier.Handle)
}

func newNotifier(ctx context.Context, db *dynamodb.Client, params vapidkey.ReadAPI, log *slog.Logger) (notify.Notifier, error) {
	table, parameter, contact := os.Getenv("TABLE_NAME"), os.Getenv("PUSH_KEY_PARAMETER"), os.Getenv("PUSH_CONTACT")
	if table == "" || parameter == "" || contact == "" {
		return notify.Notifier{}, errors.New("TABLE_NAME, PUSH_KEY_PARAMETER and PUSH_CONTACT must be set")
	}
	key, err := vapidkey.Read(ctx, params, parameter)
	if err != nil {
		return notify.Notifier{}, fmt.Errorf("read the push key: %w", err)
	}
	return notify.Notifier{Store: store.New(db, table), Push: webpush.NewSender(key, contact), Now: time.Now, Log: log}, nil
}
