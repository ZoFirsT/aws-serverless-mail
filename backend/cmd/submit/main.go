// Command submit is the send API (#19): POST /api/send checks a message
// from the signed-in user and puts it in the outbox. It is its own Lambda
// function, behind the same HTTP API and JWT authorizer as the webmail API,
// so that only this small function's role may write the outbox and the
// queue; the webmail function, which renders mail, may not. Configuration
// comes from the environment, which the CDK API stack sets.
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
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/oklog/ulid/v2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// principalTTL caches principals for reads; a POST reads afresh.
const principalTTL = time.Minute

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	server, err := newServer(context.Background(), log)
	if err != nil {
		log.Error("submit cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(api.LambdaHandler(server.Handler()))
}

func newServer(ctx context.Context, log *slog.Logger) (api.Server, error) {
	table, poolID, clientID := os.Getenv("TABLE_NAME"), os.Getenv("USER_POOL_ID"), os.Getenv("CLIENT_ID")
	bucket, queueURL := os.Getenv("BUCKET_NAME"), os.Getenv("OUTBOUND_QUEUE_URL")
	if table == "" || poolID == "" || clientID == "" || bucket == "" || queueURL == "" {
		return api.Server{}, errors.New("TABLE_NAME, USER_POOL_ID, CLIENT_ID, BUCKET_NAME and OUTBOUND_QUEUE_URL must be set")
	}
	limits, err := sendLimits()
	if err != nil {
		return api.Server{}, err
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return api.Server{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := store.New(dynamodb.NewFromConfig(cfg), table)
	// A browser's PUT carries no checksum headers, so signed uploads ask for
	// none beyond what S3 requires.
	s3Client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	})
	newID := func() string { return ulid.Make().String() }
	return api.Server{
		Principals: api.NewPrincipalCache(db, principalTTL),
		Sends: outbound.Submitter{
			Directory: db, Limits: db, SendLimits: limits, SendKeys: db, Log: log,
			Files: outbound.S3Files{Blobs: ingest.S3Objects{Client: s3Client, Bucket: bucket}, Messages: db},
			Outbox: outbound.QueueOutbox{
				S3: s3Client, Bucket: bucket, SQS: sqs.NewFromConfig(cfg), QueueURL: queueURL,
			},
			Now:   time.Now,
			NewID: newID,
		},
		Uploads:  api.S3Uploads{Presigner: s3.NewPresignClient(s3Client), Bucket: bucket, NewID: newID, Now: time.Now},
		Region:   cfg.Region,
		ClientID: clientID,
		Issuer:   fmt.Sprintf("https://cognito-idp.%s.amazonaws.com/%s", cfg.Region, poolID),
		Log:      log,
	}, nil
}

// sendLimits reads the daily recipient limits; both must be positive, since
// a limit of 0 would stop all mail.
func sendLimits() (store.SendLimits, error) {
	perUser, errUser := strconv.Atoi(os.Getenv("SEND_LIMIT_PER_USER"))
	perDomain, errDomain := strconv.Atoi(os.Getenv("SEND_LIMIT_PER_DOMAIN"))
	if errUser != nil || errDomain != nil || perUser < 1 || perDomain < perUser {
		return store.SendLimits{}, errors.New("SEND_LIMIT_PER_USER and SEND_LIMIT_PER_DOMAIN must be positive numbers, the domain's at least the user's")
	}
	return store.SendLimits{PerUser: perUser, PerDomain: perDomain}, nil
}
