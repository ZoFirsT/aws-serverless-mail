package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/mail"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// Bounce reasons, named as in the SES SendBounce API.
const (
	ReasonDoesNotExist  = "DoesNotExist"
	ReasonExceededQuota = "ExceededQuota"
)

const unreadableSubject = "(unreadable message)"

// Mailboxes is the part of the store ingest needs.
type Mailboxes interface {
	routing.Directory
	WasIngested(ctx context.Context, sesMessageID string) (bool, error)
	MarkIngested(ctx context.Context, sesMessageID string) error
	Deliver(ctx context.Context, d store.Delivery) (store.Delivered, error)
}

// Objects reads and writes the S3 mail store.
type Objects interface {
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	PutJSON(ctx context.Context, key string, v any) error
	Delete(ctx context.Context, key string) error
}

// Bouncer sends a bounce (DSN) for recipients of a received message.
type Bouncer interface {
	Bounce(ctx context.Context, b Bounce) error
}

// Bounce asks SES to bounce a message it received.
type Bounce struct {
	SESMessageID string
	Sender       string
	Recipients   []BouncedRecipient
}

// BouncedRecipient is one recipient and the SES bounce type for it.
type BouncedRecipient struct {
	Email  string
	Reason string
}

// Processor handles one notification at a time. It is safe to run again for
// the same message: delivery is idempotent per mailbox.
type Processor struct {
	Mailboxes Mailboxes
	Objects   Objects
	Bouncer   Bouncer
	Log       *slog.Logger
}

// Process routes, stores and bounces one received message. Errors that may be
// transient are returned so SQS retries; the message is marked ingested only
// when everything it needs is done.
func (p *Processor) Process(ctx context.Context, n Notification) error {
	id, key := n.Mail.MessageID, n.Receipt.Action.ObjectKey
	log := p.Log.With("sesMessageId", id)
	if done, err := p.Mailboxes.WasIngested(ctx, id); err != nil || done {
		return err
	}
	decision, err := routing.Resolve(ctx, p.Mailboxes, n.Receipt.Recipients, n.Verdicts())
	if err != nil {
		return err
	}
	if decision.Drop {
		log.Warn("virus detected; message dropped")
		return p.discardAndMark(ctx, id, key)
	}

	bounces := recipients(decision.Bounce, ReasonDoesNotExist)
	if len(decision.Deliver) == 0 {
		p.bounce(ctx, n, bounces, log)
		return p.discardAndMark(ctx, id, key) // keep no copy of mail for nobody here
	}
	overQuota, err := p.deliver(ctx, n, decision.Deliver, log)
	if err != nil {
		return err
	}
	if n.Verdicts().ShouldBounce() {
		bounces = append(bounces, recipients(overQuota, ReasonExceededQuota)...)
	}
	p.bounce(ctx, n, bounces, log)
	return p.Mailboxes.MarkIngested(ctx, id)
}

// deliver parses the message once, saves the parsed form and stores a copy
// per target. It returns the addresses whose mailbox is full.
func (p *Processor) deliver(ctx context.Context, n Notification, targets []routing.Target, log *slog.Logger) ([]string, error) {
	id, key := n.Mail.MessageID, n.Receipt.Action.ObjectKey
	msg, size, err := p.parse(ctx, n, log)
	if err != nil {
		return nil, err
	}
	if err := p.Objects.PutJSON(ctx, "parsed/"+id+".json", msg); err != nil {
		return nil, fmt.Errorf("ingest: save parsed message: %w", err)
	}
	var overQuota []string
	for _, t := range targets {
		res, err := p.Mailboxes.Deliver(ctx, store.Delivery{
			UserID: t.UserID, Folder: t.Folder, SESMessageID: id, BlobKey: key,
			Size: size, InternalDate: n.receivedAt(), Message: msg,
		})
		switch {
		case errors.Is(err, store.ErrQuotaExceeded):
			overQuota = append(overQuota, t.Email)
		case errors.Is(err, store.ErrNoSuchUser):
			log.Error("address points to a user without state; skipped", "userId", t.UserID)
		case err != nil:
			return nil, fmt.Errorf("ingest: deliver to %s: %w", t.UserID, err)
		case res.Duplicate:
			log.Info("already delivered", "userId", t.UserID)
		}
	}
	return overQuota, nil
}

// parse reads and parses the raw message. A message that cannot be parsed is
// still delivered, with the subject and sender SES reported.
func (p *Processor) parse(ctx context.Context, n Notification, log *slog.Logger) (*mailparse.Message, int64, error) {
	body, size, err := p.Objects.Get(ctx, n.Receipt.Action.ObjectKey)
	if err != nil {
		return nil, 0, fmt.Errorf("ingest: read raw message: %w", err)
	}
	defer func() { _ = body.Close() }()
	msg, err := mailparse.Parse(body)
	if err != nil {
		log.Warn("message could not be parsed; delivering a placeholder", "error", err)
		return fallbackMessage(n, err), size, nil
	}
	if len(msg.Warnings) > 0 {
		log.Info("message parsed partly", "warnings", len(msg.Warnings))
	}
	return msg, size, nil
}

// bounce is best effort: SES only bounces messages received in the last day,
// and a failure must not undo the deliveries.
func (p *Processor) bounce(ctx context.Context, n Notification, list []BouncedRecipient, log *slog.Logger) {
	if len(list) == 0 {
		return
	}
	_, domain, _ := strings.Cut(list[0].Email, "@")
	b := Bounce{SESMessageID: n.Mail.MessageID, Sender: "MAILER-DAEMON@" + domain, Recipients: list}
	if err := p.Bouncer.Bounce(ctx, b); err != nil {
		log.Warn("bounce failed", "error", err, "recipients", len(list))
	}
}

func (p *Processor) discardAndMark(ctx context.Context, id, key string) error {
	if err := p.Objects.Delete(ctx, key); err != nil {
		return fmt.Errorf("ingest: delete raw message: %w", err)
	}
	return p.Mailboxes.MarkIngested(ctx, id)
}

func recipients(emails []string, reason string) []BouncedRecipient {
	out := make([]BouncedRecipient, 0, len(emails))
	for _, e := range emails {
		out = append(out, BouncedRecipient{Email: e, Reason: reason})
	}
	return out
}

// fallbackMessage stands in for a message the parser rejected; the raw
// message stays on S3 for download.
func fallbackMessage(n Notification, cause error) *mailparse.Message {
	msg := &mailparse.Message{
		Subject:  n.Mail.CommonHeaders.Subject,
		Snippet:  "This message could not be displayed. Download the original to read it.",
		Warnings: []string{cause.Error()},
	}
	if msg.Subject == "" {
		msg.Subject = unreadableSubject
	}
	if len(n.Mail.CommonHeaders.From) > 0 {
		if a, err := mail.ParseAddress(n.Mail.CommonHeaders.From[0]); err == nil {
			msg.From = []mailparse.Address{{Name: a.Name, Email: a.Address}}
		}
	}
	return msg
}
