package mailparse

import (
	"strings"
	"testing"
)

func TestParse_SaysWhyAMessageIsAutomatedOrBulk(t *testing.T) {
	cases := map[string]string{
		"":                                 "",
		"Auto-Submitted: no\r\n":           "",
		"Auto-Submitted: auto-replied\r\n": "auto-submitted",
		"Auto-Submitted: Auto-Generated; x=1\r\n":      "auto-submitted",
		"Precedence: bulk\r\n":                         "precedence",
		"Precedence: LIST\r\n":                         "precedence",
		"Precedence: junk\r\n":                         "precedence",
		"Precedence: first-class\r\n":                  "",
		"List-Id: <news.example.org>\r\n":              "list",
		"List-Unsubscribe: <mailto:u@example.org>\r\n": "list",
		"X-Auto-Response-Suppress: OOF, AutoReply\r\n": "suppressed",
		"X-Auto-Response-Suppress: All\r\n":            "suppressed",
		"X-Auto-Response-Suppress: DR\r\n":             "",
		"X-Autoreply: yes\r\n":                         "auto-reply",
		"Content-Type: multipart/report; report-type=delivery-status; boundary=b\r\n": "report",
		"Auto-Submitted: No (comment)\r\n":                                            "",
		"X-Auto-Response-Suppress: DR, oof\r\n":                                       "suppressed",
	}
	for header, want := range cases {
		raw := "From: Alice <alice@example.org>\r\nTo: bob@example.net\r\nSubject: hi\r\n" + header + "\r\nbody\r\n"

		msg, err := Parse(strings.NewReader(raw))

		if err != nil {
			t.Fatalf("%q: %v", header, err)
		}
		if msg.Automated != want {
			t.Errorf("%q: Automated = %q, want %q", header, msg.Automated, want)
		}
	}
}

func TestParse_KeepsEveryWellFormedLoopMarker(t *testing.T) {
	junk := strings.Repeat("X-Mailbox-Forwarded: junk!\r\n", 25) + strings.Repeat("X-Mailbox-Forwarded: a1\r\n", 25)
	raw := "From: alice@example.org\r\n" + junk + "X-Mailbox-Forwarded: u1x\r\nX-Mailbox-Forwarded:  \r\n\r\nbody\r\n"

	msg, err := Parse(strings.NewReader(raw))

	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Forwarded) != 2 || msg.Forwarded[0] != "a1" || msg.Forwarded[1] != "u1x" {
		t.Errorf("Forwarded = %v; want a1 and u1x, once each", msg.Forwarded)
	}
}
