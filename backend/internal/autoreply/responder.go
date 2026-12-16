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

// Sent is the outcome of a reply put in the outbox.
const Sent = "sent"

// Settings reads a user's automatic reply and claims a sender's turn.
type Settings interface {
	GetVacation(ctx context.Context, userID string) (store.Vacation, error)
	ClaimAutoReply(ctx context.Context, userID, sender string, window time.Duration) (bool, error)
}

// Limits counts a reply against the user's and domain's daily sends.
type Limits interface {
	CountSend(ctx context.Context, userID, domain string, n int, limits store.SendLimits) error
}

// Responder answers mail for users who are away, through the same outbox
// as mail they write.
type Responder struct {
	Settings   Settings
	Limits     Limits
	SendLimits store.SendLimits
	Outbox     outbound.Outbox
	Now        func() time.Time
	NewID      func() string
}

// Respond queues an automatic reply to in for the user, if they are away and
// in may be answered. The outcome names what happened without an address:
// Sent, "off", "recent" (answered within Window), "limit", or why in is
// skipped. An error means the reply may not have been queued.
func (r Responder) Respond(ctx context.Context, userID string, in Incoming) (string, error) {
	now := r.Now().UTC()
	v, err := r.Settings.GetVacation(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("autoreply: read settings: %w", err)
	}
	if !v.ActiveAt(now) {
		return "off", nil
	}
	if why := Skip(in); why != "" {
		return why, nil
	}
	first, err := r.Settings.ClaimAutoReply(ctx, userID, in.ReturnPath, Window)
	if err != nil {
		return "", fmt.Errorf("autoreply: claim: %w", err)
	}
	if !first {
		return "recent", nil
	}
	m := Reply(v, in, "")
	_, domain, _ := strings.Cut(m.From.Address, "@")
	err = r.Limits.CountSend(ctx, userID, domain, 1, r.SendLimits)
	switch {
	case errors.Is(err, store.ErrSendLimit):
		return "limit", nil
	case err != nil:
		return "", fmt.Errorf("autoreply: count send: %w", err)
	}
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
