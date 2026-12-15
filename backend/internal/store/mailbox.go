package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// ErrInvalidKey rejects a read whose key parts are empty, contain '#', or
// are out of range.
var ErrInvalidKey = errors.New("store: invalid key")

// Folder is one mailbox folder with its counters.
type Folder struct {
	ID          string `dynamodbav:"-" json:"id"`
	SK          string `dynamodbav:"SK" json:"-"`
	Name        string `dynamodbav:"name" json:"name"`
	Role        string `dynamodbav:"role" json:"role,omitempty"`
	Total       int64  `dynamodbav:"total" json:"total"`
	Unseen      int64  `dynamodbav:"unseen" json:"unseen"`
	SizeBytes   int64  `dynamodbav:"sizeBytes" json:"sizeBytes"`
	UIDValidity int64  `dynamodbav:"uidValidity" json:"-"`
}

// Message is the index entry of one stored message. The keys of its stored
// copy stay on the server.
type Message struct {
	Folder         string              `dynamodbav:"folderId" json:"folder"`
	UID            int64               `dynamodbav:"uid" json:"uid"`
	ThreadID       string              `dynamodbav:"threadId" json:"threadId"`
	InternalDate   string              `dynamodbav:"internalDate" json:"internalDate"`
	Size           int64               `dynamodbav:"size" json:"size"`
	Subject        string              `dynamodbav:"subject" json:"subject"`
	From           []mailparse.Address `dynamodbav:"from" json:"from"`
	To             []mailparse.Address `dynamodbav:"to" json:"to"`
	Snippet        string              `dynamodbav:"snippet" json:"snippet"`
	HasAttachments bool                `dynamodbav:"hasAttachments" json:"hasAttachments"`
	Flags          []string            `dynamodbav:"flags,stringset" json:"flags"`
	ModSeq         int64               `dynamodbav:"modseq" json:"modseq"`
	// Delivery is, on a Sent copy, how far each recipient's copy got (#20).
	Delivery     map[string]RecipientState `dynamodbav:"delivery,omitempty" json:"delivery,omitempty"`
	SESMessageID string                    `dynamodbav:"sesMessageId" json:"-"`
	BlobKey      string                    `dynamodbav:"blobKey" json:"-"`
}

// MessagePage is one page of a folder, newest first. NextUID is the cursor of
// the next page, or 0 when there is none.
type MessagePage struct {
	Messages []Message
	NextUID  int64
}

// messageAttributes are the attributes Message reads; searchText stays out.
var messageAttributes = []string{
	"folderId", "uid", "threadId", "internalDate", "size", "subject", "from", "to",
	"snippet", "hasAttachments", "flags", "modseq", "delivery", "sesMessageId", "blobKey",
}

// ListFolders returns a user's folders: the system folders in their usual
// order, then the others by name.
func (s *Store) ListFolders(ctx context.Context, userID string) ([]Folder, error) {
	if !validKeyPart(userID) {
		return nil, fmt.Errorf("%w: user ID %q", ErrInvalidKey, userID)
	}
	pages := dynamodb.NewQueryPaginator(s.db, &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		KeyConditionExpression:    aws.String("PK = :pk AND begins_with(SK, :prefix)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": str("USR#" + userID), ":prefix": str("FLD#")},
	})
	var folders []Folder
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("store: list folders of %s: %w", userID, err)
		}
		var items []Folder
		if err := attributevalue.UnmarshalListOfMaps(page.Items, &items); err != nil {
			return nil, fmt.Errorf("store: decode folders of %s: %w", userID, err)
		}
		folders = append(folders, items...)
	}
	for i := range folders {
		folders[i].ID = folders[i].SK[len("FLD#"):]
	}
	slices.SortStableFunc(folders, compareFolders)
	return folders, nil
}

func compareFolders(a, b Folder) int {
	rank := func(f Folder) int {
		if i := slices.Index(systemFolders, routing.Folder(f.ID)); i >= 0 {
			return i
		}
		return len(systemFolders)
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Name, b.Name))
}

// ListMessages returns up to limit messages of a folder with UIDs below
// beforeUID, newest first; a beforeUID of 0 starts at the newest.
func (s *Store) ListMessages(ctx context.Context, userID, folder string, beforeUID int64, limit int32) (MessagePage, error) {
	if err := validateMessageKey(userID, folder); err != nil {
		return MessagePage{}, err
	}
	if beforeUID < 0 || limit <= 0 {
		return MessagePage{}, fmt.Errorf("%w: cursor %d, limit %d", ErrInvalidKey, beforeUID, limit)
	}
	names, projection := projectionOf(messageAttributes)
	in := &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		KeyConditionExpression:    aws.String("PK = :pk AND begins_with(SK, :prefix)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": str("USR#" + userID), ":prefix": str("MSG#" + folder + "#")},
		ExpressionAttributeNames:  names,
		ProjectionExpression:      aws.String(projection),
		ScanIndexForward:          aws.Bool(false),
		Limit:                     aws.Int32(limit),
	}
	if beforeUID > 0 {
		in.ExclusiveStartKey = itemKey("USR#"+userID, messageSK(folder, beforeUID))
	}
	out, err := s.db.Query(ctx, in)
	if err != nil {
		return MessagePage{}, fmt.Errorf("store: list messages of %s: %w", userID, err)
	}
	messages := make([]Message, 0, len(out.Items))
	if err := attributevalue.UnmarshalListOfMaps(out.Items, &messages); err != nil {
		return MessagePage{}, fmt.Errorf("store: decode messages of %s: %w", userID, err)
	}
	for i := range messages {
		messages[i] = withEmptyLists(messages[i])
	}
	page := MessagePage{Messages: messages}
	if out.LastEvaluatedKey != nil && len(messages) > 0 {
		page.NextUID = messages[len(messages)-1].UID
	}
	return page, nil
}

// GetMessage returns one message, or nil when the user has no such message.
func (s *Store) GetMessage(ctx context.Context, userID, folder string, uid int64) (*Message, error) {
	if err := validateMessageKey(userID, folder); err != nil {
		return nil, err
	}
	if uid <= 0 {
		return nil, fmt.Errorf("%w: UID %d", ErrInvalidKey, uid)
	}
	var m Message
	found, err := s.get(ctx, "USR#"+userID, messageSK(folder, uid), &m)
	if err != nil || !found {
		return nil, err
	}
	m = withEmptyLists(m)
	return &m, nil
}

// withEmptyLists turns missing lists into empty ones, so clients get [] and
// never null. Delivery writes no flags, and DynamoDB cannot store an empty set.
func withEmptyLists(m Message) Message {
	if m.Flags == nil {
		m.Flags = []string{}
	}
	if m.From == nil {
		m.From = []mailparse.Address{}
	}
	if m.To == nil {
		m.To = []mailparse.Address{}
	}
	return m
}

func validateMessageKey(userID, folder string) error {
	if !validKeyPart(userID) || !validKeyPart(folder) {
		return fmt.Errorf("%w: user ID %q, folder %q", ErrInvalidKey, userID, folder)
	}
	return nil
}

func messageSK(folder string, uid int64) string {
	return fmt.Sprintf("MSG#%s#%010d", folder, uid)
}

// projectionOf aliases every attribute, since several are reserved words.
func projectionOf(attrs []string) (map[string]string, string) {
	names := make(map[string]string, len(attrs))
	projection := ""
	for i, a := range attrs {
		alias := fmt.Sprintf("#a%d", i)
		names[alias] = a
		if i > 0 {
			projection += ", "
		}
		projection += alias
	}
	return names, projection
}
