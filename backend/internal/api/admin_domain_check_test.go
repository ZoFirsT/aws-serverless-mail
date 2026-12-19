package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeChecks stores a check in the admin fake, as the domain checker does.
type fakeChecks struct {
	admin   *fakeAdmin
	checked []string
	check   store.DNSCheck
	status  routing.DomainStatus
	err     error
}

func (f *fakeChecks) CheckNow(_ context.Context, info store.DomainInfo) error {
	f.checked = append(f.checked, info.Domain.Name)
	if f.err != nil {
		return f.err
	}
	info.DNSCheck = f.check
	if f.status != "" {
		info.Domain.Status = f.status
	}
	f.admin.domains[info.Domain.Name] = info
	return nil
}

func dnsOf(t *testing.T, data any) (records map[string]map[string]any, dns map[string]any) {
	t.Helper()
	body, _ := data.(map[string]any)
	dns, _ = body["dns"].(map[string]any)
	list, _ := dns["records"].([]any)
	records = map[string]map[string]any{}
	for _, r := range list {
		rec, _ := r.(map[string]any)
		records[rec["type"].(string)+" "+rec["name"].(string)] = rec
	}
	return records, dns
}

func TestCheckDomain_AnswersWithWhatWasFoundOfEachRecord(t *testing.T) {
	for _, sub := range []string{superAdminSub, domainAdminSub} {
		f := newFixture()
		withDNS(f, "example.com")
		f.checks.status = routing.DomainActive
		f.checks.check = store.DNSCheck{
			At: time.Date(2026, 12, 19, 9, 30, 0, 0, time.UTC),
			States: map[string]dnsrecords.State{
				"MX example.com": dnsrecords.StateDifferent, "TXT example.com": dnsrecords.StateFound,
			},
		}

		rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains/example.com/check", "", sub)

		if rec.Code != http.StatusOK || len(f.checks.checked) != 1 {
			t.Fatalf("status = %d, checked %v; want 200 after one check: %s", rec.Code, f.checks.checked, rec.Body)
		}
		records, dns := dnsOf(t, decode(t, rec)["data"])
		if records["MX example.com"]["state"] != "different" || records["TXT example.com"]["state"] != "found" {
			t.Errorf("records = %v, want the states of the check", records)
		}
		if _, ok := records["TXT _dmarc.example.com"]["state"]; ok {
			t.Error("a record not in the check has a state, want none")
		}
		if dns["checkedAt"] != "2026-12-19T09:30:00Z" {
			t.Errorf("checkedAt = %v, want the time of the check", dns["checkedAt"])
		}
	}
}

func TestCheckDomain_Refusals(t *testing.T) {
	cases := []struct {
		name, domain, sub string
		err               error
		wantCode          int
		wantErr           string
		wantChecked       int
	}{
		{"a user", "example.com", userSub, nil, http.StatusForbidden, "forbidden", 0},
		{"another domain's admin", "example.org", domainAdminSub, nil, http.StatusNotFound, "not_found", 0},
		{"a domain not hosted", "nobody.example", superAdminSub, nil, http.StatusNotFound, "not_found", 0},
		{"a check that failed", "example.com", superAdminSub, errors.New("dns down"), http.StatusBadGateway, "check_failed", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.checks.err = tc.err

			rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains/"+tc.domain+"/check", "", tc.sub)

			if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantErr || len(f.checks.checked) != tc.wantChecked {
				t.Errorf("status = %d %q, checked %v; want %d %q", rec.Code, errorCode(t, rec), f.checks.checked, tc.wantCode, tc.wantErr)
			}
		})
	}
}

// A domain someone else changed during the check is shown as it now is.
func TestCheckDomain_ADomainChangedMeanwhileIsShownAsItIs(t *testing.T) {
	f := newFixture()
	withDNS(f, "example.com")
	f.checks.err = store.ErrDomainChanged

	rec := f.sendDomain(t, http.MethodPost, "/api/admin/domains/example.com/check", "", superAdminSub)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
}

// Importing the zone file must not move the domain's mail here before the
// platform takes it: until the domain is active the file has no MX for it.
func TestDomain_TheZoneFileHasTheMXRecordOnlyOnceTheDomainTakesMail(t *testing.T) {
	const inbound = "inbound-smtp.ap-southeast-1.amazonaws.com"
	for status, want := range map[routing.DomainStatus]bool{
		routing.DomainPendingDNS: false, routing.DomainVerifying: false, routing.DomainFailed: false,
		routing.DomainSuspended: false, routing.DomainActive: true,
	} {
		f := newFixture()
		withDNS(f, "example.com")
		info := f.admin.domains["example.com"]
		info.Domain.Status = status
		f.admin.domains["example.com"] = info

		rec := f.get(t, "/api/admin/domains/example.com", superAdminSub)

		records, dns := dnsOf(t, decode(t, rec)["data"])
		if bind, _ := dns["bind"].(string); strings.Contains(bind, inbound) != want || !strings.Contains(bind, "_dmarc.example.com") {
			t.Errorf("%s: zone file = %q, want the MX record in it: %t", status, bind, want)
		}
		if records["MX example.com"]["value"] != inbound {
			t.Errorf("%s: records = %v, want the MX record listed", status, records)
		}
	}
}
