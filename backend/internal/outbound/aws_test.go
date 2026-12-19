package outbound

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/smithy-go"
)

type fakeS3 struct {
	puts   []*s3.PutObjectInput
	bodies map[string][]byte
	err    error
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.bodies == nil {
		f.bodies = map[string][]byte{}
	}
	f.puts = append(f.puts, in)
	f.bodies[aws.ToString(in.Key)], _ = io.ReadAll(in.Body)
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

func TestQueueOutbox_StoresTheMessageAndEnvelopeThenQueuesOnlyTheID(t *testing.T) {
	bucket, queue := &fakeS3{}, &fakeSQS{}
	outbox := QueueOutbox{S3: bucket, Bucket: "mail", SQS: queue, QueueURL: "https://sqs/outbound"}
	job := Job{ID: "01OUT", UserID: "u1", From: "a@b.co", Recipients: []string{"c@d.co"}, SubmittedAt: time.Unix(0, 0).UTC()}

	if err := outbox.Put(context.Background(), job, []byte("raw")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	put := bucket.puts[0]
	if aws.ToString(put.Bucket) != "mail" || string(bucket.bodies["outbound/01OUT"]) != "raw" || aws.ToString(put.ContentType) != "message/rfc822" {
		t.Errorf("put = %+v, bodies %q", put, bucket.bodies)
	}
	var envelope Job
	if err := json.Unmarshal(bucket.bodies["envelopes/01OUT.json"], &envelope); err != nil || envelope.UserID != "u1" || envelope.Recipients[0] != "c@d.co" {
		t.Errorf("envelope = %+v, %v", envelope, err)
	}
	if body := aws.ToString(queue.sent[0].MessageBody); body != `{"id":"01OUT"}` || aws.ToString(queue.sent[0].QueueUrl) != "https://sqs/outbound" {
		t.Errorf("queued body = %s; want only the ID", body)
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
	in  *sesv2.SendEmailInput
	err error
}

func (f *fakeSES) SendEmail(_ context.Context, in *sesv2.SendEmailInput, _ ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error) {
	f.in = in
	if f.err != nil {
		return nil, f.err
	}
	return &sesv2.SendEmailOutput{MessageId: aws.String("ses-1")}, nil
}

// The API v2 sends raw messages up to 40 MB; v1's SendRawEmail stops at 10.
func TestSESMailer_SendsTheRawMessageToTheEnvelopeWithTheConfigurationSet(t *testing.T) {
	client := &fakeSES{}
	mailer := SESMailer{Client: client, ConfigurationSet: "aws-serverless-mail"}

	id, err := mailer.SendRaw(context.Background(), "01OUT", "a@b.co", []string{"c@d.co", "bcc@e.co"}, []byte("raw"))

	if err != nil || id != "ses-1" {
		t.Fatalf("SendRaw = %q, %v", id, err)
	}
	in := client.in
	if aws.ToString(in.FromEmailAddress) != "a@b.co" || in.Destination == nil ||
		strings.Join(in.Destination.ToAddresses, ",") != "c@d.co,bcc@e.co" || in.Content == nil || in.Content.Raw == nil ||
		string(in.Content.Raw.Data) != "raw" || aws.ToString(in.ConfigurationSetName) != "aws-serverless-mail" {
		t.Errorf("SendEmail input = %+v", in)
	}
	if len(in.EmailTags) != 1 || aws.ToString(in.EmailTags[0].Name) != OutboundIDTag || aws.ToString(in.EmailTags[0].Value) != "01OUT" {
		t.Errorf("tags = %+v, want the outbound ID, which the events find the message by", in.EmailTags)
	}
}

func TestSESMailer_KeepsOnlyTheErrorCodeAndMarksRefusals(t *testing.T) {
	cases := []struct {
		err       error
		want      string
		permanent bool
	}{
		{&smithy.GenericAPIError{Code: "MessageRejected", Message: "Email address is not verified: x@y.z"}, "MessageRejected", true},
		{&smithy.GenericAPIError{Code: "MailFromDomainNotVerifiedException", Message: "x@y.z"}, "MailFromDomainNotVerifiedException", true},
		{&smithy.GenericAPIError{Code: "BadRequestException", Message: "x@y.z"}, "BadRequestException", true},
		{&smithy.GenericAPIError{Code: "Throttling", Message: "slow down for x@y.z"}, "Throttling", false},
		{errors.New("dial tcp: x@y.z"), "request failed", false},
	}
	for _, tc := range cases {
		_, err := (SESMailer{Client: &fakeSES{err: tc.err}}).SendRaw(context.Background(), "01OUT", "a@b.co", nil, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "@") {
			t.Errorf("SendRaw error = %v, want %q and no address", err, tc.want)
		}
		if errors.Is(err, ErrRejected) != tc.permanent {
			t.Errorf("SendRaw(%s) permanent = %v, want %v", tc.want, errors.Is(err, ErrRejected), tc.permanent)
		}
	}
}

func TestHandler_RetriesFailuresAndDropsInvalidJobs(t *testing.T) {
	f := newSender(t, "alice@example.org")
	envelope, _ := json.Marshal(f.job)
	f.objects.blobs[envelopeKey("01OUT")] = envelope
	good, _ := json.Marshal(queued{ID: "01OUT"})
	bad, _ := json.Marshal(queued{ID: "../01OUT"})
	failingBody, _ := json.Marshal(queued{ID: "02OUT"})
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

func TestHandler_GivesUpOnlyOnTheLastReceive(t *testing.T) {
	for _, tc := range []struct {
		received    string
		maxReceives int
		retried     bool
	}{{"4", 5, true}, {"5", 5, false}, {"6", 5, false}, {"9", 0, true}, {"", 5, true}} {
		f := newSender(t, "alice@example.org")
		f.mailer.err = fmt.Errorf("%w: Throttling", errNotAccepted)
		envelope, _ := json.Marshal(f.job)
		f.objects.blobs[envelopeKey("01OUT")] = envelope
		body, _ := json.Marshal(queued{ID: "01OUT"})
		h := Handler{Sender: f.sender, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)), MaxReceives: tc.maxReceives}

		res, err := h.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{
			{MessageId: "m1", Body: string(body), Attributes: map[string]string{"ApproximateReceiveCount": tc.received}},
		}})

		if err != nil || (len(res.BatchItemFailures) == 1) != tc.retried {
			t.Errorf("receive %q of %d: %+v, %v; want retried %v", tc.received, tc.maxReceives, res, err, tc.retried)
		}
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
	body, _ := json.Marshal(queued{ID: "01OUT"})

	res, err := h.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{{MessageId: "m1", Body: string(body)}}})

	if err != nil || len(res.BatchItemFailures) != 1 {
		t.Errorf("Handle = %+v, %v; want the job failed, not the batch", res, err)
	}
}
