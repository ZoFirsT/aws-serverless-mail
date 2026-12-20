package mailimport

import (
	"bytes"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Bits of X-Mozilla-Status, in which Thunderbird keeps a message's state.
const (
	mozillaRead     = 0x0001
	mozillaStarred  = 0x0004
	mozillaExpunged = 0x0008
)

// earliest is before any mail worth a date.
var earliest = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// maxClockSkew is how far in the future a date may be.
const maxClockSkew = 24 * time.Hour

// plausible tells a date from that of a broken clock, which would put the
// message at one end of the list for good.
func plausible(at time.Time) bool {
	return at.After(earliest) && at.Before(time.Now().Add(maxClockSkew))
}

// stateFields are where mail programs and IMAP servers keep their own state
// in a file, beside X-Mozilla-Status, Status and X-Status.
var stateFields = []string{"x-imap", "x-imapbase", "x-uid", "x-keywords"}

// cleaned is a message as its sender's host delivered it, with what the mail
// program that exported it knew about it.
type cleaned struct {
	raw []byte
	// seen is also true when the export does not say: thousands of old
	// messages must not come back as unread.
	seen, flagged bool
	// expunged was deleted in the mail program, and is only still in its file.
	expunged bool
	// date is when the message arrived, or was sent; zero when unknown.
	date    time.Time
	subject string
}

// clean takes out what the export put in: the header fields in which mail
// programs keep their own state, the quoting of mbox files, and the line
// endings and blank lines at the end that differ between exports. The same
// message comes out the same whatever its state was at the export.
func clean(raw []byte, fromMbox bool) cleaned {
	var out bytes.Buffer
	out.Grow(len(raw) + len(raw)/32)
	c := cleaned{seen: true}
	var received, sent string
	rest := raw
	for len(rest) > 0 {
		var field []byte
		field, rest = nextField(rest)
		if len(bytes.TrimRight(field, "\r\n")) == 0 {
			break
		}
		name, value, _ := strings.Cut(string(field), ":")
		value = strings.Join(strings.Fields(value), " ")
		switch name = strings.ToLower(name); {
		case name == "x-mozilla-status":
			if bits, err := strconv.ParseUint(value, 16, 32); err == nil {
				c.seen, c.flagged, c.expunged = bits&mozillaRead != 0, bits&mozillaStarred != 0, bits&mozillaExpunged != 0
			}
			continue
		case name == "status" && onlyOf(value, "RODNU"):
			c.seen = strings.Contains(value, "R")
			continue
		case name == "x-status" && onlyOf(value, "AFDTR"):
			c.flagged = strings.Contains(value, "F")
			continue
		case strings.HasPrefix(name, "x-mozilla-") || slices.Contains(stateFields, name):
			continue
		case name == "received" && received == "":
			received = value
		case name == "date" && sent == "":
			sent = value
		case name == "subject" && c.subject == "":
			c.subject = value
		}
		writeLines(&out, field, false)
	}
	out.WriteString("\r\n")
	writeLines(&out, bytes.TrimRight(rest, "\r\n"), fromMbox)
	c.raw = out.Bytes()
	c.date = messageDate(received, sent)
	return c
}

// onlyOf tells the flags of a mail program from a field of the same name
// that the sender wrote.
func onlyOf(value, letters string) bool {
	return strings.Trim(value, letters) == ""
}

// nextField cuts one header field, with its folded lines, or one line.
func nextField(b []byte) (field, rest []byte) {
	end := 0
	for end < len(b) {
		line := bytes.IndexByte(b[end:], '\n')
		if line < 0 {
			return b, nil
		}
		end += line + 1
		blank := len(bytes.TrimRight(b[:end], "\r\n")) == 0
		if blank || end == len(b) || (b[end] != ' ' && b[end] != '\t') {
			break
		}
	}
	return b[:end], b[end:]
}

// writeLines writes the lines with CRLF. In an mbox file a line that began
// with "From " got a '>' in front, and one that had some got one more.
func writeLines(out *bytes.Buffer, text []byte, unquote bool) {
	for len(text) > 0 {
		var line []byte
		line, text, _ = bytes.Cut(text, []byte("\n"))
		if unquote && bytes.HasPrefix(line, []byte(">")) && bytes.HasPrefix(bytes.TrimLeft(line, ">"), []byte("From ")) {
			line = line[1:]
		}
		out.Write(bytes.TrimSuffix(line, []byte("\r")))
		out.WriteString("\r\n")
	}
}

// messageDate is the date of the newest Received field, which the host that
// took the message wrote, or else the sender's own date.
func messageDate(received, sent string) time.Time {
	if i := strings.LastIndexByte(received, ';'); i >= 0 {
		if at, err := mail.ParseDate(received[i+1:]); err == nil && plausible(at) {
			return at.UTC()
		}
	}
	if at, err := mail.ParseDate(sent); err == nil && plausible(at) {
		return at.UTC()
	}
	return time.Time{}
}
