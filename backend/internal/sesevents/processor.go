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
	"slices"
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
	// maxClockSkew is how far in the future an event's send time may be.
	maxClockSkew = 5 * time.Minute
	// A domain is judged on its last rateWindowDays of SES sending, once it
	// sent to at least minRateVolume recipients. SES reviews the account at
	// a 5% bounce rate and a 0.1% complaint rate over all its tenants; one
	// domain is stopped at 5% and 0.3%, rates SES and mailbox providers
	// both treat as a problem. A small domain reaches those rates with one
	// complaint or a few mistyped addresses, so it takes a minimum of each.
	rateWindowDays       = 7
	minRateVolume        = 100
	maxBouncePerMille    = 50
	maxComplaintPerMille = 3
	minBounces           = 10
	minComplaints        = 3

	permanentBounce = "Permanent"
	// suppressedBounce is SES not sending to an address on the account's
	// suppression list; it does not count toward the bounce rate.
	suppressedBounce = "OnAccountSuppressionList"
	// globallySuppressed is the same for SES's own list of dead addresses.
	globallySuppressed = "Suppressed"
	noSuchAddress      = "NoEmail"
	rejectStatus       = "5.7.1"
	reportKeyHexLen    = 16
	eventKeyHexLen     = 32
)

var (
	// ErrInvalidEvent means an event is not about a message the platform
	// sent, or does not match it; it is logged and dropped.
	ErrInvalidEvent = errors.New("sesevents: invalid event")
	// ErrNotYet means the sender has not recorded the message yet; the
	// event is retried.
	ErrNotYet = errors.New("sesevents: the sender has not caught up yet")

	outboundIDPattern = regexp.MustCompile(`^[0-9A-Za-z]{1,64}$`)
	// deadStatus is an RFC 3463 status that is about the address, not the
	// message: no such mailbox, host or syntax, a mailbox that moved, a domain
	// that takes no mail (5.1.10), or a mailbox turned off (5.2.1). 5.1.7 and
	// 5.1.8 are about the sender's address.
	deadStatus = regexp.MustCompile(`^5\.(1\.(1|2|3|6|10)|2\.1)$`)
)

// platformActor is the author of an automatic pause in the audit log.
func platformActor() store.Actor {
	by := store.SystemActor("platform")
	by.Email = "auto-pause"
	return by
}

// Store is what the events need from the table.
type Store interface {
	outbound.ReportInbox
	GetSent(ctx context.Context, id string) (store.SentRecord, bool, error)
	RecordDelivery(ctx context.Context, userID, outboundID string, states map[string]store.RecipientState) (store.Message, error)
	CountEvent(ctx context.Context, eventID, domain string, day time.Time, c store.DomainEvents) (bool, error)
	DomainEventTotals(ctx context.Context, domain string, days int) (store.DomainEvents, error)
	GetDomain(ctx context.Context, name string) (*routing.Domain, error)
	StopForwardingTo(ctx context.Context, userID, address string, sentAt time.Time, why store.ForwardingStop) (store.Forwarding, bool, error)
	UpdateDomain(ctx context.Context, by store.Actor, name string, c store.DomainChange) error
}

// Notifier tells the operators about an automatic pause.
type Notifier interface {
	Notify(ctx context.Context, subject, body string) error
}

// Processor handles SES events. It trusts only what the sender recorded
// about a message (SNT#): who sent it, to whom and when. An event's
// recipients outside that list are ignored, and each recipient is counted
// and reported once per kind of event, whatever IDs the event carries. Every
// step can run again for the same event.
type Processor struct {
	Store    Store
	Objects  outbound.ReportObjects
	Notifier Notifier
	Log      *slog.Logger
	Now      func() time.Time
}

// effect is what one event changes.
type effect struct {
	at time.Time
	// kind is the event type counted for the domain, or "" for none;
	// counted are the recipients a bounce or complaint counts.
	kind     string
	counted  []string
	states   map[string]store.RecipientState
	failures []outbound.Failure
	// unwanted are the recipients who take no more mail at all, and why.
	unwanted map[string]store.ForwardingStop
}

// sent is a message as the sender recorded it.
type sent struct {
	store.SentRecord
	at    time.Time
	known map[string]bool
}

// Process handles one event: it counts it for the sender's domain (and
// pauses its sending if its rates are too high), records the recipients'
// states on the Sent copy, and puts a report in the sender's Inbox when the
// message did not reach someone. Mail the user did not write has no Sent copy
// and gets no report; a forwarding address that takes no more mail is turned
// off instead.
func (p *Processor) Process(ctx context.Context, e Envelope) error {
	msg, err := p.sentMessage(ctx, e)
	if err != nil {
		return err
	}
	log := p.logger().With("outboundId", msg.ID, "userId", msg.UserID, "eventType", e.Detail.EventType)
	fx := effectOf(e.Detail, msg, p.now())
	if err := p.count(ctx, msg, fx, log); err != nil {
		return err
	}
	if msg.Kind != "" {
		return p.stopForwarding(ctx, msg, e.Detail.Mail, fx, log)
	}
	if err := p.mark(ctx, msg, fx, log); err != nil {
		return err
	}
	return p.report(ctx, msg, e.Detail.Mail, fx, log)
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

// sentMessage finds the message by the outbound ID the sender tagged it
// with, and checks that SES sent it as that message.
func (p *Processor) sentMessage(ctx context.Context, e Envelope) (sent, error) {
	if e.Source != SESSource {
		return sent{}, fmt.Errorf("%w: not from SES", ErrInvalidEvent)
	}
	m := e.Detail.Mail
	tag := m.Tags[outbound.OutboundIDTag]
	if len(tag) != 1 || !outboundIDPattern.MatchString(tag[0]) {
		return sent{}, fmt.Errorf("%w: no outbound ID", ErrInvalidEvent)
	}
	rec, found, err := p.Store.GetSent(ctx, tag[0])
	if err != nil {
		return sent{}, fmt.Errorf("sesevents: read sent record %s: %w", tag[0], err)
	}
	if !found {
		if m.Timestamp.After(p.now().Add(maxClockSkew)) || !p.settling(m.Timestamp) {
			return sent{}, fmt.Errorf("%w: unknown outbound ID %s", ErrInvalidEvent, tag[0])
		}
		return sent{}, fmt.Errorf("%w: no sent record of %s", ErrNotYet, tag[0])
	}
	if m.MessageID == "" || m.MessageID != rec.SESMessageID {
		return sent{}, fmt.Errorf("%w: %s was not sent as this SES message", ErrInvalidEvent, tag[0])
	}
	if rec.UserID == "" || rec.Domain == "" || len(rec.Recipients) == 0 {
		return sent{}, fmt.Errorf("%w: %s was recorded before delivery events", ErrInvalidEvent, tag[0])
	}
	msg := sent{SentRecord: rec, at: rec.SentAt, known: map[string]bool{}}
	if msg.at.IsZero() {
		msg.at = p.now()
	}
	for _, r := range rec.Recipients {
		msg.known[strings.ToLower(r)] = true
	}
	return msg, nil
}

// effectOf reads an event, keeping only the recipients the message was sent to.
func effectOf(d Detail, msg sent, now time.Time) effect {
	switch {
	case d.EventType == eventSend:
		return effect{at: msg.at, kind: eventSend}
	case d.EventType == eventDelivery && d.Delivery != nil:
		at := orNow(d.Delivery.Timestamp, now)
		states := map[string]store.RecipientState{}
		for _, r := range msg.filter(d.Delivery.Recipients) {
			states[r] = store.RecipientState{Status: store.DeliveryDelivered, At: at, Detail: d.Delivery.SMTPResponse}
		}
		return effect{at: at, states: states}
	case d.EventType == eventDelay && d.DeliveryDelay != nil:
		at := orNow(d.DeliveryDelay.Timestamp, now)
		return effect{at: at, states: msg.states(d.DeliveryDelay.DelayedRecipients, store.DeliveryDelayed, at)}
	case d.EventType == eventBounce && d.Bounce != nil:
		return bounceEffect(d.Bounce, msg, now)
	case d.EventType == eventComplaint && d.Complaint != nil:
		at := orNow(d.Complaint.Timestamp, now)
		states := msg.states(d.Complaint.ComplainedRecipients, store.DeliveryComplained, at)
		return effect{at: at, states: states, kind: eventComplaint, counted: sortedKeys(states), unwanted: complainers(states)}
	case d.EventType == eventReject && d.Reject != nil:
		return rejectEffect(d.Reject, msg)
	}
	return effect{}
}

func bounceEffect(b *Bounce, msg sent, now time.Time) effect {
	at := orNow(b.Timestamp, now)
	fx := effect{at: at, states: map[string]store.RecipientState{}, unwanted: map[string]store.ForwardingStop{}}
	for _, r := range b.BouncedRecipients {
		addr, ok := msg.recipient(r.EmailAddress)
		if !ok || fx.states[addr].Status != "" {
			continue
		}
		fx.states[addr] = store.RecipientState{Status: store.DeliveryBounced, At: at, Detail: joinNonEmpty(r.Status, r.DiagnosticCode)}
		fx.failures = append(fx.failures, outbound.Failure{Recipient: addr, Status: r.Status, Diagnostic: r.DiagnosticCode})
		if isDead(b, r.Status) {
			fx.unwanted[addr] = store.ForwardingRefused
		}
	}
	if b.BounceType == permanentBounce && b.BounceSubType != suppressedBounce {
		fx.kind, fx.counted = eventBounce, sortedKeys(fx.states)
	}
	return fx
}

// isDead reports whether a bounce says that the address takes no mail, and not
// that its server refused this one message.
func isDead(b *Bounce, status string) bool {
	if b.BounceType != permanentBounce {
		return false
	}
	switch b.BounceSubType {
	case noSuchAddress, suppressedBounce, globallySuppressed:
		return true
	}
	return deadStatus.MatchString(status)
}

func complainers(states map[string]store.RecipientState) map[string]store.ForwardingStop {
	out := make(map[string]store.ForwardingStop, len(states))
	for addr := range states {
		out[addr] = store.ForwardingComplained
	}
	return out
}

// rejectEffect covers every recipient: SES sent the message to none.
func rejectEffect(r *Reject, msg sent) effect {
	fx := effect{at: msg.at, states: map[string]store.RecipientState{}}
	for _, addr := range msg.Recipients {
		addr = strings.ToLower(addr)
		fx.states[addr] = store.RecipientState{Status: store.DeliveryRejected, At: msg.at, Detail: r.Reason}
		fx.failures = append(fx.failures, outbound.Failure{Recipient: addr, Status: rejectStatus, Diagnostic: r.Reason})
	}
	return fx
}

// recipient returns an event's address as the message was sent to it.
func (m sent) recipient(addr string) (string, bool) {
	addr = strings.ToLower(strings.TrimSpace(addr))
	return addr, m.known[addr]
}

func (m sent) filter(addrs []string) []string {
	var out []string
	for _, a := range addrs {
		if addr, ok := m.recipient(a); ok && !slices.Contains(out, addr) {
			out = append(out, addr)
		}
	}
	return out
}

func (m sent) states(recipients []Recipient, status string, at time.Time) map[string]store.RecipientState {
	states := map[string]store.RecipientState{}
	for _, r := range recipients {
		if addr, ok := m.recipient(r.EmailAddress); ok {
			states[addr] = store.RecipientState{Status: status, At: at, Detail: joinNonEmpty(r.Status, r.DiagnosticCode)}
		}
	}
	return states
}

func sortedKeys(states map[string]store.RecipientState) []string {
	keys := make([]string, 0, len(states))
	for k := range states {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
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
	if t.IsZero() || t.After(now.Add(maxClockSkew)) {
		return now
	}
	return t
}

// hashOf names something by a hash of its parts, so keys stay short and
// free of the characters the store reserves.
func hashOf(n int, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:n]
}

// count adds the event to the domain's counts on the day the message was
// sent: a send once per message, a bounce or complaint once per recipient.
func (p *Processor) count(ctx context.Context, msg sent, fx effect, log *slog.Logger) error {
	switch fx.kind {
	case "":
		return nil
	case eventSend:
		key := "send-" + hashOf(eventKeyHexLen, msg.SESMessageID)
		_, err := p.Store.CountEvent(ctx, key, msg.Domain, msg.at, store.DomainEvents{Sent: int64(len(msg.Recipients))})
		if err != nil {
			return fmt.Errorf("sesevents: count send of %s: %w", msg.ID, err)
		}
		return nil
	}
	for _, rcpt := range fx.counted {
		c := store.DomainEvents{Bounced: 1}
		if fx.kind == eventComplaint {
			c = store.DomainEvents{Complained: 1}
		}
		key := strings.ToLower(fx.kind) + "-" + hashOf(eventKeyHexLen, msg.SESMessageID, rcpt)
		if _, err := p.Store.CountEvent(ctx, key, msg.Domain, msg.at, c); err != nil {
			return fmt.Errorf("sesevents: count %s of %s: %w", fx.kind, msg.ID, err)
		}
	}
	if len(fx.counted) == 0 {
		return nil
	}
	return p.judge(ctx, msg.Domain, log)
}

// judge pauses the domain's sending if its rates are over the limits, and
// tells the operators, once. The domain still receives mail and its users
// still sign in: they did not all do wrong, and a suspension would bounce
// their mail.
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
	if d == nil || d.Status != routing.DomainActive || d.SendingPaused {
		return nil
	}
	paused := true
	err = p.Store.UpdateDomain(ctx, platformActor(), domain, store.DomainChange{SendingPaused: &paused, ExpectStatus: routing.DomainActive})
	if errors.Is(err, store.ErrDomainChanged) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sesevents: pause sending of %s: %w", domain, err)
	}
	log.Warn("sending paused for the domain's bounce or complaint rate", "domain", domain,
		"sent", totals.Sent, "bounced", totals.Bounced, "complained", totals.Complained)
	subject, body := pauseNotice(domain, totals)
	if err := p.Notifier.Notify(ctx, subject, body); err != nil {
		// The pause stands; the log keeps what the notice would have said.
		log.Error("pause notice failed", "domain", domain, "error", err)
	}
	return nil
}

func overLimit(t store.DomainEvents) bool {
	bounces := t.Bounced >= minBounces && t.Bounced*1000 >= t.Sent*maxBouncePerMille
	complaints := t.Complained >= minComplaints && t.Complained*1000 >= t.Sent*maxComplaintPerMille
	return t.Sent >= minRateVolume && (bounces || complaints)
}

func pauseNotice(domain string, t store.DomainEvents) (string, string) {
	subject := "Serverless Mail: sending paused for " + domain
	body := fmt.Sprintf("The platform paused sending for %s. The domain still receives mail and its users can sign in.\n\n"+
		"In the last %d days SES sent its mail to %d recipients: %d bounced for good and %d complained.\n"+
		"Limits: %d.%d%% bounces (at least %d) or %d.%d%% complaints (at least %d), from %d recipients.\n\n"+
		"Find the cause (a list bought or old, a mailbox taken over), then a super admin can resume sending "+
		"on the domain's Overview page in the webmail. Mail that was still queued is not sent.\n",
		domain, rateWindowDays, t.Sent, t.Bounced, t.Complained,
		maxBouncePerMille/10, maxBouncePerMille%10, minBounces, maxComplaintPerMille/10, maxComplaintPerMille%10, minComplaints, minRateVolume)
	return subject, body
}

// mark records the recipients' states on the Sent copy. A copy the sender
// has not kept yet is waited for; one that was never kept (a full mailbox)
// or that the user moved or deleted is left alone.
func (p *Processor) mark(ctx context.Context, msg sent, fx effect, log *slog.Logger) error {
	if len(fx.states) == 0 {
		return nil
	}
	_, err := p.Store.RecordDelivery(ctx, msg.UserID, msg.ID, fx.states)
	switch {
	case errors.Is(err, store.ErrNoSentCopy) && p.settling(msg.at):
		return fmt.Errorf("%w: %w", ErrNotYet, err)
	case errors.Is(err, store.ErrNoSentCopy), errors.Is(err, store.ErrNoSuchMessage):
		log.Info("no Sent copy to mark", "reason", reasonOf(err))
	case errors.Is(err, store.ErrInvalidChange):
		log.Warn("recipient states not recorded", "reason", reasonOf(err))
	case err != nil:
		return fmt.Errorf("sesevents: mark Sent copy of %s: %w", msg.ID, err)
	}
	return nil
}

// report puts a delivery report in the sender's Inbox, one per set of
// failed recipients. A mailbox that is full or gone gets none.
func (p *Processor) report(ctx context.Context, msg sent, m Mail, fx effect, log *slog.Logger) error {
	if len(fx.failures) == 0 {
		return nil
	}
	recipients := make([]string, len(fx.failures))
	for i, f := range fx.failures {
		recipients[i] = f.Recipient
	}
	slices.Sort(recipients)
	return p.deliverReport(ctx, msg, outbound.Report{
		ID:     "dsn-" + msg.ID + "-" + hashOf(reportKeyHexLen, recipients...),
		Domain: msg.Domain, To: senderAddress(m.Source),
		Subject: m.CommonHeaders.Subject, InReplyTo: m.CommonHeaders.MessageID, Date: fx.at, Failures: fx.failures,
	}, log)
}

// deliverReport puts a report in the user's Inbox, once per report ID.
func (p *Processor) deliverReport(ctx context.Context, msg sent, r outbound.Report, log *slog.Logger) error {
	err := outbound.DeliverReport(ctx, p.Objects, p.Store, msg.UserID, r)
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

// stopForwarding turns the user's forwarding off when a forwarded copy found
// the address dead or unwelcoming, and puts a notice in their Inbox. Going on
// would only bounce every copy, against the domain's bounce rate.
func (p *Processor) stopForwarding(ctx context.Context, msg sent, m Mail, fx effect, log *slog.Logger) error {
	if msg.Kind != store.SentForward {
		return nil
	}
	for addr, why := range fx.unwanted {
		stopped, ok, err := p.Store.StopForwardingTo(ctx, msg.UserID, addr, msg.at, why)
		if err != nil {
			return fmt.Errorf("sesevents: stop forwarding of user %s: %w", msg.UserID, err)
		}
		if !ok {
			continue
		}
		log.Warn("forwarding turned off", "reason", string(why))
		failure := outbound.Failure{Recipient: addr, Diagnostic: "a forwarded message was reported as spam"}
		for _, f := range fx.failures {
			if f.Recipient == addr {
				failure = f
			}
		}
		err = p.deliverReport(ctx, msg, outbound.Report{
			// Named by the stop, not the message: one notice, however many copies bounce.
			ID:     "dsn-forwarding-" + hashOf(eventKeyHexLen, msg.UserID, addr, stopped.UpdatedAt.UTC().Format(time.RFC3339Nano)),
			Domain: msg.Domain, To: senderAddress(m.Source), Date: stopped.UpdatedAt,
			Failures: []outbound.Failure{failure}, ForwardingStopped: true,
		}, log)
		if err != nil {
			return err
		}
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
