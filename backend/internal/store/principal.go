package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

// ErrPrincipalConflict means the Cognito user is linked to another mailbox,
// the mailbox to another Cognito user, or the email is not the mailbox's.
var ErrPrincipalConflict = errors.New("store: principal conflicts with an existing link")

// ErrLastSuperAdmin refuses to lower the role of the only active super admin:
// nobody could add a domain or lift a suspension any more.
var ErrLastSuperAdmin = errors.New("store: the last active super admin keeps the role; give it to another mailbox first")

// principalItem is SUB#{cognitoSub}: the one read that tells the sign-in guard
// and the API who a signed-in person is (architecture section 8).
type principalItem struct {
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

// LinkPrincipal links a Cognito user to a mailbox: it writes SUB#{sub},
// records the sub on the user's #STATE and directory entry, and records the
// change in the audit log, in one transaction. It never changes
// the status of an existing principal (a new one is ACTIVE), and an empty role
// keeps the stored one. A mailbox has at most one Cognito user, a Cognito user
// at most one mailbox, and the email must be the mailbox's own
// (ErrPrincipalConflict), as it is for the Cognito user of a deleted mailbox;
// the mailbox must exist (ErrNoSuchUser). The super
// admin role is the operator's: an admin neither grants it nor changes a
// principal that has it, and the last one keeps it (ErrLastSuperAdmin).
func (s *Store) LinkPrincipal(ctx context.Context, by Actor, l auth.Link) error {
	if err := by.validate(); err != nil {
		return err
	}
	if err := l.Validate(); err != nil {
		return err
	}
	if _, _, err := splitAddress(l.Email); err != nil {
		return fmt.Errorf("%w: the email cannot be indexed: %w", auth.ErrInvalidPrincipal, err)
	}
	if err := s.checkLinkedRole(ctx, by, l); err != nil {
		return err
	}
	deleted, err := s.IsDeletedSignIn(ctx, l.Sub)
	if err != nil {
		return err
	}
	if deleted {
		return fmt.Errorf("%w: the Cognito user %s belonged to a deleted mailbox; delete it, then invite again", ErrPrincipalConflict, l.Sub)
	}
	err = s.transact(ctx, by, l.Domain, []types.TransactWriteItem{
		{Update: s.principalUpdate(by, l)},
		{Update: &types.Update{
			TableName:           aws.String(s.table),
			Key:                 itemKey("USR#"+l.UserID, "#STATE"),
			UpdateExpression:    aws.String("SET cognitoSub = :sub"),
			ConditionExpression: aws.String("attribute_exists(PK) AND email = :email AND (attribute_not_exists(cognitoSub) OR cognitoSub = :sub)"),
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":sub": str(l.Sub), ":email": str(l.Email),
			},
			ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
		}},
		{Update: s.directoryUpdate(l)},
		{Put: s.auditPut(l.Domain, by, AuditUserLink, l.Email, []string{"role=" + linkRole(l.Role)})},
	})
	return principalError(l, err)
}

// checkLinkedRole applies the rules on the super admin role that a condition
// on the principal cannot.
func (s *Store) checkLinkedRole(ctx context.Context, by Actor, l auth.Link) error {
	if l.Role == auth.RoleSuperAdmin && !by.system {
		return fmt.Errorf("%w: only the operator grants the super admin role", ErrActorNotAllowed)
	}
	if l.Role == "" || l.Role == auth.RoleSuperAdmin || !by.system {
		return nil
	}
	old, err := s.GetPrincipal(ctx, l.Sub)
	if err != nil {
		return fmt.Errorf("store: read the role of %s: %w", l.UserID, err)
	}
	if old == nil || old.Role != auth.RoleSuperAdmin || old.Status != auth.StatusActive {
		return nil
	}
	another, err := s.anotherSuperAdmin(ctx, l.UserID)
	if err != nil {
		return err
	}
	if !another {
		return ErrLastSuperAdmin
	}
	return nil
}

// anotherSuperAdmin reports whether a mailbox other than userID's has an
// active super admin. It reads every mailbox's entry, which only the operator
// CLI does, and only when it lowers a super admin.
func (s *Store) anotherSuperAdmin(ctx context.Context, userID string) (bool, error) {
	domains, err := s.ListDomains(ctx)
	if err != nil {
		return false, err
	}
	for _, d := range domains {
		for cursor, more := "", true; more; more = cursor != "" {
			page, err := s.ListUsers(ctx, d.Domain.Name, cursor, MaxUserPage)
			if err != nil {
				return false, err
			}
			for _, u := range page.Users {
				if u.UserID != userID && u.Role == auth.RoleSuperAdmin && u.Status == auth.StatusActive {
					return true, nil
				}
			}
			cursor = page.NextCursor
		}
	}
	return false, nil
}

// directoryUpdate records the sub on the mailbox's directory entry, so
// ListUsers finds the sign-in. It upserts, which also indexes a mailbox
// created before the directory index existed.
func (s *Store) directoryUpdate(l auth.Link) *types.Update {
	local, _, _ := strings.Cut(l.Email, "@")
	return &types.Update{
		TableName:        aws.String(s.table),
		Key:              itemKey(mailboxPKPrefix+l.Domain, local),
		UpdateExpression: aws.String("SET userId = :uid, email = :email, cognitoSub = :sub"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":uid": str(l.UserID), ":email": str(l.Email), ":sub": str(l.Sub),
		},
	}
}

// linkRole names the role a link sets for the audit log.
func linkRole(r auth.Role) string {
	if r == "" {
		return "unchanged"
	}
	return string(r)
}

// principalUpdate writes SUB#{sub}. It is an update, not a put, so the status
// and an unchanged role come from the stored item in the same write. Only the
// system changes a super admin's.
func (s *Store) principalUpdate(by Actor, l auth.Link) *types.Update {
	role, value := "#role = :role", l.Role
	if l.Role == "" {
		role, value = "#role = if_not_exists(#role, :role)", auth.RoleUser
	}
	existing := "userId = :uid AND attribute_exists(#status)"
	values := map[string]types.AttributeValue{
		":uid": str(l.UserID), ":email": str(l.Email), ":domain": str(l.Domain),
		":role": str(string(value)), ":active": str(string(auth.StatusActive)),
	}
	if !by.system {
		existing += " AND #role <> :super"
		values[":super"] = str(string(auth.RoleSuperAdmin))
	}
	return &types.Update{
		TableName:           aws.String(s.table),
		Key:                 itemKey("SUB#"+l.Sub, "#"),
		UpdateExpression:    aws.String("SET userId = :uid, email = :email, #domain = :domain, " + role + ", #status = if_not_exists(#status, :active)"),
		ConditionExpression: aws.String("attribute_not_exists(PK) OR (" + existing + ")"),
		// A stored item without a status stays denied until repaired.
		// domain, role and status are DynamoDB reserved words.
		ExpressionAttributeNames:  map[string]string{"#domain": "domain", "#role": "role", "#status": "status"},
		ExpressionAttributeValues: values,
	}
}

// principalError explains why the LinkPrincipal transaction failed. The
// messages carry IDs only, never email addresses (ADR-013).
func principalError(l auth.Link, err error) error {
	if err == nil {
		return nil
	}
	if cancellationCode(err, 0) == conditionFailed {
		return fmt.Errorf("%w: the Cognito user is linked to another mailbox, or is a super admin's", ErrPrincipalConflict)
	}
	if cancellationCode(err, 1) != conditionFailed {
		return fmt.Errorf("store: link principal for %s: %w", l.UserID, err)
	}
	var cancelled *types.TransactionCanceledException
	if !errors.As(err, &cancelled) || cancelled.CancellationReasons[1].Item == nil {
		return fmt.Errorf("%w: %s", ErrNoSuchUser, l.UserID)
	}
	var state struct {
		Email      string `dynamodbav:"email"`
		CognitoSub string `dynamodbav:"cognitoSub"`
	}
	if decodeErr := attributevalue.UnmarshalMap(cancelled.CancellationReasons[1].Item, &state); decodeErr != nil {
		return fmt.Errorf("store: decode state of %s: %w", l.UserID, decodeErr)
	}
	if state.Email != l.Email {
		return fmt.Errorf("%w: the address is not the one of mailbox %s", ErrPrincipalConflict, l.UserID)
	}
	return fmt.Errorf("%w: mailbox %s is linked to Cognito user %s; if that user was deleted and made again, "+
		"read the status and role of SUB#%s, delete that item, remove cognitoSub from USR#%s / #STATE, "+
		"then run `mailctl user invite --role <role> <email>` and re-apply a suspension if there was one",
		ErrPrincipalConflict, l.UserID, state.CognitoSub, state.CognitoSub, l.UserID)
}
