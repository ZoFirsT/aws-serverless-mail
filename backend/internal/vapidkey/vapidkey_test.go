package vapidkey

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/cfn"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/webpush"
)

type fakeSSM struct {
	values map[string]string
	// rival is written by someone else just before the first put.
	rival string
	err   error
	puts  []*ssm.PutParameterInput
}

func (f *fakeSSM) GetParameter(_ context.Context, in *ssm.GetParameterInput, _ ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	value, ok := f.values[aws.ToString(in.Name)]
	if !ok {
		return nil, &types.ParameterNotFound{}
	}
	if !aws.ToBool(in.WithDecryption) {
		value = "encrypted"
	}
	return &ssm.GetParameterOutput{Parameter: &types.Parameter{Value: aws.String(value)}}, nil
}

func (f *fakeSSM) PutParameter(_ context.Context, in *ssm.PutParameterInput, _ ...func(*ssm.Options)) (*ssm.PutParameterOutput, error) {
	f.puts = append(f.puts, in)
	if f.rival != "" {
		f.values[aws.ToString(in.Name)] = f.rival
		return nil, &types.ParameterAlreadyExists{}
	}
	f.values[aws.ToString(in.Name)] = aws.ToString(in.Value)
	return &ssm.PutParameterOutput{}, nil
}

const name = "/mail/test/key"

func request(kind cfn.RequestType) cfn.Event {
	return cfn.Event{RequestType: kind, ResourceProperties: map[string]any{"ParameterName": name}}
}

func TestHandle_MakesTheKeyOnceAndKeepsIt(t *testing.T) {
	store := &fakeSSM{values: map[string]string{}}
	ctx := context.Background()

	id, first, err := Keeper{SSM: store}.Handle(ctx, request(cfn.RequestCreate))
	if err != nil || id != name {
		t.Fatalf("create = %q, %v", id, err)
	}
	put := store.puts[0]
	if put.Type != types.ParameterTypeSecureString || aws.ToBool(put.Overwrite) {
		t.Errorf("the key is stored as %s, overwrite %v", put.Type, aws.ToBool(put.Overwrite))
	}
	for key, value := range first {
		if text, _ := value.(string); strings.Contains(text, store.values[name]) {
			t.Errorf("%s tells CloudFormation the private key", key)
		}
	}

	_, again, err := Keeper{SSM: store}.Handle(ctx, request(cfn.RequestUpdate))
	if err != nil || again["PublicKey"] != first["PublicKey"] || first["PublicKey"] == "" || len(store.puts) != 1 {
		t.Errorf("update = %v, %v after %d writes; want %v", again, err, len(store.puts), first)
	}
	// Browsers take notifications only from the key they subscribed with.
	if _, _, err := (Keeper{SSM: store}).Handle(ctx, request(cfn.RequestDelete)); err != nil || store.values[name] == "" {
		t.Errorf("delete = %v, key %q; want it kept", err, store.values[name])
	}
}

func TestHandle_UsesAKeyMadeMeanwhile(t *testing.T) {
	rival, err := webpush.NewKey()
	if err != nil {
		t.Fatal(err)
	}

	_, got, err := Keeper{SSM: &fakeSSM{values: map[string]string{}, rival: rival.Private()}}.Handle(context.Background(), request(cfn.RequestCreate))

	if err != nil || got["PublicKey"] != rival.Public() {
		t.Errorf("Handle = %v, %v; want the other key", got, err)
	}
}

func TestHandle_Fails(t *testing.T) {
	for what, tc := range map[string]struct {
		store *fakeSSM
		event cfn.Event
	}{
		"without a name":     {&fakeSSM{}, cfn.Event{RequestType: cfn.RequestCreate}},
		"if SSM fails":       {&fakeSSM{err: errors.New("denied")}, request(cfn.RequestCreate)},
		"if it is not a key": {&fakeSSM{values: map[string]string{name: "not a key"}}, request(cfn.RequestUpdate)},
	} {
		if _, _, err := (Keeper{SSM: tc.store}).Handle(context.Background(), tc.event); err == nil || strings.Contains(err.Error(), "not a key") {
			t.Errorf("%s: error = %v, want one without the value", what, err)
		}
	}
}
