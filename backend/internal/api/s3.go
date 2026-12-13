package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// downloadTTL is how long a presigned download link works.
const downloadTTL = 5 * time.Minute

var (
	// ErrNotFound means the object does not exist.
	ErrNotFound = errors.New("api: object not found")
	// ErrTooLarge means the object is larger than a response may carry.
	ErrTooLarge = errors.New("api: object too large")
)

// S3API is the part of the S3 client S3Blobs reads with.
type S3API interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// Presigner signs download links.
type Presigner interface {
	PresignGetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.PresignOptions)) (*v4.PresignedHTTPRequest, error)
}

// S3Blobs reads stored mail from the mail bucket.
type S3Blobs struct {
	Client       S3API
	Presigner    Presigner
	Bucket       string
	MaxBodyBytes int64
}

// ReadParsed returns a parsed message (parsed/{id}.json), or ErrTooLarge
// when it is over MaxBodyBytes.
func (b S3Blobs) ReadParsed(ctx context.Context, key string) ([]byte, error) {
	out, err := b.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(b.Bucket), Key: aws.String(key)})
	var missing *types.NoSuchKey
	if errors.As(err, &missing) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if err != nil {
		return nil, fmt.Errorf("api: get %s: %w", key, err)
	}
	defer func() { _ = out.Body.Close() }()
	if aws.ToInt64(out.ContentLength) > b.MaxBodyBytes {
		return nil, fmt.Errorf("%w: %s", ErrTooLarge, key)
	}
	body, err := io.ReadAll(io.LimitReader(out.Body, b.MaxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("api: read %s: %w", key, err)
	}
	if int64(len(body)) > b.MaxBodyBytes {
		return nil, fmt.Errorf("%w: %s", ErrTooLarge, key)
	}
	return body, nil
}

// PresignDownload returns a short-lived link that downloads a raw message as
// an .eml attachment, so the browser never renders it.
func (b S3Blobs) PresignDownload(ctx context.Context, key string) (string, error) {
	req, err := b.Presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     aws.String(b.Bucket),
		Key:                        aws.String(key),
		ResponseContentType:        aws.String("message/rfc822"),
		ResponseContentDisposition: aws.String(`attachment; filename="message.eml"`),
	}, s3.WithPresignExpires(downloadTTL))
	if err != nil {
		return "", fmt.Errorf("api: presign %s: %w", key, err)
	}
	return req.URL, nil
}
