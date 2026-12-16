package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// ErrInvalidCursor is a changes cursor this store did not give to this user.
var ErrInvalidCursor = errors.New("store: invalid changes cursor")

// maxChangesCursorLength bounds a changes cursor before it is decoded.
const maxChangesCursorLength = 512

// Removed says a message left a folder: it was moved, deleted, or a draft
// was replaced. UIDs are never reused in a folder, so a client may apply it
// more than once.
type Removed struct {
	Folder string `dynamodbav:"folderId" json:"folder"`
	UID    int64  `dynamodbav:"uid" json:"uid"`
	ModSeq int64  `dynamodbav:"modseq" json:"modseq"`
}

// ChangePage is what changed after a modseq, oldest change first: messages
// as they are now, and tombstones (#75). Cursor, when set, continues this
// read; once it is empty, ModSeq is the modseq to ask from next time.
type ChangePage struct {
	Messages []Message
	Removed  []Removed
	ModSeq   int64
	Cursor   string
}

// changesCursor is where a read of GSI2 stopped. The read is in modseq
// order, so the key's own modseq is the highest seen so far.
type changesCursor struct {
	PK     string `json:"pk"`
	SK     string `json:"sk"`
	GSI2SK string `json:"g"`
}

// changesAttributes are what a change needs: the message as it is listed, or
// a tombstone's folder, UID and modseq. sesMessageId and blobKey stay out.
var changesAttributes = []string{
	"SK", "folderId", "uid", "threadId", "internalDate", "size", "subject", "from", "to",
	"snippet", "hasAttachments", "flags", "modseq", "delivery",
}

// Changes reads the user's changes after since, from GSI2. Tombstones last
// 30 days: a client whose modseq is older must reload its folders. GSI2 is
// eventually consistent and its items can appear out of order, so a client
// asks again from a little before its modseq; a change applies twice safely.
func (s *Store) Changes(ctx context.Context, userID string, since int64, cursor string, limit int32) (ChangePage, error) {
	if !validKeyPart(userID) || since < 0 || limit <= 0 {
		return ChangePage{}, fmt.Errorf("%w: user %q, since %d, limit %d", ErrInvalidKey, userID, since, limit)
	}
	owner := "USR#" + userID
	in, seen, err := s.changesQuery(owner, since, cursor, limit)
	if err != nil {
		return ChangePage{}, err
	}
	out, err := s.db.Query(ctx, in)
	if err != nil {
		return ChangePage{}, fmt.Errorf("store: changes of %s: %w", userID, err)
	}
	page := ChangePage{Messages: []Message{}, Removed: []Removed{}, ModSeq: max(since, seen)}
	if err := page.add(out.Items); err != nil {
		return ChangePage{}, fmt.Errorf("store: decode changes of %s: %w", userID, err)
	}
	if out.LastEvaluatedKey != nil {
		if page.Cursor, err = encodeCursor(out.LastEvaluatedKey); err != nil {
			return ChangePage{}, err
		}
	}
	return page, nil
}

func (s *Store) changesQuery(owner string, since int64, cursor string, limit int32) (*dynamodb.QueryInput, int64, error) {
	names, projection := projectionOf(changesAttributes)
	in := &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		IndexName:                 aws.String("GSI2"),
		KeyConditionExpression:    aws.String("GSI2PK = :pk AND GSI2SK > :since"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": str(owner), ":since": str("MOD#" + pad(since))},
		ExpressionAttributeNames:  names,
		ProjectionExpression:      aws.String(projection),
		Limit:                     aws.Int32(limit),
	}
	if cursor == "" {
		return in, 0, nil
	}
	c, modseq, err := decodeCursor(cursor, owner)
	if err != nil {
		return nil, 0, err
	}
	in.ExclusiveStartKey = map[string]types.AttributeValue{
		"PK": str(c.PK), "SK": str(c.SK), "GSI2PK": str(owner), "GSI2SK": str(c.GSI2SK),
	}
	return in, modseq, nil
}

// add sorts the items into messages and tombstones, and moves ModSeq on. An
// item of any other kind on GSI2 is not a change a client knows; it is left out.
func (p *ChangePage) add(items []map[string]types.AttributeValue) error {
	for _, item := range items {
		sk, _ := item["SK"].(*types.AttributeValueMemberS)
		switch {
		case sk == nil:
			continue
		case strings.HasPrefix(sk.Value, "TMB#"):
			var r Removed
			if err := attributevalue.UnmarshalMap(item, &r); err != nil {
				return err
			}
			p.Removed = append(p.Removed, r)
			p.ModSeq = max(p.ModSeq, r.ModSeq)
			continue
		case !strings.HasPrefix(sk.Value, "MSG#"):
			continue
		}
		var m Message
		if err := attributevalue.UnmarshalMap(item, &m); err != nil {
			return err
		}
		p.Messages = append(p.Messages, withEmptyLists(m))
		p.ModSeq = max(p.ModSeq, m.ModSeq)
	}
	return nil
}

func encodeCursor(key map[string]types.AttributeValue) (string, error) {
	pk, _ := key["PK"].(*types.AttributeValueMemberS)
	sk, _ := key["SK"].(*types.AttributeValueMemberS)
	g, _ := key["GSI2SK"].(*types.AttributeValueMemberS)
	if pk == nil || sk == nil || g == nil {
		return "", fmt.Errorf("store: changes stopped at an incomplete key")
	}
	raw, err := json.Marshal(changesCursor{PK: pk.Value, SK: sk.Value, GSI2SK: g.Value})
	if err != nil {
		return "", fmt.Errorf("store: encode changes cursor: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// decodeCursor accepts only a cursor on the owner's own messages and
// tombstones, and returns the modseq its key stands at.
func decodeCursor(cursor, owner string) (changesCursor, int64, error) {
	var c changesCursor
	if len(cursor) > maxChangesCursorLength {
		return c, 0, fmt.Errorf("%w: too long", ErrInvalidCursor)
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return c, 0, fmt.Errorf("%w: not a cursor", ErrInvalidCursor)
	}
	ownItem := strings.HasPrefix(c.SK, "MSG#") || strings.HasPrefix(c.SK, "TMB#")
	modseq, err := strconv.ParseInt(strings.TrimPrefix(c.GSI2SK, "MOD#"), 10, 64)
	if c.PK != owner || !ownItem || c.GSI2SK != "MOD#"+pad(modseq) || err != nil || modseq < 0 {
		return c, 0, fmt.Errorf("%w: not this user's", ErrInvalidCursor)
	}
	return c, modseq, nil
}

// CurrentModSeq is the user's latest modseq: where a client that has just
// loaded its folders starts asking for changes.
func (s *Store) CurrentModSeq(ctx context.Context, userID string) (int64, error) {
	if !validKeyPart(userID) {
		return 0, fmt.Errorf("%w: user ID %q", ErrInvalidKey, userID)
	}
	out, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:            aws.String(s.table),
		Key:                  itemKey("USR#"+userID, "#STATE"),
		ProjectionExpression: aws.String("modseq"),
		ConsistentRead:       aws.Bool(true),
	})
	if err != nil {
		return 0, fmt.Errorf("store: modseq of %s: %w", userID, err)
	}
	if out.Item == nil {
		return 0, fmt.Errorf("%w: %s", ErrNoSuchUser, userID)
	}
	var state struct {
		ModSeq int64 `dynamodbav:"modseq"`
	}
	if err := attributevalue.UnmarshalMap(out.Item, &state); err != nil {
		return 0, fmt.Errorf("store: decode modseq of %s: %w", userID, err)
	}
	return state.ModSeq, nil
}
