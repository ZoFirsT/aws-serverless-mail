package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// ErrSendInProgress means a send with the same idempotency key is still
// being queued.
var ErrSendInProgress = errors.New("store: a send with this key is in progress")

const (
	// sendKeyTTL is how long a key still answers with the message it sent:
	// long enough for any retry of a lost answer.
	sendKeyTTL = 24 * time.Hour
	// sendClaimTimeout is when a claim nobody finished counts as given up:
	// well past the send function's timeout.
	sendClaimTimeout = time.Minute

	sendPending = "pending"
	sendDone    = "done"
)

// SendClaim is what a send with an idempotency key (#18) may do: queue the
// message under ID, or, when Done, answer with the message queued before.
type SendClaim struct {
	ID        string
	MessageID string
	Done      bool
}

type sendKeyItem struct {
	ID        string `dynamodbav:"id"`
	MessageID string `dynamodbav:"messageId"`
	State     string `dynamodbav:"state"`
	ClaimedAt int64  `dynamodbav:"claimedAt"`
}

func sendKeyPK(userID, key string) (string, error) {
	if !validKeyPart(userID) || !validKeyPart(key) {
		return "", fmt.Errorf("%w: user and key must be non-empty and contain no '#'", ErrInvalidKey)
	}
	return "SNDK#" + userID, nil
}

// ClaimSend claims a user's idempotency key for a send. The first claim
// takes newID. A key whose send was queued answers with it (Done). A claim
// still running is refused with ErrSendInProgress, and one given up (its
// function stopped, or it was released after an error) is taken over with
// its own ID, so a retry queues the same message, which the sender sends
// only once.
func (s *Store) ClaimSend(ctx context.Context, userID, key, newID string) (SendClaim, error) {
	pk, err := sendKeyPK(userID, key)
	if err != nil {
		return SendClaim{}, err
	}
	if !validKeyPart(newID) {
		return SendClaim{}, fmt.Errorf("%w: outbound ID must be non-empty and contain no '#'", ErrInvalidKey)
	}
	now := s.now()
	_, err = s.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table),
		Item: map[string]types.AttributeValue{
			"PK": str(pk), "SK": str(key), "id": str(newID), "state": str(sendPending),
			"claimedAt": num(now.Unix()), "expiresAt": num(now.Add(sendKeyTTL).Unix()),
		},
		ConditionExpression: aws.String("attribute_not_exists(PK)"),
	})
	if err == nil {
		return SendClaim{ID: newID}, nil
	}
	if !isConditionFailed(err) {
		return SendClaim{}, fmt.Errorf("store: claim send key for user %s: %w", userID, err)
	}
	return s.claimHeldKey(ctx, pk, key, now)
}

// claimHeldKey answers a claim of a key someone claimed before.
func (s *Store) claimHeldKey(ctx context.Context, pk, key string, now time.Time) (SendClaim, error) {
	var held sendKeyItem
	found, err := s.get(ctx, pk, key, &held)
	switch {
	case err != nil:
		return SendClaim{}, err
	case !found:
		// It expired a moment ago: the caller may try again.
		return SendClaim{}, ErrSendInProgress
	case held.State == sendDone:
		return SendClaim{ID: held.ID, MessageID: held.MessageID, Done: true}, nil
	case now.Unix()-held.ClaimedAt <= int64(sendClaimTimeout/time.Second):
		return SendClaim{}, ErrSendInProgress
	}
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey(pk, key),
		UpdateExpression:         aws.String("SET claimedAt = :now"),
		ConditionExpression:      aws.String("#state = :pending AND claimedAt = :old"),
		ExpressionAttributeNames: map[string]string{"#state": "state"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":now": num(now.Unix()), ":pending": str(sendPending), ":old": num(held.ClaimedAt),
		},
	})
	switch {
	case isConditionFailed(err):
		// Another retry took it over first.
		return SendClaim{}, ErrSendInProgress
	case err != nil:
		return SendClaim{}, fmt.Errorf("store: take over send key: %w", err)
	}
	return SendClaim{ID: held.ID}, nil
}

// FinishSend records that the claimed send was queued as messageID.
func (s *Store) FinishSend(ctx context.Context, userID, key, messageID string) error {
	pk, err := sendKeyPK(userID, key)
	if err != nil {
		return err
	}
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey(pk, key),
		UpdateExpression:          aws.String("SET #state = :done, messageId = :mid"),
		ConditionExpression:       aws.String("attribute_exists(PK)"),
		ExpressionAttributeNames:  map[string]string{"#state": "state"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":done": str(sendDone), ":mid": str(messageID)},
	})
	if err != nil {
		return fmt.Errorf("store: finish send key for user %s: %w", userID, err)
	}
	return nil
}

// ReleaseSend gives up a claim whose send failed, so a retry may take it
// over at once. A finished send stays as it is.
func (s *Store) ReleaseSend(ctx context.Context, userID, key string) error {
	pk, err := sendKeyPK(userID, key)
	if err != nil {
		return err
	}
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey(pk, key),
		UpdateExpression:          aws.String("SET claimedAt = :zero"),
		ConditionExpression:       aws.String("#state = :pending"),
		ExpressionAttributeNames:  map[string]string{"#state": "state"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":zero": num(0), ":pending": str(sendPending)},
	})
	if err != nil && !isConditionFailed(err) {
		return fmt.Errorf("store: release send key for user %s: %w", userID, err)
	}
	return nil
}

func isConditionFailed(err error) bool {
	var failed *types.ConditionalCheckFailedException
	return errors.As(err, &failed)
}
