// Command push-key is the CloudFormation custom resource that makes the
// platform's Web Push key once (internal/vapidkey).
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/aws/aws-lambda-go/cfn"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/vapidkey"
)

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		slog.Error("push-key cannot start", "error", err)
		os.Exit(1)
	}
	lambda.Start(cfn.LambdaWrap(vapidkey.Keeper{SSM: ssm.NewFromConfig(cfg)}.Handle))
}
