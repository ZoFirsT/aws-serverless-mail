// Command mailbox is the mailbox-changes API (#21): it marks the signed-in
// user's messages read or flagged, moves them between folders, and deletes
// them (to the trash, then for good). It is its own Lambda function, behind
// the same HTTP API and JWT authorizer as the webmail API, so that only this
// small function's role may change mail; the webmail function, which reads
// it, may not. It also keeps the user's signature and drafts (#18): a draft
// is stored as mail is, under drafts/ in the mail bucket. Configuration comes
// from the environment, which the CDK API stack sets.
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
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/oklog/ulid/v2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/drafts"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// principalTTL caches principals for reads; every change here reads afresh.
const principalTTL = time.Minute

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	server, err := newServer(context.Background(), log)
	if err != nil {
		log.Error("mailbox cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(api.LambdaHandler(server.Handler()))
}

func newServer(ctx context.Context, log *slog.Logger) (api.Server, error) {
	table, poolID, clientID := os.Getenv("TABLE_NAME"), os.Getenv("USER_POOL_ID"), os.Getenv("CLIENT_ID")
	bucket, queueURL := os.Getenv("BUCKET_NAME"), os.Getenv("OUTBOUND_QUEUE_URL")
	pushKey := os.Getenv("PUSH_PUBLIC_KEY")
	if table == "" || poolID == "" || clientID == "" || bucket == "" || queueURL == "" || pushKey == "" {
		return api.Server{}, errors.New("TABLE_NAME, USER_POOL_ID, CLIENT_ID, BUCKET_NAME, OUTBOUND_QUEUE_URL and PUSH_PUBLIC_KEY must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return api.Server{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := store.New(dynamodb.NewFromConfig(cfg), table)
	s3Client := s3.NewFromConfig(cfg)
	newID := func() string { return ulid.Make().String() }
	server := api.Server{
		Principals:      api.NewPrincipalCache(db, principalTTL),
		Changes:         db,
		SignatureEdits:  db,
		SenderNameEdits: db,
		VacationEdits:   db,
		Notifications:   db,
		PushPublicKey:   pushKey,
		// Forwarding (#23): the code goes out through the outbox, from the user's address.
		Forwardings:     db,
		ForwardingEdits: db,
		Codes: api.CodeSender{
			Outbox: outbound.QueueOutbox{S3: s3Client, Bucket: bucket, SQS: sqs.NewFromConfig(cfg), QueueURL: queueURL},
			NewID:  newID,
			Now:    time.Now,
		},
		Drafts: drafts.Service{
			Directory: db, Mailboxes: db,
			Objects: ingest.S3Objects{Client: s3Client, Bucket: bucket},
			// A draft keeps its files: uploads, and parts of another message
			// or of its own previous draft (#86).
			Files: outbound.S3Files{Blobs: ingest.S3Objects{Client: s3Client, Bucket: bucket}, Messages: db},
			Now:   time.Now,
			NewID: newID,
			Log:   log,
		},
		Region:   cfg.Region,
		ClientID: clientID,
		Issuer:   fmt.Sprintf("https://cognito-idp.%s.amazonaws.com/%s", cfg.Region, poolID),
		Log:      log,
	}
	return server, server.Check(api.MailboxFunction)
}
