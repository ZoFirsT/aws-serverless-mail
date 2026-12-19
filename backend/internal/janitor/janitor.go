// Package janitor deletes stored mail that no mailbox uses any more (#114):
// the raw message, its parsed form and its envelope. A permanent delete only
// takes a message out of its mailbox, since other mailboxes may share the raw
// mail; this job removes what nobody is left to share. It compares every
// stored object with every message once a week, and deletes only what is
// provably unused. The bucket keeps deleted objects as old versions for 30
// more days. Logs carry object keys and counts, never an address.
package janitor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// KeepDays is how old an object must be. Until then a queue may still
	// hold its message: for 14 days, and 14 more if it is redriven.
	KeepDays = 30
	// batch is how many messages are deleted at a time. Each has at most
	// three objects, and S3 deletes at most 1000 in one request.
	batch = 250
	// timeToStop is how long before the deadline no new batch is started.
	timeToStop = 30 * time.Second
	// maxNamed bounds how many odd objects one run names in its log.
	maxNamed = 20
)

// Object is one stored object.
type Object struct {
	Key      string
	Modified time.Time
}

// Bucket is the mail store.
type Bucket interface {
	// List calls visit with every object under prefix, some at a time.
	List(ctx context.Context, prefix string, visit func([]Object) error) error
	// Delete removes objects; one that is gone already is no error.
	Delete(ctx context.Context, keys []string) error
}

// Records says which raw mail is in use.
type Records interface {
	BlobUse(ctx context.Context) (store.BlobUse, error)
	// ForgetBlob removes the count of raw mail unless it is in use, and says
	// whether the count is gone.
	ForgetBlob(ctx context.Context, key string) (bool, error)
}

// Janitor removes unused mail.
type Janitor struct {
	Bucket  Bucket
	Records Records
	Now     func() time.Time
	Log     *slog.Logger
}

// Summary counts what one run did and found.
type Summary struct {
	// Young is the raw mail too new to judge, Kept the older mail in use.
	Young, Kept int
	// Deleted is the unused raw mail removed, Forgotten the counts of raw
	// mail that was gone already (a replaced draft's, for one).
	Deleted, Forgotten int
	// Unclaimed is received mail that never reached a mailbox and is not
	// tagged to expire: its ingest failed. It stays, for the operators.
	Unclaimed int
	// Mismatched is raw mail whose count and messages disagree. It stays.
	Mismatched int
}

// area is one prefix that holds raw mail, and what is stored next to it.
type area struct {
	prefix string
	// beside names the objects that go with the raw mail of an ID.
	beside func(id string) []string
	// received mail is kept if it never reached a mailbox.
	received bool
}

func areas() []area {
	parsed := func(id string) []string { return []string{"parsed/" + id + ".json"} }
	return []area{
		{prefix: "inbound/", beside: parsed, received: true},
		{prefix: "outbound/", beside: func(id string) []string { return append(parsed(id), "envelopes/"+id+".json") }},
		{prefix: "dsn/", beside: parsed},
		{prefix: "drafts/", beside: func(id string) []string { return parsed("draft-" + id) }},
	}
}

// rawMail is one stored raw message, with the names of the objects beside it.
type rawMail struct {
	key      string
	beside   []string
	modified time.Time
	received bool
}

// verdict is what the janitor makes of one raw message.
type verdict int

const (
	unused verdict = iota
	young
	kept
	unclaimed
	mismatched
)

// Run compares the bucket with the mailboxes once and deletes what is unused.
// The bucket is listed first, so every message written since is seen. The
// table is then read twice, because a scan is no snapshot: a message moved
// while it runs can be missed, and one scan's word deletes nothing.
func (j Janitor) Run(ctx context.Context) (Summary, error) {
	var sum Summary
	stored, err := j.list(ctx)
	if err != nil {
		return sum, err
	}
	use, err := j.Records.BlobUse(ctx)
	if err != nil {
		return sum, fmt.Errorf("janitor: %w", err)
	}
	// Every delivery counts its raw mail. No count at all means a new
	// installation or the wrong table, and nothing to judge the bucket by.
	if len(use.Refs) == 0 {
		j.Log.InfoContext(ctx, "no mail counted: nothing to clean")
		return sum, nil
	}
	found := j.findUnused(ctx, stored, use, &sum)
	if len(found) > 0 {
		again, err := j.Records.BlobUse(ctx)
		if err != nil {
			return sum, fmt.Errorf("janitor: look again: %w", err)
		}
		found = stillUnused(found, again, &sum)
	}
	err = errors.Join(j.remove(ctx, found, use, &sum), j.forget(ctx, stored, use, &sum))
	j.Log.InfoContext(ctx, "janitor done", "young", sum.Young, "kept", sum.Kept, "deleted", sum.Deleted,
		"forgotten", sum.Forgotten, "unclaimed", sum.Unclaimed, "mismatched", sum.Mismatched)
	return sum, err
}

// list reads every stored raw message.
func (j Janitor) list(ctx context.Context) ([]rawMail, error) {
	var stored []rawMail
	for _, a := range areas() {
		err := j.Bucket.List(ctx, a.prefix, func(page []Object) error {
			for _, o := range page {
				stored = append(stored, rawMail{
					key: o.Key, beside: a.beside(strings.TrimPrefix(o.Key, a.prefix)), modified: o.Modified, received: a.received,
				})
			}
			return ctx.Err()
		})
		if err != nil {
			return nil, fmt.Errorf("janitor: list %s: %w", a.prefix, err)
		}
	}
	return stored, nil
}

// findUnused counts what is stored by verdict, names what is odd in the log,
// and returns the rest: what the first reading of the table calls unused.
func (j Janitor) findUnused(ctx context.Context, stored []rawMail, use store.BlobUse, sum *Summary) []rawMail {
	before := j.Now().AddDate(0, 0, -KeepDays)
	var found []rawMail
	for _, m := range stored {
		switch judge(m, use, before) {
		case unused:
			found = append(found, m)
		case young:
			sum.Young++
		case kept:
			sum.Kept++
		case unclaimed:
			if sum.Unclaimed++; sum.Unclaimed <= maxNamed {
				j.Log.WarnContext(ctx, "received mail that never reached a mailbox is kept", "key", m.key)
			}
		case mismatched:
			if sum.Mismatched++; sum.Mismatched <= maxNamed {
				j.Log.WarnContext(ctx, "raw mail left alone: its count and its messages disagree",
					"key", m.key, "refs", use.Refs[m.key], "kept", use.Kept[m.key])
			}
		}
	}
	return found
}

// judge decides about one raw message. Both the messages and the count must
// say that nobody uses it; when they disagree it stays.
func judge(m rawMail, use store.BlobUse, before time.Time) verdict {
	inMailbox := use.Kept[m.key]
	refs, counted := use.Refs[m.key]
	switch {
	case !m.modified.Before(before):
		return young
	case counted && inMailbox != (refs > 0):
		return mismatched
	case inMailbox:
		return kept
	case !counted && m.received:
		return unclaimed
	}
	return unused
}

// stillUnused leaves out what the second reading of the table found in use.
func stillUnused(found []rawMail, again store.BlobUse, sum *Summary) []rawMail {
	var still []rawMail
	for _, m := range found {
		if again.Kept[m.key] || again.Refs[m.key] > 0 {
			sum.Kept++
			continue
		}
		still = append(still, m)
	}
	return still
}

// remove deletes the raw mail last, and then its count: after a failure the
// next run finds what is left. A batch that fails does not stop the others.
func (j Janitor) remove(ctx context.Context, found []rawMail, use store.BlobUse, sum *Summary) error {
	var errs []error
	for now := range slices.Chunk(found, batch) {
		if timeIsUp(ctx) {
			return errors.Join(append(errs, errStopped)...)
		}
		if err := j.removeBatch(ctx, now, use); err != nil {
			errs = append(errs, err)
			continue
		}
		sum.Deleted += len(now)
	}
	return errors.Join(errs...)
}

func (j Janitor) removeBatch(ctx context.Context, now []rawMail, use store.BlobUse) error {
	var beside, raw []string
	for _, m := range now {
		beside, raw = append(beside, m.beside...), append(raw, m.key)
	}
	for _, keys := range [][]string{beside, raw} {
		if err := j.Bucket.Delete(ctx, keys); err != nil {
			return fmt.Errorf("janitor: delete unused mail: %w", err)
		}
	}
	for _, m := range now {
		if _, counted := use.Refs[m.key]; !counted {
			continue
		}
		gone, err := j.Records.ForgetBlob(ctx, m.key)
		if err != nil {
			return fmt.Errorf("janitor: %w", err)
		}
		if !gone {
			// Someone began to use it after the second look. The bucket
			// still has it as an old version: an operator can restore it.
			return fmt.Errorf("%w: restore %s", errInUse, m.key)
		}
	}
	return nil
}

// forget removes the counts of raw mail that was gone before this run.
func (j Janitor) forget(ctx context.Context, stored []rawMail, use store.BlobUse, sum *Summary) error {
	there := make(map[string]bool, len(stored))
	for _, m := range stored {
		there[m.key] = true
	}
	for key, refs := range use.Refs {
		if refs > 0 || use.Kept[key] || there[key] {
			continue
		}
		if timeIsUp(ctx) {
			return errStopped
		}
		gone, err := j.Records.ForgetBlob(ctx, key)
		if err != nil {
			return fmt.Errorf("janitor: %w", err)
		}
		if gone {
			sum.Forgotten++
		}
	}
	return nil
}

var (
	// errStopped ends a run that is out of time. It fails the run, so that an
	// operator hears of a job that no longer finishes; the next run goes on.
	errStopped = errors.New("janitor: out of time before everything was cleaned")
	errInUse   = errors.New("janitor: deleted raw mail is in use again")
)

// timeIsUp tells whether the context is done, or its deadline is too near to
// start another batch.
func timeIsUp(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && time.Until(deadline) < timeToStop
}
