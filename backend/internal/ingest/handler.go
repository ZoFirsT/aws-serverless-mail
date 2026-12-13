package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/aws/aws-lambda-go/events"
)

// deadlineMargin is the time left at which the handler stops starting new
// records, so a timeout never fails the whole batch.
const deadlineMargin = 15 * time.Second

// Handler is the SQS-triggered Lambda entry point. It reports only the
// records that failed, so SQS retries those and deletes the rest
// (ReportBatchItemFailures); after the queue's max receives a failing record
// moves to the dead-letter queue.
type Handler struct {
	Processor *Processor
	Log       *slog.Logger
}

// Handle processes one SQS batch.
func (h Handler) Handle(ctx context.Context, event events.SQSEvent) (events.SQSEventResponse, error) {
	log := h.Log
	if log == nil {
		log = slog.Default()
	}
	var response events.SQSEventResponse
	for i, record := range event.Records {
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < deadlineMargin {
			log.Warn("near the Lambda deadline; returning the rest of the batch", "remaining", len(event.Records)-i)
			for _, rest := range event.Records[i:] {
				response.BatchItemFailures = append(response.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: rest.MessageId})
			}
			break
		}
		err := h.handleRecord(ctx, record)
		switch {
		case errors.Is(err, ErrInvalidNotification):
			// Retrying cannot fix it: log for investigation and drop.
			log.Error("dropping invalid notification", "sqsMessageId", record.MessageId, "error", err)
		case err != nil:
			log.Error("ingest failed", "sqsMessageId", record.MessageId, "error", err)
			response.BatchItemFailures = append(response.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: record.MessageId})
		}
	}
	return response, nil
}

// handleRecord isolates one record: a panic fails only that record.
func (h Handler) handleRecord(ctx context.Context, record events.SQSMessage) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("ingest: panic: %v", r)
		}
	}()
	n, err := ParseNotification(record.Body)
	if err != nil {
		return err
	}
	return h.Processor.Process(ctx, n)
}
