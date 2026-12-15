package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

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
// the domain's SES identity (sesidentity.DNS), whoever created it.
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
	return sesidentity.DNS(domain, out)
}
