package outbound

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/metrics"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// Errors a submission can be refused with.
var (
	// ErrFromNotAllowed: the sender is neither the user's own address nor an
	// alias on the user's domain that forwards to the user.
	ErrFromNotAllowed = errors.New("outbound: the user may not send as this address")
	// ErrDomainNotActive: the sender's domain is not active (pending DNS, or
	// suspended), so SES must not send for it.
	ErrDomainNotActive = errors.New("outbound: the sender's domain is not active")
	// ErrSendingPaused: the domain is active but may not send for now. It is
	// also an ErrDomainNotActive.
	ErrSendingPaused = fmt.Errorf("%w: sending is paused", ErrDomainNotActive)
)

// Author is the signed-in user who asks to send.
type Author struct {
	UserID string
	// IdempotencyKey, when set, makes a repeated request (a retry after a lost
	// answer, a double click) answer with the first message instead of
	// sending another (#18).
	IdempotencyKey string
}

// keyWriteTimeout bounds the write that ends a key's claim.
const keyWriteTimeout = 5 * time.Second

// idempotencyKeyPattern allows a UUID or any similar random token.
var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// Files reads the files a message sends (#18).
type Files interface {
	// Each reads at most budget bytes, and refuses files over it.
	Upload(ctx context.Context, userID, id string, budget int64) ([]byte, error)
	Forwarded(ctx context.Context, userID string, f Forward, budget int64) ([]Attachment, error)
}

// SendKeys remembers which message each idempotency key sent.
type SendKeys interface {
	ClaimSend(ctx context.Context, userID, key, newID, fingerprint string) (store.SendClaim, error)
	FinishSend(ctx context.Context, userID, key string, token int64, messageID string) error
	ReleaseSend(ctx context.Context, userID, key string, token int64) error
}

// Directory answers who may send as an address.
type Directory interface {
	routing.Directory
}

// Limits counts recipients against the daily send limits, and gives them
// back when a message could not be queued.
type Limits interface {
	CountSend(ctx context.Context, userID, domain string, n int, limits store.SendLimits) error
	RefundSend(ctx context.Context, userID, domain string, n int) error
}

// Outbox stores a built message and queues it for the sender.
type Outbox interface {
	Put(ctx context.Context, job Job, raw []byte) error
}

// Job is one queued message: what the sender needs beyond the raw MIME,
// which holds no Bcc.
type Job struct {
	ID          string    `json:"id"`
	UserID      string    `json:"userId"`
	From        string    `json:"from"`
	Recipients  []string  `json:"recipients"`
	SubmittedAt time.Time `json:"submittedAt"`
	// Auto is an automatic reply (#23): it keeps no Sent copy and gets no
	// delivery report, as nobody wrote it.
	Auto bool `json:"auto,omitempty"`
	// Forward is a copy of received mail for the user's verified outside
	// address (#23): no Sent copy and no report either.
	Forward bool `json:"forward,omitempty"`
	// Confirm is a forwarding confirmation code (#23), sent only to the
	// address waiting for it.
	Confirm bool `json:"confirm,omitempty"`
}

// ShortLivedPrefix starts the ID of a job whose objects nobody needs once it
// is sent: a forwarded copy or a confirmation code. The bucket deletes them
// after a month (infra/lib/data-stack.ts), so a job a mailbox keeps a copy of
// must never have it; the sender checks. No other ID in the bucket starts
// like it: ULIDs start with a digit, and SES's IDs are lowercase.
const ShortLivedPrefix = "TMP"

// Receipt tells the user what was queued.
type Receipt struct {
	ID        string
	MessageID string
}

// Submitter checks a message and queues it.
type Submitter struct {
	Directory  Directory
	Limits     Limits
	Outbox     Outbox
	SendLimits store.SendLimits
	// SendKeys is optional: without it, idempotency keys are ignored.
	SendKeys SendKeys
	// Files reads attachments; without it, a message with files is refused.
	Files Files
	Now   func() time.Time
	NewID func() string
	Log   *slog.Logger
}

// Submit checks that the author may send the message, builds it, counts it
// against the daily limits and queues it. Nothing is queued if a check
// fails, and the count is given back if queueing fails. With an idempotency
// key, a key already used answers with the message it queued, and a retry
// after a failure queues under the same ID, which the sender sends once.
func (s Submitter) Submit(ctx context.Context, author Author, m Message) (Receipt, error) {
	if err := m.Validate(); err != nil {
		return Receipt{}, err
	}
	m.From.Address = strings.ToLower(m.From.Address)
	// Checked before any key is claimed, so refused sends leave no keys.
	if err := MaySendAs(ctx, s.Directory, author.UserID, m.From.Address); err != nil {
		return Receipt{}, err
	}
	key := author.IdempotencyKey
	if key == "" || s.SendKeys == nil {
		return s.queue(ctx, author, m, s.NewID())
	}
	if !idempotencyKeyPattern.MatchString(key) {
		return Receipt{}, invalid("idempotency key: 16 to 64 letters, digits, '-' or '_'")
	}
	return s.queueOnce(ctx, author, m, key)
}

// queueOnce queues the message under its idempotency key's claim.
func (s Submitter) queueOnce(ctx context.Context, author Author, m Message, key string) (Receipt, error) {
	fp, err := fingerprint(m)
	if err != nil {
		return Receipt{}, err
	}
	claim, err := s.SendKeys.ClaimSend(ctx, author.UserID, key, s.NewID(), fp)
	if err != nil {
		return Receipt{}, err
	}
	if claim.Done {
		return Receipt{ID: claim.ID, MessageID: claim.MessageID}, nil
	}
	receipt, err := s.queue(ctx, author, m, claim.ID)
	// The request may be cancelled or out of time; the claim must still end.
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), keyWriteTimeout)
	defer cancel()
	if err != nil {
		if releaseErr := s.SendKeys.ReleaseSend(done, author.UserID, key, claim.Token); releaseErr != nil {
			err = errors.Join(err, releaseErr)
		}
		return Receipt{}, err
	}
	if err := s.SendKeys.FinishSend(done, author.UserID, key, claim.Token, receipt.MessageID); err != nil {
		// The message is queued: a retry within a minute is told it is in
		// progress, a later one queues it again under the same ID (sent once,
		// though its recipients count twice against the daily limit).
		s.logger().WarnContext(ctx, "send key not marked done", "userId", author.UserID, "outboundId", receipt.ID, "error", err)
	}
	return receipt, nil
}

// fingerprint identifies a message's content, so an idempotency key is
// never used for another message.
func fingerprint(m Message) (string, error) {
	data, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("outbound: fingerprint message: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (s Submitter) logger() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}

// queue builds a checked message, counts it and queues it under the
// outbound ID id.
func (s Submitter) queue(ctx context.Context, author Author, m Message, id string) (Receipt, error) {
	m, err := s.load(ctx, author.UserID, m)
	if err != nil {
		return Receipt{}, err
	}
	from := m.From.Address
	_, domainName, _ := strings.Cut(from, "@")
	now := s.Now().UTC()
	messageID := id + "@" + domainName
	raw, err := Build(m, messageID, now)
	if err != nil {
		return Receipt{}, err
	}
	recipients := m.Recipients()
	if err := s.Limits.CountSend(ctx, author.UserID, domainName, len(recipients), s.SendLimits); err != nil {
		return Receipt{}, err
	}
	job := Job{ID: id, UserID: author.UserID, From: from, Recipients: recipients, SubmittedAt: now}
	if err := s.Outbox.Put(ctx, job, raw); err != nil {
		// A queue that timed out may still have taken the message; the
		// refund then lets it go uncounted, which errs toward the user.
		err = fmt.Errorf("outbound: queue message %s: %w", id, err)
		if refundErr := s.Limits.RefundSend(ctx, author.UserID, domainName, len(recipients)); refundErr != nil {
			err = errors.Join(err, refundErr)
		}
		return Receipt{}, err
	}
	var fileBytes int64
	for _, f := range m.Attachments {
		fileBytes += int64(len(f.Data))
	}
	metrics.Emit(ctx, s.Log, "Submit", metrics.Count("MessagesQueued", 1), metrics.Count("Recipients", len(recipients)),
		metrics.Bytes("AttachmentBytes", fileBytes))
	return Receipt{ID: id, MessageID: "<" + messageID + ">"}, nil
}

// load reads the message's files, the forwarded ones first, and checks
// them together.
func (s Submitter) load(ctx context.Context, userID string, m Message) (Message, error) {
	return LoadFiles(ctx, s.Files, userID, m)
}

// LoadFiles reads a message's files, the forwarded ones first, into its
// attachments and checks them together: for a message to send, and for a
// draft, which keeps them (#86). Reading stops at the size limit, so twenty
// large uploads never all come into memory.
func LoadFiles(ctx context.Context, files Files, userID string, m Message) (Message, error) {
	if len(m.Attachments) == 0 && m.Forward == nil {
		return m, nil
	}
	if files == nil {
		return Message{}, invalid("attachments cannot be read here")
	}
	var loaded []Attachment
	budget := int64(MaxAttachmentBytes)
	if m.Forward != nil {
		forwarded, err := files.Forwarded(ctx, userID, *m.Forward, budget)
		if err != nil {
			return Message{}, err
		}
		for _, f := range forwarded {
			budget -= int64(len(f.Data))
		}
		loaded = append(loaded, forwarded...)
	}
	for _, a := range m.Attachments {
		id, ok := strings.CutPrefix(a.Ref, UploadRefPrefix)
		if !ok {
			return Message{}, invalid("attachment is not an upload")
		}
		data, err := files.Upload(ctx, userID, id, budget)
		if err != nil {
			return Message{}, err
		}
		budget -= int64(len(data))
		loaded = append(loaded, Attachment{Filename: a.Filename, ContentType: a.ContentType, Ref: a.Ref, Data: data})
	}
	m.Attachments, m.Forward = loaded, nil
	return m, m.CheckLoaded()
}

// MaySendAs allows a user to send as their own mailbox, or as an alias
// whose targets include one of their mailboxes on the alias's own domain
// (every member of a shared alias may send as it; alias-to-alias is not
// followed), on an active domain whose sending is not paused, unless the user
// is suspended. The submitter and, again, the sender check it, so a suspension
// after a message was queued stops it.
func MaySendAs(ctx context.Context, dir Directory, userID, from string) error {
	entry, err := dir.GetAddress(ctx, from)
	if err != nil {
		return fmt.Errorf("outbound: look up sender: %w", err)
	}
	_, domainName, _ := strings.Cut(from, "@")
	allowed := false
	switch {
	case entry == nil:
	case entry.Type == routing.AddressUser:
		allowed = entry.UserID == userID && !entry.Suspended
	case entry.Type == routing.AddressAlias:
		allowed, err = forwardsTo(ctx, dir, entry.Targets, userID, domainName)
		if err != nil {
			return err
		}
	}
	if !allowed {
		return ErrFromNotAllowed
	}
	domain, err := dir.GetDomain(ctx, domainName)
	if err != nil {
		return fmt.Errorf("outbound: look up sender domain: %w", err)
	}
	if domain == nil || domain.Status != routing.DomainActive {
		return ErrDomainNotActive
	}
	if domain.SendingPaused {
		return ErrSendingPaused
	}
	return nil
}

// forwardsTo reports whether one of an alias's targets is the mailbox, not
// suspended, of the user on the given domain.
func forwardsTo(ctx context.Context, dir Directory, targets []string, userID, domain string) (bool, error) {
	for _, raw := range targets {
		target := strings.ToLower(strings.TrimSpace(raw))
		if !strings.HasSuffix(target, "@"+domain) {
			continue
		}
		entry, err := dir.GetAddress(ctx, target)
		if err != nil {
			return false, fmt.Errorf("outbound: look up alias target: %w", err)
		}
		if entry != nil && entry.Type == routing.AddressUser && entry.UserID == userID && !entry.Suspended {
			return true, nil
		}
	}
	return false, nil
}
