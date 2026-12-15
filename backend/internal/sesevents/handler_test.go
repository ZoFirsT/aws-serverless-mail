package sesevents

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
	"github.com/aws/aws-sdk-go-v2/service/sns"
)

func body(t *testing.T, e Envelope) string {
	t.Helper()
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestHandler_RetriesWhatMayPassAndDropsTheRest(t *testing.T) {
	f := newFixture()
	logs := &bytes.Buffer{}
	h := Handler{Processor: f.p, Log: slog.New(slog.NewJSONHandler(logs, nil))}
	good := event(t, "Send", nil)
	early := event(t, "Delivery", map[string]any{"delivery": map[string]any{"recipients": []string{"carol@example.org"}}})
	early.Detail.Mail.Tags["outbound-id"] = []string{"01NEW"}
	foreign := event(t, "Send", nil)
	foreign.Source = "custom.app"

	res, err := h.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{
		{MessageId: "m-good", Body: body(t, good)},
		{MessageId: "m-early", Body: body(t, early)},
		{MessageId: "m-foreign", Body: body(t, foreign)},
		{MessageId: "m-junk", Body: "not json"},
	}})

	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(res.BatchItemFailures) != 1 || res.BatchItemFailures[0].ItemIdentifier != "m-early" {
		t.Errorf("failures = %+v, want only m-early", res.BatchItemFailures)
	}
	if strings.Count(logs.String(), "dropping event") != 2 {
		t.Errorf("logs = %s, want two dropped events", logs)
	}
	if f.store.totals.Sent != 2 {
		t.Errorf("sent counted = %d, want the good event's 2", f.store.totals.Sent)
	}
}

func TestHandler_ReturnsTheRestNearTheDeadlineAndIsolatesAPanic(t *testing.T) {
	h := Handler{Processor: &Processor{}, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Second))
	defer cancel()

	res, _ := h.Handle(ctx, events.SQSEvent{Records: []events.SQSMessage{{MessageId: "m1"}, {MessageId: "m2"}}})
	if len(res.BatchItemFailures) != 2 {
		t.Errorf("failures near the deadline = %+v, want both returned", res.BatchItemFailures)
	}

	// A Processor with no store panics on a well-formed event.
	res, err := h.Handle(context.Background(), events.SQSEvent{Records: []events.SQSMessage{{MessageId: "m1", Body: body(t, event(t, "Send", nil))}}})
	if err != nil || len(res.BatchItemFailures) != 1 {
		t.Errorf("Handle = %+v, %v; want the event failed, not the batch", res, err)
	}
}

type fakeSNS struct {
	in  *sns.PublishInput
	err error
}

func (f *fakeSNS) Publish(_ context.Context, in *sns.PublishInput, _ ...func(*sns.Options)) (*sns.PublishOutput, error) {
	f.in = in
	return &sns.PublishOutput{}, f.err
}

func TestSNSNotifier_PublishesToTheTopic(t *testing.T) {
	client := &fakeSNS{}
	n := SNSNotifier{Client: client, TopicARN: "arn:aws:sns:ap-southeast-1:000000000000:alarms"}

	if err := n.Notify(context.Background(), "subject", "body"); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if aws.ToString(client.in.TopicArn) != n.TopicARN || aws.ToString(client.in.Subject) != "subject" || aws.ToString(client.in.Message) != "body" {
		t.Errorf("publish = %+v", client.in)
	}

	long := strings.Repeat("x", 200)
	if err := n.Notify(context.Background(), long, "body"); err != nil || len(aws.ToString(client.in.Subject)) > maxSubjectBytes {
		t.Errorf("Notify of a long subject = %v, subject %d bytes", err, len(aws.ToString(client.in.Subject)))
	}
	cause := errors.New("denied")
	if err := (SNSNotifier{Client: &fakeSNS{err: cause}}).Notify(context.Background(), "s", "b"); !errors.Is(err, cause) {
		t.Errorf("Notify = %v, want it to wrap the SNS error", err)
	}
}
