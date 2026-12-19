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

// movedAtAttr is when a message was last moved to another folder (MoveMessage).
const movedAtAttr = "movedAt"

// ListExpired returns the UIDs of up to limit messages that entered the folder
// before the given time, oldest first: the time of the move, or of arrival for
// a message that never moved. UIDs follow the order in which messages entered,
// so it stops at the first newer one and never reads the rest of the folder.
func (s *Store) ListExpired(ctx context.Context, userID, folder string, before time.Time, limit int32) ([]int64, error) {
	if err := validateMessageKey(userID, folder); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("%w: limit %d", ErrInvalidKey, limit)
	}
	names, projection := projectionOf([]string{"uid", "internalDate", movedAtAttr})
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
		UID          int64     `dynamodbav:"uid"`
		InternalDate time.Time `dynamodbav:"internalDate"`
		MovedAt      time.Time `dynamodbav:"movedAt"`
	}
	if err := attributevalue.UnmarshalListOfMaps(out.Items, &items); err != nil {
		return nil, fmt.Errorf("store: decode old messages of %s: %w", userID, err)
	}
	uids := make([]int64, 0, len(items))
	for _, item := range items {
		entered := item.MovedAt
		if entered.IsZero() {
			entered = item.InternalDate
		}
		// A message without any date is never old: deleting cannot be undone.
		if entered.IsZero() || !entered.Before(before) {
			break
		}
		uids = append(uids, item.UID)
	}
	return uids, nil
}
