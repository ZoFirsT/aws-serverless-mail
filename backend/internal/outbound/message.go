// Package outbound sends mail: it checks and builds a message, hands it to a
// queue, and delivers it, to local mailboxes directly and to everyone else
// through SES (docs/architecture.md, section 5).
package outbound

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	gomail "github.com/emersion/go-message/mail"
)

const (
	// MaxRecipients caps To, Cc and Bcc together; one compromised mailbox
	// must not reach thousands in one message.
	MaxRecipients = 50
	// MaxSubjectRunes keeps the encoded subject well inside SMTP's line limit
	// once it is folded.
	MaxSubjectRunes = 250
	// MaxSubjectBytes caps the subject's UTF-8 form.
	MaxSubjectBytes = 998
	// MaxBodyBytes caps the text and HTML together. Attachments are not sent
	// this way.
	MaxBodyBytes = 1 << 20
	// maxReferences keeps the References header of a long thread bounded.
	maxReferences = 50
	maxNameRunes  = 64
	// RFC 5321 limits: a local part, and a whole address.
	maxLocalBytes   = 64
	maxAddressBytes = 254
	// encodedChunkBytes is the UTF-8 in one encoded word: 39 bytes is 52 of
	// base64, a 64-character word with its charset. The header writer folds
	// the first line at 76 less the field name ("Subject: "), and a longer
	// word there makes it fall back to one line of up to 998 bytes.
	encodedChunkBytes = 39
)

// ErrInvalidMessage means a message cannot be sent as it is.
var ErrInvalidMessage = errors.New("outbound: invalid message")

var (
	// messageIDPattern is a dot-atom ID in ASCII, of bounded length.
	messageIDPattern = regexp.MustCompile("^<[A-Za-z0-9!#$%&'*+/=?^_`{|}~.-]{1,200}@[A-Za-z0-9!#$%&'*+/=?^_`{|}~.-]{1,200}>$")
	// localPattern is the ASCII atext SES accepts, without '#', which the
	// store's keys reserve.
	localPattern = regexp.MustCompile("^[A-Za-z0-9!$%&'*+/=?^_`{|}~-]+(\\.[A-Za-z0-9!$%&'*+/=?^_`{|}~-]+)*$")
	labelPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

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
	// Attachments are the files sent with the message; Forward adds the
	// attachments of a message being forwarded (#18).
	Attachments []Attachment
	Forward     *Forward
	// AutoReply marks a message the system sends for the user while away
	// (#23): Auto-Submitted stops other programs from answering it.
	AutoReply bool
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidMessage, fmt.Sprintf(format, args...))
}

// Validate checks everything that would make the message unsafe or
// impossible to send. Errors name the field, never an address (logs).
func (m Message) Validate() error {
	if len(m.Recipients()) == 0 {
		return invalid("no recipients")
	}
	if err := m.ValidateDraft(); err != nil {
		return err
	}
	return m.checkAttachmentRefs()
}

// ValidateDraft checks a message being written (#18): as Validate, except
// that it may have no recipients yet.
func (m Message) ValidateDraft() error {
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
	if n := len(m.Recipients()); n > MaxRecipients {
		return invalid("%d recipients; at most %d", n, MaxRecipients)
	}
	if err := checkHeaderText(m.Subject, MaxSubjectBytes, MaxSubjectRunes); err != nil {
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

// checkAddress accepts an ASCII user@domain address SES can send to (no
// IDN, no IP literal) and a short one-line name.
func checkAddress(a mail.Address) error {
	if err := checkEmail(a.Address); err != nil {
		return err
	}
	if strings.Contains(a.Name, "=?") {
		return errors.New("name looks encoded")
	}
	return checkHeaderText(a.Name, maxNameRunes*utf8.UTFMax, maxNameRunes)
}

func checkEmail(email string) error {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || len(email) > maxAddressBytes || len(local) > maxLocalBytes || !localPattern.MatchString(local) {
		return errors.New("not an address")
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return errors.New("not an address")
	}
	for _, label := range labels {
		if !labelPattern.MatchString(label) {
			return errors.New("not an address")
		}
	}
	return nil
}

// checkHeaderText refuses line breaks, which would let a value add headers,
// and control or bidirectional-override characters, which disguise text.
func checkHeaderText(s string, maxBytes, maxRunes int) error {
	switch {
	case len(s) > maxBytes || utf8.RuneCountInString(s) > maxRunes:
		return fmt.Errorf("over %d characters", maxRunes)
	case !utf8.ValidString(s):
		return errors.New("not UTF-8")
	case strings.ContainsAny(s, "\r\n"):
		return errors.New("has a line break")
	case strings.IndexFunc(s, hidden) >= 0:
		return errors.New("has a control character")
	}
	return nil
}

// hidden reports control characters and the bidirectional overrides and
// isolates (U+202A-U+202E, U+2066-U+2069).
func hidden(r rune) bool {
	return unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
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
// quoted-printable so no line passes SMTP's limit, then any attachments in
// base64. Bcc is left out; it goes only in the envelope. id is the
// Message-ID without angle brackets.
func Build(m Message, id string, date time.Time) ([]byte, error) {
	return build(m, id, date, false)
}

// BuildDraft writes a draft as Build does, keeping the Bcc header, as mail
// clients keep it in a draft: the draft is never sent as it is (#18). A
// draft keeps no attachments.
func BuildDraft(m Message, id string, date time.Time) ([]byte, error) {
	return build(m, id, date, true)
}

func build(m Message, id string, date time.Time, keepBcc bool) ([]byte, error) {
	var h gomail.Header
	h.SetDate(date)
	h.SetMessageID(id)
	setAddresses(&h, "From", []mail.Address{m.From})
	setAddresses(&h, "To", m.To)
	setAddresses(&h, "Cc", m.Cc)
	if keepBcc {
		setAddresses(&h, "Bcc", m.Bcc)
	}
	h.Set("Subject", encodeText(m.Subject))
	if m.AutoReply {
		h.Set("Auto-Submitted", "auto-replied") // RFC 3834
		h.Set("X-Auto-Response-Suppress", "All")
	}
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
	if !keepBcc && len(m.Attachments) > 0 {
		err := writeWithAttachments(&buf, h, m)
		if err != nil {
			return nil, fmt.Errorf("outbound: build message: %w", err)
		}
		return buf.Bytes(), nil
	}
	if err := writeBody(&buf, h, m); err != nil {
		return nil, fmt.Errorf("outbound: build message: %w", err)
	}
	return buf.Bytes(), nil
}

// encodeText leaves ASCII as it is and writes anything else as short
// base64 encoded words separated by spaces, where the header writer can fold
// it; one long encoded word would be cut at 998 bytes and break.
func encodeText(s string) string {
	if isASCII(s) {
		return s
	}
	var words []string
	for len(s) > 0 {
		n := 0
		for n < len(s) {
			_, size := utf8.DecodeRuneInString(s[n:])
			if n+size > encodedChunkBytes {
				break
			}
			n += size
		}
		// Every chunk is a word, even an ASCII one, which mime.BEncoding
		// would leave bare: readers drop the space only between two words.
		words = append(words, "=?utf-8?b?"+base64.StdEncoding.EncodeToString([]byte(s[:n]))+"?=")
		s = s[n:]
	}
	return strings.Join(words, " ")
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// setAddresses writes an address list itself, so a non-ASCII name becomes
// short encoded words the header writer can fold (net/mail's encoding makes
// words too long for the first line).
func setAddresses(h *gomail.Header, key string, list []mail.Address) {
	if len(list) == 0 {
		return
	}
	formatted := make([]string, len(list))
	for i, a := range list {
		formatted[i] = formatAddress(a)
	}
	h.Set(key, strings.Join(formatted, ", "))
}

func formatAddress(a mail.Address) string {
	if isASCII(a.Name) {
		return a.String()
	}
	return encodeText(a.Name) + " <" + a.Address + ">"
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

// writeWithAttachments writes multipart/mixed: the text first, as Build
// writes it alone, then each file.
func writeWithAttachments(w io.Writer, h gomail.Header, m Message) error {
	mixed, err := gomail.CreateWriter(w, h)
	if err != nil {
		return err
	}
	if err := writeText(mixed, m); err != nil {
		return err
	}
	for _, a := range m.Attachments {
		var ah gomail.AttachmentHeader
		var params map[string]string
		if a.Charset != "" {
			params = map[string]string{"charset": a.Charset}
		}
		ah.SetContentType(a.ContentType, params)
		// Always base64: any bytes, and no line over SMTP's limit.
		ah.Set("Content-Transfer-Encoding", "base64")
		ah.SetFilename(a.Filename)
		body, err := mixed.CreateAttachment(ah)
		if err != nil {
			return err
		}
		if _, err := body.Write(a.Data); err != nil {
			return err
		}
		if err := body.Close(); err != nil {
			return err
		}
	}
	return mixed.Close()
}

// writeText writes the text part or parts of a multipart/mixed message.
func writeText(mixed *gomail.Writer, m Message) error {
	parts := m.parts()
	if len(parts) == 1 {
		body, err := mixed.CreateSingleInline(inlineHeader(parts[0].mediaType))
		if err != nil {
			return err
		}
		return writeAndClose(body, parts[0].body)
	}
	alt, err := mixed.CreateInline()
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
