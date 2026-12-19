// Package platformmail sends mail from the platform's own address, the one
// Cognito sends from: notices to admins, and the codes of password recovery.
// Users' mail never goes this way (internal/outbound).
package platformmail

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/smithy-go"
)

// API is the part of the SES v2 client the sender uses.
type API interface {
	SendEmail(ctx context.Context, in *sesv2.SendEmailInput, opts ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error)
}

// Sender sends plain text messages, each to one person.
type Sender struct {
	Client API
	From   string
}

// Send sends one message.
func (s Sender) Send(ctx context.Context, to, subject, text string) error {
	_, err := s.Client.SendEmail(ctx, &sesv2.SendEmailInput{
		FromEmailAddress: aws.String(s.From),
		Destination:      &types.Destination{ToAddresses: []string{to}},
		Content: &types.EmailContent{Simple: &types.Message{
			Subject: &types.Content{Data: aws.String(subject), Charset: aws.String("UTF-8")},
			Body:    &types.Body{Text: &types.Content{Data: aws.String(text), Charset: aws.String("UTF-8")}},
		}},
	})
	var refused smithy.APIError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refused):
		// SES's own words can name the recipient, whom no log may name (ADR-013).
		return fmt.Errorf("platformmail: send: SES answered %s", refused.ErrorCode())
	}
	return fmt.Errorf("platformmail: send: %w", err)
}
