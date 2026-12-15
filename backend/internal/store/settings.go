package store

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

// signatureSK is the user's signature, one of their settings (SET#{name}).
const signatureSK = "SET#signature"

// Signature is the text added under each message the user writes (#18).
// The API checks its length and characters; the store keeps what it is given.
type Signature struct {
	Text string
	// UpdatedAt is zero for a user who never set one.
	UpdatedAt time.Time
}

type signatureItem struct {
	Text      string `dynamodbav:"text"`
	UpdatedAt string `dynamodbav:"updatedAt"`
}

// GetSignature reads the user's signature; a user without one gets an empty one.
func (s *Store) GetSignature(ctx context.Context, userID string) (Signature, error) {
	if !validKeyPart(userID) {
		return Signature{}, ErrInvalidKey
	}
	out, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.table),
		Key:            itemKey("USR#"+userID, signatureSK),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return Signature{}, fmt.Errorf("get signature: %w", err)
	}
	if len(out.Item) == 0 {
		return Signature{}, nil
	}
	var item signatureItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return Signature{}, fmt.Errorf("read signature: %w", err)
	}
	updated, err := time.Parse(time.RFC3339Nano, item.UpdatedAt)
	if err != nil {
		return Signature{}, fmt.Errorf("read signature time: %w", err)
	}
	return Signature{Text: item.Text, UpdatedAt: updated}, nil
}

// PutSignature replaces the user's signature; an empty text clears it.
func (s *Store) PutSignature(ctx context.Context, userID, text string) (Signature, error) {
	if !validKeyPart(userID) {
		return Signature{}, ErrInvalidKey
	}
	saved := Signature{Text: text, UpdatedAt: s.now().UTC()}
	item := itemKey("USR#"+userID, signatureSK)
	item["text"] = str(text)
	item["updatedAt"] = str(saved.UpdatedAt.Format(time.RFC3339Nano))
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return Signature{}, fmt.Errorf("put signature: %w", err)
	}
	return saved, nil
}
