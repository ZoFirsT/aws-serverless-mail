package onboarding

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const region = "ap-southeast-1"

var now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

type move struct {
	name     string
	from, to routing.DomainStatus
}

type fakeDomains struct {
	domains []store.DomainInfo
	listErr error
	marked  map[string]time.Time
	moves   []move
	moveErr error
	checks  map[string]store.DNSCheck
	saveErr error
	claimed map[string]time.Time
	actors  []store.Actor
	users   map[string][]store.UserSummary
	audit   map[string][]store.AuditEntry
	address map[string]*routing.AddressEntry
}

func (f *fakeDomains) GetAddress(_ context.Context, email string) (*routing.AddressEntry, error) {
	return f.address[email], nil
}

func (f *fakeDomains) ListDomains(context.Context) ([]store.DomainInfo, error) {
	return f.domains, f.listErr
}

func (f *fakeDomains) MarkChecking(_ context.Context, name string, at time.Time) (time.Time, error) {
	if f.marked == nil {
		f.marked = map[string]time.Time{}
	}
	if first, ok := f.marked[name]; ok {
		return first, nil
	}
	f.marked[name] = at
	return at, nil
}

func (f *fakeDomains) SetOnboardingStatus(_ context.Context, by store.Actor, name string, from, to routing.DomainStatus) error {
	if f.moveErr != nil {
		return f.moveErr
	}
	f.actors = append(f.actors, by)
	f.moves = append(f.moves, move{name, from, to})
	return nil
}

func (f *fakeDomains) RecordDNSCheck(_ context.Context, name string, check store.DNSCheck) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	if f.checks == nil {
		f.checks = map[string]store.DNSCheck{}
	}
	f.checks[name] = check
	return nil
}

func (f *fakeDomains) ClaimDNSCheck(_ context.Context, name string, at time.Time, cooldown time.Duration) (bool, error) {
	if last, ok := f.claimed[name]; ok && at.Sub(last) < cooldown {
		return false, nil
	}
	if f.claimed == nil {
		f.claimed = map[string]time.Time{}
	}
	f.claimed[name] = at
	return true, nil
}

func (f *fakeDomains) ListUsers(_ context.Context, domain, _ string, _ int) (store.UserPage, error) {
	return store.UserPage{Users: f.users[domain]}, nil
}

func (f *fakeDomains) ListAudit(_ context.Context, domain, _ string, _ int) (store.AuditPage, error) {
	return store.AuditPage{Entries: f.audit[domain]}, nil
}

type fakeSES map[string]sesidentity.Status

func (f fakeSES) Status(_ context.Context, domain string) (sesidentity.Status, error) {
	s, ok := f[domain]
	if !ok {
		return sesidentity.Status{}, sesidentity.ErrNoIdentity
	}
	return s, nil
}

type fakeDNS struct {
	records map[string][]string // "name TYPE" -> records
	err     error
}

func (f fakeDNS) Lookup(_ context.Context, name string, t dnsrecords.Type) ([]string, error) {
	return f.records[name+" "+string(t)], f.err
}

type sent struct {
	to     string
	notice Notice
}

type fakeNotifier struct {
	sent []sent
	err  error
}

func (f *fakeNotifier) Notify(_ context.Context, to string, n Notice) error {
	f.sent = append(f.sent, sent{to, n})
	return f.err
}

var tokens = []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)}

func pendingDomain(name string, status routing.DomainStatus, since time.Time) store.DomainInfo {
	return store.DomainInfo{
		Domain:        routing.Domain{Name: name, Status: status, Type: routing.DomainPrimary},
		DNS:           store.DomainDNS{DKIMTokens: tokens, MailFromLabel: "bounce"},
		CheckingSince: since,
	}
}

func published(domain string) map[string][]string {
	return map[string][]string{
		domain + " MX":              {"10 inbound-smtp.ap-southeast-1.amazonaws.com."},
		domain + " TXT":             {"google-site-verification=x", "v=spf1 include:amazonses.com ~all"},
		"bounce." + domain + " TXT": {"v=spf1 include:amazonses.com ~all"},
		"_dmarc." + domain + " TXT": {"v=DMARC1; p=none"},
	}
}

type fixture struct {
	domains  *fakeDomains
	ses      fakeSES
	dns      fakeDNS
	notifier *fakeNotifier
	logs     *bytes.Buffer
}

func newFixture(domains ...store.DomainInfo) *fixture {
	return &fixture{
		domains: &fakeDomains{
			domains: domains,
			users: map[string][]store.UserSummary{"example.net": {
				{Email: "boss@example.net", Role: auth.RoleDomainAdmin, Status: auth.StatusActive},
				{Email: "staff@example.net", Role: auth.RoleUser, Status: auth.StatusActive},
				{Email: "gone@example.net", Role: auth.RoleDomainAdmin, Status: auth.StatusSuspended},
			}},
			audit: map[string][]store.AuditEntry{"example.net": {
				{Action: store.AuditDomainDNS, ActorID: "u-root", ActorEmail: "root@example.org"},
				{Action: store.AuditDomainCreate, ActorID: "u-root", ActorEmail: "root@example.org"},
			}},
			address: map[string]*routing.AddressEntry{
				"root@example.org": {Email: "root@example.org", Type: routing.AddressUser, UserID: "u-root"},
			},
		},
		ses:      fakeSES{"example.net": {DKIM: true, MailFrom: true}},
		dns:      fakeDNS{records: published("example.net")},
		notifier: &fakeNotifier{},
		logs:     &bytes.Buffer{},
	}
}

func (f *fixture) checker() Checker {
	return Checker{
		Domains: f.domains, Identities: f.ses, DNS: f.dns, Notifier: f.notifier,
		Region: region, Now: func() time.Time { return now }, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}
}

func TestRun_ActivatesADomainWithEverythingInPlaceAndTellsItsAdmins(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))

	summary, err := f.checker().Run(context.Background())

	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := []move{{"example.net", routing.DomainVerifying, routing.DomainActive}}; !reflect.DeepEqual(f.domains.moves, want) {
		t.Errorf("moves = %+v, want %+v", f.domains.moves, want)
	}
	if f.domains.actors[0] != store.DomainCheckerActor() {
		t.Errorf("actor = %+v, want the checker", f.domains.actors[0])
	}
	var to []string
	for _, s := range f.notifier.sent {
		to = append(to, s.to)
		if s.notice != (Notice{Domain: "example.net", Kind: NoticeActive}) {
			t.Errorf("notice = %+v, want example.net active", s.notice)
		}
	}
	if want := []string{"root@example.org", "boss@example.net"}; !reflect.DeepEqual(to, want) {
		t.Errorf("sent to %q, want %q (the adder and the active domain admins, once each)", to, want)
	}
	if summary.Activated != 1 || summary.Checked != 1 {
		t.Errorf("summary = %+v, want 1 checked and activated", summary)
	}
	if strings.Contains(f.logs.String(), "example") {
		t.Errorf("logs name a domain or address: %s", f.logs)
	}
}

func TestRun_StatusRules(t *testing.T) {
	cases := []struct {
		name   string
		domain store.DomainInfo
		setup  func(*fixture)
		want   []move
	}{
		{
			"a pending domain with some records moves to VERIFYING",
			pendingDomain("example.net", routing.DomainPendingDNS, now.Add(-time.Hour)),
			func(f *fixture) { f.ses["example.net"] = sesidentity.Status{} },
			[]move{{"example.net", routing.DomainPendingDNS, routing.DomainVerifying}},
		},
		{
			"a pending domain with nothing yet stays",
			pendingDomain("example.net", routing.DomainPendingDNS, now.Add(-time.Hour)),
			func(f *fixture) {
				f.ses["example.net"] = sesidentity.Status{}
				f.dns.records = nil
			},
			nil,
		},
		{
			"a verifying domain missing DMARC stays",
			pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)),
			func(f *fixture) { delete(f.dns.records, "_dmarc.example.net TXT") },
			nil,
		},
		{
			"two SPF records are an error, so it stays",
			pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)),
			func(f *fixture) {
				f.dns.records["example.net TXT"] = []string{"v=spf1 include:amazonses.com ~all", "v=spf1 -all"}
			},
			nil,
		},
		{
			"an MX elsewhere does not hold it back: mail moves last",
			pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)),
			func(f *fixture) { f.dns.records["example.net MX"] = []string{"10 mx.other.example."} },
			[]move{{"example.net", routing.DomainVerifying, routing.DomainActive}},
		},
		{
			"no MAIL FROM in SES stays",
			pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)),
			func(f *fixture) { f.ses["example.net"] = sesidentity.Status{DKIM: true} },
			nil,
		},
		{
			"no DKIM in SES stays",
			pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)),
			func(f *fixture) { f.ses["example.net"] = sesidentity.Status{MailFrom: true} },
			nil,
		},
		{
			"past 72 hours it fails",
			pendingDomain("example.net", routing.DomainVerifying, now.Add(-73*time.Hour)),
			func(f *fixture) { f.ses["example.net"] = sesidentity.Status{} },
			[]move{{"example.net", routing.DomainVerifying, routing.DomainFailed}},
		},
		{
			"past 72 hours but all in place, it is activated",
			pendingDomain("example.net", routing.DomainVerifying, now.Add(-73*time.Hour)),
			nil,
			[]move{{"example.net", routing.DomainVerifying, routing.DomainActive}},
		},
		{
			"a domain without DKIM tokens is never activated",
			store.DomainInfo{Domain: routing.Domain{Name: "example.net", Status: routing.DomainVerifying}, CheckingSince: now.Add(-time.Hour)},
			nil,
			nil,
		},
		{
			"an active domain is left alone",
			pendingDomain("example.net", routing.DomainActive, now.Add(-time.Hour)),
			func(f *fixture) { f.ses["example.net"] = sesidentity.Status{} },
			nil,
		},
		{
			"a failed domain is left alone until checked again",
			pendingDomain("example.net", routing.DomainFailed, now.Add(-100*time.Hour)),
			nil,
			nil,
		},
		{
			"an identity SES does not have counts as nothing found",
			pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)),
			func(f *fixture) { delete(f.ses, "example.net") },
			nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(tc.domain)
			if tc.setup != nil {
				tc.setup(f)
			}

			if _, err := f.checker().Run(context.Background()); err != nil {
				t.Fatalf("Run: %v", err)
			}

			if !reflect.DeepEqual(f.domains.moves, tc.want) {
				t.Errorf("moves = %+v, want %+v", f.domains.moves, tc.want)
			}
		})
	}
}

func TestRun_StartsTheClockOnTheFirstLook(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainPendingDNS, time.Time{}))
	f.ses["example.net"] = sesidentity.Status{}
	f.dns.records = nil

	if _, err := f.checker().Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := f.domains.marked["example.net"]; !got.Equal(now) {
		t.Errorf("marked = %v, want now", got)
	}
}

func TestRun_TellsOnlyTheAdderWhenADomainFails(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainPendingDNS, now.Add(-80*time.Hour)))
	f.dns.records = nil

	if _, err := f.checker().Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	want := []sent{{"root@example.org", Notice{Domain: "example.net", Kind: NoticeFailed}}}
	if !reflect.DeepEqual(f.notifier.sent, want) {
		t.Errorf("sent = %+v, want %+v", f.notifier.sent, want)
	}
}

func TestRun_OneDomainsFailureDoesNotStopTheOthers(t *testing.T) {
	f := newFixture(
		pendingDomain("broken.example", routing.DomainVerifying, now.Add(-time.Hour)),
		pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)),
	)
	// broken.example has published nothing yet: it stays, and example.net goes on.
	f.ses["broken.example"] = sesidentity.Status{DKIM: true, MailFrom: true}

	summary, err := f.checker().Run(context.Background())

	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if summary.Checked != 2 || summary.Activated != 1 {
		t.Errorf("summary = %+v, want 2 checked, 1 activated", summary)
	}
}

func TestRun_Failures(t *testing.T) {
	t.Run("listing the domains fails the run", func(t *testing.T) {
		f := newFixture()
		f.domains.listErr = errors.New("throttled")

		if _, err := f.checker().Run(context.Background()); err == nil {
			t.Fatal("Run = nil, want the error")
		}
	})
	t.Run("a DNS failure skips the domain this time", func(t *testing.T) {
		f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-100*time.Hour)))
		f.dns.err = errDoH

		summary, err := f.checker().Run(context.Background())

		if err != nil || len(f.domains.moves) != 0 || summary.Errors != 1 {
			t.Errorf("Run = %+v, %v, moves %+v; want one error and no move", summary, err, f.domains.moves)
		}
	})
	t.Run("a status that changed meanwhile is no error", func(t *testing.T) {
		f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))
		f.domains.moveErr = store.ErrDomainChanged

		summary, err := f.checker().Run(context.Background())

		if err != nil || summary.Errors != 0 || len(f.notifier.sent) != 0 {
			t.Errorf("Run = %+v, %v, sent %+v; want no error and no notice", summary, err, f.notifier.sent)
		}
	})
	t.Run("a notice that cannot be sent is logged, and the domain stays active", func(t *testing.T) {
		f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))
		f.notifier.err = errors.New("ses down")

		summary, err := f.checker().Run(context.Background())

		if err != nil || summary.Activated != 1 || !strings.Contains(f.logs.String(), "notice not sent") {
			t.Errorf("Run = %+v, %v; logs %s", summary, err, f.logs)
		}
	})
	t.Run("without a notifier nobody is told", func(t *testing.T) {
		f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))
		c := f.checker()
		c.Notifier = nil

		if summary, err := c.Run(context.Background()); err != nil || summary.Activated != 1 {
			t.Errorf("Run = %+v, %v; want the domain activated", summary, err)
		}
	})
}
