package outbound

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	sestypes "github.com/aws/aws-sdk-go-v2/service/ses/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/smithy-go"
)

// S3PutAPI is the part of the S3 client the outbox uses.
type S3PutAPI interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

// SQSAPI is the part of the SQS client the outbox uses.
type SQSAPI interface {
	SendMessage(ctx context.Context, in *sqs.SendMessageInput, opts ...func(*sqs.Options)) (*sqs.SendMessageOutput, error)
}

// QueueOutbox stores the raw message (outbound/) and its envelope
// (envelopes/) in the mail bucket, then queues only the message's ID. The sender reads the envelope from the
// bucket, which only the submitter may write, so a forged queue message can
// at most resend a message that was submitted. A message whose ID could not
// be queued (the queue was down) is an orphan the submitter was told about.
type QueueOutbox struct {
	S3       S3PutAPI
	Bucket   string
	SQS      SQSAPI
	QueueURL string
}

// Put implements Outbox.
func (o QueueOutbox) Put(ctx context.Context, job Job, raw []byte) error {
	envelope, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("encode envelope %s: %w", job.ID, err)
	}
	if err := o.put(ctx, OutboxPrefix+job.ID, raw, "message/rfc822"); err != nil {
		return err
	}
	if err := o.put(ctx, envelopeKey(job.ID), envelope, "application/json"); err != nil {
		return err
	}
	body, err := json.Marshal(queued{ID: job.ID})
	if err != nil {
		return fmt.Errorf("encode queued id %s: %w", job.ID, err)
	}
	if _, err := o.SQS.SendMessage(ctx, &sqs.SendMessageInput{
		QueueUrl: aws.String(o.QueueURL), MessageBody: aws.String(string(body)),
	}); err != nil {
		return fmt.Errorf("sqs send job %s: %w", job.ID, err)
	}
	return nil
}

func (o QueueOutbox) put(ctx context.Context, key string, body []byte, contentType string) error {
	_, err := o.S3.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(o.Bucket), Key: aws.String(key), Body: bytes.NewReader(body), ContentType: aws.String(contentType),
	})
	if err != nil {
		return fmt.Errorf("s3 put %s: %w", key, err)
	}
	return nil
}

// OutboundIDTag is the SES message tag that carries the outbound ID: SES's
// events of a message name it, so the events function finds who sent it.
const OutboundIDTag = "outbound-id"

// SESRawAPI is the part of the SES client the mailer uses.
type SESRawAPI interface {
	SendRawEmail(ctx context.Context, in *ses.SendRawEmailInput, opts ...func(*ses.Options)) (*ses.SendRawEmailOutput, error)
}

// SESMailer implements Mailer with SES SendRawEmail. The envelope carries
// the Bcc recipients the message itself does not name.
type SESMailer struct {
	Client           SESRawAPI
	ConfigurationSet string
}

// SendRaw implements Mailer.
func (m SESMailer) SendRaw(ctx context.Context, id, from string, to []string, raw []byte) (string, error) {
	in := &ses.SendRawEmailInput{
		Source:       aws.String(from),
		Destinations: to,
		RawMessage:   &sestypes.RawMessage{Data: raw},
		Tags:         []sestypes.MessageTag{{Name: aws.String(OutboundIDTag), Value: aws.String(id)}},
	}
	if m.ConfigurationSet != "" {
		in.ConfigurationSetName = aws.String(m.ConfigurationSet)
	}
	out, err := m.Client.SendRawEmail(ctx, in)
	if err != nil {
		return "", sesError(err)
	}
	return aws.ToString(out.MessageId), nil
}

// permanentSESCodes are refusals a retry cannot fix.
var permanentSESCodes = map[string]bool{"MessageRejected": true, "MailFromDomainNotVerified": true}

// sesError keeps only SES's error code: its messages name addresses, which
// must not reach the logs. A permanent refusal wraps ErrRejected.
func sesError(err error) error {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return errors.New("ses send raw email: request failed")
	}
	if permanentSESCodes[apiErr.ErrorCode()] {
		return fmt.Errorf("%w: %s", ErrRejected, apiErr.ErrorCode())
	}
	return fmt.Errorf("ses send raw email: %s", apiErr.ErrorCode())
}
