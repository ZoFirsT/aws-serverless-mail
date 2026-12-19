// Command janitor deletes stored mail that no mailbox uses any more
// (internal/janitor); an EventBridge schedule runs it once a week. The CDK
// API stack sets its settings, TABLE_NAME and BUCKET_NAME.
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

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/janitor"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	j, err := newJanitor(context.Background(), log)
	if err != nil {
		log.Error("janitor cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(func(ctx context.Context) error {
		_, err := j.Run(ctx)
		return err
	})
}

// records reads the use of raw mail with a scan, which only this function and
// the operator's CLI may do.
type records struct {
	*store.Store
	scanner store.Scanner
}

func (r records) BlobUse(ctx context.Context) (store.BlobUse, error) {
	return r.Store.BlobUse(ctx, r.scanner)
}

func newJanitor(ctx context.Context, log *slog.Logger) (janitor.Janitor, error) {
	table, bucket := os.Getenv("TABLE_NAME"), os.Getenv("BUCKET_NAME")
	if table == "" || bucket == "" {
		return janitor.Janitor{}, errors.New("TABLE_NAME and BUCKET_NAME must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return janitor.Janitor{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := dynamodb.NewFromConfig(cfg)
	return janitor.Janitor{
		Bucket:  janitor.S3Bucket{Client: s3.NewFromConfig(cfg), Name: bucket},
		Records: records{Store: store.New(db, table), scanner: db},
		Now:     time.Now,
		Log:     log,
	}, nil
}
