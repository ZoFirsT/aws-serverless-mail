package sesevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/aws/aws-lambda-go/events"
)

// deadlineMargin is the time left at which the handler stops starting new
// events, so a timeout never fails the whole batch.
const deadlineMargin = 10 * time.Second

// Handler takes SES events from the SQS queue EventBridge feeds. It reports
// only the events that failed, so SQS retries those (ReportBatchItemFailures);
// after the queue's max receives one moves to the dead-letter queue, which is
// alarmed. Events it cannot trust are logged and dropped.
type Handler struct {
	Processor *Processor
	Log       *slog.Logger
}

// Handle processes one SQS batch.
func (h Handler) Handle(ctx context.Context, event events.SQSEvent) (events.SQSEventResponse, error) {
	var response events.SQSEventResponse
	fail := func(id string) {
		response.BatchItemFailures = append(response.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: id})
	}
	log := h.Log
	if log == nil {
		log = slog.Default()
	}
	for i, record := range event.Records {
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < deadlineMargin {
			log.Warn("near the Lambda deadline; returning the rest of the batch", "remaining", len(event.Records)-i)
			for _, rest := range event.Records[i:] {
				fail(rest.MessageId)
			}
			break
		}
		err := h.handleRecord(ctx, record)
		switch {
		case errors.Is(err, ErrInvalidEvent):
			log.Warn("dropping event", "sqsMessageId", record.MessageId, "error", err)
		case errors.Is(err, ErrNotYet):
			log.Info("event waits for the sender", "sqsMessageId", record.MessageId)
			fail(record.MessageId)
		case err != nil:
			log.Error("event failed", "sqsMessageId", record.MessageId, "error", err)
			fail(record.MessageId)
		}
	}
	return response, nil
}

// handleRecord isolates one event: a panic fails only that event.
func (h Handler) handleRecord(ctx context.Context, record events.SQSMessage) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("sesevents: panic: %v", r)
		}
	}()
	var e Envelope
	if err := json.Unmarshal([]byte(record.Body), &e); err != nil {
		// The decoder's message can quote the body, which is not ours.
		return fmt.Errorf("%w: unreadable body", ErrInvalidEvent)
	}
	return h.Processor.Process(ctx, e)
}
