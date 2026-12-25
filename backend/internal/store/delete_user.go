package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

// deletedUsersPK lists the mailboxes that are deleted but not yet erased, one
// item for each user ID. It names no address.
const deletedUsersPK = "DELETED"

// The order of the first items in the transaction that closes a mailbox.
const (
	closeAddress = iota
	closeDomain
	closeEntry
	closeSignIn
)

// MailboxInUseError refuses to delete a mailbox that other addresses need. An
// alias left without a mailbox takes mail and delivers it nowhere, so that
// mail would be lost without a word to its sender. Error names no address
// (ADR-013); the fields do, for the admin who has to change them.
type MailboxInUseError struct {
	// CatchAll means the mailbox is its domain's catch-all.
	CatchAll bool
	// Aliases are the aliases that point at the mailbox, on any domain.
	Aliases []string
}

func (MailboxInUseError) Error() string {
	return "store: the mailbox is a catch-all or the target of an alias"
}

// Deletion names a mailbox to delete, as the caller saw it. UserID decides:
// the address is free again after a deletion, and may be another mailbox's by
// the time a request is repeated.
type Deletion struct {
	Email, UserID string
	// ExpectRole is the role the caller judged, or "" for a mailbox without a
	// sign-in.
	ExpectRole auth.Role
}

// DeletedUser is a deleted mailbox whose mail is still to be erased.
type DeletedUser struct {
	UserID string
	// Sub is its Cognito user, or "" if it never had one.
	Sub       string
	DeletedAt time.Time
}

// DeleteUser deletes a mailbox for good. One transaction takes away its
// address, sign-in, recovery address and devices and closes it to new mail,
// with an audit entry; there is no way back from it. The mail itself can be
// too much for one request, so the mailbox is put on a list, and the daily
// purge erases it (EraseDeletedUser). It returns the sub of the Cognito user,
// or "", for the caller to delete; the purge does it if the caller cannot.
//
// It fails with ErrNoSuchUser if the address is not that mailbox's any more,
// and with ErrUserChanged if its role is not the one the caller saw. A super
// admin's mailbox and the actor's own are not deleted here.
func (s *Store) DeleteUser(ctx context.Context, by Actor, d Deletion) (sub string, err error) {
	if err := by.validate(); err != nil {
		return "", err
	}
	if d.ExpectRole == auth.RoleSuperAdmin || (d.ExpectRole != "" && !d.ExpectRole.Valid()) {
		return "", fmt.Errorf("%w: a mailbox with the role %q is not deleted here", ErrInvalidChange, d.ExpectRole)
	}
	entry, err := s.mailboxEntry(ctx, d.Email)
	if err != nil {
		return "", err
	}
	if entry.UserID != d.UserID {
		return "", ErrNoSuchUser
	}
	if entry.CognitoSub != "" && by.Sub == entry.CognitoSub {
		return "", fmt.Errorf("%w: an admin cannot delete its own mailbox", ErrInvalidChange)
	}
	if (entry.CognitoSub == "") != (d.ExpectRole == "") {
		return "", ErrUserChanged
	}
	used, err := s.usesOf(ctx, d.Email)
	if err != nil {
		return "", err
	}
	if used.CatchAll || len(used.Aliases) > 0 {
		return "", used
	}
	return entry.CognitoSub, s.closeMailbox(ctx, by, entry, d.ExpectRole)
}

// usesOf finds what delivers to the mailbox besides its own address. Aliases
// of other domains count: a super admin may point one here.
func (s *Store) usesOf(ctx context.Context, email string) (MailboxInUseError, error) {
	domains, err := s.ListDomains(ctx)
	if err != nil {
		return MailboxInUseError{}, err
	}
	var used MailboxInUseError
	for _, d := range domains {
		used.CatchAll = used.CatchAll || d.Domain.CatchAll == email
		aliases, err := s.ListAliases(ctx, d.Domain.Name)
		if err != nil {
			return MailboxInUseError{}, err
		}
		for _, a := range aliases {
			if slices.Contains(a.Targets, email) {
				used.Aliases = append(used.Aliases, a.Email)
			}
		}
	}
	return used, nil
}

// closeMailbox is the transaction of DeleteUser. Without #STATE nothing can be
// delivered or changed in the mailbox any more, not even by a request that is
// already running.
func (s *Store) closeMailbox(ctx context.Context, by Actor, entry userEntry, expectRole auth.Role) error {
	local, domain, err := splitAddress(entry.Email)
	if err != nil {
		return err
	}
	var detail []string
	if expectRole != "" {
		detail = []string{"role=" + string(expectRole)}
	}
	items := []types.TransactWriteItem{
		closeAddress: {Delete: &types.Delete{
			TableName: aws.String(s.table), Key: itemKey("ADDR#"+entry.Email, "#"),
			ConditionExpression:       aws.String("userId = :uid"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":uid": str(entry.UserID)},
		}},
		closeDomain: {ConditionCheck: s.notCatchAll(domain, entry.Email)},
		closeEntry:  {Delete: s.entryDelete(entry, domain, local)},
	}
	if entry.CognitoSub != "" {
		items = append(items, types.TransactWriteItem{Delete: s.principalDelete(entry, domain, expectRole)})
	}
	items = append(items,
		s.itemDelete(itemKey("USR#"+entry.UserID, "#STATE")),
		s.listDeleted(entry),
		types.TransactWriteItem{Put: s.auditPut(domain, by, AuditUserDelete, entry.Email, detail)},
		s.itemDelete(recoveryKey(entry.UserID)),
		s.forgetDevices(entry.UserID),
	)
	return closeError(entry, s.transact(ctx, by, domain, items))
}

// listDeleted leaves the purge its work: the mail, and the Cognito user, should
// the caller fail to delete it.
func (s *Store) listDeleted(entry userEntry) types.TransactWriteItem {
	item := map[string]types.AttributeValue{
		"PK": str(deletedUsersPK), "SK": str(entry.UserID), "deletedAt": str(s.now().UTC().Format(auditTimeLayout)),
	}
	if entry.CognitoSub != "" {
		item["cognitoSub"] = str(entry.CognitoSub)
	}
	return types.TransactWriteItem{Put: &types.Put{TableName: aws.String(s.table), Item: item}}
}

// closeError says which condition of closeMailbox did not hold.
func closeError(entry userEntry, err error) error {
	if err == nil {
		return nil
	}
	if cancellationCode(err, closeDomain) == conditionFailed {
		var cancelled *types.TransactionCanceledException
		if errors.As(err, &cancelled) && attrString(cancelled.CancellationReasons[closeDomain].Item, "catchAll") == entry.Email {
			return MailboxInUseError{CatchAll: true}
		}
		return ErrNoSuchDomain
	}
	changed := []int{closeAddress, closeEntry}
	if entry.CognitoSub != "" {
		changed = append(changed, closeSignIn)
	}
	for _, i := range changed {
		if cancellationCode(err, i) == conditionFailed {
			return ErrUserChanged
		}
	}
	return fmt.Errorf("store: delete user %s: %w", entry.UserID, err)
}

// notCatchAll is domainHosted, and that the address is not the catch-all: one
// set since usesOf looked still keeps the mailbox.
func (s *Store) notCatchAll(domain, email string) *types.ConditionCheck {
	check := s.domainHosted(domain)
	check.ConditionExpression = aws.String(aws.ToString(check.ConditionExpression) + " AND (attribute_not_exists(catchAll) OR catchAll <> :email)")
	check.ExpressionAttributeValues[":email"] = str(email)
	check.ReturnValuesOnConditionCheckFailure = types.ReturnValuesOnConditionCheckFailureAllOld
	return check
}

// entryDelete removes the directory entry while it still has the sign-in, or
// the lack of one, that was read: an invitation made meanwhile is not lost.
func (s *Store) entryDelete(entry userEntry, domain, local string) *types.Delete {
	d := &types.Delete{
		TableName: aws.String(s.table), Key: itemKey(mailboxPKPrefix+domain, local),
		ConditionExpression:       aws.String("userId = :uid AND attribute_not_exists(cognitoSub)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":uid": str(entry.UserID)},
	}
	if entry.CognitoSub != "" {
		d.ConditionExpression = aws.String("userId = :uid AND cognitoSub = :sub")
		d.ExpressionAttributeValues[":sub"] = str(entry.CognitoSub)
	}
	return d
}

// principalDelete removes the sign-in's principal, only while it belongs to
// this mailbox and domain and has the role the caller saw. Every request of
// the user is refused from then on, whatever their session says.
func (s *Store) principalDelete(entry userEntry, domain string, expectRole auth.Role) *types.Delete {
	return &types.Delete{
		TableName: aws.String(s.table), Key: itemKey("SUB#"+entry.CognitoSub, "#"),
		ConditionExpression:      aws.String("userId = :uid AND #domain = :domain AND #role = :expect"),
		ExpressionAttributeNames: map[string]string{"#domain": "domain", "#role": "role"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":uid": str(entry.UserID), ":domain": str(domain), ":expect": str(string(expectRole)),
		},
	}
}

func (s *Store) itemDelete(key map[string]types.AttributeValue) types.TransactWriteItem {
	return types.TransactWriteItem{Delete: &types.Delete{TableName: aws.String(s.table), Key: key}}
}
