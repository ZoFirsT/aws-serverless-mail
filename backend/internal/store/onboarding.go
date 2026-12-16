package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// DomainCheckerActor is the audit log's actor for the domain checker's
// changes (#16): the one actor without a sign-in SetOnboardingStatus takes.
var DomainCheckerActor = Actor{UserID: "domain-checker"}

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

// SetOnboardingStatus moves a domain along onboarding: PENDING_DNS or
// VERIFYING to VERIFYING, ACTIVE or FAILED, and FAILED back to VERIFYING
// (check again), which starts the 72-hour clock again. The domain must
// still be in status from (ErrDomainChanged). A person must be a super
// admin; the domain checker acts with no Sub, and IAM limits it.
func (s *Store) SetOnboardingStatus(ctx context.Context, by Actor, name string, from, to routing.DomainStatus) error {
	if err := by.validate(); err != nil {
		return err
	}
	if by.Sub == "" && by != DomainCheckerActor {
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
