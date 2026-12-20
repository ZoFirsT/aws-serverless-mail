// Package vapidkey keeps the platform's Web Push key in Parameter Store. A
// CloudFormation custom resource makes it once, since CloudFormation cannot
// create a SecureString, and gives the stack only the public half.
package vapidkey

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-lambda-go/cfn"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/webpush"
)

// ReadAPI is the part of SSM that Read uses.
type ReadAPI interface {
	GetParameter(ctx context.Context, in *ssm.GetParameterInput, opts ...func(*ssm.Options)) (*ssm.GetParameterOutput, error)
}

// SSMAPI is the part of SSM that a Keeper uses.
type SSMAPI interface {
	ReadAPI
	PutParameter(ctx context.Context, in *ssm.PutParameterInput, opts ...func(*ssm.Options)) (*ssm.PutParameterOutput, error)
}

// Read reads the key pair.
func Read(ctx context.Context, client ReadAPI, name string) (webpush.Key, error) {
	out, err := client.GetParameter(ctx, &ssm.GetParameterInput{Name: aws.String(name), WithDecryption: aws.Bool(true)})
	if err != nil {
		return webpush.Key{}, fmt.Errorf("vapidkey: read %s: %w", name, err)
	}
	return webpush.ParseKey(aws.ToString(out.Parameter.Value))
}

// Keeper is the custom resource.
type Keeper struct{ SSM SSMAPI }

// Handle makes the key if there is none, and returns its public half as
// PublicKey. A delete keeps the key: with another one, every browser would
// have to be turned on again.
func (k Keeper) Handle(ctx context.Context, event cfn.Event) (string, map[string]any, error) {
	name, _ := event.ResourceProperties["ParameterName"].(string)
	if name == "" {
		return event.PhysicalResourceID, nil, errors.New("vapidkey: ParameterName is missing")
	}
	if event.RequestType == cfn.RequestDelete {
		return name, nil, nil
	}
	key, err := k.ensure(ctx, name)
	if err != nil {
		return name, nil, err
	}
	return name, map[string]any{"PublicKey": key.Public()}, nil
}

func (k Keeper) ensure(ctx context.Context, name string) (webpush.Key, error) {
	key, err := Read(ctx, k.SSM, name)
	var missing *types.ParameterNotFound
	if !errors.As(err, &missing) {
		return key, err
	}
	if key, err = webpush.NewKey(); err != nil {
		return webpush.Key{}, err
	}
	_, err = k.SSM.PutParameter(ctx, &ssm.PutParameterInput{
		Name: aws.String(name), Value: aws.String(key.Private()), Type: types.ParameterTypeSecureString,
		Overwrite: aws.Bool(false), Description: aws.String("The private key of Web Push notifications; browsers are bound to it"),
	})
	var exists *types.ParameterAlreadyExists
	if errors.As(err, &exists) {
		return Read(ctx, k.SSM, name)
	}
	if err != nil {
		return webpush.Key{}, fmt.Errorf("vapidkey: store %s: %w", name, err)
	}
	return key, nil
}
