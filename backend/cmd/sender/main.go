// Command sender is the SQS-triggered Lambda that delivers queued messages
// (#19, architecture section 5): local recipients straight to their
// mailboxes, everyone else through SES, then the sender's Sent copy.
// Configuration comes from the environment, which the CDK outbound stack
// sets.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	handler, err := newHandler(context.Background(), log)
	if err != nil {
		log.Error("sender cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(handler.Handle)
}

func newHandler(ctx context.Context, log *slog.Logger) (outbound.Handler, error) {
	table, bucket, configSet := os.Getenv("TABLE_NAME"), os.Getenv("BUCKET_NAME"), os.Getenv("CONFIGURATION_SET")
	if table == "" || bucket == "" || configSet == "" {
		return outbound.Handler{}, errors.New("TABLE_NAME, BUCKET_NAME and CONFIGURATION_SET must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return outbound.Handler{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := store.New(dynamodb.NewFromConfig(cfg), table)
	sender := &outbound.Sender{
		Mailboxes:   db,
		Forwardings: db,
		Objects:     ingest.S3Objects{Client: s3.NewFromConfig(cfg), Bucket: bucket},
		Mailer:      outbound.SESMailer{Client: sesv2.NewFromConfig(cfg), ConfigurationSet: configSet},
		Log:         log,
	}
	return outbound.Handler{Sender: sender, Log: log}, nil
}
