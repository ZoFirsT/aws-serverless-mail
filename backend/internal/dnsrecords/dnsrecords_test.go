package dnsrecords

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

var validTokens = []string{
	"abcdefghijklmnopqrstuvwxyz012345",
	"bcdefghijklmnopqrstuvwxyz0123456",
	"cdefghijklmnopqrstuvwxyz01234567",
}

func validParams() Params {
	return Params{
		Domain:     "company-a.com",
		Region:     "ap-southeast-1",
		DKIMTokens: append([]string(nil), validTokens...),
	}
}

func TestRequired_ReturnsAllRecordsForValidDomain(t *testing.T) {
	// Arrange
	p := validParams()

	// Act
	got, err := Required(p)

	// Assert
	if err != nil {
		t.Fatalf("Required() unexpected error: %v", err)
	}
	want := []Record{
		{Type: TypeMX, Name: "company-a.com", Value: "inbound-smtp.ap-southeast-1.amazonaws.com", Priority: 10, Purpose: PurposeInbound},
		{Type: TypeTXT, Name: "company-a.com", Value: "v=spf1 include:amazonses.com ~all", Purpose: PurposeSPF},
		{Type: TypeCNAME, Name: validTokens[0] + "._domainkey.company-a.com", Value: validTokens[0] + ".dkim.amazonses.com", Purpose: PurposeDKIM},
		{Type: TypeCNAME, Name: validTokens[1] + "._domainkey.company-a.com", Value: validTokens[1] + ".dkim.amazonses.com", Purpose: PurposeDKIM},
		{Type: TypeCNAME, Name: validTokens[2] + "._domainkey.company-a.com", Value: validTokens[2] + ".dkim.amazonses.com", Purpose: PurposeDKIM},
		{Type: TypeMX, Name: "bounce.company-a.com", Value: "feedback-smtp.ap-southeast-1.amazonses.com", Priority: 10, Purpose: PurposeMailFrom},
		{Type: TypeTXT, Name: "bounce.company-a.com", Value: "v=spf1 include:amazonses.com ~all", Purpose: PurposeMailFrom},
		{Type: TypeTXT, Name: "_dmarc.company-a.com", Value: "v=DMARC1; p=none; rua=mailto:dmarc@company-a.com; adkim=s", Purpose: PurposeDMARC},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Required() mismatch\n got: %#v\nwant: %#v", got, want)
	}
}

func TestRequired_NormalizesDomain(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "uppercase and trailing dot", input: " Company-A.COM. ", want: "company-a.com"},
		{name: "subdomain", input: "mail.example.co.th", want: "mail.example.co.th"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := validParams()
			p.Domain = tc.input

			got, err := Required(p)

			if err != nil {
				t.Fatalf("Required() unexpected error: %v", err)
			}
			if got[0].Name != tc.want {
				t.Errorf("MX name = %q, want %q", got[0].Name, tc.want)
			}
		})
	}
}

func TestRequired_ConvertsThaiIDNToPunycode(t *testing.T) {
	p := validParams()
	p.Domain = "ตัวอย่าง.ไทย"

	got, err := Required(p)

	if err != nil {
		t.Fatalf("Required() unexpected error: %v", err)
	}
	name := got[0].Name
	if !strings.HasPrefix(name, "xn--") || !strings.HasSuffix(name, ".xn--o3cw4h") {
		t.Errorf("MX name = %q, want punycode ending in .xn--o3cw4h", name)
	}
}

func TestRequired_RejectsInvalidDomain(t *testing.T) {
	tests := []struct {
		name   string
		domain string
	}{
		{name: "empty", domain: ""},
		{name: "single label", domain: "localhost"},
		{name: "leading hyphen", domain: "-bad.com"},
		{name: "trailing hyphen", domain: "bad-.com"},
		{name: "empty label", domain: "a..com"},
		{name: "space", domain: "exa mple.com"},
		{name: "underscore", domain: "under_score.com"},
		{name: "label longer than 63", domain: strings.Repeat("a", 64) + ".com"},
		{name: "name longer than 253", domain: strings.Repeat("a.", 127) + "com"},
		{name: "numeric TLD (IP address)", domain: "1.2.3.4"},
		{name: "generated DKIM name longer than 253", domain: longDomain247()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := validParams()
			p.Domain = tc.domain

			_, err := Required(p)

			if !errors.Is(err, ErrInvalidDomain) {
				t.Errorf("Required(%q) error = %v, want ErrInvalidDomain", tc.domain, err)
			}
		})
	}
}

func TestRequired_RejectsRegionWithoutReceiving(t *testing.T) {
	tests := []struct {
		name    string
		region  string
		wantErr error
	}{
		{name: "empty", region: "", wantErr: ErrInvalidRegion},
		{name: "malformed", region: "mars-1", wantErr: ErrInvalidRegion},
		{name: "thailand has no SES receiving", region: "ap-southeast-7", wantErr: ErrRegionNoReceiving},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := validParams()
			p.Region = tc.region

			_, err := Required(p)

			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Required(region=%q) error = %v, want %v", tc.region, err, tc.wantErr)
			}
		})
	}
}

func TestRequired_UsesRegionSpecificDKIMDomain(t *testing.T) {
	p := validParams()
	p.Region = "af-south-1"

	got, err := Required(p)

	if err != nil {
		t.Fatalf("Required() unexpected error: %v", err)
	}
	want := validTokens[0] + ".dkim.af-south-1.amazonses.com"
	if got[2].Value != want {
		t.Errorf("DKIM target = %q, want %q", got[2].Value, want)
	}
}

func TestRequired_RejectsInvalidDKIMTokens(t *testing.T) {
	tests := []struct {
		name   string
		tokens []string
	}{
		{name: "nil", tokens: nil},
		{name: "two tokens", tokens: validTokens[:2]},
		{name: "uppercase", tokens: []string{strings.ToUpper(validTokens[0]), validTokens[1], validTokens[2]}},
		{name: "dot injection", tokens: []string{"abc.evil.com", validTokens[1], validTokens[2]}},
		{name: "too short", tokens: []string{"abc", validTokens[1], validTokens[2]}},
		{name: "longer than a DNS label", tokens: []string{strings.Repeat("a", 64), validTokens[1], validTokens[2]}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := validParams()
			p.DKIMTokens = tc.tokens

			_, err := Required(p)

			if !errors.Is(err, ErrInvalidDKIMTokens) {
				t.Errorf("Required() error = %v, want ErrInvalidDKIMTokens", err)
			}
		})
	}
}

func TestRequired_CustomMailFromLabelAndDMARCMailbox(t *testing.T) {
	p := validParams()
	p.MailFromLabel = "MAIL"
	p.DMARCReportTo = "reports@monitor.example.net"

	got, err := Required(p)

	if err != nil {
		t.Fatalf("Required() unexpected error: %v", err)
	}
	if got[5].Name != "mail.company-a.com" || got[6].Name != "mail.company-a.com" {
		t.Errorf("MAIL FROM names = %q, %q, want mail.company-a.com", got[5].Name, got[6].Name)
	}
	wantDMARC := "v=DMARC1; p=none; rua=mailto:reports@monitor.example.net; adkim=s"
	if got[7].Value != wantDMARC {
		t.Errorf("DMARC = %q, want %q", got[7].Value, wantDMARC)
	}
}

func TestRequired_RejectsInvalidMailFromLabel(t *testing.T) {
	for _, label := range []string{"bad.label", "-x", "x-", "has space", strings.Repeat("a", 64)} {
		t.Run(label, func(t *testing.T) {
			p := validParams()
			p.MailFromLabel = label

			_, err := Required(p)

			if !errors.Is(err, ErrInvalidMailFromLabel) {
				t.Errorf("Required(MailFromLabel=%q) error = %v, want ErrInvalidMailFromLabel", label, err)
			}
		})
	}
}

// longDomain247 is a valid 247-character domain whose DKIM record name
// ("<32-char token>._domainkey." + domain) would exceed 253 characters.
func longDomain247() string {
	return strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." +
		strings.Repeat("c", 63) + "." + strings.Repeat("d", 55)
}

func TestRequired_AcceptsIDNDMARCMailboxAsPunycode(t *testing.T) {
	p := validParams()
	p.DMARCReportTo = "reports@münchen.de"

	got, err := Required(p)

	if err != nil {
		t.Fatalf("Required() unexpected error: %v", err)
	}
	want := "v=DMARC1; p=none; rua=mailto:reports@xn--mnchen-3ya.de; adkim=s"
	if got[7].Value != want {
		t.Errorf("DMARC = %q, want %q", got[7].Value, want)
	}
}

func TestRequired_RejectsInvalidDMARCMailbox(t *testing.T) {
	invalid := []string{
		"not-an-email",
		"Name <a@b.com>",
		"a@b.com; p=reject",
		"a@",
		"a!10m@x.com",  // "!" is the DMARC report-size suffix
		"a%2c@x.com",   // percent-encoded rua separator
		"ü@x.com",      // non-ASCII local part
		"a @x.com",     // invisible no-break space
		"a@[1.2.3.4]",  // IP literal
		"a@x",          // single-label domain
		"two@at@x.com", // more than one @
		strings.Repeat("a", 65) + "@x.com",
	}
	for _, addr := range invalid {
		t.Run(addr, func(t *testing.T) {
			p := validParams()
			p.DMARCReportTo = addr

			_, err := Required(p)

			if !errors.Is(err, ErrInvalidDMARCMailbox) {
				t.Errorf("Required(DMARCReportTo=%q) error = %v, want ErrInvalidDMARCMailbox", addr, err)
			}
		})
	}
}

func TestRequired_DoesNotMutateInputTokens(t *testing.T) {
	p := validParams()
	before := append([]string(nil), p.DKIMTokens...)

	got, err := Required(p)
	if err != nil {
		t.Fatalf("Required() unexpected error: %v", err)
	}
	got[2].Value = "changed"

	if !reflect.DeepEqual(p.DKIMTokens, before) {
		t.Errorf("input tokens mutated: %v", p.DKIMTokens)
	}
}

func TestBIND_FormatsZoneFile(t *testing.T) {
	records := []Record{
		{Type: TypeMX, Name: "company-a.com", Value: "inbound-smtp.ap-southeast-1.amazonaws.com", Priority: 10},
		{Type: TypeCNAME, Name: "tok._domainkey.company-a.com", Value: "tok.dkim.amazonses.com"},
		{Type: TypeTXT, Name: "company-a.com", Value: "v=spf1 include:amazonses.com ~all"},
	}

	got := BIND(records)

	want := strings.Join([]string{
		"; Generated by aws-serverless-mail. Import in Cloudflare: DNS > Records > Import.",
		"; Keep every record DNS only (grey cloud).",
		"company-a.com.\t300\tIN\tMX\t10 inbound-smtp.ap-southeast-1.amazonaws.com.",
		"tok._domainkey.company-a.com.\t300\tIN\tCNAME\ttok.dkim.amazonses.com.",
		"company-a.com.\t300\tIN\tTXT\t\"v=spf1 include:amazonses.com ~all\"",
		"",
	}, "\n")
	if got != want {
		t.Errorf("BIND() mismatch\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestBIND_EscapesAndSplitsLongTXT(t *testing.T) {
	long := strings.Repeat("a", 300)
	records := []Record{
		{Type: TypeTXT, Name: "x.com", Value: `say "hi" \o/`},
		{Type: TypeTXT, Name: "y.com", Value: long},
	}

	got := BIND(records)

	if !strings.Contains(got, `"say \"hi\" \\o/"`) {
		t.Errorf("BIND() did not escape quotes/backslashes:\n%s", got)
	}
	wantSplit := `"` + strings.Repeat("a", 255) + `" "` + strings.Repeat("a", 45) + `"`
	if !strings.Contains(got, wantSplit) {
		t.Errorf("BIND() did not split TXT into 255-byte strings:\n%s", got)
	}
}
