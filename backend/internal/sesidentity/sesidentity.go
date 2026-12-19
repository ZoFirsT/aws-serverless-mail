// Package sesidentity sets up the SES identity of a domain the platform adds
// (#15): Easy DKIM with RSA-2048 keys and a custom MAIL FROM domain one label
// below it. The account's SES is shared with other workloads (ADR-012), so
// every identity this package creates carries the project's tag, and it
// reads or changes only identities with that tag; the admin-domains role is
// limited the same way in IAM.
package sesidentity

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// TagKey is the tag that marks the identities the project manages. The
	// CDK API stack grants the admin-domains role SES actions on them only.
	TagKey = "managed-by"
	// TagValue is TagKey's value: the project's name (infra/lib/names.ts).
	TagValue = "aws-serverless-mail"
	// MailFromLabel is the custom MAIL FROM label: bounce.<domain>.
	MailFromLabel = "bounce"
	// easyDKIMTokens is how many CNAME tokens Easy DKIM gives a domain.
	easyDKIMTokens = 3
)

var (
	// ErrNotManaged means the domain has an SES identity this project did not
	// create, such as another workload's. It is never changed.
	ErrNotManaged = errors.New("sesidentity: the SES identity exists and is not managed by this project")
	// ErrNoIdentity means the domain has no SES identity yet.
	ErrNoIdentity = errors.New("sesidentity: the domain has no SES identity")
	// ErrUnsupported means the project's identity is set up in a way the DNS
	// table cannot show, such as BYODKIM. Retrying cannot help.
	ErrUnsupported = errors.New("sesidentity: the SES identity is set up in a way the platform does not support")
)

// API is the part of the SES v2 client this package uses.
type API interface {
	CreateEmailIdentity(ctx context.Context, in *sesv2.CreateEmailIdentityInput, opts ...func(*sesv2.Options)) (*sesv2.CreateEmailIdentityOutput, error)
	GetEmailIdentity(ctx context.Context, in *sesv2.GetEmailIdentityInput, opts ...func(*sesv2.Options)) (*sesv2.GetEmailIdentityOutput, error)
	DeleteEmailIdentity(ctx context.Context, in *sesv2.DeleteEmailIdentityInput, opts ...func(*sesv2.Options)) (*sesv2.DeleteEmailIdentityOutput, error)
	PutEmailIdentityMailFromAttributes(ctx context.Context, in *sesv2.PutEmailIdentityMailFromAttributesInput, opts ...func(*sesv2.Options)) (*sesv2.PutEmailIdentityMailFromAttributesOutput, error)
	PutEmailIdentityFeedbackAttributes(ctx context.Context, in *sesv2.PutEmailIdentityFeedbackAttributesInput, opts ...func(*sesv2.Options)) (*sesv2.PutEmailIdentityFeedbackAttributesOutput, error)
}

// Identities manages the project's SES domain identities.
type Identities struct {
	Client API
}

// Provision creates the domain's identity, or resumes one this project
// created before (a retry after a failure), sets its MAIL FROM domain and
// turns off SES's bounce and complaint emails.
// It returns what the DNS table needs. The domain must be a lowercase
// hostname; the caller checks it.
func (i Identities) Provision(ctx context.Context, domain string) (store.DomainDNS, error) {
	_, err := i.Client.CreateEmailIdentity(ctx, &sesv2.CreateEmailIdentityInput{
		EmailIdentity:         aws.String(domain),
		Tags:                  []types.Tag{{Key: aws.String(TagKey), Value: aws.String(TagValue)}},
		DkimSigningAttributes: &types.DkimSigningAttributes{NextSigningKeyLength: types.DkimSigningKeyLengthRsa2048Bit},
	})
	var exists *types.AlreadyExistsException
	if err != nil && !errors.As(err, &exists) {
		return store.DomainDNS{}, fmt.Errorf("sesidentity: create the identity: %w", err)
	}
	out, err := i.managed(ctx, domain)
	if errors.Is(err, ErrNoIdentity) {
		// SES is eventually consistent: just created, not readable yet. A retry finishes.
		return store.DomainDNS{}, fmt.Errorf("sesidentity: the new identity cannot be read yet: %w", err)
	}
	if err != nil {
		return store.DomainDNS{}, err
	}
	tokens, err := easyDKIM(out.DkimAttributes)
	if err != nil {
		return store.DomainDNS{}, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	// The project's identity uses bounce.<domain>; any other MAIL FROM it has
	// (unset, or set by hand) is replaced.
	if label, _ := mailFromLabel(out.MailFromAttributes, domain); label != MailFromLabel {
		_, err := i.Client.PutEmailIdentityMailFromAttributes(ctx, &sesv2.PutEmailIdentityMailFromAttributesInput{
			EmailIdentity:       aws.String(domain),
			MailFromDomain:      aws.String(MailFromLabel + "." + domain),
			BehaviorOnMxFailure: types.BehaviorOnMxFailureUseDefaultValue,
		})
		if err != nil {
			return store.DomainDNS{}, fmt.Errorf("sesidentity: set the MAIL FROM domain: %w", err)
		}
	}
	// The platform writes its own delivery reports from SES events (#20), so
	// SES's own bounce emails would reach the sender a second time.
	if out.FeedbackForwardingStatus {
		_, err := i.Client.PutEmailIdentityFeedbackAttributes(ctx, &sesv2.PutEmailIdentityFeedbackAttributesInput{
			EmailIdentity:          aws.String(domain),
			EmailForwardingEnabled: false,
		})
		if err != nil {
			return store.DomainDNS{}, fmt.Errorf("sesidentity: turn off feedback forwarding: %w", err)
		}
	}
	return store.DomainDNS{DKIMTokens: tokens, MailFromLabel: MailFromLabel}, nil
}

// Verified tells whether SES has found the domain's own DKIM records. It
// does not use VerifiedForSendingStatus, which a subdomain inherits from a
// verified parent domain without publishing anything.
func (i Identities) Verified(ctx context.Context, domain string) (bool, error) {
	out, err := i.managed(ctx, domain)
	if err != nil {
		return false, err
	}
	return out.DkimAttributes != nil && out.DkimAttributes.Status == types.DkimStatusSuccess, nil
}

// Delete removes the domain's identity if this project created it. Any other
// is left alone (ErrNotManaged); one that is gone is ErrNoIdentity, or
// ErrNotManaged where IAM hides it.
func (i Identities) Delete(ctx context.Context, domain string) error {
	if _, err := i.managed(ctx, domain); err != nil {
		return err
	}
	_, err := i.Client.DeleteEmailIdentity(ctx, &sesv2.DeleteEmailIdentityInput{EmailIdentity: aws.String(domain)})
	var gone *types.NotFoundException
	if err != nil && !errors.As(err, &gone) {
		return fmt.Errorf("sesidentity: delete the identity: %w", err)
	}
	return nil
}

// Status is what SES has found of a domain's own records (#16): its Easy
// DKIM CNAMEs, and the MX and SPF of its custom MAIL FROM domain.
type Status struct {
	DKIM     bool
	MailFrom bool
}

// Status reads what SES has found of the domain's records. Like Verified,
// it reads the identity's own DKIM status, never VerifiedForSendingStatus.
func (i Identities) Status(ctx context.Context, domain string) (Status, error) {
	out, err := i.managed(ctx, domain)
	if err != nil {
		return Status{}, err
	}
	return Status{
		DKIM:     out.DkimAttributes != nil && out.DkimAttributes.Status == types.DkimStatusSuccess,
		MailFrom: out.MailFromAttributes != nil && out.MailFromAttributes.MailFromDomainStatus == types.MailFromDomainStatusSuccess,
	}, nil
}

// managed reads the identity if it carries the project's tag. The role may
// read no other identity, so IAM's refusal means the same as a missing tag;
// the cause stays wrapped, to tell a misconfigured role apart in the logs.
func (i Identities) managed(ctx context.Context, domain string) (*sesv2.GetEmailIdentityOutput, error) {
	out, err := i.Client.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String(domain)})
	var apiErr smithy.APIError
	var notFound *types.NotFoundException
	switch {
	case errors.As(err, &notFound):
		return nil, ErrNoIdentity
	case errors.As(err, &apiErr) && apiErr.ErrorCode() == "AccessDeniedException":
		return nil, fmt.Errorf("%w: %w", ErrNotManaged, err)
	case err != nil:
		return nil, fmt.Errorf("sesidentity: read the identity: %w", err)
	case out == nil || !tagged(out.Tags):
		return nil, ErrNotManaged
	}
	return out, nil
}

func tagged(tags []types.Tag) bool {
	for _, t := range tags {
		if aws.ToString(t.Key) == TagKey && aws.ToString(t.Value) == TagValue {
			return true
		}
	}
	return false
}

// DNS returns the Easy DKIM tokens and the custom MAIL FROM label of an
// identity SES returned. Both are required: the DNS table lists records for
// them, and records SES does not use would mislead.
func DNS(domain string, out *sesv2.GetEmailIdentityOutput) (store.DomainDNS, error) {
	tokens, err := easyDKIM(out.DkimAttributes)
	if err != nil {
		return store.DomainDNS{}, fmt.Errorf("the SES identity of %s: %w", domain, err)
	}
	label, err := mailFromLabel(out.MailFromAttributes, domain)
	if err != nil {
		return store.DomainDNS{}, err
	}
	return store.DomainDNS{DKIMTokens: tokens, MailFromLabel: label}, nil
}

func easyDKIM(dkim *types.DkimAttributes) ([]string, error) {
	switch {
	case dkim == nil:
		return nil, errors.New("sesidentity: no DKIM attributes")
	case dkim.SigningAttributesOrigin == types.DkimSigningAttributesOriginExternal:
		return nil, errors.New("sesidentity: it signs with its own DKIM key (BYODKIM), which the DNS table cannot show")
	case len(dkim.Tokens) != easyDKIMTokens:
		return nil, fmt.Errorf("sesidentity: %d DKIM tokens, want %d", len(dkim.Tokens), easyDKIMTokens)
	}
	return append([]string(nil), dkim.Tokens...), nil
}

// mailFromLabel turns "bounce.example.com" into "bounce". The DNS table only
// knows a MAIL FROM one label below the domain.
func mailFromLabel(attrs *types.MailFromAttributes, domain string) (string, error) {
	if attrs == nil || aws.ToString(attrs.MailFromDomain) == "" {
		return "", fmt.Errorf("the SES identity of %s has no custom MAIL FROM domain; set one (for example bounce.%s) first", domain, domain)
	}
	mailFrom := strings.TrimSuffix(strings.ToLower(aws.ToString(attrs.MailFromDomain)), ".")
	label, ok := strings.CutSuffix(mailFrom, "."+domain)
	if !ok || label == "" || strings.Contains(label, ".") {
		return "", fmt.Errorf("the MAIL FROM domain %s is not one label below %s", mailFrom, domain)
	}
	return label, nil
}
