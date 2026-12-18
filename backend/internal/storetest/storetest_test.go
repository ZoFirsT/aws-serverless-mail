package storetest

import (
	"context"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func TestTable_HasTheDataStackIndexes(t *testing.T) {
	client, name := Table(t)
	out, err := client.DescribeTable(context.Background(), &dynamodb.DescribeTableInput{TableName: aws.String(name)})
	if err != nil {
		t.Fatalf("DescribeTable: %v", err)
	}
	var indexes []string
	for _, g := range out.Table.GlobalSecondaryIndexes {
		indexes = append(indexes, aws.ToString(g.IndexName))
	}
	slices.Sort(indexes) // DynamoDB lists them in no set order
	if !slices.Equal(indexes, []string{"GSI1", "GSI2"}) {
		t.Errorf("indexes = %v, want [GSI1 GSI2]", indexes)
	}
}

func TestTable_SkipsWithoutAnEndpoint(t *testing.T) {
	t.Setenv(EndpointEnv, "")
	skipped := t.Run("inner", func(t *testing.T) {
		Table(t)
		t.Error("Table did not skip")
	})
	if !skipped {
		t.Error("the inner test failed instead of skipping")
	}
}
