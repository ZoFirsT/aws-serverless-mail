// Package outbound sends mail: it checks and builds a message, hands it to a
// queue, and delivers it, to local mailboxes directly and to everyone else
// through SES (docs/architecture.md, section 5).
package outbound

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	gomail "github.com/emersion/go-message/mail"
)

const (
	// MaxRecipients caps To, Cc and Bcc together; one compromised mailbox
	// must not reach thousands in one message.
	MaxRecipients = 50
	// MaxSubjectBytes is the longest header line SMTP allows.
	MaxSubjectBytes = 998
	// MaxBodyBytes caps the text and HTML together. Attachments are not sent
	// this way.
	MaxBodyBytes = 1 << 20
	// maxReferences keeps the References header of a long thread bounded.
	maxReferences = 50
	maxNameBytes  = 256
)

// ErrInvalidMessage means a message cannot be sent as it is.
var ErrInvalidMessage = errors.New("outbound: invalid message")

var messageIDPattern = regexp.MustCompile(`^<[^<>\s@]+@[^<>\s@]+>$`)

// Message is what a user asks to send. Message IDs keep their angle brackets.
type Message struct {
	From       mail.Address
	To         []mail.Address
	Cc         []mail.Address
	Bcc        []mail.Address
	Subject    string
	Text       string
	HTML       string
	InReplyTo  string
	References []string
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidMessage, fmt.Sprintf(format, args...))
}

// Validate checks everything that would make the message unsafe or
// impossible to send. Errors name the field, never an address (logs).
func (m Message) Validate() error {
	if err := checkAddress(m.From); err != nil {
		return invalid("sender: %v", err)
	}
	for _, list := range [][]mail.Address{m.To, m.Cc, m.Bcc} {
		for i, a := range list {
			if err := checkAddress(a); err != nil {
				return invalid("recipient %d: %v", i+1, err)
			}
		}
	}
	switch n := len(m.Recipients()); {
	case n == 0:
		return invalid("no recipients")
	case n > MaxRecipients:
		return invalid("%d recipients; at most %d", n, MaxRecipients)
	}
	if err := checkHeaderText(m.Subject, MaxSubjectBytes); err != nil {
		return invalid("subject: %v", err)
	}
	if len(m.Text)+len(m.HTML) > MaxBodyBytes {
		return invalid("body is over %d bytes", MaxBodyBytes)
	}
	if !utf8.ValidString(m.Text) || !utf8.ValidString(m.HTML) {
		return invalid("body is not UTF-8")
	}
	return m.checkThread()
}

func (m Message) checkThread() error {
	if m.InReplyTo != "" && !messageIDPattern.MatchString(m.InReplyTo) {
		return invalid("In-Reply-To is not a message ID")
	}
	if len(m.References) > maxReferences {
		return invalid("%d references; at most %d", len(m.References), maxReferences)
	}
	for i, ref := range m.References {
		if !messageIDPattern.MatchString(ref) {
			return invalid("reference %d is not a message ID", i+1)
		}
	}
	return nil
}

// checkAddress accepts a plain user@domain.tld address and a one-line name.
func checkAddress(a mail.Address) error {
	parsed, err := mail.ParseAddress(a.Address)
	if err != nil || parsed.Address != a.Address {
		return errors.New("not an address")
	}
	_, domain, _ := strings.Cut(a.Address, "@")
	if !strings.Contains(domain, ".") {
		return errors.New("not an address")
	}
	return checkHeaderText(a.Name, maxNameBytes)
}

func checkHeaderText(s string, limit int) error {
	switch {
	case len(s) > limit:
		return fmt.Errorf("over %d bytes", limit)
	case !utf8.ValidString(s):
		return errors.New("not UTF-8")
	case strings.ContainsAny(s, "\r\n\x00"):
		return errors.New("has a line break")
	}
	return nil
}

// Recipients is the envelope: To, Cc and Bcc, lowercased, each once, in order.
func (m Message) Recipients() []string {
	seen := map[string]bool{}
	var out []string
	for _, list := range [][]mail.Address{m.To, m.Cc, m.Bcc} {
		for _, a := range list {
			email := strings.ToLower(a.Address)
			if !seen[email] {
				seen[email] = true
				out = append(out, email)
			}
		}
	}
	return out
}

// Build writes the message as MIME: text, HTML or both as alternatives,
// quoted-printable so no line passes SMTP's limit. Bcc is left out; it goes
// only in the envelope. id is the Message-ID without angle brackets.
func Build(m Message, id string, date time.Time) ([]byte, error) {
	var h gomail.Header
	h.SetDate(date)
	h.SetMessageID(id)
	h.SetAddressList("From", []*gomail.Address{&m.From})
	setAddresses(&h, "To", m.To)
	setAddresses(&h, "Cc", m.Cc)
	h.SetSubject(m.Subject)
	if m.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{bare(m.InReplyTo)})
	}
	if len(m.References) > 0 {
		refs := make([]string, len(m.References))
		for i, r := range m.References {
			refs[i] = bare(r)
		}
		h.SetMsgIDList("References", refs)
	}
	var buf bytes.Buffer
	if err := writeBody(&buf, h, m); err != nil {
		return nil, fmt.Errorf("outbound: build message: %w", err)
	}
	return buf.Bytes(), nil
}

func setAddresses(h *gomail.Header, key string, list []mail.Address) {
	if len(list) == 0 {
		return
	}
	addrs := make([]*gomail.Address, len(list))
	for i := range list {
		addrs[i] = &list[i]
	}
	h.SetAddressList(key, addrs)
}

func bare(id string) string {
	return strings.TrimSuffix(strings.TrimPrefix(id, "<"), ">")
}

type part struct {
	mediaType string
	body      string
}

func (m Message) parts() []part {
	var parts []part
	if m.Text != "" || m.HTML == "" {
		parts = append(parts, part{"text/plain", m.Text})
	}
	if m.HTML != "" {
		parts = append(parts, part{"text/html", m.HTML})
	}
	return parts
}

func inlineHeader(mediaType string) gomail.InlineHeader {
	var h gomail.InlineHeader
	h.SetContentType(mediaType, map[string]string{"charset": "utf-8"})
	h.Set("Content-Transfer-Encoding", "quoted-printable")
	return h
}

func writeBody(w io.Writer, h gomail.Header, m Message) error {
	parts := m.parts()
	if len(parts) == 1 {
		h.SetContentType(parts[0].mediaType, map[string]string{"charset": "utf-8"})
		h.Set("Content-Transfer-Encoding", "quoted-printable")
		body, err := gomail.CreateSingleInlineWriter(w, h)
		if err != nil {
			return err
		}
		return writeAndClose(body, parts[0].body)
	}
	alt, err := gomail.CreateInlineWriter(w, h)
	if err != nil {
		return err
	}
	for _, p := range parts {
		body, err := alt.CreatePart(inlineHeader(p.mediaType))
		if err != nil {
			return err
		}
		if err := writeAndClose(body, p.body); err != nil {
			return err
		}
	}
	return alt.Close()
}

func writeAndClose(w io.WriteCloser, body string) error {
	if _, err := io.WriteString(w, body); err != nil {
		return err
	}
	return w.Close()
}
