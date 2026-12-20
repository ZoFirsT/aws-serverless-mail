package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

// Password recovery keeps its items in a partition of its own, RCV#{userID},
// so that the function that serves people who are not signed in may write
// there and nowhere near their mail.
const (
	recoveryPKPrefix = "RCV#"
	recoverySK       = "#ADDRESS"
	resetCodePrefix  = "CODE#"
)

// Recovery is the address outside the platform that gets the code for a
// forgotten password, once it is Verified by a code sent to it.
type Recovery struct {
	Address  string
	Verified bool
	// Pending is true while a code waits to be entered.
	Pending bool
	// Version changes with every new address and with every reset, so a reset
	// code made for an earlier one is good for nothing.
	Version string
}

type recoveryItem struct {
	Address     string `dynamodbav:"address"`
	Verified    bool   `dynamodbav:"verified"`
	CodeHash    string `dynamodbav:"codeHash,omitempty"`
	CodeExpires int64  `dynamodbav:"codeExpires,omitempty"`
	Attempts    int    `dynamodbav:"attempts"`
	Version     string `dynamodbav:"version"`
	UpdatedAt   string `dynamodbav:"updatedAt"`
}

func recoveryKey(userID string) map[string]types.AttributeValue {
	return itemKey(recoveryPKPrefix+userID, recoverySK)
}

// GetRecovery reads the user's recovery address; a user who never set one has none.
func (s *Store) GetRecovery(ctx context.Context, userID string) (Recovery, error) {
	if !validKeyPart(userID) {
		return Recovery{}, ErrInvalidKey
	}
	var item recoveryItem
	found, err := s.get(ctx, recoveryPKPrefix+userID, recoverySK, &item)
	if err != nil || !found {
		return Recovery{}, err
	}
	return Recovery{Address: item.Address, Verified: item.Verified, Pending: item.CodeHash != "" && !item.Verified, Version: item.Version}, nil
}

// StartRecovery sets a new recovery address, not yet verified, with the code
// sent to it. It replaces the address before, which no longer works.
func (s *Store) StartRecovery(ctx context.Context, userID, address, code string) (Recovery, error) {
	address = strings.ToLower(strings.TrimSpace(address))
	if !validKeyPart(userID) || !bareAddress(address) || code == "" {
		return Recovery{}, ErrInvalidKey
	}
	now := s.now().UTC()
	item := recoveryItem{
		Address: address, CodeHash: codeHash(userID, code), CodeExpires: now.Add(addressCodeTTL).Unix(),
		Version: s.newID(), UpdatedAt: now.Format(time.RFC3339Nano),
	}
	av, err := attributevalue.MarshalMap(item)
	if err != nil {
		return Recovery{}, fmt.Errorf("encode recovery: %w", err)
	}
	for k, v := range recoveryKey(userID) {
		av[k] = v
	}
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: av}); err != nil {
		return Recovery{}, fmt.Errorf("put recovery: %w", err)
	}
	return Recovery{Address: address, Pending: true, Version: item.Version}, nil
}

// VerifyRecovery says whether code confirms the pending address; a right
// code is used up.
func (s *Store) VerifyRecovery(ctx context.Context, userID, code string) (bool, error) {
	if !validKeyPart(userID) {
		return false, ErrInvalidKey
	}
	ok, err := s.confirmAddress(ctx, recoveryKey(userID), userID, code)
	if err != nil {
		return false, fmt.Errorf("verify recovery: %w", err)
	}
	return ok, nil
}

// RemoveRecovery forgets the user's recovery address.
func (s *Store) RemoveRecovery(ctx context.Context, userID string) error {
	if !validKeyPart(userID) {
		return ErrInvalidKey
	}
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Delete: &types.Delete{TableName: aws.String(s.table), Key: recoveryKey(userID)}},
	}})
	if err != nil {
		return fmt.Errorf("remove recovery: %w", err)
	}
	return nil
}

// CountRecoveryStart counts one code sent today to confirm a recovery
// address, and says whether it is within limit.
func (s *Store) CountRecoveryStart(ctx context.Context, userID string, limit int) (bool, error) {
	return s.countDaily(ctx, "RCVA#", userID, limit)
}

// CountResetCode counts one reset code sent today, and says whether it is
// within limit: anyone who knows the user's address can ask for one.
func (s *Store) CountResetCode(ctx context.Context, userID string, limit int) (bool, error) {
	return s.countDaily(ctx, "RCVP#", userID, limit)
}

// SignInOf returns the Cognito sub of a mailbox's sign-in: ErrNoSuchUser when
// there is no such mailbox, ErrNoSignIn when nobody can sign in to it.
func (s *Store) SignInOf(ctx context.Context, email string) (string, error) {
	entry, err := s.mailboxEntry(ctx, email)
	switch {
	case errors.Is(err, ErrInvalidEmail):
		return "", ErrNoSuchUser
	case err != nil:
		return "", err
	case entry.CognitoSub == "":
		return "", ErrNoSignIn
	}
	return entry.CognitoSub, nil
}

// resetCodeKey names a reset code by its hash, tied to the user and to the
// state of the recovery address it was sent to. A wrong code is then simply
// not there: no try is counted, so nobody can use up another's tries.
func resetCodeKey(userID string, r Recovery, code string) map[string]types.AttributeValue {
	sum := sha256.Sum256([]byte(strings.Join([]string{userID, r.Address, r.Version, code}, "\n")))
	return itemKey(recoveryPKPrefix+userID, resetCodePrefix+hex.EncodeToString(sum[:]))
}

// PutResetCode keeps a code for a forgotten password, sent to the verified
// recovery address r, for an hour.
func (s *Store) PutResetCode(ctx context.Context, userID string, r Recovery, code string) error {
	if !validKeyPart(userID) || !r.Verified || r.Address == "" || code == "" {
		return ErrInvalidKey
	}
	item := resetCodeKey(userID, r, code)
	item["expiresAt"] = num(s.now().Add(addressCodeTTL).Unix())
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("put a reset code: %w", err)
	}
	return nil
}

// RedeemResetCode says whether code lets p, whose recovery address was read
// as r, set a new password. In one transaction it checks that p is still
// active and r unchanged, uses the code up together with every other one sent
// to the user, and writes the audit entry; the caller changes Cognito only after.
func (s *Store) RedeemResetCode(ctx context.Context, p auth.Principal, r Recovery, code string) (bool, error) {
	if !validKeyPart(p.UserID) || !validKeyPart(p.Sub) || !r.Verified || code == "" {
		return false, ErrInvalidKey
	}
	key := resetCodeKey(p.UserID, r, code)
	// A wrong code ends here. Two transactions on the recovery item can cancel
	// each other, and that error would tell a stranger that the account exists.
	sent, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: key, ConsistentRead: aws.Bool(true)})
	if err != nil {
		return false, fmt.Errorf("read a reset code: %w", err)
	}
	if sent.Item == nil {
		return false, nil
	}
	by := Actor{UserID: p.UserID, Email: p.Email, Sub: p.Sub}
	_, err = s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Delete: &types.Delete{
			TableName: aws.String(s.table), Key: key,
			ConditionExpression:       aws.String("expiresAt > :now"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":now": num(s.now().Unix())},
		}},
		{Update: &types.Update{
			TableName: aws.String(s.table), Key: recoveryKey(p.UserID),
			UpdateExpression:         aws.String("SET #version = :next"),
			ConditionExpression:      aws.String("verified = :yes AND address = :address AND #version = :read"),
			ExpressionAttributeNames: map[string]string{"#version": "version"},
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":yes": &types.AttributeValueMemberBOOL{Value: true}, ":address": str(r.Address),
				":next": str(s.newID()), ":read": str(r.Version),
			},
		}},
		{ConditionCheck: &types.ConditionCheck{
			TableName: aws.String(s.table), Key: itemKey("SUB#"+p.Sub, "#"),
			ConditionExpression:       aws.String("userId = :uid AND #status = :active"),
			ExpressionAttributeNames:  map[string]string{"#status": "status"},
			ExpressionAttributeValues: map[string]types.AttributeValue{":uid": str(p.UserID), ":active": str(string(auth.StatusActive))},
		}},
		{Put: s.auditPut(p.Domain, by, AuditPasswordRecover, p.Email, nil)},
		// Whoever knew the old password may have turned notifications on.
		{Delete: &types.Delete{TableName: aws.String(s.table), Key: pushKey(p.UserID)}},
	}})
	switch {
	case err == nil:
		return true, nil
	case conflicted(err):
		return false, fmt.Errorf("%w: %w", ErrBusy, err)
	case cancellationCode(err, 0) == conditionFailed, cancellationCode(err, 1) == conditionFailed, cancellationCode(err, 2) == conditionFailed:
		return false, nil
	}
	return false, fmt.Errorf("redeem a reset code: %w", err)
}
