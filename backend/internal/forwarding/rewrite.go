// Package forwarding sends a copy of a user's mail to an address outside the
// platform (#23). SES sends only from verified domains, so the copy goes out
// from the user's own address, named after the original sender, with
// replies going to that sender. SES signs it with the user's domain (Easy
// DKIM), which aligns DMARC, and sends it from its own MAIL FROM, so no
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

const (
	// maxBytes is the most SES sends in one message; the copy is checked
	// against it, as its header grows.
	maxBytes = 40 << 20
	// maxHeaderBytes bounds the header block, which is read into memory.
	maxHeaderBytes = 256 << 10
	// maxNameRunes bounds the original sender's name in the new From.
	maxNameRunes = 100
)

// ErrNotForwardable is a message this package cannot forward.
var ErrNotForwardable = errors.New("forwarding: message cannot be forwarded")

// Options are the forwarder's own: its address and loop marker.
type Options struct {
	// From is the user's address the copy goes out from.
	From string
	// Marker identifies the forwarder in LoopHeader; letters and digits.
	Marker string
}

var (
	markerPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)
	// fieldName is RFC 5322's: printable ASCII but the colon.
	fieldName = regexp.MustCompile(`^[!-9;-~]+$`)
)

// dropped are the headers of the hop the copy leaves, signatures the change
// would break, receipt requests and Bcc. From and Reply-To are written anew;
// SES gives the copy its own Message-ID.
var dropped = map[string]bool{
	"return-path": true, "received": true, "x-received": true, "dkim-signature": true, "domainkey-signature": true,
	"sender": true, "from": true, "bcc": true, "message-id": true, "delivered-to": true, "x-delivered-to": true,
	"envelope-to": true, "x-envelope-to": true, "received-spf": true, "x-original-to": true, "x-originating-ip": true,
	"return-receipt-to": true, "disposition-notification-to": true, "read-receipt-to": true, "x-confirm-reading-to": true,
}

var droppedPrefixes = []string{"arc-", "x-ses-", "x-spam-", "x-amzn-", "x-forwarded-", "x-google-", "x-ms-", "resent-"}

// once are fields a message has at most one of (RFC 5322); a copy with two
// would read differently to different programs, so it is not forwarded.
var once = map[string]bool{
	"from": true, "subject": true, "date": true, "to": true, "cc": true, "reply-to": true, "message-id": true,
	"in-reply-to": true, "references": true, "mime-version": true, "content-type": true, "content-transfer-encoding": true,
}

func droppedHeader(lower string) bool {
	if dropped[lower] || strings.Contains(lower, "authentication-results") {
		return true
	}
	for _, p := range droppedPrefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}

// field is one header field: its name and its lines, folds included,
// without line endings.
type field struct {
	name  string
	lines []string
}

// Rewrite returns the copy to forward: the message's body byte for byte,
// its header without the dropped fields, and From, Reply-To and the loop
// marker set.
func Rewrite(r io.Reader, o Options) ([]byte, error) {
	user, err := mail.ParseAddress(o.From)
	if err != nil || user.Name != "" || !markerPattern.MatchString(o.Marker) {
		return nil, fmt.Errorf("%w: bad forwarder", ErrNotForwardable)
	}
	_, userDomain, _ := strings.Cut(user.Address, "@")
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("forwarding: read message: %w", err)
	}
	fields, body, nl, err := readHeader(raw)
	if err != nil {
		return nil, err
	}
	sender, err := originalSender(fields, nl)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	hasReplyTo := false
	for _, f := range fields {
		lower := strings.ToLower(f.name)
		if droppedHeader(lower) {
			continue
		}
		hasReplyTo = hasReplyTo || lower == "reply-to"
		out.WriteString(strings.Join(f.lines, nl) + nl)
	}
	name := clean(sender.Name)
	if name == "" {
		name = sender.Address
	}
	from := mail.Address{Name: name + " via " + userDomain, Address: user.Address}
	out.WriteString("From: " + from.String() + nl)
	if !hasReplyTo {
		out.WriteString("Reply-To: " + (&mail.Address{Name: clean(sender.Name), Address: sender.Address}).String() + nl)
	}
	out.WriteString(LoopHeader + ": " + o.Marker + nl + nl)
	out.Write(body)
	if out.Len() > maxBytes {
		return nil, fmt.Errorf("%w: too large", ErrNotForwardable)
	}
	return out.Bytes(), nil
}

// readHeader splits a message as receivers do: a line ends at LF, with or
// without CR before it, and the header ends at the first empty line. Fields
// come back with their folds; nl is the line ending of the first line,
// which the copy's header uses throughout.
func readHeader(raw []byte) ([]field, []byte, string, error) {
	nl := "\n"
	if i := bytes.IndexByte(raw, '\n'); i > 0 && raw[i-1] == '\r' {
		nl = "\r\n"
	}
	var fields []field
	seen := map[string]bool{}
	rest := raw
	for {
		line, after, ok := bytes.Cut(rest, []byte("\n"))
		if !ok {
			return nil, nil, "", fmt.Errorf("%w: no end of header", ErrNotForwardable)
		}
		if len(raw)-len(after) > maxHeaderBytes {
			return nil, nil, "", fmt.Errorf("%w: header too large", ErrNotForwardable)
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		rest = after
		if len(line) == 0 {
			return fields, rest, nl, nil
		}
		if bytes.ContainsFunc(line, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) {
			return nil, nil, "", fmt.Errorf("%w: control character in header", ErrNotForwardable)
		}
		if line[0] == ' ' || line[0] == '\t' {
			if len(fields) == 0 {
				return nil, nil, "", fmt.Errorf("%w: header starts with a fold", ErrNotForwardable)
			}
			last := &fields[len(fields)-1]
			last.lines = append(last.lines, string(line))
			continue
		}
		name, _, found := strings.Cut(string(line), ":")
		if !found || !fieldName.MatchString(name) {
			return nil, nil, "", fmt.Errorf("%w: not a header field", ErrNotForwardable)
		}
		lower := strings.ToLower(name)
		if once[lower] && seen[lower] {
			return nil, nil, "", fmt.Errorf("%w: a field twice", ErrNotForwardable)
		}
		seen[lower] = true
		fields = append(fields, field{name: name, lines: []string{string(line)}})
	}
}

// originalSender is the message's single From address.
func originalSender(fields []field, nl string) (*mail.Address, error) {
	for _, f := range fields {
		if strings.EqualFold(f.name, "From") {
			h := mail.Header{"From": {strings.TrimSpace(strings.SplitN(strings.Join(f.lines, nl), ":", 2)[1])}}
			list, err := h.AddressList("From")
			if err != nil || len(list) != 1 {
				return nil, fmt.Errorf("%w: no single From", ErrNotForwardable)
			}
			return list[0], nil
		}
	}
	return nil, fmt.Errorf("%w: no From", ErrNotForwardable)
}

// clean drops control and format characters (bidirectional overrides
// among them) from a display name and bounds its length, so it cannot
// break or disguise the header it goes into.
func clean(name string) string {
	runes := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name)))
	if len(runes) > maxNameRunes {
		runes = runes[:maxNameRunes]
	}
	return string(runes)
}
