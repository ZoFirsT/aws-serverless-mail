package domainhosts

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
)

// CloudFrontAPI is the part of the CloudFront client that CloudFront uses.
type CloudFrontAPI interface {
	cloudfront.ListDistributionTenantsAPIClient
	CreateDistributionTenant(ctx context.Context, in *cloudfront.CreateDistributionTenantInput, opts ...func(*cloudfront.Options)) (*cloudfront.CreateDistributionTenantOutput, error)
	GetDistributionTenant(ctx context.Context, in *cloudfront.GetDistributionTenantInput, opts ...func(*cloudfront.Options)) (*cloudfront.GetDistributionTenantOutput, error)
	GetManagedCertificateDetails(ctx context.Context, in *cloudfront.GetManagedCertificateDetailsInput, opts ...func(*cloudfront.Options)) (*cloudfront.GetManagedCertificateDetailsOutput, error)
	UpdateDistributionTenant(ctx context.Context, in *cloudfront.UpdateDistributionTenantInput, opts ...func(*cloudfront.Options)) (*cloudfront.UpdateDistributionTenantOutput, error)
	DeleteDistributionTenant(ctx context.Context, in *cloudfront.DeleteDistributionTenantInput, opts ...func(*cloudfront.Options)) (*cloudfront.DeleteDistributionTenantOutput, error)
}

// statusInProgress is a tenant whose last change has not reached every edge yet.
const statusInProgress = "InProgress"

// CloudFront keeps the tenants of one multi-tenant distribution.
type CloudFront struct {
	API CloudFrontAPI
	// DistributionID is the distribution that says what the names answer,
	// ConnectionGroupID the group whose endpoint they point to.
	DistributionID, ConnectionGroupID string
	// TagKey and TagValue mark the tenants; the function's role may change
	// only tenants that carry them (infra/lib/domain-hosts-stack.ts).
	TagKey, TagValue string
}

// List implements Tenants.
func (c CloudFront) List(ctx context.Context) ([]Tenant, error) {
	var tenants []Tenant
	pages := cloudfront.NewListDistributionTenantsPaginator(c.API, &cloudfront.ListDistributionTenantsInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("list distribution tenants: %w", err)
		}
		for _, t := range page.DistributionTenantList {
			name := aws.ToString(t.Name)
			tenants = append(tenants, Tenant{
				ID: aws.ToString(t.Id), Name: name,
				Ours:  aws.ToString(t.DistributionId) == c.DistributionID && strings.HasPrefix(name, tenantPrefix),
				Hosts: hostsOf(t.Domains), CertificateARN: certificateOf(t.Customizations),
				SharedCertificate: sharedCertificate(t.Domains), Enabled: aws.ToBool(t.Enabled),
			})
		}
	}
	return tenants, nil
}

// Create implements Tenants.
func (c CloudFront) Create(ctx context.Context, name string, hosts []string) error {
	_, err := c.API.CreateDistributionTenant(ctx, &cloudfront.CreateDistributionTenantInput{
		DistributionId: aws.String(c.DistributionID), ConnectionGroupId: aws.String(c.ConnectionGroupID),
		Name: aws.String(name), Enabled: aws.Bool(true), Domains: domainItems(hosts),
		ManagedCertificateRequest: certificateRequest(hosts),
		// A name that another distribution serves is not taken from it.
		OnDomainTakeover: types.OnDomainTakeoverReject,
		Tags:             &types.Tags{Items: []types.Tag{{Key: aws.String(c.TagKey), Value: aws.String(c.TagValue)}}},
	})
	if err != nil {
		return refusal(fmt.Errorf("create a distribution tenant: %w", err))
	}
	return nil
}

// Certificate implements Tenants.
func (c CloudFront) Certificate(ctx context.Context, id string) (Certificate, error) {
	out, err := c.API.GetManagedCertificateDetails(ctx, &cloudfront.GetManagedCertificateDetailsInput{Identifier: aws.String(id)})
	var none *types.EntityNotFound
	if errors.As(err, &none) {
		return Certificate{}, nil
	}
	if err != nil {
		return Certificate{}, fmt.Errorf("get a certificate's status: %w", err)
	}
	if out.ManagedCertificateDetails == nil {
		return Certificate{}, nil
	}
	cert := Certificate{ARN: aws.ToString(out.ManagedCertificateDetails.CertificateArn)}
	switch out.ManagedCertificateDetails.CertificateStatus {
	case types.ManagedCertificateStatusPendingValidation:
		cert.Status = CertificatePending
	case types.ManagedCertificateStatusIssued:
		cert.Status = CertificateIssued
	default:
		cert.Status = CertificateRefused
	}
	return cert, nil
}

// Attach implements Tenants.
func (c CloudFront) Attach(ctx context.Context, id, certificateARN string) error {
	return c.update(ctx, id, func(in *cloudfront.UpdateDistributionTenantInput) {
		customizations := types.Customizations{}
		if in.Customizations != nil {
			customizations = *in.Customizations
		}
		customizations.Certificate = &types.Certificate{Arn: aws.String(certificateARN)}
		in.Customizations = &customizations
	})
}

// Enable implements Tenants.
func (c CloudFront) Enable(ctx context.Context, id string) error {
	return c.update(ctx, id, func(in *cloudfront.UpdateDistributionTenantInput) { in.Enabled = aws.Bool(true) })
}

// Request implements Tenants.
func (c CloudFront) Request(ctx context.Context, id string, hosts []string) error {
	return refusal(c.update(ctx, id, func(in *cloudfront.UpdateDistributionTenantInput) {
		in.Domains = domainItems(hosts)
		in.ManagedCertificateRequest = certificateRequest(hosts)
		in.OnDomainTakeover = types.OnDomainTakeoverReject
	}))
}

// Remove implements Tenants.
func (c CloudFront) Remove(ctx context.Context, t Tenant) error {
	if t.Enabled {
		return c.update(ctx, t.ID, func(in *cloudfront.UpdateDistributionTenantInput) { in.Enabled = aws.Bool(false) })
	}
	current, err := c.API.GetDistributionTenant(ctx, &cloudfront.GetDistributionTenantInput{Identifier: aws.String(t.ID)})
	var gone *types.EntityNotFound
	if errors.As(err, &gone) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get a distribution tenant: %w", err)
	}
	if t := current.DistributionTenant; t != nil && aws.ToString(t.Status) == statusInProgress {
		return nil // the next round deletes it
	}
	_, err = c.API.DeleteDistributionTenant(ctx, &cloudfront.DeleteDistributionTenantInput{Id: aws.String(t.ID), IfMatch: current.ETag})
	if err != nil {
		return fmt.Errorf("delete a distribution tenant: %w", err)
	}
	return nil
}

// update changes a tenant as it is now. An update replaces every setting, so
// it starts from the ones in place; reading a certificate's status changes the
// version too, which is why it is read here and not taken from a list.
func (c CloudFront) update(ctx context.Context, id string, change func(*cloudfront.UpdateDistributionTenantInput)) error {
	current, err := c.API.GetDistributionTenant(ctx, &cloudfront.GetDistributionTenantInput{Identifier: aws.String(id)})
	if err != nil {
		return fmt.Errorf("get a distribution tenant: %w", err)
	}
	t := current.DistributionTenant
	in := &cloudfront.UpdateDistributionTenantInput{
		Id: aws.String(id), IfMatch: current.ETag, DistributionId: t.DistributionId, ConnectionGroupId: t.ConnectionGroupId,
		Enabled: t.Enabled, Domains: domainItems(hostsOf(t.Domains)), Customizations: t.Customizations, Parameters: t.Parameters,
	}
	change(in)
	if _, err = c.API.UpdateDistributionTenant(ctx, in); err != nil {
		return fmt.Errorf("update a distribution tenant: %w", err)
	}
	return nil
}

// refusal tells what CloudFront says about the names asked for from its failures.
func refusal(err error) error {
	var (
		taken       *types.CNAMEAlreadyExists
		argument    *types.InvalidArgument
		association *types.InvalidAssociation
	)
	switch {
	case errors.As(err, &taken):
		return fmt.Errorf("%w: %w", ErrTaken, err)
	case errors.As(err, &argument), errors.As(err, &association):
		return fmt.Errorf("%w: %w", ErrNotSeen, err)
	default:
		return err
	}
}

// certificateRequest asks for one certificate for all of hosts, which
// CloudFront validates and renews by itself while they point to it.
func certificateRequest(hosts []string) *types.ManagedCertificateRequest {
	return &types.ManagedCertificateRequest{PrimaryDomainName: aws.String(hosts[0]), ValidationTokenHost: types.ValidationTokenHostCloudFront}
}

func domainItems(hosts []string) []types.DomainItem {
	items := make([]types.DomainItem, len(hosts))
	for i, host := range hosts {
		items[i] = types.DomainItem{Domain: aws.String(host)}
	}
	return items
}

func hostsOf(domains []types.DomainResult) []string {
	var hosts []string
	for _, d := range domains {
		hosts = append(hosts, aws.ToString(d.Domain))
	}
	return hosts
}

// sharedCertificate says whether CloudFront serves every one of domains with
// the certificate of the distribution, as it does for those of the webmail's
// own domain when that certificate is a wildcard. CloudFront works it out when
// a tenant is created or changed.
func sharedCertificate(domains []types.DomainResult) bool {
	if len(domains) == 0 {
		return false
	}
	for _, d := range domains {
		if d.StatusReasonCode != types.StatusReasonCodeHttpsDistributionCertificate {
			return false
		}
	}
	return true
}

func certificateOf(c *types.Customizations) string {
	if c == nil || c.Certificate == nil {
		return ""
	}
	return aws.ToString(c.Certificate.Arn)
}
