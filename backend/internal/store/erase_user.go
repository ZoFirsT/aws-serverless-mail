package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// eraseTogether is the most items one transaction erases; DynamoDB takes 100.
const eraseTogether = 100

// errMailboxInUse stops the erasing of a mailbox that was never deleted. Only
// a wrong entry in the list of deleted mailboxes could lead to one.
var errMailboxInUse = errors.New("store: the mailbox is in use, so nothing of it is erased")

// ListDeletedUsers returns the deleted mailboxes that are not erased yet.
func (s *Store) ListDeletedUsers(ctx context.Context) ([]DeletedUser, error) {
	items, err := s.queryAll(ctx, deletedUsersPK, "")
	if err != nil {
		return nil, err
	}
	users := make([]DeletedUser, len(items))
	for i, item := range items {
		users[i] = DeletedUser{
			UserID: attrString(item, "SK"), Sub: attrString(item, "cognitoSub"), DeletedAt: parseTime(attrString(item, "deletedAt")),
		}
	}
	return users, nil
}

// IsDeletedSignIn tells whether a Cognito user belonged to a mailbox that is
// deleted but not yet erased. It must not open another mailbox: its old owner
// may still have a session, and its authenticator app is theirs.
func (s *Store) IsDeletedSignIn(ctx context.Context, sub string) (bool, error) {
	users, err := s.ListDeletedUsers(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(users, func(u DeletedUser) bool { return u.Sub != "" && u.Sub == sub }), nil
}

// EraseThreadIndex erases the thread index of a deleted mailbox. Messages that
// were deleted before the mailbox left entries there too, and nothing lists
// them, so it scans the whole table, but reads only the keys. Deletions are
// rare, and the scan is far shorter than the purge may run.
func (s *Store) EraseThreadIndex(ctx context.Context, scanner Scanner, userID string) error {
	if err := s.requireDeleted(ctx, userID); err != nil {
		return err
	}
	in := &dynamodb.ScanInput{
		TableName: aws.String(s.table), Select: types.SelectSpecificAttributes, ProjectionExpression: aws.String("PK, SK"),
		FilterExpression:          aws.String("begins_with(PK, :prefix)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":prefix": str(threadPKPrefix + userID + "#")},
	}
	for {
		out, err := scanner.Scan(ctx, in)
		if err != nil {
			return fmt.Errorf("store: scan for the thread index of %s: %w", userID, err)
		}
		for keys := range slices.Chunk(out.Items, eraseTogether) {
			items := make([]types.TransactWriteItem, len(keys))
			for i, key := range keys {
				items[i] = s.itemDelete(itemKey(attrString(key, "PK"), attrString(key, "SK")))
			}
			if err := s.eraseItems(ctx, userID, items); err != nil {
				return err
			}
		}
		if out.LastEvaluatedKey == nil {
			return nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

// requireDeleted fails with ErrNoSuchUser unless the mailbox is on the list of
// deleted ones, and with errMailboxInUse if it is there by mistake: nothing is
// ever erased of a mailbox in use.
func (s *Store) requireDeleted(ctx context.Context, userID string) error {
	if !validKeyPart(userID) {
		return fmt.Errorf("%w: user %q", ErrInvalidKey, userID)
	}
	var item struct{}
	if listed, err := s.get(ctx, deletedUsersPK, userID, &item); err != nil {
		return err
	} else if !listed {
		return ErrNoSuchUser
	}
	open, err := s.get(ctx, "USR#"+userID, "#STATE", &item)
	if err == nil && open {
		return fmt.Errorf("%w: %s", errMailboxInUse, userID)
	}
	return err
}

// EraseDeletedUser erases up to limit items of a deleted mailbox, and reports
// done once nothing is left and the mailbox is off the list. A mailbox that is
// not on the list is ErrNoSuchUser. Repeating a call that failed is safe.
//
// A message gives its raw message back, as a permanent delete does: another
// recipient may still have it, and the janitor deletes it once nobody does.
// Counters and claims in partitions of their own expire by themselves, and
// EraseThreadIndex erases the thread index.
func (s *Store) EraseDeletedUser(ctx context.Context, userID string, limit int32) (done bool, err error) {
	if limit <= 0 || limit > eraseTogether {
		return false, fmt.Errorf("%w: limit %d", ErrInvalidKey, limit)
	}
	if err := s.requireDeleted(ctx, userID); err != nil {
		return false, err
	}
	in := s.prefixQuery("USR#"+userID, "")
	in.Limit = aws.Int32(limit)
	out, err := s.db.Query(ctx, in)
	if err != nil {
		return false, fmt.Errorf("store: list what %s left: %w", userID, err)
	}
	if len(out.Items) == 0 {
		// The first two are gone already, unless a request that was under way
		// when the mailbox was closed wrote them again.
		return true, s.eraseItems(ctx, userID, []types.TransactWriteItem{
			s.itemDelete(pushKey(userID)), s.itemDelete(recoveryKey(userID)), s.itemDelete(itemKey(deletedUsersPK, userID)),
		})
	}
	return false, s.eraseBatch(ctx, userID, out.Items)
}

// eraseBatch erases the messages one by one, each with its counters, and the
// rest together.
func (s *Store) eraseBatch(ctx context.Context, userID string, items []map[string]types.AttributeValue) error {
	var rest []types.TransactWriteItem
	for _, item := range items {
		sk := attrString(item, "SK")
		if !strings.HasPrefix(sk, "MSG#") {
			rest = append(rest, s.itemDelete(itemKey("USR#"+userID, sk)))
			continue
		}
		if err := s.eraseMessage(ctx, userID, item); err != nil {
			return err
		}
	}
	if len(rest) == 0 {
		return nil
	}
	return s.eraseItems(ctx, userID, rest)
}

// eraseMessage deletes a message and its reference to the raw message together,
// so that a repeat never gives a reference back twice.
func (s *Store) eraseMessage(ctx context.Context, userID string, item map[string]types.AttributeValue) error {
	message := s.itemDelete(itemKey("USR#"+userID, attrString(item, "SK")))
	message.Delete.ConditionExpression = aws.String("attribute_exists(PK)")
	err := s.retryChange(ctx, userID, func() (bool, error) {
		release, err := s.blobRelease(ctx, attrString(item, "blobKey"))
		if err != nil {
			return false, err
		}
		return s.commit(ctx, append([]types.TransactWriteItem{message}, release...), map[int]error{0: ErrNoSuchMessage})
	})
	if errors.Is(err, ErrNoSuchMessage) {
		return nil // erased before
	}
	return err
}

func (s *Store) eraseItems(ctx context.Context, userID string, items []types.TransactWriteItem) error {
	return s.retryChange(ctx, userID, func() (bool, error) { return s.commit(ctx, items, nil) })
}
