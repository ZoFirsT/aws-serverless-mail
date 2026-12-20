package mailimport

import (
	"strings"
	"testing"
	"time"
)

func TestClean_LeavesOnlyTheMessage(t *testing.T) {
	asExported := "X-Mozilla-Status: 0005\nX-Mozilla-Status2: 00000000\nX-Mozilla-Keys: \n  $label1\nReceived: from a\n by b\nSubject: Hi\nStatus: RO\n\n" +
		"Hello\n>From here\n>>From there\n> quoted\n\n\n"

	got := clean([]byte(asExported), true)

	want := "Received: from a\r\n by b\r\nSubject: Hi\r\n\r\nHello\r\nFrom here\r\n>From there\r\n> quoted\r\n"
	if string(got.raw) != want {
		t.Errorf("raw = %q\nwant  %q", got.raw, want)
	}
	if !got.seen || !got.flagged || got.expunged || got.subject != "Hi" {
		t.Errorf("state = %+v, want read and starred", got)
	}
}

// The ID of an imported message is made from what clean returns: the same
// message must come out the same from every export.
func TestClean_IsTheSameForEveryExportOfAMessage(t *testing.T) {
	want := string(clean([]byte("Subject: Hi\r\n\r\nHello\r\n"), false).raw)
	for _, export := range []string{
		"Subject: Hi\n\nHello",
		"Subject: Hi\n\nHello\n\n",
		"X-Mozilla-Status: 0000\nSubject: Hi\n\nHello\n",
		"Subject: Hi\nX-Mozilla-Status: 0001\nX-Status: F\nStatus: O\n\nHello\n",
		"X-IMAPbase: 1 2\nX-UID: 7\nX-Keywords: \nSubject: Hi\n\nHello\n",
	} {
		if got := string(clean([]byte(export), true).raw); got != want {
			t.Errorf("%q = %q, want %q", export, got, want)
		}
	}
}

func TestClean_ReadsTheStateOfMailPrograms(t *testing.T) {
	for header, want := range map[string]cleaned{
		"":                          {seen: true}, // old mail of unknown state
		"X-Mozilla-Status: 0000\n":  {},
		"X-Mozilla-Status: 0001\n":  {seen: true},
		"X-Mozilla-Status: 0004\n":  {flagged: true},
		"X-Mozilla-Status: 1009\n":  {seen: true, expunged: true},
		"X-Mozilla-Status: what\n":  {seen: true},
		"Status: RO\n":              {seen: true},
		"Status: O\nX-Status: F\n":  {flagged: true},
		"X-Status: AF\nStatus: R\n": {seen: true, flagged: true},
	} {
		got := clean([]byte(header+"Subject: x\n\nbody\n"), true)
		if got.seen != want.seen || got.flagged != want.flagged || got.expunged != want.expunged {
			t.Errorf("%q: seen %t, flagged %t, expunged %t", header, got.seen, got.flagged, got.expunged)
		}
	}
}

func TestClean_TakesTheDateTheMessageArrived(t *testing.T) {
	arrived := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	for header, want := range map[string]time.Time{
		"Received: by a;\n Mon, 6 May 2024 14:08:09 +0700 (ICT)\nReceived: by b; Sun, 5 May 2024 00:00:00 +0000\nDate: Sat, 4 May 2024 00:00:00 +0000\n": arrived,
		"Received: by a\nDate: Mon, 6 May 2024 07:08:09 GMT\n":                                   arrived,
		"Date: Mon, 6 May 2024 07:08:09 +0000\n":                                                 arrived,
		"Date: Thu, 1 Jan 1970 00:00:00 +0000\n":                                                 {},
		"Date: Thu, 1 Jan 2099 00:00:00 +0000\n":                                                 {},
		"Received: by a; Thu, 1 Jan 2099 00:00:00 +0000\nDate: Mon, 6 May 2024 07:08:09 +0000\n": arrived,
		"Date: yesterday\n": {},
		"Subject: none\n":   {},
	} {
		if got := clean([]byte(header+"\nbody\n"), false).date; !got.Equal(want) {
			t.Errorf("%q: date = %v, want %v", header, got, want)
		}
	}
}

func TestClean_KeepsAStatusTheSenderWrote(t *testing.T) {
	got := clean([]byte("Status: resolved\n\nbody\n"), false)

	if !strings.HasPrefix(string(got.raw), "Status: resolved\r\n") || !got.seen {
		t.Errorf("raw = %q, seen %t", got.raw, got.seen)
	}
}

func TestClean_DoesNotUnquoteAnEmlFile(t *testing.T) {
	if got := string(clean([]byte("Subject: x\n\n>From here\n"), false).raw); !strings.Contains(got, "\r\n>From here\r\n") {
		t.Errorf("raw = %q", got)
	}
}

func TestClean_AMessageWithoutABodyKeepsItsHeader(t *testing.T) {
	for _, raw := range []string{"Subject: x", "Subject: x\n", "Subject: x\n\n", "Subject: x\r\n\r\n\r\n"} {
		if got := string(clean([]byte(raw), false).raw); got != "Subject: x\r\n\r\n" {
			t.Errorf("%q = %q", raw, got)
		}
	}
}
