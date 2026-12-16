// Package onboarding checks domains that are being set up (#16): every few
// minutes it asks SES whether it has found the domain's DKIM and MAIL FROM
// records and looks up the MX, SPF and DMARC records over DNS-over-HTTPS. A
// domain with everything in place becomes ACTIVE; one that has published
// something moves from PENDING_DNS to VERIFYING; one still not set up 72
// hours after the first look fails. The people concerned are told by mail.
// Logs carry counts and causes, never a domain or an address.
package onboarding

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// CheckerActorID is the audit log's actor for the checker's changes.
const CheckerActorID = "domain-checker"

// MaxCheckingAge is how long a domain may take to be set up before it fails.
const MaxCheckingAge = 72 * time.Hour

var checkerActor = store.Actor{UserID: CheckerActorID}

// Domains is the part of the store the checker uses.
type Domains interface {
	ListDomains(ctx context.Context) ([]store.DomainInfo, error)
	MarkChecking(ctx context.Context, name string, now time.Time) (time.Time, error)
	SetOnboardingStatus(ctx context.Context, by store.Actor, name string, from, to routing.DomainStatus) error
	ListUsers(ctx context.Context, domain, cursor string, limit int) (store.UserPage, error)
	ListAudit(ctx context.Context, domain, cursor string, limit int) (store.AuditPage, error)
}

// Identities says what SES has found of a domain's records.
type Identities interface {
	Status(ctx context.Context, domain string) (sesidentity.Status, error)
}

// Resolver looks DNS records up (DoH).
type Resolver interface {
	Lookup(ctx context.Context, name string, recordType dnsrecords.Type) ([]string, error)
}

// Notifier tells one person about a domain.
type Notifier interface {
	Notify(ctx context.Context, to string, notice Notice) error
}

// Checker runs one round of checks. Notifier may be nil: nobody is told.
type Checker struct {
	Domains    Domains
	Identities Identities
	DNS        Resolver
	Notifier   Notifier
	// Region is the SES region that receives the domains' mail.
	Region string
	Now    func() time.Time
	Log    *slog.Logger
}

// Summary counts what one round did.
type Summary struct {
	Checked, Verifying, Activated, Failed, Errors int
}

// Run checks every domain being set up. One domain's failure is counted and
// logged and does not stop the others; only a failure to list the domains
// fails the round.
func (c Checker) Run(ctx context.Context) (Summary, error) {
	domains, err := c.Domains.ListDomains(ctx)
	if err != nil {
		return Summary{}, fmt.Errorf("onboarding: list domains: %w", err)
	}
	var summary Summary
	for _, info := range domains {
		if !beingSetUp(info.Domain.Status) {
			continue
		}
		summary.Checked++
		to, err := c.check(ctx, info)
		switch {
		case errors.Is(err, store.ErrDomainChanged):
			// Changed by a person meanwhile: the next round sees it as it is.
		case err != nil:
			summary.Errors++
			c.Log.WarnContext(ctx, "domain check failed", "error", err.Error())
		case to == routing.DomainActive:
			summary.Activated++
		case to == routing.DomainFailed:
			summary.Failed++
		case to == routing.DomainVerifying:
			summary.Verifying++
		}
	}
	c.Log.InfoContext(ctx, "domain checks done", "checked", summary.Checked, "verifying", summary.Verifying,
		"activated", summary.Activated, "failed", summary.Failed, "errors", summary.Errors)
	return summary, nil
}

func beingSetUp(status routing.DomainStatus) bool {
	return status == routing.DomainPendingDNS || status == routing.DomainVerifying
}

// check moves one domain along, and says to which status ("" for none).
func (c Checker) check(ctx context.Context, info store.DomainInfo) (routing.DomainStatus, error) {
	name, from := info.Domain.Name, info.Domain.Status
	since := info.CheckingSince
	if since.IsZero() {
		var err error
		if since, err = c.Domains.MarkChecking(ctx, name, c.Now()); err != nil {
			return "", err
		}
	}
	found, err := c.inspect(ctx, info)
	if err != nil {
		return "", err
	}
	var to routing.DomainStatus
	switch {
	case found.complete() && len(info.DNS.DKIMTokens) > 0:
		to = routing.DomainActive
	case c.Now().Sub(since) > MaxCheckingAge:
		to = routing.DomainFailed
	case found.any() && from == routing.DomainPendingDNS:
		to = routing.DomainVerifying
	default:
		return "", nil
	}
	if err := c.Domains.SetOnboardingStatus(ctx, checkerActor, name, from, to); err != nil {
		return "", err
	}
	if to != routing.DomainVerifying {
		c.tell(ctx, info, Notice{Domain: name, Kind: noticeKind(to)})
	}
	return to, nil
}

func noticeKind(status routing.DomainStatus) NoticeKind {
	if status == routing.DomainActive {
		return NoticeActive
	}
	return NoticeFailed
}
