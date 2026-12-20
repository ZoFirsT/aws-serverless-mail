package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/webpush"
)

type fakeSSM struct {
	value string
	err   error
}

func (f fakeSSM) GetParameter(context.Context, *ssm.GetParameterInput, ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	return &ssm.GetParameterOutput{Parameter: &types.Parameter{Value: aws.String(f.value)}}, f.err
}

func TestNewNotifier(t *testing.T) {
	key, err := webpush.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"TABLE_NAME": "mail", "PUSH_KEY_PARAMETER": "/mail/key", "PUSH_CONTACT": "https://mail.example.net"}
	start := func(params fakeSSM) error {
		_, err := newNotifier(context.Background(), dynamodb.New(dynamodb.Options{}), params, slog.New(slog.DiscardHandler))
		return err
	}
	for name, value := range env {
		t.Setenv(name, value)
	}
	if err := start(fakeSSM{value: key.Private()}); err != nil {
		t.Errorf("a complete setup: %v", err)
	}
	if err := start(fakeSSM{err: errors.New("denied")}); err == nil {
		t.Error("it starts without the key")
	}
	for name, value := range env {
		t.Setenv(name, "")
		if err := start(fakeSSM{value: key.Private()}); err == nil {
			t.Errorf("it starts without %s", name)
		}
		t.Setenv(name, value)
	}
}
