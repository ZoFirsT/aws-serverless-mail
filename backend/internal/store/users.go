package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

var (
	// ErrNoSignIn means a role or status change targets a mailbox that has
	// no Cognito user yet.
	ErrNoSignIn = errors.New("store: the mailbox has no sign-in")
	// ErrUserChanged means the mailbox or its principal changed since the
	// caller read it (another role, or a sign-in for another mailbox).
	ErrUserChanged = errors.New("store: the user changed since it was read")
	// ErrInvalidChange rejects an empty or malformed UserChange.
	ErrInvalidChange = errors.New("store: invalid user change")
)

// UserChange is what UpdateUser changes; a zero field keeps the stored value.
type UserChange struct {
	Role       auth.Role
	Status     auth.Status
	QuotaBytes *int64
	// ExpectRole is the role the caller saw and judged. A role or status
	// change needs it, and fails with ErrUserChanged if the role differs now.
	ExpectRole auth.Role
}

func (c UserChange) touchesPrincipal() bool { return c.Role != "" || c.Status != "" }

func (c UserChange) validate() error {
	switch {
	case !c.touchesPrincipal() && c.QuotaBytes == nil:
		return fmt.Errorf("%w: nothing to change", ErrInvalidChange)
	case c.Role != "" && !c.Role.Valid():
		return fmt.Errorf("%w: role %q", ErrInvalidChange, c.Role)
	case c.Role == auth.RoleSuperAdmin || (c.touchesPrincipal() && c.ExpectRole == auth.RoleSuperAdmin):
		// The super admin role is the operator's (mailctl), never an admin's change.
		return fmt.Errorf("%w: the super admin role is not changed here", ErrInvalidChange)
	case c.Status != "" && c.Status != auth.StatusActive && c.Status != auth.StatusSuspended:
		return fmt.Errorf("%w: status %q", ErrInvalidChange, c.Status)
	case c.touchesPrincipal() && !c.ExpectRole.Valid():
		return fmt.Errorf("%w: a role or status change needs the role it expects", ErrInvalidChange)
	case c.QuotaBytes != nil && *c.QuotaBytes < 0:
		return fmt.Errorf("%w: negative quota", ErrInvalidChange)
	}
	return nil
}

// detail lists the change for the audit log.
func (c UserChange) detail() []string {
	var out []string
	if c.Role != "" {
		out = append(out, "role="+string(c.Role))
	}
	if c.Status != "" {
		out = append(out, "status="+string(c.Status))
	}
	if c.QuotaBytes != nil {
		out = append(out, "quotaBytes="+strconv.FormatInt(*c.QuotaBytes, 10))
	}
	return out
}

// GetUser returns one mailbox as ListUsers shows it, read consistently.
func (s *Store) GetUser(ctx context.Context, email string) (UserSummary, error) {
	entry, err := s.mailboxEntry(ctx, email)
	if err != nil {
		return UserSummary{}, err
	}
	users, err := s.summarize(ctx, []userEntry{entry})
	if err != nil {
		return UserSummary{}, err
	}
	return users[0], nil
}

// UpdateUser changes a mailbox's role, status or quota, with an audit entry,
// in one transaction. The role and status live on the principal (SUB#), so
// changing them needs a sign-in (ErrNoSignIn). A suspension is also copied to
// the address (ADDR#). A quota needs a super admin.
func (s *Store) UpdateUser(ctx context.Context, by Actor, email string, c UserChange) error {
	if err := by.validate(); err != nil {
		return err
	}
	if err := c.validate(); err != nil {
		return err
	}
	entry, err := s.mailboxEntry(ctx, email)
	if err != nil {
		return err
	}
	if c.touchesPrincipal() && entry.CognitoSub == "" {
		return ErrNoSignIn
	}
	if c.touchesPrincipal() && by.Sub == entry.CognitoSub {
		return fmt.Errorf("%w: an admin cannot change its own role or status", ErrInvalidChange)
	}
	_, domain, _ := splitAddress(email)
	var items []types.TransactWriteItem
	if c.touchesPrincipal() {
		items = append(items, types.TransactWriteItem{Update: s.principalChange(entry, domain, c)})
	}
	if c.Status != "" {
		items = append(items, types.TransactWriteItem{Update: s.addressSuspension(entry, c.Status)})
	}
	if c.QuotaBytes != nil {
		items = append(items, types.TransactWriteItem{Update: &types.Update{
			TableName: aws.String(s.table), Key: itemKey("USR#"+entry.UserID, "#STATE"),
			UpdateExpression:          aws.String("SET quotaBytes = :quota"),
			ConditionExpression:       aws.String("email = :email"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":quota": num(*c.QuotaBytes), ":email": str(email)},
		}})
	}
	items = append(items, types.TransactWriteItem{Put: s.auditPut(domain, by, AuditUserUpdate, email, c.detail())})
	check := s.actorCheck(by, domain)
	if c.QuotaBytes != nil {
		check = s.superCheck(by)
	}
	err = s.transactChecked(ctx, by, check, items)
	for i := range len(items) - 1 {
		if cancellationCode(err, i) == conditionFailed {
			return ErrUserChanged
		}
	}
	if err != nil {
		return fmt.Errorf("store: update user %s: %w", entry.UserID, err)
	}
	return nil
}

// principalChange sets the role and status on SUB#, only while the principal
// still belongs to this mailbox and domain and has the role the caller saw.
func (s *Store) principalChange(entry userEntry, domain string, c UserChange) *types.Update {
	var set []string
	names := map[string]string{"#domain": "domain", "#role": "role"}
	values := map[string]types.AttributeValue{
		":uid": str(entry.UserID), ":domain": str(domain), ":expect": str(string(c.ExpectRole)),
	}
	if c.Role != "" {
		set, values[":role"] = append(set, "#role = :role"), str(string(c.Role))
	}
	if c.Status != "" {
		set, values[":status"], names["#status"] = append(set, "#status = :status"), str(string(c.Status)), "status"
	}
	return &types.Update{
		TableName: aws.String(s.table), Key: itemKey("SUB#"+entry.CognitoSub, "#"),
		// DynamoDB refuses a name the expressions do not use, so #status is
		// declared only when the status changes.
		UpdateExpression:          aws.String("SET " + strings.Join(set, ", ")),
		ConditionExpression:       aws.String("userId = :uid AND #domain = :domain AND #role = :expect"),
		ExpressionAttributeNames:  names,
		ExpressionAttributeValues: values,
	}
}

// addressSuspension copies the status to the user's address, which everything
// that sends for a user reads (outbound.MaySendAs, newmail.Offers).
func (s *Store) addressSuspension(entry userEntry, status auth.Status) *types.Update {
	u := &types.Update{
		TableName: aws.String(s.table), Key: itemKey("ADDR#"+entry.Email, "#"),
		UpdateExpression:          aws.String("REMOVE suspended"),
		ConditionExpression:       aws.String("userId = :uid"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":uid": str(entry.UserID)},
	}
	if status == auth.StatusSuspended {
		u.UpdateExpression = aws.String("SET suspended = :suspended")
		u.ExpressionAttributeValues[":suspended"] = &types.AttributeValueMemberBOOL{Value: true}
	}
	return u
}

// mailboxEntry reads a mailbox's directory entry (ErrNoSuchUser if none).
func (s *Store) mailboxEntry(ctx context.Context, email string) (userEntry, error) {
	local, domain, err := splitAddress(email)
	if err != nil {
		return userEntry{}, err
	}
	var entry userEntry
	found, err := s.get(ctx, mailboxPKPrefix+domain, local, &entry)
	if err != nil {
		return userEntry{}, fmt.Errorf("store: read a mailbox entry: %w", err)
	}
	if !found {
		return userEntry{}, ErrNoSuchUser
	}
	return entry, nil
}
