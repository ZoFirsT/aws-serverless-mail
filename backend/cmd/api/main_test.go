package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
)

func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func setEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("BUCKET_NAME", "mail-bucket")
	t.Setenv("USER_POOL_ID", "ap-southeast-1_pool")
	t.Setenv("CLIENT_ID", "web-client")
	t.Setenv("AWS_REGION", "ap-southeast-1")
}

func TestNewServer_RequiresItsSettings(t *testing.T) {
	for _, name := range []string{"TABLE_NAME", "BUCKET_NAME", "USER_POOL_ID", "CLIENT_ID"} {
		t.Run(name, func(t *testing.T) {
			setEnv(t)
			t.Setenv(name, "")

			if _, err := newServer(context.Background(), discardLog()); err == nil {
				t.Error("newServer() returned nil error")
			}
		})
	}
}

func TestNewServer_WiresEveryDependency(t *testing.T) {
	setEnv(t)

	s, err := newServer(context.Background(), discardLog())

	if err != nil {
		t.Fatalf("newServer() error: %v", err)
	}
	if s.ClientID != "web-client" || s.Issuer != "https://cognito-idp.ap-southeast-1.amazonaws.com/ap-southeast-1_pool" {
		t.Errorf("client %q issuer %q, want the web client and the pool's issuer", s.ClientID, s.Issuer)
	}
	if s.Principals == nil || s.Mailbox == nil || s.Log == nil || s.Users != nil || s.Logins != nil || s.Domains != nil || s.Identities != nil {
		t.Errorf("server not fully wired: %+v", s)
	}
	blobs, ok := s.Blobs.(api.S3Blobs)
	if !ok || blobs.Bucket != "mail-bucket" || blobs.Client == nil || blobs.Presigner == nil || blobs.MaxBodyBytes != maxBodyBytes {
		t.Errorf("blobs = %+v, want S3 blobs for mail-bucket", s.Blobs)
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
