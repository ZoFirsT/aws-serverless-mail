package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// DomainCheckerActor is the audit log's actor for the domain checker's
// changes (#16): the one system actor SetOnboardingStatus takes.
func DomainCheckerActor() Actor { return SystemActor("domain-checker") }

// onboardingMoves are the status changes of domain onboarding (architecture
// section 6) that the domain checker, or a super admin's "check again", makes.
var onboardingMoves = map[routing.DomainStatus][]routing.DomainStatus{
	routing.DomainPendingDNS: {routing.DomainVerifying, routing.DomainActive, routing.DomainFailed},
	routing.DomainVerifying:  {routing.DomainActive, routing.DomainFailed},
	routing.DomainFailed:     {routing.DomainVerifying},
}

// MarkChecking records when the domain checker first looked at the domain
// and returns that time: the first call's, however often it is called.
func (s *Store) MarkChecking(ctx context.Context, name string, now time.Time) (time.Time, error) {
	out, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+name, domainMetaSK),
		UpdateExpression:          aws.String("SET checkingSince = if_not_exists(checkingSince, :now)"),
		ConditionExpression:       aws.String("attribute_exists(PK)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":now": str(now.UTC().Format(time.RFC3339))},
		ReturnValues:              types.ReturnValueUpdatedNew,
	})
	var failed *types.ConditionalCheckFailedException
	switch {
	case errors.As(err, &failed):
		return time.Time{}, ErrNoSuchDomain
	case err != nil:
		return time.Time{}, fmt.Errorf("store: mark checking: %w", err)
	}
	return parseTime(attrString(out.Attributes, "checkingSince")), nil
}

// DNSCheck is what one check found of the records a domain must publish:
// a state for each, by dnsrecords.Record.Key.
type DNSCheck struct {
	At     time.Time
	States map[string]dnsrecords.State
}

// Complete tells whether every record was in place.
func (c DNSCheck) Complete() bool {
	for _, state := range c.States {
		if state != dnsrecords.StateFound {
			return false
		}
	}
	return len(c.States) > 0
}

// dnsCheckItem is a DNSCheck as the domain's item keeps it; At is RFC 3339.
type dnsCheckItem struct {
	At     string                      `dynamodbav:"at"`
	States map[string]dnsrecords.State `dynamodbav:"states"`
}

func (item *dnsCheckItem) check() DNSCheck {
	if item == nil {
		return DNSCheck{}
	}
	return DNSCheck{At: parseTime(item.At), States: item.States}
}

// ClaimDNSCheck lets one check asked for by a person through per cooldown,
// whatever comes of it: true for the first call, false for those that follow
// too soon and for a domain that is not hosted.
func (s *Store) ClaimDNSCheck(ctx context.Context, name string, now time.Time, cooldown time.Duration) (bool, error) {
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+name, domainMetaSK),
		UpdateExpression:    aws.String("SET dnsCheckAsked = :now"),
		ConditionExpression: aws.String("attribute_exists(PK) AND (attribute_not_exists(dnsCheckAsked) OR dnsCheckAsked <= :before)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":now":    str(now.UTC().Format(time.RFC3339)),
			":before": str(now.Add(-cooldown).UTC().Format(time.RFC3339)),
		},
	})
	var failed *types.ConditionalCheckFailedException
	switch {
	case errors.As(err, &failed):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("store: claim a DNS check: %w", err)
	}
	return true, nil
}

// RecordDNSCheck stores what a check found, in place of the last check. It
// changes nothing else, and is not audited: it says what DNS has, not what
// someone did.
func (s *Store) RecordDNSCheck(ctx context.Context, name string, check DNSCheck) error {
	return s.recordCheck(ctx, name, "dnsCheck", dnsCheckItem{At: check.At.UTC().Format(time.RFC3339), States: check.States})
}

// recordCheck replaces one attribute of a hosted domain's item.
func (s *Store) recordCheck(ctx context.Context, name, attribute string, check any) error {
	value, err := attributevalue.Marshal(check)
	if err != nil {
		return fmt.Errorf("store: encode a check: %w", err)
	}
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+name, domainMetaSK),
		UpdateExpression:          aws.String("SET #check = :check"),
		ConditionExpression:       aws.String("attribute_exists(PK)"),
		ExpressionAttributeNames:  map[string]string{"#check": attribute},
		ExpressionAttributeValues: map[string]types.AttributeValue{":check": value},
	})
	var failed *types.ConditionalCheckFailedException
	switch {
	case errors.As(err, &failed):
		return ErrNoSuchDomain
	case err != nil:
		return fmt.Errorf("store: record a check: %w", err)
	}
	return nil
}

// SetOnboardingStatus moves a domain along onboarding: PENDING_DNS or
// VERIFYING to VERIFYING, ACTIVE or FAILED, and FAILED back to VERIFYING
// (check again), which starts the 72-hour clock again. The domain must
// still be in status from (ErrDomainChanged). A person must be a super
// admin; the domain checker is a system actor, and IAM limits it.
func (s *Store) SetOnboardingStatus(ctx context.Context, by Actor, name string, from, to routing.DomainStatus) error {
	if err := by.validate(); err != nil {
		return err
	}
	if by.system && by != DomainCheckerActor() {
		return ErrActorNotAllowed
	}
	if !onboardingMove(from, to) {
		return fmt.Errorf("%w: %s to %s is not an onboarding step", ErrInvalidChange, from, to)
	}
	expr := "SET #status = :to"
	if from == routing.DomainFailed {
		expr += " REMOVE checkingSince"
	}
	update := &types.Update{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+name, domainMetaSK),
		UpdateExpression:          aws.String(expr),
		ConditionExpression:       aws.String("attribute_exists(PK) AND #status = :from"),
		ExpressionAttributeNames:  map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":to": str(string(to)), ":from": str(string(from))},
	}
	items := []types.TransactWriteItem{
		{Update: update},
		{Put: s.auditPut(name, by, AuditDomainUpdate, name, []string{"status=" + string(to)})},
	}
	err := s.transactSuper(ctx, by, items)
	switch {
	case cancellationCode(err, 0) == conditionFailed:
		return ErrDomainChanged
	case err != nil:
		return fmt.Errorf("store: set onboarding status: %w", err)
	}
	return nil
}

func onboardingMove(from, to routing.DomainStatus) bool {
	return slices.Contains(onboardingMoves[from], to)
}
