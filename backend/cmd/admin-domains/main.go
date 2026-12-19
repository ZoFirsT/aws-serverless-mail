// Command admin-domains is the domain-management API (#15): the admin routes
// that add a domain with its SES identity and change a domain's status or
// catch-all. It is its own Lambda function, behind the same HTTP API and JWT
// authorizer as the webmail API, so that only this small function's role may
// write domains and the project's SES identities. Configuration comes from
// the environment, which the CDK API stack sets.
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
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/onboarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// principalTTL caches principals for reads; every write here reads afresh.
const principalTTL = time.Minute

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	server, err := newServer(context.Background(), log)
	if err != nil {
		log.Error("admin-domains cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(api.LambdaHandler(server.Handler()))
}

func newServer(ctx context.Context, log *slog.Logger) (api.Server, error) {
	table, poolID, clientID := os.Getenv("TABLE_NAME"), os.Getenv("USER_POOL_ID"), os.Getenv("CLIENT_ID")
	if table == "" || poolID == "" || clientID == "" {
		return api.Server{}, errors.New("TABLE_NAME, USER_POOL_ID and CLIENT_ID must be set")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return api.Server{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := store.New(dynamodb.NewFromConfig(cfg), table)
	identities := sesidentity.Identities{Client: sesv2.NewFromConfig(cfg)}
	server := api.Server{
		Principals: api.NewPrincipalCache(db, principalTTL),
		Admin:      db,
		Domains:    db,
		Identities: identities,
		// No Notifier: this role sends no mail, and whoever asks sees the outcome.
		Checks: onboarding.Checker{
			Domains: db, Identities: identities, DNS: onboarding.NewDoH(), Region: cfg.Region, Now: time.Now, Log: log,
		},
		Region: cfg.Region,
		// Unset on a platform without its own web host: then domains have no names either.
		Hosts:    api.DomainHosts{Endpoint: os.Getenv("HOSTS_ENDPOINT"), WebHost: os.Getenv("WEB_HOST")},
		ClientID: clientID,
		Issuer:   fmt.Sprintf("https://cognito-idp.%s.amazonaws.com/%s", cfg.Region, poolID),
		Log:      log,
	}
	return server, server.Check(api.AdminDomainsFunction)
}
