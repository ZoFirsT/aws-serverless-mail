package api

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type fakeS3 struct {
	body   string
	length *int64
	err    error
	keys   []string
}

func (f *fakeS3) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.keys = append(f.keys, aws.ToString(in.Bucket)+"/"+aws.ToString(in.Key))
	if f.err != nil {
		return nil, f.err
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(f.body)), ContentLength: f.length}, nil
}

type fakePresigner struct {
	in      *s3.GetObjectInput
	expires time.Duration
}

func (f *fakePresigner) PresignGetObject(_ context.Context, in *s3.GetObjectInput, opts ...func(*s3.PresignOptions)) (*v4.PresignedHTTPRequest, error) {
	f.in = in
	o := s3.PresignOptions{}
	for _, opt := range opts {
		opt(&o)
	}
	f.expires = o.Expires
	return &v4.PresignedHTTPRequest{URL: "https://bucket.example/" + aws.ToString(in.Key) + "?sig=x"}, nil
}

func TestS3Blobs_ReadParsed(t *testing.T) {
	client := &fakeS3{body: `{"text":"hi"}`, length: aws.Int64(13)}
	blobs := S3Blobs{Client: client, Bucket: "mail", MaxBodyBytes: 100}

	body, err := blobs.ReadParsed(context.Background(), "parsed/a.json")

	if err != nil || string(body) != `{"text":"hi"}` || client.keys[0] != "mail/parsed/a.json" {
		t.Errorf("ReadParsed = %q, %v from %v", body, err, client.keys)
	}
}

func TestS3Blobs_ReadParsed_TooLarge(t *testing.T) {
	for name, client := range map[string]*fakeS3{
		"declared length": {body: "x", length: aws.Int64(101)},
		"unknown length":  {body: strings.Repeat("x", 101)},
	} {
		t.Run(name, func(t *testing.T) {
			blobs := S3Blobs{Client: client, Bucket: "mail", MaxBodyBytes: 100}

			_, err := blobs.ReadParsed(context.Background(), "parsed/a.json")

			if !errors.Is(err, ErrTooLarge) {
				t.Errorf("error = %v, want ErrTooLarge", err)
			}
		})
	}
}

func TestS3Blobs_ReadParsed_Errors(t *testing.T) {
	missing := S3Blobs{Client: &fakeS3{err: &types.NoSuchKey{}}, Bucket: "mail", MaxBodyBytes: 100}
	broken := S3Blobs{Client: &fakeS3{err: errors.New("timeout")}, Bucket: "mail", MaxBodyBytes: 100}

	_, errMissing := missing.ReadParsed(context.Background(), "parsed/a.json")
	_, errBroken := broken.ReadParsed(context.Background(), "parsed/a.json")

	if !errors.Is(errMissing, ErrNotFound) {
		t.Errorf("missing object: %v, want ErrNotFound", errMissing)
	}
	if errBroken == nil || errors.Is(errBroken, ErrNotFound) {
		t.Errorf("broken read: %v, want the S3 error", errBroken)
	}
}

func TestS3Blobs_PresignDownload(t *testing.T) {
	presigner := &fakePresigner{}
	blobs := S3Blobs{Presigner: presigner, Bucket: "mail"}

	url, err := blobs.PresignDownload(context.Background(), "inbound/abc")

	if err != nil || url != "https://bucket.example/inbound/abc?sig=x" {
		t.Fatalf("PresignDownload = %q, %v", url, err)
	}
	if presigner.expires != downloadTTL || aws.ToString(presigner.in.Bucket) != "mail" {
		t.Errorf("presigned %v for %v, want %v in bucket mail", presigner.in, presigner.expires, downloadTTL)
	}
	if aws.ToString(presigner.in.ResponseContentType) != "message/rfc822" ||
		aws.ToString(presigner.in.ResponseContentDisposition) != `attachment; filename="message.eml"` {
		t.Errorf("response headers = %q, %q", aws.ToString(presigner.in.ResponseContentType), aws.ToString(presigner.in.ResponseContentDisposition))
	}
}
