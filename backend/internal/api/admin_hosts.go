package api

import (
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// DomainHosts says where the hosted domains' own web names point (#114); its
// zero value means the platform has none.
type DomainHosts struct {
	// Endpoint is the CloudFront name they point to.
	Endpoint string
	// WebHost is the webmail's own name, which no domain is told to change.
	WebHost string
}

// hostsView is the optional part of a domain's DNS: its own web names and TLS
// for its mail, and how far they are (store.HostStatus).
type hostsView struct {
	Records   []recordView `json:"records"`
	Status    string       `json:"status"`
	CheckedAt string       `json:"checkedAt,omitempty"`
	// MailHere says whether all of the domain's mail came here at that check:
	// the policy stops what goes elsewhere.
	MailHere bool `json:"mailHere"`
	// RetryAt is when a refused certificate is asked for again.
	RetryAt string `json:"retryAt,omitempty"`
}

// hostsFor returns nil for a domain that cannot have web names now: only an
// active one gets them (internal/domainhosts).
func (s Server) hostsFor(info store.DomainInfo) (*hostsView, error) {
	if s.Hosts.Endpoint == "" || info.Domain.Status != routing.DomainActive {
		return nil, nil
	}
	records, err := dnsrecords.Hosts(dnsrecords.HostParams{
		Domain: info.Domain.Name, Endpoint: s.Hosts.Endpoint, WebHost: s.Hosts.WebHost, MailFromLabel: info.DNS.MailFromLabel,
	})
	if err != nil {
		return nil, err
	}
	status := info.Hosts.Status
	if status == "" {
		status = store.HostsWaiting
	}
	inbound := dnsrecords.Inbound(info.Domain.Name, s.Region)
	return &hostsView{
		Records: recordViews(records, info.Hosts.States), Status: string(status),
		MailHere:  info.Hosts.States[inbound.Key()] == dnsrecords.StateFound,
		CheckedAt: formatTime(info.Hosts.At), RetryAt: formatTime(info.Hosts.RetryAt),
	}, nil
}

// recordViews shows records with what the last check found of each.
func recordViews(records []dnsrecords.Record, states map[string]dnsrecords.State) []recordView {
	views := make([]recordView, len(records))
	for i, rec := range records {
		views[i] = recordView{
			Type: string(rec.Type), Name: rec.Name, Value: rec.Value, Priority: rec.Priority, Purpose: string(rec.Purpose),
			State: string(states[rec.Key()]),
		}
	}
	return views
}

// formatTime is RFC 3339, and "" for no time.
func formatTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}
