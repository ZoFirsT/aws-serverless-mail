package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// Audit actions for domains (#15).
const (
	AuditDomainCreate = "domain.create"
	AuditDomainDNS    = "domain.dns"
	AuditDomainUpdate = "domain.update"
	AuditDomainDelete = "domain.delete"
)

var (
	// ErrDomainChanged means the domain is gone, or its status is not the one
	// the change was decided on.
	ErrDomainChanged = errors.New("store: the domain changed since it was read")
	// ErrNoSuchAddress means a catch-all names an address that is neither a
	// mailbox nor an alias.
	ErrNoSuchAddress = errors.New("store: no such address")
	// ErrBadAliasTarget means an alias domain's target is not a hosted primary domain.
	ErrBadAliasTarget = errors.New("store: the alias target must be a hosted primary domain")
)

// DomainChange is what UpdateDomain changes; nil leaves a field as it is.
// CatchAll "" removes the catch-all. ExpectStatus is the status the change
// was decided on: the write fails with ErrDomainChanged if it differs.
type DomainChange struct {
	Status   *routing.DomainStatus
	CatchAll *string
	// AliasOf makes the domain an alias of a hosted primary domain, so mail
	// to local@domain goes to local@AliasOf; "" makes it primary again. Only
	// a super admin sets it.
	AliasOf *string
	// SendingPaused stops the domain's sending, or resumes it; only a super
	// admin or the platform sets it. Pausing a paused domain is refused
	// (ErrDomainChanged), so one breach is announced once.
	SendingPaused *bool
	ExpectStatus  routing.DomainStatus
	// ExpectAliasOf, when set, is the target the change was decided on (""
	// for a primary domain): a domain changed since is refused (ErrDomainChanged).
	ExpectAliasOf *string
}

// Empty reports a change of nothing.
func (c DomainChange) Empty() bool {
	return c.Status == nil && c.CatchAll == nil && c.AliasOf == nil && c.SendingPaused == nil
}

// CreateDomain hosts a new domain. It never replaces one (ErrDomainExists),
// so adding a domain twice cannot lift a suspension (#47). Only a super admin
// (or mailctl) adds domains.
func (s *Store) CreateDomain(ctx context.Context, by Actor, d routing.Domain) error {
	if err := by.validate(); err != nil {
		return err
	}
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
	err = s.transactSuper(ctx, by, []types.TransactWriteItem{
		{Put: &types.Put{TableName: aws.String(s.table), Item: meta, ConditionExpression: aws.String("attribute_not_exists(PK)")}},
		{Put: &types.Put{TableName: aws.String(s.table), Item: itemKey(domainRegistryPK, d.Name)}},
		{Put: s.auditPut(d.Name, by, AuditDomainCreate, d.Name, []string{"status=" + string(d.Status)})},
	})
	if cancellationCode(err, 0) == conditionFailed {
		return ErrDomainExists
	}
	if err != nil {
		return fmt.Errorf("store: create domain: %w", err)
	}
	return nil
}

// DeleteDomain takes an empty domain off the platform (ErrDomainInUse for any
// other). cleanup removes what lives outside the table, and runs while the
// domain is held and known to be empty; if it fails, the domain stays. If the
// write after it fails, the domain stays too, so cleanup must bear a second
// run. The audit log outlives the domain, for as long as its entries do. Only
// a super admin deletes domains.
func (s *Store) DeleteDomain(ctx context.Context, by Actor, name string, cleanup func(ctx context.Context) error) error {
	if err := by.validate(); err != nil {
		return err
	}
	if !dnsrecords.IsHostname(name) {
		return fmt.Errorf("%w: not a lowercase hostname", ErrInvalidDomain)
	}
	return s.whileEmpty(ctx, by, name, func(ctx context.Context, held string) error {
		if err := cleanup(ctx); err != nil {
			return err
		}
		err := s.transactSuper(ctx, by, []types.TransactWriteItem{
			{Delete: &types.Delete{
				TableName: aws.String(s.table), Key: itemKey("DOM#"+name, domainMetaSK),
				ConditionExpression:       aws.String("emptyingSince = :held"),
				ExpressionAttributeValues: map[string]types.AttributeValue{":held": str(held)},
			}},
			{Delete: &types.Delete{TableName: aws.String(s.table), Key: itemKey(domainRegistryPK, name)}},
			{Put: s.auditPut(name, by, AuditDomainDelete, name, nil)},
		})
		if cancellationCode(err, 0) == conditionFailed {
			return ErrDomainChanged
		}
		if err != nil {
			return fmt.Errorf("store: delete domain: %w", err)
		}
		return nil
	})
}

// SetDomainDNS records the DKIM tokens and MAIL FROM label SES gave a domain.
func (s *Store) SetDomainDNS(ctx context.Context, by Actor, name string, dns DomainDNS) error {
	if err := by.validate(); err != nil {
		return err
	}
	if !dnsrecords.IsHostname(name) {
		return fmt.Errorf("%w: not a lowercase hostname", ErrInvalidDomain)
	}
	tokens, err := attributevalue.Marshal(dns.DKIMTokens)
	if err != nil {
		return fmt.Errorf("store: encode DKIM tokens: %w", err)
	}
	err = s.transactSuper(ctx, by, []types.TransactWriteItem{
		{Update: &types.Update{
			TableName:                 aws.String(s.table),
			Key:                       itemKey("DOM#"+name, domainMetaSK),
			UpdateExpression:          aws.String("SET dkimTokens = :tokens, mailFrom = :mailFrom"),
			ConditionExpression:       aws.String("attribute_exists(PK)"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":tokens": tokens, ":mailFrom": str(dns.MailFromLabel)},
		}},
		{Put: s.auditPut(name, by, AuditDomainDNS, name, []string{"mailFrom=" + dns.MailFromLabel})},
	})
	if cancellationCode(err, 0) == conditionFailed {
		return ErrNoSuchDomain
	}
	if err != nil {
		return fmt.Errorf("store: set domain DNS: %w", err)
	}
	return nil
}

// UpdateDomain changes a domain's status, sending or catch-all. A status or
// sending change needs a super admin; the domain's admin may change its catch-all, which must be
// an existing mailbox or alias on the domain. Only an empty domain becomes an
// alias (ErrDomainInUse): its own addresses would get no more mail.
func (s *Store) UpdateDomain(ctx context.Context, by Actor, name string, c DomainChange) error {
	if err := by.validate(); err != nil {
		return err
	}
	if !dnsrecords.IsHostname(name) {
		return fmt.Errorf("%w: not a lowercase hostname", ErrInvalidDomain)
	}
	if err := c.validate(name); err != nil {
		return err
	}
	if c.AliasOf == nil || *c.AliasOf == "" {
		return s.writeDomainChange(ctx, by, name, c, "")
	}
	return s.whileEmpty(ctx, by, name, func(ctx context.Context, held string) error {
		return s.writeDomainChange(ctx, by, name, c, held)
	})
}

// writeDomainChange writes a checked change. held is the mark of whileEmpty,
// or "" for a change any domain may have.
func (s *Store) writeDomainChange(ctx context.Context, by Actor, name string, c DomainChange, held string) error {
	items := []types.TransactWriteItem{{Update: s.domainUpdate(name, c, held)}}
	check, checksTarget := -1, false // the item that checks the catch-all or the alias target
	switch {
	case c.CatchAll != nil && *c.CatchAll != "":
		check = len(items)
		items = append(items, types.TransactWriteItem{ConditionCheck: &types.ConditionCheck{
			TableName: aws.String(s.table), Key: itemKey("ADDR#"+*c.CatchAll, "#"),
			ConditionExpression: aws.String("attribute_exists(PK)"),
		}})
	case c.AliasOf != nil && *c.AliasOf != "":
		// The target is hosted and primary, and not about to become an alias
		// itself: aliases never chain.
		check, checksTarget = len(items), true
		items = append(items, types.TransactWriteItem{ConditionCheck: &types.ConditionCheck{
			TableName: aws.String(s.table), Key: itemKey("DOM#"+*c.AliasOf, domainMetaSK),
			ConditionExpression:      aws.String("attribute_exists(PK) AND #type <> :alias AND " + notEmptying),
			ExpressionAttributeNames: map[string]string{"#type": "type"},
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":alias": str(string(routing.DomainAlias)), ":emptyingOver": s.emptyingOver(),
			},
		}})
	}
	items = append(items, types.TransactWriteItem{Put: s.auditPut(name, by, AuditDomainUpdate, name, c.detail())})
	var err error
	if c.Status != nil || c.AliasOf != nil || c.SendingPaused != nil {
		err = s.transactSuper(ctx, by, items)
	} else {
		err = s.transact(ctx, by, name, items)
	}
	switch {
	case cancellationCode(err, 0) == conditionFailed:
		return ErrDomainChanged
	case check > 0 && cancellationCode(err, check) == conditionFailed && checksTarget:
		return ErrBadAliasTarget
	case check > 0 && cancellationCode(err, check) == conditionFailed:
		return fmt.Errorf("%w: the catch-all", ErrNoSuchAddress)
	case err != nil:
		return fmt.Errorf("store: update domain: %w", err)
	}
	return nil
}

func (s *Store) domainUpdate(name string, c DomainChange, held string) *types.Update {
	var set []string
	remove := ""
	names := map[string]string{"#status": "status"}
	values := map[string]types.AttributeValue{":expect": str(string(c.ExpectStatus))}
	if c.Status != nil {
		set = append(set, "#status = :status")
		values[":status"] = str(string(*c.Status))
	}
	var removed []string
	if c.CatchAll != nil {
		if *c.CatchAll == "" {
			removed = append(removed, "catchAll")
		} else {
			set = append(set, "catchAll = :catchAll")
			values[":catchAll"] = str(*c.CatchAll)
		}
	}
	if c.AliasOf != nil {
		names["#type"] = "type"
		if *c.AliasOf == "" {
			set = append(set, "#type = :type")
			values[":type"] = str(string(routing.DomainPrimary))
			removed = append(removed, "aliasOf")
		} else {
			set = append(set, "#type = :type", "aliasOf = :aliasOf")
			values[":type"] = str(string(routing.DomainAlias))
			values[":aliasOf"] = str(*c.AliasOf)
			// Mail to an alias domain goes to its target's addresses: a catch-all of its own would never be used.
			if c.CatchAll == nil {
				removed = append(removed, "catchAll")
			}
		}
	}
	if c.SendingPaused != nil {
		if *c.SendingPaused {
			set = append(set, "sendingPaused = :paused")
			values[":paused"] = &types.AttributeValueMemberBOOL{Value: true}
		} else {
			removed = append(removed, "sendingPaused")
		}
	}
	if held != "" {
		removed = append(removed, "emptyingSince")
		values[":held"] = str(held)
	}
	if len(removed) > 0 {
		remove = " REMOVE " + strings.Join(removed, ", ")
	}
	expr := strings.TrimSpace(setClause(set) + remove)
	condition := "attribute_exists(PK) AND #status = :expect"
	if held != "" {
		condition += " AND emptyingSince = :held"
	}
	if c.SendingPaused != nil && *c.SendingPaused {
		condition += " AND attribute_not_exists(sendingPaused)"
	}
	// Decided on a primary domain, or setting a catch-all: an alias domain's
	// mail goes to its target, so it has no catch-all of its own.
	stillPrimary := c.ExpectAliasOf != nil && *c.ExpectAliasOf == ""
	ownCatchAll := c.CatchAll != nil && *c.CatchAll != "" && c.AliasOf == nil
	if stillPrimary || ownCatchAll {
		condition += " AND #type <> :aliasType"
		names["#type"] = "type"
		values[":aliasType"] = str(string(routing.DomainAlias))
	}
	if c.ExpectAliasOf != nil && *c.ExpectAliasOf != "" {
		condition += " AND aliasOf = :expectAlias"
		values[":expectAlias"] = str(*c.ExpectAliasOf)
	}
	return &types.Update{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+name, domainMetaSK),
		UpdateExpression:          aws.String(expr),
		ConditionExpression:       aws.String(condition),
		ExpressionAttributeNames:  names,
		ExpressionAttributeValues: values,
	}
}

func setClause(set []string) string {
	if len(set) == 0 {
		return ""
	}
	return "SET " + strings.Join(set, ", ")
}

// validate allows the statuses an admin sets by hand: ACTIVE and SUSPENDED.
// The others belong to the onboarding checks (#16).
func (c DomainChange) validate(domain string) error {
	switch {
	case c.Empty():
		return fmt.Errorf("%w: nothing to change", ErrInvalidChange)
	case c.AliasOf != nil && *c.AliasOf != "" && (*c.AliasOf == domain || !dnsrecords.IsHostname(*c.AliasOf)):
		return fmt.Errorf("%w: an alias of another hosted domain", ErrInvalidChange)
	case c.AliasOf != nil && *c.AliasOf != "" && c.CatchAll != nil && *c.CatchAll != "":
		return fmt.Errorf("%w: an alias domain has no catch-all", ErrInvalidChange)
	case c.ExpectStatus == "":
		return fmt.Errorf("%w: no expected status", ErrInvalidChange)
	case c.Status != nil && *c.Status != routing.DomainActive && *c.Status != routing.DomainSuspended:
		return fmt.Errorf("%w: status must be ACTIVE or SUSPENDED", ErrInvalidChange)
	case c.CatchAll != nil && *c.CatchAll != "" && !onDomain(*c.CatchAll, domain):
		return fmt.Errorf("%w: the catch-all must be an address on the domain", ErrInvalidChange)
	}
	return nil
}

func onDomain(address, domain string) bool {
	local, ok := strings.CutSuffix(address, "@"+domain)
	return ok && ValidLocalPart(local)
}

func (c DomainChange) detail() []string {
	var detail []string
	if c.Status != nil {
		detail = append(detail, "status="+string(*c.Status))
	}
	if c.CatchAll != nil {
		detail = append(detail, "catchAll="+*c.CatchAll)
	}
	if c.AliasOf != nil {
		detail = append(detail, "aliasOf="+*c.AliasOf)
	}
	if c.SendingPaused != nil {
		detail = append(detail, "sendingPaused="+strconv.FormatBool(*c.SendingPaused))
	}
	return detail
}
