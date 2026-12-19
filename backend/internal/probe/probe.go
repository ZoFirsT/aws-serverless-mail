// Package probe finds out when mail stops arriving (#114). A small platform may
// get no mail for days, so silence alone means nothing: every hour a message
// goes out through SES to the platform's own domain and must come back through
// its MX record, the receipt rule and the queue to ingest, which counts it. An
// alarm watches the count.
package probe

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/smithy-go"
)

const (
	// addressPrefix starts the local part of every probe's address. No mailbox
	// has it: ingest takes the probe before it looks for one.
	addressPrefix = "mail-probe+"
	tagLayout     = "20060102t1504"

	subject = "Mail probe"
	text    = "This message checks that mail still arrives. It is deleted on arrival.\n"
)

// SendEmailAPI is the part of the SES v2 client the prober uses.
type SendEmailAPI interface {
	SendEmail(ctx context.Context, in *sesv2.SendEmailInput, opts ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error)
}

// Prober sends probes from the platform's own address to its domain.
type Prober struct {
	Client SendEmailAPI
	From   string
	Now    func() time.Time
}

// Run sends one probe. Each has an address of its own: SES puts an address
// that bounced on the account's suppression list, so a fixed one would stay
// cut off after the fault is fixed.
func (p Prober) Run(ctx context.Context) error {
	domain := domainOf(p.From)
	if domain == "" {
		return errors.New("probe: the sender is not an email address")
	}
	to := addressPrefix + p.Now().UTC().Format(tagLayout) + "@" + domain
	_, err := p.Client.SendEmail(ctx, &sesv2.SendEmailInput{
		FromEmailAddress: aws.String(p.From),
		Destination:      &types.Destination{ToAddresses: []string{to}},
		Content: &types.EmailContent{Simple: &types.Message{
			Subject: &types.Content{Data: aws.String(subject)},
			Body:    &types.Body{Text: &types.Content{Data: aws.String(text)}},
		}},
	})
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		// SES messages may quote addresses, which must not reach the logs.
		return fmt.Errorf("probe: send: %s", apiErr.ErrorCode())
	}
	if err != nil {
		return fmt.Errorf("probe: send: %w", err)
	}
	return nil
}

// Is reports whether a received message is a probe: only to a probe address,
// and from the same domain. Anyone can write that sender, and a forged probe
// would hide an outage, so the message must be authenticated (DMARC passed).
func Is(recipients []string, from string, authenticated bool) bool {
	if !authenticated || len(recipients) != 1 {
		return false
	}
	local, domain, _ := strings.Cut(strings.ToLower(strings.TrimSpace(recipients[0])), "@")
	return strings.HasPrefix(local, addressPrefix) && domain != "" && domain == domainOf(from)
}

// domainOf is the domain of an address in lower case, or "" for anything else.
func domainOf(address string) string {
	parsed, err := mail.ParseAddress(address)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Address[strings.LastIndex(parsed.Address, "@")+1:])
}
