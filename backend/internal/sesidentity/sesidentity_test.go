package sesidentity

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

var testTokens = []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)}

// fakeSES is one account's SES: identities by name, and what was asked.
type fakeSES struct {
	identities  map[string]*sesv2.GetEmailIdentityOutput
	createErr   error
	getErr      error
	putErr      error
	created     []*sesv2.CreateEmailIdentityInput
	mailFrom    []*sesv2.PutEmailIdentityMailFromAttributesInput
	feedback    []*sesv2.PutEmailIdentityFeedbackAttributesInput
	feedbackErr error
	deleted     []string
	deleteErr   error
}

func (f *fakeSES) DeleteEmailIdentity(_ context.Context, in *sesv2.DeleteEmailIdentityInput, _ ...func(*sesv2.Options)) (*sesv2.DeleteEmailIdentityOutput, error) {
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	name := aws.ToString(in.EmailIdentity)
	f.deleted = append(f.deleted, name)
	delete(f.identities, name)
	return &sesv2.DeleteEmailIdentityOutput{}, nil
}

func (f *fakeSES) CreateEmailIdentity(_ context.Context, in *sesv2.CreateEmailIdentityInput, _ ...func(*sesv2.Options)) (*sesv2.CreateEmailIdentityOutput, error) {
	f.created = append(f.created, in)
	if f.createErr != nil {
		return nil, f.createErr
	}
	name := aws.ToString(in.EmailIdentity)
	if _, ok := f.identities[name]; ok {
		return nil, &types.AlreadyExistsException{Message: aws.String("exists")}
	}
	f.identities[name] = &sesv2.GetEmailIdentityOutput{
		DkimAttributes: &types.DkimAttributes{SigningAttributesOrigin: types.DkimSigningAttributesOriginAwsSes, Tokens: testTokens},
		Tags:           in.Tags,
		// SES forwards bounces and complaints by email until told not to.
		FeedbackForwardingStatus: true,
	}
	return &sesv2.CreateEmailIdentityOutput{}, nil
}

func (f *fakeSES) GetEmailIdentity(_ context.Context, in *sesv2.GetEmailIdentityInput, _ ...func(*sesv2.Options)) (*sesv2.GetEmailIdentityOutput, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	out, ok := f.identities[aws.ToString(in.EmailIdentity)]
	if !ok {
		return nil, &types.NotFoundException{Message: aws.String("missing")}
	}
	return out, nil
}

func (f *fakeSES) PutEmailIdentityMailFromAttributes(_ context.Context, in *sesv2.PutEmailIdentityMailFromAttributesInput, _ ...func(*sesv2.Options)) (*sesv2.PutEmailIdentityMailFromAttributesOutput, error) {
	f.mailFrom = append(f.mailFrom, in)
	if f.putErr != nil {
		return nil, f.putErr
	}
	f.identities[aws.ToString(in.EmailIdentity)].MailFromAttributes = &types.MailFromAttributes{MailFromDomain: in.MailFromDomain}
	return &sesv2.PutEmailIdentityMailFromAttributesOutput{}, nil
}

func (f *fakeSES) PutEmailIdentityFeedbackAttributes(_ context.Context, in *sesv2.PutEmailIdentityFeedbackAttributesInput, _ ...func(*sesv2.Options)) (*sesv2.PutEmailIdentityFeedbackAttributesOutput, error) {
	f.feedback = append(f.feedback, in)
	if f.feedbackErr != nil {
		return nil, f.feedbackErr
	}
	f.identities[aws.ToString(in.EmailIdentity)].FeedbackForwardingStatus = in.EmailForwardingEnabled
	return &sesv2.PutEmailIdentityFeedbackAttributesOutput{}, nil
}

func newFake() *fakeSES { return &fakeSES{identities: map[string]*sesv2.GetEmailIdentityOutput{}} }

func ours() []types.Tag { return []types.Tag{{Key: aws.String(TagKey), Value: aws.String(TagValue)}} }

func TestProvision_CreatesATaggedIdentityWithEasyDKIMAndMailFrom(t *testing.T) {
	ses := newFake()

	got, err := Identities{Client: ses}.Provision(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}

	want := store.DomainDNS{DKIMTokens: testTokens, MailFromLabel: "bounce"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Provision = %+v, want %+v", got, want)
	}
	in := ses.created[0]
	if aws.ToString(in.EmailIdentity) != "example.com" || !reflect.DeepEqual(in.Tags, ours()) ||
		in.DkimSigningAttributes == nil || in.DkimSigningAttributes.NextSigningKeyLength != types.DkimSigningKeyLengthRsa2048Bit {
		t.Errorf("CreateEmailIdentity input = %+v, want example.com, our tag and RSA-2048 Easy DKIM", in)
	}
	put := ses.mailFrom[0]
	if aws.ToString(put.MailFromDomain) != "bounce.example.com" || put.BehaviorOnMxFailure != types.BehaviorOnMxFailureUseDefaultValue {
		t.Errorf("MAIL FROM input = %+v, want bounce.example.com, falling back to the default", put)
	}
}

func TestProvision_ResumesOurOwnIdentity(t *testing.T) {
	ses := newFake()
	ses.identities["example.com"] = &sesv2.GetEmailIdentityOutput{
		DkimAttributes: &types.DkimAttributes{SigningAttributesOrigin: types.DkimSigningAttributesOriginAwsSes, Tokens: testTokens},
		Tags:           ours(),
	}

	got, err := Identities{Client: ses}.Provision(context.Background(), "example.com")

	if err != nil || got.MailFromLabel != "bounce" || len(ses.mailFrom) != 1 {
		t.Errorf("Provision of our half-made identity = %+v, %v (MAIL FROM calls %d); want it finished", got, err, len(ses.mailFrom))
	}
}

func TestProvision_LeavesAFinishedMailFromAlone(t *testing.T) {
	ses := newFake()
	ses.identities["example.com"] = &sesv2.GetEmailIdentityOutput{
		DkimAttributes:     &types.DkimAttributes{SigningAttributesOrigin: types.DkimSigningAttributesOriginAwsSes, Tokens: testTokens},
		MailFromAttributes: &types.MailFromAttributes{MailFromDomain: aws.String("bounce.example.com")},
		Tags:               ours(),
	}

	if _, err := (Identities{Client: ses}).Provision(context.Background(), "example.com"); err != nil || len(ses.mailFrom) != 0 {
		t.Errorf("Provision = %v with %d MAIL FROM calls, want no call", err, len(ses.mailFrom))
	}
}

func TestProvision_NeverTakesOverAnotherIdentity(t *testing.T) {
	denied := &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "not allowed"}
	untagged := newFake()
	untagged.identities["example.com"] = &sesv2.GetEmailIdentityOutput{
		DkimAttributes: &types.DkimAttributes{SigningAttributesOrigin: types.DkimSigningAttributesOriginAwsSes, Tokens: testTokens},
		Tags:           []types.Tag{{Key: aws.String(TagKey), Value: aws.String("someone-else")}},
	}
	refused := newFake()
	refused.identities["example.com"] = &sesv2.GetEmailIdentityOutput{}
	refused.getErr = denied

	for name, ses := range map[string]*fakeSES{"another tag": untagged, "IAM refuses the read": refused} {
		_, err := Identities{Client: ses}.Provision(context.Background(), "example.com")

		if !errors.Is(err, ErrNotManaged) || len(ses.mailFrom) != 0 {
			t.Errorf("%s: Provision = %v with %d MAIL FROM calls, want ErrNotManaged and no change", name, err, len(ses.mailFrom))
		}
	}
}

func TestProvision_PassesOtherFailuresOn(t *testing.T) {
	throttled := &smithy.GenericAPIError{Code: "TooManyRequestsException"}
	cases := map[string]*fakeSES{
		"create":    {identities: map[string]*sesv2.GetEmailIdentityOutput{}, createErr: throttled},
		"read":      {identities: map[string]*sesv2.GetEmailIdentityOutput{"example.com": {}}, getErr: throttled},
		"mail from": {identities: map[string]*sesv2.GetEmailIdentityOutput{}, putErr: throttled},
	}
	for name, ses := range cases {
		_, err := Identities{Client: ses}.Provision(context.Background(), "example.com")

		if !errors.Is(err, throttled) || errors.Is(err, ErrNotManaged) {
			t.Errorf("%s: Provision = %v, want the SES error", name, err)
		}
	}
}

func TestProvision_RejectsDKIMTheTableCannotShow(t *testing.T) {
	ses := newFake()
	ses.identities["example.com"] = &sesv2.GetEmailIdentityOutput{
		DkimAttributes: &types.DkimAttributes{SigningAttributesOrigin: types.DkimSigningAttributesOriginExternal, Tokens: testTokens},
		Tags:           ours(),
	}

	if _, err := (Identities{Client: ses}).Provision(context.Background(), "example.com"); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "BYODKIM") {
		t.Errorf("Provision of a BYODKIM identity = %v, want it refused", err)
	}
}

func TestVerified_ReadsOnlyOurIdentity(t *testing.T) {
	ses := newFake()
	dkim := func(status types.DkimStatus) *types.DkimAttributes { return &types.DkimAttributes{Status: status} }
	ses.identities["ours.com"] = &sesv2.GetEmailIdentityOutput{DkimAttributes: dkim(types.DkimStatusSuccess), Tags: ours()}
	// A subdomain of a verified domain is verified for sending without its own records.
	ses.identities["waiting.com"] = &sesv2.GetEmailIdentityOutput{VerifiedForSendingStatus: true, DkimAttributes: dkim(types.DkimStatusPending), Tags: ours()}
	ses.identities["theirs.com"] = &sesv2.GetEmailIdentityOutput{DkimAttributes: dkim(types.DkimStatusSuccess)}
	ids := Identities{Client: ses}

	if ok, err := ids.Verified(context.Background(), "ours.com"); !ok || err != nil {
		t.Errorf("Verified(ours) = %v, %v; want true", ok, err)
	}
	if ok, err := ids.Verified(context.Background(), "waiting.com"); ok || err != nil {
		t.Errorf("Verified(waiting) = %v, %v; want false", ok, err)
	}
	if _, err := ids.Verified(context.Background(), "theirs.com"); !errors.Is(err, ErrNotManaged) {
		t.Errorf("Verified(theirs) = %v, want ErrNotManaged", err)
	}
	if _, err := ids.Verified(context.Background(), "missing.com"); !errors.Is(err, ErrNoIdentity) {
		t.Errorf("Verified(missing) = %v, want ErrNoIdentity", err)
	}
}

func TestProvision_ANewIdentityNotYetReadableIsRetryable(t *testing.T) {
	ses := newFake()
	ses.getErr = &types.NotFoundException{Message: aws.String("missing")}

	_, err := Identities{Client: ses}.Provision(context.Background(), "example.com")

	if err == nil || errors.Is(err, ErrNotManaged) || errors.Is(err, ErrUnsupported) {
		t.Errorf("Provision = %v, want a retryable error", err)
	}
}

func TestDNS_ReadsTokensAndLabel(t *testing.T) {
	out := &sesv2.GetEmailIdentityOutput{
		DkimAttributes:     &types.DkimAttributes{SigningAttributesOrigin: types.DkimSigningAttributesOriginAwsSes, Tokens: testTokens},
		MailFromAttributes: &types.MailFromAttributes{MailFromDomain: aws.String("Bounce.Example.com.")},
	}

	got, err := DNS("example.com", out)

	if err != nil || got.MailFromLabel != "bounce" || !reflect.DeepEqual(got.DKIMTokens, testTokens) {
		t.Errorf("DNS = %+v, %v", got, err)
	}
}

func TestStatus_SaysWhatSESHasFound(t *testing.T) {
	ses := newFake()
	mailFrom := func(status types.MailFromDomainStatus) *types.MailFromAttributes {
		return &types.MailFromAttributes{MailFromDomain: aws.String("bounce.ours.com"), MailFromDomainStatus: status}
	}
	ses.identities["ours.com"] = &sesv2.GetEmailIdentityOutput{
		DkimAttributes: &types.DkimAttributes{Status: types.DkimStatusSuccess}, MailFromAttributes: mailFrom(types.MailFromDomainStatusSuccess), Tags: ours(),
	}
	ses.identities["half.com"] = &sesv2.GetEmailIdentityOutput{
		DkimAttributes: &types.DkimAttributes{Status: types.DkimStatusPending}, MailFromAttributes: mailFrom(types.MailFromDomainStatusPending), Tags: ours(),
	}
	ses.identities["bare.com"] = &sesv2.GetEmailIdentityOutput{Tags: ours()}
	ids := Identities{Client: ses}

	cases := map[string]Status{"ours.com": {DKIM: true, MailFrom: true}, "half.com": {}, "bare.com": {}}
	for domain, want := range cases {
		got, err := ids.Status(context.Background(), domain)
		if err != nil || got != want {
			t.Errorf("Status(%s) = %+v, %v; want %+v", domain, got, err, want)
		}
	}
	if _, err := ids.Status(context.Background(), "missing.com"); !errors.Is(err, ErrNoIdentity) {
		t.Errorf("Status(missing) = %v, want ErrNoIdentity", err)
	}
}

func TestProvision_TurnsOffEmailFeedbackForwarding(t *testing.T) {
	ses := newFake()

	if _, err := (Identities{Client: ses}).Provision(context.Background(), "example.com"); err != nil {
		t.Fatalf("Provision: %v", err)
	}

	// The platform writes its own delivery reports from SES events (#20); SES's
	// bounce emails would reach the sender a second time.
	if len(ses.feedback) != 1 || aws.ToString(ses.feedback[0].EmailIdentity) != "example.com" || ses.feedback[0].EmailForwardingEnabled {
		t.Errorf("feedback calls = %+v, want one that turns email forwarding off for example.com", ses.feedback)
	}
}

func TestProvision_LeavesFeedbackForwardingAloneWhenAlreadyOff(t *testing.T) {
	ses := newFake()
	ses.identities["example.com"] = &sesv2.GetEmailIdentityOutput{
		DkimAttributes:     &types.DkimAttributes{SigningAttributesOrigin: types.DkimSigningAttributesOriginAwsSes, Tokens: testTokens},
		MailFromAttributes: &types.MailFromAttributes{MailFromDomain: aws.String("bounce.example.com")},
		Tags:               ours(),
	}

	if _, err := (Identities{Client: ses}).Provision(context.Background(), "example.com"); err != nil || len(ses.feedback) != 0 {
		t.Errorf("Provision = %v with %d feedback calls, want no call", err, len(ses.feedback))
	}
}

func TestProvision_ReportsAFeedbackFailure(t *testing.T) {
	ses := newFake()
	ses.feedbackErr = errors.New("throttled")

	_, err := Identities{Client: ses}.Provision(context.Background(), "example.com")

	if err == nil || !strings.Contains(err.Error(), "feedback") {
		t.Errorf("Provision = %v, want an error about feedback forwarding", err)
	}
}

func TestDelete_RemovesOnlyOurIdentity(t *testing.T) {
	denied := &smithy.GenericAPIError{Code: "AccessDeniedException"}
	throttled := &smithy.GenericAPIError{Code: "TooManyRequestsException"}
	cases := []struct {
		name        string
		ses         func(*fakeSES)
		wantErr     error
		wantDeleted int
	}{
		{"ours", func(f *fakeSES) { f.identities["example.com"] = &sesv2.GetEmailIdentityOutput{Tags: ours()} }, nil, 1},
		{"already gone", func(*fakeSES) {}, ErrNoIdentity, 0},
		{"not ours", func(f *fakeSES) { f.identities["example.com"] = &sesv2.GetEmailIdentityOutput{} }, ErrNotManaged, 0},
		{"IAM refuses the read", func(f *fakeSES) { f.getErr = denied }, ErrNotManaged, 0},
		{"SES fails", func(f *fakeSES) {
			f.identities["example.com"] = &sesv2.GetEmailIdentityOutput{Tags: ours()}
			f.deleteErr = throttled
		}, throttled, 0},
		{"gone between the two calls", func(f *fakeSES) {
			f.identities["example.com"] = &sesv2.GetEmailIdentityOutput{Tags: ours()}
			f.deleteErr = &types.NotFoundException{}
		}, nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ses := newFake()
			tc.ses(ses)

			err := Identities{Client: ses}.Delete(context.Background(), "example.com")

			if !errors.Is(err, tc.wantErr) || len(ses.deleted) != tc.wantDeleted {
				t.Errorf("Delete = %v, deleted %v; want %v and %d deleted", err, ses.deleted, tc.wantErr, tc.wantDeleted)
			}
		})
	}
}
