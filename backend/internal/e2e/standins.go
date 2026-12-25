package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// Sent is one message the fake SES accepted for a recipient off this system.
type Sent struct {
	From string   `json:"from"`
	To   []string `json:"to"`
	Raw  string   `json:"raw"`
}

// Mailer stands in for SES: it keeps what it was asked to send.
type Mailer struct {
	mu   sync.Mutex
	sent []Sent
}

// SendRaw implements outbound.Mailer.
func (m *Mailer) SendRaw(_ context.Context, id, from string, to []string, raw []byte) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, Sent{From: from, To: append([]string(nil), to...), Raw: string(raw)})
	return "ses-" + id, nil
}

// Outgoing returns what was sent so far.
func (m *Mailer) Outgoing() []Sent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Sent(nil), m.sent...)
}

// Letter is one message from the platform's own address: a recovery code or
// a notice.
type Letter struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

// Letters stands in for SES sending platform mail: it keeps the messages.
type Letters struct {
	mu   sync.Mutex
	sent []Letter
}

// Send implements api.PlatformMail.
func (l *Letters) Send(_ context.Context, to, subject, text string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, Letter{To: to, Subject: subject, Text: text})
	return nil
}

// All returns what was sent so far.
func (l *Letters) All() []Letter {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Letter{}, l.sent...)
}

// localQueue stands in for SQS: it hands each message to the sender at
// once, so a send has finished when the API answers. Unlike SQS, a message
// the sender fails is not retried: the send answers an error instead.
type localQueue struct{ handler outbound.Handler }

func (q localQueue) SendMessage(ctx context.Context, in *sqs.SendMessageInput, _ ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	event := events.SQSEvent{Records: []events.SQSMessage{{MessageId: "local", Body: aws.ToString(in.MessageBody)}}}
	resp, err := q.handler.Handle(context.WithoutCancel(ctx), event)
	if err != nil {
		return nil, err
	}
	if len(resp.BatchItemFailures) > 0 {
		return nil, fmt.Errorf("e2e: the sender failed the message")
	}
	return &sqs.SendMessageOutput{MessageId: aws.String("local")}, nil
}

// logins stands in for Cognito's admin API: every new sign-in gets the sub
// the fake Cognito in the browser tests issues for its email.
type logins struct{}

func (logins) CreateLogin(_ context.Context, email, _ string) (cognito.Login, error) {
	//nolint:gosec // G101: a made-up password for the browser tests; the fake Cognito there accepts any.
	return cognito.Login{Sub: SubFor(strings.ToLower(email)), Created: true, TemporaryPassword: "Temp-e2e-password-1"}, nil
}

func (logins) ResetPassword(context.Context, string) (string, error) {
	return "Temp-e2e-password-2", nil
}

func (logins) ResetTotp(context.Context, string) error { return nil }

func (logins) SignOut(context.Context, string) error { return nil }

func (logins) DeleteLogin(context.Context, string) error { return nil }

// identities stands in for SES identities: a new domain gets fixed DKIM
// tokens and counts as verified.
type identities struct{}

func (identities) Delete(context.Context, string) error { return nil }

func (identities) Provision(context.Context, string) (store.DomainDNS, error) {
	return store.DomainDNS{DKIMTokens: []string{"e2etokenaaaaaaaaaaaa", "e2etokenbbbbbbbbbbbb", "e2etokencccccccccccc"}, MailFromLabel: "bounce"}, nil
}

func (identities) Verified(context.Context, string) (bool, error) { return true, nil }

func (identities) Status(context.Context, string) (sesidentity.Status, error) {
	return sesidentity.Status{DKIM: true, MailFrom: true}, nil
}

// resolver stands in for DNS: every domain has published its SPF and DMARC
// records, and its mail still goes to another service.
type resolver struct{}

func (resolver) Lookup(_ context.Context, name string, recordType dnsrecords.Type) ([]string, error) {
	switch {
	case recordType == dnsrecords.TypeMX:
		return []string{"10 mx.other.example."}, nil
	case strings.HasPrefix(name, "_dmarc."):
		return []string{"v=DMARC1; p=none"}, nil
	default:
		return []string{"v=spf1 include:amazonses.com ~all"}, nil
	}
}

// writeJSON answers v as JSON.
func writeJSON(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}
