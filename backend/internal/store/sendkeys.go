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

var (
	// ErrSendInProgress means a send with the same idempotency key is still
	// being queued.
	ErrSendInProgress = errors.New("store: a send with this key is in progress")
	// ErrKeyReused means the idempotency key belongs to a different message.
	ErrKeyReused = errors.New("store: the idempotency key was used for another message")
)

const (
	// sendKeyTTL is how long a key still answers with the message it sent:
	// long enough for any retry of a lost answer.
	sendKeyTTL = 24 * time.Hour
	// sendClaimTimeout is when a claim nobody finished counts as given up:
	// well past the send function's timeout.
	sendClaimTimeout = time.Minute
	// claimTries puts a claim again when the key expired between the put
	// and the read.
	claimTries = 2

	sendPending = "pending"
	sendDone    = "done"
)

// SendClaim is what a send with an idempotency key (#18) may do: queue the
// message under ID, or, when Done, answer with the message queued before.
// Token fences the claim: only its holder may finish or release it.
type SendClaim struct {
	ID        string
	MessageID string
	Done      bool
	Token     int64
}

type sendKeyItem struct {
	ID          string `dynamodbav:"id"`
	MessageID   string `dynamodbav:"messageId"`
	State       string `dynamodbav:"state"`
	Fingerprint string `dynamodbav:"fingerprint"`
	ClaimedAt   int64  `dynamodbav:"claimedAt"`
	ExpiresAt   int64  `dynamodbav:"expiresAt"`
}

func sendKeyPK(userID, key string) (string, error) {
	if !validKeyPart(userID) || !validKeyPart(key) {
		return "", fmt.Errorf("%w: user and key must be non-empty and contain no '#'", ErrInvalidKey)
	}
	return "SNDK#" + userID, nil
}

// ClaimSend claims a user's idempotency key for the message whose
// fingerprint is given. The first claim takes newID. A key whose send was
// queued answers with it (Done); a claim still running is refused with
// ErrSendInProgress; one given up (its function stopped, or it was released
// after an error) is taken over with its own ID, so a retry queues the same
// message, which the sender sends only once. A key is never used for a
// message with another fingerprint (ErrKeyReused).
func (s *Store) ClaimSend(ctx context.Context, userID, key, newID, fingerprint string) (SendClaim, error) {
	pk, err := sendKeyPK(userID, key)
	if err != nil {
		return SendClaim{}, err
	}
	if !validKeyPart(newID) || fingerprint == "" {
		return SendClaim{}, fmt.Errorf("%w: outbound ID and fingerprint must be set, and the ID contain no '#'", ErrInvalidKey)
	}
	for range claimTries {
		now := s.now()
		claimed, err := s.putClaim(ctx, pk, key, newID, fingerprint, now, "attribute_not_exists(PK)", nil)
		if err != nil || claimed {
			return SendClaim{ID: newID, Token: now.Unix()}, err
		}
		var held sendKeyItem
		found, err := s.get(ctx, pk, key, &held)
		if err != nil {
			return SendClaim{}, err
		}
		if found {
			return s.claimHeldKey(ctx, pk, key, newID, fingerprint, held, now)
		}
	}
	return SendClaim{}, ErrSendInProgress
}

// putClaim writes a new claim if condition holds, and reports whether it did.
func (s *Store) putClaim(ctx context.Context, pk, key, id, fingerprint string, now time.Time,
	condition string, values map[string]types.AttributeValue) (bool, error) {
	_, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table),
		Item: map[string]types.AttributeValue{
			"PK": str(pk), "SK": str(key), "id": str(id), "state": str(sendPending), "fingerprint": str(fingerprint),
			"claimedAt": num(now.Unix()), "expiresAt": num(now.Add(sendKeyTTL).Unix()),
		},
		ConditionExpression:       aws.String(condition),
		ExpressionAttributeValues: values,
	})
	switch {
	case isConditionFailed(err):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("store: claim send key: %w", err)
	}
	return true, nil
}

// claimHeldKey answers a claim of a key claimed before.
func (s *Store) claimHeldKey(ctx context.Context, pk, key, newID, fingerprint string, held sendKeyItem, now time.Time) (SendClaim, error) {
	if held.ExpiresAt <= now.Unix() {
		// DynamoDB deletes expired items late: the key is new again.
		claimed, err := s.putClaim(ctx, pk, key, newID, fingerprint, now, "expiresAt = :old",
			map[string]types.AttributeValue{":old": num(held.ExpiresAt)})
		switch {
		case err != nil:
			return SendClaim{}, err
		case !claimed:
			return SendClaim{}, ErrSendInProgress
		}
		return SendClaim{ID: newID, Token: now.Unix()}, nil
	}
	switch {
	case held.Fingerprint != fingerprint:
		return SendClaim{}, ErrKeyReused
	case held.State == sendDone:
		return SendClaim{ID: held.ID, MessageID: held.MessageID, Done: true}, nil
	case now.Unix()-held.ClaimedAt <= int64(sendClaimTimeout/time.Second):
		return SendClaim{}, ErrSendInProgress
	}
	err := s.updateClaim(ctx, pk, key, "SET claimedAt = :now", "#state = :pending AND claimedAt = :old",
		map[string]types.AttributeValue{":now": num(now.Unix()), ":pending": str(sendPending), ":old": num(held.ClaimedAt)})
	if isConditionFailed(err) {
		// Another retry took it over first.
		return SendClaim{}, ErrSendInProgress
	}
	if err != nil {
		return SendClaim{}, err
	}
	return SendClaim{ID: held.ID, Token: now.Unix()}, nil
}

// FinishSend records that the claim with this token was queued as
// messageID. A claim taken over since is left to its new holder.
func (s *Store) FinishSend(ctx context.Context, userID, key string, token int64, messageID string) error {
	pk, err := sendKeyPK(userID, key)
	if err != nil {
		return err
	}
	err = s.updateClaim(ctx, pk, key, "SET #state = :done, messageId = :mid", "#state = :pending AND claimedAt = :token",
		map[string]types.AttributeValue{":done": str(sendDone), ":mid": str(messageID), ":pending": str(sendPending), ":token": num(token)})
	if err != nil {
		return fmt.Errorf("store: finish send key for user %s: %w", userID, err)
	}
	return nil
}

// ReleaseSend gives up the claim with this token after its send failed, so a
// retry may take it over at once. A finished send, or a claim taken over
// since, stays as it is.
func (s *Store) ReleaseSend(ctx context.Context, userID, key string, token int64) error {
	pk, err := sendKeyPK(userID, key)
	if err != nil {
		return err
	}
	err = s.updateClaim(ctx, pk, key, "SET claimedAt = :zero", "#state = :pending AND claimedAt = :token",
		map[string]types.AttributeValue{":zero": num(0), ":pending": str(sendPending), ":token": num(token)})
	if err != nil && !isConditionFailed(err) {
		return fmt.Errorf("store: release send key for user %s: %w", userID, err)
	}
	return nil
}

func (s *Store) updateClaim(ctx context.Context, pk, key, update, condition string, values map[string]types.AttributeValue) error {
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey(pk, key),
		UpdateExpression: aws.String(update), ConditionExpression: aws.String(condition),
		ExpressionAttributeNames:  map[string]string{"#state": "state"},
		ExpressionAttributeValues: values,
	})
	return err
}

func isConditionFailed(err error) bool {
	var failed *types.ConditionalCheckFailedException
	return errors.As(err, &failed)
}
