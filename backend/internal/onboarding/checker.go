// Package onboarding checks domains that are being set up (#16): every few
// minutes, or when an admin asks, it asks SES whether it has found the
// domain's DKIM and MAIL FROM records and looks the others up over
// DNS-over-HTTPS. What it finds of each record is stored with the domain, for
// the admin pages. A domain with everything in place but, perhaps, its MX
// record becomes ACTIVE, so its mail can move here without loss; its records
// are then followed until the MX record points here too. A domain that has
// published something moves from PENDING_DNS to VERIFYING; one still not set
// up 72 hours after the first look fails. The people concerned are told by
// mail. Logs carry counts and causes, never a domain or an address.
package onboarding

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// MaxCheckingAge is how long a domain may take to be set up before it fails.
const MaxCheckingAge = 72 * time.Hour

// maxUnreadableAge is when a domain fails even though its DNS cannot be read.
// It is longer, so that an outage of the resolver fails no domain.
const maxUnreadableAge = 7 * 24 * time.Hour

// CheckCooldown is how long CheckNow takes the last check as fresh enough.
const CheckCooldown = 30 * time.Second

// checkNowTimeout bounds CheckNow, so that the API function (10 seconds) still
// has time to answer when SES or DNS does not.
const checkNowTimeout = 8 * time.Second

// timeToStop is how long before the round's deadline no new domain is
// started: one domain takes a few lookups of at most 5 seconds each.
const timeToStop = 20 * time.Second

// Domains is the part of the store the checker uses.
type Domains interface {
	ListDomains(ctx context.Context) ([]store.DomainInfo, error)
	MarkChecking(ctx context.Context, name string, now time.Time) (time.Time, error)
	ClaimDNSCheck(ctx context.Context, name string, now time.Time, cooldown time.Duration) (bool, error)
	RecordDNSCheck(ctx context.Context, name string, check store.DNSCheck) error
	SetOnboardingStatus(ctx context.Context, by store.Actor, name string, from, to routing.DomainStatus) error
	ListUsers(ctx context.Context, domain, cursor string, limit int) (store.UserPage, error)
	ListAudit(ctx context.Context, domain, cursor string, limit int) (store.AuditPage, error)
	GetAddress(ctx context.Context, email string) (*routing.AddressEntry, error)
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

// Run checks every domain being set up, and every active one whose records
// are not all in place yet. One domain's failure is counted and
// logged and does not stop the others; only a failure to list the domains
// fails the round.
func (c Checker) Run(ctx context.Context) (Summary, error) {
	domains, err := c.Domains.ListDomains(ctx)
	if err != nil {
		return Summary{}, fmt.Errorf("onboarding: list domains: %w", err)
	}
	var summary Summary
	for _, info := range domains {
		if !beingSetUp(info.Domain.Status) && !stillMoving(info) {
			continue
		}
		if timeIsUp(ctx) {
			c.Log.WarnContext(ctx, "domain checks stopped before the deadline", "checked", summary.Checked)
			break
		}
		summary.Checked++
		to, err := c.check(ctx, info)
		switch {
		case errors.Is(err, store.ErrDomainChanged), errors.Is(err, store.ErrNoSuchDomain):
			// Changed or removed by a person meanwhile: the next round sees it as it is.
		case err != nil:
			summary.Errors++
			c.Log.WarnContext(ctx, "domain check failed", "cause", cause(err))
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

// timeIsUp tells whether the round must stop: its context is done, or its
// deadline is too near to check another domain.
func timeIsUp(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && time.Until(deadline) < timeToStop
}

func beingSetUp(status routing.DomainStatus) bool {
	return status == routing.DomainPendingDNS || status == routing.DomainVerifying
}

// stillMoving tells whether an active domain has records left to publish,
// as far as the last check knows: most often its MX record, the last step.
func stillMoving(info store.DomainInfo) bool {
	return info.Domain.Status == routing.DomainActive && len(info.DNS.DKIMTokens) > 0 && !info.DNSCheck.Complete()
}

// check looks at one domain, moves it along, and says to which status (""
// for none).
func (c Checker) check(ctx context.Context, info store.DomainInfo) (routing.DomainStatus, error) {
	since := info.CheckingSince
	if since.IsZero() && beingSetUp(info.Domain.Status) {
		var err error
		if since, err = c.Domains.MarkChecking(ctx, info.Domain.Name, c.Now()); err != nil {
			return "", err
		}
	}
	olderThan := func(age time.Duration) bool {
		return beingSetUp(info.Domain.Status) && c.Now().Sub(since) > age
	}
	found, err := c.look(ctx, info)
	if err != nil && (!errors.Is(err, errDoH) || !olderThan(maxUnreadableAge)) {
		return "", err
	}
	to := next(info.Domain.Status, found)
	if to != routing.DomainActive && olderThan(MaxCheckingAge) {
		to = routing.DomainFailed
	}
	return to, c.move(ctx, info, found, to)
}

// CheckNow looks at one domain at once, for an admin who asks, and moves it
// along as a round does, except that it never fails a domain: the next round
// does, and tells people. Nothing is done while the last check is fresh, nor
// within the cooldown of another CheckNow, failed or not: SES and the
// resolver are shared by every domain. A check that cannot be made is logged
// here, without the domain.
func (c Checker) CheckNow(ctx context.Context, info store.DomainInfo) error {
	if c.Now().Sub(info.DNSCheck.At) < CheckCooldown {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, checkNowTimeout)
	defer cancel()
	claimed, err := c.Domains.ClaimDNSCheck(ctx, info.Domain.Name, c.Now(), CheckCooldown)
	if err == nil && claimed {
		var found findings
		if found, err = c.look(ctx, info); err == nil {
			err = c.move(ctx, info, found, next(info.Domain.Status, found))
		}
	}
	if err != nil && !errors.Is(err, store.ErrDomainChanged) && !errors.Is(err, store.ErrNoSuchDomain) {
		c.Log.WarnContext(ctx, "domain check failed", "cause", cause(err))
	}
	return err
}

// look finds out what is in place and stores it with the domain.
func (c Checker) look(ctx context.Context, info store.DomainInfo) (findings, error) {
	found, err := c.inspect(ctx, info)
	if err != nil || len(found.records) == 0 {
		return found, err
	}
	return found, c.Domains.RecordDNSCheck(ctx, info.Domain.Name, store.DNSCheck{At: c.Now(), States: found.byKey()})
}

// next is the status the records found bring a domain being set up to.
func next(from routing.DomainStatus, found findings) routing.DomainStatus {
	switch {
	case !beingSetUp(from):
		return ""
	case found.ready():
		return routing.DomainActive
	case found.any() && from == routing.DomainPendingDNS:
		return routing.DomainVerifying
	default:
		return ""
	}
}

// move stores the new status, if there is one, and tells people about it.
func (c Checker) move(ctx context.Context, info store.DomainInfo, found findings, to routing.DomainStatus) error {
	if to == "" {
		return nil
	}
	name := info.Domain.Name
	if err := c.Domains.SetOnboardingStatus(ctx, store.DomainCheckerActor(), name, info.Domain.Status, to); err != nil {
		return err
	}
	if to != routing.DomainVerifying {
		active := to == routing.DomainActive
		c.tell(ctx, info, Notice{Domain: name, Kind: noticeKind(to), MailElsewhere: active && found.mailElsewhere()})
	}
	return nil
}

func noticeKind(status routing.DomainStatus) NoticeKind {
	if status == routing.DomainActive {
		return NoticeActive
	}
	return NoticeFailed
}

// cause names why something failed without its text, which for an AWS error
// can carry an address, an ARN or the account ID: the API error code, or
// the kind of failure.
func cause(err error) string {
	var apiErr smithy.APIError
	switch {
	case errors.As(err, &apiErr):
		return apiErr.ErrorCode()
	case errors.Is(err, errDoH):
		return "dns_lookup"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "timeout"
	default:
		return "internal"
	}
}
