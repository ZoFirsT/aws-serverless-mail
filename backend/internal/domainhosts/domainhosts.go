// Package domainhosts gives hosted domains their own names on the web (#114):
// mail.<domain>, which leads to the webmail, and mta-sts.<domain>, which
// serves the policy that makes other mail servers use TLS (RFC 8461). What
// the names answer is the same for every domain and lives at CloudFront
// (infra/lib/domain-hosts-stack.ts); a domain has a distribution tenant there, with
// its names and their certificate.
//
// The tenants follow DNS. Every few minutes a round looks at which names of a
// domain point here, and gives its tenant those names. A domain that leaves,
// or whose names point elsewhere, loses its tenant. Logs carry counts and
// causes, never a domain.
package domainhosts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// FreeTenants is how many distribution tenants an account has for free;
	// the 11th costs 20 USD a month (CloudFront pricing, December 2026).
	FreeTenants = 10
	// retryAfter is how long a refused certificate is left alone: what
	// refuses it, such as a CAA record, is for the domain's owner to mend, and
	// an account may ask for a limited number of certificates a year.
	retryAfter = 24 * time.Hour
	// leaveAfter is how long a name that is served must be gone before it is
	// given up: one wrong answer from DNS takes no domain down, and whoever
	// switches a record on and off gets a certificate an hour, not one a round.
	leaveAfter = time.Hour
	// timeToStop is how long before the round's deadline nothing new is
	// started: a domain takes lookups of at most 5 seconds and a few calls.
	timeToStop = 20 * time.Second

	tenantPrefix   = "aws-serverless-mail-"
	tenantHashSize = 16
)

var (
	// ErrTaken means another CloudFront distribution serves one of the names.
	ErrTaken = errors.New("domainhosts: the name is in use elsewhere at CloudFront")
	// ErrNotSeen means CloudFront does not take the names, most often since it
	// does not see yet that they point here.
	ErrNotSeen = errors.New("domainhosts: CloudFront does not take the names")
)

// Domains is the part of the store a round uses.
type Domains interface {
	ListDomains(ctx context.Context) ([]store.DomainInfo, error)
	RecordHostCheck(ctx context.Context, name string, check store.HostCheck) error
}

// Resolver looks DNS records up (onboarding.DoH).
type Resolver interface {
	Lookup(ctx context.Context, name string, recordType dnsrecords.Type) ([]string, error)
}

// Tenant is a CloudFront distribution tenant.
type Tenant struct {
	ID, Name string
	// Ours tells a tenant this package made from any other of the account.
	Ours  bool
	Hosts []string
	// CertificateARN is the certificate it serves, if it has one.
	CertificateARN string
	// SharedCertificate says the distribution's own certificate covers every
	// one of Hosts: CloudFront serves them with it, and makes no other.
	SharedCertificate bool
	Enabled           bool
}

// CertificateStatus is what came of a tenant's last certificate request.
type CertificateStatus int

// Certificate statuses. CertificateRefused is also a request that timed out,
// or that was never made.
const (
	CertificateRefused CertificateStatus = iota
	CertificatePending
	CertificateIssued
)

// Certificate is the one a tenant asked for last.
type Certificate struct {
	ARN    string
	Status CertificateStatus
}

// Tenants are the account's distribution tenants.
type Tenants interface {
	// List returns every tenant of the account, not only the platform's.
	List(ctx context.Context) ([]Tenant, error)
	// Create adds a tenant with hosts and asks for their certificate: ErrTaken,
	// or ErrNotSeen, if CloudFront does not take them.
	Create(ctx context.Context, name string, hosts []string) error
	Certificate(ctx context.Context, id string) (Certificate, error)
	// Attach makes a tenant serve a certificate that was issued to it.
	Attach(ctx context.Context, id, certificateARN string) error
	// Request gives a tenant these hosts and asks for a certificate for them;
	// it serves the one it has until then. Errors are those of Create.
	Request(ctx context.Context, id string, hosts []string) error
	// Enable takes back a Remove that has not deleted the tenant yet.
	Enable(ctx context.Context, id string) error
	// Remove disables a tenant, or deletes one that is disabled; it may take
	// more than one call for that.
	Remove(ctx context.Context, t Tenant) error
}

// Checker runs one round.
type Checker struct {
	Domains Domains
	DNS     Resolver
	Tenants Tenants
	// Endpoint is the CloudFront name the domains' names must point to.
	Endpoint string
	// WebHost is the webmail's own name, which no domain's tenant may take.
	WebHost string
	// Region is the SES region that receives the domains' mail.
	Region string
	// Limit is how many tenants the account may have, FreeTenants for none
	// that cost money.
	Limit int
	Now   func() time.Time
	Log   *slog.Logger
}

// Summary counts what one round found.
type Summary struct {
	// Checked are the domains looked at: Ready has its names served, Unread had
	// DNS that could not be read, Failed met an error at CloudFront.
	Checked, Ready, Unread, Failed int
	// Removed are tenants of domains that left, disabled or deleted.
	Removed int
}

// TenantName names the tenant of a domain: the same at every call, so a
// domain never gets two, and without the domain itself.
func TenantName(domain string) string {
	sum := sha256.Sum256([]byte(domain))
	return tenantPrefix + hex.EncodeToString(sum[:tenantHashSize])
}

// Run looks at every domain once. One domain's failure does not stop the
// others, but fails the round in the end.
func (c Checker) Run(ctx context.Context) (Summary, error) {
	domains, err := c.Domains.ListDomains(ctx)
	if err != nil {
		return Summary{}, fmt.Errorf("domainhosts: list domains: %w", err)
	}
	tenants, err := c.Tenants.List(ctx)
	if err != nil {
		return Summary{}, fmt.Errorf("domainhosts: list tenants: %w", err)
	}
	ours := make(map[string]Tenant, len(tenants))
	for _, t := range tenants {
		if t.Ours {
			ours[t.Name] = t
		}
	}
	var summary Summary
	room := c.Limit - len(tenants)
	hosted := make(map[string]bool, len(domains))
	for _, info := range domains {
		name := TenantName(info.Domain.Name)
		hosted[name] = true
		tenant, has := ours[name]
		if (!has && info.Domain.Status != routing.DomainActive) || timeIsUp(ctx) {
			continue
		}
		summary.Checked++
		if !has {
			tenant = Tenant{Name: name}
		}
		c.count(ctx, &summary, c.check(ctx, info, tenant, &room))
	}
	for name, tenant := range ours {
		if hosted[name] || timeIsUp(ctx) {
			continue
		}
		if err := c.Tenants.Remove(ctx, tenant); err != nil {
			c.count(ctx, &summary, err)
			continue
		}
		summary.Removed++
	}
	c.Log.InfoContext(ctx, "domain hosts checked", "checked", summary.Checked, "ready", summary.Ready,
		"unread", summary.Unread, "failed", summary.Failed, "removed", summary.Removed)
	if summary.Failed > 0 {
		return summary, fmt.Errorf("domainhosts: %d domains failed", summary.Failed)
	}
	return summary, nil
}

// errReady is no error: the domain's names are served.
var errReady = errors.New("domainhosts: ready")

// errUnread means DNS could not be read, so nothing can be said this time.
var errUnread = errors.New("domainhosts: DNS cannot be read")

func (c Checker) count(ctx context.Context, summary *Summary, err error) {
	switch {
	case err == nil, errors.Is(err, store.ErrNoSuchDomain): // deleted meanwhile: the next round removes its tenant
	case errors.Is(err, errReady):
		summary.Ready++
	case errors.Is(err, errUnread):
		summary.Unread++
	default:
		summary.Failed++
		c.Log.WarnContext(ctx, "domain hosts failed", "cause", cause(err))
	}
}

func timeIsUp(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && time.Until(deadline) < timeToStop
}
