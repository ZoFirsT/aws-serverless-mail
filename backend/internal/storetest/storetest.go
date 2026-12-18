// Package storetest creates throwaway tables on DynamoDB Local for tests
// that need the real table: the store's own tests, the integration tests and
// the local E2E server. It does not import store, so the store's internal
// tests can use it.
package storetest

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// EndpointEnv names the DynamoDB Local endpoint, such as
// http://localhost:8000. Tests that need a table skip without it.
const EndpointEnv = "DYNAMODB_ENDPOINT"

var tableCounter atomic.Int64

// Table creates a table with the schema of the CDK DataStack
// (infra/lib/data-stack.ts) and deletes it when the test ends. It skips the
// test when EndpointEnv is not set.
func Table(t testing.TB) (*dynamodb.Client, string) {
	t.Helper()
	endpoint := os.Getenv(EndpointEnv)
	if endpoint == "" {
		t.Skipf("%s not set; skipping DynamoDB integration test", EndpointEnv)
	}
	client := dynamodb.New(dynamodb.Options{
		Region:       "ap-southeast-1",
		BaseEndpoint: aws.String(endpoint),
		Credentials:  credentials.NewStaticCredentialsProvider("local", "local", ""),
	})
	name := fmt.Sprintf("test-%d-%d", time.Now().UnixNano(), tableCounter.Add(1))
	if err := Create(context.Background(), client, name); err != nil {
		t.Fatalf("create table: %v", err)
	}
	t.Cleanup(func() {
		if _, err := client.DeleteTable(context.Background(), &dynamodb.DeleteTableInput{TableName: aws.String(name)}); err != nil {
			t.Logf("delete table %s: %v", name, err)
		}
	})
	return client, name
}

// Create creates a table named name with the DataStack schema.
func Create(ctx context.Context, client *dynamodb.Client, name string) error {
	_, err := client.CreateTable(ctx, schema(name))
	return err
}

func schema(name string) *dynamodb.CreateTableInput {
	keys := func(pk, sk string) []types.KeySchemaElement {
		return []types.KeySchemaElement{
			{AttributeName: aws.String(pk), KeyType: types.KeyTypeHash},
			{AttributeName: aws.String(sk), KeyType: types.KeyTypeRange},
		}
	}
	var attrs []types.AttributeDefinition
	for _, a := range []string{"PK", "SK", "GSI1PK", "GSI1SK", "GSI2PK", "GSI2SK"} {
		attrs = append(attrs, types.AttributeDefinition{AttributeName: aws.String(a), AttributeType: types.ScalarAttributeTypeS})
	}
	all := &types.Projection{ProjectionType: types.ProjectionTypeAll}
	return &dynamodb.CreateTableInput{
		TableName:            aws.String(name),
		BillingMode:          types.BillingModePayPerRequest,
		AttributeDefinitions: attrs,
		KeySchema:            keys("PK", "SK"),
		GlobalSecondaryIndexes: []types.GlobalSecondaryIndex{
			{IndexName: aws.String("GSI1"), KeySchema: keys("GSI1PK", "GSI1SK"), Projection: all},
			{IndexName: aws.String("GSI2"), KeySchema: keys("GSI2PK", "GSI2SK"), Projection: all},
		},
	}
}
