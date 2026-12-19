package outbound

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/events"
)

// deadlineMargin is the time left at which the handler stops starting new
// jobs, so a timeout never fails the whole batch.
const deadlineMargin = 15 * time.Second

// Handler is the SQS-triggered sender. It reports only the jobs that failed,
// so SQS retries those (ReportBatchItemFailures); after the queue's max
// receives a failing job moves to the dead-letter queue, which is alarmed.
type Handler struct {
	Sender *Sender
	Log    *slog.Logger
	// MaxReceives is the queue's max receives: the sender gives up on that
	// one. At 0 it never gives up. A job handed back near the deadline on that
	// receive goes to the dead-letter queue without a report.
	MaxReceives int
}

// Handle sends one SQS batch.
func (h Handler) Handle(ctx context.Context, event events.SQSEvent) (events.SQSEventResponse, error) {
	var response events.SQSEventResponse
	fail := func(id string) {
		response.BatchItemFailures = append(response.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: id})
	}
	for i, record := range event.Records {
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < deadlineMargin {
			h.Log.Warn("near the Lambda deadline; returning the rest of the batch", "remaining", len(event.Records)-i)
			for _, rest := range event.Records[i:] {
				fail(rest.MessageId)
			}
			break
		}
		err := h.handleRecord(ctx, record)
		switch {
		case errors.Is(err, ErrInvalidJob):
			// Retrying cannot fix it: log for investigation and drop.
			h.Log.Error("dropping invalid job", "sqsMessageId", record.MessageId, "error", err)
		case err != nil:
			h.Log.Error("send failed", "sqsMessageId", record.MessageId, "error", err)
			fail(record.MessageId)
		}
	}
	return response, nil
}

// handleRecord isolates one job: a panic fails only that job.
func (h Handler) handleRecord(ctx context.Context, record events.SQSMessage) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("outbound: panic: %v", r)
		}
	}()
	var q queued
	if err := json.Unmarshal([]byte(record.Body), &q); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidJob, err)
	}
	return h.Sender.Send(ctx, q.ID, h.lastTry(record))
}

// lastTry tells whether the queue sets the job aside if this try fails. An
// unreadable count is not the last.
func (h Handler) lastTry(record events.SQSMessage) bool {
	received, err := strconv.Atoi(record.Attributes["ApproximateReceiveCount"])
	return err == nil && h.MaxReceives > 0 && received >= h.MaxReceives
}
