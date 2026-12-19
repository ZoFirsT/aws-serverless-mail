package store

import (
	"context"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
)

// HostStatus is how far a domain's own web names are: mail.<domain>, and
// mta-sts.<domain> with the policy that makes other servers use TLS (#114).
type HostStatus string

// Host statuses.
const (
	// HostsWaiting: no name points to the platform yet.
	HostsWaiting HostStatus = "waiting"
	// HostsIssuing: the names point here, and their certificate is on its way.
	HostsIssuing HostStatus = "issuing"
	// HostsReady: the names that point here are served.
	HostsReady HostStatus = "ready"
	// HostsRefused: no certificate was issued; it is asked for again at RetryAt.
	HostsRefused HostStatus = "refused"
	// HostsTaken: another CloudFront customer serves one of the names.
	HostsTaken HostStatus = "taken"
	// HostsFull: the platform serves as many domains as it may.
	HostsFull HostStatus = "full"
)

// HostCheck is what the last check found of a domain's own web names.
type HostCheck struct {
	At     time.Time
	Status HostStatus
	// States is what was found of each record, by dnsrecords.Record.Key: the
	// optional ones, and the MX record, which the policy depends on.
	States map[string]dnsrecords.State
	// RetryAt is when a refused certificate is asked for again.
	RetryAt time.Time
	// LeavingSince is when a name that is served was first found gone. It is
	// served on for a while, since DNS may be wrong for a moment.
	LeavingSince time.Time
}

// hostCheckItem is a HostCheck as the domain's item keeps it; times are RFC 3339.
type hostCheckItem struct {
	At           string                      `dynamodbav:"at"`
	Status       HostStatus                  `dynamodbav:"status"`
	States       map[string]dnsrecords.State `dynamodbav:"states"`
	RetryAt      string                      `dynamodbav:"retryAt,omitempty"`
	LeavingSince string                      `dynamodbav:"leavingSince,omitempty"`
}

func (item *hostCheckItem) check() HostCheck {
	if item == nil {
		return HostCheck{}
	}
	return HostCheck{
		At: parseTime(item.At), Status: item.Status, States: item.States,
		RetryAt: parseTime(item.RetryAt), LeavingSince: parseTime(item.LeavingSince),
	}
}

// RecordHostCheck stores what a check of the domain's web names found, in
// place of the last check. Like RecordDNSCheck, it is not audited.
func (s *Store) RecordHostCheck(ctx context.Context, name string, check HostCheck) error {
	return s.recordCheck(ctx, name, "hosts", hostCheckItem{
		At: check.At.UTC().Format(time.RFC3339), Status: check.Status, States: check.States,
		RetryAt: formatOptionalTime(check.RetryAt), LeavingSince: formatOptionalTime(check.LeavingSince),
	})
}

// formatOptionalTime is RFC 3339, and "" for no time.
func formatOptionalTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}
