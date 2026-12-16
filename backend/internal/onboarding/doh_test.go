package onboarding

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
)

func dohServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/dns-json" {
			t.Errorf("Accept = %q, want application/dns-json", r.Header.Get("Accept"))
		}
		if r.URL.Query().Get("name") != "example.net" || r.URL.Query().Get("type") != "TXT" {
			t.Errorf("query = %v, want name=example.net type=TXT", r.URL.Query())
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestDoH_JoinsTheStringsOfEachTXTRecord(t *testing.T) {
	body := `{"Status":0,"Answer":[
		{"name":"example.net","type":16,"data":"\"v=spf1 include:amazonses.com\" \" ~all\""},
		{"name":"example.net","type":5,"data":"other.example."},
		{"name":"example.net","type":16,"data":"\"google-site-verification=x\""}]}`
	doh := DoH{URL: dohServer(t, http.StatusOK, body).URL, Client: http.DefaultClient}

	got, err := doh.Lookup(context.Background(), "example.net", dnsrecords.TypeTXT)

	want := []string{"v=spf1 include:amazonses.com ~all", "google-site-verification=x"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Lookup = %q, %v; want %q", got, err, want)
	}
}

func TestDoH_NoSuchNameIsNoRecords(t *testing.T) {
	doh := DoH{URL: dohServer(t, http.StatusOK, `{"Status":3}`).URL, Client: http.DefaultClient}

	got, err := doh.Lookup(context.Background(), "example.net", dnsrecords.TypeTXT)

	if err != nil || len(got) != 0 {
		t.Fatalf("Lookup = %q, %v; want no records", got, err)
	}
}

func TestDoH_Failures(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
	}{
		"server failure": {http.StatusOK, `{"Status":2}`},
		"an HTTP error":  {http.StatusServiceUnavailable, `busy`},
		"not JSON":       {http.StatusOK, `<html>`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			doh := DoH{URL: dohServer(t, tc.status, tc.body).URL, Client: http.DefaultClient}

			if _, err := doh.Lookup(context.Background(), "example.net", dnsrecords.TypeTXT); err == nil {
				t.Fatal("Lookup = nil error, want a failure")
			}
		})
	}
}

func TestMXHosts(t *testing.T) {
	got := mxHosts([]string{"10 Inbound-SMTP.ap-southeast-1.amazonaws.com.", "bad", "20 backup.example."})

	want := []string{"inbound-smtp.ap-southeast-1.amazonaws.com", "backup.example"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mxHosts = %q, want %q", got, want)
	}
}

func TestTXTValue(t *testing.T) {
	cases := map[string]string{
		`"v=spf1 -all"`:    "v=spf1 -all",
		`"a" "b"`:          "ab",
		`"say \"hi\""`:     `say "hi"`,
		`v=DMARC1; p=none`: "v=DMARC1; p=none",
	}
	for data, want := range cases {
		if got := txtValue(data); got != want {
			t.Errorf("txtValue(%s) = %q, want %q", data, got, want)
		}
	}
}
