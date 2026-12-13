// Package mailparse turns a raw RFC 5322 message into what the mailbox stores:
// addresses, thread headers, a plain-text body, sanitized HTML, a snippet and
// attachment metadata. Attachment bodies are measured, not kept: they stay in
// the raw message on S3 and are extracted on download (ADR-005).
package mailparse

import (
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
)

// ErrTooComplex rejects messages built to exhaust the parser.
var ErrTooComplex = errors.New("mailparse: too many or too deeply nested MIME parts")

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
// header is missing or unparseable.
type Message struct {
	MessageID   string       `json:"messageId,omitempty"`
	InReplyTo   []string     `json:"inReplyTo,omitempty"`
	References  []string     `json:"references,omitempty"`
	Subject     string       `json:"subject"`
	From        []Address    `json:"from,omitempty"`
	To          []Address    `json:"to,omitempty"`
	Cc          []Address    `json:"cc,omitempty"`
	ReplyTo     []Address    `json:"replyTo,omitempty"`
	Date        time.Time    `json:"date"`
	Text        string       `json:"text"`
	HTML        string       `json:"html,omitempty"`
	Snippet     string       `json:"snippet"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

// Parse reads one raw message. Malformed headers and unknown charsets are
// tolerated (the field is left empty or kept as raw text); only unreadable
// input and ErrTooComplex fail.
func Parse(r io.Reader) (*Message, error) {
	entity, err := message.Read(io.LimitReader(r, maxMessageBytes))
	if err != nil && !isRecoverable(err) {
		return nil, fmt.Errorf("mailparse: read message: %w", err)
	}

	msg := parseHeaders(mail.Header{Header: entity.Header})
	body, err := parseBody(entity)
	if err != nil {
		return nil, err
	}
	msg.Text, msg.HTML, msg.Attachments = body.text, body.html, body.attachments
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
	fields = append(fields, m.Text)
	compact := strings.Join(strings.Fields(strings.Join(fields, " ")), " ")
	return truncateBytes(strings.ToLower(compact), searchTextMaxBytes)
}

func isRecoverable(err error) bool {
	return message.IsUnknownCharset(err) || message.IsUnknownEncoding(err)
}
