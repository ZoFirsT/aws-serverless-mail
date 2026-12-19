package api

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// hostsOf returns what an answer says of a domain's own web names; nil if nothing.
func hostsOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	data := body["data"].(map[string]any)
	if _, ok := data["hosts"]; !ok {
		t.Fatalf("data = %v, want hosts", data)
	}
	hosts, _ := data["hosts"].(map[string]any)
	return hosts
}

func TestDomain_ShowsItsOwnWebNamesAndHowFarTheyAre(t *testing.T) {
	f := newFixture()
	info := f.admin.domains["example.com"]
	info.Hosts = store.HostCheck{
		At: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC), Status: store.HostsRefused, RetryAt: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
		States: map[string]dnsrecords.State{"CNAME mail.example.com": dnsrecords.StateFound, "MX example.com": dnsrecords.StateFound},
	}
	f.admin.domains["example.com"] = info

	for _, sub := range []string{superAdminSub, domainAdminSub} {
		hosts := hostsOf(t, decode(t, f.get(t, "/api/admin/domains/example.com", sub)))

		if hosts["status"] != "refused" || hosts["mailHere"] != true || hosts["checkedAt"] != "2026-12-20T09:00:00Z" || hosts["retryAt"] != "2026-12-21T09:00:00Z" {
			t.Errorf("hosts = %v", hosts)
		}
		records := hosts["records"].([]any)
		first := records[0].(map[string]any)
		if len(records) != 4 || first["name"] != "mail.example.com" || first["value"] != testHostsEndpoint || first["purpose"] != "webmail" || first["state"] != "found" {
			t.Errorf("records = %v", records)
		}
		if _, ok := records[1].(map[string]any)["state"]; ok {
			t.Errorf("records = %v, want no state for a record not checked", records)
		}
	}
}

func TestDomain_WebNamesNotCheckedYetAreWaitedFor(t *testing.T) {
	f := newFixture()

	hosts := hostsOf(t, decode(t, f.get(t, "/api/admin/domains/example.com", superAdminSub)))

	if _, ok := hosts["checkedAt"]; ok || hosts["status"] != "waiting" || hosts["mailHere"] != false {
		t.Errorf("hosts = %v", hosts)
	}
}

func TestDomain_OffersNoWebNames(t *testing.T) {
	f := newFixture()
	for _, status := range []routing.DomainStatus{routing.DomainPendingDNS, routing.DomainVerifying, routing.DomainFailed, routing.DomainSuspended} {
		info := f.admin.domains["example.com"]
		info.Domain.Status = status
		f.admin.domains["example.com"] = info
		if hosts := hostsOf(t, decode(t, f.get(t, "/api/admin/domains/example.com", superAdminSub))); hosts != nil {
			t.Errorf("%s: hosts = %v, want none", status, hosts)
		}
	}

	s := Server{Region: "ap-southeast-1"}
	if view, err := s.hostsFor(store.DomainInfo{Domain: routing.Domain{Name: "example.com", Status: routing.DomainActive}}); view != nil || err != nil {
		t.Errorf("without an endpoint: %v, %v", view, err)
	}
}

// They are optional: an endpoint that cannot be right must not hide the records that bring the mail.
func TestDomain_WebNamesThatCannotBeMadeAreLeftOut(t *testing.T) {
	f := newFixture()
	f.handler = Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Mailbox: f.mailbox, Blobs: f.blobs, Admin: f.admin, SendAs: f.admin,
		Region: "ap-southeast-1", Hosts: DomainHosts{Endpoint: "https://not-a-name"}, ClientID: testClientID, Issuer: testIssuer,
		Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()

	body := decode(t, f.get(t, "/api/admin/domains/example.com", superAdminSub))

	if hostsOf(t, body) != nil || body["data"].(map[string]any)["dns"] == nil {
		t.Errorf("body = %v, want the DNS records without web names", body)
	}
	if !strings.Contains(f.logs.String(), "web names cannot be built") || strings.Contains(f.logs.String(), "example.com") {
		t.Errorf("log = %s", f.logs)
	}
}
