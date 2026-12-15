package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	sestypes "github.com/aws/aws-sdk-go-v2/service/ses/types"
)

// unroutedTag marks mail for no mailbox here; the bucket lifecycle expires it.
var unroutedTag = s3types.Tag{Key: aws.String("unrouted"), Value: aws.String("true")}

// S3API is the part of the S3 client ingest uses.
type S3API interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	DeleteObject(ctx context.Context, in *s3.DeleteObjectInput, opts ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
	PutObjectTagging(ctx context.Context, in *s3.PutObjectTaggingInput, opts ...func(*s3.Options)) (*s3.PutObjectTaggingOutput, error)
	DeleteObjectTagging(ctx context.Context, in *s3.DeleteObjectTaggingInput, opts ...func(*s3.Options)) (*s3.DeleteObjectTaggingOutput, error)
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
	if out.ContentLength == nil {
		_ = out.Body.Close()
		return nil, 0, errors.New("s3 get " + key + ": no content length (needed for the quota)")
	}
	return out.Body, aws.ToInt64(out.ContentLength), nil
}

// PutJSON writes v as a JSON object.
func (o S3Objects) PutJSON(ctx context.Context, key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", key, err)
	}
	return o.Put(ctx, key, data, "application/json")
}

// Put writes an object.
func (o S3Objects) Put(ctx context.Context, key string, body []byte, contentType string) error {
	_, err := o.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(o.Bucket), Key: aws.String(key), Body: bytes.NewReader(body),
		ContentType: aws.String(contentType),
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

// MarkUnrouted tags an object for expiry by the bucket lifecycle.
func (o S3Objects) MarkUnrouted(ctx context.Context, key string) error {
	_, err := o.Client.PutObjectTagging(ctx, &s3.PutObjectTaggingInput{
		Bucket: aws.String(o.Bucket), Key: aws.String(key), Tagging: &s3types.Tagging{TagSet: []s3types.Tag{unroutedTag}},
	})
	if err != nil {
		return fmt.Errorf("s3 tag %s: %w", key, err)
	}
	return nil
}

// ClearUnrouted removes the expiry tag from an object that is now delivered.
func (o S3Objects) ClearUnrouted(ctx context.Context, key string) error {
	if _, err := o.Client.DeleteObjectTagging(ctx, &s3.DeleteObjectTaggingInput{Bucket: aws.String(o.Bucket), Key: aws.String(key)}); err != nil {
		return fmt.Errorf("s3 untag %s: %w", key, err)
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
