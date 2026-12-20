package outbound

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/metrics"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// OutboxPrefix is where queued messages wait in the mail bucket. They stay:
// the copies in the sender's Sent folder and in local mailboxes point at them.
const OutboxPrefix = "outbound/"

// EnvelopePrefix holds each queued message's envelope, Bcc included. It is
// apart from the outbox so that readers of a message's original, who may
// download outbound/*, can never read who else got it.
const EnvelopePrefix = "envelopes/"

const (
	// sentFolder holds the sender's copy; store.SentCopyName keeps it apart
	// from a copy of the same message delivered to the sender's own inbox.
	sentFolder routing.Folder = "sent"
	// maxRawBytes matches the largest message the reader parses.
	maxRawBytes      = 40 << 20
	maxEnvelopeBytes = 64 << 10
	markSentAttempts = 4
	markSentBackoff  = 100 * time.Millisecond
)

// Errors that end a job without a retry.
var (
	// errNotAccepted means SES answered that it did not take the message, for
	// now. A request without an answer is another error: SES may have it. (It
	// may also have it from an earlier try whose SNT# marker could not be
	// written; that is rare enough to accept a wrong report.)
	errNotAccepted = errors.New("ses send email")
	// ErrInvalidJob means a queued job cannot be trusted or no longer may be
	// sent; it is logged and dropped.
	ErrInvalidJob = errors.New("outbound: invalid job")
	// ErrRejected means SES refused the message for good.
	ErrRejected = errors.New("outbound: SES rejected the message")
)

var jobIDPattern = regexp.MustCompile(`^[0-9A-Za-z]{1,64}$`)

// queued is the queue message: only an ID. The envelope is in the bucket.
type queued struct {
	ID string `json:"id"`
}

func envelopeKey(id string) string {
	return EnvelopePrefix + id + ".json"
}

// Mailboxes is what the sender needs from the store.
type Mailboxes interface {
	routing.Directory
	Deliver(ctx context.Context, d store.Delivery) (store.Delivered, error)
	SentAs(ctx context.Context, id string) (string, error)
	MarkSent(ctx context.Context, r store.SentRecord) error
}

// Objects reads queued messages and saves their parsed form.
type Objects interface {
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	ReportObjects
}

// Mailer hands a raw message to SES for the given envelope. id is the
// outbound ID, which SES's events of the message carry back (#20).
type Mailer interface {
	SendRaw(ctx context.Context, id, from string, to []string, raw []byte) (sesMessageID string, err error)
}

// Sender delivers queued messages. It is safe to run again for the same job:
// deliveries are once per mailbox, and SES gets a message once, except in
// the moment between SES taking it and the SNT# marker being written, which
// a crash can make SES take twice (at-least-once).
type Sender struct {
	Mailboxes Mailboxes
	Objects   Objects
	Mailer    Mailer
	// Forwardings, when set, checks a forward job against the user's
	// verified address; without it, forward jobs are refused.
	Forwardings Forwardings
	// Arrivals, when set, is offered each new local Inbox delivery, as
	// ingest offers mail from outside: automatic replies and forwarding.
	Arrivals Arrivals
	Log      *slog.Logger
}

// Arrivals takes a message the sender stored in a local Inbox (#23). An error
// asks for the same offer again later.
type Arrivals interface {
	Offer(ctx context.Context, a routing.Arrival, log *slog.Logger) error
}

// Forwardings reads where a user forwards their mail (#23).
type Forwardings interface {
	GetForwarding(ctx context.Context, userID string) (store.Forwarding, error)
}

// clean are the verdicts of mail we built ourselves.
var clean = routing.Verdicts{
	SPF: routing.VerdictPass, DKIM: routing.VerdictPass, DMARC: routing.VerdictPass,
	Spam: routing.VerdictPass, Virus: routing.VerdictPass,
}

type outcome struct {
	local, undeliverable, full int
	rejected                   string
	gaveUp                     bool
	// failures are the recipients the sender knows the message did not
	// reach: local ones, and remote ones when SES refused it outright.
	failures []Failure
	// notForwarded is set when a local copy could not be queued for its
	// user's forwarding address. The job runs again for it, once the rest of
	// its work is done; what is done stays done once.
	notForwarded error
}

// RFC 3463 statuses of local recipients the sender cannot reach.
const (
	statusNoMailbox   = "5.1.1"
	statusMailboxFull = "5.2.2"
	statusRefused     = "5.7.1"
	// statusGaveUp: tried until the last receive (RFC 3463, delivery time expired).
	statusGaveUp = "4.4.7"
	// senderReportSuffix names the one report of the failures the sender found.
	senderReportSuffix = "-sender"
)

func (o *outcome) fail(recipient, status, why string) {
	for _, f := range o.failures {
		if f.Recipient == recipient {
			return
		}
	}
	o.failures = append(o.failures, Failure{Recipient: recipient, Status: status, Diagnostic: why})
}

// Send delivers one queued message: local recipients straight to their
// mailboxes, everyone else through SES, then the sender's Sent copy. It
// checks the job again, since a domain may have been suspended since it was
// queued. Errors that may be transient are returned so the queue retries. On
// the last try, after which the queue would set the job aside, a message SES
// still does not take is reported to its sender instead.
func (s *Sender) Send(ctx context.Context, id string, lastTry bool) error {
	if !jobIDPattern.MatchString(id) {
		return fmt.Errorf("%w: bad id", ErrInvalidJob)
	}
	log := s.logger().With("outboundId", id)
	job, err := s.envelope(ctx, id)
	if err != nil {
		return err
	}
	log = log.With("userId", job.UserID)
	raw, msg, err := s.read(ctx, id)
	if err != nil {
		return err
	}
	if err := s.trust(ctx, job, msg); err != nil {
		if errors.Is(err, ErrDomainNotActive) && !job.generated() {
			if reportErr := s.reportRefusal(ctx, job, raw, msg, err, log); reportErr != nil {
				return reportErr
			}
		}
		return err
	}
	res, err := s.deliver(ctx, job, raw, msg, lastTry, log)
	if err != nil {
		return err
	}
	if res.rejected != "" {
		log.Warn("SES refused the message", "sesError", res.rejected)
	}
	if res.notForwarded != nil {
		return fmt.Errorf("outbound: %s was delivered, but a copy not forwarded: %w", id, res.notForwarded)
	}
	log.Info("message sent", "localCopies", res.local, "undeliverable", res.undeliverable, "full", res.full)
	rejected, gaveUp := 0, 0
	if res.rejected != "" {
		rejected = 1
	}
	if res.gaveUp {
		gaveUp = 1
	}
	metrics.Emit(ctx, log, "Sender", metrics.Count("MessagesSent", 1), metrics.Count("LocalCopies", res.local),
		metrics.Count("Undeliverable", res.undeliverable+res.full), metrics.Count("SESRejected", rejected), metrics.Count("GaveUp", gaveUp))
	return nil
}

func (s *Sender) logger() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

// reportRefusal tells the user that a message they queued will not go out,
// because their domain was suspended or its sending paused meanwhile. The
// Sent copy keeps what they wrote. A From the user may not use gets neither:
// the job may not be theirs.
func (s *Sender) reportRefusal(ctx context.Context, job Job, raw []byte, msg *mailparse.Message, cause error, log *slog.Logger) error {
	why := "your domain is not active, so it may not send mail; ask its administrator"
	if errors.Is(cause, ErrSendingPaused) {
		why = "sending is paused for your domain; ask its administrator"
	}
	var res outcome
	for _, rcpt := range job.Recipients {
		res.fail(rcpt, statusRefused, why)
	}
	if err := s.keepSentCopy(ctx, job, job.delivery(raw, msg), log); err != nil {
		return err
	}
	// An earlier try may have got as far as SES: then the message went out.
	sent, err := s.Mailboxes.SentAs(ctx, job.ID)
	if err != nil || sent != "" {
		return err
	}
	return s.reportFailures(ctx, job, msg, res.failures, log)
}

func (s *Sender) deliver(ctx context.Context, job Job, raw []byte, msg *mailparse.Message, lastTry bool, log *slog.Logger) (outcome, error) {
	local, external, err := s.split(ctx, job.Recipients)
	if err != nil {
		return outcome{}, err
	}
	delivery := job.delivery(raw, msg)
	res, err := s.deliverLocal(ctx, job, local, delivery, log)
	if err != nil {
		return outcome{}, err
	}
	err = s.sendExternal(ctx, job, external, raw)
	switch {
	case errors.Is(err, ErrRejected):
		// A retry cannot help, and SES sends no event for a message it
		// refused: the sender keeps the copy and reports it.
		text := err.Error()
		res.rejected = text[strings.LastIndex(text, ": ")+2:]
		for _, rcpt := range external {
			res.fail(rcpt, statusRefused, "refused by the platform's mail service ("+res.rejected+")")
		}
	case lastTry && errors.Is(err, errNotAccepted):
		log.Error("gave up sending through SES", "error", err)
		res.gaveUp = true
		for _, rcpt := range external {
			res.fail(rcpt, statusGaveUp, "the platform's mail service did not take the message after several tries")
		}
	case err != nil:
		return outcome{}, err
	}
	if job.generated() {
		// Nobody wrote an automatic reply or a forwarded copy: no Sent copy,
		// and no report a reply to it would only add to (#23).
		return res, nil
	}
	if err := s.keepSentCopy(ctx, job, delivery, log); err != nil {
		return outcome{}, err
	}
	return res, s.reportFailures(ctx, job, msg, res.failures, log)
}

// reportFailures tells the sender, in a report in the Inbox, which
// recipients the message did not reach as far as the sender knows. SES's
// events report the rest (internal/sesevents).
func (s *Sender) reportFailures(ctx context.Context, job Job, msg *mailparse.Message, failures []Failure, log *slog.Logger) error {
	if len(failures) == 0 {
		return nil
	}
	_, domain, _ := strings.Cut(job.From, "@")
	r := Report{
		ID: "dsn-" + job.ID + senderReportSuffix, Domain: domain, To: job.From, Subject: msg.Subject,
		Date: job.SubmittedAt, Failures: failures,
	}
	if msg.MessageID != "" {
		r.InReplyTo = "<" + msg.MessageID + ">"
	}
	err := DeliverReport(ctx, s.Objects, s.Mailboxes, job.UserID, r)
	for _, lost := range []error{store.ErrQuotaExceeded, store.ErrNoSuchUser, ErrInvalidMessage} {
		if errors.Is(err, lost) {
			// The known errors name no address.
			log.Warn("no delivery report", "reason", lost.Error(), "failed", len(failures))
			return nil
		}
	}
	return err
}

// generated reports mail that no person wrote: an automatic reply, a
// forwarded copy or a confirmation code.
func (j Job) generated() bool { return j.kind() != "" }

// kind is what the events function is told about the job (#20), so that it
// does not look for a Sent copy of mail that has none.
func (j Job) kind() store.SentKind {
	switch {
	case j.Auto:
		return store.SentReply
	case j.Forward:
		return store.SentForward
	case j.Confirm:
		return store.SentCode
	}
	return ""
}

// delivery is a copy of the job's message for a mailbox of the platform.
func (j Job) delivery(raw []byte, msg *mailparse.Message) store.Delivery {
	return store.Delivery{
		SESMessageID: j.ID, BlobKey: OutboxPrefix + j.ID, Size: int64(len(raw)),
		InternalDate: j.SubmittedAt, Message: msg,
	}
}

// envelope reads the job the submitter stored next to the message.
func (s *Sender) envelope(ctx context.Context, id string) (Job, error) {
	body, _, err := s.Objects.Get(ctx, envelopeKey(id))
	if err != nil {
		return Job{}, fmt.Errorf("outbound: read envelope %s: %w", id, err)
	}
	defer func() { _ = body.Close() }()
	var job Job
	if err := json.NewDecoder(io.LimitReader(body, maxEnvelopeBytes)).Decode(&job); err != nil {
		return Job{}, fmt.Errorf("%w: envelope: %w", ErrInvalidJob, err)
	}
	if job.ID != id {
		return Job{}, fmt.Errorf("%w: envelope is for another message", ErrInvalidJob)
	}
	return job, nil
}

// trust checks the job as the submitter did: well formed, From in the
// message, and the user still allowed to send as it on an active domain.
func (s *Sender) trust(ctx context.Context, job Job, msg *mailparse.Message) error {
	if err := job.check(); err != nil {
		return err
	}
	if len(msg.From) != 1 || !strings.EqualFold(msg.From[0].Email, job.From) {
		return fmt.Errorf("%w: the message's From is not the envelope's", ErrInvalidJob)
	}
	if strings.HasPrefix(job.ID, ShortLivedPrefix) && !job.Forward && !job.Confirm {
		return fmt.Errorf("%w: a short-lived ID for mail that is kept", ErrInvalidJob)
	}
	// An automatic reply keeps no Sent copy, so only a real one may say it is
	// one: a single recipient and the Auto-Submitted header (#23).
	if job.Auto && (len(job.Recipients) != 1 || msg.Automated != "auto-submitted") {
		return fmt.Errorf("%w: not an automatic reply", ErrInvalidJob)
	}
	if job.Forward || job.Confirm {
		if err := s.trustForward(ctx, job, msg); err != nil {
			return err
		}
	}
	err := MaySendAs(ctx, s.Mailboxes, job.UserID, job.From)
	if errors.Is(err, ErrFromNotAllowed) || errors.Is(err, ErrDomainNotActive) {
		return fmt.Errorf("%w: %w", ErrInvalidJob, err)
	}
	return err
}

// trustForward allows a forward only to the user's own verified address,
// and a confirmation code only to the address waiting for it, as an
// automatic message; never to anybody else, nor to an address the platform
// hosts. The envelope, not the header, is where SES sends.
func (s *Sender) trustForward(ctx context.Context, job Job, msg *mailparse.Message) error {
	if s.Forwardings == nil || len(job.Recipients) != 1 || (job.Forward && job.Confirm) {
		return fmt.Errorf("%w: not a forward", ErrInvalidJob)
	}
	fwd, err := s.Forwardings.GetForwarding(ctx, job.UserID)
	if err != nil {
		return fmt.Errorf("outbound: read forwarding: %w", err)
	}
	to := job.Recipients[0]
	ok := fwd.Address != "" && strings.EqualFold(to, fwd.Address)
	if job.Forward {
		ok = ok && fwd.Verified
	} else {
		ok = ok && fwd.Pending && msg.Automated == "auto-submitted"
	}
	if !ok {
		return fmt.Errorf("%w: not the user's forwarding address", ErrInvalidJob)
	}
	_, domain, _ := strings.Cut(to, "@")
	hosted, err := s.Mailboxes.GetDomain(ctx, domain)
	if err != nil {
		return fmt.Errorf("outbound: look up forwarding domain: %w", err)
	}
	if hosted != nil {
		return fmt.Errorf("%w: forwarding to a hosted domain", ErrInvalidJob)
	}
	return nil
}

func (j Job) check() error {
	switch {
	case j.UserID == "" || strings.Contains(j.UserID, "#"):
		return fmt.Errorf("%w: bad user", ErrInvalidJob)
	case !lowerEmail(j.From):
		return fmt.Errorf("%w: bad sender", ErrInvalidJob)
	case len(j.Recipients) == 0 || len(j.Recipients) > MaxRecipients:
		return fmt.Errorf("%w: %d recipients", ErrInvalidJob, len(j.Recipients))
	}
	for i, r := range j.Recipients {
		if !lowerEmail(r) {
			return fmt.Errorf("%w: bad recipient %d", ErrInvalidJob, i+1)
		}
	}
	return nil
}

func lowerEmail(s string) bool {
	return s == strings.ToLower(s) && checkEmail(s) == nil
}

// read loads the queued message and saves its parsed form, which the readers
// of every copy use.
func (s *Sender) read(ctx context.Context, id string) ([]byte, *mailparse.Message, error) {
	body, _, err := s.Objects.Get(ctx, OutboxPrefix+id)
	if err != nil {
		return nil, nil, fmt.Errorf("outbound: read message %s: %w", id, err)
	}
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(body, maxRawBytes+1))
	switch {
	case err != nil:
		return nil, nil, fmt.Errorf("outbound: read message %s: %w", id, err)
	case len(raw) > maxRawBytes:
		return nil, nil, fmt.Errorf("%w: message is over %d bytes", ErrInvalidJob, maxRawBytes)
	}
	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: message cannot be parsed: %w", ErrInvalidJob, err)
	}
	if err := s.Objects.PutJSON(ctx, "parsed/"+id+".json", msg); err != nil {
		return nil, nil, fmt.Errorf("outbound: save parsed message %s: %w", id, err)
	}
	return raw, msg, nil
}

// split separates recipients on domains hosted here, which never go through
// SES (whatever the domain's status), from everyone else.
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
// inbound mail, and offers each Inbox copy (offer). Recipients with no
// mailbox here (or on an inactive domain), mailboxes that are full and
// mailboxes deleted meanwhile are counted and reported to the sender
// (reportFailures).
func (s *Sender) deliverLocal(ctx context.Context, job Job, recipients []string, d store.Delivery, log *slog.Logger) (outcome, error) {
	if len(recipients) == 0 {
		return outcome{}, nil
	}
	decision, err := routing.Resolve(ctx, s.Mailboxes, recipients, clean)
	if err != nil {
		return outcome{}, fmt.Errorf("outbound: route local recipients: %w", err)
	}
	res := outcome{undeliverable: len(decision.Bounce)}
	for _, rcpt := range decision.Bounce {
		res.fail(rcpt, statusNoMailbox, "no such mailbox here")
	}
	for _, t := range decision.Deliver {
		target := d
		target.UserID, target.Folder = t.UserID, t.Folder
		stored, err := s.Mailboxes.Deliver(ctx, target)
		switch {
		case errors.Is(err, store.ErrQuotaExceeded):
			res.full++
			res.fail(t.Recipient, statusMailboxFull, "mailbox full")
		case errors.Is(err, store.ErrNoSuchUser):
			res.undeliverable++
			res.fail(t.Recipient, statusNoMailbox, "no such mailbox here")
		case err != nil:
			return outcome{}, fmt.Errorf("outbound: deliver to user %s: %w", t.UserID, err)
		default:
			res.local++
			res.notForwarded = errors.Join(res.notForwarded, s.offer(ctx, job, t, d, stored, log))
		}
	}
	return res, nil
}

// offer gives a local delivery to automatic replies, forwarding and
// notifications. An
// automatic reply is never offered, so two away users cannot answer each
// other forever (RFC 3834). Forwards and confirmations never get here
// (trustForward refuses hosted domains); the check only keeps it so. Like
// ingest, a copy that a previous try stored is offered again: that try may
// have failed to forward it.
func (s *Sender) offer(ctx context.Context, job Job, t routing.Target, d store.Delivery, stored store.Delivered, log *slog.Logger) error {
	if s.Arrivals == nil || job.generated() {
		return nil
	}
	return s.Arrivals.Offer(ctx, routing.Arrival{
		Target: t, ReturnPath: job.From, Verdicts: clean, Message: d.Message,
		RawKey: d.BlobKey, MessageID: job.ID, UID: stored.UID, Again: stored.Duplicate,
	}, log)
}

func (s *Sender) sendExternal(ctx context.Context, job Job, recipients []string, raw []byte) error {
	if len(recipients) == 0 {
		return nil
	}
	done, err := s.Mailboxes.SentAs(ctx, job.ID)
	if err != nil || done != "" {
		return err
	}
	sesID, err := s.Mailer.SendRaw(ctx, job.ID, job.From, recipients, raw)
	if err != nil {
		return fmt.Errorf("outbound: send %s through SES: %w", job.ID, err)
	}
	_, domain, _ := strings.Cut(job.From, "@")
	err = s.markSent(ctx, store.SentRecord{
		ID: job.ID, SESMessageID: sesID, UserID: job.UserID, Domain: domain, Recipients: recipients, Kind: job.kind(),
	})
	if errors.Is(err, store.ErrInvalidKey) {
		// SES has the message: a retry would send it again. Its events
		// will find no record and be dropped.
		s.logger().Error("SES message not recorded", "outboundId", job.ID, "error", err)
		return nil
	}
	return err
}

// markSent retries the marker, since a failure here makes the next attempt
// send the message again.
func (s *Sender) markSent(ctx context.Context, r store.SentRecord) error {
	var err error
	for attempt := range markSentAttempts {
		if err = s.Mailboxes.MarkSent(ctx, r); err == nil || errors.Is(err, store.ErrInvalidKey) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(markSentBackoff << attempt):
		}
	}
	return err
}

// keepSentCopy stores the sender's copy, read. A full mailbox does not undo
// a message already sent.
func (s *Sender) keepSentCopy(ctx context.Context, job Job, d store.Delivery, log *slog.Logger) error {
	d.UserID, d.Folder, d.Seen, d.Copy = job.UserID, sentFolder, true, store.SentCopyName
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
