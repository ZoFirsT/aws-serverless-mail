package ingest

import (
	"context"
	"log/slog"

	"github.com/aws/aws-lambda-go/events"
)

// Handler is the SQS-triggered Lambda entry point. It reports only the
// records that failed, so SQS retries those and the rest are deleted
// (ReportBatchItemFailures). After the queue's max receives, a failing record
// moves to the dead-letter queue.
type Handler struct {
	Processor *Processor
	Log       *slog.Logger
}

// Handle processes one SQS batch.
func (h Handler) Handle(ctx context.Context, event events.SQSEvent) (events.SQSEventResponse, error) {
	var response events.SQSEventResponse
	for _, record := range event.Records {
		if err := h.handleRecord(ctx, record); err != nil {
			h.Log.Error("ingest failed", "sqsMessageId", record.MessageId, "error", err)
			response.BatchItemFailures = append(response.BatchItemFailures,
				events.SQSBatchItemFailure{ItemIdentifier: record.MessageId})
		}
	}
	return response, nil
}

func (h Handler) handleRecord(ctx context.Context, record events.SQSMessage) error {
	n, err := ParseNotification(record.Body)
	if err != nil {
		return err
	}
	return h.Processor.Process(ctx, n)
}
