package dnsrecords

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestHosts_ListsTheOptionalRecords(t *testing.T) {
	got, err := Hosts(HostParams{Domain: "Example.com", Endpoint: "d111111abcdef8.cloudfront.net", WebHost: "webmail.example.org"})
	if err != nil {
		t.Fatalf("Hosts: %v", err)
	}

	want := []Record{
		{Type: TypeCNAME, Name: "mail.example.com", Value: "d111111abcdef8.cloudfront.net", Purpose: PurposeWebmail},
		{Type: TypeCNAME, Name: "mta-sts.example.com", Value: "d111111abcdef8.cloudfront.net", Purpose: PurposeMTASTS},
		{Type: TypeTXT, Name: "_mta-sts.example.com", Value: "v=STSv1; id=" + mtaSTSPolicyID, Purpose: PurposeMTASTS},
		{Type: TypeTXT, Name: "_smtp._tls.example.com", Value: "v=TLSRPTv1; rua=mailto:dmarc@example.com", Purpose: PurposeTLSReports},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Hosts =\n%v, want\n%v", got, want)
	}
}

func TestHosts_Refuses(t *testing.T) {
	for name, c := range map[string]struct{ domain, endpoint string }{
		"a bad domain":       {"nope", "d111111abcdef8.cloudfront.net"},
		"no endpoint":        {"example.com", ""},
		"a domain too long":  {strings.Repeat("a.", 123) + "example", "d111111abcdef8.cloudfront.net"},
		"an endpoint of URL": {"example.com", "https://d111111abcdef8.cloudfront.net"},
	} {
		if _, err := Hosts(HostParams{Domain: c.domain, Endpoint: c.endpoint}); !errors.Is(err, ErrInvalidDomain) {
			t.Errorf("%s = %v", name, err)
		}
	}
}

// A CNAME at either name would break what is there: the webmail of every
// domain, or the domain's bounces.
func TestHosts_LeavesOutNamesInUse(t *testing.T) {
	for name, p := range map[string]HostParams{
		"the webmail itself":   {WebHost: "Mail.example.com"},
		"the MAIL FROM domain": {MailFromLabel: "mail", WebHost: "webmail.example.org"},
	} {
		p.Domain, p.Endpoint = "example.com", "d111111abcdef8.cloudfront.net"
		got, err := Hosts(p)
		if err != nil || len(got) != 3 || got[0].Name != "mta-sts.example.com" {
			t.Errorf("%s: Hosts = %v, %v; want no mail.example.com", name, got, err)
		}
	}
}

func TestInbound_IsTheRecordOfTheRequiredSet(t *testing.T) {
	required, err := Required(Params{Domain: "example.com", Region: "ap-southeast-1", DKIMTokens: []string{
		strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32),
	}})
	if err != nil {
		t.Fatalf("Required: %v", err)
	}
	if got := Inbound("example.com", "ap-southeast-1"); got != required[0] {
		t.Errorf("Inbound = %v, want %v", got, required[0])
	}
}
