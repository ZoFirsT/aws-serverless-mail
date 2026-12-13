package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

// ErrPrincipalConflict means the Cognito user is linked to another mailbox,
// or the mailbox to another Cognito user.
var ErrPrincipalConflict = errors.New("store: principal conflicts with an existing link")

// principalItem is SUB#{cognitoSub}: the one read that tells the pre-auth
// trigger and the API who a signed-in person is (architecture section 8).
type principalItem struct {
	PK     string `dynamodbav:"PK"`
	SK     string `dynamodbav:"SK"`
	UserID string `dynamodbav:"userId"`
	Email  string `dynamodbav:"email"`
	Domain string `dynamodbav:"domain"`
	Role   string `dynamodbav:"role"`
	Status string `dynamodbav:"status"`
}

// GetPrincipal implements auth.Directory. A missing principal is nil, nil.
func (s *Store) GetPrincipal(ctx context.Context, sub string) (*auth.Principal, error) {
	var item principalItem
	found, err := s.get(ctx, "SUB#"+sub, "#", &item)
	if err != nil || !found {
		return nil, err
	}
	return &auth.Principal{
		Sub: sub, UserID: item.UserID, Email: item.Email, Domain: item.Domain,
		Role: auth.Role(item.Role), Status: auth.Status(item.Status),
	}, nil
}

// PutPrincipal links a Cognito user to a mailbox: it writes SUB#{sub} and
// records the sub on the user's #STATE in one transaction. Writing the same
// link again replaces the role and status. A mailbox has at most one Cognito
// user and a Cognito user at most one mailbox (ErrPrincipalConflict); the
// mailbox must exist (ErrNoSuchUser).
func (s *Store) PutPrincipal(ctx context.Context, p auth.Principal) error {
	if err := p.Validate(); err != nil {
		return err
	}
	item, err := attributevalue.MarshalMap(principalItem{
		PK: "SUB#" + p.Sub, SK: "#", UserID: p.UserID, Email: p.Email, Domain: p.Domain,
		Role: string(p.Role), Status: string(p.Status),
	})
	if err != nil {
		return fmt.Errorf("store: encode principal: %w", err)
	}
	_, err = s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: &types.Put{
			TableName:                 aws.String(s.table),
			Item:                      item,
			ConditionExpression:       aws.String("attribute_not_exists(PK) OR userId = :uid"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":uid": str(p.UserID)},
		}},
		{Update: &types.Update{
			TableName:                           aws.String(s.table),
			Key:                                 itemKey("USR#"+p.UserID, "#STATE"),
			UpdateExpression:                    aws.String("SET cognitoSub = :sub"),
			ConditionExpression:                 aws.String("attribute_exists(PK) AND (attribute_not_exists(cognitoSub) OR cognitoSub = :sub)"),
			ExpressionAttributeValues:           map[string]types.AttributeValue{":sub": str(p.Sub)},
			ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
		}},
	}})
	return principalError(p.UserID, err)
}

// principalError explains why the PutPrincipal transaction failed. The
// messages carry IDs only, never email addresses (ADR-013).
func principalError(userID string, err error) error {
	if err == nil {
		return nil
	}
	if cancellationCode(err, 0) == conditionFailed {
		return fmt.Errorf("%w: the Cognito user is linked to another mailbox", ErrPrincipalConflict)
	}
	if cancellationCode(err, 1) == conditionFailed {
		var cancelled *types.TransactionCanceledException
		if errors.As(err, &cancelled) && cancelled.CancellationReasons[1].Item != nil {
			return fmt.Errorf("%w: mailbox %s is linked to another Cognito user", ErrPrincipalConflict, userID)
		}
		return fmt.Errorf("%w: %s", ErrNoSuchUser, userID)
	}
	return fmt.Errorf("store: put principal for %s: %w", userID, err)
}
