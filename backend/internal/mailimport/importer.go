package mailimport

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"mime"
	"sync"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// Where received mail is kept: the webmail reads it there, and the
	// janitor removes it there once no mailbox has it.
	rawPrefix    = "inbound/"
	parsedPrefix = "parsed/"
	// How many messages, and bytes of them, are read, parsed and uploaded at a
	// time. A message takes several times its size in memory.
	maxUploads     = 16
	maxUploadBytes = 64 << 20
)

// Mailbox is the part of the store an import writes to.
type Mailbox interface {
	EnsureFolder(ctx context.Context, userID, id, name string) error
	Deliver(ctx context.Context, d store.Delivery) (store.Delivered, error)
}

// Objects is the mail store.
type Objects interface {
	Put(ctx context.Context, key string, body []byte, contentType string) error
	PutJSON(ctx context.Context, key string, v any) error
}

// Importer stores mail as the ingest does, but offers none of it to
// automatic replies, forwarding or notifications: it is old.
type Importer struct {
	Mailbox Mailbox
	Objects Objects
	// Progress, when set, hears how many messages are stored, after each.
	Progress func(done int)

	maxAhead int64 // instead of maxUploadBytes, for tests
}

// Result counts what Run stored. Unreadable messages are stored too, as
// placeholders with the raw message to download.
type Result struct {
	Stored, Unreadable int
}

// uploaded is a message whose files are stored, ready to be listed.
type uploaded struct {
	parsed     *mailparse.Message
	unreadable bool
	err        error
}

// Run stores the messages of a plan. Files are uploaded some at a time, but
// messages are listed one by one in the order of the plan. It stops at the
// first failure; the next run goes on from there.
func (i Importer) Run(ctx context.Context, userID string, p Plan) (Result, error) {
	var result Result
	for _, f := range p.Folders {
		if !f.Own || f.New == 0 {
			continue
		}
		if err := i.Mailbox.EnsureFolder(ctx, userID, string(f.ID), f.Name); err != nil {
			return result, err
		}
	}
	for left := p.Messages; len(left) > 0; {
		batch := left[:i.batch(left)]
		left = left[len(batch):]
		for n, up := range i.upload(ctx, p.export, batch) {
			if err := errors.Join(ctx.Err(), up.err); err != nil {
				return result, err
			}
			if err := i.deliver(ctx, userID, batch[n], up.parsed); err != nil {
				return result, err
			}
			result.Stored++
			if up.unreadable {
				result.Unreadable++
			}
			if i.Progress != nil {
				i.Progress(result.Stored)
			}
		}
	}
	return result, nil
}

// batch is how many of the messages to upload together: at least one.
func (i Importer) batch(left []Message) int {
	room := cmp.Or(i.maxAhead, maxUploadBytes)
	for n, m := range left[:min(len(left), maxUploads)] {
		if room -= m.Size; room < 0 {
			return max(n, 1)
		}
	}
	return min(len(left), maxUploads)
}

func (i Importer) upload(ctx context.Context, e *Export, batch []Message) []uploaded {
	ups := make([]uploaded, len(batch))
	var all sync.WaitGroup
	for n, m := range batch {
		all.Go(func() { ups[n] = i.uploadOne(ctx, e, m) })
	}
	all.Wait()
	return ups
}

func (i Importer) deliver(ctx context.Context, userID string, m Message, parsed *mailparse.Message) error {
	_, err := i.Mailbox.Deliver(ctx, store.Delivery{
		UserID: userID, Folder: m.Folder, SESMessageID: m.ID, BlobKey: rawPrefix + m.ID, Size: m.Size, InternalDate: m.Date,
		Message: parsed, Seen: m.Seen || m.draft(), Flagged: m.Flagged, Draft: m.draft(), Imported: true,
	})
	if err != nil {
		return fmt.Errorf("mailimport: %w", err)
	}
	return nil
}

func (m Message) draft() bool { return m.Folder == store.DraftsFolder }

func (i Importer) uploadOne(ctx context.Context, e *Export, m Message) uploaded {
	c, err := e.load(m.at)
	if err != nil {
		return uploaded{err: err}
	}
	parsed, unreadable := parse(c, m.draft())
	if err := i.Objects.Put(ctx, rawPrefix+m.ID, c.raw, "message/rfc822"); err != nil {
		return uploaded{err: fmt.Errorf("mailimport: %w", err)}
	}
	if err := i.Objects.PutJSON(ctx, parsedPrefix+m.ID+".json", parsed); err != nil {
		return uploaded{err: fmt.Errorf("mailimport: %w", err)}
	}
	return uploaded{parsed: parsed, unreadable: unreadable}
}

func parse(c cleaned, draft bool) (msg *mailparse.Message, unreadable bool) {
	read := mailparse.Parse
	if draft {
		read = mailparse.ParseDraft
	}
	msg, err := read(bytes.NewReader(c.raw))
	if err != nil {
		subject, decodeErr := new(mime.WordDecoder).DecodeHeader(c.subject)
		if decodeErr != nil {
			subject = c.subject
		}
		return ingest.Placeholder(subject, err), true
	}
	if draft {
		// As a draft written here: it gets a new ID with every save.
		msg.MessageID = ""
	}
	return msg, false
}
