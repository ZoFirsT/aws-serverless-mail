package forwarding

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// DailyLimit bounds one user's forwarded copies a day, apart from what
	// they may send: a loop or a flood stops here at worst.
	DailyLimit = 200
	// DedupeWindow is how long one received message (by its SES ID, which
	// a sender cannot choose) is not forwarded again, should ingest run twice.
	DedupeWindow = 7 * 24 * time.Hour
	// undoTimeout bounds each write that gives something back.
	undoTimeout = 3 * time.Second
)

// Outcome says what became of a message offered for forwarding. It never
// names an address, so it can be logged.
type Outcome string

// The outcomes, besides the reasons a message is skipped.
const (
	Sent          Outcome = "sent"
	Off           Outcome = "off"
	Duplicate     Outcome = "duplicate"
	Limit         Outcome = "limit"
	Unforwardable Outcome = "unforwardable"
)

// Settings reads the user's forwarding, and claims and counts copies.
type Settings interface {
	GetForwarding(ctx context.Context, userID string) (store.Forwarding, error)
	ClaimForward(ctx context.Context, userID, messageKey string, window time.Duration) (bool, error)
	ReleaseForward(ctx context.Context, userID, messageKey string) error
	CountForward(ctx context.Context, userID string, limit int) (bool, error)
	RefundForward(ctx context.Context, userID string) error
}

// Objects reads the raw message from the mail store.
type Objects interface {
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
}

// Incoming is a message just delivered to one mailbox.
type Incoming struct {
	// Mailbox is the user's own address, which the copy goes out from.
	Mailbox      string
	Folder       routing.Folder
	Verdicts     routing.Verdicts
	Message      *mailparse.Message
	RawKey       string
	SESMessageID string
}

// Forwarder sends a copy of a user's new mail to their verified outside
// address, through the outbox.
type Forwarder struct {
	Settings Settings
	Objects  Objects
	Outbox   outbound.Outbox
	Now      func() time.Time
}

// Marker is the user's loop marker: stable, and naming no address.
func Marker(userID string) string {
	sum := sha256.Sum256([]byte("forward:" + userID))
	return hex.EncodeToString(sum[:8])
}

// copyID is the outbound ID of a user's copy of a message to an address:
// always the same, so when a try that seemed to fail did queue the copy, the
// sender finds the next one sent already. Nobody keeps the copy, so the ID is
// short-lived.
func copyID(userID, to, messageID string) string {
	sum := sha256.Sum256([]byte("copy\x00" + userID + "\x00" + to + "\x00" + messageID))
	return outbound.ShortLivedPrefix + hex.EncodeToString(sum[:16])
}

// skip says why a message is not forwarded, or "". The copy goes out under
// the user's domain, so only Inbox mail whose From domain vouches for it
// (DMARC pass) and that SES found clean is forwarded, on the receipt's
// verdicts, not on headers a sender could write. A copy coming back is
// caught twice: by the user's loop marker, and by its From, which a copy
// always has as the user's own address, even if a target strips the marker.
func skip(userID string, in Incoming) Outcome {
	v := in.Verdicts
	switch {
	case in.Folder != routing.FolderInbox:
		return "folder"
	case v.DMARC != routing.VerdictPass || v.Spam != routing.VerdictPass || v.Virus == routing.VerdictFail:
		return "unverified"
	case in.Message == nil:
		return "unparsed"
	case slices.Contains(in.Message.Forwarded, Marker(userID)):
		return "loop"
	}
	for _, from := range in.Message.From {
		if strings.EqualFold(from.Email, in.Mailbox) {
			return "loop"
		}
	}
	return ""
}

// Forward queues a copy of in for the user, if they forward and in may go.
// A claim on the message is given back if the copy is not queued. An error
// means the copy was not queued.
func (f Forwarder) Forward(ctx context.Context, userID string, in Incoming) (Outcome, error) {
	fwd, err := f.Settings.GetForwarding(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("forwarding: read settings: %w", err)
	}
	if !fwd.Verified || fwd.Address == "" {
		return Off, nil
	}
	if why := skip(userID, in); why != "" {
		return why, nil
	}
	key := "ses:" + in.SESMessageID
	first, err := f.Settings.ClaimForward(ctx, userID, key, DedupeWindow)
	if err != nil {
		return "", fmt.Errorf("forwarding: claim: %w", err)
	}
	if !first {
		return Duplicate, nil
	}
	outcome, err := f.queue(ctx, userID, fwd.Address, in)
	if outcome != Sent {
		undo, done := undoContext(ctx)
		defer done()
		if releaseErr := f.Settings.ReleaseForward(undo, userID, key); releaseErr != nil {
			err = errors.Join(err, fmt.Errorf("forwarding: release: %w", releaseErr))
		}
	}
	return outcome, err
}

// undoContext is for giving back what a failed try took. It outlives ctx for
// a moment: the try may have failed because ctx ran out, and what stays taken
// would stop the retry.
func undoContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
}

// queue rewrites the message, then counts it, so mail that cannot be
// forwarded does not use up the day's copies, and puts it in the outbox.
func (f Forwarder) queue(ctx context.Context, userID, to string, in Incoming) (Outcome, error) {
	body, _, err := f.Objects.Get(ctx, in.RawKey)
	if err != nil {
		return "", fmt.Errorf("forwarding: read message: %w", err)
	}
	defer func() { _ = body.Close() }()
	raw, err := Rewrite(body, Options{From: in.Mailbox, Marker: Marker(userID)})
	switch {
	case errors.Is(err, ErrNotForwardable):
		return Unforwardable, nil
	case err != nil:
		return "", err
	}
	ok, err := f.Settings.CountForward(ctx, userID, DailyLimit)
	if err != nil {
		return "", fmt.Errorf("forwarding: count: %w", err)
	}
	if !ok {
		return Limit, nil
	}
	job := outbound.Job{ID: copyID(userID, to, in.SESMessageID), UserID: userID, From: in.Mailbox, Recipients: []string{to}, SubmittedAt: f.Now().UTC(), Forward: true}
	if err := f.Outbox.Put(ctx, job, raw); err != nil {
		err = fmt.Errorf("forwarding: queue: %w", err)
		undo, done := undoContext(ctx)
		defer done()
		if refundErr := f.Settings.RefundForward(undo, userID); refundErr != nil {
			err = errors.Join(err, fmt.Errorf("forwarding: refund: %w", refundErr))
		}
		return "", err
	}
	return Sent, nil
}
