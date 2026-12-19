package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

var checkerActor = DomainCheckerActor

// hostPending adds company-b.com, waiting for its DNS.
func hostPending(t *testing.T, s *Store) {
	t.Helper()
	d := routing.Domain{Name: "company-b.com", Status: routing.DomainPendingDNS, Type: routing.DomainPrimary}
	if err := s.CreateDomain(context.Background(), testActor, d); err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}
}

func TestMarkChecking_KeepsTheFirstTime(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	hostPending(t, s)
	first := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

	got, err := s.MarkChecking(ctx, "company-b.com", first)
	if err != nil || !got.Equal(first) {
		t.Fatalf("MarkChecking = %v, %v; want %v", got, err, first)
	}
	got, err = s.MarkChecking(ctx, "company-b.com", first.Add(time.Hour))
	if err != nil || !got.Equal(first) {
		t.Fatalf("second MarkChecking = %v, %v; want the first time %v", got, err, first)
	}
	info, _ := s.GetDomainInfo(ctx, "company-b.com")
	if !info.CheckingSince.Equal(first) {
		t.Errorf("CheckingSince = %v, want %v", info.CheckingSince, first)
	}
}

func TestMarkChecking_MissingDomain(t *testing.T) {
	s, _ := newTestStore(t)

	if _, err := s.MarkChecking(context.Background(), "nobody.example", time.Now()); !errors.Is(err, ErrNoSuchDomain) {
		t.Fatalf("MarkChecking = %v, want ErrNoSuchDomain", err)
	}
}

func TestRecordDNSCheck_KeepsTheLastCheckWithTheDomain(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	hostPending(t, s)
	at := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	first := DNSCheck{At: at, States: map[string]dnsrecords.State{"MX company-b.com": dnsrecords.StateMissing, "TXT company-b.com": dnsrecords.StateFound}}
	second := DNSCheck{At: at.Add(time.Minute), States: map[string]dnsrecords.State{"MX company-b.com": dnsrecords.StateFound}}

	for _, check := range []DNSCheck{first, second} {
		if err := s.RecordDNSCheck(ctx, "company-b.com", check); err != nil {
			t.Fatalf("RecordDNSCheck: %v", err)
		}
		info, err := s.GetDomainInfo(ctx, "company-b.com")
		if err != nil || !reflect.DeepEqual(info.DNSCheck, check) {
			t.Errorf("DNSCheck = %+v, %v; want %+v", info.DNSCheck, err, check)
		}
		if info.Domain.Status != routing.DomainPendingDNS {
			t.Errorf("status = %s, want it unchanged", info.Domain.Status)
		}
	}
	listed, err := s.ListDomains(ctx)
	if err != nil || len(listed) == 0 || !reflect.DeepEqual(listed[len(listed)-1].DNSCheck, second) {
		t.Errorf("ListDomains = %+v, %v; want the check listed too", listed, err)
	}
}

func TestClaimDNSCheck_LetsOneCheckThroughPerCooldown(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	hostPending(t, s)
	at := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)

	for _, step := range []struct {
		after time.Duration
		want  bool
	}{{0, true}, {0, false}, {29 * time.Second, false}, {30 * time.Second, true}, {59 * time.Second, false}} {
		got, err := s.ClaimDNSCheck(ctx, "company-b.com", at.Add(step.after), 30*time.Second)
		if err != nil || got != step.want {
			t.Errorf("ClaimDNSCheck after %v = %t, %v; want %t", step.after, got, err, step.want)
		}
	}
	if got, err := s.ClaimDNSCheck(ctx, "nobody.example", at, 30*time.Second); err != nil || got {
		t.Errorf("ClaimDNSCheck of a domain that is not hosted = %t, %v; want nothing to check", got, err)
	}
	if info, err := s.GetDomainInfo(ctx, "nobody.example"); err != nil || info != nil {
		t.Errorf("GetDomainInfo = %+v, %v; want no domain made by the claim", info, err)
	}
}

func TestRecordDNSCheck_MissingDomain(t *testing.T) {
	s, _ := newTestStore(t)

	if err := s.RecordDNSCheck(context.Background(), "nobody.example", DNSCheck{At: time.Now()}); !errors.Is(err, ErrNoSuchDomain) {
		t.Fatalf("RecordDNSCheck = %v, want ErrNoSuchDomain", err)
	}
}

func TestSetOnboardingStatus_MovesAlongTheStateMachineAndIsAudited(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	hostPending(t, s)

	steps := []struct{ from, to routing.DomainStatus }{
		{routing.DomainPendingDNS, routing.DomainVerifying},
		{routing.DomainVerifying, routing.DomainFailed},
		{routing.DomainFailed, routing.DomainVerifying},
		{routing.DomainVerifying, routing.DomainActive},
	}
	for _, step := range steps {
		if err := s.SetOnboardingStatus(ctx, checkerActor, "company-b.com", step.from, step.to); err != nil {
			t.Fatalf("%s -> %s: %v", step.from, step.to, err)
		}
	}

	got, _ := s.GetDomain(ctx, "company-b.com")
	if got.Status != routing.DomainActive {
		t.Errorf("status = %s, want ACTIVE", got.Status)
	}
	entries := domainAudit(t, s, "company-b.com")
	if entries[0].Action != AuditDomainUpdate || entries[0].ActorID != "domain-checker" || !reflect.DeepEqual(entries[0].Detail, []string{"status=ACTIVE"}) {
		t.Errorf("latest audit = %+v, want domain.update status=ACTIVE by the checker", entries[0])
	}
}

func TestSetOnboardingStatus_CheckingAgainStartsTheClockAgain(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	hostPending(t, s)
	if _, err := s.MarkChecking(ctx, "company-b.com", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("MarkChecking: %v", err)
	}
	for _, step := range [][2]routing.DomainStatus{{routing.DomainPendingDNS, routing.DomainFailed}, {routing.DomainFailed, routing.DomainVerifying}} {
		if err := s.SetOnboardingStatus(ctx, checkerActor, "company-b.com", step[0], step[1]); err != nil {
			t.Fatalf("%v: %v", step, err)
		}
	}

	if info, _ := s.GetDomainInfo(ctx, "company-b.com"); !info.CheckingSince.IsZero() {
		t.Errorf("CheckingSince = %v, want it cleared to start again", info.CheckingSince)
	}
}

func TestSetOnboardingStatus_Refusals(t *testing.T) {
	cases := []struct {
		name     string
		from, to routing.DomainStatus
		want     error
	}{
		{"a move the state machine does not have", routing.DomainPendingDNS, routing.DomainSuspended, ErrInvalidChange},
		{"from a status no longer there", routing.DomainVerifying, routing.DomainActive, ErrDomainChanged},
		{"out of ACTIVE", routing.DomainActive, routing.DomainFailed, ErrInvalidChange},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			hostPending(t, s)

			err := s.SetOnboardingStatus(context.Background(), checkerActor, "company-b.com", tc.from, tc.to)

			if !errors.Is(err, tc.want) {
				t.Fatalf("SetOnboardingStatus = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestSetOnboardingStatus_ByAPersonNeedsASuperAdmin(t *testing.T) {
	s, _ := newTestStore(t)
	hostPending(t, s)
	admin := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive)

	err := s.SetOnboardingStatus(context.Background(), admin, "company-b.com", routing.DomainPendingDNS, routing.DomainVerifying)

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Fatalf("SetOnboardingStatus by a domain admin = %v, want ErrActorNotAllowed", err)
	}
}

func TestSetOnboardingStatus_OnlyTheCheckerActsWithoutASignIn(t *testing.T) {
	s, _ := newTestStore(t)
	hostPending(t, s)

	err := s.SetOnboardingStatus(context.Background(), Actor{UserID: "mailctl"}, "company-b.com", routing.DomainPendingDNS, routing.DomainVerifying)

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Fatalf("SetOnboardingStatus without a Sub = %v, want ErrActorNotAllowed", err)
	}
}
