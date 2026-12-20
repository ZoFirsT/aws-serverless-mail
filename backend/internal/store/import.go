package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// ImportState is what an import must know about a mailbox before it starts.
type ImportState struct {
	// Imported holds the messages that an import stored before, also those
	// the user has moved or deleted since.
	Imported map[string]bool
	// QuotaBytes 0 means unlimited.
	UsedBytes, QuotaBytes int64
}

// ImportState reports which of the messages (by their SESMessageID) were
// imported into the mailbox before, and how full it is.
func (s *Store) ImportState(ctx context.Context, userID string, ids []string) (ImportState, error) {
	if !validKeyPart(userID) {
		return ImportState{}, fmt.Errorf("%w: user ID %q", ErrInvalidKey, userID)
	}
	var state userState
	found, err := s.get(ctx, "USR#"+userID, "#STATE", &state)
	if err != nil {
		return ImportState{}, err
	}
	if !found {
		return ImportState{}, fmt.Errorf("%w: %s", ErrNoSuchUser, userID)
	}
	keys := make([]map[string]types.AttributeValue, 0, len(ids))
	for _, id := range ids {
		keys = append(keys, itemKey("USR#"+userID, Delivery{SESMessageID: id}.marker()))
	}
	markers, err := s.batchGet(ctx, keys)
	if err != nil {
		return ImportState{}, err
	}
	imported := make(map[string]bool, len(markers))
	for _, id := range ids {
		if markers[keyID("USR#"+userID, Delivery{SESMessageID: id}.marker())] != nil {
			imported[id] = true
		}
	}
	return ImportState{Imported: imported, UsedBytes: state.UsedBytes, QuotaBytes: state.QuotaBytes}, nil
}

// EnsureFolder adds a folder of the user's own, with no role, unless the
// mailbox has one with this ID.
func (s *Store) EnsureFolder(ctx context.Context, userID, id, name string) error {
	if !validKeyPart(userID) || !validKeyPart(id) {
		return fmt.Errorf("%w: user ID %q, folder %q", ErrInvalidKey, userID, id)
	}
	item := folderItem(userID, routing.Folder(id), s.now().Unix())
	item["name"] = str(name)
	delete(item, "role")
	_, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(PK)"),
	})
	var exists *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &exists) {
		return fmt.Errorf("store: add folder %s to %s: %w", id, userID, err)
	}
	return nil
}

// RecordImport writes the audit entry of an import into a mailbox. It is made
// before the first message, so no import goes unrecorded.
func (s *Store) RecordImport(ctx context.Context, by Actor, email string, messages int, bytes int64) error {
	if err := by.validate(); err != nil {
		return err
	}
	if _, err := s.mailboxEntry(ctx, email); err != nil {
		return err
	}
	_, domain, err := splitAddress(email)
	if err != nil {
		return err
	}
	detail := []string{"messages=" + strconv.Itoa(messages), "bytes=" + strconv.FormatInt(bytes, 10)}
	return s.transact(ctx, by, domain, []types.TransactWriteItem{{Put: s.auditPut(domain, by, AuditMailImport, email, detail)}})
}
