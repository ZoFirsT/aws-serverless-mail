package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// easyDKIMTokens is how many CNAME tokens Easy DKIM gives a domain.
const easyDKIMTokens = 3

// sesAPI is the SES call "domain dns-sync" makes.
type sesAPI interface {
	GetEmailIdentity(ctx context.Context, in *sesv2.GetEmailIdentityInput, opts ...func(*sesv2.Options)) (*sesv2.GetEmailIdentityOutput, error)
}

// sesIdentities reads what SES set up for a domain identity.
type sesIdentities struct {
	client sesAPI
	region string // for messages only; the client is already in it
}

// DomainDNS returns the Easy DKIM tokens and the custom MAIL FROM label of
// the domain's SES identity. Both are required: the DNS table lists records
// for them, and records SES does not use would mislead.
func (s sesIdentities) DomainDNS(ctx context.Context, domain string) (store.DomainDNS, error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	out, err := s.client.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String(domain)})
	var notFound *types.NotFoundException
	if errors.As(err, &notFound) {
		return store.DomainDNS{}, fmt.Errorf("there is no SES identity for %s in %s: %w", domain, s.region, err)
	}
	if err != nil {
		return store.DomainDNS{}, fmt.Errorf("read the SES identity of %s: %w", domain, err)
	}
	if out == nil {
		return store.DomainDNS{}, fmt.Errorf("SES returned nothing for %s", domain)
	}
	dkim := out.DkimAttributes
	switch {
	case dkim == nil:
		return store.DomainDNS{}, fmt.Errorf("the SES identity of %s has no DKIM attributes", domain)
	case dkim.SigningAttributesOrigin == types.DkimSigningAttributesOriginExternal:
		return store.DomainDNS{}, fmt.Errorf("%s signs with its own DKIM key (BYODKIM), which the DNS table cannot show", domain)
	case len(dkim.Tokens) != easyDKIMTokens:
		return store.DomainDNS{}, fmt.Errorf("the SES identity of %s has %d DKIM tokens, want %d", domain, len(dkim.Tokens), easyDKIMTokens)
	}
	label, err := mailFromLabel(out.MailFromAttributes, domain)
	if err != nil {
		return store.DomainDNS{}, err
	}
	return store.DomainDNS{DKIMTokens: append([]string(nil), dkim.Tokens...), MailFromLabel: label}, nil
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
