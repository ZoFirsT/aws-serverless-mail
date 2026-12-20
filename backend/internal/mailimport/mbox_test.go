package mailimport

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func readAll(t *testing.T, file string) []mboxMessage {
	t.Helper()
	var got []mboxMessage
	if err := readMbox(strings.NewReader(file), func(m mboxMessage) error { got = append(got, m); return nil }); err != nil {
		t.Fatalf("readMbox: %v", err)
	}
	return got
}

func TestReadMbox_SplitsAtSeparatorsOnly(t *testing.T) {
	first := "Subject: one\n\nHello,\n\nFrom our side all is well.\nNote: call me\n\n" +
		"From Monday we are open: see below\n>From the archive\n\n"
	second := "Subject: two\n\nBye\n"
	file := "From - Sat Jan 03 01:05:34 1996\n" + first + "From <a@example.com> Tue Nov  6 12:30:00 2012\n" + second

	got := readAll(t, file)

	if len(got) != 2 || string(got[0].raw) != first || string(got[1].raw) != second {
		t.Fatalf("messages = %+v", got)
	}
	for i, want := range []string{first, second} {
		if at := got[i].offset; file[at:at+got[i].size] != want {
			t.Errorf("message %d is not at its offset %d", i, at)
		}
	}
	if want := time.Date(2012, 11, 6, 12, 30, 0, 0, time.UTC); !got[1].separated.Equal(want) {
		t.Errorf("separator date = %v, want %v", got[1].separated, want)
	}
}

func TestReadMbox_KnowsTheSeparatorsOfMailPrograms(t *testing.T) {
	for name, separator := range map[string]string{
		"Thunderbird":     "From - Sat Jan 03 01:05:34 2026",
		"export add-on":   "From <a b@example.com> Sat Jan 03 01:05:34 2026",
		"Apple Mail":      "From a@example.com Sat Jan  3 01:05:34 2026",
		"readpst":         `From "A. Sender" Sat Jan  3 01:05:34 2026`,
		"zone before":     "From a@example.com Sat Jan 3 01:05:34 UTC 2026",
		"zone after":      "From a@example.com Sat Jan 3 01:05:34 2026 +0000",
		"offset and CRLF": "From MAILER-DAEMON Sat Jan 3 01:05:34 +0000 2026\r",
	} {
		got := readAll(t, separator+"\nSubject: x\n\nbody\n")
		if len(got) != 1 || !got[0].separated.Equal(time.Date(2026, 1, 3, 1, 5, 34, 0, time.UTC)) {
			t.Errorf("%s: %q = %+v", name, separator, got)
		}
	}
}

// A separator with an unusual date must not hide a message in the one before.
func TestReadMbox_KnowsASeparatorByItsPlaceToo(t *testing.T) {
	for _, separator := range []string{
		"From a@example.com Mon Jan  1 00:00:00 GMT+1 2024", "From a@example.com Mon Jan 1 00:00:00 2024 extra",
		"From a@example.com Fri Feb 30 00:00:00 2024", "From a@example.com 2024-01-01T00:00:00Z", "From a@example.com Mon, 1 Jan 2024 00:00 +0100",
	} {
		got := readAll(t, separatorLine+"Subject: x\n\nbody\n\n"+separator+"\nSubject: y\n\nbody\n")
		if len(got) != 2 || !got[1].separated.IsZero() || got[0].doubtful != 0 {
			t.Errorf("%q: %+v, want two messages", separator, got)
		}
	}
}

func TestReadMbox_CountsWhatMayBeAHiddenMessage(t *testing.T) {
	got := readAll(t, separatorLine+"Subject: x\n\nbody\n\nFrom a@example.com\nSubject: y\n\nFrom here on\nno header\nFrom a list\nNote: x\n")

	if len(got) != 1 || got[0].doubtful != 1 {
		t.Errorf("%+v, want one message with one doubtful line", got)
	}
}

func TestReadMbox_ASeparatorNeedsAHeaderAfterIt(t *testing.T) {
	got := readAll(t, "From - Sat Jan 03 01:05:34 2026\nSubject: x\n\nThe log says:\nFrom - Sat Jan 03 01:05:34 2026\nand no more\n")

	if len(got) != 1 {
		t.Errorf("%d messages, want 1", len(got))
	}
}

func TestReadMbox_ReadsLinesLongerThanItsBuffer(t *testing.T) {
	long := strings.Repeat("x", 3*mboxBuffer) + "From - Sat Jan 03 01:05:34 2026"
	got := readAll(t, "From - Sat Jan 03 01:05:34 2026\nSubject: x\n\n"+long+"\nSubject: y\n")

	if len(got) != 1 || !strings.Contains(string(got[0].raw), long) {
		t.Errorf("%d messages; the long line did not survive", len(got))
	}
}

func TestReadMbox_CountsAMessageTooLargeToImport(t *testing.T) {
	line := strings.Repeat("x", 1<<20) + "\n"
	got := readAll(t, "From - Sat Jan 03 01:05:34 2026\nSubject: x\n\n"+strings.Repeat(line, maxMessageBytes>>20)+
		"\nFrom - Sat Jan 03 01:05:34 2026\nSubject: y\n\nsmall\n")

	if len(got) != 2 || got[0].raw != nil || got[0].size <= maxMessageBytes || len(got[1].raw) == 0 {
		t.Errorf("%d messages; want the large one without its content, then the small one", len(got))
	}
}

func TestReadMbox_RefusesOtherFiles(t *testing.T) {
	for _, file := range []string{"", "hello\n", "From the start\nSubject: x\n", "Subject: x\n\nFrom - Sat Jan 03 01:05:34 2026\nSubject: y\n"} {
		err := readMbox(strings.NewReader(file), func(mboxMessage) error { return nil })
		if !errors.Is(err, errNotMbox) {
			t.Errorf("%q: error = %v, want errNotMbox", file, err)
		}
	}
}
