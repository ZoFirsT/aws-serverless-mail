// Package purge deletes for good the mail that has been in Trash or Junk for
// 30 days (#114). It uses the store's own permanent delete, the one behind the
// webmail's button, so folder counters, the quota, the reference count of the
// raw message and the sync tombstone all stay right. Logs carry user IDs and
// counts, never an address.
package purge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// KeepDays is how long Trash and Junk keep a message; the webmail says so
	// above both folders.
	KeepDays = 30
	// batch is how many messages are listed at a time.
	batch = 25
	// timeToStop is how long before the deadline no new batch is started; a
	// batch takes a few seconds at most.
	timeToStop = 30 * time.Second
)

// errStopped ends a run that is out of time.
var errStopped = errors.New("purge: out of time")

func purgedFolders() []routing.Folder {
	return []routing.Folder{routing.FolderTrash, routing.FolderJunk}
}

// Mail is the part of the store the purger uses.
type Mail interface {
	ListDomains(ctx context.Context) ([]store.DomainInfo, error)
	ListUsers(ctx context.Context, domain, cursor string, limit int) (store.UserPage, error)
	ListExpired(ctx context.Context, userID, folder string, before time.Time, limit int32) ([]int64, error)
	ExpungeMessage(ctx context.Context, userID, folder string, uid int64) error
}

// Purger empties old mail out of every mailbox's Trash and Junk.
type Purger struct {
	Mail Mail
	Now  func() time.Time
	Log  *slog.Logger
}

// Summary counts what one run did. Failed counts folders, not messages.
type Summary struct {
	Mailboxes, Deleted, Failed int
}

// Run goes through every mailbox of every domain once. A folder that fails is
// logged and does not stop the others, but fails the run at its end, so the
// alarm tells the operators. A run out of time leaves the rest to the next.
func (p Purger) Run(ctx context.Context) (Summary, error) {
	var summary Summary
	err := p.everyMailbox(ctx, func(userID string) error {
		summary.Mailboxes++
		for _, folder := range purgedFolders() {
			deleted, err := p.empty(ctx, userID, string(folder))
			summary.Deleted += deleted
			if errors.Is(err, errStopped) {
				return err
			}
			if err != nil {
				summary.Failed++
				p.Log.ErrorContext(ctx, "purge of a folder failed", "userId", userID, "folder", folder, "cause", cause(err))
			}
		}
		return nil
	})
	if errors.Is(err, errStopped) {
		p.Log.WarnContext(ctx, "purge stopped before its deadline: the next run continues")
		err = nil
	}
	p.Log.InfoContext(ctx, "purge done", "mailboxes", summary.Mailboxes, "deleted", summary.Deleted, "failed", summary.Failed)
	if err == nil && summary.Failed > 0 {
		err = fmt.Errorf("purge: %d folders failed", summary.Failed)
	}
	return summary, err
}

func (p Purger) everyMailbox(ctx context.Context, do func(userID string) error) error {
	domains, err := p.Mail.ListDomains(ctx)
	if err != nil {
		return fmt.Errorf("purge: list domains: %w", err)
	}
	for _, d := range domains {
		for cursor := ""; ; {
			page, err := p.Mail.ListUsers(ctx, d.Domain.Name, cursor, store.MaxUserPage)
			if err != nil {
				return fmt.Errorf("purge: list mailboxes: %w", err)
			}
			for _, user := range page.Users {
				if err := do(user.UserID); err != nil {
					return err
				}
			}
			if cursor = page.NextCursor; cursor == "" {
				break
			}
		}
	}
	return nil
}

// empty deletes a folder's old messages, a batch at a time. Each batch starts
// again at the oldest message, so it needs no cursor; the first error ends it.
func (p Purger) empty(ctx context.Context, userID, folder string) (int, error) {
	before := p.Now().AddDate(0, 0, -KeepDays)
	deleted := 0
	for {
		if timeIsUp(ctx) {
			return deleted, errStopped
		}
		uids, err := p.Mail.ListExpired(ctx, userID, folder, before, batch)
		if err != nil {
			return deleted, err
		}
		for _, uid := range uids {
			err := p.Mail.ExpungeMessage(ctx, userID, folder, uid)
			if errors.Is(err, store.ErrNoSuchMessage) {
				continue // moved out or deleted by its owner meanwhile
			}
			if err != nil {
				return deleted, err
			}
			deleted++
		}
		if len(uids) < batch {
			return deleted, nil
		}
	}
}

// timeIsUp tells whether the context is done, or its deadline is too near to
// start another batch.
func timeIsUp(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && time.Until(deadline) < timeToStop
}

// cause names why something failed without its text, which can carry a key, an
// ARN or the account ID.
func cause(err error) string {
	var apiErr smithy.APIError
	switch {
	case errors.As(err, &apiErr):
		return apiErr.ErrorCode()
	case errors.Is(err, store.ErrContention):
		return "contention"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "timeout"
	default:
		return "internal"
	}
}
