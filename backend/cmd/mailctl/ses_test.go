package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeSES serves one identity and records what was asked.
type fakeSES struct {
	out      *sesv2.GetEmailIdentityOutput
	err      error
	askedFor []string
}

func (f *fakeSES) GetEmailIdentity(_ context.Context, in *sesv2.GetEmailIdentityInput, _ ...func(*sesv2.Options)) (*sesv2.GetEmailIdentityOutput, error) {
	f.askedFor = append(f.askedFor, aws.ToString(in.EmailIdentity))
	return f.out, f.err
}

var testTokens = []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)}

func identity(origin types.DkimSigningAttributesOrigin, tokens []string, mailFrom string) *sesv2.GetEmailIdentityOutput {
	out := &sesv2.GetEmailIdentityOutput{DkimAttributes: &types.DkimAttributes{SigningAttributesOrigin: origin, Tokens: tokens}}
	if mailFrom != "" {
		out.MailFromAttributes = &types.MailFromAttributes{MailFromDomain: aws.String(mailFrom)}
	}
	return out
}

func TestSESIdentities_ReadsEasyDKIMTokensAndTheMailFromLabel(t *testing.T) {
	ses := &fakeSES{out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens, "bounce.example.com")}

	got, err := sesIdentities{client: ses}.DomainDNS(context.Background(), "example.com")

	want := store.DomainDNS{DKIMTokens: testTokens, MailFromLabel: "bounce"}
	if err != nil || !reflect.DeepEqual(got, want) || ses.askedFor[0] != "example.com" {
		t.Errorf("DomainDNS() = %+v, %v (asked %v); want %+v", got, err, ses.askedFor, want)
	}
}

func TestSESIdentities_IgnoresCaseAndATrailingDot(t *testing.T) {
	ses := &fakeSES{out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens, "Bounce.Example.COM.")}

	got, err := sesIdentities{client: ses}.DomainDNS(context.Background(), "Example.com.")

	if err != nil || got.MailFromLabel != "bounce" || ses.askedFor[0] != "example.com" {
		t.Errorf("DomainDNS() = %+v, %v (asked %v); want label bounce", got, err, ses.askedFor)
	}
}

func TestSESIdentities_RejectsWhatTheDNSTableCannotShow(t *testing.T) {
	cases := []struct {
		name string
		ses  *fakeSES
		want string
	}{
		{"BYODKIM", &fakeSES{out: identity(types.DkimSigningAttributesOriginExternal, testTokens, "bounce.example.com")}, "BYODKIM"},
		{"no DKIM attributes", &fakeSES{out: &sesv2.GetEmailIdentityOutput{}}, "no DKIM attributes"},
		{"two tokens", &fakeSES{out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens[:2], "bounce.example.com")}, "2 DKIM tokens"},
		{"no custom MAIL FROM", &fakeSES{out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens, "")}, "no custom MAIL FROM"},
		{"MAIL FROM on another domain", &fakeSES{out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens, "bounce.example.org")}, "not one label below"},
		{"MAIL FROM two labels deep", &fakeSES{out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens, "a.b.example.com")}, "not one label below"},
		{"nothing returned", &fakeSES{}, "returned nothing"},
		{"other SES error", &fakeSES{err: errors.New("throttled")}, "throttled"},
	}
	for _, tc := range cases {
		_, err := (sesIdentities{client: tc.ses, region: "ap-southeast-1"}).DomainDNS(context.Background(), "example.com")

		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
}

func TestSESIdentities_SaysWhenTheIdentityIsMissing(t *testing.T) {
	ses := &fakeSES{err: &types.NotFoundException{Message: aws.String("missing")}}

	_, err := sesIdentities{client: ses, region: "ap-southeast-1"}.DomainDNS(context.Background(), "example.com")

	if err == nil || !strings.Contains(err.Error(), "no SES identity for example.com in ap-southeast-1") {
		t.Errorf("error = %v, want it to say there is no SES identity", err)
	}
	var notFound *types.NotFoundException
	if !errors.As(err, &notFound) {
		t.Errorf("error %v does not wrap NotFoundException", err)
	}
}
