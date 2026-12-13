// Command ingest is the SQS-triggered Lambda that stores inbound mail
// (architecture section 4). Configuration comes from the environment, which
// the CDK inbound stack sets.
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
	"github.com/aws/aws-sdk-go-v2/service/ses"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// rawPrefix is where the SES receipt rule writes raw messages.
const rawPrefix = "inbound/"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	handler, err := newHandler(context.Background(), log)
	if err != nil {
		log.Error("ingest cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(handler.Handle)
}

func newHandler(ctx context.Context, log *slog.Logger) (ingest.Handler, error) {
	table, bucket := os.Getenv("TABLE_NAME"), os.Getenv("BUCKET_NAME")
	if table == "" || bucket == "" {
		return ingest.Handler{}, errors.New("TABLE_NAME and BUCKET_NAME must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return ingest.Handler{}, fmt.Errorf("load AWS config: %w", err)
	}
	processor := &ingest.Processor{
		Mailboxes: store.New(dynamodb.NewFromConfig(cfg), table),
		Objects:   ingest.S3Objects{Client: s3.NewFromConfig(cfg), Bucket: bucket},
		Bouncer:   ingest.SESBouncer{Client: ses.NewFromConfig(cfg)},
		Log:       log,
		Bucket:    bucket,
		Prefix:    rawPrefix,
	}
	return ingest.Handler{Processor: processor, Log: log}, nil
}
