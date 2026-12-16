package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/autoreply"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/forwarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/metrics"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// Bounce reasons, named as in the SES SendBounce API.
const (
	ReasonDoesNotExist  = "DoesNotExist"
	ReasonExceededQuota = "ExceededQuota"
)

const (
	unreadableSubject = "(unreadable message)"
	maxSubjectBytes   = 1024
)

// Mailboxes is the part of the store ingest needs.
type Mailboxes interface {
	routing.Directory
	WasIngested(ctx context.Context, sesMessageID string) (bool, error)
	MarkIngested(ctx context.Context, sesMessageID string) error
	Deliver(ctx context.Context, d store.Delivery) (store.Delivered, error)
	ClaimBounce(ctx context.Context, sesMessageID string) (bool, error)
}

// Objects reads and writes the S3 mail store. Unrouted objects (mail for no
// mailbox here) are tagged so the bucket lifecycle expires them; they are not
// deleted, because a retry might still deliver them.
type Objects interface {
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	PutJSON(ctx context.Context, key string, v any) error
	Delete(ctx context.Context, key string) error
	MarkUnrouted(ctx context.Context, key string) error
	ClearUnrouted(ctx context.Context, key string) error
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

// Replies answers a delivered message for a user who is away (#23).
type Replies interface {
	Respond(ctx context.Context, userID string, in autoreply.Incoming) (autoreply.Outcome, error)
}

// Forwards sends a copy of a delivered message to the user's verified
// outside address (#23).
type Forwards interface {
	Forward(ctx context.Context, userID string, in forwarding.Incoming) (forwarding.Outcome, error)
}

// Processor handles one notification at a time. It is safe to run again for
// the same message: delivery is idempotent per mailbox and a bounce is claimed
// once. Bucket and Prefix pin which objects a notification may refer to.
type Processor struct {
	Mailboxes Mailboxes
	Objects   Objects
	Bouncer   Bouncer
	// Replies, when set, is offered each new Inbox delivery.
	Replies Replies
	// Forwards, when set, is offered each new Inbox delivery too.
	Forwards Forwards
	Log      *slog.Logger
	Bucket   string
	Prefix   string
}

// Process routes, stores and bounces one received message. Errors that may be
// transient are returned so SQS retries; the message is marked ingested only
// when everything it needs is done.
func (p *Processor) Process(ctx context.Context, n Notification) error {
	if err := p.checkObject(n); err != nil {
		return err
	}
	id, key := n.Mail.MessageID, n.Receipt.Action.ObjectKey
	log := p.Log.With("sesMessageId", id)
	done, err := p.Mailboxes.WasIngested(ctx, id)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	decision, err := routing.Resolve(ctx, p.Mailboxes, n.Receipt.Recipients, n.Verdicts())
	if err != nil {
		return err
	}
	if decision.Drop {
		// The virus verdict is fixed for this message, so deleting is retry-safe.
		log.Warn("virus detected; message dropped")
		if err := p.Objects.Delete(ctx, key); err != nil {
			return fmt.Errorf("ingest: delete infected message: %w", err)
		}
		return p.markIngested(ctx, id, log, metrics.Count("MessagesDropped", 1))
	}

	bounces := recipients(decision.Bounce, ReasonDoesNotExist)
	if len(decision.Deliver) == 0 {
		if err := p.Objects.MarkUnrouted(ctx, key); err != nil {
			return fmt.Errorf("ingest: tag unrouted message: %w", err)
		}
		log.Info("no local mailbox; raw message tagged for expiry", "bounces", len(bounces))
		p.bounce(ctx, id, bounces, log)
		return p.markIngested(ctx, id, log, metrics.Count("MessagesUnrouted", 1), metrics.Count("Bounces", len(bounces)))
	}
	if err := p.Objects.ClearUnrouted(ctx, key); err != nil {
		return fmt.Errorf("ingest: untag message: %w", err)
	}
	overQuota, err := p.deliver(ctx, n, decision.Deliver, log)
	if err != nil {
		return err
	}
	if n.Verdicts().ShouldBounce() {
		bounces = append(bounces, recipients(overQuota, ReasonExceededQuota)...)
	}
	log.Info("message stored", "folder", decision.Deliver[0].Folder,
		"mailboxes", len(decision.Deliver)-len(overQuota), "full", len(overQuota), "bounces", len(bounces))
	p.bounce(ctx, id, bounces, log)
	return p.markIngested(ctx, id, log, metrics.Count("MessagesStored", 1),
		metrics.Count("MailboxDeliveries", len(decision.Deliver)-len(overQuota)),
		metrics.Count("MailboxesFull", len(overQuota)), metrics.Count("Bounces", len(bounces)))
}

// markIngested marks the message done, then counts it: a message retried
// after a failure before the mark is counted once, when it is done.
func (p *Processor) markIngested(ctx context.Context, id string, log *slog.Logger, counts ...metrics.Value) error {
	if err := p.Mailboxes.MarkIngested(ctx, id); err != nil {
		return err
	}
	metrics.Emit(ctx, log, "Ingest", counts...)
	return nil
}

// checkObject rejects a notification that points anywhere but this message's
// own raw object, so a forged queue message cannot read or tag other mail.
func (p *Processor) checkObject(n Notification) error {
	action := n.Receipt.Action
	if action.BucketName != p.Bucket || action.ObjectKey != p.Prefix+n.Mail.MessageID {
		return fmt.Errorf("%w: object is not %s%s in the mail store", ErrInvalidNotification, p.Prefix, n.Mail.MessageID)
	}
	return nil
}

// deliver parses the message once, saves the parsed form and stores a copy
// per target. It returns the envelope recipients whose mailbox is full.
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
			overQuota = append(overQuota, t.Recipient)
		case err != nil:
			// Includes ErrNoSuchUser: retried, then dead-lettered and alarmed.
			return nil, fmt.Errorf("ingest: deliver to user %s: %w", t.UserID, err)
		case res.Duplicate:
			log.Info("already delivered", "userId", t.UserID)
		default:
			p.offerReply(ctx, n, t, msg, log)
			p.offerForward(ctx, n, t, msg, log)
		}
	}
	return overQuota, nil
}

// parse reads and parses the raw message. A failed read is returned for a
// retry; a message the parser rejects is still delivered as a placeholder.
func (p *Processor) parse(ctx context.Context, n Notification, log *slog.Logger) (*mailparse.Message, int64, error) {
	body, size, err := p.Objects.Get(ctx, n.Receipt.Action.ObjectKey)
	if err != nil {
		return nil, 0, fmt.Errorf("ingest: read raw message: %w", err)
	}
	defer func() { _ = body.Close() }()
	tracked := &trackingReader{r: body}
	msg, err := mailparse.Parse(tracked)
	if tracked.err != nil {
		return nil, 0, fmt.Errorf("ingest: read raw message: %w", tracked.err)
	}
	if err != nil {
		log.Warn("message could not be parsed; delivering a placeholder")
		return fallbackMessage(n, err), size, nil
	}
	if len(msg.Warnings) > 0 {
		log.Info("message parsed partly", "warnings", len(msg.Warnings))
	}
	return msg, size, nil
}

// bounce sends at most one bounce per message, one SendBounce per recipient
// domain with that domain's MAILER-DAEMON. It is best effort: SES only bounces
// mail received in the last day, and a failure must not undo the deliveries.
func (p *Processor) bounce(ctx context.Context, id string, list []BouncedRecipient, log *slog.Logger) {
	if len(list) == 0 {
		return
	}
	claimed, err := p.Mailboxes.ClaimBounce(ctx, id)
	if err != nil || !claimed {
		if err != nil {
			log.Warn("bounce skipped: claim failed", "error", err)
		}
		return
	}
	var domains []string
	byDomain := map[string][]BouncedRecipient{}
	for _, r := range list {
		_, domain, _ := strings.Cut(r.Email, "@")
		if _, seen := byDomain[domain]; !seen {
			domains = append(domains, domain)
		}
		byDomain[domain] = append(byDomain[domain], r)
	}
	for _, domain := range domains {
		b := Bounce{SESMessageID: id, Sender: "MAILER-DAEMON@" + domain, Recipients: byDomain[domain]}
		if err := p.Bouncer.Bounce(ctx, b); err != nil {
			log.Warn("bounce failed", "domain", domain, "recipients", len(b.Recipients), "error", err)
		}
	}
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
	warning := "message could not be parsed"
	if errors.Is(cause, mailparse.ErrTooComplex) {
		warning = "message is too complex to parse safely"
	}
	msg := &mailparse.Message{
		Subject:  truncate(strings.TrimSpace(n.Mail.CommonHeaders.Subject), maxSubjectBytes),
		Snippet:  "This message could not be displayed. Download the original to read it.",
		Warnings: []string{warning},
	}
	if msg.Subject == "" {
		msg.Subject = unreadableSubject
	}
	if len(n.Mail.CommonHeaders.From) > 0 {
		if a, err := mail.ParseAddress(n.Mail.CommonHeaders.From[0]); err == nil {
			msg.From = []mailparse.Address{{Name: truncate(a.Name, maxSubjectBytes), Email: truncate(a.Address, maxSubjectBytes)}}
		}
	}
	return msg
}

// trackingReader remembers the first read error from S3, so a dropped
// connection is retried instead of being mistaken for a malformed message.
type trackingReader struct {
	r   io.Reader
	err error
}

func (t *trackingReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && t.err == nil {
		t.err = err
	}
	return n, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// offerReply asks for an automatic reply to a new Inbox delivery. A failure
// is only logged: the message is stored, and a retry would not deliver it
// again to ask once more.
func (p *Processor) offerReply(ctx context.Context, n Notification, t routing.Target, msg *mailparse.Message, log *slog.Logger) {
	if p.Replies == nil || t.Folder != routing.FolderInbox {
		return
	}
	outcome, err := p.Replies.Respond(ctx, t.UserID, autoreply.Incoming{
		Recipient: t.Recipient, Folder: t.Folder, ReturnPath: returnPath(n.Mail.Source),
		Verdicts: n.Verdicts(), Message: msg,
	})
	if err != nil {
		log.Warn("automatic reply failed", "userId", t.UserID, "error", err.Error())
		return
	}
	if outcome == autoreply.Sent {
		log.Info("automatic reply queued", "userId", t.UserID)
	} else if outcome != autoreply.Off {
		log.Info("no automatic reply", "userId", t.UserID, "reason", string(outcome))
	}
	if outcome == autoreply.Sent {
		metrics.Emit(ctx, log, "Ingest", metrics.Count("AutoReplies", 1))
	}
}

// offerForward asks for a copy of a new Inbox delivery for the user's
// outside address. As with a reply, a failure is only logged.
func (p *Processor) offerForward(ctx context.Context, n Notification, t routing.Target, msg *mailparse.Message, log *slog.Logger) {
	if p.Forwards == nil || t.Folder != routing.FolderInbox {
		return
	}
	outcome, err := p.Forwards.Forward(ctx, t.UserID, forwarding.Incoming{
		Mailbox: t.Email, Folder: t.Folder, Verdicts: n.Verdicts(), Message: msg,
		RawKey: n.Receipt.Action.ObjectKey, SESMessageID: n.Mail.MessageID,
	})
	switch {
	case err != nil:
		log.Warn("forwarding failed", "userId", t.UserID, "error", err.Error())
		metrics.Emit(ctx, log, "Ingest", metrics.Count("ForwardFailures", 1))
	case outcome == forwarding.Sent:
		log.Info("copy queued for forwarding", "userId", t.UserID)
		metrics.Emit(ctx, log, "Ingest", metrics.Count("Forwards", 1))
	case outcome != forwarding.Off:
		log.Info("not forwarded", "userId", t.UserID, "reason", string(outcome))
	}
}

// returnPath is the envelope sender, or "" for a null sender (<>).
func returnPath(source string) string {
	source = strings.TrimSpace(source)
	if source == "<>" {
		return ""
	}
	return strings.Trim(source, "<>")
}
