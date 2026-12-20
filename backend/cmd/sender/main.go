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
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/oklog/ulid/v2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/autoreply"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/forwarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/newmail"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/notify"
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
	queueURL, noticeURL := os.Getenv("OUTBOUND_QUEUE_URL"), os.Getenv("NOTICE_QUEUE_URL")
	if table == "" || bucket == "" || configSet == "" || queueURL == "" || noticeURL == "" {
		return outbound.Handler{}, errors.New("TABLE_NAME, BUCKET_NAME, CONFIGURATION_SET, OUTBOUND_QUEUE_URL and NOTICE_QUEUE_URL must be set")
	}
	maxReceives, err := strconv.Atoi(os.Getenv("MAX_RECEIVES"))
	if err != nil || maxReceives < 1 {
		return outbound.Handler{}, errors.New("MAX_RECEIVES must be the queue's max receives")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return outbound.Handler{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := store.New(dynamodb.NewFromConfig(cfg), table)
	s3Client := s3.NewFromConfig(cfg)
	objects := ingest.S3Objects{Client: s3Client, Bucket: bucket}
	sqsClient := sqs.NewFromConfig(cfg)
	outbox := outbound.QueueOutbox{S3: s3Client, Bucket: bucket, SQS: sqsClient, QueueURL: queueURL}
	sender := &outbound.Sender{
		Mailboxes:   db,
		Forwardings: db,
		Objects:     objects,
		Mailer:      outbound.SESMailer{Client: sesv2.NewFromConfig(cfg), ConfigurationSet: configSet},
		// Mail between users of the platform is answered and forwarded as
		// mail from outside is (#23, #114); both go back through the outbox.
		Arrivals: newmail.Offers{
			Replies:  autoreply.Responder{Settings: db, Directory: db, Outbox: outbox, Now: time.Now, NewID: func() string { return ulid.Make().String() }},
			Forwards: forwarding.Forwarder{Settings: db, Objects: objects, Outbox: outbox, Now: time.Now},
			Notices:  notify.Queue{SQS: sqsClient, URL: noticeURL},
			Service:  "Sender",
		},
		Log: log,
	}
	return outbound.Handler{Sender: sender, Log: log, MaxReceives: maxReceives}, nil
}
