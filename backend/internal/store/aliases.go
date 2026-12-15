package store

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// PutAlias creates an alias or replaces its targets, and records the change
// in the domain's audit log in the same transaction. The domain must be
// hosted and not suspended (ErrNoSuchDomain), and an alias never takes over a mailbox's
// address (ErrAddressTaken). Duplicate targets are dropped. Whether a target
// may be on another domain is the caller's decision (it depends on the role).
// Errors name no address (ADR-013).
func (s *Store) PutAlias(ctx context.Context, by Actor, email string, targets []string) error {
	local, domain, err := splitAddress(email)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidAlias, err)
	}
	if err := by.validate(); err != nil {
		return err
	}
	targets = uniqueStrings(targets)
	if len(targets) == 0 || len(targets) > MaxAliasTargets {
		return fmt.Errorf("%w: needs 1 to %d targets, got %d", ErrInvalidAlias, MaxAliasTargets, len(targets))
	}
	for i, target := range targets {
		if _, _, err := splitAddress(target); err != nil {
			return fmt.Errorf("%w: target %d is not a valid address", ErrInvalidAlias, i+1)
		}
	}
	list, err := attributevalue.Marshal(targets)
	if err != nil {
		return fmt.Errorf("store: encode alias targets: %w", err)
	}
	address := map[string]types.AttributeValue{"PK": str("ADDR#" + email), "SK": str("#"), "type": str(string(routing.AddressAlias)), "targets": list}
	entry := map[string]types.AttributeValue{"PK": str(aliasPKPrefix + domain), "SK": str(local), "email": str(email), "targets": list}
	_, err = s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: &types.Put{
			TableName: aws.String(s.table), Item: address,
			ConditionExpression:       aws.String("attribute_not_exists(PK) OR #type = :alias"),
			ExpressionAttributeNames:  map[string]string{"#type": "type"},
			ExpressionAttributeValues: map[string]types.AttributeValue{":alias": str(string(routing.AddressAlias))},
		}},
		{ConditionCheck: s.domainHosted(domain)},
		{Put: &types.Put{TableName: aws.String(s.table), Item: entry}},
		{Put: s.auditPut(domain, by, AuditAliasPut, email, targets)},
	}})
	if cancellationCode(err, 0) == conditionFailed {
		return fmt.Errorf("%w: the address is a mailbox", ErrAddressTaken)
	}
	if cancellationCode(err, 1) == conditionFailed {
		return ErrNoSuchDomain
	}
	if err != nil {
		return fmt.Errorf("store: put alias: %w", err)
	}
	return nil
}

// ListAliases returns a domain's aliases, sorted by local part.
func (s *Store) ListAliases(ctx context.Context, domain string) ([]Alias, error) {
	if !validKeyPart(domain) {
		return nil, fmt.Errorf("%w: not a key-safe name", ErrInvalidDomain)
	}
	items, err := s.queryAll(ctx, aliasPKPrefix+domain, "")
	if err != nil {
		return nil, err
	}
	var entries []aliasEntry
	if err := attributevalue.UnmarshalListOfMaps(items, &entries); err != nil {
		return nil, fmt.Errorf("store: decode aliases: %w", err)
	}
	aliases := make([]Alias, len(entries))
	for i, e := range entries {
		aliases[i] = Alias(e)
	}
	return aliases, nil
}

// DeleteAlias removes an alias and its directory entry, and records the change
// in the domain's audit log, in one transaction. A missing alias, or an
// address that is a mailbox, is ErrNoSuchAlias.
func (s *Store) DeleteAlias(ctx context.Context, by Actor, email string) error {
	local, domain, err := splitAddress(email)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidAlias, err)
	}
	if err := by.validate(); err != nil {
		return err
	}
	_, err = s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Delete: &types.Delete{
			TableName: aws.String(s.table), Key: itemKey("ADDR#"+email, "#"),
			ConditionExpression:       aws.String("#type = :alias"),
			ExpressionAttributeNames:  map[string]string{"#type": "type"},
			ExpressionAttributeValues: map[string]types.AttributeValue{":alias": str(string(routing.AddressAlias))},
		}},
		{Delete: &types.Delete{TableName: aws.String(s.table), Key: itemKey(aliasPKPrefix+domain, local)}},
		{Put: s.auditPut(domain, by, AuditAliasDelete, email, nil)},
	}})
	if cancellationCode(err, 0) == conditionFailed {
		return ErrNoSuchAlias
	}
	if err != nil {
		return fmt.Errorf("store: delete alias: %w", err)
	}
	return nil
}
