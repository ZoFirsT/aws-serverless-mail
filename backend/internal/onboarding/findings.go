package onboarding

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	spfPrefix    = "v=spf1 "
	spfInclude   = "include:amazonses.com"
	dmarcPrefix  = "v=dmarc1"
	dmarcLabel   = "_dmarc."
	inboundHosts = "inbound-smtp.%s.amazonaws.com"
)

// findings are the records of a domain that are in place.
type findings struct {
	DKIM, MailFrom, MX, SPF, DMARC bool
}

func (f findings) complete() bool { return f.DKIM && f.MailFrom && f.MX && f.SPF && f.DMARC }
func (f findings) any() bool      { return f.DKIM || f.MailFrom || f.MX || f.SPF || f.DMARC }

// inspect asks SES and DNS which of the domain's records are in place. An
// identity SES does not have, or that is not the project's, has nothing in
// place; a failed lookup is an error, as nothing can be said this time.
func (c Checker) inspect(ctx context.Context, info store.DomainInfo) (findings, error) {
	name := info.Domain.Name
	var f findings
	status, err := c.Identities.Status(ctx, name)
	switch {
	case errors.Is(err, sesidentity.ErrNoIdentity), errors.Is(err, sesidentity.ErrNotManaged):
	case err != nil:
		return f, fmt.Errorf("onboarding: SES: %w", err)
	default:
		f.DKIM, f.MailFrom = status.DKIM, status.MailFrom
	}
	mx, err := c.DNS.Lookup(ctx, name, dnsrecords.TypeMX)
	if err != nil {
		return f, err
	}
	txt, err := c.DNS.Lookup(ctx, name, dnsrecords.TypeTXT)
	if err != nil {
		return f, err
	}
	dmarc, err := c.DNS.Lookup(ctx, dmarcLabel+name, dnsrecords.TypeTXT)
	if err != nil {
		return f, err
	}
	f.MX = slices.Contains(mxHosts(mx), fmt.Sprintf(inboundHosts, c.Region))
	f.SPF = spfAllowsSES(txt)
	f.DMARC = hasDMARC(dmarc)
	return f, nil
}

// spfAllowsSES needs exactly one SPF record (two are a permanent error, RFC
// 7208 4.5), and that one to include SES.
func spfAllowsSES(txt []string) bool {
	var spf []string
	for _, r := range txt {
		if strings.HasPrefix(strings.ToLower(r), spfPrefix) {
			spf = append(spf, strings.ToLower(r))
		}
	}
	return len(spf) == 1 && slices.Contains(strings.Fields(spf[0]), spfInclude)
}

// hasDMARC needs exactly one DMARC record (RFC 7489 6.6.3).
func hasDMARC(txt []string) bool {
	count := 0
	for _, r := range txt {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r)), dmarcPrefix) {
			count++
		}
	}
	return count == 1
}
