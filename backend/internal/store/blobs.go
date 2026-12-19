package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	blobPKPrefix    = "BLOB#"
	messageSKPrefix = "MSG#"
)

// ErrNoBlobKey means a message that does not name its raw mail.
var ErrNoBlobKey = errors.New("store: a message names no raw mail")

// BlobUse says which raw mail the mailboxes use, by object key.
type BlobUse struct {
	// Kept holds the raw mail of every message in a mailbox.
	Kept map[string]bool
	// Refs holds the counted references (BLOB#). Mail that never reached a
	// mailbox has no count.
	Refs map[string]int64
}

// BlobUse reads which raw mail is in use, from the messages themselves and
// from the counts. It scans the whole table, but only four attributes, all
// that the janitor's role may read. It fails on a message it cannot read, so
// that nobody deletes mail on an incomplete answer. A scan is no snapshot: a
// message moved while it runs can be missed, so read twice before deleting.
func (s *Store) BlobUse(ctx context.Context, scanner Scanner) (BlobUse, error) {
	use := BlobUse{Kept: map[string]bool{}, Refs: map[string]int64{}}
	in := &dynamodb.ScanInput{
		TableName: aws.String(s.table), Select: types.SelectSpecificAttributes,
		ProjectionExpression: aws.String("PK, SK, blobKey, refs"), ConsistentRead: aws.Bool(true),
	}
	for {
		out, err := scanner.Scan(ctx, in)
		if err != nil {
			return BlobUse{}, fmt.Errorf("store: scan the table: %w", err)
		}
		var page []blobItem
		if err := attributevalue.UnmarshalListOfMaps(out.Items, &page); err != nil {
			return BlobUse{}, fmt.Errorf("store: decode scanned items: %w", err)
		}
		for _, item := range page {
			if err := use.add(item); err != nil {
				return BlobUse{}, err
			}
		}
		if out.LastEvaluatedKey == nil {
			return use, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

type blobItem struct {
	PK      string `dynamodbav:"PK"`
	SK      string `dynamodbav:"SK"`
	BlobKey string `dynamodbav:"blobKey"`
	Refs    int64  `dynamodbav:"refs"`
}

func (u BlobUse) add(item blobItem) error {
	if key, ok := strings.CutPrefix(item.PK, blobPKPrefix); ok {
		u.Refs[key] = item.Refs
		return nil
	}
	if !strings.HasPrefix(item.PK, "USR#") || !strings.HasPrefix(item.SK, messageSKPrefix) {
		return nil
	}
	if item.BlobKey == "" {
		return fmt.Errorf("%w: %s of user %s", ErrNoBlobKey, item.SK, strings.TrimPrefix(item.PK, "USR#"))
	}
	u.Kept[item.BlobKey] = true
	return nil
}

// ForgetBlob removes the count of raw mail that is gone, and says whether no
// count is left: one that is in use again stays.
func (s *Store) ForgetBlob(ctx context.Context, key string) (bool, error) {
	if key == "" {
		return false, ErrInvalidKey
	}
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Delete: &types.Delete{
			TableName: aws.String(s.table), Key: itemKey(blobPKPrefix+key, "#"),
			ConditionExpression:       aws.String("attribute_not_exists(PK) OR refs <= :zero"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":zero": num(0)},
		}},
	}})
	var cancelled *types.TransactionCanceledException
	if errors.As(err, &cancelled) && len(cancelled.CancellationReasons) == 1 &&
		aws.ToString(cancelled.CancellationReasons[0].Code) == conditionFailed {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: forget the count of %s: %w", key, err)
	}
	return true, nil
}
