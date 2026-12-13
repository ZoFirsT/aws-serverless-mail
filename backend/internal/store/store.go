// Package store is the DynamoDB repository for the single-table data model
// (architecture section 8): the routing directory, users and folders, message
// delivery and ingest idempotency.
package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/oklog/ulid/v2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

const (
	// markerTTL keeps ingest and delivery markers longer than SQS can hold a
	// message (14 days), so a late redrive is still detected as a duplicate.
	markerTTL       = 15 * 24 * time.Hour
	conditionFailed = "ConditionalCheckFailed"
)

var (
	// ErrQuotaExceeded means the mailbox has no room for the message.
	ErrQuotaExceeded = errors.New("store: mailbox quota exceeded")
	// ErrAddressTaken means the email address already belongs to a user or alias.
	ErrAddressTaken = errors.New("store: address already exists")
	// ErrInvalidEmail rejects an address without a local part and a domain.
	ErrInvalidEmail = errors.New("store: invalid email address")
	// ErrNoSuchUser means a delivery targets a user with no state item.
	ErrNoSuchUser = errors.New("store: no such user")
	// ErrInvalidDelivery rejects key parts that are empty or contain '#'.
	ErrInvalidDelivery = errors.New("store: invalid delivery")
	// ErrContention means concurrent deliveries kept winning the race.
	ErrContention = errors.New("store: too much contention on the mailbox counters")
)

var systemFolders = []routing.Folder{routing.FolderInbox, "sent", "drafts", routing.FolderJunk, "trash", "archive"}

// SystemFolders lists the folders every user has; their IDs equal their roles.
func SystemFolders() []routing.Folder {
	return slices.Clone(systemFolders)
}

// DB is the part of the DynamoDB client the store uses.
type DB interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	BatchGetItem(ctx context.Context, in *dynamodb.BatchGetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error)
	TransactWriteItems(ctx context.Context, in *dynamodb.TransactWriteItemsInput, opts ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

// Store reads and writes the mail table.
type Store struct {
	db    DB
	table string
	now   func() time.Time
	newID func() string
}

// New returns a Store for the given table.
func New(db DB, table string) *Store {
	return &Store{db: db, table: table, now: time.Now, newID: func() string { return ulid.Make().String() }}
}

type domainItem struct {
	PK       string `dynamodbav:"PK"`
	SK       string `dynamodbav:"SK"`
	Status   string `dynamodbav:"status"`
	Type     string `dynamodbav:"type"`
	AliasOf  string `dynamodbav:"aliasOf,omitempty"`
	CatchAll string `dynamodbav:"catchAll,omitempty"`
}

type addressItem struct {
	PK      string   `dynamodbav:"PK"`
	SK      string   `dynamodbav:"SK"`
	Type    string   `dynamodbav:"type"`
	UserID  string   `dynamodbav:"userId,omitempty"`
	Targets []string `dynamodbav:"targets,omitempty"`
}

// GetDomain implements routing.Directory.
func (s *Store) GetDomain(ctx context.Context, name string) (*routing.Domain, error) {
	var item domainItem
	found, err := s.get(ctx, "DOM#"+name, "#META", &item)
	if err != nil || !found {
		return nil, err
	}
	return &routing.Domain{
		Name: name, Status: routing.DomainStatus(item.Status), Type: routing.DomainType(item.Type),
		AliasOf: item.AliasOf, CatchAll: item.CatchAll,
	}, nil
}

// GetAddress implements routing.Directory.
func (s *Store) GetAddress(ctx context.Context, email string) (*routing.AddressEntry, error) {
	var item addressItem
	found, err := s.get(ctx, "ADDR#"+email, "#", &item)
	if err != nil || !found {
		return nil, err
	}
	return &routing.AddressEntry{Email: email, Type: routing.AddressType(item.Type), UserID: item.UserID, Targets: item.Targets}, nil
}

// PutDomain creates or replaces a domain.
func (s *Store) PutDomain(ctx context.Context, d routing.Domain) error {
	return s.put(ctx, domainItem{
		PK: "DOM#" + d.Name, SK: "#META", Status: string(d.Status), Type: string(d.Type), AliasOf: d.AliasOf, CatchAll: d.CatchAll,
	})
}

// PutAddress creates or replaces an address entry.
func (s *Store) PutAddress(ctx context.Context, a routing.AddressEntry) error {
	return s.put(ctx, addressItem{PK: "ADDR#" + a.Email, SK: "#", Type: string(a.Type), UserID: a.UserID, Targets: a.Targets})
}

// NewUser is the input to CreateUser. QuotaBytes 0 means unlimited.
type NewUser struct {
	Email      string
	QuotaBytes int64
}

// User is a created mailbox owner.
type User struct {
	ID    string
	Email string
}

// CreateUser claims the address and creates the user's state and system folders
// in one transaction. It returns ErrAddressTaken if the address exists.
func (s *Store) CreateUser(ctx context.Context, in NewUser) (User, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if local, domain, ok := strings.Cut(email, "@"); !ok || local == "" || domain == "" {
		return User{}, fmt.Errorf("%w: %q", ErrInvalidEmail, in.Email)
	}
	if in.QuotaBytes < 0 {
		return User{}, fmt.Errorf("store: quota must not be negative: %d", in.QuotaBytes)
	}
	user := User{ID: s.newID(), Email: email}

	items := []types.TransactWriteItem{
		{Put: &types.Put{
			TableName:           aws.String(s.table),
			Item:                map[string]types.AttributeValue{"PK": str("ADDR#" + email), "SK": str("#"), "type": str(string(routing.AddressUser)), "userId": str(user.ID)},
			ConditionExpression: aws.String("attribute_not_exists(PK)"),
		}},
		{Put: &types.Put{
			TableName: aws.String(s.table),
			Item: map[string]types.AttributeValue{
				"PK": str("USR#" + user.ID), "SK": str("#STATE"), "email": str(email),
				"modseq": num(0), "usedBytes": num(0), "quotaBytes": num(in.QuotaBytes),
			},
		}},
	}
	for _, folder := range systemFolders {
		items = append(items, types.TransactWriteItem{Put: &types.Put{
			TableName: aws.String(s.table), Item: folderItem(user.ID, folder, s.now().Unix()),
		}})
	}
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: items})
	if cancellationCode(err, 0) == conditionFailed {
		return User{}, fmt.Errorf("%w: %s", ErrAddressTaken, email)
	}
	if err != nil {
		return User{}, fmt.Errorf("store: create user %s: %w", email, err)
	}
	return user, nil
}

// WasIngested reports whether an SES message was already fully processed.
func (s *Store) WasIngested(ctx context.Context, sesMessageID string) (bool, error) {
	var item struct{}
	return s.get(ctx, "ING#"+sesMessageID, "#", &item)
}

// MarkIngested records that an SES message was fully processed.
func (s *Store) MarkIngested(ctx context.Context, sesMessageID string) error {
	_, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table),
		Item:      map[string]types.AttributeValue{"PK": str("ING#" + sesMessageID), "SK": str("#"), "expiresAt": num(s.expiresAt())},
	})
	if err != nil {
		return fmt.Errorf("store: mark ingested %s: %w", sesMessageID, err)
	}
	return nil
}

// ClaimBounce records that the bounce for an SES message is being sent. It
// returns false if it was claimed before, so a retried message never bounces
// twice; a bounce that fails after the claim is not retried (no backscatter).
func (s *Store) ClaimBounce(ctx context.Context, sesMessageID string) (bool, error) {
	_, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(s.table),
		Item:                map[string]types.AttributeValue{"PK": str("BNC#" + sesMessageID), "SK": str("#"), "expiresAt": num(s.expiresAt())},
		ConditionExpression: aws.String("attribute_not_exists(PK)"),
	})
	var failed *types.ConditionalCheckFailedException
	switch {
	case errors.As(err, &failed):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("store: claim bounce %s: %w", sesMessageID, err)
	default:
		return true, nil
	}
}

func (s *Store) get(ctx context.Context, pk, sk string, out any) (bool, error) {
	res, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(s.table), Key: itemKey(pk, sk), ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return false, fmt.Errorf("store: get %s: %w", pk, err)
	}
	if res.Item == nil {
		return false, nil
	}
	if err := attributevalue.UnmarshalMap(res.Item, out); err != nil {
		return false, fmt.Errorf("store: decode %s: %w", pk, err)
	}
	return true, nil
}

func (s *Store) put(ctx context.Context, item any) error {
	av, err := attributevalue.MarshalMap(item)
	if err != nil {
		return fmt.Errorf("store: encode item: %w", err)
	}
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: av}); err != nil {
		return fmt.Errorf("store: put item: %w", err)
	}
	return nil
}

func (s *Store) expiresAt() int64 {
	return s.now().Add(markerTTL).Unix()
}

// folderItem is an empty folder; uidValidity is the creation time (IMAP).
func folderItem(userID string, folder routing.Folder, uidValidity int64) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"PK": str("USR#" + userID), "SK": str("FLD#" + string(folder)), "role": str(string(folder)),
		"name": str(folderName(folder)), "uidValidity": num(uidValidity),
		"lastUid": num(0), "total": num(0), "unseen": num(0), "sizeBytes": num(0),
	}
}

func folderName(f routing.Folder) string {
	name := string(f)
	if name == "" {
		return name
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

func itemKey(pk, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"PK": str(pk), "SK": str(sk)}
}

func str(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }

func num(v int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(v, 10)}
}

// cancellationCode returns why item i of a cancelled transaction failed, or "".
func cancellationCode(err error, i int) string {
	var cancelled *types.TransactionCanceledException
	if !errors.As(err, &cancelled) || i >= len(cancelled.CancellationReasons) {
		return ""
	}
	return aws.ToString(cancelled.CancellationReasons[i].Code)
}
