package autoreply

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// Settings reads a user's automatic reply and sender name, and claims and
// counts replies.
type Settings interface {
	GetVacation(ctx context.Context, userID string) (store.Vacation, error)
	GetSenderName(ctx context.Context, userID string) (string, error)
	ClaimAutoReply(ctx context.Context, userID, sender string, window time.Duration) (bool, error)
	ReleaseAutoReply(ctx context.Context, userID, sender string) error
	CountAutoReply(ctx context.Context, userID string, limit int) (bool, error)
}

// Responder answers mail for users who are away, through the same outbox
// as mail they write.
type Responder struct {
	Settings  Settings
	Directory outbound.Directory
	Outbox    outbound.Outbox
	Now       func() time.Time
	NewID     func() string
}

// Respond queues an automatic reply to in for the user, if they are away and
// in may be answered. What can be checked is checked before the sender's
// turn is claimed, and a claim whose reply is not queued is given back. An
// error means the reply was not queued.
func (r Responder) Respond(ctx context.Context, userID string, in Incoming) (Outcome, error) {
	now := r.Now().UTC()
	v, err := r.Settings.GetVacation(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("autoreply: read settings: %w", err)
	}
	if !v.ActiveAt(now) {
		return Off, nil
	}
	if why := Skip(in); why != "" {
		return why, nil
	}
	name, err := r.Settings.GetSenderName(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("autoreply: read sender name: %w", err)
	}
	m := Reply(v, name, in)
	if strings.TrimSpace(m.Text) == "" || m.Validate() != nil {
		return Invalid, nil // the API keeps an empty reply from being turned on; the store may still hold one
	}
	err = outbound.MaySendAs(ctx, r.Directory, userID, m.From.Address)
	switch {
	case errors.Is(err, outbound.ErrFromNotAllowed), errors.Is(err, outbound.ErrDomainNotActive):
		return NotSendable, nil // a catch-all address, say: the sender would refuse it
	case err != nil:
		return "", fmt.Errorf("autoreply: check sender: %w", err)
	}
	sender := m.To[0].Address
	first, err := r.Settings.ClaimAutoReply(ctx, userID, sender, Window)
	if err != nil || !first {
		if err != nil {
			return "", fmt.Errorf("autoreply: claim: %w", err)
		}
		return Recent, nil
	}
	outcome, err := r.queue(ctx, userID, m, now)
	if outcome != Sent {
		if releaseErr := r.Settings.ReleaseAutoReply(ctx, userID, sender); releaseErr != nil {
			err = errors.Join(err, fmt.Errorf("autoreply: release: %w", releaseErr))
		}
	}
	return outcome, err
}

// queue counts the reply against the user's daily limit and puts it in the outbox.
func (r Responder) queue(ctx context.Context, userID string, m outbound.Message, now time.Time) (Outcome, error) {
	ok, err := r.Settings.CountAutoReply(ctx, userID, DailyLimit)
	if err != nil {
		return "", fmt.Errorf("autoreply: count: %w", err)
	}
	if !ok {
		return Limit, nil
	}
	_, domain, _ := strings.Cut(m.From.Address, "@")
	id := r.NewID()
	raw, err := outbound.Build(m, id+"@"+domain, now)
	if err != nil {
		return "", fmt.Errorf("autoreply: build: %w", err)
	}
	job := outbound.Job{ID: id, UserID: userID, From: m.From.Address, Recipients: m.Recipients(), SubmittedAt: now, Auto: true}
	if err := r.Outbox.Put(ctx, job, raw); err != nil {
		return "", fmt.Errorf("autoreply: queue: %w", err)
	}
	return Sent, nil
}
