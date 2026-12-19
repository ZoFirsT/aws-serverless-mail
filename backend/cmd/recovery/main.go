// Command recovery is password recovery (#114): the settings routes for a
// user's recovery address, and the two routes for someone who forgot the
// password and cannot sign in. It is its own Lambda function because those
// two are the only API routes without a JWT authorizer: its role may set
// passwords and write recovery items, and can read no mail. Configuration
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
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/platformmail"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// principalTTL caches principals for the settings routes; a reset reads
	// its principal afresh.
	principalTTL = time.Minute
	// recoveryTime is the least time a public answer takes, and the most that
	// sending a reset code may. It is well above what that needs (a few reads
	// and writes and one message, over connections not yet open), so that the
	// time does not tell whether an account exists.
	recoveryTime = 3 * time.Second
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	server, err := newServer(context.Background(), log)
	if err != nil {
		log.Error("recovery cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(api.LambdaHandler(server.Handler()))
}

func newServer(ctx context.Context, log *slog.Logger) (api.Server, error) {
	table, poolID, clientID := os.Getenv("TABLE_NAME"), os.Getenv("USER_POOL_ID"), os.Getenv("CLIENT_ID")
	from := os.Getenv("NOTICE_FROM")
	if table == "" || poolID == "" || clientID == "" || from == "" {
		return api.Server{}, errors.New("TABLE_NAME, USER_POOL_ID, CLIENT_ID and NOTICE_FROM must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return api.Server{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := store.New(dynamodb.NewFromConfig(cfg), table)
	server := api.Server{
		Principals:   api.NewPrincipalCache(db, principalTTL),
		Recoveries:   db,
		Logins:       &cognito.Logins{Client: cip.NewFromConfig(cfg), PoolID: poolID},
		Mail:         platformmail.Sender{Client: sesv2.NewFromConfig(cfg), From: from},
		RecoveryTime: recoveryTime,
		ClientID:     clientID,
		Issuer:       fmt.Sprintf("https://cognito-idp.%s.amazonaws.com/%s", cfg.Region, poolID),
		Log:          log,
	}
	return server, server.Check(api.RecoveryFunction)
}
