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
	if !validKeyPart(userID) || sender == "" {
		return false, ErrInvalidKey
	}
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(sender))))
	now := s.now()
	item := itemKey("VAC#"+userID, hex.EncodeToString(sum[:]))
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
		return false, fmt.Errorf("claim auto-reply: %w", err)
	}
	return true, nil
}
