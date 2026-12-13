// Command signin-guard is the Cognito pre token generation trigger: it denies
// tokens when the user or the domain is suspended (architecture section 7).
// Configuration comes from the environment, which the CDK auth stack sets.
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

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	handler, err := newHandler(context.Background(), log)
	if err != nil {
		log.Error("signin-guard cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(handler.Handle)
}

func newHandler(ctx context.Context, log *slog.Logger) (auth.SignInGuard, error) {
	table := os.Getenv("TABLE_NAME")
	if table == "" {
		return auth.SignInGuard{}, errors.New("TABLE_NAME must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return auth.SignInGuard{}, fmt.Errorf("load AWS config: %w", err)
	}
	return auth.SignInGuard{Dir: store.New(dynamodb.NewFromConfig(cfg), table), Log: log}, nil
}
