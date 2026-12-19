package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/domainhosts"
)

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// settings are the variables the stack sets.
func settings(t *testing.T) []string {
	t.Helper()
	names := []string{"TABLE_NAME", "HOSTS_ENDPOINT", "WEB_HOST", "DISTRIBUTION_ID", "CONNECTION_GROUP_ID", "TENANT_TAG_KEY", "TENANT_TAG_VALUE"}
	for _, name := range names {
		t.Setenv(name, "value-of-"+name)
	}
	t.Setenv("AWS_REGION", "ap-southeast-1")
	return names
}

func TestNewChecker(t *testing.T) {
	settings(t)

	c, err := newChecker(context.Background(), discardLog())
	if err != nil {
		t.Fatalf("newChecker: %v", err)
	}
	if c.Domains == nil || c.DNS == nil || c.Now == nil || c.Region != "ap-southeast-1" ||
		c.Endpoint != "value-of-HOSTS_ENDPOINT" || c.WebHost != "value-of-WEB_HOST" || c.Limit != domainhosts.FreeTenants {
		t.Errorf("newChecker = %+v", c)
	}
	tenants, ok := c.Tenants.(domainhosts.CloudFront)
	if !ok || tenants.DistributionID != "value-of-DISTRIBUTION_ID" || tenants.ConnectionGroupID != "value-of-CONNECTION_GROUP_ID" ||
		tenants.TagKey != "value-of-TENANT_TAG_KEY" || tenants.TagValue != "value-of-TENANT_TAG_VALUE" {
		t.Errorf("tenants = %+v", c.Tenants)
	}
}

func TestNewChecker_RequiresEverySetting(t *testing.T) {
	for _, name := range settings(t) {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "")
			if _, err := newChecker(context.Background(), discardLog()); err == nil {
				t.Error("newChecker() returned nil error")
			}
		})
	}
}
