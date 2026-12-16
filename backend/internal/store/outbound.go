package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// ErrSendLimit means a send would take the user or the domain past its
// daily limit of recipients.
var ErrSendLimit = errors.New("store: daily send limit reached")

// sendCounterTTL keeps a day's counter a day past its end, then DynamoDB
// deletes it.
const sendCounterTTL = 48 * time.Hour

// SendLimits caps the recipients one user, and one domain, may send to in a
// UTC day. They protect the shared SES account: one taken-over mailbox must
// not get SES sending suspended for every tenant.
type SendLimits struct {
	PerUser   int
	PerDomain int
}

// ParseSendLimits reads the daily recipient limits from their text (the
// environment): both must be positive, since a limit of 0 would stop all
// mail, and the domain's at least the user's.
func ParseSendLimits(perUser, perDomain string) (SendLimits, error) {
	user, errUser := strconv.Atoi(perUser)
	domain, errDomain := strconv.Atoi(perDomain)
	if errUser != nil || errDomain != nil || user < 1 || domain < user {
		return SendLimits{}, errors.New("SEND_LIMIT_PER_USER and SEND_LIMIT_PER_DOMAIN must be positive numbers, the domain's at least the user's")
	}
	return SendLimits{PerUser: user, PerDomain: domain}, nil
}

// CountSend adds n recipients to today's counters of the user and the domain,
// in one transaction, unless either would pass its limit; then nothing is
// counted and ErrSendLimit is returned.
func (s *Store) CountSend(ctx context.Context, userID, domain string, n int, limits SendLimits) error {
	if !validKeyPart(userID) || !validKeyPart(domain) || n < 1 {
		return fmt.Errorf("store: count send: invalid user %q, domain %q or count %d", userID, domain, n)
	}
	if n > limits.PerUser || n > limits.PerDomain {
		return ErrSendLimit
	}
	now := s.now().UTC()
	day := now.Format(time.DateOnly)
	expires := now.Add(sendCounterTTL).Unix()
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		s.sendCounter("SNDC#USR#"+userID, day, n, limits.PerUser, expires),
		s.sendCounter("SNDC#DOM#"+domain, day, n, limits.PerDomain, expires),
	}})
	if cancellationCode(err, 0) == conditionFailed || cancellationCode(err, 1) == conditionFailed {
		return ErrSendLimit
	}
	if err != nil {
		return fmt.Errorf("store: count send for user %s: %w", userID, err)
	}
	return nil
}

// sendCounter adds n to a day's counter if it stays within limit.
func (s *Store) sendCounter(pk, day string, n, limit int, expires int64) types.TransactWriteItem {
	return types.TransactWriteItem{Update: &types.Update{
		TableName:                aws.String(s.table),
		Key:                      itemKey(pk, day),
		UpdateExpression:         aws.String("ADD #count :n SET expiresAt = if_not_exists(expiresAt, :expires)"),
		ConditionExpression:      aws.String("attribute_not_exists(#count) OR #count <= :room"),
		ExpressionAttributeNames: map[string]string{"#count": "count"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":n": num(int64(n)), ":room": num(int64(limit - n)), ":expires": num(expires),
		},
	}}
}

// SentAs returns the SES message ID an outbound message was sent as, or ""
// if SES has not taken it yet. A retried send checks it first, so SES gets
// each message once.
func (s *Store) SentAs(ctx context.Context, id string) (string, error) {
	var item struct {
		SESMessageID string `dynamodbav:"sesMessageId"`
	}
	if _, err := s.get(ctx, "SNT#"+id, "#", &item); err != nil {
		return "", err
	}
	return item.SESMessageID, nil
}

// RefundSend gives back n recipients counted for a message that could not be
// queued. It is best effort: a lost refund only makes the limit stricter.
func (s *Store) RefundSend(ctx context.Context, userID, domain string, n int) error {
	if !validKeyPart(userID) || !validKeyPart(domain) || n < 1 {
		return fmt.Errorf("store: refund send: invalid user %q, domain %q or count %d", userID, domain, n)
	}
	now := s.now().UTC()
	day := now.Format(time.DateOnly)
	// A refund just after midnight lands on the new day; it still expires.
	values := map[string]types.AttributeValue{":minus": num(int64(-n)), ":expires": num(now.Add(sendCounterTTL).Unix())}
	expr := "ADD #count :minus SET expiresAt = if_not_exists(expiresAt, :expires)"
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		s.update(itemKey("SNDC#USR#"+userID, day), expr, map[string]string{"#count": "count"}, values),
		s.update(itemKey("SNDC#DOM#"+domain, day), expr, map[string]string{"#count": "count"}, values),
	}})
	if err != nil {
		return fmt.Errorf("store: refund send for user %s: %w", userID, err)
	}
	return nil
}
