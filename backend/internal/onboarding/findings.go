package onboarding

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	spfPrefix  = "v=spf1 "
	spfInclude = "include:amazonses.com"
)

// policyPrefixes start the TXT records that set a policy, by purpose. A domain
// has one of each (RFC 7489 6.6.3, RFC 8461 3.1, RFC 8460 3), with any
// content: a stricter one than the platform's is the domain's own choice.
var policyPrefixes = map[dnsrecords.Purpose]string{
	dnsrecords.PurposeDMARC:      "v=dmarc1",
	dnsrecords.PurposeMTASTS:     "v=stsv1",
	dnsrecords.PurposeTLSReports: "v=tlsrptv1",
}

// findings are the records a domain must publish, and what was found of each.
type findings struct {
	records []dnsrecords.Record
	states  []dnsrecords.State // by record
}

// ready tells whether the domain can be activated: everything is in place
// but, perhaps, the MX record that brings its mail here. That one comes
// last: mail that arrives before the domain is active is refused.
func (f findings) ready() bool {
	for i, r := range f.records {
		if r.Purpose != dnsrecords.PurposeInbound && f.states[i] != dnsrecords.StateFound {
			return false
		}
	}
	return len(f.records) > 0
}

// mailElsewhere tells whether the domain's mail does not (all) come here yet.
func (f findings) mailElsewhere() bool {
	for i, r := range f.records {
		if r.Purpose == dnsrecords.PurposeInbound {
			return f.states[i] != dnsrecords.StateFound
		}
	}
	return false
}

// any tells whether something has been published.
func (f findings) any() bool {
	return slices.ContainsFunc(f.states, func(s dnsrecords.State) bool {
		return s == dnsrecords.StateFound || s == dnsrecords.StateWaiting
	})
}

func (f findings) byKey() map[string]dnsrecords.State {
	states := make(map[string]dnsrecords.State, len(f.records))
	for i, r := range f.records {
		states[r.Key()] = f.states[i]
	}
	return states
}

// inspect asks SES and DNS what is in place of each record the domain must
// publish; a domain SES has given no DKIM tokens has none yet. An identity
// SES does not have, or that is not the project's, has seen nothing, so no
// domain is activated on it. An active domain whose identity is not the
// project's, like one hosted before the platform managed identities, sends
// already: DNS alone says what is in place. A failed lookup is an error, as
// nothing can be said this time.
func (c Checker) inspect(ctx context.Context, info store.DomainInfo) (findings, error) {
	if len(info.DNS.DKIMTokens) == 0 {
		return findings{}, nil
	}
	records, err := dnsrecords.Required(dnsrecords.Params{
		Domain: info.Domain.Name, Region: c.Region, DKIMTokens: info.DNS.DKIMTokens, MailFromLabel: info.DNS.MailFromLabel,
	})
	if err != nil {
		return findings{}, fmt.Errorf("onboarding: the domain's records: %w", err)
	}
	seen, err := c.Identities.Status(ctx, info.Domain.Name)
	if err != nil && !errors.Is(err, sesidentity.ErrNoIdentity) && !errors.Is(err, sesidentity.ErrNotManaged) {
		return findings{}, fmt.Errorf("onboarding: SES: %w", err)
	}
	dnsDecides := info.Domain.Status == routing.DomainActive && errors.Is(err, sesidentity.ErrNotManaged)
	states := make([]dnsrecords.State, len(records))
	errs := make([]error, len(records))
	var lookups sync.WaitGroup
	for i, r := range records {
		if seenBySES(seen, r) {
			states[i] = dnsrecords.StateFound // SES decides; no lookup can add to it
			continue
		}
		sesWaits := checkedBySES(r) && !dnsDecides
		lookups.Go(func() { states[i], errs[i] = c.lookUp(ctx, r, sesWaits) })
	}
	lookups.Wait()
	if err := errors.Join(errs...); err != nil {
		return findings{}, err
	}
	return findings{records: records, states: states}, nil
}

// checkedBySES tells whether SES looks at the record itself, and uses it only
// once it has seen it: the DKIM records and the MX record of the MAIL FROM
// domain, but not that domain's SPF record.
func checkedBySES(r dnsrecords.Record) bool {
	return r.Purpose == dnsrecords.PurposeDKIM || (r.Purpose == dnsrecords.PurposeMailFrom && r.Type == dnsrecords.TypeMX)
}

func seenBySES(seen sesidentity.Status, r dnsrecords.Record) bool {
	if !checkedBySES(r) {
		return false
	}
	if r.Purpose == dnsrecords.PurposeDKIM {
		return seen.DKIM
	}
	return seen.MailFrom
}

// lookUp says what DNS has where the record should be. With sesWaits, a
// record that is found here is one SES has yet to see.
func (c Checker) lookUp(ctx context.Context, r dnsrecords.Record, sesWaits bool) (dnsrecords.State, error) {
	published, err := c.DNS.Lookup(ctx, r.Name, r.Type)
	if err != nil {
		return "", err
	}
	state := StateOf(r, published)
	if state == dnsrecords.StateFound && sesWaits {
		return dnsrecords.StateWaiting, nil
	}
	return state, nil
}

// StateOf says what is in place of a record, given what DNS has of its type
// at its name (Resolver).
func StateOf(r dnsrecords.Record, published []string) dnsrecords.State {
	prefix, isPolicy := policyPrefixes[r.Purpose]
	switch {
	case r.Type == dnsrecords.TypeMX:
		return hostState(mxHosts(published), r.Value)
	case r.Type == dnsrecords.TypeCNAME:
		return hostState(hostNames(published), r.Value)
	case isPolicy:
		return policyState(published, prefix)
	default:
		return spfState(published)
	}
}

// hostState needs want to be the only host: mail goes to every MX host
// listed, and to another one first if its priority is lower.
func hostState(hosts []string, want string) dnsrecords.State {
	switch {
	case len(hosts) == 0:
		return dnsrecords.StateMissing
	case !slices.Contains(hosts, want):
		return dnsrecords.StateDifferent
	case slices.ContainsFunc(hosts, func(h string) bool { return h != want }):
		return dnsrecords.StateDuplicate
	default:
		return dnsrecords.StateFound
	}
}

// spfState needs exactly one SPF record (two are a permanent error, RFC
// 7208 4.5), and that one to include SES.
func spfState(txt []string) dnsrecords.State {
	var spf []string
	for _, r := range txt {
		if r = strings.ToLower(r); strings.HasPrefix(r, spfPrefix) {
			spf = append(spf, r)
		}
	}
	switch {
	case len(spf) == 0:
		return dnsrecords.StateMissing
	case len(spf) > 1:
		return dnsrecords.StateDuplicate
	case !slices.ContainsFunc(strings.Fields(spf[0]), func(term string) bool { return strings.TrimPrefix(term, "+") == spfInclude }):
		return dnsrecords.StateDifferent
	default:
		return dnsrecords.StateFound
	}
}

// policyState needs exactly one record that starts with prefix.
func policyState(txt []string, prefix string) dnsrecords.State {
	count := 0
	for _, r := range txt {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r)), prefix) {
			count++
		}
	}
	switch count {
	case 0:
		return dnsrecords.StateMissing
	case 1:
		return dnsrecords.StateFound
	default:
		return dnsrecords.StateDuplicate
	}
}
