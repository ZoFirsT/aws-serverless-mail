package outbound

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	sestypes "github.com/aws/aws-sdk-go-v2/service/ses/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// S3PutAPI is the part of the S3 client the outbox uses.
type S3PutAPI interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

// SQSAPI is the part of the SQS client the outbox uses.
type SQSAPI interface {
	SendMessage(ctx context.Context, in *sqs.SendMessageInput, opts ...func(*sqs.Options)) (*sqs.SendMessageOutput, error)
}

// QueueOutbox stores the raw message in the mail bucket, then queues its job.
// A job without its message cannot happen; a message without its job (the
// queue was down) is an orphan the submitter was told about.
type QueueOutbox struct {
	S3       S3PutAPI
	Bucket   string
	SQS      SQSAPI
	QueueURL string
}

// Put implements Outbox.
func (o QueueOutbox) Put(ctx context.Context, job Job, raw []byte) error {
	_, err := o.S3.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(o.Bucket), Key: aws.String(OutboxPrefix + job.ID),
		Body: bytes.NewReader(raw), ContentType: aws.String("message/rfc822"),
	})
	if err != nil {
		return fmt.Errorf("s3 put %s%s: %w", OutboxPrefix, job.ID, err)
	}
	body, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("encode job %s: %w", job.ID, err)
	}
	if _, err := o.SQS.SendMessage(ctx, &sqs.SendMessageInput{
		QueueUrl: aws.String(o.QueueURL), MessageBody: aws.String(string(body)),
	}); err != nil {
		return fmt.Errorf("sqs send job %s: %w", job.ID, err)
	}
	return nil
}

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
func (m SESMailer) SendRaw(ctx context.Context, from string, to []string, raw []byte) (string, error) {
	in := &ses.SendRawEmailInput{
		Source:       aws.String(from),
		Destinations: to,
		RawMessage:   &sestypes.RawMessage{Data: raw},
	}
	if m.ConfigurationSet != "" {
		in.ConfigurationSetName = aws.String(m.ConfigurationSet)
	}
	out, err := m.Client.SendRawEmail(ctx, in)
	if err != nil {
		return "", fmt.Errorf("ses send raw email: %w", err)
	}
	return aws.ToString(out.MessageId), nil
}
