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
	Pending bool
	// Stopped says why the platform turned forwarding to Address off; empty
	// when it did not.
	Stopped   ForwardingStop
	UpdatedAt time.Time
}

// ForwardingStop is why the platform turned a user's forwarding off.
type ForwardingStop string

// The reasons, told by SES's events of the copies (internal/sesevents).
const (
	// ForwardingRefused: the address does not exist or takes no mail.
	ForwardingRefused ForwardingStop = "refused"
	// ForwardingComplained: a copy was reported there as spam.
	ForwardingComplained ForwardingStop = "complained"
)

type forwardingItem struct {
	Address     string         `dynamodbav:"address"`
	Verified    bool           `dynamodbav:"verified"`
	CodeHash    string         `dynamodbav:"codeHash,omitempty"`
	CodeExpires int64          `dynamodbav:"codeExpires,omitempty"`
	Attempts    int            `dynamodbav:"attempts"`
	Stopped     ForwardingStop `dynamodbav:"stopped,omitempty"`
	UpdatedAt   string         `dynamodbav:"updatedAt"`
}

func (i forwardingItem) forwarding() (Forwarding, error) {
	f := Forwarding{Address: i.Address, Verified: i.Verified, Pending: i.CodeHash != "" && !i.Verified, Stopped: i.Stopped}
	if i.UpdatedAt == "" {
		return f, nil
	}
	var err error
	if f.UpdatedAt, err = time.Parse(time.RFC3339Nano, i.UpdatedAt); err != nil {
		return Forwarding{}, fmt.Errorf("read forwarding time: %w", err)
	}
	return f, nil
}

// codeHash keeps a confirmation code only as a hash, tied to its user. The
// code is random enough (internal/onetimecode) that nobody who reads the
// table can find it from the hash while it is good.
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
	return item.forwarding()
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

// StopForwardingTo turns the user's forwarding off because address no longer
// takes the copies, and keeps the address with the reason, for the settings
// to show. sentAt is when the copy that failed was sent: an address confirmed
// after that stays on, and so does any other address. It returns the stop, the
// same one for every later copy that fails, and whether there is one.
func (s *Store) StopForwardingTo(ctx context.Context, userID, address string, sentAt time.Time, why ForwardingStop) (Forwarding, bool, error) {
	if !validKeyPart(userID) || why == "" {
		return Forwarding{}, false, ErrInvalidKey
	}
	item, found, err := s.forwardingItem(ctx, userID)
	if err != nil || !found {
		return Forwarding{}, false, err
	}
	current, err := item.forwarding()
	switch {
	case err != nil:
		return Forwarding{}, false, err
	case !strings.EqualFold(item.Address, address):
		return Forwarding{}, false, nil
	case item.Stopped != "":
		return current, true, nil
	case !item.Verified || current.UpdatedAt.After(sentAt):
		return Forwarding{}, false, nil
	}
	stopped := forwardingItem{Address: item.Address, Stopped: why, UpdatedAt: s.now().UTC().Format(time.RFC3339Nano)}
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey("USR#"+userID, forwardingSK),
		UpdateExpression: aws.String("SET verified = :no, stopped = :why, updatedAt = :now"),
		// Only what was read: the user may just have changed the address.
		ConditionExpression: aws.String("verified = :yes AND updatedAt = :read"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":no": &types.AttributeValueMemberBOOL{Value: false}, ":yes": &types.AttributeValueMemberBOOL{Value: true},
			":why": str(string(why)), ":now": str(stopped.UpdatedAt), ":read": str(item.UpdatedAt),
		},
	})
	switch {
	case isConditionFailed(err):
		return Forwarding{}, false, nil
	case err != nil:
		return Forwarding{}, false, fmt.Errorf("stop forwarding: %w", err)
	}
	current, err = stopped.forwarding()
	return current, err == nil, err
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

// RefundForward gives back one counted copy that was not queued. Just after
// midnight there may be nothing to give back: the new day starts at none.
func (s *Store) RefundForward(ctx context.Context, userID string) error {
	if !validKeyPart(userID) {
		return ErrInvalidKey
	}
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey("FWC#"+userID, s.now().UTC().Format(time.DateOnly)),
		UpdateExpression: aws.String("ADD #n :minus"), ConditionExpression: aws.String("#n > :zero"),
		ExpressionAttributeNames:  map[string]string{"#n": "n"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":minus": num(-1), ":zero": num(0)},
	})
	if err != nil && !isConditionFailed(err) {
		return fmt.Errorf("refund FWC: %w", err)
	}
	return nil
}
