// Command events is the SQS-triggered Lambda that handles SES's events of
// outbound mail (#20, architecture section 5): EventBridge puts the
// configuration set's events on a queue, and this function records each
// recipient's state on the Sent copy, puts delivery reports in the sender's
// Inbox, and pauses the sending of a domain whose bounce or complaint rate is
// too high.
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
	"github.com/aws/aws-sdk-go-v2/service/sns"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesevents"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	handler, err := newHandler(context.Background(), log)
	if err != nil {
		log.Error("events cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(handler.Handle)
}

func newHandler(ctx context.Context, log *slog.Logger) (sesevents.Handler, error) {
	table, bucket, topic := os.Getenv("TABLE_NAME"), os.Getenv("BUCKET_NAME"), os.Getenv("ALARM_TOPIC_ARN")
	if table == "" || bucket == "" || topic == "" {
		return sesevents.Handler{}, errors.New("TABLE_NAME, BUCKET_NAME and ALARM_TOPIC_ARN must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return sesevents.Handler{}, fmt.Errorf("load AWS config: %w", err)
	}
	processor := &sesevents.Processor{
		Store:    store.New(dynamodb.NewFromConfig(cfg), table),
		Objects:  ingest.S3Objects{Client: s3.NewFromConfig(cfg), Bucket: bucket},
		Notifier: sesevents.SNSNotifier{Client: sns.NewFromConfig(cfg), TopicARN: topic},
		Log:      log,
	}
	return sesevents.Handler{Processor: processor, Log: log}, nil
}
