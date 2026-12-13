package dnsrecords

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/net/idna"
)

// Validation errors. Use errors.Is to test for them.
var (
	ErrInvalidDomain        = errors.New("invalid domain")
	ErrInvalidRegion        = errors.New("invalid AWS region")
	ErrRegionNoReceiving    = errors.New("region does not support SES email receiving")
	ErrInvalidDKIMTokens    = errors.New("invalid DKIM tokens")
	ErrInvalidMailFromLabel = errors.New("invalid MAIL FROM label")
	ErrInvalidDMARCMailbox  = errors.New("invalid DMARC report mailbox")
)

const (
	maxDomainLength = 253
	maxLabelLength  = 63
	minDomainLabels = 2
	dkimTokenCount  = 3
)

var (
	labelPattern     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	numericPattern   = regexp.MustCompile(`^[0-9]+$`)
	regionPattern    = regexp.MustCompile(`^[a-z]{2}(-gov)?-[a-z]+-[0-9]+$`)
	dkimTokenPattern = regexp.MustCompile(`^[a-z0-9]{16,63}$`)
	// dmarcLocalPattern excludes characters with a meaning inside an rua
	// mailto URI: "!" (size limit), "%" (percent-encoding), "," and ";".
	dmarcLocalPattern = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)
)

// resolved holds validated, normalized parameters.
type resolved struct {
	domain        string
	region        string
	dkimTokens    []string
	mailFromLabel string
	dmarcMailbox  string
}

func resolve(p Params) (resolved, error) {
	domain, err := normalizeDomain(p.Domain)
	if err != nil {
		return resolved{}, err
	}
	region, err := validateRegion(p.Region)
	if err != nil {
		return resolved{}, err
	}
	tokens, err := validateDKIMTokens(p.DKIMTokens)
	if err != nil {
		return resolved{}, err
	}
	label, err := normalizeMailFromLabel(p.MailFromLabel)
	if err != nil {
		return resolved{}, err
	}
	mailbox, err := normalizeDMARCMailbox(p.DMARCReportTo, domain)
	if err != nil {
		return resolved{}, err
	}
	return resolved{domain: domain, region: region, dkimTokens: tokens, mailFromLabel: label, dmarcMailbox: mailbox}, nil
}

func normalizeDomain(raw string) (string, error) {
	trimmed := strings.TrimSuffix(strings.TrimSpace(raw), ".")
	if trimmed == "" {
		return "", fmt.Errorf("%w: empty", ErrInvalidDomain)
	}
	ascii, err := idna.Lookup.ToASCII(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", ErrInvalidDomain, raw, err)
	}
	ascii = strings.ToLower(ascii)
	if !isHostname(ascii) {
		return "", fmt.Errorf("%w: %q", ErrInvalidDomain, raw)
	}
	return ascii, nil
}

func isHostname(name string) bool {
	if len(name) > maxDomainLength {
		return false
	}
	labels := strings.Split(name, ".")
	if len(labels) < minDomainLabels || numericPattern.MatchString(labels[len(labels)-1]) {
		return false
	}
	for _, label := range labels {
		if !isLabel(label) {
			return false
		}
	}
	return true
}

func isLabel(label string) bool {
	return len(label) <= maxLabelLength && labelPattern.MatchString(label)
}

func validateRegion(region string) (string, error) {
	if !regionPattern.MatchString(region) {
		return "", fmt.Errorf("%w: %q", ErrInvalidRegion, region)
	}
	if !supportsReceiving(region) {
		return "", fmt.Errorf("%w: %q", ErrRegionNoReceiving, region)
	}
	return region, nil
}

// validateDKIMTokens returns a copy so callers can never alias our records.
func validateDKIMTokens(tokens []string) ([]string, error) {
	if len(tokens) != dkimTokenCount {
		return nil, fmt.Errorf("%w: want %d tokens, got %d", ErrInvalidDKIMTokens, dkimTokenCount, len(tokens))
	}
	for _, token := range tokens {
		if !dkimTokenPattern.MatchString(token) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidDKIMTokens, token)
		}
	}
	return append([]string(nil), tokens...), nil
}

func normalizeMailFromLabel(raw string) (string, error) {
	label := strings.ToLower(strings.TrimSpace(raw))
	if label == "" {
		return defaultMailFrom, nil
	}
	if !isLabel(label) {
		return "", fmt.Errorf("%w: %q", ErrInvalidMailFromLabel, raw)
	}
	return label, nil
}

// normalizeDMARCMailbox accepts a plain ASCII local part and a hostname that
// is converted to punycode, so nothing in it can change the rua tag's meaning.
func normalizeDMARCMailbox(raw, domain string) (string, error) {
	if raw == "" {
		return defaultDMARCLocal + "@" + domain, nil
	}
	local, host, found := strings.Cut(raw, "@")
	if !found || !dmarcLocalPattern.MatchString(local) {
		return "", fmt.Errorf("%w: %q", ErrInvalidDMARCMailbox, raw)
	}
	asciiHost, err := normalizeDomain(host)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", ErrInvalidDMARCMailbox, raw, err)
	}
	return local + "@" + asciiHost, nil
}

// checkNameLengths enforces the 253-character limit on every generated name,
// not only the bare domain ("<token>._domainkey." adds up to 75 characters).
func checkNameLengths(records []Record) error {
	for _, r := range records {
		if len(r.Name) > maxDomainLength {
			return fmt.Errorf("%w: generated name is %d characters, limit %d: %q",
				ErrInvalidDomain, len(r.Name), maxDomainLength, r.Name)
		}
	}
	return nil
}

func sprintf(format, region string) string {
	return fmt.Sprintf(format, region)
}

// IsHostname reports whether name is already a normalized domain: lowercase
// ASCII (punycode), at least two labels, and no trailing dot.
func IsHostname(name string) bool {
	return isHostname(name)
}
