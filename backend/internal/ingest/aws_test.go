package ingest

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	sestypes "github.com/aws/aws-sdk-go-v2/service/ses/types"
)

type fakeS3 struct {
	put      *s3.PutObjectInput
	deleted  *s3.DeleteObjectInput
	tagged   *s3.PutObjectTaggingInput
	untagged *s3.DeleteObjectTaggingInput
	err      error
	noLength bool
}

func (f *fakeS3) GetObject(_ context.Context, _ *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("raw")), ContentLength: aws.Int64(3)}
	if f.noLength {
		out.ContentLength = nil
	}
	return out, nil
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.put = in
	return &s3.PutObjectOutput{}, f.err
}

func (f *fakeS3) DeleteObject(_ context.Context, in *s3.DeleteObjectInput, _ ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	f.deleted = in
	return &s3.DeleteObjectOutput{}, f.err
}

func (f *fakeS3) PutObjectTagging(_ context.Context, in *s3.PutObjectTaggingInput, _ ...func(*s3.Options)) (*s3.PutObjectTaggingOutput, error) {
	f.tagged = in
	return &s3.PutObjectTaggingOutput{}, f.err
}

func (f *fakeS3) DeleteObjectTagging(_ context.Context, in *s3.DeleteObjectTaggingInput, _ ...func(*s3.Options)) (*s3.DeleteObjectTaggingOutput, error) {
	f.untagged = in
	return &s3.DeleteObjectTaggingOutput{}, f.err
}

func TestS3Objects_ReadWriteDelete(t *testing.T) {
	client := &fakeS3{}
	objects := S3Objects{Client: client, Bucket: "store"}
	ctx := context.Background()

	body, size, err := objects.Get(ctx, "inbound/x")
	if err != nil || size != 3 {
		t.Fatalf("Get = %d, %v", size, err)
	}
	if data, _ := io.ReadAll(body); string(data) != "raw" {
		t.Errorf("body = %q", data)
	}
	if err := objects.PutJSON(ctx, "parsed/x.json", map[string]string{"a": "b"}); err != nil {
		t.Fatalf("PutJSON: %v", err)
	}
	if aws.ToString(client.put.Key) != "parsed/x.json" || aws.ToString(client.put.ContentType) != "application/json" {
		t.Errorf("put = %+v", client.put)
	}
	if err := objects.Put(ctx, "dsn/x", []byte("raw"), "message/rfc822"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if aws.ToString(client.put.Key) != "dsn/x" || aws.ToString(client.put.ContentType) != "message/rfc822" {
		t.Errorf("put = %+v", client.put)
	}
	if err := objects.Delete(ctx, "inbound/x"); err != nil || aws.ToString(client.deleted.Key) != "inbound/x" {
		t.Errorf("Delete = %v, %+v", err, client.deleted)
	}
	if err := objects.MarkUnrouted(ctx, "inbound/x"); err != nil || aws.ToString(client.tagged.Tagging.TagSet[0].Key) != "unrouted" {
		t.Errorf("MarkUnrouted = %v, %+v", err, client.tagged)
	}
	if err := objects.ClearUnrouted(ctx, "inbound/x"); err != nil || aws.ToString(client.untagged.Key) != "inbound/x" {
		t.Errorf("ClearUnrouted = %v, %+v", err, client.untagged)
	}
	if _, _, err := (S3Objects{Client: &fakeS3{noLength: true}}).Get(ctx, "inbound/x"); err == nil {
		t.Error("Get without a content length returned nil error")
	}
}

func TestS3Objects_WrapErrors(t *testing.T) {
	cause := errors.New("access denied")
	objects := S3Objects{Client: &fakeS3{err: cause}, Bucket: "store"}
	ctx := context.Background()

	_, _, getErr := objects.Get(ctx, "k")
	putErr := objects.PutJSON(ctx, "k", 1)
	rawErr := objects.Put(ctx, "k", nil, "text/plain")
	deleteErr := objects.Delete(ctx, "k")
	tagErr := objects.MarkUnrouted(ctx, "k")
	untagErr := objects.ClearUnrouted(ctx, "k")
	encodeErr := S3Objects{Client: &fakeS3{}}.PutJSON(ctx, "k", make(chan int))

	for name, err := range map[string]error{"get": getErr, "put": putErr, "raw put": rawErr, "delete": deleteErr, "tag": tagErr, "untag": untagErr} {
		if !errors.Is(err, cause) {
			t.Errorf("%s error = %v, want it to wrap the S3 error", name, err)
		}
	}
	if encodeErr == nil {
		t.Error("PutJSON of an unencodable value returned nil")
	}
}

type fakeSES struct {
	in  *ses.SendBounceInput
	err error
}

func (f *fakeSES) SendBounce(_ context.Context, in *ses.SendBounceInput, _ ...func(*ses.Options)) (*ses.SendBounceOutput, error) {
	f.in = in
	return &ses.SendBounceOutput{}, f.err
}

func TestSESBouncer_SendsOneBounceForAllRecipients(t *testing.T) {
	client := &fakeSES{}
	bouncer := SESBouncer{Client: client}

	err := bouncer.Bounce(context.Background(), Bounce{
		SESMessageID: "ses-1", Sender: "MAILER-DAEMON@company-a.com",
		Recipients: []BouncedRecipient{
			{Email: "ghost@company-a.com", Reason: ReasonDoesNotExist},
			{Email: "full@company-a.com", Reason: ReasonExceededQuota},
		},
	})

	if err != nil {
		t.Fatalf("Bounce: %v", err)
	}
	if aws.ToString(client.in.OriginalMessageId) != "ses-1" || aws.ToString(client.in.BounceSender) != "MAILER-DAEMON@company-a.com" {
		t.Errorf("input = %+v", client.in)
	}
	want := []sestypes.BouncedRecipientInfo{
		{Recipient: aws.String("ghost@company-a.com"), BounceType: sestypes.BounceTypeDoesNotExist},
		{Recipient: aws.String("full@company-a.com"), BounceType: sestypes.BounceTypeExceededQuota},
	}
	if !reflect.DeepEqual(client.in.BouncedRecipientInfoList, want) {
		t.Errorf("recipients = %+v", client.in.BouncedRecipientInfoList)
	}
	if err := (SESBouncer{Client: &fakeSES{err: errors.New("too old")}}).Bounce(context.Background(), Bounce{}); err == nil {
		t.Error("SES error was not returned")
	}
}
