// Package dnsrecords builds the DNS records a mail domain must publish so that
// Amazon SES can receive and send mail for it, and renders them as a BIND zone
// snippet that Cloudflare (or any DNS host) can import.
//
// The record set follows docs/dns-setup.md: inbound MX, SPF, three Easy DKIM
// CNAMEs, a custom MAIL FROM subdomain (MX + SPF) and DMARC.
package dnsrecords

// Type is a DNS resource record type.
type Type string

// Record types used by a mail domain.
const (
	TypeMX    Type = "MX"
	TypeTXT   Type = "TXT"
	TypeCNAME Type = "CNAME"
)

// Purpose says why a record exists, so a UI can explain or translate it.
type Purpose string

// Record purposes.
const (
	PurposeInbound  Purpose = "inbound"
	PurposeSPF      Purpose = "spf"
	PurposeDKIM     Purpose = "dkim"
	PurposeMailFrom Purpose = "mail-from"
	PurposeDMARC    Purpose = "dmarc"
)

// Purposes of the optional records (Hosts).
const (
	PurposeWebmail    Purpose = "webmail"
	PurposeMTASTS     Purpose = "mta-sts"
	PurposeTLSReports Purpose = "tls-reports"
)

const (
	mxPriority         = 10
	spfValue           = "v=spf1 include:amazonses.com ~all"
	defaultMailFrom    = "bounce"
	defaultDMARCLocal  = "dmarc"
	recordsPerDomain   = 8
	inboundHostFormat  = "inbound-smtp.%s.amazonaws.com"
	feedbackHostFormat = "feedback-smtp.%s.amazonses.com"
)

// Record is one DNS record. Name and Value are fully qualified, lowercase and
// carry no trailing dot. Priority is set for MX records only.
type Record struct {
	Type     Type
	Name     string
	Value    string
	Priority int
	Purpose  Purpose
}

// Params describes a mail domain hosted on SES.
type Params struct {
	// Domain is the mail domain, e.g. "company-a.com". Unicode (IDN) names
	// such as Thai domains are converted to punycode.
	Domain string
	// Region is the SES region that receives mail, e.g. "ap-southeast-1".
	Region string
	// DKIMTokens are the three Easy DKIM tokens returned by SES.
	DKIMTokens []string
	// MailFromLabel is the custom MAIL FROM subdomain label. Empty means "bounce".
	MailFromLabel string
	// DMARCReportTo receives DMARC aggregate reports. Empty means
	// "dmarc@<domain>". A mailbox on another domain needs that domain to
	// authorize the reports with a "_report._dmarc" record.
	DMARCReportTo string
}

// Required validates p and returns the records the domain must publish, in a
// stable order: inbound MX, SPF, DKIM x3, MAIL FROM MX, MAIL FROM SPF, DMARC.
func Required(p Params) ([]Record, error) {
	cfg, err := resolve(p)
	if err != nil {
		return nil, err
	}
	records := build(cfg)
	if err := checkNameLengths(records); err != nil {
		return nil, err
	}
	return records, nil
}

func build(c resolved) []Record {
	records := make([]Record, 0, recordsPerDomain)
	records = append(records,
		Inbound(c.domain, c.region),
		Record{Type: TypeTXT, Name: c.domain, Value: spfValue, Purpose: PurposeSPF},
	)

	dkimTarget := dkimDomain(c.region)
	for _, token := range c.dkimTokens {
		records = append(records, Record{
			Type:    TypeCNAME,
			Name:    token + "._domainkey." + c.domain,
			Value:   token + "." + dkimTarget,
			Purpose: PurposeDKIM,
		})
	}

	mailFrom := c.mailFromLabel + "." + c.domain
	return append(records,
		Record{Type: TypeMX, Name: mailFrom, Value: sprintf(feedbackHostFormat, c.region), Priority: mxPriority, Purpose: PurposeMailFrom},
		Record{Type: TypeTXT, Name: mailFrom, Value: spfValue, Purpose: PurposeMailFrom},
		Record{Type: TypeTXT, Name: "_dmarc." + c.domain, Value: dmarcValue(c.dmarcMailbox), Purpose: PurposeDMARC},
	)
}

// dmarcValue starts in monitoring mode (p=none); move to quarantine once the
// aggregate reports show only legitimate senders.
func dmarcValue(mailbox string) string {
	return "v=DMARC1; p=none; rua=mailto:" + mailbox + "; adkim=s"
}
