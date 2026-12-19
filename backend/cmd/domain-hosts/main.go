// Command domain-hosts gives hosted domains their own names on the web (#114):
// an EventBridge schedule runs it every five minutes, and it keeps the
// CloudFront tenants in line with the domains' DNS (internal/domainhosts).
// The CDK MailHosts stack sets its settings.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/domainhosts"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/onboarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	checker, err := newChecker(context.Background(), log)
	if err != nil {
		log.Error("domain-hosts cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(func(ctx context.Context) error {
		_, err := checker.Run(ctx)
		return err
	})
}

func newChecker(ctx context.Context, log *slog.Logger) (domainhosts.Checker, error) {
	env := map[string]string{
		"TABLE_NAME": "", "HOSTS_ENDPOINT": "", "WEB_HOST": "", "DISTRIBUTION_ID": "", "CONNECTION_GROUP_ID": "",
		"TENANT_TAG_KEY": "", "TENANT_TAG_VALUE": "",
	}
	for name := range env {
		if env[name] = os.Getenv(name); env[name] == "" {
			return domainhosts.Checker{}, fmt.Errorf("%s must be set", name)
		}
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return domainhosts.Checker{}, fmt.Errorf("load AWS config: %w", err)
	}
	return domainhosts.Checker{
		Domains: store.New(dynamodb.NewFromConfig(cfg), env["TABLE_NAME"]),
		DNS:     onboarding.NewDoH(),
		Tenants: domainhosts.CloudFront{
			API:            cloudfront.NewFromConfig(cfg),
			DistributionID: env["DISTRIBUTION_ID"], ConnectionGroupID: env["CONNECTION_GROUP_ID"],
			TagKey: env["TENANT_TAG_KEY"], TagValue: env["TENANT_TAG_VALUE"],
		},
		Endpoint: env["HOSTS_ENDPOINT"],
		WebHost:  env["WEB_HOST"],
		Region:   cfg.Region,
		Limit:    domainhosts.FreeTenants,
		Now:      time.Now,
		Log:      log,
	}, nil
}
