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
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// The directory index lets the admin API (#15) list domains, mailboxes and
// aliases with a Query, never a Scan (architecture section 8):
//
//	DOMAINS        / {domain}      the registry of hosted domains
//	DOM#{domain}   / #META         the domain: status, type, DNS details
//	DOM#{domain}   / USR#{local}   a mailbox: userId, email, cognitoSub
//	DOM#{domain}   / ALS#{local}   an alias: email, targets
const (
	domainRegistryPK = "DOMAINS"
	domainMetaSK     = "#META"
	userEntryPrefix  = "USR#"
	aliasEntryPrefix = "ALS#"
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
		return fmt.Errorf("%w: %q", ErrInvalidDomain, d.Name)
	}
	if d.Status == "" || d.Type == "" {
		return fmt.Errorf("%w: %s needs a status and a type", ErrInvalidDomain, d.Name)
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
		return fmt.Errorf("%w: %s", ErrDomainExists, d.Name)
	}
	if err != nil {
		return fmt.Errorf("store: create domain %s: %w", d.Name, err)
	}
	return nil
}

// SetDomainDNS records the DKIM tokens and MAIL FROM label SES gave a domain.
func (s *Store) SetDomainDNS(ctx context.Context, name string, dns DomainDNS) error {
	if !dnsrecords.IsHostname(name) {
		return fmt.Errorf("%w: %q", ErrInvalidDomain, name)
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
		return fmt.Errorf("%w: %s", ErrNoSuchDomain, name)
	}
	if err != nil {
		return fmt.Errorf("store: set DNS of %s: %w", name, err)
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
			return nil, fmt.Errorf("store: decode domain %s: %w", name, err)
		}
		domains = append(domains, item.info(name))
	}
	return domains, nil
}

// ListUsers returns one page of a domain's mailboxes, sorted by local part.
// cursor is the NextCursor of the previous page, or empty for the first.
func (s *Store) ListUsers(ctx context.Context, domain, cursor string, limit int) (UserPage, error) {
	if !validKeyPart(domain) || (cursor != "" && !validKeyPart(cursor)) || limit < 1 || limit > MaxUserPage {
		return UserPage{}, fmt.Errorf("%w: domain %q, limit %d", ErrInvalidPage, domain, limit)
	}
	in := s.prefixQuery("DOM#"+domain, userEntryPrefix)
	// One extra item tells whether another page exists, so a full last page
	// is not followed by an empty one.
	in.Limit = aws.Int32(int32(limit + 1))
	if cursor != "" {
		in.ExclusiveStartKey = itemKey("DOM#"+domain, userEntryPrefix+cursor)
	}
	out, err := s.db.Query(ctx, in)
	if err != nil {
		return UserPage{}, fmt.Errorf("store: list users of %s: %w", domain, err)
	}
	items, more := out.Items, out.LastEvaluatedKey != nil
	if len(items) > limit {
		items, more = items[:limit], true
	}
	var entries []userEntry
	if err := attributevalue.UnmarshalListOfMaps(items, &entries); err != nil {
		return UserPage{}, fmt.Errorf("store: decode users of %s: %w", domain, err)
	}
	users, err := s.summarize(ctx, entries)
	if err != nil {
		return UserPage{}, err
	}
	page := UserPage{Users: users}
	if more && len(items) > 0 {
		page.NextCursor = strings.TrimPrefix(attrString(items[len(items)-1], "SK"), userEntryPrefix)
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

// PutAlias creates an alias or replaces its targets. The domain must be
// hosted (ErrNoSuchDomain), and an alias never takes over a mailbox's
// address (ErrAddressTaken). Duplicate targets are dropped. Whether a target
// may be on another domain is the caller's decision (it depends on the role).
// Errors name no address (ADR-013).
func (s *Store) PutAlias(ctx context.Context, email string, targets []string) error {
	local, domain, err := splitAddress(email)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidAlias, err)
	}
	targets = uniqueStrings(targets)
	if len(targets) == 0 || len(targets) > MaxAliasTargets {
		return fmt.Errorf("%w: needs 1 to %d targets, got %d", ErrInvalidAlias, MaxAliasTargets, len(targets))
	}
	for i, target := range targets {
		if _, _, err := splitAddress(target); err != nil {
			return fmt.Errorf("%w: target %d is not a valid address", ErrInvalidAlias, i+1)
		}
	}
	list, err := attributevalue.Marshal(targets)
	if err != nil {
		return fmt.Errorf("store: encode alias targets: %w", err)
	}
	address := map[string]types.AttributeValue{"PK": str("ADDR#" + email), "SK": str("#"), "type": str(string(routing.AddressAlias)), "targets": list}
	entry := map[string]types.AttributeValue{"PK": str("DOM#" + domain), "SK": str(aliasEntryPrefix + local), "email": str(email), "targets": list}
	_, err = s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: &types.Put{
			TableName: aws.String(s.table), Item: address,
			ConditionExpression:       aws.String("attribute_not_exists(PK) OR #type = :alias"),
			ExpressionAttributeNames:  map[string]string{"#type": "type"},
			ExpressionAttributeValues: map[string]types.AttributeValue{":alias": str(string(routing.AddressAlias))},
		}},
		{ConditionCheck: s.domainHosted(domain)},
		{Put: &types.Put{TableName: aws.String(s.table), Item: entry}},
	}})
	if cancellationCode(err, 0) == conditionFailed {
		return fmt.Errorf("%w: the address is a mailbox", ErrAddressTaken)
	}
	if cancellationCode(err, 1) == conditionFailed {
		return fmt.Errorf("%w: %s", ErrNoSuchDomain, domain)
	}
	if err != nil {
		return fmt.Errorf("store: put alias on %s: %w", domain, err)
	}
	return nil
}

// ListAliases returns a domain's aliases, sorted by local part.
func (s *Store) ListAliases(ctx context.Context, domain string) ([]Alias, error) {
	if !validKeyPart(domain) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidDomain, domain)
	}
	items, err := s.queryAll(ctx, "DOM#"+domain, aliasEntryPrefix)
	if err != nil {
		return nil, err
	}
	var entries []aliasEntry
	if err := attributevalue.UnmarshalListOfMaps(items, &entries); err != nil {
		return nil, fmt.Errorf("store: decode aliases of %s: %w", domain, err)
	}
	aliases := make([]Alias, len(entries))
	for i, e := range entries {
		aliases[i] = Alias(e)
	}
	return aliases, nil
}

// domainHosted is a transaction check that the domain exists, so no address
// is created on a domain nobody hosts (and later inherits).
func (s *Store) domainHosted(domain string) *types.ConditionCheck {
	return &types.ConditionCheck{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+domain, domainMetaSK),
		ConditionExpression: aws.String("attribute_exists(PK)"),
	}
}

// splitAddress checks that email is lowercase, on a hostname, and safe in a
// key and in a mail header: no '#', no space and no control character. The
// error names no address (ADR-013).
func splitAddress(email string) (local, domain string, err error) {
	local, domain, ok := strings.Cut(email, "@")
	unsafe := strings.ContainsFunc(local, func(r rune) bool { return r <= ' ' || r == 0x7f || r == '#' || r == '@' })
	if !ok || local == "" || unsafe || !dnsrecords.IsHostname(domain) || email != strings.ToLower(email) {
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
			return nil, fmt.Errorf("store: query %s: %w", pk, err)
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
