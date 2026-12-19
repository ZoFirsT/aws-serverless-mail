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
	ForgetBlob(ctx context.Context, key string) error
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

// unused is raw mail to delete, with the objects beside it.
type unused struct {
	key     string
	beside  []string
	counted bool
}

// Run compares the bucket with the mailboxes once and deletes what is unused.
// A run out of time leaves the rest to the next one.
func (j Janitor) Run(ctx context.Context) (Summary, error) {
	var sum Summary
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
	found, seen, err := j.find(ctx, use, &sum)
	if err != nil {
		return sum, err
	}
	err = j.remove(ctx, found, &sum)
	if err == nil {
		err = j.forget(ctx, use, seen, &sum)
	}
	if errors.Is(err, errStopped) {
		j.Log.WarnContext(ctx, "janitor stopped before its deadline: the next run continues")
		err = nil
	}
	j.Log.InfoContext(ctx, "janitor done", "young", sum.Young, "kept", sum.Kept, "deleted", sum.Deleted,
		"forgotten", sum.Forgotten, "unclaimed", sum.Unclaimed, "mismatched", sum.Mismatched)
	return sum, err
}

// find sorts every stored raw message, and returns the unused ones and the
// keys of all.
func (j Janitor) find(ctx context.Context, use store.BlobUse, sum *Summary) ([]unused, map[string]bool, error) {
	before := j.Now().AddDate(0, 0, -KeepDays)
	var found []unused
	seen := map[string]bool{}
	for _, a := range areas() {
		err := j.Bucket.List(ctx, a.prefix, func(page []Object) error {
			for _, o := range page {
				seen[o.Key] = true
				if j.isUnused(ctx, a, o, use, before, sum) {
					_, counted := use.Refs[o.Key]
					found = append(found, unused{key: o.Key, beside: a.beside(strings.TrimPrefix(o.Key, a.prefix)), counted: counted})
				}
			}
			return ctx.Err()
		})
		if err != nil {
			return nil, nil, fmt.Errorf("janitor: list %s: %w", a.prefix, err)
		}
	}
	return found, seen, nil
}

// isUnused decides about one object. Both the messages and the count must say
// that nobody uses it; when they disagree it stays.
func (j Janitor) isUnused(ctx context.Context, a area, o Object, use store.BlobUse, before time.Time, sum *Summary) bool {
	kept := use.Kept[o.Key]
	refs, counted := use.Refs[o.Key]
	switch {
	case !o.Modified.Before(before):
		sum.Young++
		return false
	case counted && kept != (refs > 0):
		sum.Mismatched++
		if sum.Mismatched <= maxNamed {
			j.Log.WarnContext(ctx, "raw mail left alone: its count and its messages disagree", "key", o.Key, "refs", refs, "kept", kept)
		}
		return false
	case kept:
		sum.Kept++
		return false
	case !counted && a.received:
		sum.Unclaimed++
		if sum.Unclaimed <= maxNamed {
			j.Log.WarnContext(ctx, "received mail that never reached a mailbox is kept", "key", o.Key)
		}
		return false
	}
	return true
}

// remove deletes the raw mail last, and then its count: after a failure the
// next run finds what is left.
func (j Janitor) remove(ctx context.Context, found []unused, sum *Summary) error {
	for len(found) > 0 {
		if timeIsUp(ctx) {
			return errStopped
		}
		now := found[:min(batch, len(found))]
		found = found[len(now):]
		var beside, raw []string
		for _, u := range now {
			beside, raw = append(beside, u.beside...), append(raw, u.key)
		}
		for _, keys := range [][]string{beside, raw} {
			if err := j.Bucket.Delete(ctx, keys); err != nil {
				return fmt.Errorf("janitor: delete unused mail: %w", err)
			}
		}
		sum.Deleted += len(now)
		for _, u := range now {
			if !u.counted {
				continue
			}
			if err := j.Records.ForgetBlob(ctx, u.key); err != nil {
				return fmt.Errorf("janitor: %w", err)
			}
		}
	}
	return nil
}

// forget removes the counts of raw mail that was gone before this run.
func (j Janitor) forget(ctx context.Context, use store.BlobUse, seen map[string]bool, sum *Summary) error {
	for key, refs := range use.Refs {
		if refs > 0 || use.Kept[key] || seen[key] {
			continue
		}
		if timeIsUp(ctx) {
			return errStopped
		}
		if err := j.Records.ForgetBlob(ctx, key); err != nil {
			return fmt.Errorf("janitor: %w", err)
		}
		sum.Forgotten++
	}
	return nil
}

// errStopped ends a run that is out of time.
var errStopped = errors.New("janitor: out of time")

// timeIsUp tells whether the context is done, or its deadline is too near to
// start another batch.
func timeIsUp(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && time.Until(deadline) < timeToStop
}
