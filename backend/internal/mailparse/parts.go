package mailparse

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
)

const defaultMediaType = "text/plain"

var errTruncated = errors.New("body truncated")

type body struct {
	text        string
	html        string
	attachments []Attachment
	warnings    []string
	roles       bodyRoles
}

// bodyRoles decides, leaf by leaf in walking order, which parts are the
// message's text: the first inline text/plain and text/html without a
// name. Parse and ExtractParts share it, so the attachments one lists are
// the parts the other extracts.
type bodyRoles struct {
	tookText, tookHTML bool
}

// leaf is a part's media type, and whether it is the message's text.
func (r *bodyRoles) leaf(part *message.Entity) (mediaType string, isBody bool) {
	mediaType, _, _ = part.Header.ContentType()
	if mediaType == "" || strings.HasPrefix(mediaType, "multipart/") {
		mediaType = defaultMediaType // a multipart leaf has no boundary: read it as text
	}
	disposition, _, _ := part.Header.ContentDisposition()
	rawName, _ := (&mail.AttachmentHeader{Header: part.Header}).Filename()
	if disposition == "attachment" || rawName != "" {
		return mediaType, false
	}
	switch {
	case mediaType == "text/plain" && !r.tookText:
		r.tookText = true
		return mediaType, true
	case mediaType == "text/html" && !r.tookHTML:
		r.tookHTML = true
		return mediaType, true
	}
	return mediaType, false
}

// isContainer reports a multipart part with a boundary, which holds parts.
func isContainer(part *message.Entity) bool {
	mediaType, params, _ := part.Header.ContentType()
	return strings.HasPrefix(mediaType, "multipart/") && params["boundary"] != ""
}

func parseHeaders(h mail.Header) *Message {
	subject, _ := h.Subject() // on an unknown charset the raw value is returned
	inReplyTo, _ := h.MsgIDList("In-Reply-To")
	references, _ := h.MsgIDList("References")

	msg := &Message{
		MessageID:  messageID(h),
		InReplyTo:  capIDs(inReplyTo),
		References: capIDs(references),
		Subject:    truncateBytes(cleanHeader(subject), maxSubjectBytes),
		From:       addresses(h, "From"),
		To:         addresses(h, "To"),
		Cc:         addresses(h, "Cc"),
		ReplyTo:    addresses(h, "Reply-To"),
	}
	if date, err := h.Date(); err == nil {
		msg.Date = date.UTC()
	}
	msg.Automated = automated(h)
	msg.Forwarded = loopMarkers(h)
	return msg
}

// LoopHeader marks a copy a user's forwarding sent out (#23), with the
// forwarder's marker; package forwarding writes it.
const LoopHeader = "X-Mailbox-Forwarded"

// loopMarker is a forwarder's marker: letters and digits.
var loopMarker = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

// loopMarkers are the distinct well-formed markers of LoopHeader. All are
// kept, however many: junk markers in front must not hide a real one.
func loopMarkers(h mail.Header) []string {
	var out []string
	seen := map[string]bool{}
	for _, value := range h.Values(LoopHeader) {
		if m := strings.TrimSpace(value); loopMarker.MatchString(m) && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// listHeaders mark mail sent to a list (RFC 2369, RFC 2919).
var listHeaders = []string{"List-Id", "List-Unsubscribe", "List-Post", "List-Help", "List-Subscribe", "List-Owner", "List-Archive"}

// automated says why a message comes from a program or a list, or "".
func automated(h mail.Header) string {
	// The value's first word, without parameters or comments (RFC 3834: "no (comment)").
	value := func(key string) string {
		v, _, _ := strings.Cut(h.Get(key), ";")
		v, _, _ = strings.Cut(v, "(")
		return strings.ToLower(strings.TrimSpace(v))
	}
	if v := value("Auto-Submitted"); v != "" && v != "no" {
		return "auto-submitted"
	}
	switch value("Precedence") {
	case "bulk", "list", "junk", "auto_reply":
		return "precedence"
	}
	for _, key := range listHeaders {
		if h.Get(key) != "" {
			return "list"
		}
	}
	for _, flag := range strings.Split(strings.ToLower(h.Get("X-Auto-Response-Suppress")), ",") {
		if f := strings.TrimSpace(flag); f == "all" || f == "oof" {
			return "suppressed"
		}
	}
	if h.Get("X-Autoreply") != "" || h.Get("X-Autorespond") != "" {
		return "auto-reply"
	}
	// Delivery and read reports (RFC 6522), some sent with a sender.
	if media, _, _ := mime.ParseMediaType(h.Get("Content-Type")); media == "multipart/report" {
		return "report"
	}
	return ""
}

// messageID falls back to the raw value when it lacks the <id@host> brackets.
func messageID(h mail.Header) string {
	if id, err := h.MessageID(); err == nil && id != "" {
		return cleanID(id)
	}
	return cleanID(h.Get("Message-Id"))
}

// capIDs keeps the first ID (the thread root) and the most recent ones.
func capIDs(ids []string) []string {
	cleaned := make([]string, 0, len(ids))
	for _, id := range ids {
		if c := cleanID(id); c != "" {
			cleaned = append(cleaned, c)
		}
	}
	if len(cleaned) <= maxReferences {
		return nilIfEmpty(cleaned)
	}
	recent := cleaned[len(cleaned)-(maxReferences-1):]
	return append([]string{cleaned[0]}, recent...)
}

// addresses parses an address header, falling back to one address at a time
// so a single bad entry does not drop the whole list.
func addresses(h mail.Header, key string) []Address {
	list, err := h.AddressList(key)
	if err != nil {
		list = nil
		for _, raw := range splitAddressList(h.Get(key)) {
			if addr, parseErr := mail.ParseAddress(raw); parseErr == nil {
				list = append(list, addr)
			}
		}
	}
	if len(list) > maxAddresses {
		list = list[:maxAddresses]
	}
	out := make([]Address, 0, len(list))
	for _, a := range list {
		out = append(out, Address{Name: cleanHeader(a.Name), Email: cleanHeader(a.Address)})
	}
	return nilIfEmpty(out)
}

// splitAddressList splits on commas outside quotes, angle brackets and comments.
func splitAddressList(raw string) []string {
	var parts []string
	var current strings.Builder
	inQuotes, inAngle, commentDepth := false, false, 0
	for _, r := range raw {
		switch {
		case r == '"' && commentDepth == 0:
			inQuotes = !inQuotes
		case inQuotes:
		case r == '(':
			commentDepth++
		case r == ')' && commentDepth > 0:
			commentDepth--
		case r == '<' && commentDepth == 0:
			inAngle = true
		case r == '>' && commentDepth == 0:
			inAngle = false
		case r == ',' && !inAngle && commentDepth == 0:
			parts = append(parts, strings.TrimSpace(current.String()))
			current.Reset()
			continue
		}
		current.WriteRune(r)
	}
	return append(parts, strings.TrimSpace(current.String()))
}

// parseBody collects body text and attachment metadata. A corrupt part or a
// MIME tree that ends early only adds a warning; ErrTooComplex is returned.
func parseBody(root *message.Entity) (body, error) {
	var b body
	parts := 0
	err := root.Walk(func(path []int, part *message.Entity, err error) error {
		if err != nil && !isRecoverable(err) {
			return err
		}
		parts++
		if parts > maxParts || len(path) > maxDepth {
			return ErrTooComplex
		}
		if isContainer(part) {
			return nil
		}
		b.addLeaf(path, part)
		return nil
	})
	switch {
	case err == nil:
		return b, nil
	case errors.Is(err, ErrTooComplex):
		return body{}, err
	default:
		b.warnings = append(b.warnings, fmt.Sprintf("MIME structure ended early: %v", err))
		return b, nil
	}
}

// addLeaf keeps the first inline text/plain and text/html parts as the body;
// every other leaf, and any text part with a filename, becomes an attachment.
func (b *body) addLeaf(path []int, part *message.Entity) {
	mediaType, isBody := b.roles.leaf(part)
	switch {
	case isBody && mediaType == "text/plain":
		text, err := readText(part.Body)
		b.text = text
		b.warn(path, err)
		return
	case isBody:
		html, err := readText(part.Body)
		b.html = sanitizeHTML(html)
		b.warn(path, err)
		return
	}
	disposition, _, _ := part.Header.ContentDisposition()
	rawName, _ := (&mail.AttachmentHeader{Header: part.Header}).Filename()

	size, err := io.Copy(io.Discard, part.Body)
	b.warn(path, err)
	contentID := cleanID(part.Header.Get("Content-Id"))
	b.attachments = append(b.attachments, Attachment{
		PartPath:    partPath(path),
		Filename:    cleanFilename(rawName),
		ContentType: mediaType,
		ContentID:   contentID,
		// Only images render inline; a PDF with a Content-ID is still an attachment.
		Inline: disposition != "attachment" && contentID != "" && strings.HasPrefix(mediaType, "image/"),
		Size:   size,
	})
}

func (b *body) warn(path []int, err error) {
	if err != nil {
		b.warnings = append(b.warnings, fmt.Sprintf("part %s: %v", partPath(path), err))
	}
}

// readText reads at most maxTextBytes of a body as clean UTF-8 with LF line
// ends. On a read error it still returns the text read so far.
func readText(r io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxTextBytes+utf8.UTFMax))
	text := cleanText(truncateBytes(strings.ToValidUTF8(string(raw), "�"), maxTextBytes))
	switch {
	case err != nil:
		return text, fmt.Errorf("read text part: %w", err)
	case len(raw) > maxTextBytes:
		return text, errTruncated
	default:
		return text, nil
	}
}

// cleanText normalizes line ends and drops control characters other than tab and newline.
func cleanText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// cleanHeader drops control characters from a decoded header value.
func cleanHeader(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
	return strings.TrimSpace(s)
}

func cleanID(raw string) string {
	return truncateBytes(strings.Trim(cleanHeader(raw), "<> "), maxIDBytes)
}

// cleanFilename keeps a display-safe base name: no control or bidi characters
// (which can spoof an extension), no directories, no leading dots.
func cleanFilename(raw string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || isBidiControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(raw, ""))
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimLeft(strings.TrimSpace(name), ".")
	return truncateBytes(name, maxFilenameBytes)
}

func isBidiControl(r rune) bool {
	return r == '\u061C' || r == '\u200E' || r == '\u200F' ||
		(r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069')
}

// partPath formats a zero-based Walk path in one-based IMAP section numbering;
// a single-part message is "1".
func partPath(path []int) string {
	if len(path) == 0 {
		return "1"
	}
	parts := make([]string, len(path))
	for i, n := range path {
		parts[i] = strconv.Itoa(n + 1)
	}
	return strings.Join(parts, ".")
}

func nilIfEmpty[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	return s
}
