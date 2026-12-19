package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
)

func setEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("USER_POOL_ID", "ap-southeast-1_pool")
	t.Setenv("CLIENT_ID", "web-client")
	t.Setenv("AWS_REGION", "ap-southeast-1")
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestNewServer_RequiresItsSettings(t *testing.T) {
	for _, name := range []string{"TABLE_NAME", "USER_POOL_ID", "CLIENT_ID"} {
		t.Run(name, func(t *testing.T) {
			setEnv(t)
			t.Setenv(name, "")

			if _, err := newServer(context.Background(), discardLog()); err == nil {
				t.Error("newServer() returned nil error")
			}
		})
	}
}

func TestNewServer_IsTheDomainManagementAPI(t *testing.T) {
	setEnv(t)

	s, err := newServer(context.Background(), discardLog())

	if err != nil {
		t.Fatalf("newServer() error: %v", err)
	}
	if s.Domains == nil || s.Identities == nil || s.Admin == nil || s.Users != nil || s.Logins != nil || s.Mailbox != nil || s.Blobs != nil {
		t.Errorf("server = %+v, want domains, identities and admin, and no user or mail access", s)
	}
	if s.Issuer != "https://cognito-idp.ap-southeast-1.amazonaws.com/ap-southeast-1_pool" || s.Region != "ap-southeast-1" {
		t.Errorf("issuer = %q, region = %q", s.Issuer, s.Region)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/folders", nil))
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/folders = %d", rec.Code)
	}
}

func TestNewServer_KnowsWhereTheDomainsWebNamesPoint(t *testing.T) {
	setEnv(t)
	for _, want := range []api.DomainHosts{{}, {Endpoint: "d111111abcdef8.cloudfront.net", WebHost: "webmail.example.net"}} {
		t.Setenv("HOSTS_ENDPOINT", want.Endpoint)
		t.Setenv("WEB_HOST", want.WebHost)

		if s, err := newServer(context.Background(), discardLog()); err != nil || s.Hosts != want {
			t.Errorf("Hosts = %+v, %v; want %+v", s.Hosts, err, want)
		}
	}
}
