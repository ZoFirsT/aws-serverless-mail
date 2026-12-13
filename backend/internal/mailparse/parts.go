package mailparse

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
)

const defaultMediaType = "text/plain"

type body struct {
	text        string
	html        string
	attachments []Attachment
}

func parseHeaders(h mail.Header) *Message {
	subject, _ := h.Subject() // on an unknown charset the raw value is returned
	messageID, _ := h.MessageID()
	inReplyTo, _ := h.MsgIDList("In-Reply-To")
	references, _ := h.MsgIDList("References")

	msg := &Message{
		MessageID:  messageID,
		InReplyTo:  inReplyTo,
		References: references,
		Subject:    strings.TrimSpace(subject),
		From:       addresses(h, "From"),
		To:         addresses(h, "To"),
		Cc:         addresses(h, "Cc"),
		ReplyTo:    addresses(h, "Reply-To"),
	}
	if date, err := h.Date(); err == nil {
		msg.Date = date.UTC()
	}
	return msg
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
	if len(list) == 0 {
		return nil
	}
	out := make([]Address, 0, len(list))
	for _, a := range list {
		out = append(out, Address{Name: a.Name, Email: a.Address})
	}
	return out
}

// splitAddressList splits on commas outside quotes and angle brackets.
func splitAddressList(raw string) []string {
	var parts []string
	var current strings.Builder
	inQuotes, inAngle := false, false
	for _, r := range raw {
		switch {
		case r == '"':
			inQuotes = !inQuotes
		case r == '<' && !inQuotes:
			inAngle = true
		case r == '>' && !inQuotes:
			inAngle = false
		case r == ',' && !inQuotes && !inAngle:
			parts = append(parts, strings.TrimSpace(current.String()))
			current.Reset()
			continue
		}
		current.WriteRune(r)
	}
	return append(parts, strings.TrimSpace(current.String()))
}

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
		mediaType, _, _ := part.Header.ContentType()
		if strings.HasPrefix(mediaType, "multipart/") {
			return nil
		}
		return b.addLeaf(path, part, mediaType)
	})
	if errors.Is(err, ErrTooComplex) {
		return body{}, err
	}
	if err != nil {
		return body{}, fmt.Errorf("mailparse: walk MIME parts: %w", err)
	}
	return b, nil
}

// addLeaf keeps the first inline text/plain and text/html parts as the body;
// every other leaf, and any text part with a filename, becomes an attachment.
func (b *body) addLeaf(path []int, part *message.Entity, mediaType string) error {
	if mediaType == "" {
		mediaType = defaultMediaType
	}
	disposition, _, _ := part.Header.ContentDisposition()
	filename, _ := (&mail.AttachmentHeader{Header: part.Header}).Filename()
	isBodyCandidate := disposition != "attachment" && filename == ""

	switch {
	case isBodyCandidate && mediaType == "text/plain" && b.text == "":
		text, err := readText(part.Body)
		b.text = text
		return err
	case isBodyCandidate && mediaType == "text/html" && b.html == "":
		html, err := readText(part.Body)
		b.html = sanitizeHTML(html)
		return err
	}

	size, err := io.Copy(io.Discard, part.Body)
	if err != nil {
		return fmt.Errorf("measure part %s: %w", partPath(path), err)
	}
	contentID := strings.Trim(part.Header.Get("Content-Id"), "<> ")
	b.attachments = append(b.attachments, Attachment{
		PartPath:    partPath(path),
		Filename:    filename,
		ContentType: mediaType,
		ContentID:   contentID,
		Inline:      disposition != "attachment" && contentID != "",
		Size:        size,
	})
	return nil
}

// readText reads at most maxTextBytes of a body as clean UTF-8 with LF line ends.
func readText(r io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxTextBytes+utf8.UTFMax))
	if err != nil {
		return "", fmt.Errorf("read text part: %w", err)
	}
	text := strings.ToValidUTF8(string(raw), "�")
	text = strings.ReplaceAll(truncateBytes(text, maxTextBytes), "\r\n", "\n")
	return strings.TrimSpace(text), nil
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
