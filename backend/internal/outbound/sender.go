package outbound

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// OutboxPrefix is where queued messages wait in the mail bucket. They stay:
// the copies in the sender's Sent folder and in local mailboxes point at them.
const OutboxPrefix = "outbound/"

const (
	// sentFolder holds the sender's copy; sentCopy keeps it apart from a
	// copy of the same message delivered to the sender's own inbox.
	sentFolder routing.Folder = "sent"
	sentCopy   string         = "sent"
	// maxRawBytes matches the largest message the reader parses.
	maxRawBytes = 40 << 20
)

// ErrInvalidJob means a queued job cannot be trusted; it is not retried.
var ErrInvalidJob = errors.New("outbound: invalid job")

var jobIDPattern = regexp.MustCompile(`^[0-9A-Za-z]{1,64}$`)

// Mailboxes is what the sender needs from the store.
type Mailboxes interface {
	routing.Directory
	Deliver(ctx context.Context, d store.Delivery) (store.Delivered, error)
	SentAs(ctx context.Context, id string) (string, error)
	MarkSent(ctx context.Context, id, sesMessageID string) error
}

// Objects reads queued messages and saves their parsed form.
type Objects interface {
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	PutJSON(ctx context.Context, key string, v any) error
}

// Mailer hands a raw message to SES for the given envelope.
type Mailer interface {
	SendRaw(ctx context.Context, from string, to []string, raw []byte) (sesMessageID string, err error)
}

// Sender delivers queued messages. It is safe to run again for the same job:
// deliveries are once per mailbox, and SES gets a message once.
type Sender struct {
	Mailboxes Mailboxes
	Objects   Objects
	Mailer    Mailer
	Log       *slog.Logger
}

// clean are the verdicts of mail we built ourselves.
var clean = routing.Verdicts{
	SPF: routing.VerdictPass, DKIM: routing.VerdictPass, DMARC: routing.VerdictPass,
	Spam: routing.VerdictPass, Virus: routing.VerdictPass,
}

// Send delivers one job: local recipients straight to their mailboxes,
// everyone else through SES, then the sender's Sent copy. Errors that may be
// transient are returned so the queue retries.
func (s *Sender) Send(ctx context.Context, job Job) error {
	if err := job.check(); err != nil {
		return err
	}
	log := s.Log.With("outboundId", job.ID, "userId", job.UserID)
	raw, msg, err := s.read(ctx, job.ID)
	if err != nil {
		return err
	}
	local, external, err := s.split(ctx, job.Recipients)
	if err != nil {
		return err
	}
	delivery := store.Delivery{
		SESMessageID: job.ID, BlobKey: OutboxPrefix + job.ID, Size: int64(len(raw)),
		InternalDate: job.SubmittedAt, Message: msg,
	}
	undeliverable, full, err := s.deliverLocal(ctx, local, delivery)
	if err != nil {
		return err
	}
	if err := s.sendExternal(ctx, job, external, raw); err != nil {
		return err
	}
	if err := s.keepSentCopy(ctx, job, delivery, log); err != nil {
		return err
	}
	log.Info("message sent", "local", len(local)-undeliverable-full, "external", len(external),
		"undeliverable", undeliverable, "full", full)
	return nil
}

func (j Job) check() error {
	switch {
	case !jobIDPattern.MatchString(j.ID):
		return fmt.Errorf("%w: bad id", ErrInvalidJob)
	case j.UserID == "" || strings.Contains(j.UserID, "#"):
		return fmt.Errorf("%w: bad user", ErrInvalidJob)
	case len(j.Recipients) == 0 || len(j.Recipients) > MaxRecipients:
		return fmt.Errorf("%w: %d recipients", ErrInvalidJob, len(j.Recipients))
	}
	return nil
}

// read loads the queued message and saves its parsed form, which the readers
// of every copy use.
func (s *Sender) read(ctx context.Context, id string) ([]byte, *mailparse.Message, error) {
	body, _, err := s.Objects.Get(ctx, OutboxPrefix+id)
	if err != nil {
		return nil, nil, fmt.Errorf("outbound: read message %s: %w", id, err)
	}
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(body, maxRawBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("outbound: read message %s: %w", id, err)
	}
	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, fmt.Errorf("outbound: parse message %s: %w", id, err)
	}
	if err := s.Objects.PutJSON(ctx, "parsed/"+id+".json", msg); err != nil {
		return nil, nil, fmt.Errorf("outbound: save parsed message %s: %w", id, err)
	}
	return raw, msg, nil
}

// split separates recipients on domains hosted here, which never go through
// SES, from everyone else.
func (s *Sender) split(ctx context.Context, recipients []string) (local, external []string, err error) {
	for _, rcpt := range recipients {
		_, domain, _ := strings.Cut(rcpt, "@")
		hosted, err := s.Mailboxes.GetDomain(ctx, domain)
		if err != nil {
			return nil, nil, fmt.Errorf("outbound: look up recipient domain: %w", err)
		}
		if hosted != nil {
			local = append(local, rcpt)
		} else {
			external = append(external, rcpt)
		}
	}
	return local, external, nil
}

// deliverLocal stores a copy per local mailbox, through the same routing as
// inbound mail. It returns how many recipients have no mailbox here and how
// many mailboxes are full; telling the sender is #20's (DSN).
func (s *Sender) deliverLocal(ctx context.Context, recipients []string, d store.Delivery) (undeliverable, full int, err error) {
	if len(recipients) == 0 {
		return 0, 0, nil
	}
	decision, err := routing.Resolve(ctx, s.Mailboxes, recipients, clean)
	if err != nil {
		return 0, 0, fmt.Errorf("outbound: route local recipients: %w", err)
	}
	for _, t := range decision.Deliver {
		target := d
		target.UserID, target.Folder = t.UserID, t.Folder
		_, err := s.Mailboxes.Deliver(ctx, target)
		switch {
		case errors.Is(err, store.ErrQuotaExceeded):
			full++
		case err != nil:
			return 0, 0, fmt.Errorf("outbound: deliver to user %s: %w", t.UserID, err)
		}
	}
	return len(decision.Bounce), full, nil
}

func (s *Sender) sendExternal(ctx context.Context, job Job, recipients []string, raw []byte) error {
	if len(recipients) == 0 {
		return nil
	}
	done, err := s.Mailboxes.SentAs(ctx, job.ID)
	if err != nil || done != "" {
		return err
	}
	sesID, err := s.Mailer.SendRaw(ctx, job.From, recipients, raw)
	if err != nil {
		return fmt.Errorf("outbound: send %s through SES: %w", job.ID, err)
	}
	return s.Mailboxes.MarkSent(ctx, job.ID, sesID)
}

// keepSentCopy stores the sender's copy, read. A full mailbox does not undo
// a message already sent.
func (s *Sender) keepSentCopy(ctx context.Context, job Job, d store.Delivery, log *slog.Logger) error {
	d.UserID, d.Folder, d.Seen, d.Copy = job.UserID, sentFolder, true, sentCopy
	_, err := s.Mailboxes.Deliver(ctx, d)
	if errors.Is(err, store.ErrQuotaExceeded) {
		log.Warn("sender's mailbox is full; no Sent copy kept")
		return nil
	}
	if err != nil {
		return fmt.Errorf("outbound: keep Sent copy of %s: %w", job.ID, err)
	}
	return nil
}
