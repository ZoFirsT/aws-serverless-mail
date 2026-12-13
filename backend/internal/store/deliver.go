package store

import (
	"context"
	"crypto/sha1" //nolint:gosec // a non-secret lookup key for Message-ID, not a security use
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// Index of the delivery marker in the delivery transaction; its condition
// failing means this message was already delivered to this mailbox.
const deliveryMarkerIndex = 1

// Delivery is one copy of an inbound message for one mailbox.
type Delivery struct {
	UserID       string
	Folder       routing.Folder
	SESMessageID string
	BlobKey      string
	Size         int64
	InternalDate time.Time
	Message      *mailparse.Message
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

// Deliver stores one copy: it reserves a modseq (checking the quota), takes
// the next UID of the folder, finds the thread, then writes the message,
// counters, blob reference and a delivery marker in one transaction. A retry
// of the same SES message is reported as Duplicate; a failed attempt only
// leaves gaps in UIDs and modseqs, which IMAP allows.
func (s *Store) Deliver(ctx context.Context, d Delivery) (Delivered, error) {
	msg := d.Message
	if msg == nil {
		msg = &mailparse.Message{}
	}
	modseq, err := s.reserveModSeq(ctx, d.UserID, d.Size)
	if err != nil {
		return Delivered{}, err
	}
	uid, err := s.allocateUID(ctx, d.UserID, d.Folder)
	if err != nil {
		return Delivered{}, err
	}
	threadID, err := s.threadID(ctx, d.UserID, msg.ThreadParents())
	if err != nil {
		return Delivered{}, err
	}
	items, err := s.deliveryItems(d, msg, uid, modseq, threadID)
	if err != nil {
		return Delivered{}, err
	}
	_, err = s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: items})
	if conditionFailedAt(err, deliveryMarkerIndex) {
		return Delivered{Duplicate: true}, nil
	}
	if err != nil {
		return Delivered{}, fmt.Errorf("store: deliver %s to %s: %w", d.SESMessageID, d.UserID, err)
	}
	return Delivered{UID: uid, ModSeq: modseq, ThreadID: threadID}, nil
}

// reserveModSeq increments the user's modseq and checks the quota. Concurrent
// deliveries can overshoot the quota slightly; that is accepted.
func (s *Store) reserveModSeq(ctx context.Context, userID string, size int64) (int64, error) {
	out, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       itemKey("USR#"+userID, "#STATE"),
		UpdateExpression:          aws.String("ADD modseq :one"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":one": num(1)},
		ReturnValues:              types.ReturnValueAllNew,
	})
	if err != nil {
		return 0, fmt.Errorf("store: reserve modseq for %s: %w", userID, err)
	}
	var state struct {
		ModSeq     int64 `dynamodbav:"modseq"`
		UsedBytes  int64 `dynamodbav:"usedBytes"`
		QuotaBytes int64 `dynamodbav:"quotaBytes"`
	}
	if err := attributevalue.UnmarshalMap(out.Attributes, &state); err != nil {
		return 0, fmt.Errorf("store: decode state of %s: %w", userID, err)
	}
	if state.QuotaBytes > 0 && state.UsedBytes+size > state.QuotaBytes {
		return 0, fmt.Errorf("%w: user %s", ErrQuotaExceeded, userID)
	}
	return state.ModSeq, nil
}

// allocateUID takes the next UID of a folder, creating the folder if needed.
func (s *Store) allocateUID(ctx context.Context, userID string, folder routing.Folder) (int64, error) {
	out, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table),
		Key:       itemKey("USR#"+userID, "FLD#"+string(folder)),
		UpdateExpression: aws.String("SET #role = if_not_exists(#role, :role), #name = if_not_exists(#name, :name), " +
			"uidValidity = if_not_exists(uidValidity, :uv) ADD lastUid :one"),
		ExpressionAttributeNames: map[string]string{"#role": "role", "#name": "name"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":role": str(string(folder)), ":name": str(folderName(folder)), ":uv": num(s.now().Unix()), ":one": num(1),
		},
		ReturnValues: types.ReturnValueUpdatedNew,
	})
	if err != nil {
		return 0, fmt.Errorf("store: allocate UID in %s/%s: %w", userID, folder, err)
	}
	n, ok := out.Attributes["lastUid"].(*types.AttributeValueMemberN)
	if !ok {
		return 0, fmt.Errorf("store: allocate UID in %s/%s: no lastUid returned", userID, folder)
	}
	return strconv.ParseInt(n.Value, 10, 64)
}

// threadID returns the thread of the most recent known parent, or a new ID.
func (s *Store) threadID(ctx context.Context, userID string, parents []string) (string, error) {
	if len(parents) == 0 {
		return s.newID(), nil
	}
	keys := make([]map[string]types.AttributeValue, 0, len(parents))
	for _, p := range parents {
		keys = append(keys, itemKey(threadKey(userID, p), "#"))
	}
	out, err := s.db.BatchGetItem(ctx, &dynamodb.BatchGetItemInput{
		RequestItems: map[string]types.KeysAndAttributes{s.table: {Keys: keys}},
	})
	if err != nil {
		return "", fmt.Errorf("store: look up thread for %s: %w", userID, err)
	}
	found := map[string]string{}
	for _, item := range out.Responses[s.table] {
		pk, _ := item["PK"].(*types.AttributeValueMemberS)
		thread, _ := item["threadId"].(*types.AttributeValueMemberS)
		if pk != nil && thread != nil {
			found[pk.Value] = thread.Value
		}
	}
	for i := len(parents) - 1; i >= 0; i-- {
		if thread, ok := found[threadKey(userID, parents[i])]; ok {
			return thread, nil
		}
	}
	return s.newID(), nil
}

func (s *Store) deliveryItems(d Delivery, msg *mailparse.Message, uid, modseq int64, threadID string) ([]types.TransactWriteItem, error) {
	internalDate := d.InternalDate.UTC().Format(time.RFC3339Nano)
	message, err := attributevalue.MarshalMap(messageItem{
		PK: "USR#" + d.UserID, SK: fmt.Sprintf("MSG#%s#%010d", d.Folder, uid),
		UID: uid, FolderID: string(d.Folder), SESMessageID: d.SESMessageID, BlobKey: d.BlobKey,
		MessageID: msg.MessageID, ThreadID: threadID, InternalDate: internalDate, Size: d.Size,
		Subject: msg.Subject, From: msg.From, To: msg.To, Snippet: msg.Snippet,
		HasAttachments: msg.HasAttachments(), SearchText: msg.SearchText(), ModSeq: modseq,
		GSI1PK: "THR#" + d.UserID + "#" + threadID, GSI1SK: internalDate,
		GSI2PK: "USR#" + d.UserID, GSI2SK: fmt.Sprintf("MOD#%015d", modseq),
	})
	if err != nil {
		return nil, fmt.Errorf("store: encode message: %w", err)
	}
	items := []types.TransactWriteItem{
		{Put: &types.Put{TableName: aws.String(s.table), Item: message, ConditionExpression: aws.String("attribute_not_exists(PK)")}},
		{Put: &types.Put{
			TableName:           aws.String(s.table),
			Item:                map[string]types.AttributeValue{"PK": str("USR#" + d.UserID), "SK": str("DLV#" + d.SESMessageID), "expiresAt": num(s.expiresAt())},
			ConditionExpression: aws.String("attribute_not_exists(PK)"),
		}},
		s.update(itemKey("USR#"+d.UserID, "FLD#"+string(d.Folder)), "ADD #total :one, unseen :one, sizeBytes :size",
			map[string]string{"#total": "total"}, map[string]types.AttributeValue{":one": num(1), ":size": num(d.Size)}),
		s.update(itemKey("USR#"+d.UserID, "#STATE"), "ADD usedBytes :size", nil,
			map[string]types.AttributeValue{":size": num(d.Size)}),
		s.update(itemKey("BLOB#"+d.BlobKey, "#"), "ADD refs :one SET #size = :size",
			map[string]string{"#size": "size"}, map[string]types.AttributeValue{":one": num(1), ":size": num(d.Size)}),
	}
	if msg.MessageID != "" {
		items = append(items, s.update(itemKey(threadKey(d.UserID, msg.MessageID), "#"),
			"SET threadId = if_not_exists(threadId, :thread)", nil, map[string]types.AttributeValue{":thread": str(threadID)}))
	}
	return items, nil
}

func (s *Store) update(key map[string]types.AttributeValue, expr string, names map[string]string, values map[string]types.AttributeValue) types.TransactWriteItem {
	return types.TransactWriteItem{Update: &types.Update{
		TableName: aws.String(s.table), Key: key, UpdateExpression: aws.String(expr),
		ExpressionAttributeNames: names, ExpressionAttributeValues: values,
	}}
}

// threadKey indexes a Message-ID per user; hashing bounds the key length.
func threadKey(userID, messageID string) string {
	sum := sha1.Sum([]byte(messageID)) //nolint:gosec // see import
	return "MID#" + userID + "#" + hex.EncodeToString(sum[:])
}
