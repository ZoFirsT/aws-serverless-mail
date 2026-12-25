package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// Errors of the mailbox changes (#21).
var (
	// ErrNoSuchMessage means the user has no such message, which includes
	// another user's message: the key always starts with the caller's ID.
	ErrNoSuchMessage = errors.New("store: no such message")
	// ErrNoSuchFolder means the destination folder does not exist.
	ErrNoSuchFolder = errors.New("store: no such folder")
)

const (
	flagFlagged = `\Flagged`
	// tombstoneTTL keeps a record of moved and deleted messages long enough
	// for a client that was offline for weeks to catch up (delta sync).
	tombstoneTTL      = 30 * 24 * time.Hour
	maxMutateAttempts = 20
)

// FlagChange sets or clears the flags the webmail shows; nil leaves one alone.
type FlagChange struct {
	Seen    *bool
	Flagged *bool
}

// snapshot is what one attempt at a change reads, consistently.
type snapshot struct {
	item        map[string]types.AttributeValue
	msg         Message
	stateModSeq int64
}

func pad(n int64) string {
	return fmt.Sprintf("%015d", n)
}

// SetFlags changes a message's flags. The user's modseq goes up with the
// message's, and the folder's unread count follows \Seen, in one
// transaction; a change to nothing writes nothing.
func (s *Store) SetFlags(ctx context.Context, userID, folder string, uid int64, c FlagChange) (Message, error) {
	var result Message
	err := s.retryChange(ctx, userID, func() (bool, error) {
		snap, err := s.snapshot(ctx, userID, folder, uid)
		if err != nil {
			return false, err
		}
		flags := applyFlags(snap.msg.Flags, c)
		if slices.Equal(flags, snap.msg.Flags) {
			result = snap.msg
			return true, nil
		}
		next := snap.stateModSeq + 1
		items := []types.TransactWriteItem{
			s.stateBump(userID, snap.stateModSeq, next, 0),
			s.flagsUpdate(userID, folder, uid, snap.msg.ModSeq, next, flags),
		}
		if delta := unseen(flags) - unseen(snap.msg.Flags); delta != 0 {
			items = append(items, s.folderCounts(userID, folder, 0, delta, 0))
		}
		if done, err := s.commit(ctx, items, map[int]error{2: errMissingFolder(folder)}); !done || err != nil {
			return done, err
		}
		result = snap.msg
		result.Flags, result.ModSeq = flags, next
		return true, nil
	})
	return result, err
}

// MoveMessage moves a message to another existing folder, where it gets the
// next UID. Both folders' counters, the user's modseq and a tombstone for
// the old place change in one transaction.
func (s *Store) MoveMessage(ctx context.Context, userID, from string, uid int64, to string) (Message, error) {
	if err := validateMessageKey(userID, to); err != nil {
		return Message{}, err
	}
	if from == to {
		return Message{}, fmt.Errorf("%w: a message cannot move to its own folder", ErrInvalidKey)
	}
	var result Message
	err := s.retryChange(ctx, userID, func() (bool, error) {
		snap, err := s.snapshot(ctx, userID, from, uid)
		if err != nil {
			return false, err
		}
		var dest struct {
			LastUID int64 `dynamodbav:"lastUid"`
		}
		found, err := s.get(ctx, "USR#"+userID, "FLD#"+to, &dest)
		if err != nil {
			return false, err
		}
		if !found {
			return false, fmt.Errorf("%w: %s", ErrNoSuchFolder, to)
		}
		next, newUID := snap.stateModSeq+1, dest.LastUID+1
		moved := maps.Clone(snap.item)
		moved["SK"], moved["uid"], moved["folderId"] = str(messageSK(to, newUID)), num(newUID), str(to)
		moved["modseq"], moved["GSI2SK"] = num(next), str("MOD#"+pad(next))
		moved[enteredAtAttr] = str(s.now().UTC().Format(time.RFC3339Nano))
		u, size := unseen(snap.msg.Flags), snap.msg.Size
		destUpdate := s.update(itemKey("USR#"+userID, "FLD#"+to), "SET lastUid = :uid ADD #total :one, unseen :u, sizeBytes :size",
			map[string]string{"#total": "total"},
			map[string]types.AttributeValue{":uid": num(newUID), ":one": num(1), ":u": num(u), ":size": num(size), ":old": num(dest.LastUID)})
		destUpdate.Update.ConditionExpression = aws.String("lastUid = :old")
		items := []types.TransactWriteItem{
			s.stateBump(userID, snap.stateModSeq, next, 0),
			s.messageDelete(userID, from, uid, snap.msg.ModSeq),
			{Put: &types.Put{TableName: aws.String(s.table), Item: moved, ConditionExpression: aws.String("attribute_not_exists(PK)")}},
			s.folderCounts(userID, from, -1, -u, -size),
			destUpdate,
			s.tombstone(userID, from, uid, next),
		}
		if done, err := s.commit(ctx, items, map[int]error{3: errMissingFolder(from)}); !done || err != nil {
			return done, err
		}
		if err := attributevalue.UnmarshalMap(moved, &result); err != nil {
			return false, fmt.Errorf("store: decode moved message: %w", err)
		}
		result = withEmptyLists(result)
		return true, nil
	})
	return result, err
}

// ExpungeMessage deletes a message for good: its folder's counters and the
// user's used space go down, the shared raw message loses a reference (the
// janitor deletes unreferenced objects, never this), and a tombstone records
// it, in one transaction.
func (s *Store) ExpungeMessage(ctx context.Context, userID, folder string, uid int64) error {
	return s.retryChange(ctx, userID, func() (bool, error) {
		snap, err := s.snapshot(ctx, userID, folder, uid)
		if err != nil {
			return false, err
		}
		return s.expunge(ctx, userID, folder, snap)
	})
}

// expunge makes one attempt at deleting the message of a snapshot.
func (s *Store) expunge(ctx context.Context, userID, folder string, snap snapshot) (bool, error) {
	next, size := snap.stateModSeq+1, snap.msg.Size
	items := []types.TransactWriteItem{
		s.stateBump(userID, snap.stateModSeq, next, -size),
		s.messageDelete(userID, folder, snap.msg.UID, snap.msg.ModSeq),
		s.folderCounts(userID, folder, -1, -unseen(snap.msg.Flags), -size),
		s.tombstone(userID, folder, snap.msg.UID, next),
	}
	release, err := s.blobRelease(ctx, snap.msg.BlobKey)
	if err != nil {
		return false, err
	}
	return s.commit(ctx, append(items, release...), map[int]error{2: errMissingFolder(folder)})
}

// blobRelease gives back a message's reference to its raw message. A message
// from before blobs were counted has no BLOB# item; an ADD would create one
// with -1 references, so there is nothing to write.
func (s *Store) blobRelease(ctx context.Context, blobKey string) ([]types.TransactWriteItem, error) {
	var blob struct{}
	hasBlob, err := s.get(ctx, "BLOB#"+blobKey, "#", &blob)
	if err != nil || !hasBlob {
		return nil, err
	}
	update := s.update(itemKey("BLOB#"+blobKey, "#"), "ADD refs :minus", nil, map[string]types.AttributeValue{":minus": num(-1)})
	update.Update.ConditionExpression = aws.String("attribute_exists(PK)")
	return []types.TransactWriteItem{update}, nil
}

// snapshot reads a message, all its attributes, and the user's modseq.
func (s *Store) snapshot(ctx context.Context, userID, folder string, uid int64) (snapshot, error) {
	if err := validateMessageKey(userID, folder); err != nil {
		return snapshot{}, err
	}
	if uid <= 0 {
		return snapshot{}, fmt.Errorf("%w: UID %d", ErrInvalidKey, uid)
	}
	out, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(s.table), Key: itemKey("USR#"+userID, messageSK(folder, uid)), ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return snapshot{}, fmt.Errorf("store: read message of %s: %w", userID, err)
	}
	if out.Item == nil {
		return snapshot{}, ErrNoSuchMessage
	}
	var msg Message
	if err := attributevalue.UnmarshalMap(out.Item, &msg); err != nil {
		return snapshot{}, fmt.Errorf("store: decode message of %s: %w", userID, err)
	}
	msg = withEmptyLists(msg)
	slices.Sort(msg.Flags)
	var state userState
	open, err := s.get(ctx, "USR#"+userID, "#STATE", &state)
	if err != nil {
		return snapshot{}, err
	}
	if !open {
		return snapshot{}, ErrNoSuchMessage // the mailbox is deleted, and this waits to be erased
	}
	return snapshot{item: out.Item, msg: msg, stateModSeq: state.ModSeq}, nil
}

// retryChange runs attempt until it is done, re-reading after every lost race.
func (s *Store) retryChange(ctx context.Context, userID string, attempt func() (bool, error)) error {
	for i := range maxMutateAttempts {
		done, err := attempt()
		if done || err != nil {
			return err
		}
		if err := sleepWithJitter(ctx, i); err != nil {
			return err
		}
	}
	return fmt.Errorf("%w: mailbox of %s", ErrContention, userID)
}

// errMissingFolder is a message's folder that is gone while the message is
// not: the counters cannot be kept, so the change is refused.
func errMissingFolder(folder string) error {
	return fmt.Errorf("%w: %s", ErrNoSuchFolder, folder)
}

// commit writes a change. False means another change got there first (a
// concurrent transaction, or a modseq or UID condition), and the caller
// reads again; a failed condition listed in final is not a race, and its
// error is returned at once, as is any other reason.
func (s *Store) commit(ctx context.Context, items []types.TransactWriteItem, final map[int]error) (bool, error) {
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: items})
	var cancelled *types.TransactionCanceledException
	if err == nil {
		return true, nil
	}
	if !errors.As(err, &cancelled) {
		return false, fmt.Errorf("store: change mailbox: %w", err)
	}
	for i, reason := range cancelled.CancellationReasons {
		switch code := aws.ToString(reason.Code); code {
		case "", "None", transactionConflict, "ThrottlingError":
		case conditionFailed:
			if e, ok := final[i]; ok {
				return false, e
			}
		default:
			return false, fmt.Errorf("store: change mailbox: item %d: %s: %w", i, code, err)
		}
	}
	return false, nil
}

func (s *Store) stateBump(userID string, old, next, usedDelta int64) types.TransactWriteItem {
	expr := "SET modseq = :new"
	values := map[string]types.AttributeValue{":new": num(next), ":old": num(old)}
	if usedDelta != 0 {
		expr += " ADD usedBytes :used"
		values[":used"] = num(usedDelta)
	}
	w := s.update(itemKey("USR#"+userID, "#STATE"), expr, nil, values)
	w.Update.ConditionExpression = aws.String("modseq = :old")
	return w
}

func (s *Store) flagsUpdate(userID, folder string, uid, oldModSeq, next int64, flags []string) types.TransactWriteItem {
	values := map[string]types.AttributeValue{":new": num(next), ":gsi": str("MOD#" + pad(next)), ":old": num(oldModSeq)}
	expr := "SET modseq = :new, GSI2SK = :gsi"
	if len(flags) > 0 {
		expr += ", flags = :flags"
		values[":flags"] = &types.AttributeValueMemberSS{Value: flags}
	} else {
		// A string set cannot be empty: the last flag goes with the attribute.
		expr += " REMOVE flags"
	}
	w := s.update(itemKey("USR#"+userID, messageSK(folder, uid)), expr, nil, values)
	w.Update.ConditionExpression = aws.String("modseq = :old")
	return w
}

func (s *Store) messageDelete(userID, folder string, uid, oldModSeq int64) types.TransactWriteItem {
	return types.TransactWriteItem{Delete: &types.Delete{
		TableName: aws.String(s.table), Key: itemKey("USR#"+userID, messageSK(folder, uid)),
		ConditionExpression:       aws.String("modseq = :old"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":old": num(oldModSeq)},
	}}
}

func (s *Store) folderCounts(userID, folder string, total, unseenDelta, size int64) types.TransactWriteItem {
	w := s.update(itemKey("USR#"+userID, "FLD#"+folder), "ADD #total :total, unseen :unseen, sizeBytes :size",
		map[string]string{"#total": "total"},
		map[string]types.AttributeValue{":total": num(total), ":unseen": num(unseenDelta), ":size": num(size)})
	w.Update.ConditionExpression = aws.String("attribute_exists(PK)")
	return w
}

// tombstone records where a message was, for delta sync (GSI2, by modseq).
func (s *Store) tombstone(userID, folder string, uid, modseq int64) types.TransactWriteItem {
	return types.TransactWriteItem{Put: &types.Put{TableName: aws.String(s.table), Item: map[string]types.AttributeValue{
		"PK": str("USR#" + userID), "SK": str("TMB#" + pad(modseq)), "folderId": str(folder), "uid": num(uid),
		"modseq": num(modseq), "GSI2PK": str("USR#" + userID), "GSI2SK": str("MOD#" + pad(modseq)),
		"expiresAt": num(s.now().Add(tombstoneTTL).Unix()),
	}}}
}

// applyFlags returns the sorted flags after a change.
func applyFlags(current []string, c FlagChange) []string {
	set := map[string]bool{}
	for _, f := range current {
		set[f] = true
	}
	for flag, on := range map[string]*bool{flagSeen: c.Seen, flagFlagged: c.Flagged} {
		if on != nil {
			set[flag] = *on
		}
	}
	out := make([]string, 0, len(set))
	for f, on := range set {
		if on {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

// unseen is 1 for a message without \Seen.
func unseen(flags []string) int64 {
	if slices.Contains(flags, flagSeen) {
		return 0
	}
	return 1
}
