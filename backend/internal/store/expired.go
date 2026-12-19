package store

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// enteredAtAttr is when a message entered its folder, by delivery or by a move.
const enteredAtAttr = "enteredAt"

// ListExpired returns the UIDs of up to limit messages that entered the folder
// before the given time, oldest first. UIDs follow the order in which messages
// entered, so it stops at the first newer one and never reads the rest of the
// folder. A message without a time (stored before enteredAt was recorded) is
// listed only once a later message is, because it entered before that one.
func (s *Store) ListExpired(ctx context.Context, userID, folder string, before time.Time, limit int32) ([]int64, error) {
	if err := validateMessageKey(userID, folder); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("%w: limit %d", ErrInvalidKey, limit)
	}
	names, projection := projectionOf([]string{"uid", enteredAtAttr})
	out, err := s.db.Query(ctx, &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		KeyConditionExpression:    aws.String("PK = :pk AND begins_with(SK, :prefix)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": str("USR#" + userID), ":prefix": str("MSG#" + folder + "#")},
		ExpressionAttributeNames:  names,
		ProjectionExpression:      aws.String(projection),
		Limit:                     aws.Int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("store: list old messages of %s: %w", userID, err)
	}
	var items []struct {
		UID       int64     `dynamodbav:"uid"`
		EnteredAt time.Time `dynamodbav:"enteredAt"`
	}
	if err := attributevalue.UnmarshalListOfMaps(out.Items, &items); err != nil {
		return nil, fmt.Errorf("store: decode old messages of %s: %w", userID, err)
	}
	expired := 0
	for i, item := range items {
		if item.EnteredAt.IsZero() {
			continue
		}
		if !item.EnteredAt.Before(before) {
			break
		}
		expired = i + 1
	}
	uids := make([]int64, expired)
	for i := range uids {
		uids[i] = items[i].UID
	}
	return uids, nil
}
