package store

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

// RecordReset writes the audit entry of a password or authenticator reset
// (AuditPasswordReset, AuditTotpReset) and checks, in the same transaction,
// that the actor may make it and that the target's role is still expectRole.
// It also forgets the user's recovery address and the devices that show their
// new mail: an admin resets the sign-in of someone who lost access to it, or
// whose account someone else got into, who may then have set them. The user
// sets them again once signed in.
// The caller changes Cognito only after it succeeds, so no reset goes
// unrecorded; an entry whose Cognito call then failed is a reset that was tried.
func (s *Store) RecordReset(ctx context.Context, by Actor, email, action string, expectRole auth.Role) error {
	if err := by.validate(); err != nil {
		return err
	}
	if action != AuditPasswordReset && action != AuditTotpReset {
		return fmt.Errorf("%w: %q is not a reset", ErrInvalidChange, action)
	}
	if !expectRole.Valid() || expectRole == auth.RoleSuperAdmin {
		return fmt.Errorf("%w: a super admin's sign-in is not reset here", ErrInvalidChange)
	}
	entry, err := s.mailboxEntry(ctx, email)
	if err != nil {
		return err
	}
	if entry.CognitoSub == "" {
		return ErrNoSignIn
	}
	if by.Sub == entry.CognitoSub {
		return fmt.Errorf("%w: an admin cannot reset its own sign-in", ErrInvalidChange)
	}
	_, domain, _ := splitAddress(email)
	err = s.transact(ctx, by, domain, []types.TransactWriteItem{
		{ConditionCheck: &types.ConditionCheck{
			TableName: aws.String(s.table), Key: itemKey("SUB#"+entry.CognitoSub, "#"),
			ConditionExpression:      aws.String("userId = :uid AND #domain = :domain AND #role = :expect"),
			ExpressionAttributeNames: map[string]string{"#domain": "domain", "#role": "role"},
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":uid": str(entry.UserID), ":domain": str(domain), ":expect": str(string(expectRole)),
			},
		}},
		{Put: s.auditPut(domain, by, action, email, nil)},
		{Delete: &types.Delete{TableName: aws.String(s.table), Key: recoveryKey(entry.UserID)}},
		{Delete: &types.Delete{TableName: aws.String(s.table), Key: pushKey(entry.UserID)}},
	})
	if cancellationCode(err, 0) == conditionFailed {
		return ErrUserChanged
	}
	if err != nil {
		return fmt.Errorf("store: record a reset for %s: %w", entry.UserID, err)
	}
	return nil
}
