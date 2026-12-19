// Command trash-purger deletes the mail that has been in Trash or Junk for 30
// days (internal/purge); an EventBridge schedule runs it once a day. The CDK
// API stack sets its one setting, TABLE_NAME.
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
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/purge"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	purger, err := newPurger(context.Background(), log)
	if err != nil {
		log.Error("trash-purger cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(func(ctx context.Context) error {
		_, err := purger.Run(ctx)
		return err
	})
}

func newPurger(ctx context.Context, log *slog.Logger) (purge.Purger, error) {
	table := os.Getenv("TABLE_NAME")
	if table == "" {
		return purge.Purger{}, errors.New("TABLE_NAME must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return purge.Purger{}, fmt.Errorf("load AWS config: %w", err)
	}
	return purge.Purger{Mail: store.New(dynamodb.NewFromConfig(cfg), table), Now: time.Now, Log: log}, nil
}
