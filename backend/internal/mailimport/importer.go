package mailimport

import (
	"bytes"
	"context"
	"fmt"
	"mime"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// Where received mail is kept: the webmail reads it there, and the
	// janitor removes it there once no mailbox has it.
	rawPrefix    = "inbound/"
	parsedPrefix = "parsed/"
	// uploads is how many messages are read, parsed and uploaded at a time.
	uploads = 8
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
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var result Result
	for _, f := range p.Folders {
		if !f.Own || f.New == 0 {
			continue
		}
		if err := i.Mailbox.EnsureFolder(ctx, userID, string(f.ID), f.Name); err != nil {
			return result, err
		}
	}
	next := i.upload(ctx, p)
	for _, m := range p.Messages {
		var up uploaded
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case ready := <-next:
			up = <-ready
		}
		if up.err != nil {
			return result, up.err
		}
		_, err := i.Mailbox.Deliver(ctx, store.Delivery{
			UserID: userID, Folder: m.Folder, SESMessageID: m.ID, BlobKey: rawPrefix + m.ID, Size: m.Size, InternalDate: m.Date,
			Message: up.parsed, Seen: m.Seen || m.draft(), Flagged: m.Flagged, Draft: m.draft(), Imported: true,
		})
		if err != nil {
			return result, fmt.Errorf("mailimport: %w", err)
		}
		result.Stored++
		if up.unreadable {
			result.Unreadable++
		}
		if i.Progress != nil {
			i.Progress(result.Stored)
		}
	}
	return result, nil
}

func (m Message) draft() bool { return m.Folder == store.DraftsFolder }

// upload starts the uploads, a few ahead of what is listed, and gives their
// results in order.
func (i Importer) upload(ctx context.Context, p Plan) <-chan chan uploaded {
	next := make(chan chan uploaded, uploads)
	go func() {
		for _, m := range p.Messages {
			ready := make(chan uploaded, 1)
			select {
			case <-ctx.Done():
				return
			case next <- ready:
			}
			go func() { ready <- i.uploadOne(ctx, p.export, m) }()
		}
	}()
	return next
}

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
