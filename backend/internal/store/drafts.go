package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// DraftsFolder holds the messages a user is writing (#18).
const DraftsFolder routing.Folder = "drafts"

const (
	// draftForwardTTL is how long a replaced draft's UID still leads to the
	// draft that replaced it: long enough for any retry or second tab.
	draftForwardTTL = 24 * time.Hour
	// maxDraftHops bounds the chain from a stale UID to the newest draft.
	maxDraftHops = 50
)

// SavedDraft is where a draft went, and the draft it replaced, if any: the
// caller deletes that draft's objects, which nothing else points at.
type SavedDraft struct {
	UID      int64
	ModSeq   int64
	Replaced *Message
	// Attachments are the draft's files as parts of it, for the next save
	// to name (#86); the store leaves them to its caller.
	Attachments []mailparse.Attachment
	// Sources says where each of Attachments came from, by its ref
	// ("upload:<id>" or "part:<folder>/<uid>/<path>"), so the client matches
	// its files exactly; empty when they cannot be told apart.
	Sources []string
}

// SaveDraft stores a draft in the Drafts folder, read and marked \Draft. A
// non-zero replaces names the draft it takes the place of: the new draft goes
// in and the old one goes out in one change, so a save never leaves two
// copies or none. Only a draft may be replaced (ErrNoSuchMessage otherwise).
// A draft already replaced leads to the draft that replaced it, so a retried
// save, or a save from a second tab, replaces the newest copy instead of
// adding one.
func (s *Store) SaveDraft(ctx context.Context, d Delivery, replaces int64) (SavedDraft, error) {
	d.Folder, d.Seen, d.Draft = DraftsFolder, true, true
	if err := validateDelivery(d); err != nil {
		return SavedDraft{}, err
	}
	msg := draftMessage(d.Message)
	d.Message = msg
	if replaces == 0 {
		delivered, err := s.Deliver(ctx, d)
		if err == nil && delivered.Duplicate {
			err = fmt.Errorf("%w: draft %s saved twice", ErrInvalidDelivery, d.SESMessageID)
		}
		return SavedDraft{UID: delivered.UID, ModSeq: delivered.ModSeq}, err
	}
	threadID, err := s.threadID(ctx, d.UserID, msg.ThreadParents())
	if err != nil {
		return SavedDraft{}, err
	}
	var saved SavedDraft
	err = s.retryChange(ctx, d.UserID, func() (bool, error) {
		var done bool
		var attemptErr error
		saved, done, attemptErr = s.tryReplaceDraft(ctx, d, msg, threadID, replaces)
		return done, attemptErr
	})
	return saved, err
}

// draftMessage is the message without its Message-ID: a draft gets a new one
// at every save, and none of them should join the thread index.
func draftMessage(m *mailparse.Message) *mailparse.Message {
	if m == nil {
		return &mailparse.Message{}
	}
	out := *m
	out.MessageID = ""
	return &out
}

// tryReplaceDraft makes one attempt. The user's modseq moves on by two: one
// for the old draft's tombstone, one for the new draft.
func (s *Store) tryReplaceDraft(ctx context.Context, d Delivery, msg *mailparse.Message, threadID string, replaces int64) (SavedDraft, bool, error) {
	old, err := s.currentDraft(ctx, d.UserID, replaces)
	if err != nil {
		return SavedDraft{}, false, err
	}
	var state userState
	if _, err := s.get(ctx, "USR#"+d.UserID, "#STATE", &state); err != nil {
		return SavedDraft{}, false, err
	}
	delta := d.Size - old.msg.Size
	if delta > 0 && state.QuotaBytes > 0 && state.UsedBytes+delta > state.QuotaBytes {
		return SavedDraft{}, false, fmt.Errorf("%w: user %s", ErrQuotaExceeded, d.UserID)
	}
	var folder struct {
		LastUID int64 `dynamodbav:"lastUid"`
	}
	if _, err := s.get(ctx, "USR#"+d.UserID, "FLD#"+string(DraftsFolder), &folder); err != nil {
		return SavedDraft{}, false, err
	}
	next := Delivered{UID: folder.LastUID + 1, ModSeq: state.ModSeq + 2, ThreadID: threadID}
	items, err := s.deliveryItems(d, msg, next, state.ModSeq, folder.LastUID, true)
	if err != nil {
		return SavedDraft{}, false, err
	}
	items[txState] = s.stateBump(d.UserID, state.ModSeq, next.ModSeq, delta)
	items[txFolder] = s.draftsFolderSwap(d.UserID, folder.LastUID, next.UID, delta, -unseen(old.msg.Flags))
	items = append(items,
		s.messageDelete(d.UserID, string(DraftsFolder), old.msg.UID, old.msg.ModSeq),
		s.tombstone(d.UserID, string(DraftsFolder), old.msg.UID, state.ModSeq+1),
		s.draftForward(d.UserID, old.msg.UID, next.UID))
	release, err := s.blobRelease(ctx, old.msg.BlobKey)
	if err != nil {
		return SavedDraft{}, false, err
	}
	done, err := s.commit(ctx, append(items, release...), map[int]error{
		txMarker: fmt.Errorf("%w: draft %s saved twice", ErrInvalidDelivery, d.SESMessageID),
	})
	if !done || err != nil {
		return SavedDraft{}, done, err
	}
	replaced := old.msg
	return SavedDraft{UID: next.UID, ModSeq: next.ModSeq, Replaced: &replaced}, true, nil
}

// draftsFolderSwap counts one draft in and one out: the total stays, the
// size changes by delta, the unread count by unseenDelta (a new draft is
// read), and the next UID is taken.
func (s *Store) draftsFolderSwap(userID string, oldUID, uid, delta, unseenDelta int64) types.TransactWriteItem {
	w := s.update(itemKey("USR#"+userID, "FLD#"+string(DraftsFolder)), "SET lastUid = :uid ADD sizeBytes :size, unseen :unseen", nil,
		map[string]types.AttributeValue{":uid": num(uid), ":old": num(oldUID), ":size": num(delta), ":unseen": num(unseenDelta)})
	w.Update.ConditionExpression = aws.String("lastUid = :old")
	return w
}

// draftForward records which draft replaced a draft, for a day.
func (s *Store) draftForward(userID string, oldUID, uid int64) types.TransactWriteItem {
	return types.TransactWriteItem{Put: &types.Put{TableName: aws.String(s.table), Item: map[string]types.AttributeValue{
		"PK": str("USR#" + userID), "SK": str(forwardSK(oldUID)), "uid": num(uid),
		"expiresAt": num(s.now().Add(draftForwardTTL).Unix()),
	}}}
}

func forwardSK(uid int64) string {
	return "DRP#" + pad(uid)
}

// currentDraft reads the draft uid names or, if it was replaced, the draft
// that replaced it last.
func (s *Store) currentDraft(ctx context.Context, userID string, uid int64) (snapshot, error) {
	for range maxDraftHops {
		snap, err := s.draftSnapshot(ctx, userID, uid)
		if !errors.Is(err, ErrNoSuchMessage) {
			return snap, err
		}
		var next struct {
			UID int64 `dynamodbav:"uid"`
		}
		found, err := s.get(ctx, "USR#"+userID, forwardSK(uid), &next)
		if err != nil {
			return snapshot{}, err
		}
		// UIDs only grow, so the chain cannot loop.
		if !found || next.UID <= uid {
			return snapshot{}, ErrNoSuchMessage
		}
		uid = next.UID
	}
	return snapshot{}, ErrNoSuchMessage
}

// DiscardDraft deletes a draft for good, as when it has been sent, and
// returns it so the caller can delete its objects. Only a draft is deleted
// (ErrNoSuchMessage otherwise); a replaced draft's UID leads to the newest.
func (s *Store) DiscardDraft(ctx context.Context, userID string, uid int64) (Message, error) {
	var gone Message
	err := s.retryChange(ctx, userID, func() (bool, error) {
		snap, err := s.currentDraft(ctx, userID, uid)
		if err != nil {
			return false, err
		}
		gone = snap.msg
		return s.expunge(ctx, userID, string(DraftsFolder), snap)
	})
	return gone, err
}

// draftSnapshot reads a message of the Drafts folder that is a draft.
func (s *Store) draftSnapshot(ctx context.Context, userID string, uid int64) (snapshot, error) {
	snap, err := s.snapshot(ctx, userID, string(DraftsFolder), uid)
	if err != nil {
		return snapshot{}, err
	}
	if !slices.Contains(snap.msg.Flags, flagDraft) {
		return snapshot{}, ErrNoSuchMessage
	}
	return snap, nil
}
