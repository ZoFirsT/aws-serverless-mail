package outbound

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	Email  string
	Domain string
}

// Directory answers who may send as an address.
type Directory interface {
	routing.Directory
}

// Limits counts recipients against the daily send limits.
type Limits interface {
	CountSend(ctx context.Context, userID, domain string, n int, limits store.SendLimits) error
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

// Submit checks that the author may send the message, counts it against the
// daily limits, builds it and queues it. Nothing is queued if a check fails.
func (s Submitter) Submit(ctx context.Context, author Author, m Message) (Receipt, error) {
	if err := m.Validate(); err != nil {
		return Receipt{}, err
	}
	from := strings.ToLower(m.From.Address)
	m.From.Address = from
	_, domainName, _ := strings.Cut(from, "@")
	if err := s.checkSender(ctx, author, from, domainName); err != nil {
		return Receipt{}, err
	}
	recipients := m.Recipients()
	if err := s.Limits.CountSend(ctx, author.UserID, domainName, len(recipients), s.SendLimits); err != nil {
		return Receipt{}, err
	}
	now := s.Now().UTC()
	id := s.NewID()
	messageID := id + "@" + domainName
	raw, err := Build(m, messageID, now)
	if err != nil {
		return Receipt{}, err
	}
	job := Job{ID: id, UserID: author.UserID, From: from, Recipients: recipients, SubmittedAt: now}
	if err := s.Outbox.Put(ctx, job, raw); err != nil {
		return Receipt{}, fmt.Errorf("outbound: queue message %s: %w", id, err)
	}
	return Receipt{ID: id, MessageID: "<" + messageID + ">"}, nil
}

// checkSender allows the author's own address, or an alias on the author's
// domain that forwards to the author, on an active domain.
func (s Submitter) checkSender(ctx context.Context, author Author, from, domainName string) error {
	own := strings.ToLower(author.Email)
	if from != own {
		if domainName != strings.ToLower(author.Domain) {
			return ErrFromNotAllowed
		}
		entry, err := s.Directory.GetAddress(ctx, from)
		if err != nil {
			return fmt.Errorf("outbound: look up sender: %w", err)
		}
		if entry == nil || entry.Type != routing.AddressAlias || !slices.Contains(entry.Targets, own) {
			return ErrFromNotAllowed
		}
	}
	domain, err := s.Directory.GetDomain(ctx, domainName)
	if err != nil {
		return fmt.Errorf("outbound: look up sender domain: %w", err)
	}
	if domain == nil || domain.Status != routing.DomainActive {
		return ErrDomainNotActive
	}
	return nil
}
