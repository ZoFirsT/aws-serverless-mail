package store

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// forwardingSK is where the user forwards their mail, one of their settings (#23).
const forwardingSK = "SET#forwarding"

const (
	// forwardingCodeTTL is how long a confirmation code sent to the new
	// address stays good.
	forwardingCodeTTL = time.Hour
	// maxForwardingAttempts bounds the wrong codes before a new one is needed.
	maxForwardingAttempts = 5
)

// Forwarding is the address outside the platform that gets a copy of the
// user's mail. Mail is forwarded only once the address is Verified, by the
// code sent to it, so nobody can aim the platform's mail at someone else.
type Forwarding struct {
	Address  string
	Verified bool
	// Pending is true while a code waits to be entered.
	Pending   bool
	UpdatedAt time.Time
}

type forwardingItem struct {
	Address     string `dynamodbav:"address"`
	Verified    bool   `dynamodbav:"verified"`
	CodeHash    string `dynamodbav:"codeHash,omitempty"`
	CodeExpires int64  `dynamodbav:"codeExpires,omitempty"`
	Attempts    int    `dynamodbav:"attempts"`
	UpdatedAt   string `dynamodbav:"updatedAt"`
}

// codeHash keeps a confirmation code only as a hash, tied to its user.
func codeHash(userID, code string) string {
	sum := sha256.Sum256([]byte(userID + ":" + code))
	return hex.EncodeToString(sum[:])
}

func (s *Store) forwardingItem(ctx context.Context, userID string) (forwardingItem, bool, error) {
	var item forwardingItem
	found, err := s.get(ctx, "USR#"+userID, forwardingSK, &item)
	return item, found, err
}

// GetForwarding reads where the user forwards; a user who never set it has none.
func (s *Store) GetForwarding(ctx context.Context, userID string) (Forwarding, error) {
	if !validKeyPart(userID) {
		return Forwarding{}, ErrInvalidKey
	}
	item, found, err := s.forwardingItem(ctx, userID)
	if err != nil || !found {
		return Forwarding{}, err
	}
	f := Forwarding{Address: item.Address, Verified: item.Verified, Pending: item.CodeHash != "" && !item.Verified}
	if item.UpdatedAt != "" {
		if f.UpdatedAt, err = time.Parse(time.RFC3339Nano, item.UpdatedAt); err != nil {
			return Forwarding{}, fmt.Errorf("read forwarding time: %w", err)
		}
	}
	return f, nil
}

func (s *Store) putForwarding(ctx context.Context, userID string, item forwardingItem) error {
	av, err := attributevalue.MarshalMap(item)
	if err != nil {
		return fmt.Errorf("encode forwarding: %w", err)
	}
	for k, v := range itemKey("USR#"+userID, forwardingSK) {
		av[k] = v
	}
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: av}); err != nil {
		return fmt.Errorf("put forwarding: %w", err)
	}
	return nil
}

// StartForwarding sets a new address, not yet verified, with the code sent
// to it. Forwarding stops until the code is entered.
func (s *Store) StartForwarding(ctx context.Context, userID, address, code string) (Forwarding, error) {
	address = strings.ToLower(strings.TrimSpace(address))
	if !validKeyPart(userID) || !bareAddress(address) || code == "" {
		return Forwarding{}, ErrInvalidKey
	}
	now := s.now().UTC()
	item := forwardingItem{
		Address: address, CodeHash: codeHash(userID, code), CodeExpires: now.Add(forwardingCodeTTL).Unix(),
		UpdatedAt: now.Format(time.RFC3339Nano),
	}
	if err := s.putForwarding(ctx, userID, item); err != nil {
		return Forwarding{}, err
	}
	return Forwarding{Address: address, Pending: true, UpdatedAt: now}, nil
}

// VerifyForwarding says whether code confirms the pending address. Every
// try is counted first, atomically, so tries at once cannot pass
// maxForwardingAttempts; a right code is used up.
func (s *Store) VerifyForwarding(ctx context.Context, userID, code string) (bool, error) {
	if !validKeyPart(userID) {
		return false, ErrInvalidKey
	}
	key := itemKey("USR#"+userID, forwardingSK)
	counted, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:           aws.String(s.table),
		Key:                 key,
		UpdateExpression:    aws.String("ADD attempts :one"),
		ConditionExpression: aws.String("attribute_exists(codeHash) AND attempts < :max AND codeExpires > :now"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":one": num(1), ":max": num(maxForwardingAttempts), ":now": num(s.now().Unix()),
		},
		ReturnValues: types.ReturnValueAllNew,
	})
	switch {
	case isConditionFailed(err):
		return false, nil // no code waits, it expired, or it has had its tries
	case err != nil:
		return false, fmt.Errorf("count forwarding attempt: %w", err)
	}
	var item forwardingItem
	if err := attributevalue.UnmarshalMap(counted.Attributes, &item); err != nil {
		return false, fmt.Errorf("read forwarding: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(codeHash(userID, code)), []byte(item.CodeHash)) != 1 {
		return false, nil
	}
	// The code is used once: only while it is still the one stored.
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: key,
		UpdateExpression:          aws.String("SET verified = :yes, updatedAt = :now REMOVE codeHash, codeExpires"),
		ConditionExpression:       aws.String("codeHash = :hash"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":yes": &types.AttributeValueMemberBOOL{Value: true}, ":now": str(s.now().UTC().Format(time.RFC3339Nano)), ":hash": str(item.CodeHash)},
	})
	switch {
	case isConditionFailed(err):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("verify forwarding: %w", err)
	}
	return true, nil
}

// StopForwarding turns forwarding off and forgets the address.
func (s *Store) StopForwarding(ctx context.Context, userID string) error {
	if !validKeyPart(userID) {
		return ErrInvalidKey
	}
	return s.putForwarding(ctx, userID, forwardingItem{UpdatedAt: s.now().UTC().Format(time.RFC3339Nano)})
}

// CountForwardingStart counts one confirmation code sent for the user
// today and says whether it is within limit, so a user cannot keep sending
// codes to someone else's address, nor keep guessing with fresh tries.
func (s *Store) CountForwardingStart(ctx context.Context, userID string, limit int) (bool, error) {
	return s.countDaily(ctx, "FWS#", userID, limit)
}

// bareAddress is a plain lowercase address: no name, list or line break.
func bareAddress(address string) bool {
	parsed, err := mail.ParseAddress(address)
	return err == nil && parsed.Name == "" && parsed.Address == address && len(address) <= maxAddressBytes
}

// CountForward counts one forwarded copy for the user today and says
// whether it is within limit; like automatic replies, apart from the send
// limits.
func (s *Store) CountForward(ctx context.Context, userID string, limit int) (bool, error) {
	return s.countDaily(ctx, "FWC#", userID, limit)
}
