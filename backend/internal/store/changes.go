package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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

// changesCursor is where a read of GSI2 stopped, and the highest modseq seen
// so far, so a page that ends inside one modseq loses nothing.
type changesCursor struct {
	PK     string `json:"pk"`
	SK     string `json:"sk"`
	GSI2SK string `json:"g"`
	ModSeq int64  `json:"m"`
}

// Changes reads the user's changes after since, from GSI2. Tombstones last
// 30 days: a client whose modseq is older must reload its folders.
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
		if page.Cursor, err = encodeCursor(out.LastEvaluatedKey, page.ModSeq); err != nil {
			return ChangePage{}, err
		}
	}
	return page, nil
}

func (s *Store) changesQuery(owner string, since int64, cursor string, limit int32) (*dynamodb.QueryInput, int64, error) {
	names, projection := projectionOf(append([]string{"SK"}, messageAttributes...))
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
	c, err := decodeCursor(cursor, owner)
	if err != nil {
		return nil, 0, err
	}
	in.ExclusiveStartKey = map[string]types.AttributeValue{
		"PK": str(c.PK), "SK": str(c.SK), "GSI2PK": str(owner), "GSI2SK": str(c.GSI2SK),
	}
	return in, c.ModSeq, nil
}

// add sorts the items into messages and tombstones, and moves ModSeq on.
func (p *ChangePage) add(items []map[string]types.AttributeValue) error {
	for _, item := range items {
		sk, _ := item["SK"].(*types.AttributeValueMemberS)
		if sk != nil && strings.HasPrefix(sk.Value, "TMB#") {
			var r Removed
			if err := attributevalue.UnmarshalMap(item, &r); err != nil {
				return err
			}
			p.Removed = append(p.Removed, r)
			p.ModSeq = max(p.ModSeq, r.ModSeq)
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

func encodeCursor(key map[string]types.AttributeValue, modseq int64) (string, error) {
	var c changesCursor
	pk, sk, g := key["PK"].(*types.AttributeValueMemberS), key["SK"].(*types.AttributeValueMemberS), key["GSI2SK"].(*types.AttributeValueMemberS)
	if pk == nil || sk == nil || g == nil {
		return "", fmt.Errorf("store: changes stopped at an incomplete key")
	}
	c.PK, c.SK, c.GSI2SK, c.ModSeq = pk.Value, sk.Value, g.Value, modseq
	raw, err := json.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("store: encode changes cursor: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// decodeCursor accepts only a cursor on the owner's own items.
func decodeCursor(cursor, owner string) (changesCursor, error) {
	var c changesCursor
	if len(cursor) > maxChangesCursorLength {
		return c, fmt.Errorf("%w: too long", ErrInvalidCursor)
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return c, fmt.Errorf("%w: not a cursor", ErrInvalidCursor)
	}
	ownItem := strings.HasPrefix(c.SK, "MSG#") || strings.HasPrefix(c.SK, "TMB#")
	if c.PK != owner || !ownItem || !strings.HasPrefix(c.GSI2SK, "MOD#") || c.ModSeq < 0 {
		return c, fmt.Errorf("%w: not this user's", ErrInvalidCursor)
	}
	return c, nil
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
