package domainhosts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/onboarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// check brings the tenant of one domain in line with DNS and stores how far
// its names are.
func (c Checker) check(ctx context.Context, info store.DomainInfo, tenant Tenant, room *int) error {
	states, hosts, err := c.lookUp(ctx, info)
	if err != nil {
		c.Log.WarnContext(ctx, "DNS of a domain cannot be read", "cause", cause(err))
		return errUnread
	}
	hosts, leavingSince := c.stay(info.Hosts, tenant, hosts)
	status, retryAt, err := c.settle(ctx, info.Hosts, tenant, hosts, room)
	switch {
	case errors.Is(err, ErrTaken):
		status = store.HostsTaken
	case errors.Is(err, ErrNotSeen):
		// The names point here, as DNS just said; CloudFront will see it too.
		status = store.HostsIssuing
	case err != nil:
		return err
	}
	if err != nil {
		c.Log.WarnContext(ctx, "CloudFront refused the names of a domain", "status", status, "cause", cause(err))
	}
	check := store.HostCheck{At: c.Now(), Status: status, States: states, RetryAt: retryAt, LeavingSince: leavingSince}
	if err := c.Domains.RecordHostCheck(ctx, info.Domain.Name, check); err != nil {
		return err
	}
	if status == store.HostsReady {
		return errReady
	}
	return nil
}

// stay returns the names to serve: hosts, or the ones the tenant has while one
// of them has been gone for less than leaveAfter. None is added meanwhile,
// since no certificate is issued for a name that left.
func (c Checker) stay(last store.HostCheck, tenant Tenant, hosts []string) ([]string, time.Time) {
	if !tenant.Enabled || containsAll(hosts, tenant.Hosts) {
		return hosts, time.Time{}
	}
	since := last.LeavingSince
	if since.IsZero() {
		since = c.Now()
	}
	if c.Now().Sub(since) < leaveAfter {
		return tenant.Hosts, since
	}
	return hosts, since
}

// lookUp finds what is in place of each optional record, and which names of
// the domain point here. A policy that lets in only this platform's servers
// is served only while they are the only ones the domain's mail goes to.
func (c Checker) lookUp(ctx context.Context, info store.DomainInfo) (map[string]dnsrecords.State, []string, error) {
	domain := info.Domain.Name
	optional, err := dnsrecords.Hosts(dnsrecords.HostParams{
		Domain: domain, Endpoint: c.Endpoint, WebHost: c.WebHost, MailFromLabel: info.DNS.MailFromLabel,
	})
	if err != nil {
		return nil, nil, err
	}
	records := append([]dnsrecords.Record{dnsrecords.Inbound(domain, c.Region)}, optional...)
	found := make([]dnsrecords.State, len(records))
	errs := make([]error, len(records))
	var wg sync.WaitGroup
	for i, r := range records {
		wg.Go(func() {
			published, err := c.DNS.Lookup(ctx, r.Name, r.Type)
			found[i], errs[i] = onboarding.StateOf(r, published), err
		})
	}
	wg.Wait()
	if i := slices.IndexFunc(errs, func(err error) bool { return err != nil }); i >= 0 {
		return nil, nil, errs[i]
	}
	mailIsHere := found[0] == dnsrecords.StateFound
	states := map[string]dnsrecords.State{records[0].Key(): found[0]}
	var hosts []string
	for i, r := range optional {
		state := found[i+1]
		states[r.Key()] = state
		pointsHere := r.Type == dnsrecords.TypeCNAME && state == dnsrecords.StateFound
		if pointsHere && (r.Purpose != dnsrecords.PurposeMTASTS || mailIsHere) {
			hosts = append(hosts, r.Name)
		}
	}
	return states, hosts, nil
}

// settle takes the next step towards a tenant that serves exactly hosts, and
// says how far it is. last is the check before this one.
func (c Checker) settle(ctx context.Context, last store.HostCheck, tenant Tenant, hosts []string, room *int) (store.HostStatus, time.Time, error) {
	never := time.Time{}
	if tenant.ID == "" {
		status, err := c.open(ctx, tenant.Name, hosts, room)
		return status, never, err
	}
	if len(hosts) == 0 {
		return store.HostsWaiting, never, c.Tenants.Remove(ctx, tenant)
	}
	if !tenant.Enabled {
		// On its way out. With all its names back, so is its certificate;
		// otherwise the next round starts again with a new one.
		if containsAll(hosts, tenant.Hosts) {
			return store.HostsIssuing, never, c.Tenants.Enable(ctx, tenant.ID)
		}
		return store.HostsIssuing, never, c.Tenants.Remove(ctx, tenant)
	}
	if tenant.SharedCertificate {
		// No certificate was made for these names, and none is needed.
		if tenant.serves(hosts) {
			return store.HostsReady, never, nil
		}
		return store.HostsIssuing, never, c.Tenants.Request(ctx, tenant.ID, hosts)
	}
	return c.certify(ctx, last, tenant, hosts)
}

// certify takes the next step towards a certificate of the tenant's own for
// hosts.
func (c Checker) certify(ctx context.Context, last store.HostCheck, tenant Tenant, hosts []string) (store.HostStatus, time.Time, error) {
	never := time.Time{}
	cert, err := c.Tenants.Certificate(ctx, tenant.ID)
	if err != nil {
		return "", never, err
	}
	switch cert.Status {
	case CertificatePending:
		if tenant.CertificateARN == "" && !containsAll(hosts, tenant.Hosts) {
			// A name that left can never be validated, and a tenant has one
			// request at a time: start again instead of waiting 3 days.
			return store.HostsIssuing, never, c.Tenants.Remove(ctx, tenant)
		}
		return store.HostsIssuing, never, nil
	case CertificateRefused:
		if last.RetryAt.IsZero() {
			return store.HostsRefused, c.Now().Add(retryAfter), nil
		}
		if c.Now().Before(last.RetryAt) {
			return store.HostsRefused, last.RetryAt, nil
		}
		return store.HostsIssuing, never, c.Tenants.Request(ctx, tenant.ID, hosts)
	case CertificateIssued:
	}
	if !tenant.serves(hosts) {
		return store.HostsIssuing, never, c.Tenants.Request(ctx, tenant.ID, hosts)
	}
	if tenant.CertificateARN != cert.ARN {
		return store.HostsIssuing, never, c.Tenants.Attach(ctx, tenant.ID, cert.ARN)
	}
	return store.HostsReady, never, nil
}

// open creates the tenant of a domain, if it has names to serve and there is
// room for it.
func (c Checker) open(ctx context.Context, name string, hosts []string, room *int) (store.HostStatus, error) {
	if len(hosts) == 0 {
		return store.HostsWaiting, nil
	}
	if *room <= 0 {
		return store.HostsFull, nil
	}
	if err := c.Tenants.Create(ctx, name, hosts); err != nil {
		return "", err
	}
	*room--
	return store.HostsIssuing, nil
}

// serves says whether the tenant has exactly hosts.
func (t Tenant) serves(hosts []string) bool {
	return len(hosts) == len(t.Hosts) && containsAll(hosts, t.Hosts)
}

// containsAll says whether every one of names is in set.
func containsAll(set, names []string) bool {
	return !slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(set, name) })
}

// cause is what may be logged of an error: an AWS error's message can name
// the domain, so only its code is kept, and only the type of any other.
func cause(err error) string {
	var api smithy.APIError
	switch {
	case errors.As(err, &api):
		return api.ErrorCode()
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return fmt.Sprintf("%T", err)
	}
}
