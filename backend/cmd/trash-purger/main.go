// Command trash-purger deletes the mail that has been in Trash or Junk for 30
// days, and what deleted mailboxes left (internal/purge); an EventBridge
// schedule runs it once a day. The CDK API stack sets TABLE_NAME and
// USER_POOL_ID.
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
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/purge"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	purger, err := newPurger(context.Background(), log)
	if err != nil {
		log.Error("trash-purger cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(func(ctx context.Context) error {
		_, err := purger.Run(ctx)
		return err
	})
}

// mail erases the thread index with a scan, which few functions may do.
type mail struct {
	*store.Store
	scanner store.Scanner
}

func (m mail) EraseThreadIndex(ctx context.Context, userID string) error {
	return m.Store.EraseThreadIndex(ctx, m.scanner, userID)
}

func newPurger(ctx context.Context, log *slog.Logger) (purge.Purger, error) {
	table, poolID := os.Getenv("TABLE_NAME"), os.Getenv("USER_POOL_ID")
	if table == "" || poolID == "" {
		return purge.Purger{}, errors.New("TABLE_NAME and USER_POOL_ID must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return purge.Purger{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := dynamodb.NewFromConfig(cfg)
	return purge.Purger{
		Mail:   mail{Store: store.New(db, table), scanner: db},
		Logins: &cognito.Logins{Client: cip.NewFromConfig(cfg), PoolID: poolID},
		Now:    time.Now,
		Log:    log,
	}, nil
}
