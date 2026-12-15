package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// Audit actions. Each change an admin makes is one entry in the domain's
// audit log (AUD#{domain}), written in the transaction that makes it.
const (
	AuditAliasPut    = "alias.put"
	AuditAliasDelete = "alias.delete"
)

const (
	auditTTL = 365 * 24 * time.Hour
	// auditTimeLayout has a fixed width, so sort keys sort by time.
	auditTimeLayout = "2006-01-02T15:04:05.000000000Z"
	// MaxAuditPage caps one page of ListAudit.
	MaxAuditPage    = 100
	maxCursorLength = 128
)

var (
	// ErrInvalidActor rejects a change with no one to record as its author.
	ErrInvalidActor = errors.New("store: a change needs an actor")
	// ErrNoSuchAlias means the address is not an alias.
	ErrNoSuchAlias = errors.New("store: no such alias")
)

// Actor is who makes a change: the signed-in admin, or "mailctl" for the
// operator CLI. Email is kept as it was at the time of the change.
type Actor struct {
	UserID string
	Email  string
}

func (a Actor) validate() error {
	if a.UserID == "" {
		return ErrInvalidActor
	}
	return nil
}

// AuditEntry is one recorded change.
type AuditEntry struct {
	At         time.Time
	ActorID    string
	ActorEmail string
	Action     string
	Target     string
}

// AuditPage is one page of ListAudit, newest first. NextCursor is empty on
// the last page.
type AuditPage struct {
	Entries    []AuditEntry
	NextCursor string
}

type auditItem struct {
	SK         string `dynamodbav:"SK"`
	ActorID    string `dynamodbav:"actorId"`
	ActorEmail string `dynamodbav:"actorEmail"`
	Action     string `dynamodbav:"action"`
	Target     string `dynamodbav:"target"`
}

// auditPut is the transaction item that records a change. The entry expires
// after a year (DynamoDB TTL).
func (s *Store) auditPut(domain string, by Actor, action, target string) *types.Put {
	now := s.now().UTC()
	return &types.Put{TableName: aws.String(s.table), Item: map[string]types.AttributeValue{
		"PK": str("AUD#" + domain), "SK": str(now.Format(auditTimeLayout) + "#" + s.newID()),
		"actorId": str(by.UserID), "actorEmail": str(by.Email), "action": str(action), "target": str(target),
		"expiresAt": num(now.Add(auditTTL).Unix()),
	}}
}

// ListAudit returns one page of a domain's audit log, newest first. cursor is
// the NextCursor of the previous page, or empty for the first.
func (s *Store) ListAudit(ctx context.Context, domain, cursor string, limit int) (AuditPage, error) {
	if !validKeyPart(domain) || len(cursor) > maxCursorLength || limit < 1 || limit > MaxAuditPage {
		return AuditPage{}, fmt.Errorf("%w: limit %d", ErrInvalidPage, limit)
	}
	in := s.prefixQuery("AUD#"+domain, "")
	in.ScanIndexForward = aws.Bool(false)
	in.Limit = aws.Int32(int32(limit + 1))
	if cursor != "" {
		// The partition is fixed, so a cursor cannot reach another domain.
		in.ExclusiveStartKey = itemKey("AUD#"+domain, cursor)
	}
	out, err := s.db.Query(ctx, in)
	if err != nil {
		return AuditPage{}, fmt.Errorf("store: list audit: %w", err)
	}
	items := out.Items
	more := out.LastEvaluatedKey != nil
	if len(items) > limit {
		items, more = items[:limit], true
	}
	var raw []auditItem
	if err := attributevalue.UnmarshalListOfMaps(items, &raw); err != nil {
		return AuditPage{}, fmt.Errorf("store: decode audit: %w", err)
	}
	page := AuditPage{Entries: make([]AuditEntry, 0, len(raw))}
	for _, it := range raw {
		stamp, _, _ := strings.Cut(it.SK, "#")
		at, err := time.Parse(auditTimeLayout, stamp)
		if err != nil {
			return AuditPage{}, fmt.Errorf("store: decode audit time: %w", err)
		}
		page.Entries = append(page.Entries, AuditEntry{At: at, ActorID: it.ActorID, ActorEmail: it.ActorEmail, Action: it.Action, Target: it.Target})
	}
	if more && len(raw) > 0 {
		page.NextCursor = raw[len(raw)-1].SK
	}
	return page, nil
}
