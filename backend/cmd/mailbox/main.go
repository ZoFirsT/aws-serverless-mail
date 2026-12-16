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

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/oklog/ulid/v2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/drafts"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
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
	bucket := os.Getenv("BUCKET_NAME")
	if table == "" || poolID == "" || clientID == "" || bucket == "" {
		return api.Server{}, errors.New("TABLE_NAME, USER_POOL_ID, CLIENT_ID and BUCKET_NAME must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return api.Server{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := store.New(dynamodb.NewFromConfig(cfg), table)
	return api.Server{
		Principals:     api.NewPrincipalCache(db, principalTTL),
		Changes:        db,
		SignatureEdits: db,
		VacationEdits:  db,
		Drafts: drafts.Service{
			Directory: db, Mailboxes: db,
			Objects: ingest.S3Objects{Client: s3.NewFromConfig(cfg), Bucket: bucket},
			Now:     time.Now,
			NewID:   func() string { return ulid.Make().String() },
			Log:     log,
		},
		Region:   cfg.Region,
		ClientID: clientID,
		Issuer:   fmt.Sprintf("https://cognito-idp.%s.amazonaws.com/%s", cfg.Region, poolID),
		Log:      log,
	}, nil
}
