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
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/oklog/ulid/v2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/autoreply"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/forwarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/notify"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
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
	table, bucket, queueURL := os.Getenv("TABLE_NAME"), os.Getenv("BUCKET_NAME"), os.Getenv("OUTBOUND_QUEUE_URL")
	noticeURL := os.Getenv("NOTICE_QUEUE_URL")
	if table == "" || bucket == "" || queueURL == "" || noticeURL == "" {
		return ingest.Handler{}, errors.New("TABLE_NAME, BUCKET_NAME, OUTBOUND_QUEUE_URL and NOTICE_QUEUE_URL must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return ingest.Handler{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := store.New(dynamodb.NewFromConfig(cfg), table)
	s3Client := s3.NewFromConfig(cfg)
	sqsClient := sqs.NewFromConfig(cfg)
	processor := &ingest.Processor{
		Mailboxes: db,
		Objects:   ingest.S3Objects{Client: s3Client, Bucket: bucket},
		Bouncer:   ingest.SESBouncer{Client: ses.NewFromConfig(cfg)},
		// Automatic replies go through the outbox, as mail the user writes (#23).
		Replies: autoreply.Responder{
			Settings: db, Directory: db,
			Outbox: outbound.QueueOutbox{S3: s3Client, Bucket: bucket, SQS: sqsClient, QueueURL: queueURL},
			Now:    time.Now,
			NewID:  func() string { return ulid.Make().String() },
		},
		// And copies to a verified outside address (#23), the same way.
		Forwards: forwarding.Forwarder{
			Settings: db,
			Objects:  ingest.S3Objects{Client: s3Client, Bucket: bucket},
			Outbox:   outbound.QueueOutbox{S3: s3Client, Bucket: bucket, SQS: sqsClient, QueueURL: queueURL},
			Now:      time.Now,
		},
		Notices: notify.Queue{SQS: sqsClient, URL: noticeURL},
		Log:     log,
		Bucket:  bucket,
		Prefix:  rawPrefix,
	}
	return ingest.Handler{Processor: processor, Log: log}, nil
}
