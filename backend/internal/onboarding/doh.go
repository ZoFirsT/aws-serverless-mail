package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
)

// DefaultDoHURL is Cloudflare's public resolver: the records are checked as
// the internet sees them, not as a cache in the account sees them.
const DefaultDoHURL = "https://cloudflare-dns.com/dns-query"

// lookupTimeout bounds one lookup.
const lookupTimeout = 5 * time.Second

// NewDoH returns a resolver that asks DefaultDoHURL.
func NewDoH() DoH {
	return DoH{URL: DefaultDoHURL, Client: &http.Client{Timeout: lookupTimeout}}
}

// maxDoHBody bounds an answer; a domain's records are a few KB at most.
const maxDoHBody = 64 << 10

// DNS response codes (RFC 1035) a lookup tells apart.
const (
	rcodeNoError  = 0
	rcodeNXDomain = 3
)

// recordTypes are the numbers of the record types the checker reads.
var recordTypes = map[dnsrecords.Type]int{dnsrecords.TypeMX: 15, dnsrecords.TypeTXT: 16, dnsrecords.TypeCNAME: 5}

var errDoH = errors.New("onboarding: the DNS lookup failed")

// DoH looks records up with DNS over HTTPS, in the JSON form Cloudflare
// serves (a TXT record in presentation form, quoted; data without quotes is
// taken as it is). Lambda has no resolver of its own that ignores caches.
type DoH struct {
	URL    string
	Client *http.Client
}

type dohAnswer struct {
	Status int `json:"Status"`
	Answer []struct {
		Type int    `json:"type"`
		Data string `json:"data"`
	} `json:"Answer"`
}

// Lookup returns the records of one type at name: a TXT record's strings
// joined, an MX record as "priority host.". A name that does not exist has
// no records; any other failure is an error.
func (d DoH) Lookup(ctx context.Context, name string, recordType dnsrecords.Type) ([]string, error) {
	query := url.Values{"name": {name}, "type": {string(recordType)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL+"?"+query.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errDoH, err)
	}
	req.Header.Set("Accept", "application/dns-json")
	resp, err := d.Client.Do(req)
	if err != nil {
		// A url.Error carries the URL, and so the domain: only its cause is kept.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("%w: %w", errDoH, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d", errDoH, resp.StatusCode)
	}
	var answer dohAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxDoHBody)).Decode(&answer); err != nil {
		return nil, fmt.Errorf("%w: %w", errDoH, err)
	}
	switch answer.Status {
	case rcodeNoError:
	case rcodeNXDomain:
		return nil, nil
	default:
		return nil, fmt.Errorf("%w: response code %d", errDoH, answer.Status)
	}
	var records []string
	for _, a := range answer.Answer {
		if a.Type != recordTypes[recordType] {
			continue // a CNAME on the way to the records
		}
		if recordType == dnsrecords.TypeTXT {
			records = append(records, txtValue(a.Data))
		} else {
			records = append(records, a.Data)
		}
	}
	return records, nil
}

// txtValue joins the quoted strings of a TXT record's presentation form;
// data with no quotes is the value itself.
func txtValue(data string) string {
	if !strings.Contains(data, `"`) {
		return data
	}
	var b strings.Builder
	quoted, escaped := false, false
	for _, r := range data {
		switch {
		case escaped:
			b.WriteRune(r)
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
		case quoted:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// mxHosts reads the hosts of MX records ("10 host."), lowercase and
// without the root dot; a record not in that form is left out.
func mxHosts(records []string) []string {
	var hosts []string
	for _, r := range records {
		fields := strings.Fields(r)
		if len(fields) != 2 {
			continue
		}
		hosts = append(hosts, hostName(fields[1]))
	}
	return hosts
}

func hostNames(records []string) []string {
	hosts := make([]string, len(records))
	for i, r := range records {
		hosts[i] = hostName(r)
	}
	return hosts
}

// hostName is a host as DNS gives it, lowercase and without the root dot.
func hostName(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}
