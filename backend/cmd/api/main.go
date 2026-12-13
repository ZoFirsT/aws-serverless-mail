// Command api is the webmail REST API (architecture section 9): one Lambda
// function behind an HTTP API with a Cognito JWT authorizer. Configuration
// comes from the environment, which the CDK API stack sets.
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

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// principalTTL is how long a suspension may take to reach a warm instance.
	principalTTL = time.Minute
	// maxBodyBytes keeps a parsed body, with its envelope, under the 6 MB
	// Lambda response limit.
	maxBodyBytes = 4 << 20
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	server, err := newServer(context.Background(), log)
	if err != nil {
		log.Error("api cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(api.LambdaHandler(server.Handler()))
}

func newServer(ctx context.Context, log *slog.Logger) (api.Server, error) {
	table, bucket := os.Getenv("TABLE_NAME"), os.Getenv("BUCKET_NAME")
	if table == "" || bucket == "" {
		return api.Server{}, errors.New("TABLE_NAME and BUCKET_NAME must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return api.Server{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := store.New(dynamodb.NewFromConfig(cfg), table)
	s3Client := s3.NewFromConfig(cfg)
	return api.Server{
		Principals: api.NewPrincipalCache(db, principalTTL),
		Mailbox:    db,
		Blobs: api.S3Blobs{
			Client: s3Client, Presigner: s3.NewPresignClient(s3Client), Bucket: bucket, MaxBodyBytes: maxBodyBytes,
		},
		Log: log,
	}, nil
}
