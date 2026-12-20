package store

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

// The user's settings that are one text each (SET#{name}). The API checks
// their length and characters; the store keeps what it is given.
const (
	signatureSK  = "SET#signature"
	senderNameSK = "SET#sender-name"
)

// Signature is the text added under each message the user writes (#18).
type Signature struct {
	Text string
	// UpdatedAt is zero for a user who never set one.
	UpdatedAt time.Time
}

type textItem struct {
	Text      string `dynamodbav:"text"`
	UpdatedAt string `dynamodbav:"updatedAt"`
}

// GetSignature reads the user's signature; a user without one gets an empty one.
func (s *Store) GetSignature(ctx context.Context, userID string) (Signature, error) {
	text, updated, err := s.getText(ctx, userID, signatureSK)
	return Signature{Text: text, UpdatedAt: updated}, err
}

// PutSignature replaces the user's signature; an empty text clears it.
func (s *Store) PutSignature(ctx context.Context, userID, text string) (Signature, error) {
	updated, err := s.putText(ctx, userID, signatureSK, text)
	if err != nil {
		return Signature{}, err
	}
	return Signature{Text: text, UpdatedAt: updated}, nil
}

// GetSenderName reads the name shown with the user's address on mail they
// send; it is empty for a user who set none.
func (s *Store) GetSenderName(ctx context.Context, userID string) (string, error) {
	name, _, err := s.getText(ctx, userID, senderNameSK)
	return name, err
}

// PutSenderName replaces the user's sender name; an empty one clears it.
func (s *Store) PutSenderName(ctx context.Context, userID, name string) error {
	_, err := s.putText(ctx, userID, senderNameSK, name)
	return err
}

func (s *Store) getText(ctx context.Context, userID, sk string) (string, time.Time, error) {
	if !validKeyPart(userID) {
		return "", time.Time{}, ErrInvalidKey
	}
	out, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.table),
		Key:            itemKey("USR#"+userID, sk),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("get %s: %w", sk, err)
	}
	if len(out.Item) == 0 {
		return "", time.Time{}, nil
	}
	var item textItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return "", time.Time{}, fmt.Errorf("read %s: %w", sk, err)
	}
	updated, err := time.Parse(time.RFC3339Nano, item.UpdatedAt)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("read %s time: %w", sk, err)
	}
	return item.Text, updated, nil
}

func (s *Store) putText(ctx context.Context, userID, sk, text string) (time.Time, error) {
	if !validKeyPart(userID) {
		return time.Time{}, ErrInvalidKey
	}
	updated := s.now().UTC()
	item := itemKey("USR#"+userID, sk)
	item["text"] = str(text)
	item["updatedAt"] = str(updated.Format(time.RFC3339Nano))
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return time.Time{}, fmt.Errorf("put %s: %w", sk, err)
	}
	return updated, nil
}
