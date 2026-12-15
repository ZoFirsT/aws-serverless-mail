package outbound

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

type fakeS3 struct {
	puts []*s3.PutObjectInput
	body []byte
	err  error
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.puts = append(f.puts, in)
	f.body, _ = io.ReadAll(in.Body)
	return &s3.PutObjectOutput{}, nil
}

type fakeSQS struct {
	sent []*sqs.SendMessageInput
	err  error
}

func (f *fakeSQS) SendMessage(_ context.Context, in *sqs.SendMessageInput, _ ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.sent = append(f.sent, in)
	return &sqs.SendMessageOutput{}, nil
}

func TestQueueOutbox_StoresTheMessageThenQueuesItsJob(t *testing.T) {
	bucket, queue := &fakeS3{}, &fakeSQS{}
	outbox := QueueOutbox{S3: bucket, Bucket: "mail", SQS: queue, QueueURL: "https://sqs/outbound"}
	job := Job{ID: "01OUT", UserID: "u1", From: "a@b.co", Recipients: []string{"c@d.co"}, SubmittedAt: time.Unix(0, 0).UTC()}

	if err := outbox.Put(context.Background(), job, []byte("raw")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	put := bucket.puts[0]
	if aws.ToString(put.Bucket) != "mail" || aws.ToString(put.Key) != "outbound/01OUT" || string(bucket.body) != "raw" || aws.ToString(put.ContentType) != "message/rfc822" {
		t.Errorf("put = %+v, body %q", put, bucket.body)
	}
	var queued Job
	if err := json.Unmarshal([]byte(aws.ToString(queue.sent[0].MessageBody)), &queued); err != nil || queued.ID != "01OUT" || aws.ToString(queue.sent[0].QueueUrl) != "https://sqs/outbound" {
		t.Errorf("queued = %+v, %v", queued, err)
	}
}

func TestQueueOutbox_QueuesNothingWithoutTheMessage(t *testing.T) {
	queue := &fakeSQS{}
	outbox := QueueOutbox{S3: &fakeS3{err: errors.New("s3 down")}, SQS: queue}

	if err := outbox.Put(context.Background(), Job{ID: "01OUT"}, nil); err == nil || len(queue.sent) != 0 {
		t.Errorf("Put = %v with %d jobs queued; want an error and none", err, len(queue.sent))
	}
	if err := (QueueOutbox{S3: &fakeS3{}, SQS: &fakeSQS{err: errors.New("sqs down")}}).Put(context.Background(), Job{ID: "01OUT"}, nil); err == nil {
		t.Error("a failed queue send was not reported")
	}
}

type fakeSES struct {
	in  *ses.SendRawEmailInput
	err error
}

func (f *fakeSES) SendRawEmail(_ context.Context, in *ses.SendRawEmailInput, _ ...func(*ses.Options)) (*ses.SendRawEmailOutput, error) {
	f.in = in
	if f.err != nil {
		return nil, f.err
	}
	return &ses.SendRawEmailOutput{MessageId: aws.String("ses-1")}, nil
}

func TestSESMailer_SendsTheRawMessageToTheEnvelopeWithTheConfigurationSet(t *testing.T) {
	client := &fakeSES{}
	mailer := SESMailer{Client: client, ConfigurationSet: "aws-serverless-mail"}

	id, err := mailer.SendRaw(context.Background(), "a@b.co", []string{"c@d.co", "bcc@e.co"}, []byte("raw"))

	if err != nil || id != "ses-1" {
		t.Fatalf("SendRaw = %q, %v", id, err)
	}
	in := client.in
	if aws.ToString(in.Source) != "a@b.co" || strings.Join(in.Destinations, ",") != "c@d.co,bcc@e.co" ||
		string(in.RawMessage.Data) != "raw" || aws.ToString(in.ConfigurationSetName) != "aws-serverless-mail" {
		t.Errorf("SendRawEmail input = %+v", in)
	}
	if _, err := (SESMailer{Client: &fakeSES{err: errors.New("throttled")}}).SendRaw(context.Background(), "a@b.co", nil, nil); err == nil {
		t.Error("an SES failure was not reported")
	}
}

func TestHandler_RetriesFailuresAndDropsInvalidJobs(t *testing.T) {
	f := newSender(t, "alice@example.org")
	good, _ := json.Marshal(f.job)
	bad, _ := json.Marshal(Job{ID: "01OUT"})
	failing := Job{ID: "02OUT", UserID: "u-hello", From: "hello@company-a.com", Recipients: []string{"x@example.org"}}
	failingBody, _ := json.Marshal(failing)
	logs := &bytes.Buffer{}
	h := Handler{Sender: f.sender, Log: slog.New(slog.NewJSONHandler(logs, nil))}

	res, err := h.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{
		{MessageId: "m-good", Body: string(good)},
		{MessageId: "m-bad", Body: string(bad)},
		{MessageId: "m-junk", Body: "not json"},
		{MessageId: "m-fail", Body: string(failingBody)},
	}})

	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(res.BatchItemFailures) != 1 || res.BatchItemFailures[0].ItemIdentifier != "m-fail" {
		t.Errorf("failures = %+v, want only m-fail (its message is missing)", res.BatchItemFailures)
	}
	if strings.Count(logs.String(), "dropping invalid job") != 2 {
		t.Errorf("logs = %s, want two dropped jobs", logs)
	}
}

func TestHandler_ReturnsTheRestNearTheDeadline(t *testing.T) {
	f := newSender(t, "alice@example.org")
	h := Handler{Sender: f.sender, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Second))
	defer cancel()

	res, _ := h.Handle(ctx, events.SQSEvent{Records: []events.SQSMessage{{MessageId: "m1"}, {MessageId: "m2"}}})

	if len(res.BatchItemFailures) != 2 {
		t.Errorf("failures = %+v, want both returned", res.BatchItemFailures)
	}
}

func TestHandler_APanicFailsOnlyItsJob(t *testing.T) {
	h := Handler{Sender: &Sender{}, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	body, _ := json.Marshal(Job{ID: "01OUT", UserID: "u1", Recipients: []string{"a@b.co"}})

	res, err := h.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{{MessageId: "m1", Body: string(body)}}})

	if err != nil || len(res.BatchItemFailures) != 1 {
		t.Errorf("Handle = %+v, %v; want the job failed, not the batch", res, err)
	}
}
