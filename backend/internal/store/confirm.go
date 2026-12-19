package store

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// An address outside the platform, for forwarding or for recovery, counts
// only once the code sent to it comes back.
const (
	// addressCodeTTL is how long a code sent to an address stays good.
	addressCodeTTL = time.Hour
	// maxAddressAttempts bounds the wrong codes before a new one is needed.
	maxAddressAttempts = 5
)

// codeHash keeps a code only as a hash, tied to its user. The code is random
// enough (internal/onetimecode) that nobody who reads the table can find it
// from the hash while it is good.
func codeHash(userID, code string) string {
	sum := sha256.Sum256([]byte(userID + ":" + code))
	return hex.EncodeToString(sum[:])
}

// confirmAddress says whether code confirms the address pending at key, and
// marks it verified. Every try is counted first, atomically, so tries at once
// cannot pass maxAddressAttempts; a right code is used up.
func (s *Store) confirmAddress(ctx context.Context, key map[string]types.AttributeValue, userID, code string) (bool, error) {
	counted, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:           aws.String(s.table),
		Key:                 key,
		UpdateExpression:    aws.String("ADD attempts :one"),
		ConditionExpression: aws.String("attribute_exists(codeHash) AND attempts < :max AND codeExpires > :now"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":one": num(1), ":max": num(maxAddressAttempts), ":now": num(s.now().Unix()),
		},
		ReturnValues: types.ReturnValueAllNew,
	})
	switch {
	case isConditionFailed(err):
		return false, nil // no code waits, it expired, or it has had its tries
	case err != nil:
		return false, fmt.Errorf("count the attempt: %w", err)
	}
	var pending struct {
		CodeHash string `dynamodbav:"codeHash"`
	}
	if err := attributevalue.UnmarshalMap(counted.Attributes, &pending); err != nil {
		return false, fmt.Errorf("read the pending code: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(codeHash(userID, code)), []byte(pending.CodeHash)) != 1 {
		return false, nil
	}
	// The code is used once: only while it is still the one stored.
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: key,
		UpdateExpression:    aws.String("SET verified = :yes, updatedAt = :now REMOVE codeHash, codeExpires"),
		ConditionExpression: aws.String("codeHash = :hash"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":yes": &types.AttributeValueMemberBOOL{Value: true}, ":now": str(s.now().UTC().Format(time.RFC3339Nano)), ":hash": str(pending.CodeHash),
		},
	})
	switch {
	case isConditionFailed(err):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("mark the address verified: %w", err)
	}
	return true, nil
}
