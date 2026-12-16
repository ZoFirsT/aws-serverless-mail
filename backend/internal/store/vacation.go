package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// vacationSK is the user's automatic reply, one of their settings (#23).
const vacationSK = "SET#vacation"

// Vacation is the user's automatic reply while away. The API checks the
// lengths and dates; the store keeps what it is given. A zero Start or End is
// no bound on that side.
type Vacation struct {
	Enabled bool
	Subject string
	Text    string
	Start   time.Time
	End     time.Time
	// UpdatedAt is zero for a user who never set one.
	UpdatedAt time.Time
}

// ActiveAt says whether the reply is on at t.
func (v Vacation) ActiveAt(t time.Time) bool {
	return v.Enabled && (v.Start.IsZero() || !t.Before(v.Start)) && (v.End.IsZero() || t.Before(v.End))
}

type vacationItem struct {
	Enabled   bool   `dynamodbav:"enabled"`
	Subject   string `dynamodbav:"subject"`
	Text      string `dynamodbav:"text"`
	Start     string `dynamodbav:"start,omitempty"`
	End       string `dynamodbav:"end,omitempty"`
	UpdatedAt string `dynamodbav:"updatedAt"`
}

// GetVacation reads the user's automatic reply; a user without one has it off.
func (s *Store) GetVacation(ctx context.Context, userID string) (Vacation, error) {
	if !validKeyPart(userID) {
		return Vacation{}, ErrInvalidKey
	}
	var item vacationItem
	found, err := s.get(ctx, "USR#"+userID, vacationSK, &item)
	if err != nil || !found {
		return Vacation{}, err
	}
	v := Vacation{Enabled: item.Enabled, Subject: item.Subject, Text: item.Text}
	for _, field := range []struct {
		raw  string
		into *time.Time
	}{{item.Start, &v.Start}, {item.End, &v.End}, {item.UpdatedAt, &v.UpdatedAt}} {
		if field.raw == "" {
			continue
		}
		if *field.into, err = time.Parse(time.RFC3339Nano, field.raw); err != nil {
			return Vacation{}, fmt.Errorf("read vacation time: %w", err)
		}
	}
	return v, nil
}

// PutVacation replaces the user's automatic reply.
func (s *Store) PutVacation(ctx context.Context, userID string, v Vacation) (Vacation, error) {
	if !validKeyPart(userID) {
		return Vacation{}, ErrInvalidKey
	}
	v.UpdatedAt = s.now().UTC()
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339Nano)
	}
	item, err := attributevalue.MarshalMap(vacationItem{
		Enabled: v.Enabled, Subject: v.Subject, Text: v.Text,
		Start: stamp(v.Start), End: stamp(v.End), UpdatedAt: stamp(v.UpdatedAt),
	})
	if err != nil {
		return Vacation{}, fmt.Errorf("encode vacation: %w", err)
	}
	for k, val := range itemKey("USR#"+userID, vacationSK) {
		item[k] = val
	}
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return Vacation{}, fmt.Errorf("put vacation: %w", err)
	}
	return v, nil
}

// ClaimAutoReply says whether the user may answer sender now: true at most
// once per window for each sender (RFC 3834 asks for days between replies).
// The sender is kept only as a hash. A claim whose window has passed is
// taken over before TTL removes it.
func (s *Store) ClaimAutoReply(ctx context.Context, userID, sender string, window time.Duration) (bool, error) {
	return s.claimOnce(ctx, "VAC#", userID, sender, window)
}

// ClaimForward says whether the user's copy of a message (by its
// Message-ID) may be forwarded: once per window, so a copy that comes back
// with the loop marker stripped is not forwarded again (#23).
func (s *Store) ClaimForward(ctx context.Context, userID, messageKey string, window time.Duration) (bool, error) {
	return s.claimOnce(ctx, "FWD#", userID, messageKey, window)
}

// ReleaseForward gives back a claim whose copy was not queued.
func (s *Store) ReleaseForward(ctx context.Context, userID, messageKey string) error {
	return s.releaseOnce(ctx, "FWD#", userID, messageKey)
}

// claimOnce takes a once-per-window claim of a kind (its key prefix) on a
// value, kept as a hash. A claim whose window has passed is taken over
// before TTL removes it.
func (s *Store) claimOnce(ctx context.Context, prefix, userID, value string, window time.Duration) (bool, error) {
	if !validKeyPart(userID) || value == "" {
		return false, ErrInvalidKey
	}
	now := s.now()
	item := itemKey(prefix+userID, senderKey(value))
	item["expiresAt"] = num(now.Add(window).Unix())
	_, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:                 aws.String(s.table),
		Item:                      item,
		ConditionExpression:       aws.String("attribute_not_exists(PK) OR expiresAt <= :now"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":now": num(now.Unix())},
	})
	switch {
	case isConditionFailed(err):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("claim %s: %w", strings.TrimSuffix(prefix, "#"), err)
	}
	return true, nil
}

// senderKey keeps a sender as a hash, not an address.
func senderKey(sender string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(sender))))
	return hex.EncodeToString(sum[:])
}

// ReleaseAutoReply gives back a claim whose reply was not sent, so the sender
// may be answered next time: the claim expires now, and TTL removes it.
func (s *Store) ReleaseAutoReply(ctx context.Context, userID, sender string) error {
	return s.releaseOnce(ctx, "VAC#", userID, sender)
}

func (s *Store) releaseOnce(ctx context.Context, prefix, userID, value string) error {
	if !validKeyPart(userID) || value == "" {
		return ErrInvalidKey
	}
	if _, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       itemKey(prefix+userID, senderKey(value)),
		UpdateExpression:          aws.String("SET expiresAt = :gone"),
		ConditionExpression:       aws.String("attribute_exists(PK)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":gone": num(0)},
	}); err != nil && !isConditionFailed(err) {
		return fmt.Errorf("release %s: %w", strings.TrimSuffix(prefix, "#"), err)
	}
	return nil
}

// dailyCountTTL keeps a day's count a little past the day.
const dailyCountTTL = 48 * time.Hour

// CountAutoReply counts one automatic reply for the user today (UTC) and
// says whether it is within limit. It is apart from the send limits, so
// mail that triggers replies cannot use up what the user may send (#23).
func (s *Store) CountAutoReply(ctx context.Context, userID string, limit int) (bool, error) {
	return s.countDaily(ctx, "ARC#", userID, limit)
}

// countDaily counts one event of a kind (its key prefix) for the user today
// (UTC) and says whether it is within limit.
func (s *Store) countDaily(ctx context.Context, prefix, userID string, limit int) (bool, error) {
	if !validKeyPart(userID) || limit < 1 {
		return false, ErrInvalidKey
	}
	now := s.now().UTC()
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                aws.String(s.table),
		Key:                      itemKey(prefix+userID, now.Format(time.DateOnly)),
		UpdateExpression:         aws.String("ADD #n :one SET expiresAt = if_not_exists(expiresAt, :expires)"),
		ConditionExpression:      aws.String("attribute_not_exists(#n) OR #n < :limit"),
		ExpressionAttributeNames: map[string]string{"#n": "n"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":one": num(1), ":limit": num(int64(limit)), ":expires": num(now.Add(dailyCountTTL).Unix()),
		},
	})
	switch {
	case isConditionFailed(err):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("count %s: %w", strings.TrimSuffix(prefix, "#"), err)
	}
	return true, nil
}
