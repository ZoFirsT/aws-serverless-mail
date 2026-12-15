package store

import (
	"context"
	"errors"
	"fmt"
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
)

var (
	// ErrDomainChanged means the domain is gone, or its status is not the one
	// the change was decided on.
	ErrDomainChanged = errors.New("store: the domain changed since it was read")
	// ErrNoSuchAddress means a catch-all names an address that is neither a
	// mailbox nor an alias.
	ErrNoSuchAddress = errors.New("store: no such address")
)

// DomainChange is what UpdateDomain changes; nil leaves a field as it is.
// CatchAll "" removes the catch-all. ExpectStatus is the status the change
// was decided on: the write fails with ErrDomainChanged if it differs.
type DomainChange struct {
	Status       *routing.DomainStatus
	CatchAll     *string
	ExpectStatus routing.DomainStatus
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

// UpdateDomain changes a domain's status or catch-all. A status change needs
// a super admin; the domain's admin may change its catch-all, which must be
// an existing mailbox or alias on the domain.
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
	items := []types.TransactWriteItem{{Update: s.domainUpdate(name, c)}}
	if c.CatchAll != nil && *c.CatchAll != "" {
		items = append(items, types.TransactWriteItem{ConditionCheck: &types.ConditionCheck{
			TableName: aws.String(s.table), Key: itemKey("ADDR#"+*c.CatchAll, "#"),
			ConditionExpression: aws.String("attribute_exists(PK)"),
		}})
	}
	items = append(items, types.TransactWriteItem{Put: s.auditPut(name, by, AuditDomainUpdate, name, c.detail())})
	var err error
	if c.Status != nil {
		err = s.transactSuper(ctx, by, items)
	} else {
		err = s.transact(ctx, by, name, items)
	}
	switch {
	case cancellationCode(err, 0) == conditionFailed:
		return ErrDomainChanged
	case c.CatchAll != nil && *c.CatchAll != "" && cancellationCode(err, 1) == conditionFailed:
		return fmt.Errorf("%w: the catch-all", ErrNoSuchAddress)
	case err != nil:
		return fmt.Errorf("store: update domain: %w", err)
	}
	return nil
}

func (s *Store) domainUpdate(name string, c DomainChange) *types.Update {
	var set []string
	remove := ""
	names := map[string]string{"#status": "status"}
	values := map[string]types.AttributeValue{":expect": str(string(c.ExpectStatus))}
	if c.Status != nil {
		set = append(set, "#status = :status")
		values[":status"] = str(string(*c.Status))
	}
	if c.CatchAll != nil {
		if *c.CatchAll == "" {
			remove = " REMOVE catchAll"
		} else {
			set = append(set, "catchAll = :catchAll")
			values[":catchAll"] = str(*c.CatchAll)
		}
	}
	expr := strings.TrimSpace(setClause(set) + remove)
	return &types.Update{
		TableName: aws.String(s.table), Key: itemKey("DOM#"+name, domainMetaSK),
		UpdateExpression:          aws.String(expr),
		ConditionExpression:       aws.String("attribute_exists(PK) AND #status = :expect"),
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
	case c.Status == nil && c.CatchAll == nil:
		return fmt.Errorf("%w: nothing to change", ErrInvalidChange)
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
	return detail
}
