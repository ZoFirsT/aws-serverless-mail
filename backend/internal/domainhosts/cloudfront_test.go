package domainhosts

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
)

// fakeAPI answers with what a test sets, and keeps the last inputs.
type fakeAPI struct {
	pages    []*cloudfront.ListDistributionTenantsOutput
	tenant   *types.DistributionTenant
	cert     *types.ManagedCertificateDetails
	certErr  error
	err      error // of every change
	created  *cloudfront.CreateDistributionTenantInput
	updated  *cloudfront.UpdateDistributionTenantInput
	deleted  *cloudfront.DeleteDistributionTenantInput
	listings int
}

func (f *fakeAPI) ListDistributionTenants(_ context.Context, in *cloudfront.ListDistributionTenantsInput, _ ...func(*cloudfront.Options)) (*cloudfront.ListDistributionTenantsOutput, error) {
	if f.listings > 0 && in.Marker == nil {
		return nil, errors.New("the second page was asked for without its marker")
	}
	f.listings++
	return f.pages[f.listings-1], f.err
}

func (f *fakeAPI) CreateDistributionTenant(_ context.Context, in *cloudfront.CreateDistributionTenantInput, _ ...func(*cloudfront.Options)) (*cloudfront.CreateDistributionTenantOutput, error) {
	f.created = in
	return &cloudfront.CreateDistributionTenantOutput{}, f.err
}

func (f *fakeAPI) GetDistributionTenant(context.Context, *cloudfront.GetDistributionTenantInput, ...func(*cloudfront.Options)) (*cloudfront.GetDistributionTenantOutput, error) {
	if f.tenant == nil {
		return nil, &types.EntityNotFound{}
	}
	return &cloudfront.GetDistributionTenantOutput{DistributionTenant: f.tenant, ETag: aws.String("fresh")}, nil
}

func (f *fakeAPI) GetManagedCertificateDetails(context.Context, *cloudfront.GetManagedCertificateDetailsInput, ...func(*cloudfront.Options)) (*cloudfront.GetManagedCertificateDetailsOutput, error) {
	return &cloudfront.GetManagedCertificateDetailsOutput{ManagedCertificateDetails: f.cert}, f.certErr
}

func (f *fakeAPI) UpdateDistributionTenant(_ context.Context, in *cloudfront.UpdateDistributionTenantInput, _ ...func(*cloudfront.Options)) (*cloudfront.UpdateDistributionTenantOutput, error) {
	f.updated = in
	return &cloudfront.UpdateDistributionTenantOutput{}, f.err
}

func (f *fakeAPI) DeleteDistributionTenant(_ context.Context, in *cloudfront.DeleteDistributionTenantInput, _ ...func(*cloudfront.Options)) (*cloudfront.DeleteDistributionTenantOutput, error) {
	f.deleted = in
	return &cloudfront.DeleteDistributionTenantOutput{}, f.err
}

func served() *types.DistributionTenant {
	return &types.DistributionTenant{
		Id: aws.String("dt_1"), DistributionId: aws.String("E1"), ConnectionGroupId: aws.String("cg_1"), Enabled: aws.Bool(true),
		Domains:        []types.DomainResult{{Domain: aws.String(webmail)}},
		Customizations: &types.Customizations{Certificate: &types.Certificate{Arn: aws.String("arn:1")}},
	}
}

func cloudFront(api *fakeAPI) CloudFront {
	return CloudFront{API: api, DistributionID: "E1", ConnectionGroupID: "cg_1", TagKey: "project", TagValue: "mail"}
}

func TestList_ReadsEveryPageAndKnowsItsOwnTenants(t *testing.T) {
	api := &fakeAPI{pages: []*cloudfront.ListDistributionTenantsOutput{
		{NextMarker: aws.String("2"), DistributionTenantList: []types.DistributionTenantSummary{{
			Id: aws.String("dt_1"), Name: aws.String("aws-serverless-mail-a"), DistributionId: aws.String("E1"), Enabled: aws.Bool(true),
			Domains:        []types.DomainResult{{Domain: aws.String(webmail)}, {Domain: aws.String(mtaSTS)}},
			Customizations: &types.Customizations{Certificate: &types.Certificate{Arn: aws.String("arn:1")}},
		}}},
		{DistributionTenantList: []types.DistributionTenantSummary{
			{Id: aws.String("dt_2"), Name: aws.String("aws-serverless-mail-b"), DistributionId: aws.String("E2")},
			// Added by hand: not one to remove.
			{Id: aws.String("dt_3"), Name: aws.String("by-hand"), DistributionId: aws.String("E1")},
		}},
	}}

	got, err := cloudFront(api).List(context.Background())

	want := []Tenant{
		{ID: "dt_1", Name: "aws-serverless-mail-a", Ours: true, Hosts: []string{webmail, mtaSTS}, CertificateARN: "arn:1", Enabled: true},
		{ID: "dt_2", Name: "aws-serverless-mail-b"},
		{ID: "dt_3", Name: "by-hand"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("List = %+v, %v; want %+v", got, err, want)
	}
}

func TestList_KnowsNamesThatTheDistributionsCertificateCovers(t *testing.T) {
	const shared, own, none = types.StatusReasonCodeHttpsDistributionCertificate, types.StatusReasonCodeHttpsTenantCertificate, types.StatusReasonCodeHttpOnlyNoCoveringCertificate
	for name, tt := range map[string]struct {
		reasons []types.StatusReasonCode
		want    bool
	}{
		"all of them":        {[]types.StatusReasonCode{shared, shared}, true},
		"one of them":        {[]types.StatusReasonCode{shared, none}, false},
		"their own":          {[]types.StatusReasonCode{own, own}, false},
		"not said":           {[]types.StatusReasonCode{"", ""}, false},
		"a tenant with none": {nil, false},
	} {
		var domains []types.DomainResult
		for _, reason := range tt.reasons {
			domains = append(domains, types.DomainResult{Domain: aws.String(webmail), StatusReasonCode: reason})
		}
		api := &fakeAPI{pages: []*cloudfront.ListDistributionTenantsOutput{{
			DistributionTenantList: []types.DistributionTenantSummary{{Id: aws.String("dt_1"), Domains: domains}},
		}}}

		got, err := cloudFront(api).List(context.Background())

		if err != nil || len(got) != 1 || got[0].SharedCertificate != tt.want {
			t.Errorf("%s: List = %+v, %v; want shared %v", name, got, err, tt.want)
		}
	}
}

func TestCreate_AsksForTheCertificateOfTheNames(t *testing.T) {
	api := &fakeAPI{}

	if err := cloudFront(api).Create(context.Background(), "tenant", []string{webmail, mtaSTS}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	want := &cloudfront.CreateDistributionTenantInput{
		DistributionId: aws.String("E1"), ConnectionGroupId: aws.String("cg_1"), Name: aws.String("tenant"), Enabled: aws.Bool(true),
		Domains: []types.DomainItem{{Domain: aws.String(webmail)}, {Domain: aws.String(mtaSTS)}},
		ManagedCertificateRequest: &types.ManagedCertificateRequest{
			PrimaryDomainName: aws.String(webmail), ValidationTokenHost: types.ValidationTokenHostCloudFront,
		},
		OnDomainTakeover: types.OnDomainTakeoverReject,
		Tags:             &types.Tags{Items: []types.Tag{{Key: aws.String("project"), Value: aws.String("mail")}}},
	}
	if !reflect.DeepEqual(api.created, want) {
		t.Errorf("created %+v, want %+v", api.created, want)
	}
}

func TestCertificate(t *testing.T) {
	ctx := context.Background()
	for status, want := range map[types.ManagedCertificateStatus]CertificateStatus{
		types.ManagedCertificateStatusPendingValidation: CertificatePending, types.ManagedCertificateStatusIssued: CertificateIssued,
		types.ManagedCertificateStatusValidationTimedOut: CertificateRefused, types.ManagedCertificateStatusFailed: CertificateRefused,
		types.ManagedCertificateStatusExpired: CertificateRefused, types.ManagedCertificateStatusRevoked: CertificateRefused,
	} {
		api := &fakeAPI{cert: &types.ManagedCertificateDetails{CertificateArn: aws.String("arn:1"), CertificateStatus: status}}
		if got, err := cloudFront(api).Certificate(ctx, "dt_1"); err != nil || got != (Certificate{ARN: "arn:1", Status: want}) {
			t.Errorf("%s = %+v, %v", status, got, err)
		}
	}
	for name, api := range map[string]*fakeAPI{"no such request": {certErr: &types.EntityNotFound{}}, "an empty answer": {}} {
		if got, err := cloudFront(api).Certificate(ctx, "dt_1"); err != nil || got != (Certificate{}) {
			t.Errorf("%s = %+v, %v; want a refused one", name, got, err)
		}
	}
	if _, err := cloudFront(&fakeAPI{certErr: errors.New("down")}).Certificate(ctx, "dt_1"); err == nil {
		t.Error("a failure was taken for an answer")
	}
}

// An update replaces all of a tenant's settings, so each names what must stay.
func TestAttach_KeepsTheNames(t *testing.T) {
	api := &fakeAPI{tenant: served()}
	api.tenant.Customizations.WebAcl = &types.WebAclCustomization{Action: types.CustomizationActionTypeDisable}

	if err := cloudFront(api).Attach(context.Background(), "dt_1", "arn:2"); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	want := &cloudfront.UpdateDistributionTenantInput{
		Id: aws.String("dt_1"), IfMatch: aws.String("fresh"), DistributionId: aws.String("E1"), ConnectionGroupId: aws.String("cg_1"), Enabled: aws.Bool(true),
		Domains: []types.DomainItem{{Domain: aws.String(webmail)}},
		Customizations: &types.Customizations{
			Certificate: &types.Certificate{Arn: aws.String("arn:2")}, WebAcl: &types.WebAclCustomization{Action: types.CustomizationActionTypeDisable},
		},
	}
	if !reflect.DeepEqual(api.updated, want) {
		t.Errorf("updated %+v, want %+v", api.updated, want)
	}
}

func TestRequest_KeepsTheCertificateItServes(t *testing.T) {
	api := &fakeAPI{tenant: served()}

	if err := cloudFront(api).Request(context.Background(), "dt_1", []string{mtaSTS}); err != nil {
		t.Fatalf("Request: %v", err)
	}

	in := api.updated
	if aws.ToString(in.Customizations.Certificate.Arn) != "arn:1" || aws.ToString(in.ManagedCertificateRequest.PrimaryDomainName) != mtaSTS ||
		len(in.Domains) != 1 || aws.ToString(in.Domains[0].Domain) != mtaSTS || in.OnDomainTakeover != types.OnDomainTakeoverReject {
		t.Errorf("updated %+v", in)
	}
}

func TestEnable_KeepsTheRest(t *testing.T) {
	api := &fakeAPI{tenant: served()}
	api.tenant.Enabled = aws.Bool(false)

	if err := cloudFront(api).Enable(context.Background(), "dt_1"); err != nil {
		t.Fatalf("Enable: %v", err)
	}

	if in := api.updated; !aws.ToBool(in.Enabled) || len(in.Domains) != 1 || aws.ToString(in.Customizations.Certificate.Arn) != "arn:1" || in.ManagedCertificateRequest != nil {
		t.Errorf("updated %+v", in)
	}
}

func TestRemove_DisablesThenDeletes(t *testing.T) {
	ctx := context.Background()
	api := &fakeAPI{tenant: served()}
	if err := cloudFront(api).Remove(ctx, Tenant{ID: "dt_1", Enabled: true}); err != nil || api.deleted != nil || aws.ToBool(api.updated.Enabled) {
		t.Errorf("Remove = %v, updated %+v, deleted %+v", err, api.updated, api.deleted)
	}

	api = &fakeAPI{tenant: served()}
	if err := cloudFront(api).Remove(ctx, Tenant{ID: "dt_1"}); err != nil || api.updated != nil || aws.ToString(api.deleted.IfMatch) != "fresh" {
		t.Errorf("Remove = %v, updated %+v, deleted %+v", err, api.updated, api.deleted)
	}

	// CloudFront is still taking it down everywhere: the next round deletes it.
	api = &fakeAPI{tenant: served()}
	api.tenant.Status = aws.String("InProgress")
	if err := cloudFront(api).Remove(ctx, Tenant{ID: "dt_1"}); err != nil || api.deleted != nil {
		t.Errorf("Remove = %v, deleted %+v", err, api.deleted)
	}

	if err := cloudFront(&fakeAPI{}).Remove(ctx, Tenant{ID: "dt_1"}); err != nil {
		t.Errorf("a tenant gone already: %v", err)
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	down := errors.New("down")
	for err, want := range map[error]error{
		&types.CNAMEAlreadyExists{}: ErrTaken, &types.InvalidArgument{}: ErrNotSeen, &types.InvalidAssociation{}: ErrNotSeen, down: down,
	} {
		api := &fakeAPI{tenant: served(), err: err}
		for call, got := range map[string]error{
			"Create":  cloudFront(api).Create(ctx, "tenant", []string{webmail}),
			"Request": cloudFront(api).Request(ctx, "dt_1", []string{webmail}),
		} {
			if !errors.Is(got, want) || !errors.Is(got, err) {
				t.Errorf("%s with %T = %v, want %v", call, err, got, want)
			}
		}
	}

	api := &fakeAPI{tenant: served(), err: down, pages: []*cloudfront.ListDistributionTenantsOutput{nil}}
	if _, err := cloudFront(api).List(ctx); !errors.Is(err, down) {
		t.Errorf("List = %v", err)
	}
	if err := cloudFront(api).Attach(ctx, "dt_1", "arn:2"); !errors.Is(err, down) {
		t.Errorf("Attach = %v", err)
	}
	for _, enabled := range []bool{true, false} {
		if err := cloudFront(api).Remove(ctx, Tenant{ID: "dt_1", Enabled: enabled}); !errors.Is(err, down) {
			t.Errorf("Remove = %v", err)
		}
	}
	// Only a request for names can be refused over the names.
	api = &fakeAPI{tenant: served(), err: &types.InvalidArgument{}}
	for call, err := range map[string]error{
		"Attach": cloudFront(api).Attach(ctx, "dt_1", "arn:2"), "Enable": cloudFront(api).Enable(ctx, "dt_1"),
		"Remove": cloudFront(api).Remove(ctx, Tenant{ID: "dt_1", Enabled: true}),
	} {
		if err == nil || errors.Is(err, ErrNotSeen) {
			t.Errorf("%s = %v, want a failure", call, err)
		}
	}
	if err := cloudFront(&fakeAPI{}).Attach(ctx, "dt_1", "arn:2"); err == nil {
		t.Error("Attach to a tenant that is gone succeeded")
	}
}
