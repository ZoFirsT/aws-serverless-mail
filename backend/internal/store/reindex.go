package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// Scanner is the DynamoDB call Reindex needs. Only the operator CLI scans,
// so it is not part of DB.
type Scanner interface {
	Scan(ctx context.Context, in *dynamodb.ScanInput, opts ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
}

// ReindexResult counts the directory entries Reindex created, and the
// addresses it could not index (a malformed address, an unknown type or a
// mailbox without a user ID).
type ReindexResult struct {
	Domains int
	Users   int
	Aliases int
	Skipped int
	// Moved counts legacy directory entries (DOM#/ALS# and DOM#/USR#) removed;
	// each is indexed again under ALS#{domain} or MBX#{domain}.
	Moved int
}

// scannedItem is any item Reindex reads: a domain #META, an ADDR# entry or
// a user's #STATE.
type scannedItem struct {
	PK         string   `dynamodbav:"PK"`
	SK         string   `dynamodbav:"SK"`
	Type       string   `dynamodbav:"type"`
	UserID     string   `dynamodbav:"userId"`
	Targets    []string `dynamodbav:"targets"`
	CognitoSub string   `dynamodbav:"cognitoSub"`
}

// Reindex adds the directory entries (domain registry, mailbox and alias
// entries) that data written before the index existed lacks, and moves alias
// and mailbox entries from their old place under DOM# to ALS# and MBX#. It scans the
// whole table once, so it is an operator task, and it only creates missing
// entries: running it again changes nothing.
func (s *Store) Reindex(ctx context.Context, scanner Scanner) (ReindexResult, error) {
	items, err := s.scanDirectory(ctx, scanner)
	if err != nil {
		return ReindexResult{}, err
	}
	subs := map[string]string{} // userId -> cognitoSub, from #STATE
	for _, it := range items {
		if it.SK == "#STATE" && it.CognitoSub != "" {
			userID, _ := strings.CutPrefix(it.PK, "USR#")
			subs[userID] = it.CognitoSub
		}
	}
	var result ReindexResult
	for _, it := range items {
		if strings.HasPrefix(it.PK, "DOM#") && (strings.HasPrefix(it.SK, legacyAliasPrefix) || strings.HasPrefix(it.SK, legacyUserPrefix)) {
			if err := s.deleteItem(ctx, it.PK, it.SK); err != nil {
				return result, err
			}
			result.Moved++
			continue
		}
		entry, counter := s.directoryEntry(it, subs, &result)
		if entry == nil {
			continue
		}
		created, err := s.putIfAbsent(ctx, entry)
		if err != nil {
			return result, err
		}
		if created {
			*counter++
		}
	}
	return result, nil
}

// directoryEntry returns the entry an item needs and the counter it adds to,
// or nil when the item needs none.
func (s *Store) directoryEntry(it scannedItem, subs map[string]string, result *ReindexResult) (map[string]types.AttributeValue, *int) {
	if it.SK == domainMetaSK {
		name, _ := strings.CutPrefix(it.PK, "DOM#")
		return itemKey(domainRegistryPK, name), &result.Domains
	}
	if it.SK != "#" {
		return nil, nil
	}
	email, _ := strings.CutPrefix(it.PK, "ADDR#")
	local, domain, err := splitAddress(email)
	if err != nil {
		result.Skipped++
		return nil, nil
	}
	switch routing.AddressType(it.Type) {
	case routing.AddressUser:
		if it.UserID == "" {
			result.Skipped++
			return nil, nil
		}
		entry := map[string]types.AttributeValue{"PK": str(mailboxPKPrefix + domain), "SK": str(local), "userId": str(it.UserID), "email": str(email)}
		if sub := subs[it.UserID]; sub != "" {
			entry["cognitoSub"] = str(sub)
		}
		return entry, &result.Users
	case routing.AddressAlias:
		targets := make([]types.AttributeValue, len(it.Targets))
		for i, t := range it.Targets {
			targets[i] = str(t)
		}
		return map[string]types.AttributeValue{"PK": str(aliasPKPrefix + domain), "SK": str(local), "email": str(email), "targets": &types.AttributeValueMemberL{Value: targets}}, &result.Aliases
	default:
		result.Skipped++
		return nil, nil
	}
}

func (s *Store) scanDirectory(ctx context.Context, scanner Scanner) ([]scannedItem, error) {
	in := &dynamodb.ScanInput{
		TableName:                aws.String(s.table),
		ConsistentRead:           aws.Bool(true),
		FilterExpression:         aws.String("begins_with(PK, :addr) OR (begins_with(PK, :dom) AND (SK = :meta OR begins_with(SK, :als) OR begins_with(SK, :usr))) OR (begins_with(PK, :usr) AND SK = :state)"),
		ProjectionExpression:     aws.String("PK, SK, #type, userId, targets, cognitoSub"),
		ExpressionAttributeNames: map[string]string{"#type": "type"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":addr": str("ADDR#"), ":dom": str("DOM#"), ":meta": str(domainMetaSK), ":usr": str("USR#"), ":state": str("#STATE"),
			":als": str(legacyAliasPrefix),
		},
	}
	var items []scannedItem
	for {
		out, err := scanner.Scan(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("store: scan the table: %w", err)
		}
		var page []scannedItem
		if err := attributevalue.UnmarshalListOfMaps(out.Items, &page); err != nil {
			return nil, fmt.Errorf("store: decode scanned items: %w", err)
		}
		items = append(items, page...)
		if out.LastEvaluatedKey == nil {
			return items, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

// deleteItem removes one item. The store's DB has no DeleteItem, so it is a
// transaction of one.
func (s *Store) deleteItem(ctx context.Context, pk, sk string) error {
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Delete: &types.Delete{TableName: aws.String(s.table), Key: itemKey(pk, sk)}},
	}})
	if err != nil {
		return fmt.Errorf("store: remove a legacy entry: %w", err)
	}
	return nil
}

// putIfAbsent writes item unless its key exists, and says whether it wrote.
func (s *Store) putIfAbsent(ctx context.Context, item map[string]types.AttributeValue) (bool, error) {
	_, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(PK)"),
	})
	var exists *types.ConditionalCheckFailedException
	if errors.As(err, &exists) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: index %s: %w", attrString(item, "PK"), err)
	}
	return true, nil
}
