package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// Errors from this file name no domain or address (ADR-013): the API logs
// them, and the request ID ties a log line to its request.
//
// The directory index lets the admin API (#15) list domains, mailboxes and
// aliases with a Query, never a Scan (architecture section 8):
//
//	DOMAINS        / {domain}      the registry of hosted domains
//	DOM#{domain}   / #META         the domain: status, type, DNS details
//	MBX#{domain}   / {local}       a mailbox: userId, email, cognitoSub
//	ALS#{domain}   / {local}       an alias: email, targets
//
// Mailbox and alias entries have their own partitions, so the API, which
// writes them, needs no write access to DOM# (domain status, catch-all).
const (
	domainRegistryPK = "DOMAINS"
	domainMetaSK     = "#META"
	mailboxPKPrefix  = "MBX#"
	aliasPKPrefix    = "ALS#"
	// legacyUserPrefix and legacyAliasPrefix are where mailbox and alias
	// entries lived before they had their own partitions
	// (DOM#{domain} / USR#{local} and ALS#{local}); Reindex moves them.
	legacyUserPrefix  = "USR#"
	legacyAliasPrefix = "ALS#"
	// MaxUserPage caps one page of ListUsers.
	MaxUserPage = 100
	// MaxAliasTargets keeps an alias item small and its fan-out bounded.
	MaxAliasTargets = 50
	maxBatchKeys    = 100
	maxBatchPasses  = 5
	// batchRetryDelay doubles on each pass over unprocessed keys (throttling).
	batchRetryDelay = 50 * time.Millisecond
)

var (
	// ErrDomainExists means CreateDomain found the domain already hosted.
	ErrDomainExists = errors.New("store: domain already exists")
	// ErrNoSuchDomain means the domain is not hosted.
	ErrNoSuchDomain = errors.New("store: no such domain")
	// ErrInvalidDomain rejects a name that is not a lowercase hostname.
	ErrInvalidDomain = errors.New("store: invalid domain name")
	// ErrInvalidAlias rejects a bad alias address or target list.
	ErrInvalidAlias = errors.New("store: invalid alias")
	// ErrInvalidPage rejects a bad cursor or page size.
	ErrInvalidPage = errors.New("store: invalid page")
)

// DomainDNS holds what SES gave the domain, so its DNS records can be shown.
type DomainDNS struct {
	DKIMTokens    []string
	MailFromLabel string
}

// DomainInfo is a hosted domain with its DNS details.
type DomainInfo struct {
	Domain routing.Domain
	DNS    DomainDNS
}

// UserSummary is one row of a domain's mailbox list. Role and Status are
// empty, and SignIn false, while the mailbox has no Cognito user.
type UserSummary struct {
	UserID     string
	Email      string
	Role       auth.Role
	Status     auth.Status
	QuotaBytes int64
	UsedBytes  int64
	SignIn     bool
}

// UserPage is one page of ListUsers. NextCursor is empty on the last page.
type UserPage struct {
	Users      []UserSummary
	NextCursor string
}

// Alias forwards an address on a hosted domain to one or more targets.
type Alias struct {
	Email   string
	Targets []string
}

type domainItem struct {
	PK         string   `dynamodbav:"PK"`
	SK         string   `dynamodbav:"SK"`
	Status     string   `dynamodbav:"status"`
	Type       string   `dynamodbav:"type"`
	AliasOf    string   `dynamodbav:"aliasOf,omitempty"`
	CatchAll   string   `dynamodbav:"catchAll,omitempty"`
	DKIMTokens []string `dynamodbav:"dkimTokens,omitempty"`
	MailFrom   string   `dynamodbav:"mailFrom,omitempty"`
}

type userEntry struct {
	UserID     string `dynamodbav:"userId"`
	Email      string `dynamodbav:"email"`
	CognitoSub string `dynamodbav:"cognitoSub"`
}

type aliasEntry struct {
	Email   string   `dynamodbav:"email"`
	Targets []string `dynamodbav:"targets"`
}

// CreateDomain hosts a new domain. It never replaces one (ErrDomainExists),
// so adding a domain twice cannot lift a suspension (#47).
func (s *Store) CreateDomain(ctx context.Context, d routing.Domain) error {
	if !dnsrecords.IsHostname(d.Name) {
		return fmt.Errorf("%w: not a lowercase hostname", ErrInvalidDomain)
	}
	if d.Status == "" || d.Type == "" {
		return fmt.Errorf("%w: needs a status and a type", ErrInvalidDomain)
	}
	meta, err := attributevalue.MarshalMap(domainItem{
		PK: "DOM#" + d.Name, SK: domainMetaSK, Status: string(d.Status), Type: string(d.Type),
		AliasOf: d.AliasOf, CatchAll: d.CatchAll,
	})
	if err != nil {
		return fmt.Errorf("store: encode domain: %w", err)
	}
	_, err = s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: &types.Put{TableName: aws.String(s.table), Item: meta, ConditionExpression: aws.String("attribute_not_exists(PK)")}},
		{Put: &types.Put{TableName: aws.String(s.table), Item: itemKey(domainRegistryPK, d.Name)}},
	}})
	if cancellationCode(err, 0) == conditionFailed {
		return ErrDomainExists
	}
	if err != nil {
		return fmt.Errorf("store: create domain: %w", err)
	}
	return nil
}

// SetDomainDNS records the DKIM tokens and MAIL FROM label SES gave a domain.
func (s *Store) SetDomainDNS(ctx context.Context, name string, dns DomainDNS) error {
	if !dnsrecords.IsHostname(name) {
		return fmt.Errorf("%w: not a lowercase hostname", ErrInvalidDomain)
	}
	tokens, err := attributevalue.Marshal(dns.DKIMTokens)
	if err != nil {
		return fmt.Errorf("store: encode DKIM tokens: %w", err)
	}
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       itemKey("DOM#"+name, domainMetaSK),
		UpdateExpression:          aws.String("SET dkimTokens = :tokens, mailFrom = :mailFrom"),
		ConditionExpression:       aws.String("attribute_exists(PK)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":tokens": tokens, ":mailFrom": str(dns.MailFromLabel)},
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return ErrNoSuchDomain
	}
	if err != nil {
		return fmt.Errorf("store: set domain DNS: %w", err)
	}
	return nil
}

// GetDomain implements routing.Directory.
func (s *Store) GetDomain(ctx context.Context, name string) (*routing.Domain, error) {
	info, err := s.GetDomainInfo(ctx, name)
	if err != nil || info == nil {
		return nil, err
	}
	return &info.Domain, nil
}

// GetDomainInfo returns a domain with its DNS details; a missing one is nil, nil.
func (s *Store) GetDomainInfo(ctx context.Context, name string) (*DomainInfo, error) {
	var item domainItem
	found, err := s.get(ctx, "DOM#"+name, domainMetaSK, &item)
	if err != nil || !found {
		return nil, err
	}
	info := item.info(name)
	return &info, nil
}

func (item domainItem) info(name string) DomainInfo {
	return DomainInfo{
		Domain: routing.Domain{
			Name: name, Status: routing.DomainStatus(item.Status), Type: routing.DomainType(item.Type),
			AliasOf: item.AliasOf, CatchAll: item.CatchAll,
		},
		DNS: DomainDNS{DKIMTokens: item.DKIMTokens, MailFromLabel: item.MailFrom},
	}
}

// ListDomains returns every hosted domain, sorted by name.
func (s *Store) ListDomains(ctx context.Context) ([]DomainInfo, error) {
	registry, err := s.queryAll(ctx, domainRegistryPK, "")
	if err != nil {
		return nil, err
	}
	keys := make([]map[string]types.AttributeValue, 0, len(registry))
	names := make([]string, 0, len(registry))
	for _, entry := range registry {
		name := attrString(entry, "SK")
		names = append(names, name)
		keys = append(keys, itemKey("DOM#"+name, domainMetaSK))
	}
	found, err := s.batchGet(ctx, keys)
	if err != nil {
		return nil, err
	}
	domains := make([]DomainInfo, 0, len(names))
	for _, name := range names {
		raw, ok := found[keyID("DOM#"+name, domainMetaSK)]
		if !ok {
			// Written in one transaction with the registry, so only a
			// hand-deleted #META gets here; the domain is not hosted.
			continue
		}
		var item domainItem
		if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
			return nil, fmt.Errorf("store: decode a domain: %w", err)
		}
		domains = append(domains, item.info(name))
	}
	return domains, nil
}

// ListUsers returns one page of a domain's mailboxes, sorted by local part.
// cursor is the NextCursor of the previous page, or empty for the first.
func (s *Store) ListUsers(ctx context.Context, domain, cursor string, limit int) (UserPage, error) {
	if !validKeyPart(domain) || (cursor != "" && !validKeyPart(cursor)) || limit < 1 || limit > MaxUserPage {
		return UserPage{}, fmt.Errorf("%w: limit %d", ErrInvalidPage, limit)
	}
	in := s.prefixQuery(mailboxPKPrefix+domain, "")
	// One extra item tells whether another page exists, so a full last page
	// is not followed by an empty one.
	in.Limit = aws.Int32(int32(limit + 1))
	if cursor != "" {
		in.ExclusiveStartKey = itemKey(mailboxPKPrefix+domain, cursor)
	}
	out, err := s.db.Query(ctx, in)
	if err != nil {
		return UserPage{}, fmt.Errorf("store: list users: %w", err)
	}
	items, more := out.Items, out.LastEvaluatedKey != nil
	if len(items) > limit {
		items, more = items[:limit], true
	}
	var entries []userEntry
	if err := attributevalue.UnmarshalListOfMaps(items, &entries); err != nil {
		return UserPage{}, fmt.Errorf("store: decode users: %w", err)
	}
	users, err := s.summarize(ctx, entries)
	if err != nil {
		return UserPage{}, err
	}
	page := UserPage{Users: users}
	if more && len(items) > 0 {
		page.NextCursor = attrString(items[len(items)-1], "SK")
	}
	return page, nil
}

// summarize adds each mailbox's quota (#STATE) and sign-in (SUB#) in one batch.
func (s *Store) summarize(ctx context.Context, entries []userEntry) ([]UserSummary, error) {
	keys := make([]map[string]types.AttributeValue, 0, 2*len(entries))
	for _, e := range entries {
		keys = append(keys, itemKey("USR#"+e.UserID, "#STATE"))
		if e.CognitoSub != "" {
			keys = append(keys, itemKey("SUB#"+e.CognitoSub, "#"))
		}
	}
	found, err := s.batchGet(ctx, keys)
	if err != nil {
		return nil, err
	}
	users := make([]UserSummary, 0, len(entries))
	for _, e := range entries {
		u := UserSummary{UserID: e.UserID, Email: e.Email}
		if raw, ok := found[keyID("USR#"+e.UserID, "#STATE")]; ok {
			var state struct {
				QuotaBytes int64 `dynamodbav:"quotaBytes"`
				UsedBytes  int64 `dynamodbav:"usedBytes"`
			}
			if err := attributevalue.UnmarshalMap(raw, &state); err != nil {
				return nil, fmt.Errorf("store: decode state of %s: %w", e.UserID, err)
			}
			u.QuotaBytes, u.UsedBytes = state.QuotaBytes, state.UsedBytes
		}
		// A sign-in counts only if it still points back at this mailbox.
		if p, ok := found[keyID("SUB#"+e.CognitoSub, "#")]; ok && e.CognitoSub != "" && attrString(p, "userId") == e.UserID {
			u.Role, u.Status, u.SignIn = auth.Role(attrString(p, "role")), auth.Status(attrString(p, "status")), true
		}
		users = append(users, u)
	}
	return users, nil
}

// domainHosted is a transaction check that the domain exists and is not
// suspended, so no address is created on a domain nobody hosts (and later
// inherits) or changed on a suspended one. Onboarding statuses are allowed:
// a domain's admin sets it up before it is ACTIVE.
func (s *Store) domainHosted(domain string) *types.ConditionCheck {
	return &types.ConditionCheck{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+domain, domainMetaSK),
		ConditionExpression:      aws.String("attribute_exists(PK) AND #status IN (:pending, :verifying, :active, :failed)"),
		ExpressionAttributeNames: map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pending": str(string(routing.DomainPendingDNS)), ":verifying": str(string(routing.DomainVerifying)),
			":active": str(string(routing.DomainActive)), ":failed": str(string(routing.DomainFailed)),
		},
	}
}

// localPartPattern is an allow-list: lowercase letters, digits, and single
// '.', '_', '+' or '-' between them. It is safe in a key, a header and the
// UI, and SES delivers to it.
var localPartPattern = regexp.MustCompile(`^[a-z0-9]+([._+-][a-z0-9]+)*$`)

// maxLocalPartLength is the RFC 5321 limit.
const maxLocalPartLength = 64

// ValidLocalPart reports whether local may be the part of an address before '@'.
func ValidLocalPart(local string) bool {
	return len(local) <= maxLocalPartLength && localPartPattern.MatchString(local)
}

// splitAddress checks that email is a lowercase local part (ValidLocalPart)
// on a hostname. The error names no address (ADR-013).
func splitAddress(email string) (local, domain string, err error) {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || !ValidLocalPart(local) || !dnsrecords.IsHostname(domain) {
		return "", "", ErrInvalidEmail
	}
	return local, domain, nil
}

// uniqueStrings returns list without repeats, in first-seen order.
func uniqueStrings(list []string) []string {
	seen := make(map[string]bool, len(list))
	out := make([]string, 0, len(list))
	for _, v := range list {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func (s *Store) prefixQuery(pk, skPrefix string) *dynamodb.QueryInput {
	in := &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		KeyConditionExpression:    aws.String("PK = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": str(pk)},
		ConsistentRead:            aws.Bool(true),
	}
	if skPrefix != "" {
		in.KeyConditionExpression = aws.String("PK = :pk AND begins_with(SK, :prefix)")
		in.ExpressionAttributeValues[":prefix"] = str(skPrefix)
	}
	return in
}

// queryAll reads every item of pk whose SK starts with skPrefix.
func (s *Store) queryAll(ctx context.Context, pk, skPrefix string) ([]map[string]types.AttributeValue, error) {
	in := s.prefixQuery(pk, skPrefix)
	var items []map[string]types.AttributeValue
	for {
		out, err := s.db.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("store: query: %w", err)
		}
		items = append(items, out.Items...)
		if out.LastEvaluatedKey == nil {
			return items, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

// batchGet reads items by key, at most maxBatchKeys a call, and returns them
// by keyID. Repeated keys are read once (DynamoDB rejects a request that
// repeats one). Unprocessed keys are retried with backoff; any still left
// after maxBatchPasses are an error, never a silent gap.
func (s *Store) batchGet(ctx context.Context, keys []map[string]types.AttributeValue) (map[string]map[string]types.AttributeValue, error) {
	keys = uniqueKeys(keys)
	found := map[string]map[string]types.AttributeValue{}
	for start := 0; start < len(keys); start += maxBatchKeys {
		chunk := keys[start:min(start+maxBatchKeys, len(keys))]
		request := map[string]types.KeysAndAttributes{s.table: {Keys: chunk, ConsistentRead: aws.Bool(true)}}
		for pass := 0; len(request) > 0; pass++ {
			if pass == maxBatchPasses {
				return nil, fmt.Errorf("store: batch get: %d keys still unprocessed", len(request[s.table].Keys))
			}
			if err := s.waitBeforePass(ctx, pass); err != nil {
				return nil, err
			}
			out, err := s.db.BatchGetItem(ctx, &dynamodb.BatchGetItemInput{RequestItems: request})
			if err != nil {
				return nil, fmt.Errorf("store: batch get: %w", err)
			}
			for _, item := range out.Responses[s.table] {
				found[keyID(attrString(item, "PK"), attrString(item, "SK"))] = item
			}
			request = out.UnprocessedKeys
		}
	}
	return found, nil
}

// waitBeforePass sleeps before every retry pass, doubling each time.
func (s *Store) waitBeforePass(ctx context.Context, pass int) error {
	if pass == 0 {
		return nil
	}
	timer := time.NewTimer(s.retryDelay << (pass - 1))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("store: batch get: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

func uniqueKeys(keys []map[string]types.AttributeValue) []map[string]types.AttributeValue {
	seen := make(map[string]bool, len(keys))
	out := make([]map[string]types.AttributeValue, 0, len(keys))
	for _, k := range keys {
		id := keyID(attrString(k, "PK"), attrString(k, "SK"))
		if !seen[id] {
			seen[id] = true
			out = append(out, k)
		}
	}
	return out
}

func keyID(pk, sk string) string { return pk + "\x00" + sk }

func attrString(item map[string]types.AttributeValue, name string) string {
	if v, ok := item[name].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}
