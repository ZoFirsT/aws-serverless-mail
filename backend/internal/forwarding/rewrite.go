// Package forwarding sends a copy of a user's mail to an address outside the
// platform (#23). SES sends only from verified domains, so the copy goes out
// from the user's own address, named after the original sender, with
// replies going to that sender; SES's own MAIL FROM keeps SPF aligned, so no
// sender rewriting scheme (SRS) is needed.
package forwarding

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"regexp"
	"strings"
	"unicode"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
)

// LoopHeader marks a forwarded copy with the forwarder's marker, so a copy
// that comes back is not forwarded again.
const LoopHeader = mailparse.LoopHeader

// maxBytes is the SES receiving limit; a forwarded copy is no larger.
const maxBytes = 40 << 20

// ErrNotForwardable is a message this package cannot forward.
var ErrNotForwardable = errors.New("forwarding: message cannot be forwarded")

// Options are the forwarder's own: its address and loop marker.
type Options struct {
	// From is the user's address the copy goes out from.
	From string
	// Marker identifies the forwarder in LoopHeader; letters and digits.
	Marker string
}

var markerPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

// dropped are the headers of the hop the copy leaves, and signatures the
// change would break. From and Reply-To are written anew.
var dropped = map[string]bool{
	"return-path": true, "received": true, "dkim-signature": true, "domainkey-signature": true,
	"sender": true, "from": true, "delivered-to": true, "authentication-results": true,
	"received-spf": true, "x-original-to": true,
}

func droppedHeader(name string) bool {
	lower := strings.ToLower(name)
	return dropped[lower] || strings.HasPrefix(lower, "arc-") || strings.HasPrefix(lower, "x-ses-")
}

// Rewrite returns the copy to forward: the message's body byte for byte,
// its header without the dropped fields, and From, Reply-To and the loop
// marker set.
func Rewrite(r io.Reader, o Options) ([]byte, error) {
	user, err := mail.ParseAddress(o.From)
	if err != nil || !markerPattern.MatchString(o.Marker) {
		return nil, fmt.Errorf("%w: bad forwarder", ErrNotForwardable)
	}
	_, userDomain, _ := strings.Cut(user.Address, "@")
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("forwarding: read message: %w", err)
	}
	if len(raw) > maxBytes {
		return nil, fmt.Errorf("%w: too large", ErrNotForwardable)
	}
	head, body, nl, ok := split(raw)
	if !ok {
		return nil, fmt.Errorf("%w: no header", ErrNotForwardable)
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(append(append([]byte{}, head...), []byte(nl+nl)...)))
	if err != nil {
		return nil, fmt.Errorf("%w: header: %w", ErrNotForwardable, err)
	}
	senders, err := parsed.Header.AddressList("From")
	if err != nil || len(senders) != 1 {
		return nil, fmt.Errorf("%w: no single From", ErrNotForwardable)
	}
	sender := senders[0]
	name := clean(sender.Name)
	if name == "" {
		name = sender.Address
	}

	var out bytes.Buffer
	hasReplyTo := false
	for _, field := range fields(head, nl) {
		fieldName, _, _ := strings.Cut(field, ":")
		if droppedHeader(strings.TrimSpace(fieldName)) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(fieldName), "Reply-To") {
			hasReplyTo = true
		}
		out.WriteString(field + nl)
	}
	from := mail.Address{Name: name + " via " + userDomain, Address: user.Address}
	out.WriteString("From: " + from.String() + nl)
	if !hasReplyTo {
		out.WriteString("Reply-To: " + (&mail.Address{Name: clean(sender.Name), Address: sender.Address}).String() + nl)
	}
	out.WriteString(LoopHeader + ": " + o.Marker + nl)
	out.WriteString(nl)
	out.Write(body)
	return out.Bytes(), nil
}

// split finds the blank line after the header, with CRLF or bare LF lines.
func split(raw []byte) (head, body []byte, nl string, ok bool) {
	crlf := bytes.Index(raw, []byte("\r\n\r\n"))
	lf := bytes.Index(raw, []byte("\n\n"))
	switch {
	case crlf >= 0 && (lf < 0 || crlf < lf):
		return raw[:crlf], raw[crlf+4:], "\r\n", true
	case lf >= 0:
		return raw[:lf], raw[lf+2:], "\n", true
	}
	return nil, nil, "", false
}

// fields splits a header into its fields, each with its folded lines.
func fields(head []byte, nl string) []string {
	var out []string
	for _, line := range strings.Split(string(head), nl) {
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && len(out) > 0 {
			out[len(out)-1] += nl + line
			continue
		}
		out = append(out, line)
	}
	return out
}

// clean drops control characters from a display name, so it cannot break
// the header it goes into.
func clean(name string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name))
}
