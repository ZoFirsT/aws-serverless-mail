package mailimport

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const (
	// maxMessageBytes is what the parser reads of a message (mailparse); mail
	// hosts accept less.
	maxMessageBytes = 50 << 20
	mboxBuffer      = 64 << 10
	// peekHeader is enough to see the name of the header field after a separator.
	peekHeader = 256
)

var (
	errNotMbox = errors.New("mailimport: not an mbox file")
	// separator is the line before each message: "From", who sent it, and
	// the date as ctime writes it, with a time zone in some programs. Prose
	// that begins a line with "From " has no such date.
	separator = regexp.MustCompile(`^From .*\b(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun),? +((?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) +\d{1,2} \d{2}:\d{2}:\d{2})(?: [A-Z]{2,5}| [+-]\d{4})? (\d{4})(?: [+-]\d{4})?\s*$`)
	fieldName = regexp.MustCompile(`^[!-9;-~]+:`)
)

// mboxMessage is one message of an mbox file, as it stands there.
type mboxMessage struct {
	// offset and size say where it is in the file, without its separator.
	offset, size int64
	// raw is nil for a message above maxMessageBytes.
	raw []byte
	// separated is the separator's date: when the message arrived, or in a
	// Thunderbird IMAP folder when it was downloaded.
	separated time.Time
}

// readMbox calls visit with each message of an mbox file. A separator counts
// only with a date and a header field after it: programs differ in how they
// quote lines of a message that look like one, and some do not.
func readMbox(r io.Reader, visit func(mboxMessage) error) error {
	in := bufio.NewReaderSize(r, mboxBuffer)
	var (
		current   *mboxMessage
		at        int64
		lineStart = true
	)
	for {
		piece, err := in.ReadSlice('\n')
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
			return fmt.Errorf("mailimport: read mbox: %w", err)
		}
		at += int64(len(piece))
		started := false
		if lineStart {
			if date, ok := separatorDate(piece); ok {
				piece = bytes.Clone(piece) // peeking may move the buffer
				if started = headerFollows(in); started {
					if current != nil {
						if err := visit(*current); err != nil {
							return err
						}
					}
					current = &mboxMessage{offset: at, separated: date, raw: []byte{}}
				}
			}
		}
		if current == nil {
			return errNotMbox
		}
		if !started {
			current.add(piece)
		}
		if errors.Is(err, io.EOF) {
			return visit(*current)
		}
		lineStart = err == nil
	}
}

func (m *mboxMessage) add(piece []byte) {
	m.size += int64(len(piece))
	if m.size > maxMessageBytes {
		m.raw = nil
		return
	}
	m.raw = append(m.raw, piece...)
}

func separatorDate(line []byte) (time.Time, bool) {
	if !bytes.HasPrefix(line, []byte("From ")) {
		return time.Time{}, false
	}
	found := separator.FindSubmatch(line)
	if found == nil {
		return time.Time{}, false
	}
	day := strings.Join(strings.Fields(string(found[1])), " ")
	date, err := time.Parse("Jan 2 15:04:05 2006", day+" "+string(found[2]))
	return date, err == nil
}

func headerFollows(in *bufio.Reader) bool {
	next, _ := in.Peek(peekHeader) // a short file gives what there is
	return fieldName.Match(next)
}
