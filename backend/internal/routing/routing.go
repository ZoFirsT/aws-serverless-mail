// Package routing decides where an inbound message goes: which mailboxes get
// a copy and in which folder, which recipients are bounced, and whether the
// whole message is dropped (architecture section 4, ADR-008).
package routing

import (
	"context"
	"fmt"
	"strings"
)

// SES receipt verdict statuses.
const (
	VerdictPass             = "PASS"
	VerdictFail             = "FAIL"
	VerdictGray             = "GRAY"
	VerdictProcessingFailed = "PROCESSING_FAILED"
)

// DomainStatus follows the onboarding state machine (architecture section 6).
type DomainStatus string

// Domain onboarding states.
const (
	DomainPendingDNS DomainStatus = "PENDING_DNS"
	DomainVerifying  DomainStatus = "VERIFYING"
	DomainActive     DomainStatus = "ACTIVE"
	DomainFailed     DomainStatus = "FAILED"
	DomainSuspended  DomainStatus = "SUSPENDED"
)

// DomainType tells a primary domain from an alias of another domain.
type DomainType string

// Domain types.
const (
	DomainPrimary DomainType = "PRIMARY"
	DomainAlias   DomainType = "ALIAS"
)

// AddressType tells a user mailbox from an alias.
type AddressType string

// Address types.
const (
	AddressUser  AddressType = "USER"
	AddressAlias AddressType = "ALIAS"
)

// Folder is the ID of a mailbox folder.
type Folder string

// System folders that mail lands in or is deleted from; their IDs equal their
// roles.
const (
	FolderInbox Folder = "inbox"
	FolderJunk  Folder = "junk"
	FolderTrash Folder = "trash"
)

// maxAliasDepth bounds alias-to-alias expansion so loops terminate.
const maxAliasDepth = 2

// Domain is a hosted domain. CatchAll is an address on the same domain.
type Domain struct {
	Name     string
	Status   DomainStatus
	Type     DomainType
	AliasOf  string
	CatchAll string
	// SendingPaused stops mail from the domain, and nothing else: the platform
	// sets it when too much of that mail bounces or is reported as spam.
	SendingPaused bool
}

// AddressEntry is the hot-path lookup for one address (ADDR# item).
type AddressEntry struct {
	Email   string
	Type    AddressType
	UserID  string
	Targets []string
	// Suspended marks a suspended user's own address: their mail is kept for
	// them, but nothing is sent for them.
	Suspended bool
}

// Directory looks up hosted domains and addresses. Missing entries return nil, nil.
type Directory interface {
	GetDomain(ctx context.Context, name string) (*Domain, error)
	GetAddress(ctx context.Context, email string) (*AddressEntry, error)
}

// ProbePrefix starts the local part of every mail probe's address (package
// probe). Ingest takes those messages before routing, so no address may have it.
const ProbePrefix = "mail-probe+"

// Verdicts are the SES receipt checks for one message.
type Verdicts struct {
	SPF   string
	DKIM  string
	DMARC string
	Spam  string
	Virus string
}

// ShouldBounce allows a bounce only when the sender is likely genuine and the
// message is not spam, so the system never sends backscatter (ADR-008).
func (v Verdicts) ShouldBounce() bool {
	return v.SPF == VerdictPass && v.DMARC != VerdictFail && v.Spam != VerdictFail
}

func (v Verdicts) folder() Folder {
	if v.Spam == VerdictFail || v.DMARC == VerdictFail {
		return FolderJunk
	}
	return FolderInbox
}

// Target is one mailbox that receives a copy. Recipient is the envelope
// address that led to it; bounces name it rather than the mailbox, so an
// alias does not reveal where it points.
type Target struct {
	UserID    string
	Email     string
	Folder    Folder
	Recipient string
	// Suspended users get the copy, but no automatic reply or forwarding.
	Suspended bool
}

// Decision is the routing result for one message.
type Decision struct {
	Deliver []Target
	Bounce  []string
	Drop    bool
}

type outcome int

const (
	outcomeForeign outcome = iota // a domain we do not host: ignore
	outcomeUnknown                // hosted (or inactive) domain, no such address: maybe bounce
	outcomeResolved
)

// Resolve routes a message to its envelope recipients. Directory errors are
// returned so the caller can retry the whole message.
func Resolve(ctx context.Context, dir Directory, recipients []string, verdicts Verdicts) (Decision, error) {
	if verdicts.Virus == VerdictFail {
		return Decision{Drop: true}, nil
	}
	r := &resolver{ctx: ctx, dir: dir, folder: verdicts.folder(), domains: map[string]*Domain{}}
	var decision Decision
	delivered := map[string]bool{}
	for _, rcpt := range normalizeRecipients(recipients) {
		targets, result, err := r.resolveRecipient(rcpt)
		if err != nil {
			// No address in the error: it ends up in logs.
			return Decision{}, fmt.Errorf("routing: resolve recipient: %w", err)
		}
		if result == outcomeUnknown && verdicts.ShouldBounce() {
			decision.Bounce = append(decision.Bounce, rcpt)
		}
		for _, t := range targets {
			if !delivered[t.UserID] {
				delivered[t.UserID] = true
				t.Recipient = rcpt
				decision.Deliver = append(decision.Deliver, t)
			}
		}
	}
	return decision, nil
}

type resolver struct {
	ctx     context.Context
	dir     Directory
	folder  Folder
	domains map[string]*Domain
}

func (r *resolver) resolveRecipient(email string) ([]Target, outcome, error) {
	local, domainName, _ := strings.Cut(email, "@")
	domain, err := r.domain(domainName)
	if err != nil || domain == nil {
		return nil, outcomeForeign, err
	}
	if domain.Type == DomainAlias {
		// An alias domain takes mail only while it is active itself, as its target must be.
		if domain.Status != DomainActive {
			return nil, outcomeUnknown, nil
		}
		email = local + "@" + domain.AliasOf
		if domain, err = r.domain(domain.AliasOf); err != nil || domain == nil {
			return nil, outcomeForeign, err
		}
	}
	if domain.Status != DomainActive {
		return nil, outcomeUnknown, nil
	}

	entry, err := r.dir.GetAddress(r.ctx, email)
	// A catch-all must stay on its own domain, so a misconfiguration cannot
	// route one tenant's mail into another tenant's mailbox.
	if err == nil && entry == nil && strings.HasSuffix(domain.CatchAll, "@"+domain.Name) {
		entry, err = r.dir.GetAddress(r.ctx, domain.CatchAll)
	}
	if err != nil {
		return nil, outcomeUnknown, err
	}
	if entry == nil {
		return nil, outcomeUnknown, nil
	}
	targets, err := r.expand(entry, 0)
	return targets, outcomeResolved, err
}

// expand turns an address into user mailboxes. Alias targets on domains we do
// not host (external forwarding) are skipped for now.
func (r *resolver) expand(entry *AddressEntry, depth int) ([]Target, error) {
	if entry.Type == AddressUser {
		return []Target{{UserID: entry.UserID, Email: entry.Email, Folder: r.folder, Suspended: entry.Suspended}}, nil
	}
	if depth >= maxAliasDepth {
		return nil, nil
	}
	var targets []Target
	for _, raw := range normalizeRecipients(entry.Targets) {
		_, domainName, _ := strings.Cut(raw, "@")
		domain, err := r.domain(domainName)
		if err != nil {
			return nil, err
		}
		if domain == nil || domain.Status != DomainActive {
			continue
		}
		next, err := r.dir.GetAddress(r.ctx, raw)
		if err != nil {
			return nil, err
		}
		if next == nil {
			continue
		}
		expanded, err := r.expand(next, depth+1)
		if err != nil {
			return nil, err
		}
		targets = append(targets, expanded...)
	}
	return targets, nil
}

// domain caches GetDomain for the duration of one message.
func (r *resolver) domain(name string) (*Domain, error) {
	if d, ok := r.domains[name]; ok {
		return d, nil
	}
	d, err := r.dir.GetDomain(r.ctx, name)
	if err != nil {
		return nil, err
	}
	r.domains[name] = d
	return d, nil
}

// normalizeRecipients trims, lowercases, drops malformed addresses and duplicates.
func normalizeRecipients(raw []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range raw {
		email := strings.ToLower(strings.TrimSpace(r))
		local, domain, ok := strings.Cut(email, "@")
		if !ok || local == "" || domain == "" || strings.Contains(domain, "@") || seen[email] {
			continue
		}
		seen[email] = true
		out = append(out, email)
	}
	return out
}
