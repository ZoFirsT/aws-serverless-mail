package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// conflictDB serves a user with state and an inbox, and cancels every
// transaction with the given reasons. It needs no DynamoDB.
type conflictDB struct {
	reasons []types.CancellationReason
	txCalls int
}

func (f *conflictDB) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	sk := in.Key["SK"].(*types.AttributeValueMemberS).Value
	switch sk {
	case "#STATE":
		return &dynamodb.GetItemOutput{Item: map[string]types.AttributeValue{"modseq": num(3), "usedBytes": num(0), "quotaBytes": num(0)}}, nil
	case "FLD#inbox":
		return &dynamodb.GetItemOutput{Item: map[string]types.AttributeValue{"lastUid": num(3)}}, nil
	default:
		return &dynamodb.GetItemOutput{}, nil
	}
}

func (f *conflictDB) PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	return &dynamodb.PutItemOutput{}, nil
}

func (f *conflictDB) UpdateItem(context.Context, *dynamodb.UpdateItemInput, ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	return &dynamodb.UpdateItemOutput{}, nil
}

func (f *conflictDB) BatchGetItem(context.Context, *dynamodb.BatchGetItemInput, ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error) {
	return &dynamodb.BatchGetItemOutput{}, nil
}

func (f *conflictDB) TransactWriteItems(context.Context, *dynamodb.TransactWriteItemsInput, ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	f.txCalls++
	return nil, &types.TransactionCanceledException{CancellationReasons: f.reasons}
}

func (f *conflictDB) Query(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	return nil, errors.New("unexpected Query")
}

func reasons(codes ...string) []types.CancellationReason {
	out := make([]types.CancellationReason, len(codes))
	for i, c := range codes {
		out[i] = types.CancellationReason{Code: aws.String(c)}
	}
	return out
}

func TestIsContention(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "conflict on any item", err: &types.TransactionCanceledException{CancellationReasons: reasons("None", "None", "TransactionConflict")}, want: true},
		{name: "state counter moved", err: &types.TransactionCanceledException{CancellationReasons: reasons(conditionFailed)}, want: true},
		{name: "folder counter moved", err: &types.TransactionCanceledException{CancellationReasons: reasons("None", conditionFailed)}, want: true},
		{name: "duplicate marker is not contention", err: &types.TransactionCanceledException{CancellationReasons: reasons("None", "None", conditionFailed)}, want: false},
		{name: "other error", err: errors.New("boom"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isContention(tt.err); got != tt.want {
				t.Errorf("isContention() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCancellationCode_OutOfRangeAndOtherErrors(t *testing.T) {
	err := &types.TransactionCanceledException{CancellationReasons: reasons(conditionFailed)}

	if got := cancellationCode(err, 0); got != conditionFailed {
		t.Errorf("cancellationCode(0) = %q", got)
	}
	if got := cancellationCode(err, 5); got != "" {
		t.Errorf("cancellationCode(5) = %q, want empty", got)
	}
	if got := cancellationCode(errors.New("x"), 0); got != "" {
		t.Errorf("cancellationCode(non-transaction error) = %q, want empty", got)
	}
}

func TestDeliver_GivesUpAfterPersistentContention(t *testing.T) {
	db := &conflictDB{reasons: reasons(conditionFailed)}
	s := New(db, "t")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err := s.Deliver(ctx, delivery("u1", "ses-1", "m@example.com"))

	if !errors.Is(err, ErrContention) {
		t.Errorf("Deliver error = %v, want ErrContention", err)
	}
	if db.txCalls != maxDeliverAttempts {
		t.Errorf("transaction attempts = %d, want %d", db.txCalls, maxDeliverAttempts)
	}
}

func TestDeliver_StopsRetryingWhenTheContextIsCancelled(t *testing.T) {
	db := &conflictDB{reasons: reasons("TransactionConflict")}
	s := New(db, "t")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := s.Deliver(ctx, delivery("u1", "ses-1", "m@example.com"))

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Deliver error = %v, want context.Canceled", err)
	}
	if db.txCalls != 1 {
		t.Errorf("transaction attempts = %d, want 1", db.txCalls)
	}
}

func TestDeliver_UnexpectedTransactionErrorIsReturned(t *testing.T) {
	db := &conflictDB{reasons: reasons("ValidationError")}
	s := New(db, "t")

	_, err := s.Deliver(context.Background(), delivery("u1", "ses-1", "m@example.com"))

	var cancelled *types.TransactionCanceledException
	if !errors.As(err, &cancelled) || errors.Is(err, ErrContention) {
		t.Errorf("Deliver error = %v, want the transaction error", err)
	}
}

func TestCutBytes_KeepsWholeCharacters(t *testing.T) {
	if got := cutBytes("กขค", 4); got != "ก" {
		t.Errorf("cutBytes = %q, want %q", got, "ก")
	}
}

// Another transaction on the same items wins the race: the admin is asked to
// try again (409), not told the server failed (500, #114).
func TestAdminWrites_AreBusyOnATransactionConflict(t *testing.T) {
	ctx := context.Background()
	catchAll := "info@a.com"
	writes := map[string]func(*Store) error{
		"update domain": func(s *Store) error {
			return s.UpdateDomain(ctx, testActor, "a.com", DomainChange{CatchAll: &catchAll, ExpectStatus: routing.DomainActive})
		},
		"put alias": func(s *Store) error { return s.PutAlias(ctx, testActor, "team@a.com", []string{"x@a.com"}) },
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write(New(&conflictDB{reasons: reasons("None", "TransactionConflict", "None")}, "t"))

			if !errors.Is(err, ErrBusy) {
				t.Errorf("error = %v, want ErrBusy", err)
			}
		})
	}
}

func TestAdminWrites_KeepTheirOwnConditionErrors(t *testing.T) {
	catchAll := "info@a.com"
	s := New(&conflictDB{reasons: reasons(conditionFailed, "None", "None")}, "t")

	err := s.UpdateDomain(context.Background(), testActor, "a.com", DomainChange{CatchAll: &catchAll, ExpectStatus: routing.DomainActive})

	if !errors.Is(err, ErrDomainChanged) || errors.Is(err, ErrBusy) {
		t.Errorf("error = %v, want ErrDomainChanged only", err)
	}
}

// A condition that really failed fails again on a retry: it wins over a
// conflict on another item of the same transaction.
func TestAdminWrites_PreferTheirOwnConditionErrorToBusy(t *testing.T) {
	catchAll := "info@a.com"
	s := New(&conflictDB{reasons: reasons(conditionFailed, "TransactionConflict", "None")}, "t")

	err := s.UpdateDomain(context.Background(), testActor, "a.com", DomainChange{CatchAll: &catchAll, ExpectStatus: routing.DomainActive})

	if !errors.Is(err, ErrDomainChanged) || errors.Is(err, ErrBusy) {
		t.Errorf("error = %v, want ErrDomainChanged only", err)
	}
}
