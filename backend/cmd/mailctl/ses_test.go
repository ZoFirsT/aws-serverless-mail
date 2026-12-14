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

func TestSESIdentities_WithoutACustomMailFromTheLabelIsEmpty(t *testing.T) {
	ses := &fakeSES{out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens, "")}

	got, err := sesIdentities{client: ses}.DomainDNS(context.Background(), "example.com")

	if err != nil || got.MailFromLabel != "" {
		t.Errorf("DomainDNS() = %+v, %v; want no MAIL FROM label", got, err)
	}
}

func TestSESIdentities_RejectsWhatTheDNSTableCannotShow(t *testing.T) {
	cases := map[string]*fakeSES{
		"BYODKIM":                     {out: identity(types.DkimSigningAttributesOriginExternal, testTokens, "")},
		"no DKIM attributes":          {out: &sesv2.GetEmailIdentityOutput{}},
		"two tokens":                  {out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens[:2], "")},
		"MAIL FROM on another domain": {out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens, "bounce.example.org")},
		"MAIL FROM two labels deep":   {out: identity(types.DkimSigningAttributesOriginAwsSes, testTokens, "a.b.example.com")},
		"no such identity":            {err: &types.NotFoundException{Message: aws.String("missing")}},
	}
	for name, ses := range cases {
		if _, err := (sesIdentities{client: ses}).DomainDNS(context.Background(), "example.com"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestSESIdentities_SaysWhenTheIdentityIsMissing(t *testing.T) {
	ses := &fakeSES{err: &types.NotFoundException{Message: aws.String("missing")}}

	_, err := sesIdentities{client: ses}.DomainDNS(context.Background(), "example.com")

	if err == nil || !strings.Contains(err.Error(), "no SES identity") {
		t.Errorf("error = %v, want it to say there is no SES identity", err)
	}
	var notFound *types.NotFoundException
	if !errors.As(err, &notFound) {
		t.Errorf("error %v does not wrap NotFoundException", err)
	}
}
