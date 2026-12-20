package domainhosts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	endpoint = "d111111abcdef8.cloudfront.net"
	region   = "ap-southeast-1"
	webmail  = "mail.example.net"
	mtaSTS   = "mta-sts.example.net"
)

var now = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

type fakeDomains struct {
	infos   map[string]store.DomainInfo
	listErr error
	// gone is a domain removed while the round runs.
	gone string
}

func (f *fakeDomains) ListDomains(context.Context) ([]store.DomainInfo, error) {
	names := slices.Sorted(maps.Keys(f.infos))
	infos := make([]store.DomainInfo, len(names))
	for i, name := range names {
		infos[i] = f.infos[name]
	}
	return infos, f.listErr
}

func (f *fakeDomains) RecordHostCheck(_ context.Context, name string, check store.HostCheck) error {
	if name == f.gone {
		return store.ErrNoSuchDomain
	}
	info := f.infos[name]
	info.Hosts = check
	f.infos[name] = info
	return nil
}

// fakeDNS answers by "name TYPE".
type fakeDNS map[string][]string

var errDNS = errors.New("SERVFAIL for mail.example.net")

func (f fakeDNS) Lookup(_ context.Context, name string, t dnsrecords.Type) ([]string, error) {
	values := f[name+" "+string(t)]
	if len(values) == 1 && values[0] == "fail" {
		return nil, errDNS
	}
	return values, nil
}

// fakeCloudFront keeps tenants as CloudFront does: one certificate request at
// a time, and only a disabled tenant is deleted.
type fakeCloudFront struct {
	tenants map[string]Tenant
	certs   map[string]Certificate
	calls   []string
	err     error // of every change
	// shared says the distribution's own certificate covers the names, so that
	// CloudFront makes none.
	shared bool
}

func (f *fakeCloudFront) List(context.Context) ([]Tenant, error) {
	ids := slices.Sorted(maps.Keys(f.tenants))
	tenants := make([]Tenant, len(ids))
	for i, id := range ids {
		tenants[i] = f.tenants[id]
	}
	return tenants, nil
}

func (f *fakeCloudFront) Create(_ context.Context, name string, hosts []string) error {
	f.calls = append(f.calls, "create "+strings.Join(hosts, ","))
	if f.err != nil {
		return f.err
	}
	f.tenants[name] = Tenant{ID: name, Name: name, Ours: true, Hosts: hosts, Enabled: true, SharedCertificate: f.shared}
	if !f.shared {
		f.certs[name] = Certificate{ARN: "arn:1", Status: CertificatePending}
	}
	return nil
}

func (f *fakeCloudFront) Certificate(_ context.Context, id string) (Certificate, error) {
	return f.certs[id], nil
}

func (f *fakeCloudFront) Attach(_ context.Context, id, arn string) error {
	f.calls = append(f.calls, "attach "+arn)
	t := f.tenants[id]
	t.CertificateARN = arn
	f.tenants[id] = t
	return f.err
}

func (f *fakeCloudFront) Request(_ context.Context, id string, hosts []string) error {
	f.calls = append(f.calls, "request "+strings.Join(hosts, ","))
	if f.err != nil {
		return f.err
	}
	t := f.tenants[id]
	t.Hosts, t.Enabled = hosts, true
	f.tenants[id] = t
	if !f.shared {
		f.certs[id] = Certificate{ARN: "arn:2", Status: CertificatePending}
	}
	return nil
}

func (f *fakeCloudFront) Enable(_ context.Context, id string) error {
	f.calls = append(f.calls, "enable")
	t := f.tenants[id]
	t.Enabled = true
	f.tenants[id] = t
	return f.err
}

func (f *fakeCloudFront) Remove(_ context.Context, t Tenant) error {
	if t.Enabled {
		f.calls = append(f.calls, "disable")
		t.Enabled = false
		f.tenants[t.ID] = t
		return f.err
	}
	f.calls = append(f.calls, "delete")
	delete(f.tenants, t.ID)
	return f.err
}

type fixture struct {
	domains *fakeDomains
	dns     fakeDNS
	cf      *fakeCloudFront
	log     *bytes.Buffer
	now     time.Time
	limit   int
	webHost string
}

// newFixture hosts example.net, active, with its mail here and both of its
// names pointing here.
func newFixture() *fixture {
	return &fixture{
		domains: &fakeDomains{infos: map[string]store.DomainInfo{
			"example.net": {Domain: routing.Domain{Name: "example.net", Status: routing.DomainActive}},
		}},
		dns: fakeDNS{
			"example.net MX":   {"10 inbound-smtp.ap-southeast-1.amazonaws.com."},
			webmail + " CNAME": {endpoint + "."},
			mtaSTS + " CNAME":  {endpoint + "."},
		},
		cf:    &fakeCloudFront{tenants: map[string]Tenant{}, certs: map[string]Certificate{}},
		log:   &bytes.Buffer{},
		now:   now,
		limit: 10,
	}
}

func (f *fixture) run(t *testing.T) Summary {
	t.Helper()
	summary, err := f.checker().Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return summary
}

func (f *fixture) checker() Checker {
	return Checker{
		Domains: f.domains, DNS: f.dns, Tenants: f.cf, Endpoint: endpoint, WebHost: f.webHost, Region: region, Limit: f.limit,
		Now: func() time.Time { return f.now }, Log: slog.New(slog.NewJSONHandler(f.log, nil)),
	}
}

func (f *fixture) check() store.HostCheck { return f.domains.infos["example.net"].Hosts }

// did returns the changes made at CloudFront since the last call.
func (f *fixture) did() string {
	calls := strings.Join(f.cf.calls, "; ")
	f.cf.calls = nil
	return calls
}

// expect runs a round and compares what it did and stored.
func (f *fixture) expect(t *testing.T, step, did string, status store.HostStatus) {
	t.Helper()
	f.run(t)
	if got := f.did(); got != did {
		t.Errorf("%s: did %q, want %q", step, got, did)
	}
	if got := f.check().Status; got != status {
		t.Errorf("%s: status %q, want %q", step, got, status)
	}
}

func (f *fixture) issue(status CertificateStatus) {
	id := TenantName("example.net")
	cert := f.cf.certs[id]
	cert.Status = status
	f.cf.certs[id] = cert
}

func TestRun_ServesTheNamesOnceTheyPointHere(t *testing.T) {
	f := newFixture()
	names := maps.Clone(f.dns)
	delete(f.dns, webmail+" CNAME")
	delete(f.dns, mtaSTS+" CNAME")

	f.expect(t, "no names yet", "", store.HostsWaiting)
	maps.Copy(f.dns, names)
	f.expect(t, "the names point here", "create "+webmail+","+mtaSTS, store.HostsIssuing)
	f.expect(t, "validation", "", store.HostsIssuing)
	f.issue(CertificateIssued)
	f.expect(t, "issued", "attach arn:1", store.HostsIssuing)
	f.expect(t, "served", "", store.HostsReady)
	f.expect(t, "nothing more to do", "", store.HostsReady)

	check := f.check()
	if !check.At.Equal(now) || len(check.States) != 5 {
		t.Errorf("check = %+v, want the 4 records and the MX one as of now", check)
	}
	for key, want := range map[string]dnsrecords.State{
		"MX example.net":   dnsrecords.StateFound,
		"CNAME " + webmail: dnsrecords.StateFound, "CNAME " + mtaSTS: dnsrecords.StateFound,
		"TXT _mta-sts.example.net": dnsrecords.StateMissing, "TXT _smtp._tls.example.net": dnsrecords.StateMissing,
	} {
		if check.States[key] != want {
			t.Errorf("%s = %q, want %q", key, check.States[key], want)
		}
	}
	if strings.Contains(f.log.String(), "example.net") {
		t.Errorf("the log names the domain:\n%s", f.log)
	}
}

// The platform's own domain: the webmail's wildcard certificate, which the
// distribution has too, covers its names, and CloudFront makes no other.
func TestRun_NeedsNoCertificateForNamesThatHaveOne(t *testing.T) {
	f := newFixture()
	f.cf.shared = true
	delete(f.dns, mtaSTS+" CNAME")

	f.expect(t, "the first name", "create "+webmail, store.HostsIssuing)
	f.expect(t, "served at once", "", store.HostsReady)
	f.dns[mtaSTS+" CNAME"] = []string{endpoint + "."}
	f.expect(t, "another name", "request "+webmail+","+mtaSTS, store.HostsIssuing)
	f.expect(t, "both served", "", store.HostsReady)

	delete(f.dns, mtaSTS+" CNAME")
	f.expect(t, "a name is gone for a moment", "", store.HostsReady)
	f.now = f.now.Add(leaveAfter)
	f.expect(t, "an hour later", "request "+webmail, store.HostsIssuing)
	f.expect(t, "the other is still served", "", store.HostsReady)
}

// A check from before the platform knew of such names left a day's wait.
func TestRun_ForgetsARefusalOnceTheNamesNeedNoCertificate(t *testing.T) {
	f := newFixture()
	f.cf.shared = true
	f.run(t)
	f.did()
	info := f.domains.infos["example.net"]
	info.Hosts.Status, info.Hosts.RetryAt = store.HostsRefused, f.now.Add(retryAfter)
	f.domains.infos["example.net"] = info

	f.expect(t, "the next round", "", store.HostsReady)

	if !f.check().RetryAt.IsZero() {
		t.Errorf("RetryAt = %v, want none", f.check().RetryAt)
	}
}

// The webmail of every domain may live at mail.<one of them>.
func TestRun_LeavesTheWebmailsOwnNameAlone(t *testing.T) {
	f := newFixture()
	f.webHost = webmail

	f.expect(t, "the webmail's domain", "create "+mtaSTS, store.HostsIssuing)
	if _, ok := f.check().States["CNAME "+webmail]; ok {
		t.Errorf("states = %v, want none for %s", f.check().States, webmail)
	}
}

func TestRun_FollowsTheNames(t *testing.T) {
	f := newFixture()
	delete(f.dns, webmail+" CNAME")
	f.expect(t, "one name", "create "+mtaSTS, store.HostsIssuing)
	f.dns[webmail+" CNAME"] = []string{endpoint}
	f.expect(t, "a second one while the first waits", "", store.HostsIssuing)
	f.issue(CertificateIssued)
	f.expect(t, "a certificate for both", "request "+webmail+","+mtaSTS, store.HostsIssuing)
	f.issue(CertificateIssued)
	f.expect(t, "issued", "attach arn:2", store.HostsIssuing)
	f.expect(t, "served", "", store.HostsReady)

	// A policy that asks for this platform's servers must not outlive the MX record.
	f.dns["example.net MX"] = []string{"10 mx.other.example."}
	f.expect(t, "the mail moved away", "", store.HostsReady)
	f.now = f.now.Add(time.Hour)
	f.expect(t, "an hour later", "request "+webmail, store.HostsIssuing)
	f.issue(CertificateIssued)
	f.expect(t, "served", "", store.HostsReady)

	delete(f.dns, webmail+" CNAME")
	f.expect(t, "no name is left", "", store.HostsReady)
	f.now = f.now.Add(time.Hour)
	f.expect(t, "an hour later", "disable", store.HostsWaiting)
	f.expect(t, "the place is free again", "delete", store.HostsWaiting)
	if len(f.cf.tenants) != 0 {
		t.Errorf("tenants = %v", f.cf.tenants)
	}
}

// One empty answer, from a zone being edited or a resolver, takes no name down.
func TestRun_KeepsServingANameThatIsGoneForAMoment(t *testing.T) {
	f := newFixture()
	f.run(t)
	f.issue(CertificateIssued)
	f.run(t)
	f.did()
	names := maps.Clone(f.dns)
	clear(f.dns)

	f.expect(t, "every name is gone", "", store.HostsReady)
	f.now = f.now.Add(59 * time.Minute)
	f.expect(t, "still gone", "", store.HostsReady)
	maps.Copy(f.dns, names)
	f.expect(t, "back", "", store.HostsReady)
	if !f.check().LeavingSince.IsZero() {
		t.Errorf("LeavingSince = %v, want none", f.check().LeavingSince)
	}

	// The next absence has an hour of its own.
	clear(f.dns)
	f.now = f.now.Add(time.Hour)
	f.expect(t, "gone again", "", store.HostsReady)
}

// A certificate that names one that left would never be issued.
func TestRun_AddsNoNameWhileAnotherIsLeaving(t *testing.T) {
	f := newFixture()
	delete(f.dns, webmail+" CNAME")
	f.run(t)
	f.issue(CertificateIssued)
	f.run(t)
	f.did()
	delete(f.dns, mtaSTS+" CNAME")
	f.dns[webmail+" CNAME"] = []string{endpoint}

	f.expect(t, "one left, one came", "", store.HostsReady)
	f.now = f.now.Add(time.Hour)
	f.expect(t, "an hour later", "request "+webmail, store.HostsIssuing)
}

func TestRun_EnablesATenantWhoseNamesAreBack(t *testing.T) {
	f := newFixture()
	id := TenantName("example.net")
	f.cf.tenants[id] = Tenant{ID: id, Name: id, Ours: true, Hosts: []string{webmail, mtaSTS}, CertificateARN: "arn:1"}
	f.cf.certs[id] = Certificate{ARN: "arn:1", Status: CertificateIssued}

	f.expect(t, "disabled", "enable", store.HostsIssuing)
	f.expect(t, "with the certificate it had", "", store.HostsReady)
}

func TestRun_ReplacesATenantThatWasBeingRemoved(t *testing.T) {
	f := newFixture()
	id := TenantName("example.net")
	f.cf.tenants[id] = Tenant{ID: id, Name: id, Ours: true, Hosts: []string{webmail, "mail.example.org"}, CertificateARN: "arn:1"}
	f.cf.certs[id] = Certificate{ARN: "arn:1", Status: CertificateIssued}

	f.expect(t, "disabled, with a name that is not back", "delete", store.HostsIssuing)
	f.expect(t, "a new one", "create "+webmail+","+mtaSTS, store.HostsIssuing)
}

func TestRun_StartsAgainWhenANameLeavesBeforeItsCertificate(t *testing.T) {
	f := newFixture()
	f.run(t)
	f.did()
	delete(f.dns, mtaSTS+" CNAME")

	f.expect(t, "a name left", "", store.HostsIssuing)
	f.now = f.now.Add(time.Hour)
	f.expect(t, "an hour later", "disable", store.HostsIssuing)
	f.expect(t, "disabled", "delete", store.HostsIssuing)
	f.expect(t, "without it", "create "+webmail, store.HostsIssuing)
}

func TestRun_WaitsADayAfterARefusedCertificate(t *testing.T) {
	f := newFixture()
	f.run(t)
	f.did()
	f.issue(CertificateRefused)

	f.expect(t, "refused", "", store.HostsRefused)
	f.now = now.Add(23 * time.Hour)
	f.expect(t, "the same day", "", store.HostsRefused)
	f.now = now.Add(24 * time.Hour)
	f.expect(t, "a day later", "request "+webmail+","+mtaSTS, store.HostsIssuing)
	if !f.check().RetryAt.IsZero() {
		t.Errorf("RetryAt = %v, want none", f.check().RetryAt)
	}
}

func TestRun_StaysWithinTheLimit(t *testing.T) {
	f := newFixture()
	f.limit = 2
	// Tenants of another workload count too: the free ones are the account's.
	f.cf.tenants["other"] = Tenant{ID: "other", Name: "other", Enabled: true}
	for _, name := range []string{"a.example", "b.example"} {
		f.domains.infos[name] = store.DomainInfo{Domain: routing.Domain{Name: name, Status: routing.DomainActive}}
		f.dns["mail."+name+" CNAME"] = []string{endpoint}
	}

	f.run(t)

	if got := f.did(); got != "create mail.a.example" {
		t.Errorf("did %q, want one tenant", got)
	}
	if got := f.domains.infos["b.example"].Hosts.Status; got != store.HostsFull {
		t.Errorf("status = %q, want full", got)
	}
}

func TestRun_WhichDomainsGetNames(t *testing.T) {
	for status, want := range map[routing.DomainStatus]string{
		routing.DomainActive: "create " + webmail + "," + mtaSTS, routing.DomainPendingDNS: "", routing.DomainVerifying: "",
		routing.DomainFailed: "", routing.DomainSuspended: "",
	} {
		f := newFixture()
		info := f.domains.infos["example.net"]
		info.Domain.Status = status
		f.domains.infos["example.net"] = info

		f.run(t)

		if got := f.did(); got != want {
			t.Errorf("%s: did %q, want %q", status, got, want)
		}
	}
}

func TestRun_KeepsTheNamesOfASuspendedDomain(t *testing.T) {
	f := newFixture()
	f.run(t)
	f.did()
	info := f.domains.infos["example.net"]
	info.Domain.Status = routing.DomainSuspended
	f.domains.infos["example.net"] = info
	f.issue(CertificateIssued)

	f.expect(t, "suspended", "attach arn:1", store.HostsIssuing)
}

func TestRun_RemovesTheTenantOfADomainThatLeft(t *testing.T) {
	f := newFixture()
	f.run(t)
	f.did()
	f.cf.tenants["other"] = Tenant{ID: "other", Name: "other", Enabled: true}
	delete(f.domains.infos, "example.net")

	for _, want := range []string{"disable", "delete", ""} {
		f.run(t)
		if got := f.did(); got != want {
			t.Errorf("did %q, want %q", got, want)
		}
	}
	if len(f.cf.tenants) != 1 {
		t.Errorf("tenants = %v, want the other workload's", f.cf.tenants)
	}
}

func TestRun_RefusalsThatAreNotFailures(t *testing.T) {
	for err, want := range map[error]store.HostStatus{ErrTaken: store.HostsTaken, ErrNotSeen: store.HostsIssuing} {
		f := newFixture()
		f.cf.err = err

		f.expect(t, err.Error(), "create "+webmail+","+mtaSTS, want)
	}
}

func TestRun_Failures(t *testing.T) {
	ctx := context.Background()

	f := newFixture()
	f.domains.listErr = errors.New("no table")
	if _, err := f.checker().Run(ctx); err == nil || len(f.cf.calls) != 0 {
		t.Errorf("without the domains: %v, did %q", err, f.did())
	}

	// One domain's failure stops no other, and fails the run so that the alarm sees it.
	f = newFixture()
	f.domains.infos["a.example"] = store.DomainInfo{Domain: routing.Domain{Name: "a.example", Status: routing.DomainActive}}
	f.dns["mail.a.example CNAME"] = []string{endpoint}
	f.cf.err = errors.New("AccessDenied on mail.example.net")
	summary, err := f.checker().Run(ctx)
	if err == nil || strings.Contains(err.Error(), "example") || summary.Failed != 2 || len(f.cf.calls) != 2 {
		t.Errorf("with CloudFront down: %+v, %v", summary, err)
	}

	// DNS that cannot be read changes nothing.
	f = newFixture()
	f.run(t)
	f.did()
	f.dns[webmail+" CNAME"] = []string{"fail"}
	before := f.check()
	f.now = now.Add(time.Minute)
	if summary = f.run(t); f.did() != "" || summary.Unread != 1 || !f.check().At.Equal(before.At) {
		t.Errorf("with DNS down: %+v, %+v", summary, f.check())
	}
	if strings.Contains(f.log.String(), "example.net") {
		t.Errorf("the log names the domain:\n%s", f.log)
	}

	// A domain deleted meanwhile is the next round's.
	f = newFixture()
	f.domains.gone = "example.net"
	f.run(t)
}

func TestRun_StopsBeforeTheDeadline(t *testing.T) {
	f := newFixture()
	f.cf.tenants["gone"] = Tenant{ID: "gone", Name: "gone", Ours: true, Enabled: true}
	ctx, cancel := context.WithTimeout(context.Background(), timeToStop/2)
	defer cancel()

	if _, err := f.checker().Run(ctx); err != nil || f.did() != "" {
		t.Errorf("Run = %v, want nothing started", err)
	}
}

func TestTenantName_IsTheSameEveryTimeAndNamesNoDomain(t *testing.T) {
	name := TenantName("example.net")
	if name != TenantName("example.net") || name == TenantName("example.org") || strings.Contains(name, "example") {
		t.Errorf("TenantName = %q", name)
	}
	if !strings.HasPrefix(name, "aws-serverless-mail-") || len(name) != len("aws-serverless-mail-")+32 {
		t.Errorf("TenantName = %q", name)
	}
}
