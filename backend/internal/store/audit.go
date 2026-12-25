package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

// Audit actions. Each change an admin makes is one entry in the domain's
// audit log (AUD#{domain}), written in the transaction that makes it.
const (
	AuditAliasPut    = "alias.put"
	AuditAliasDelete = "alias.delete"
	AuditUserCreate  = "user.create"
	AuditUserLink    = "user.link"
	AuditUserUpdate  = "user.update"
	AuditUserDelete  = "user.delete"
	// Resets of a sign-in, recorded before Cognito changes (RecordReset).
	AuditPasswordReset = "user.password_reset"
	AuditTotpReset     = "user.totp_reset"
	// AuditPasswordRecover is a user who set a new password with a code sent
	// to their recovery address (RedeemResetCode).
	AuditPasswordRecover = "user.password_recover"
	// AuditMailImport is mail of another host put in a mailbox (#163).
	AuditMailImport = "mail.import"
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
	// ErrActorNotAllowed means the actor's principal no longer allows the
	// change when it is written: suspended, demoted or moved since the request
	// was authorized. An actor that is neither a person with a sign-in nor
	// the system is never allowed.
	ErrActorNotAllowed = errors.New("store: the actor may no longer make this change")
)

// Actor is who makes a change. A person has the Sub of their Cognito user:
// each write checks, in its transaction, that this principal is still an
// active admin of the domain. Code that acts by itself has no principal to
// check, and says so with SystemActor (#78). Email is kept as it was at the
// time of the change.
type Actor struct {
	UserID string
	Email  string
	Sub    string
	// system is set by SystemActor only, so no other package can make an
	// actor that skips the check by leaving a field out.
	system bool
}

// SystemActor is the platform itself: the operator CLI, the domain checker or
// an automatic pause, under the name the audit log shows. The store does not
// check its rights, which are those of its IAM role, so code that serves a
// request must never use it (internal/integration checks that it does not).
func SystemActor(name string) Actor {
	return Actor{UserID: name, system: true}
}

// transact writes items, plus a check that the actor may still change the
// domain. The check goes last, so the callers' indexes stay valid.
func (s *Store) transact(ctx context.Context, by Actor, domain string, items []types.TransactWriteItem) error {
	return s.transactChecked(ctx, by, s.actorCheck(by, domain), items)
}

// transactSuper is transact for changes only a super admin may make, such as
// adding a domain or changing its status.
func (s *Store) transactSuper(ctx context.Context, by Actor, items []types.TransactWriteItem) error {
	return s.transactChecked(ctx, by, s.superCheck(by), items)
}

func (s *Store) transactChecked(ctx context.Context, by Actor, check *types.ConditionCheck, items []types.TransactWriteItem) error {
	if !by.system {
		items = append(items, types.TransactWriteItem{ConditionCheck: check})
	}
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: items})
	if !by.system && cancellationCode(err, len(items)-1) == conditionFailed {
		return ErrActorNotAllowed
	}
	if conflicted(err) {
		// Wrapped, not replaced: callers still read each item's reason.
		return fmt.Errorf("%w: %w", ErrBusy, err)
	}
	return err
}

// conflicted reports whether a transaction was cancelled because another
// transaction was changing one of its items.
func conflicted(err error) bool {
	var cancelled *types.TransactionCanceledException
	if !errors.As(err, &cancelled) {
		return false
	}
	for _, reason := range cancelled.CancellationReasons {
		if aws.ToString(reason.Code) == transactionConflict {
			return true
		}
	}
	return false
}

// actorCheck requires the actor's principal to be active and a super admin,
// or the domain's admin.
func (s *Store) actorCheck(by Actor, domain string) *types.ConditionCheck {
	return &types.ConditionCheck{
		TableName: aws.String(s.table), Key: itemKey("SUB#"+by.Sub, "#"),
		ConditionExpression:      aws.String("userId = :uid AND #status = :active AND (#role = :super OR (#role = :admin AND #domain = :domain))"),
		ExpressionAttributeNames: map[string]string{"#status": "status", "#role": "role", "#domain": "domain"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":uid": str(by.UserID), ":active": str(string(auth.StatusActive)), ":domain": str(domain),
			":super": str(string(auth.RoleSuperAdmin)), ":admin": str(string(auth.RoleDomainAdmin)),
		},
	}
}

// superCheck requires the actor's principal to be an active super admin.
func (s *Store) superCheck(by Actor) *types.ConditionCheck {
	return &types.ConditionCheck{
		TableName: aws.String(s.table), Key: itemKey("SUB#"+by.Sub, "#"),
		ConditionExpression:      aws.String("userId = :uid AND #status = :active AND #role = :super"),
		ExpressionAttributeNames: map[string]string{"#status": "status", "#role": "role"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":uid": str(by.UserID), ":active": str(string(auth.StatusActive)), ":super": str(string(auth.RoleSuperAdmin)),
		},
	}
}

func (a Actor) validate() error {
	switch {
	case a.UserID == "":
		return ErrInvalidActor
	case a.system != (a.Sub == ""):
		return ErrActorNotAllowed
	}
	return nil
}

// AuditEntry is one recorded change. Detail holds what the target became,
// such as an alias's targets.
type AuditEntry struct {
	At         time.Time
	ActorID    string
	ActorEmail string
	Action     string
	Target     string
	Detail     []string
}

// AuditPage is one page of ListAudit, newest first. NextCursor is empty on
// the last page.
type AuditPage struct {
	Entries    []AuditEntry
	NextCursor string
}

type auditItem struct {
	SK         string   `dynamodbav:"SK"`
	ActorID    string   `dynamodbav:"actorId"`
	ActorEmail string   `dynamodbav:"actorEmail"`
	Action     string   `dynamodbav:"action"`
	Target     string   `dynamodbav:"target"`
	Detail     []string `dynamodbav:"detail"`
}

// auditPut is the transaction item that records a change. It never
// replaces an entry, and the entry expires after a year (DynamoDB TTL).
func (s *Store) auditPut(domain string, by Actor, action, target string, detail []string) *types.Put {
	now := s.now().UTC()
	item := map[string]types.AttributeValue{
		"PK": str("AUD#" + domain), "SK": str(now.Format(auditTimeLayout) + "#" + s.newID()),
		"actorId": str(by.UserID), "actorEmail": str(by.Email), "action": str(action), "target": str(target),
		"expiresAt": num(now.Add(auditTTL).Unix()),
	}
	if len(detail) > 0 {
		list := make([]types.AttributeValue, len(detail))
		for i, d := range detail {
			list[i] = str(d)
		}
		item["detail"] = &types.AttributeValueMemberL{Value: list}
	}
	return &types.Put{TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(PK)")}
}

// ListAudit returns one page of a domain's audit log, newest first. cursor is
// the NextCursor of the previous page, or empty for the first.
func (s *Store) ListAudit(ctx context.Context, domain, cursor string, limit int) (AuditPage, error) {
	if !validKeyPart(domain) || !validAuditCursor(cursor) || limit < 1 || limit > MaxAuditPage {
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
		page.Entries = append(page.Entries, AuditEntry{
			At: at, ActorID: it.ActorID, ActorEmail: it.ActorEmail, Action: it.Action, Target: it.Target, Detail: it.Detail,
		})
	}
	if more && len(raw) > 0 {
		page.NextCursor = raw[len(raw)-1].SK
	}
	return page, nil
}

// validAuditCursor accepts empty (the first page) or a sort key ListAudit
// returned: a timestamp, '#' and an ID.
func validAuditCursor(cursor string) bool {
	if cursor == "" {
		return true
	}
	stamp, id, ok := strings.Cut(cursor, "#")
	if !ok || id == "" || len(cursor) > maxCursorLength || strings.Contains(id, "#") {
		return false
	}
	_, err := time.Parse(auditTimeLayout, stamp)
	return err == nil
}
