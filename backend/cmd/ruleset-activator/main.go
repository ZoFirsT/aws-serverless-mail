// Command ruleset-activator is the CloudFormation custom resource that makes
// the project's SES receipt rule set the active one (ADR-012).
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/aws/aws-lambda-go/cfn"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ses"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/rulesets"
)

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		slog.Error("ruleset-activator cannot start", "error", err)
		os.Exit(1)
	}
	activator := rulesets.Activator{SES: ses.NewFromConfig(cfg)}
	lambda.Start(cfn.LambdaWrap(activator.Handle))
}
