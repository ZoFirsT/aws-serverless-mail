package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
)

func TestRecordHostCheck_KeepsTheLastCheckNextToTheDNSCheck(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	hostPending(t, s)
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	dns := DNSCheck{At: at, States: map[string]dnsrecords.State{"MX company-b.com": dnsrecords.StateFound}}
	if err := s.RecordDNSCheck(ctx, "company-b.com", dns); err != nil {
		t.Fatalf("RecordDNSCheck: %v", err)
	}

	for _, check := range []HostCheck{
		{At: at, Status: HostsRefused, States: map[string]dnsrecords.State{"CNAME mail.company-b.com": dnsrecords.StateFound}, RetryAt: at.Add(time.Hour)},
		{At: at, Status: HostsReady, States: map[string]dnsrecords.State{"CNAME mail.company-b.com": dnsrecords.StateMissing}, LeavingSince: at},
		{At: at.Add(time.Minute), Status: HostsReady, States: map[string]dnsrecords.State{"CNAME mail.company-b.com": dnsrecords.StateFound}},
	} {
		if err := s.RecordHostCheck(ctx, "company-b.com", check); err != nil {
			t.Fatalf("RecordHostCheck: %v", err)
		}
		info, err := s.GetDomainInfo(ctx, "company-b.com")
		if err != nil || !reflect.DeepEqual(info.Hosts, check) || !reflect.DeepEqual(info.DNSCheck, dns) {
			t.Errorf("GetDomainInfo = %+v, %v; want %+v", info, err, check)
		}
	}
}

func TestRecordHostCheck_MissingDomain(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.RecordHostCheck(context.Background(), "nobody.example", HostCheck{At: time.Now()}); !errors.Is(err, ErrNoSuchDomain) {
		t.Fatalf("RecordHostCheck = %v, want ErrNoSuchDomain", err)
	}
}
