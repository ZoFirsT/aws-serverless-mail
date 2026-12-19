package onboarding

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	mxKey       = "MX example.net"
	spfKey      = "TXT example.net"
	dmarcKey    = "TXT _dmarc.example.net"
	bounceMXKey = "MX bounce.example.net"
	bounceSPF   = "TXT bounce.example.net"
)

func dkimKey(token string) string { return "CNAME " + token + "._domainkey.example.net" }

// checked runs one round and returns the states it stored for example.net.
func checked(t *testing.T, f *fixture) map[string]dnsrecords.State {
	t.Helper()
	if _, err := f.checker().Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	return f.domains.checks["example.net"].States
}

func TestRun_StoresWhatItFoundOfEveryRecord(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))

	states := checked(t, f)

	for _, key := range []string{mxKey, spfKey, dmarcKey, bounceMXKey, bounceSPF, dkimKey(tokens[0]), dkimKey(tokens[1]), dkimKey(tokens[2])} {
		if states[key] != dnsrecords.StateFound {
			t.Errorf("%s = %q, want found", key, states[key])
		}
	}
	if len(states) != 8 {
		t.Errorf("states = %v, want the 8 records", states)
	}
	if at := f.domains.checks["example.net"].At; !at.Equal(now) {
		t.Errorf("checked at %v, want now", at)
	}
}

func TestRun_RecordStates(t *testing.T) {
	const ours, include = "10 inbound-smtp.ap-southeast-1.amazonaws.com.", "v=spf1 include:amazonses.com ~all"
	cases := []struct {
		name    string
		lookup  string
		records []string
		key     string
		want    dnsrecords.State
	}{
		{"no MX", "example.net MX", nil, mxKey, dnsrecords.StateMissing},
		{"the mail goes elsewhere", "example.net MX", []string{"10 mx.other.example."}, mxKey, dnsrecords.StateDifferent},
		{"a domain that takes no mail (null MX)", "example.net MX", []string{"0 ."}, mxKey, dnsrecords.StateDifferent},
		{"the old servers are still listed", "example.net MX", []string{ours, "20 mx.other.example."}, mxKey, dnsrecords.StateDuplicate},
		{"MX in capitals", "example.net MX", []string{strings.ToUpper(ours)}, mxKey, dnsrecords.StateFound},
		{"no SPF among the TXT records", "example.net TXT", []string{"google-site-verification=x"}, spfKey, dnsrecords.StateMissing},
		{"an SPF record without SES", "example.net TXT", []string{"v=spf1 include:_spf.example ~all"}, spfKey, dnsrecords.StateDifferent},
		{"two SPF records", "example.net TXT", []string{include, "v=spf1 include:_spf.example ~all"}, spfKey, dnsrecords.StateDuplicate},
		{"an SPF record for both", "example.net TXT", []string{"V=SPF1 INCLUDE:AMAZONSES.COM include:_spf.example -all"}, spfKey, dnsrecords.StateFound},
		{"an SPF record that spells the qualifier out", "example.net TXT", []string{"v=spf1 +include:amazonses.com ~all"}, spfKey, dnsrecords.StateFound},
		{"no SPF for the bounce domain, which SES does not look at", "bounce.example.net TXT", nil, bounceSPF, dnsrecords.StateMissing},
		{"no DMARC", "_dmarc.example.net TXT", []string{"something else"}, dmarcKey, dnsrecords.StateMissing},
		{"two DMARC records", "_dmarc.example.net TXT", []string{"v=DMARC1; p=none", "v=DMARC1; p=reject"}, dmarcKey, dnsrecords.StateDuplicate},
		{"the domain's own DMARC policy", "_dmarc.example.net TXT", []string{"v=DMARC1; p=reject"}, dmarcKey, dnsrecords.StateFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))
			f.dns.records[tc.lookup] = tc.records

			if got := checked(t, f)[tc.key]; got != tc.want {
				t.Errorf("%s = %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

// Until SES has seen the records it verifies itself, a lookup says why.
func TestRun_SaysWhatSESWaitsFor(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))
	f.ses["example.net"] = sesidentity.Status{}
	f.dns.records[tokens[0]+"._domainkey.example.net CNAME"] = []string{tokens[0] + ".dkim.amazonses.com."}
	f.dns.records[tokens[1]+"._domainkey.example.net CNAME"] = []string{"typo.dkim.amazonses.com."}
	f.dns.records["bounce.example.net MX"] = []string{"10 feedback-smtp.ap-southeast-1.amazonses.com."}
	f.dns.records["bounce.example.net TXT"] = []string{"v=spf1 include:amazonses.com ~all"}

	states := checked(t, f)

	want := map[string]dnsrecords.State{
		dkimKey(tokens[0]): dnsrecords.StateWaiting,
		dkimKey(tokens[1]): dnsrecords.StateDifferent,
		dkimKey(tokens[2]): dnsrecords.StateMissing,
		bounceMXKey:        dnsrecords.StateWaiting,
		bounceSPF:          dnsrecords.StateFound,
	}
	for key, state := range want {
		if states[key] != state {
			t.Errorf("%s = %q, want %q", key, states[key], state)
		}
	}
	if len(f.domains.moves) != 0 {
		t.Errorf("moves = %+v, want none while SES has not verified the domain", f.domains.moves)
	}
}

// otherIdentity is SES with an identity the project did not create.
type otherIdentity struct{}

func (otherIdentity) Status(context.Context, string) (sesidentity.Status, error) {
	return sesidentity.Status{}, fmt.Errorf("%w: access denied", sesidentity.ErrNotManaged)
}

// The platform's own domain had its SES identity before the platform did, so
// SES's view of it is not ours to read. It sends already: DNS is enough.
func TestRun_WhatSESHidesOfAnActiveDomainIsReadFromDNS(t *testing.T) {
	cases := []struct {
		name          string
		status        routing.DomainStatus
		dkim, missing dnsrecords.State
	}{
		{"active", routing.DomainActive, dnsrecords.StateFound, dnsrecords.StateMissing},
		{"being set up", routing.DomainVerifying, dnsrecords.StateWaiting, dnsrecords.StateMissing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(pendingDomain("example.net", tc.status, now.Add(-time.Hour)))
			for _, token := range tokens[:2] {
				f.dns.records[token+"._domainkey.example.net CNAME"] = []string{token + ".dkim.amazonses.com."}
			}
			f.dns.records["bounce.example.net MX"] = []string{"10 feedback-smtp.ap-southeast-1.amazonses.com."}
			c := f.checker()
			c.Identities = otherIdentity{}

			if _, err := c.Run(context.Background()); err != nil {
				t.Fatalf("Run: %v", err)
			}

			states := f.domains.checks["example.net"].States
			want := map[string]dnsrecords.State{
				dkimKey(tokens[0]): tc.dkim, dkimKey(tokens[1]): tc.dkim, dkimKey(tokens[2]): tc.missing, bounceMXKey: tc.dkim,
			}
			for key, state := range want {
				if states[key] != state {
					t.Errorf("%s = %q, want %q", key, states[key], state)
				}
			}
			if len(f.domains.moves) != 0 {
				t.Errorf("moves = %+v, want none on another project's identity", f.domains.moves)
			}
		})
	}
}

func TestRun_FollowsAnActiveDomainUntilItsMailArrivesHere(t *testing.T) {
	everything := store.DNSCheck{At: now.Add(-time.Hour), States: map[string]dnsrecords.State{mxKey: dnsrecords.StateFound}}
	moving := store.DNSCheck{At: now.Add(-time.Hour), States: map[string]dnsrecords.State{mxKey: dnsrecords.StateDifferent, spfKey: dnsrecords.StateFound}}
	cases := []struct {
		name  string
		check store.DNSCheck
		want  int
	}{
		{"never checked", store.DNSCheck{}, 1},
		{"its mail still goes elsewhere", moving, 1},
		{"everything in place", everything, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := pendingDomain("example.net", routing.DomainActive, now.Add(-time.Hour))
			info.DNSCheck = tc.check
			f := newFixture(info)
			f.dns.records["example.net MX"] = nil

			summary, err := f.checker().Run(context.Background())

			if err != nil || summary.Checked != tc.want || len(f.domains.checks) != tc.want {
				t.Errorf("Run = %+v, %v, stored %v; want %d checked", summary, err, f.domains.checks, tc.want)
			}
			if len(f.domains.moves) != 0 || len(f.notifier.sent) != 0 {
				t.Errorf("moves %v, sent %v: an active domain keeps its status, whatever its DNS", f.domains.moves, f.notifier.sent)
			}
		})
	}
}

func TestRun_TellsThatTheMailStillGoesElsewhere(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))
	f.dns.records["example.net MX"] = []string{"10 mx.other.example."}

	checked(t, f)

	if len(f.notifier.sent) == 0 || !f.notifier.sent[0].notice.MailElsewhere {
		t.Errorf("sent = %+v, want a notice that the MX record is the last step", f.notifier.sent)
	}
}

func TestRun_StoresNothingWhenALookupFails(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))
	f.dns.err = errDoH

	if states := checked(t, f); states != nil {
		t.Errorf("stored %v, want the last good check kept", states)
	}
}

// A domain whose DNS is broken must not be looked at for ever.
func TestRun_ADomainWhoseDNSCannotBeReadFailsAfterAWeek(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-8*24*time.Hour)))
	f.dns.err = errDoH

	summary, err := f.checker().Run(context.Background())

	if want := (move{"example.net", routing.DomainVerifying, routing.DomainFailed}); err != nil || len(f.domains.moves) != 1 || f.domains.moves[0] != want {
		t.Errorf("Run = %+v, %v, moves %v; want %v", summary, err, f.domains.moves, want)
	}
	if len(f.domains.checks) != 0 {
		t.Errorf("stored %v, want the last good check kept", f.domains.checks)
	}
}

func TestRun_AnActiveDomainWhoseDNSCannotBeReadIsAnError(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainActive, now.Add(-30*24*time.Hour)))
	f.dns.err = errDoH

	summary, err := f.checker().Run(context.Background())

	if err != nil || summary.Errors != 1 || len(f.domains.moves) != 0 {
		t.Errorf("Run = %+v, %v, moves %v; want it counted as an error, and the domain left alone", summary, err, f.domains.moves)
	}
}

func TestRun_ACheckThatCannotBeStoredIsAnError(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour)))
	f.domains.saveErr = errors.New("throttled")

	summary, err := f.checker().Run(context.Background())

	if err != nil || summary.Errors != 1 || len(f.domains.moves) != 0 {
		t.Errorf("Run = %+v, %v, moves %v; want one error and no move", summary, err, f.domains.moves)
	}
}

func TestCheckNow(t *testing.T) {
	t.Run("activates a domain that is ready", func(t *testing.T) {
		info := pendingDomain("example.net", routing.DomainPendingDNS, time.Time{})
		f := newFixture(info)

		if err := f.checker().CheckNow(context.Background(), info); err != nil {
			t.Fatalf("CheckNow: %v", err)
		}

		if want := (move{"example.net", routing.DomainPendingDNS, routing.DomainActive}); len(f.domains.moves) != 1 || f.domains.moves[0] != want {
			t.Errorf("moves = %v, want %v", f.domains.moves, want)
		}
		if f.domains.checks["example.net"].States == nil {
			t.Error("the check is not stored")
		}
	})
	t.Run("leaves failing a domain to the next round, which tells people", func(t *testing.T) {
		info := pendingDomain("example.net", routing.DomainVerifying, now.Add(-73*time.Hour))
		f := newFixture(info)
		f.ses["example.net"] = sesidentity.Status{}

		if err := f.checker().CheckNow(context.Background(), info); err != nil || len(f.domains.moves) != 0 {
			t.Errorf("CheckNow = %v, moves %v; want it checked and not failed", err, f.domains.moves)
		}
	})
	t.Run("does not move a failed or suspended domain", func(t *testing.T) {
		for _, status := range []routing.DomainStatus{routing.DomainFailed, routing.DomainSuspended} {
			info := pendingDomain("example.net", status, now.Add(-time.Hour))
			f := newFixture(info)

			if err := f.checker().CheckNow(context.Background(), info); err != nil || len(f.domains.moves) != 0 || len(f.domains.checks) != 1 {
				t.Errorf("%s: CheckNow = %v, moves %v, stored %v; want only the check stored", status, err, f.domains.moves, f.domains.checks)
			}
		}
	})
	t.Run("does nothing within 30 seconds of the last check", func(t *testing.T) {
		info := pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour))
		info.DNSCheck = store.DNSCheck{At: now.Add(-29 * time.Second), States: map[string]dnsrecords.State{mxKey: dnsrecords.StateMissing}}
		f := newFixture(info)

		if err := f.checker().CheckNow(context.Background(), info); err != nil || len(f.domains.checks) != 0 {
			t.Errorf("CheckNow = %v, stored %v; want the last check kept", err, f.domains.checks)
		}

		info.DNSCheck.At = now.Add(-CheckCooldown)
		if err := f.checker().CheckNow(context.Background(), info); err != nil || len(f.domains.checks) != 1 {
			t.Errorf("CheckNow after the cooldown = %v, stored %v; want a new check", err, f.domains.checks)
		}
	})
	t.Run("does not look again within 30 seconds of a check that failed", func(t *testing.T) {
		info := pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour))
		f := newFixture(info)
		f.dns.err = errDoH
		if err := f.checker().CheckNow(context.Background(), info); !errors.Is(err, errDoH) {
			t.Fatalf("CheckNow = %v, want the lookup's error", err)
		}
		f.dns.err = nil

		if err := f.checker().CheckNow(context.Background(), info); err != nil || len(f.domains.checks) != 0 {
			t.Errorf("CheckNow = %v, stored %v; want no second look yet", err, f.domains.checks)
		}
	})
	t.Run("gives up before the caller's time is up", func(t *testing.T) {
		info := pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour))
		c := newFixture(info).checker()
		ses := &deadlineSES{}
		c.Identities = ses

		if err := c.CheckNow(context.Background(), info); err != nil || !ses.bounded {
			t.Errorf("CheckNow = %v, bounded %t; want a deadline on the check", err, ses.bounded)
		}
	})
	t.Run("says when the check failed, and logs no domain", func(t *testing.T) {
		info := pendingDomain("example.net", routing.DomainVerifying, now.Add(-time.Hour))
		f := newFixture(info)
		f.dns.err = errDoH

		if err := f.checker().CheckNow(context.Background(), info); !errors.Is(err, errDoH) {
			t.Errorf("CheckNow = %v, want the lookup's error", err)
		}
		if logs := f.logs.String(); !strings.Contains(logs, "dns_lookup") || strings.Contains(logs, "example") {
			t.Errorf("logs = %s, want the cause and no domain", logs)
		}
	})
	t.Run("a domain with no DKIM tokens has nothing to check", func(t *testing.T) {
		info := store.DomainInfo{Domain: routing.Domain{Name: "example.net", Status: routing.DomainPendingDNS}}
		f := newFixture(info)

		if err := f.checker().CheckNow(context.Background(), info); err != nil || len(f.domains.checks) != 0 || len(f.domains.moves) != 0 {
			t.Errorf("CheckNow = %v, stored %v, moves %v; want nothing", err, f.domains.checks, f.domains.moves)
		}
	})
}

// deadlineSES notes whether it was asked with a deadline.
type deadlineSES struct{ bounded bool }

func (d *deadlineSES) Status(ctx context.Context, _ string) (sesidentity.Status, error) {
	_, d.bounded = ctx.Deadline()
	return sesidentity.Status{}, nil
}

func TestStateOf_OptionalRecords(t *testing.T) {
	const endpoint = "d111111abcdef8.cloudfront.net"
	records, err := dnsrecords.Hosts(dnsrecords.HostParams{Domain: "example.net", Endpoint: endpoint})
	if err != nil {
		t.Fatalf("Hosts: %v", err)
	}
	webmail, policy, reports := records[0], records[2], records[3]
	for _, c := range []struct {
		name      string
		record    dnsrecords.Record
		published []string
		want      dnsrecords.State
	}{
		{"the name points here", webmail, []string{"D111111abcdef8.cloudfront.net."}, dnsrecords.StateFound},
		{"the name points elsewhere", webmail, []string{"mail.other.example."}, dnsrecords.StateDifferent},
		{"no such name", webmail, nil, dnsrecords.StateMissing},
		{"an MTA-STS record with another ID", policy, []string{"v=STSv1; id=1"}, dnsrecords.StateFound},
		{"two MTA-STS records", policy, []string{"v=STSv1; id=1", "v=STSv1; id=2"}, dnsrecords.StateDuplicate},
		{"reports to another mailbox", reports, []string{"v=TLSRPTv1; rua=mailto:tls@other.example"}, dnsrecords.StateFound},
		{"something else at the name", reports, []string{"v=STSv1; id=1"}, dnsrecords.StateMissing},
	} {
		if got := StateOf(c.record, c.published); got != c.want {
			t.Errorf("%s = %s, want %s", c.name, got, c.want)
		}
	}
}
