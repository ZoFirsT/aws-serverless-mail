package sesevents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// settleTime is how long an event may wait for the sender to record its
	// message (SNT#) and keep the Sent copy; SES can report a delivery
	// before the sender has done both.
	settleTime = 15 * time.Minute
	// A domain is judged on its last rateWindowDays of SES sending, once it
	// sent to at least minRateVolume recipients. SES reviews the account at
	// a 5% bounce rate and a 0.1% complaint rate over all its tenants; one
	// domain is stopped at 5% and 0.3%, rates SES and mailbox providers
	// both treat as a problem.
	rateWindowDays       = 7
	minRateVolume        = 100
	maxBouncePerMille    = 50
	maxComplaintPerMille = 3

	permanentBounce = "Permanent"
	// suppressedBounce is SES not sending to an address on the account's
	// suppression list; it does not count toward the bounce rate.
	suppressedBounce = "OnAccountSuppressionList"
	rejectStatus     = "5.7.1"
	reportKeyHexLen  = 16
	eventKeyHexLen   = 32
)

var (
	// ErrInvalidEvent means an event is not about a message the platform
	// sent, or does not match it; it is logged and dropped.
	ErrInvalidEvent = errors.New("sesevents: invalid event")
	// ErrNotYet means the sender has not recorded the message yet; the
	// event is retried.
	ErrNotYet = errors.New("sesevents: the sender has not caught up yet")

	outboundIDPattern = regexp.MustCompile(`^[0-9A-Za-z]{1,64}$`)
	// platformActor is the author of an automatic suspension in the audit log.
	platformActor = store.Actor{UserID: "platform", Email: "auto-suspend"}
)

// Store is what the events need from the table.
type Store interface {
	outbound.ReportInbox
	GetSent(ctx context.Context, id string) (store.SentRecord, bool, error)
	RecordDelivery(ctx context.Context, userID, outboundID string, states map[string]store.RecipientState) (store.Message, error)
	CountEvent(ctx context.Context, eventID, domain string, day time.Time, c store.DomainEvents) (bool, error)
	DomainEventTotals(ctx context.Context, domain string, days int) (store.DomainEvents, error)
	GetDomain(ctx context.Context, name string) (*routing.Domain, error)
	UpdateDomain(ctx context.Context, by store.Actor, name string, c store.DomainChange) error
}

// Notifier tells the operators about an automatic suspension.
type Notifier interface {
	Notify(ctx context.Context, subject, body string) error
}

// Processor handles SES events. Every step can run again for the same
// event: counts are kept once per event, states merge, and a report has an
// ID derived from the event, which the store delivers once.
type Processor struct {
	Store    Store
	Objects  outbound.ReportObjects
	Notifier Notifier
	Log      *slog.Logger
	Now      func() time.Time
}

// effect is what one event changes.
type effect struct {
	at        time.Time
	countKey  string
	counts    store.DomainEvents
	states    map[string]store.RecipientState
	failures  []outbound.Failure
	reportKey string
}

// Process handles one event: it counts it for the sender's domain (and
// suspends the domain if its rates are too high), records the recipients'
// states on the Sent copy, and puts a report in the sender's Inbox when the
// message did not reach someone.
func (p *Processor) Process(ctx context.Context, e Envelope) error {
	rec, err := p.sentRecord(ctx, e)
	if err != nil {
		return err
	}
	log := p.logger().With("outboundId", rec.ID, "userId", rec.UserID, "eventType", e.Detail.EventType)
	fx := effectOf(e, p.now())
	if err := p.count(ctx, rec, e.Detail.Mail.Timestamp, fx, log); err != nil {
		return err
	}
	if err := p.mark(ctx, rec, e.Detail.Mail.Timestamp, fx, log); err != nil {
		return err
	}
	return p.report(ctx, rec, e.Detail.Mail, fx, log)
}

func (p *Processor) logger() *slog.Logger {
	if p.Log == nil {
		return slog.Default()
	}
	return p.Log
}

func (p *Processor) now() time.Time {
	if p.Now == nil {
		return time.Now()
	}
	return p.Now()
}

// settling reports a message sent so recently that the sender may still be
// writing its records.
func (p *Processor) settling(sentAt time.Time) bool {
	return p.now().Sub(sentAt) < settleTime
}

// sentRecord finds who sent the message, by the outbound ID the sender
// tagged it with, and checks that SES sent it as that message.
func (p *Processor) sentRecord(ctx context.Context, e Envelope) (store.SentRecord, error) {
	if e.Source != SESSource {
		return store.SentRecord{}, fmt.Errorf("%w: source %q", ErrInvalidEvent, e.Source)
	}
	m := e.Detail.Mail
	tag := m.Tags[outbound.OutboundIDTag]
	if len(tag) != 1 || !outboundIDPattern.MatchString(tag[0]) {
		return store.SentRecord{}, fmt.Errorf("%w: no outbound ID", ErrInvalidEvent)
	}
	rec, found, err := p.Store.GetSent(ctx, tag[0])
	if err != nil {
		return store.SentRecord{}, fmt.Errorf("sesevents: read sent record %s: %w", tag[0], err)
	}
	if !found {
		if p.settling(m.Timestamp) {
			return store.SentRecord{}, fmt.Errorf("%w: no sent record of %s", ErrNotYet, tag[0])
		}
		return store.SentRecord{}, fmt.Errorf("%w: unknown outbound ID %s", ErrInvalidEvent, tag[0])
	}
	if m.MessageID == "" || m.MessageID != rec.SESMessageID {
		return store.SentRecord{}, fmt.Errorf("%w: %s was not sent as this SES message", ErrInvalidEvent, tag[0])
	}
	return rec, nil
}

func effectOf(e Envelope, now time.Time) effect {
	d := e.Detail
	switch {
	case d.EventType == eventSend:
		return effect{
			at: d.Mail.Timestamp, countKey: eventKey("send", d.Mail.MessageID, e.ID),
			counts: store.DomainEvents{Sent: int64(min(len(d.Mail.Destination), outbound.MaxRecipients))},
		}
	case d.EventType == eventDelivery && d.Delivery != nil:
		at := orNow(d.Delivery.Timestamp, now)
		states := map[string]store.RecipientState{}
		for _, r := range capped(d.Delivery.Recipients) {
			states[r] = store.RecipientState{Status: store.DeliveryDelivered, At: at, Detail: d.Delivery.SMTPResponse}
		}
		return effect{at: at, states: states}
	case d.EventType == eventDelay && d.DeliveryDelay != nil:
		at := orNow(d.DeliveryDelay.Timestamp, now)
		return effect{at: at, states: recipientStates(d.DeliveryDelay.DelayedRecipients, store.DeliveryDelayed, at)}
	case d.EventType == eventBounce && d.Bounce != nil:
		return bounceEffect(e, now)
	case d.EventType == eventComplaint && d.Complaint != nil:
		at := orNow(d.Complaint.Timestamp, now)
		recipients := capped(d.Complaint.ComplainedRecipients)
		return effect{
			at: at, states: recipientStates(recipients, store.DeliveryComplained, at),
			countKey: eventKey("complaint", d.Complaint.FeedbackID, e.ID),
			counts:   store.DomainEvents{Complained: int64(len(recipients))},
		}
	case d.EventType == eventReject && d.Reject != nil:
		return rejectEffect(e, now)
	}
	return effect{}
}

func bounceEffect(e Envelope, now time.Time) effect {
	b := e.Detail.Bounce
	at := orNow(b.Timestamp, now)
	recipients := capped(b.BouncedRecipients)
	fx := effect{
		at: at, states: recipientStates(recipients, store.DeliveryBounced, at),
		reportKey: "bounce " + b.FeedbackID + " " + e.ID,
	}
	if b.FeedbackID != "" {
		fx.reportKey = "bounce " + b.FeedbackID
	}
	for _, r := range recipients {
		fx.failures = append(fx.failures, outbound.Failure{Recipient: r.EmailAddress, Status: r.Status, Diagnostic: r.DiagnosticCode})
	}
	if b.BounceType == permanentBounce && b.BounceSubType != suppressedBounce {
		fx.countKey = eventKey("bounce", b.FeedbackID, e.ID)
		fx.counts = store.DomainEvents{Bounced: int64(len(recipients))}
	}
	return fx
}

func rejectEffect(e Envelope, now time.Time) effect {
	d := e.Detail
	at := orNow(d.Mail.Timestamp, now)
	fx := effect{at: at, states: map[string]store.RecipientState{}, reportKey: "reject"}
	for _, r := range capped(d.Mail.Destination) {
		fx.states[r] = store.RecipientState{Status: store.DeliveryRejected, At: at, Detail: d.Reject.Reason}
		fx.failures = append(fx.failures, outbound.Failure{Recipient: r, Status: rejectStatus, Diagnostic: d.Reject.Reason})
	}
	return fx
}

func recipientStates(recipients []Recipient, status string, at time.Time) map[string]store.RecipientState {
	states := make(map[string]store.RecipientState, len(recipients))
	for _, r := range capped(recipients) {
		states[r.EmailAddress] = store.RecipientState{Status: status, At: at, Detail: joinNonEmpty(r.Status, r.DiagnosticCode)}
	}
	return states
}

// capped keeps no more recipients than a message may have.
func capped[T any](list []T) []T {
	return list[:min(len(list), outbound.MaxRecipients)]
}

func joinNonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

func orNow(t, now time.Time) time.Time {
	if t.IsZero() {
		return now
	}
	return t
}

// eventKey names an event for counting it once. SES's own ID of the event
// is preferred, since EventBridge may deliver one event twice under two IDs.
func eventKey(kind, sesID, fallback string) string {
	if sesID == "" {
		sesID = "eventbridge " + fallback
	}
	sum := sha256.Sum256([]byte(sesID))
	return kind + "-" + hex.EncodeToString(sum[:])[:eventKeyHexLen]
}

func reportID(outboundID, key string) string {
	sum := sha256.Sum256([]byte(key))
	return "dsn-" + outboundID + "-" + hex.EncodeToString(sum[:])[:reportKeyHexLen]
}

func (p *Processor) count(ctx context.Context, rec store.SentRecord, sentAt time.Time, fx effect, log *slog.Logger) error {
	if fx.countKey == "" {
		return nil
	}
	if _, err := p.Store.CountEvent(ctx, fx.countKey, rec.Domain, orNow(sentAt, p.now()), fx.counts); err != nil {
		return fmt.Errorf("sesevents: count event of %s: %w", rec.ID, err)
	}
	if fx.counts.Bounced == 0 && fx.counts.Complained == 0 {
		return nil
	}
	return p.judge(ctx, rec.Domain, log)
}

// judge suspends the domain if its rates are over the limits, and tells the
// operators. Only an active domain is suspended, so it happens once.
func (p *Processor) judge(ctx context.Context, domain string, log *slog.Logger) error {
	totals, err := p.Store.DomainEventTotals(ctx, domain, rateWindowDays)
	if err != nil {
		return fmt.Errorf("sesevents: read rates of %s: %w", domain, err)
	}
	if !overLimit(totals) {
		return nil
	}
	d, err := p.Store.GetDomain(ctx, domain)
	if err != nil {
		return fmt.Errorf("sesevents: read domain %s: %w", domain, err)
	}
	if d == nil || d.Status != routing.DomainActive {
		return nil
	}
	suspended := routing.DomainSuspended
	err = p.Store.UpdateDomain(ctx, platformActor, domain, store.DomainChange{Status: &suspended, ExpectStatus: routing.DomainActive})
	if errors.Is(err, store.ErrDomainChanged) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sesevents: suspend domain %s: %w", domain, err)
	}
	log.Warn("domain suspended for its bounce or complaint rate", "domain", domain,
		"sent", totals.Sent, "bounced", totals.Bounced, "complained", totals.Complained)
	subject, body := suspensionNotice(domain, totals)
	if err := p.Notifier.Notify(ctx, subject, body); err != nil {
		// The suspension stands; the log keeps what the notice would have said.
		log.Error("suspension notice failed", "domain", domain, "error", err)
	}
	return nil
}

func overLimit(t store.DomainEvents) bool {
	return t.Sent >= minRateVolume &&
		(t.Bounced*1000 >= t.Sent*maxBouncePerMille || t.Complained*1000 >= t.Sent*maxComplaintPerMille)
}

func suspensionNotice(domain string, t store.DomainEvents) (string, string) {
	subject := "Serverless Mail: " + domain + " suspended for its bounce or complaint rate"
	body := fmt.Sprintf("The platform suspended sending for %s.\n\n"+
		"In the last %d days SES sent its mail to %d recipients: %d bounced for good and %d complained.\n"+
		"Limits: %d.%d%% bounces or %d.%d%% complaints, from %d recipients.\n\n"+
		"Find the cause (a list bought or old, a mailbox taken over), then a super admin can lift the suspension "+
		"(PATCH /api/admin/domains/%s with status ACTIVE). Mail already queued for the domain is not sent.\n",
		domain, rateWindowDays, t.Sent, t.Bounced, t.Complained,
		maxBouncePerMille/10, maxBouncePerMille%10, maxComplaintPerMille/10, maxComplaintPerMille%10, minRateVolume, domain)
	return subject, body
}

// mark records the recipients' states on the Sent copy. A copy the sender
// has not kept yet is waited for; one that was never kept (a full mailbox)
// or that the user moved or deleted is left alone.
func (p *Processor) mark(ctx context.Context, rec store.SentRecord, sentAt time.Time, fx effect, log *slog.Logger) error {
	if len(fx.states) == 0 {
		return nil
	}
	_, err := p.Store.RecordDelivery(ctx, rec.UserID, rec.ID, fx.states)
	switch {
	case errors.Is(err, store.ErrNoSentCopy) && p.settling(sentAt):
		return fmt.Errorf("%w: %w", ErrNotYet, err)
	case errors.Is(err, store.ErrNoSentCopy), errors.Is(err, store.ErrNoSuchMessage):
		log.Info("no Sent copy to mark", "reason", reasonOf(err))
	case errors.Is(err, store.ErrInvalidChange):
		log.Warn("recipient states not recorded", "reason", reasonOf(err))
	case err != nil:
		return fmt.Errorf("sesevents: mark Sent copy of %s: %w", rec.ID, err)
	}
	return nil
}

// report puts a delivery report in the sender's Inbox. A mailbox that is
// full or gone gets none.
func (p *Processor) report(ctx context.Context, rec store.SentRecord, m Mail, fx effect, log *slog.Logger) error {
	if len(fx.failures) == 0 {
		return nil
	}
	r := outbound.Report{
		ID: reportID(rec.ID, fx.reportKey), Domain: rec.Domain, To: senderAddress(m.Source),
		Subject: m.CommonHeaders.Subject, InReplyTo: m.CommonHeaders.MessageID, Date: fx.at, Failures: fx.failures,
	}
	err := outbound.DeliverReport(ctx, p.Objects, p.Store, rec.UserID, r)
	switch {
	case errors.Is(err, store.ErrQuotaExceeded), errors.Is(err, store.ErrNoSuchUser), errors.Is(err, outbound.ErrInvalidMessage):
		log.Warn("no delivery report", "reason", reasonOf(err))
	case err != nil:
		return err
	default:
		log.Info("delivery report delivered", "reportId", r.ID, "failed", len(r.Failures))
	}
	return nil
}

// reasonOf names a known error without its text, which may hold addresses.
func reasonOf(err error) string {
	for _, known := range []error{
		store.ErrNoSentCopy, store.ErrNoSuchMessage, store.ErrInvalidChange,
		store.ErrQuotaExceeded, store.ErrNoSuchUser, outbound.ErrInvalidMessage,
	} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return "unknown"
}

// senderAddress is the bare address of the message's From.
func senderAddress(source string) string {
	if a, err := mail.ParseAddress(source); err == nil {
		return strings.ToLower(a.Address)
	}
	return strings.ToLower(source)
}
