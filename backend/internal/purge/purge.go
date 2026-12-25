// Package purge deletes for good the mail that has been in Trash or Junk for
// 30 days (#114), and all that a deleted mailbox left (#183). For the first it
// uses the store's own permanent delete, the one behind the webmail's button,
// so folder counters, the quota, the reference count of the raw message and the
// sync tombstone all stay right. Logs carry user IDs and counts, never an
// address.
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
	// settle is how long a deleted mailbox waits to be erased. A request or a
	// queued message that was under way may still write to it, and an item
	// written after the erasing would stay for good.
	settle = time.Hour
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
	ListDeletedUsers(ctx context.Context) ([]store.DeletedUser, error)
	EraseThreadIndex(ctx context.Context, userID string) error
	EraseDeletedUser(ctx context.Context, userID string, limit int32) (bool, error)
}

// Logins deletes the Cognito user of a deleted mailbox, by its sub. The API
// does it at once; this is for the times it could not. One that is no longer
// there is no error.
type Logins interface {
	DeleteLogin(ctx context.Context, sub string) error
}

// Purger empties old mail out of every mailbox's Trash and Junk, and erases
// deleted mailboxes.
type Purger struct {
	Mail   Mail
	Logins Logins
	Now    func() time.Time
	Log    *slog.Logger
}

// Summary counts what one run did. Deleted counts messages out of Trash and
// Junk, Erased deleted mailboxes that are gone completely, and Failed the
// folders and deleted mailboxes that had an error.
type Summary struct {
	Mailboxes, Deleted, Erased, Failed int
}

// Run goes through every mailbox of every domain once. A folder that fails is
// logged and does not stop the others, but fails the run at its end, so the
// alarm tells the operators. A run out of time leaves the rest to the next.
// Deleted mailboxes come last, so that a big one never holds up the others.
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
	if err == nil {
		err = p.eraseDeleted(ctx, &summary)
	}
	if errors.Is(err, errStopped) {
		p.Log.WarnContext(ctx, "purge stopped before its deadline: the next run continues")
		err = nil
	}
	p.Log.InfoContext(ctx, "purge done", "mailboxes", summary.Mailboxes, "deleted", summary.Deleted, "erased", summary.Erased, "failed", summary.Failed)
	if err == nil && summary.Failed > 0 {
		err = fmt.Errorf("purge: %d folders or deleted mailboxes failed", summary.Failed)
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
// So does a batch in which nothing could be deleted: the messages of a mailbox
// that was deleted during the run stay listed until eraseDeleted gets to it.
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
		deletedBefore := deleted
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
		if len(uids) < batch || deleted == deletedBefore {
			return deleted, nil
		}
	}
}

// eraseDeleted erases what the deleted mailboxes left. A big one can take more
// than one run; each continues where the last stopped.
func (p Purger) eraseDeleted(ctx context.Context, summary *Summary) error {
	users, err := p.Mail.ListDeletedUsers(ctx)
	if err != nil {
		return fmt.Errorf("purge: list deleted mailboxes: %w", err)
	}
	for _, user := range users {
		if p.Now().Sub(user.DeletedAt) < settle {
			continue
		}
		err := p.erase(ctx, user)
		switch {
		case errors.Is(err, errStopped):
			return err
		case err != nil:
			summary.Failed++
			p.Log.ErrorContext(ctx, "erasing a deleted mailbox failed", "userId", user.UserID, "cause", cause(err))
		default:
			summary.Erased++
		}
	}
	return nil
}

// erase deletes the sign-in first: the last call of EraseDeletedUser takes the
// mailbox off the list, and with it the only note of what is left to do.
func (p Purger) erase(ctx context.Context, user store.DeletedUser) error {
	if timeIsUp(ctx) {
		return errStopped
	}
	if user.Sub != "" {
		if err := p.Logins.DeleteLogin(ctx, user.Sub); err != nil {
			return err
		}
	}
	err := p.Mail.EraseThreadIndex(ctx, user.UserID)
	for done := false; err == nil && !done; {
		if timeIsUp(ctx) {
			return errStopped
		}
		done, err = p.Mail.EraseDeletedUser(ctx, user.UserID, batch)
	}
	if errors.Is(err, store.ErrNoSuchUser) {
		return nil // another run finished it
	}
	return err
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
