package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	sestypes "github.com/aws/aws-sdk-go-v2/service/ses/types"
)

// S3API is the part of the S3 client ingest uses.
type S3API interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	DeleteObject(ctx context.Context, in *s3.DeleteObjectInput, opts ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
}

// S3Objects implements Objects on the mail store bucket.
type S3Objects struct {
	Client S3API
	Bucket string
}

// Get opens an object and returns its size.
func (o S3Objects) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	out, err := o.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(o.Bucket), Key: aws.String(key)})
	if err != nil {
		return nil, 0, fmt.Errorf("s3 get %s: %w", key, err)
	}
	return out.Body, aws.ToInt64(out.ContentLength), nil
}

// PutJSON writes v as a JSON object.
func (o S3Objects) PutJSON(ctx context.Context, key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", key, err)
	}
	_, err = o.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(o.Bucket), Key: aws.String(key), Body: bytes.NewReader(data),
		ContentType: aws.String("application/json"),
	})
	if err != nil {
		return fmt.Errorf("s3 put %s: %w", key, err)
	}
	return nil
}

// Delete removes an object (the bucket keeps a noncurrent version for 30 days).
func (o S3Objects) Delete(ctx context.Context, key string) error {
	if _, err := o.Client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(o.Bucket), Key: aws.String(key)}); err != nil {
		return fmt.Errorf("s3 delete %s: %w", key, err)
	}
	return nil
}

// SESAPI is the part of the SES (v1) client ingest uses; SESv2 has no SendBounce.
type SESAPI interface {
	SendBounce(ctx context.Context, in *ses.SendBounceInput, opts ...func(*ses.Options)) (*ses.SendBounceOutput, error)
}

// SESBouncer implements Bouncer with SES SendBounce.
type SESBouncer struct {
	Client SESAPI
}

// Bounce sends one DSN for the listed recipients of a received message.
func (b SESBouncer) Bounce(ctx context.Context, bounce Bounce) error {
	infos := make([]sestypes.BouncedRecipientInfo, 0, len(bounce.Recipients))
	for _, r := range bounce.Recipients {
		infos = append(infos, sestypes.BouncedRecipientInfo{
			Recipient: aws.String(r.Email), BounceType: sestypes.BounceType(r.Reason),
		})
	}
	_, err := b.Client.SendBounce(ctx, &ses.SendBounceInput{
		OriginalMessageId:        aws.String(bounce.SESMessageID),
		BounceSender:             aws.String(bounce.Sender),
		BouncedRecipientInfoList: infos,
		Explanation:              aws.String("The mailbox does not exist or is full."),
	})
	if err != nil {
		return fmt.Errorf("ses send bounce for %s: %w", bounce.SESMessageID, err)
	}
	return nil
}
