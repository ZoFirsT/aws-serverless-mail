package outbound

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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
)

// Author is the signed-in user who asks to send.
type Author struct {
	UserID string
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
}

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
	Now        func() time.Time
	NewID      func() string
}

// Submit checks that the author may send the message, builds it, counts it
// against the daily limits and queues it. Nothing is queued if a check
// fails, and the count is given back if queueing fails.
func (s Submitter) Submit(ctx context.Context, author Author, m Message) (Receipt, error) {
	if err := m.Validate(); err != nil {
		return Receipt{}, err
	}
	from := strings.ToLower(m.From.Address)
	m.From.Address = from
	_, domainName, _ := strings.Cut(from, "@")
	if err := MaySendAs(ctx, s.Directory, author.UserID, from); err != nil {
		return Receipt{}, err
	}
	now := s.Now().UTC()
	id := s.NewID()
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
		err = fmt.Errorf("outbound: queue message %s: %w", id, err)
		if refundErr := s.Limits.RefundSend(ctx, author.UserID, domainName, len(recipients)); refundErr != nil {
			err = errors.Join(err, refundErr)
		}
		return Receipt{}, err
	}
	return Receipt{ID: id, MessageID: "<" + messageID + ">"}, nil
}

// MaySendAs allows a user to send as their own mailbox, or as an alias
// whose targets include one of their mailboxes on the alias's own domain
// (every member of a shared alias may send as it; alias-to-alias is not
// followed), on an active domain. The submitter and, again, the sender check
// it, so a domain suspended after a message was queued stops it.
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
		allowed = entry.UserID == userID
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
	return nil
}

// forwardsTo reports whether one of an alias's targets is the user's mailbox
// on the given domain.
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
		if entry != nil && entry.Type == routing.AddressUser && entry.UserID == userID {
			return true, nil
		}
	}
	return false, nil
}
