package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

const (
	maxDeliverAttempts = 20
	retryBaseDelay     = 5 * time.Millisecond
	maxRetryDelay      = 200 * time.Millisecond
	// Caps that keep a message item far below the 400 KB item limit.
	maxStoredAddresses = 20
	maxAddressBytes    = 320
	// BatchGetItem accepts at most 100 keys.
	maxThreadParents      = 100
	maxThreadLookupPasses = 3
	transactionConflict   = "TransactionConflict"
	// flagSeen is the IMAP flag of a read message.
	flagSeen = `\Seen`
	// flagDraft marks a message being written, in the Drafts folder (#18).
	flagDraft = `\Draft`
)

// Order of the items in the delivery transaction.
const (
	txState = iota
	txFolder
	txMarker
)

// Delivery is one copy of a message for one mailbox: inbound mail, a local
// recipient's copy of outbound mail, or the sender's Sent copy.
type Delivery struct {
	UserID       string
	Folder       routing.Folder
	SESMessageID string
	BlobKey      string
	Size         int64
	InternalDate time.Time
	Message      *mailparse.Message
	// Seen stores the copy as read, as the sender's Sent copy is.
	Seen bool
	// Copy names a second copy of one message in the same mailbox, such as
	// the Sent copy of a message to oneself, so it is not a duplicate.
	Copy string
	// Draft marks the copy as a message being written (#18).
	Draft bool
	// Flagged stores the copy starred, as it was where it came from.
	Flagged bool
	// Imported is mail from another host (#163). Its marker never expires:
	// the same export may be read again at any time.
	Imported bool
}

// flags are the flags a new copy starts with, sorted.
func (d Delivery) flags() []string {
	var flags []string
	if d.Draft {
		flags = append(flags, flagDraft)
	}
	if d.Flagged {
		flags = append(flags, flagFlagged)
	}
	if d.Seen {
		flags = append(flags, flagSeen)
	}
	return flags
}

// marker is the sort key that makes a delivery happen once per mailbox.
func (d Delivery) marker() string {
	if d.Copy == "" {
		return "DLV#" + d.SESMessageID
	}
	return "DLV#" + d.SESMessageID + ":" + d.Copy
}

func (d Delivery) unseen() int64 {
	if d.Seen {
		return 0
	}
	return 1
}

// Delivered describes the stored copy. Duplicate means it was stored before.
type Delivered struct {
	UID       int64
	ModSeq    int64
	ThreadID  string
	Duplicate bool
}

type messageItem struct {
	PK             string              `dynamodbav:"PK"`
	SK             string              `dynamodbav:"SK"`
	UID            int64               `dynamodbav:"uid"`
	FolderID       string              `dynamodbav:"folderId"`
	SESMessageID   string              `dynamodbav:"sesMessageId"`
	BlobKey        string              `dynamodbav:"blobKey"`
	MessageID      string              `dynamodbav:"messageId,omitempty"`
	ThreadID       string              `dynamodbav:"threadId"`
	InternalDate   string              `dynamodbav:"internalDate"`
	EnteredAt      string              `dynamodbav:"enteredAt"`
	Size           int64               `dynamodbav:"size"`
	Subject        string              `dynamodbav:"subject"`
	From           []mailparse.Address `dynamodbav:"from,omitempty"`
	To             []mailparse.Address `dynamodbav:"to,omitempty"`
	Snippet        string              `dynamodbav:"snippet"`
	HasAttachments bool                `dynamodbav:"hasAttachments"`
	SearchText     string              `dynamodbav:"searchText"`
	ModSeq         int64               `dynamodbav:"modseq"`
	GSI1PK         string              `dynamodbav:"GSI1PK"`
	GSI1SK         string              `dynamodbav:"GSI1SK"`
	GSI2PK         string              `dynamodbav:"GSI2PK"`
	GSI2SK         string              `dynamodbav:"GSI2SK"`
}

type userState struct {
	ModSeq     int64 `dynamodbav:"modseq"`
	UsedBytes  int64 `dynamodbav:"usedBytes"`
	QuotaBytes int64 `dynamodbav:"quotaBytes"`
}

// Deliver stores one copy of a message. The next modseq and UID are read
// consistently and written in the same transaction as the message, guarded by
// conditions on their old values, so they become visible in commit order with
// no gaps; a concurrent delivery makes the transaction retry. A message
// already delivered to this mailbox (an SQS retry) is reported as Duplicate.
func (s *Store) Deliver(ctx context.Context, d Delivery) (Delivered, error) {
	if err := validateDelivery(d); err != nil {
		return Delivered{}, err
	}
	msg := d.Message
	if msg == nil {
		msg = &mailparse.Message{}
	}
	var marker struct{}
	duplicate, err := s.get(ctx, "USR#"+d.UserID, d.marker(), &marker)
	if err != nil || duplicate {
		return Delivered{Duplicate: duplicate}, err
	}
	threadID, err := s.threadID(ctx, d.UserID, msg.ThreadParents())
	if err != nil {
		return Delivered{}, err
	}
	for attempt := range maxDeliverAttempts {
		result, retry, err := s.tryDeliver(ctx, d, msg, threadID)
		if !retry {
			return result, err
		}
		if err := sleepWithJitter(ctx, attempt); err != nil {
			return Delivered{}, err
		}
	}
	return Delivered{}, fmt.Errorf("%w: deliver %s to %s", ErrContention, d.SESMessageID, d.UserID)
}

// tryDeliver makes one attempt; retry reports a lost race on the counters.
func (s *Store) tryDeliver(ctx context.Context, d Delivery, msg *mailparse.Message, threadID string) (Delivered, bool, error) {
	var state userState
	found, err := s.get(ctx, "USR#"+d.UserID, "#STATE", &state)
	if err != nil {
		return Delivered{}, false, err
	}
	if !found {
		return Delivered{}, false, fmt.Errorf("%w: %s", ErrNoSuchUser, d.UserID)
	}
	if state.QuotaBytes > 0 && state.UsedBytes+d.Size > state.QuotaBytes {
		return Delivered{}, false, fmt.Errorf("%w: user %s", ErrQuotaExceeded, d.UserID)
	}
	var folder struct {
		LastUID int64 `dynamodbav:"lastUid"`
	}
	folderExists, err := s.get(ctx, "USR#"+d.UserID, "FLD#"+string(d.Folder), &folder)
	if err != nil {
		return Delivered{}, false, err
	}

	next := Delivered{UID: folder.LastUID + 1, ModSeq: state.ModSeq + 1, ThreadID: threadID}
	items, err := s.deliveryItems(d, msg, next, state.ModSeq, folder.LastUID, folderExists)
	if err != nil {
		return Delivered{}, false, err
	}
	_, err = s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: items})
	switch {
	case err == nil:
		return next, false, nil
	case cancellationCode(err, txMarker) == conditionFailed:
		return Delivered{Duplicate: true}, false, nil
	case isContention(err):
		return Delivered{}, true, nil
	default:
		return Delivered{}, false, fmt.Errorf("store: deliver %s to %s: %w", d.SESMessageID, d.UserID, err)
	}
}

func (s *Store) deliveryItems(d Delivery, msg *mailparse.Message, next Delivered, oldModSeq, oldUID int64, folderExists bool) ([]types.TransactWriteItem, error) {
	userPK := "USR#" + d.UserID
	message, err := s.messageAttributes(d, msg, next)
	if err != nil {
		return nil, err
	}
	// The marker keeps where the copy went: the events of a sent message find
	// its Sent copy by it (#20).
	marker := map[string]types.AttributeValue{
		"PK": str(userPK), "SK": str(d.marker()), "folderId": str(string(d.Folder)), "uid": num(next.UID),
	}
	if !d.Imported {
		marker["expiresAt"] = num(s.expiresAt())
	}
	items := []types.TransactWriteItem{
		txState: {Update: &types.Update{
			TableName: aws.String(s.table), Key: itemKey(userPK, "#STATE"),
			UpdateExpression:          aws.String("SET modseq = :new ADD usedBytes :size"),
			ConditionExpression:       aws.String("modseq = :old"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":new": num(next.ModSeq), ":old": num(oldModSeq), ":size": num(d.Size)},
		}},
		txFolder: s.folderWrite(d, next.UID, oldUID, folderExists),
		txMarker: {Put: &types.Put{
			TableName:           aws.String(s.table),
			Item:                marker,
			ConditionExpression: aws.String("attribute_not_exists(PK)"),
		}},
		{Put: &types.Put{TableName: aws.String(s.table), Item: message, ConditionExpression: aws.String("attribute_not_exists(PK)")}},
		s.update(itemKey("BLOB#"+d.BlobKey, "#"), "ADD refs :one SET #size = if_not_exists(#size, :size)",
			map[string]string{"#size": "size"}, map[string]types.AttributeValue{":one": num(1), ":size": num(d.Size)}),
	}
	if msg.MessageID != "" {
		items = append(items, s.update(itemKey(threadKey(d.UserID, msg.MessageID), "#"),
			"SET threadId = if_not_exists(threadId, :thread)", nil, map[string]types.AttributeValue{":thread": str(next.ThreadID)}))
	}
	return items, nil
}

// folderWrite bumps an existing folder guarded by its last UID, or creates a
// missing folder guarded by its absence.
func (s *Store) folderWrite(d Delivery, uid, oldUID int64, exists bool) types.TransactWriteItem {
	key := itemKey("USR#"+d.UserID, "FLD#"+string(d.Folder))
	if exists {
		return types.TransactWriteItem{Update: &types.Update{
			TableName: aws.String(s.table), Key: key,
			UpdateExpression:         aws.String("SET lastUid = :uid ADD #total :one, unseen :unseen, sizeBytes :size"),
			ConditionExpression:      aws.String("lastUid = :old"),
			ExpressionAttributeNames: map[string]string{"#total": "total"},
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":uid": num(uid), ":old": num(oldUID), ":one": num(1), ":unseen": num(d.unseen()), ":size": num(d.Size),
			},
		}}
	}
	item := folderItem(d.UserID, d.Folder, s.now().Unix())
	item["lastUid"], item["total"], item["unseen"], item["sizeBytes"] = num(uid), num(1), num(d.unseen()), num(d.Size)
	return types.TransactWriteItem{Put: &types.Put{
		TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(PK)"),
	}}
}

func (s *Store) messageAttributes(d Delivery, msg *mailparse.Message, next Delivered) (map[string]types.AttributeValue, error) {
	internalDate := d.InternalDate.UTC().Format(time.RFC3339Nano)
	item, err := attributevalue.MarshalMap(messageItem{
		PK: "USR#" + d.UserID, SK: messageSK(string(d.Folder), next.UID),
		UID: next.UID, FolderID: string(d.Folder), SESMessageID: d.SESMessageID, BlobKey: d.BlobKey,
		MessageID: msg.MessageID, ThreadID: next.ThreadID, InternalDate: internalDate, Size: d.Size,
		EnteredAt: s.now().UTC().Format(time.RFC3339Nano),
		Subject:   msg.Subject, From: limitAddresses(msg.From), To: limitAddresses(msg.To), Snippet: msg.Snippet,
		HasAttachments: msg.HasAttachments(), SearchText: msg.SearchText(), ModSeq: next.ModSeq,
		GSI1PK: "THR#" + d.UserID + "#" + next.ThreadID, GSI1SK: internalDate,
		GSI2PK: "USR#" + d.UserID, GSI2SK: fmt.Sprintf("MOD#%015d", next.ModSeq),
	})
	if err != nil {
		return nil, fmt.Errorf("store: encode message: %w", err)
	}
	if flags := d.flags(); len(flags) > 0 {
		item["flags"] = &types.AttributeValueMemberSS{Value: flags}
	}
	return item, nil
}

// threadID returns the thread of the most recent known parent, or a new ID.
// A reply that arrives before its parent starts its own thread.
func (s *Store) threadID(ctx context.Context, userID string, parents []string) (string, error) {
	if len(parents) > maxThreadParents {
		parents = parents[len(parents)-maxThreadParents:]
	}
	if len(parents) == 0 {
		return s.newID(), nil
	}
	keys := make([]map[string]types.AttributeValue, 0, len(parents))
	for _, p := range parents {
		keys = append(keys, itemKey(threadKey(userID, p), "#"))
	}
	found, err := s.batchGetThreads(ctx, keys)
	if err != nil {
		return "", fmt.Errorf("store: look up thread for %s: %w", userID, err)
	}
	for _, parent := range slices.Backward(parents) {
		if thread, ok := found[threadKey(userID, parent)]; ok {
			return thread, nil
		}
	}
	return s.newID(), nil
}

// batchGetThreads maps thread-index keys to thread IDs, retrying unprocessed keys.
func (s *Store) batchGetThreads(ctx context.Context, keys []map[string]types.AttributeValue) (map[string]string, error) {
	found := map[string]string{}
	request := map[string]types.KeysAndAttributes{s.table: {Keys: keys, ConsistentRead: aws.Bool(true)}}
	for pass := 0; pass < maxThreadLookupPasses && len(request) > 0; pass++ {
		out, err := s.db.BatchGetItem(ctx, &dynamodb.BatchGetItemInput{RequestItems: request})
		if err != nil {
			return nil, err
		}
		for _, item := range out.Responses[s.table] {
			pk, _ := item["PK"].(*types.AttributeValueMemberS)
			thread, _ := item["threadId"].(*types.AttributeValueMemberS)
			if pk != nil && thread != nil {
				found[pk.Value] = thread.Value
			}
		}
		request = out.UnprocessedKeys
	}
	return found, nil
}

func (s *Store) update(key map[string]types.AttributeValue, expr string, names map[string]string, values map[string]types.AttributeValue) types.TransactWriteItem {
	return types.TransactWriteItem{Update: &types.Update{
		TableName: aws.String(s.table), Key: key, UpdateExpression: aws.String(expr),
		ExpressionAttributeNames: names, ExpressionAttributeValues: values,
	}}
}

func validateDelivery(d Delivery) error {
	switch {
	case !validKeyPart(d.UserID), !validKeyPart(string(d.Folder)), !validKeyPart(d.SESMessageID):
		return fmt.Errorf("%w: user, folder and SES message ID must be non-empty and contain no '#'", ErrInvalidDelivery)
	case strings.Contains(d.Copy, "#"):
		return fmt.Errorf("%w: copy name must contain no '#'", ErrInvalidDelivery)
	case d.BlobKey == "" || d.Size < 0:
		return fmt.Errorf("%w: blob key %q, size %d", ErrInvalidDelivery, d.BlobKey, d.Size)
	default:
		return nil
	}
}

func validKeyPart(s string) bool {
	return s != "" && !strings.Contains(s, "#")
}

func limitAddresses(list []mailparse.Address) []mailparse.Address {
	if len(list) > maxStoredAddresses {
		list = list[:maxStoredAddresses]
	}
	out := make([]mailparse.Address, 0, len(list))
	for _, a := range list {
		out = append(out, mailparse.Address{Name: cutBytes(a.Name, maxAddressBytes), Email: cutBytes(a.Email, maxAddressBytes)})
	}
	return out
}

func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// isContention reports a transaction lost to a concurrent delivery: another
// writer changed the counters, or DynamoDB saw a conflicting transaction.
func isContention(err error) bool {
	var cancelled *types.TransactionCanceledException
	if !errors.As(err, &cancelled) {
		return false
	}
	for i, reason := range cancelled.CancellationReasons {
		code := aws.ToString(reason.Code)
		if code == transactionConflict || (code == conditionFailed && (i == txState || i == txFolder)) {
			return true
		}
	}
	return false
}

func sleepWithJitter(ctx context.Context, attempt int) error {
	delay := min(retryBaseDelay<<min(attempt, 5), maxRetryDelay)
	delay += rand.N(delay) //nolint:gosec // retry jitter, not a security use
	select {
	case <-ctx.Done():
		return fmt.Errorf("store: retry cancelled: %w", ctx.Err())
	case <-time.After(delay):
		return nil
	}
}

const threadPKPrefix = "MID#"

// threadKey indexes a Message-ID per user; hashing bounds the key length.
func threadKey(userID, messageID string) string {
	sum := sha256.Sum256([]byte(messageID))
	return threadPKPrefix + userID + "#" + hex.EncodeToString(sum[:])
}
