// Package mailparse turns a raw RFC 5322 message into what the mailbox stores:
// addresses, thread headers, a plain-text body, sanitized HTML, a snippet and
// attachment metadata. Attachment bodies are measured, not kept: they stay in
// the raw message on S3 and are extracted on download (ADR-005).
package mailparse

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // legacy charsets, including TIS-620 and windows-874
	"github.com/emersion/go-message/mail"
)

const (
	// maxMessageBytes is above the 40 MB SES receiving limit, as a backstop.
	maxMessageBytes = 50 << 20
	maxParts        = 100
	maxDepth        = 10
	// maxTextBytes caps each stored body; the full text stays in the raw message.
	maxTextBytes       = 1 << 20
	snippetRunes       = 200
	searchTextMaxBytes = 2048
	// searchSourceBytes bounds the body text scanned for SearchText.
	searchSourceBytes = 4096

	// Input guards against memory amplification in header parsing: a 40 MB
	// message of tiny header lines would otherwise allocate gigabytes.
	maxHeaderBytes = 256 << 10
	maxLines       = 1_000_000
	maxLineBytes   = 1 << 20

	// Caps on header-derived fields stored in DynamoDB (400 KB item limit).
	maxSubjectBytes  = 1024
	maxAddresses     = 100
	maxReferences    = 21 // the thread root plus the 20 most recent
	maxIDBytes       = 998
	maxFilenameBytes = 255
)

// ErrTooComplex rejects messages built to exhaust the parser: too many or too
// deeply nested parts, an oversized header, or too many or too long lines.
var ErrTooComplex = errors.New("mailparse: message is too complex to parse safely")

// Address is one mailbox from an address header.
type Address struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
}

// Attachment describes one non-body MIME part. PartPath uses IMAP numbering ("1.2").
type Attachment struct {
	PartPath    string `json:"part"`
	Filename    string `json:"filename,omitempty"`
	ContentType string `json:"contentType"`
	ContentID   string `json:"contentId,omitempty"`
	Inline      bool   `json:"inline,omitempty"`
	Size        int64  `json:"size"`
}

// Message is the parsed form stored as parsed.json. Date is zero when the
// header is missing or unparseable; callers fall back to the receipt time.
// Warnings lists parts that could only be read partly.
type Message struct {
	MessageID  string    `json:"messageId,omitempty"`
	InReplyTo  []string  `json:"inReplyTo,omitempty"`
	References []string  `json:"references,omitempty"`
	Subject    string    `json:"subject"`
	From       []Address `json:"from,omitempty"`
	To         []Address `json:"to,omitempty"`
	Cc         []Address `json:"cc,omitempty"`
	// Bcc is read only from a draft (ParseDraft): received mail that kept
	// the header does not show who else got it.
	Bcc         []Address    `json:"bcc,omitempty"`
	ReplyTo     []Address    `json:"replyTo,omitempty"`
	Date        time.Time    `json:"date"`
	Text        string       `json:"text"`
	HTML        string       `json:"html,omitempty"`
	Snippet     string       `json:"snippet"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Warnings    []string     `json:"warnings,omitempty"`
	// Automated says why the message was sent by a program or to a list
	// (RFC 3834 and common practice), or is empty: an auto-reply must not
	// answer it. It is not kept with the parsed message.
	Automated string `json:"-"`
	// Forwarded are the markers of the forwarders this message has passed
	// (LoopHeader), so a copy that comes back is not forwarded
	// again. They are not kept with the parsed message.
	Forwarded []string `json:"-"`
}

// Parse reads one raw message. Bad header values, unknown charsets, corrupt
// parts and a truncated MIME tree are tolerated: the affected field is left
// empty or partial and noted in Warnings. Parse fails only when the top-level
// header cannot be read, or with ErrTooComplex; the caller keeps the raw
// message either way.
func Parse(r io.Reader) (*Message, error) {
	return parse(r, false)
}

// ParseDraft reads a draft of the user's own (#18), as Parse does, keeping
// its Bcc.
func ParseDraft(r io.Reader) (*Message, error) {
	return parse(r, true)
}

func parse(r io.Reader, withBcc bool) (*Message, error) {
	guard := &inputGuard{r: io.LimitReader(r, maxMessageBytes)}
	input := bufio.NewReaderSize(guard, maxHeaderBytes)
	if err := checkHeaderSize(input); err != nil {
		return nil, err
	}
	entity, err := message.Read(input)
	if guard.err != nil {
		return nil, guard.err
	}
	if err != nil && !isRecoverable(err) {
		return nil, fmt.Errorf("mailparse: read message: %w", err)
	}

	msg := parseHeaders(mail.Header{Header: entity.Header})
	if withBcc {
		msg.Bcc = addresses(mail.Header{Header: entity.Header}, "Bcc")
	}
	body, err := parseBody(entity)
	if guard.err != nil {
		return nil, guard.err
	}
	if err != nil {
		return nil, err
	}
	msg.Text, msg.HTML, msg.Attachments, msg.Warnings = body.text, body.html, body.attachments, body.warnings
	if msg.Text == "" && msg.HTML != "" {
		msg.Text = htmlToText(msg.HTML)
	}
	msg.Snippet = snippet(msg.Text)
	return msg, nil
}

// ThreadParents lists the message IDs this message replies to, oldest first:
// References, then any In-Reply-To ID that References missed.
func (m *Message) ThreadParents() []string {
	seen := make(map[string]bool, len(m.References)+len(m.InReplyTo))
	var parents []string
	for _, ids := range [][]string{m.References, m.InReplyTo} {
		for _, id := range ids {
			if id != "" && !seen[id] {
				seen[id] = true
				parents = append(parents, id)
			}
		}
	}
	return parents
}

// HasAttachments reports whether any part is a real attachment, not an inline image.
func (m *Message) HasAttachments() bool {
	for _, a := range m.Attachments {
		if !a.Inline {
			return true
		}
	}
	return false
}

// SearchText is a bounded, lowercase blob of subject, addresses and body for
// substring search.
func (m *Message) SearchText() string {
	fields := []string{m.Subject}
	for _, list := range [][]Address{m.From, m.To, m.Cc} {
		for _, a := range list {
			fields = append(fields, a.Name, a.Email)
		}
	}
	fields = append(fields, truncateBytes(m.Text, searchSourceBytes))
	compact := strings.Join(strings.Fields(strings.Join(fields, " ")), " ")
	return truncateBytes(strings.ToLower(compact), searchTextMaxBytes)
}

// checkHeaderSize rejects a top-level header larger than maxHeaderBytes.
func checkHeaderSize(input *bufio.Reader) error {
	peek, err := input.Peek(maxHeaderBytes)
	if bytes.Contains(peek, []byte("\n\n")) || bytes.Contains(peek, []byte("\n\r\n")) {
		return nil
	}
	if err == nil {
		return fmt.Errorf("%w: header is larger than %d bytes", ErrTooComplex, maxHeaderBytes)
	}
	return nil // shorter than the limit: message.Read reports any problem
}

// inputGuard fails the read once the input has too many or too long lines.
type inputGuard struct {
	r         io.Reader
	lines     int
	lineBytes int
	err       error
}

func (g *inputGuard) Read(p []byte) (int, error) {
	if g.err != nil {
		return 0, g.err
	}
	n, err := g.r.Read(p)
	for _, c := range p[:n] {
		if c == '\n' {
			g.lines++
			g.lineBytes = 0
		} else {
			g.lineBytes++
		}
		if g.lines > maxLines || g.lineBytes > maxLineBytes {
			g.err = fmt.Errorf("%w: more than %d lines or a line over %d bytes", ErrTooComplex, maxLines, maxLineBytes)
			return 0, g.err
		}
	}
	return n, err
}

func isRecoverable(err error) bool {
	return message.IsUnknownCharset(err) || message.IsUnknownEncoding(err)
}
