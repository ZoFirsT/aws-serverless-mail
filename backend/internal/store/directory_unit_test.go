package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// stuckDB leaves every BatchGetItem key unprocessed.
type stuckDB struct {
	conflictDB
	batchCalls int
}

func (f *stuckDB) BatchGetItem(_ context.Context, in *dynamodb.BatchGetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error) {
	f.batchCalls++
	return &dynamodb.BatchGetItemOutput{UnprocessedKeys: in.RequestItems}, nil
}

func TestBatchGet_FailsWhenKeysStayUnprocessed(t *testing.T) {
	db := &stuckDB{}
	s := New(db, "t")

	_, err := s.batchGet(context.Background(), []map[string]types.AttributeValue{itemKey("A", "B")})

	if err == nil || db.batchCalls != maxBatchPasses {
		t.Errorf("batchGet() error = %v after %d calls; want an error after %d", err, db.batchCalls, maxBatchPasses)
	}
}

func TestDirectory_RejectsBadInput(t *testing.T) {
	s := New(&conflictDB{}, "t")
	ctx := context.Background()
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"domain without status", s.CreateDomain(ctx, routing.Domain{Name: "a.com", Type: routing.DomainPrimary}), ErrInvalidDomain},
		{"zero page size", pageErr(s.ListUsers(ctx, "a.com", "", 0)), ErrInvalidPage},
		{"page too big", pageErr(s.ListUsers(ctx, "a.com", "", MaxUserPage+1)), ErrInvalidPage},
		{"cursor with #", pageErr(s.ListUsers(ctx, "a.com", "x#y", 10)), ErrInvalidPage},
		{"alias domain with #", aliasErr(s.ListAliases(ctx, "a#b.com")), ErrInvalidDomain},
		{"alias with a bad target", s.PutAlias(ctx, "team@a.com", []string{"not-an-address"}), ErrInvalidAlias},
		{"alias in upper case", s.PutAlias(ctx, "Team@a.com", []string{"x@a.com"}), ErrInvalidAlias},
		{"alias with too many targets", s.PutAlias(ctx, "team@a.com", make([]string, MaxAliasTargets+1)), ErrInvalidAlias},
	}
	for _, tc := range cases {
		if !errors.Is(tc.err, tc.want) {
			t.Errorf("%s: error = %v, want %v", tc.name, tc.err, tc.want)
		}
	}
}

func pageErr(_ UserPage, err error) error { return err }

func aliasErr(_ []Alias, err error) error { return err }
