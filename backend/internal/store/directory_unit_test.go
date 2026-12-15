package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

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
	s.retryDelay = time.Microsecond

	_, err := s.batchGet(context.Background(), []map[string]types.AttributeValue{itemKey("A", "B")})

	if err == nil || db.batchCalls != maxBatchPasses {
		t.Errorf("batchGet() error = %v after %d calls; want an error after %d", err, db.batchCalls, maxBatchPasses)
	}
}

func TestBatchGet_StopsWhenTheContextEnds(t *testing.T) {
	db := &stuckDB{}
	s := New(db, "t")
	s.retryDelay = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := s.batchGet(ctx, []map[string]types.AttributeValue{itemKey("A", "B")})

	if !errors.Is(err, context.Canceled) || db.batchCalls != 1 {
		t.Errorf("batchGet() error = %v after %d calls; want context.Canceled after 1", err, db.batchCalls)
	}
}

// recordingDB records the keys of each BatchGetItem call.
type recordingDB struct {
	conflictDB
	keys int
}

func (f *recordingDB) BatchGetItem(_ context.Context, in *dynamodb.BatchGetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error) {
	for _, ka := range in.RequestItems {
		f.keys += len(ka.Keys)
	}
	return &dynamodb.BatchGetItemOutput{}, nil
}

func TestBatchGet_ReadsARepeatedKeyOnce(t *testing.T) {
	db := &recordingDB{}
	s := New(db, "t")

	_, err := s.batchGet(context.Background(), []map[string]types.AttributeValue{itemKey("A", "B"), itemKey("A", "B"), itemKey("A", "C")})

	if err != nil || db.keys != 2 {
		t.Errorf("batchGet() sent %d keys, err %v; want 2", db.keys, err)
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
		{"domain without status", s.CreateDomain(ctx, testActor, routing.Domain{Name: "a.com", Type: routing.DomainPrimary}), ErrInvalidDomain},
		{"zero page size", pageErr(s.ListUsers(ctx, "a.com", "", 0)), ErrInvalidPage},
		{"page too big", pageErr(s.ListUsers(ctx, "a.com", "", MaxUserPage+1)), ErrInvalidPage},
		{"cursor with #", pageErr(s.ListUsers(ctx, "a.com", "x#y", 10)), ErrInvalidPage},
		{"alias domain with #", aliasErr(s.ListAliases(ctx, "a#b.com")), ErrInvalidDomain},
		{"alias with a bad target", s.PutAlias(ctx, testActor, "team@a.com", []string{"not-an-address"}), ErrInvalidAlias},
		{"alias in upper case", s.PutAlias(ctx, testActor, "Team@a.com", []string{"x@a.com"}), ErrInvalidAlias},
		{"alias with too many targets", s.PutAlias(ctx, testActor, "team@a.com", manyTargets(MaxAliasTargets+1)), ErrInvalidAlias},
		{"alias with a control character", s.PutAlias(ctx, testActor, "te\nam@a.com", []string{"x@a.com"}), ErrInvalidAlias},
		{"alias with a quote", s.PutAlias(ctx, testActor, `"te am"@a.com`, []string{"x@a.com"}), ErrInvalidAlias},
		{"alias with a double dot", s.PutAlias(ctx, testActor, "te..am@a.com", []string{"x@a.com"}), ErrInvalidAlias},
		{"alias with non-ASCII", s.PutAlias(ctx, testActor, "tëam@a.com", []string{"x@a.com"}), ErrInvalidAlias},
		{"user on a bad domain", userErr(s.CreateUser(ctx, testActor, NewUser{Email: "x@a#b.com"})), ErrInvalidEmail},
	}
	for _, tc := range cases {
		if !errors.Is(tc.err, tc.want) {
			t.Errorf("%s: error = %v, want %v", tc.name, tc.err, tc.want)
		}
	}
}

func manyTargets(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("u%d@a.com", i)
	}
	return out
}

func userErr(_ User, err error) error { return err }

func pageErr(_ UserPage, err error) error { return err }

func aliasErr(_ []Alias, err error) error { return err }
