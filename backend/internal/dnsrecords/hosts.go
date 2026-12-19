package dnsrecords

import (
	"fmt"
	"slices"
	"strings"
)

// The names a hosted domain may have on the web (internal/domainhosts).
const (
	webmailLabel = "mail"
	mtaSTSLabel  = "mta-sts"
)

// mtaSTSPolicyID names the version of the MTA-STS policy, which is the same
// for every domain (infra/lib/domain-hosts-stack.ts): senders read the policy again
// when it changes. Nobody can be made to publish a new one, so a change of the
// policy reaches the domains already set up when its max_age has passed.
const mtaSTSPolicyID = "20261220"

// HostParams says whose optional records to make.
type HostParams struct {
	Domain string
	// Endpoint is the CloudFront name the domain's web names point to.
	Endpoint string
	// WebHost is the webmail's own name, if it has one: a domain that contains
	// it keeps it.
	WebHost string
	// MailFromLabel is the label of the domain's MAIL FROM, as in Params; a
	// name with other records can have no CNAME (RFC 1034 3.6.2).
	MailFromLabel string
}

// Hosts returns the records a domain may publish, in the order to publish
// them: its own names on the web, then those that make other mail servers use
// TLS and report when they cannot (RFC 8461, RFC 8460). The domain receives
// and sends mail without any of them.
func Hosts(p HostParams) ([]Record, error) {
	name, err := normalizeDomain(p.Domain)
	if err != nil {
		return nil, err
	}
	if !IsHostname(p.Endpoint) {
		return nil, fmt.Errorf("%w: the endpoint of the web names", ErrInvalidDomain)
	}
	records := []Record{
		{Type: TypeCNAME, Name: webmailLabel + "." + name, Value: p.Endpoint, Purpose: PurposeWebmail},
		{Type: TypeCNAME, Name: mtaSTSLabel + "." + name, Value: p.Endpoint, Purpose: PurposeMTASTS},
		{Type: TypeTXT, Name: "_mta-sts." + name, Value: "v=STSv1; id=" + mtaSTSPolicyID, Purpose: PurposeMTASTS},
		{Type: TypeTXT, Name: "_smtp._tls." + name, Value: "v=TLSRPTv1; rua=mailto:" + defaultDMARCLocal + "@" + name, Purpose: PurposeTLSReports},
	}
	records = slices.DeleteFunc(records, func(r Record) bool {
		return r.Type == TypeCNAME && (r.Name == strings.ToLower(p.WebHost) || r.Name == p.MailFromLabel+"."+name)
	})
	return records, checkNameLengths(records)
}

// Inbound is the MX record that brings the mail of a domain to SES in region.
func Inbound(domain, region string) Record {
	return Record{Type: TypeMX, Name: domain, Value: sprintf(inboundHostFormat, region), Priority: mxPriority, Purpose: PurposeInbound}
}
