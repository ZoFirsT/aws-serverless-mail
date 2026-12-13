package mailparse

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// Cases from the security review of PR #37: malformed or hostile input must
// degrade gracefully instead of losing the message or exhausting the Lambda.

func mustParse(t *testing.T, raw string) *Message {
	t.Helper()
	msg, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse() unexpected error: %v", err)
	}
	return msg
}

func TestParse_CorruptAttachmentKeepsTheRestOfTheMessage(t *testing.T) {
	raw := "From: a@example.com\r\nContent-Type: multipart/mixed; boundary=\"m\"\r\n\r\n" +
		"--m\r\nContent-Type: text/plain\r\n\r\nstill readable\r\n" +
		"--m\r\nContent-Type: application/pdf\r\nContent-Transfer-Encoding: base64\r\n" +
		"Content-Disposition: attachment; filename=\"x.pdf\"\r\n\r\n!!!not*base64!!!\r\n" +
		"--m--\r\n"

	msg := mustParse(t, raw)

	if msg.Text != "still readable" {
		t.Errorf("Text = %q", msg.Text)
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].Filename != "x.pdf" {
		t.Errorf("Attachments = %+v", msg.Attachments)
	}
	if len(msg.Warnings) == 0 {
		t.Error("Warnings is empty for a corrupt part")
	}
}

func TestParse_MissingClosingBoundaryKeepsPartsSoFar(t *testing.T) {
	raw := "From: a@example.com\r\nContent-Type: multipart/mixed; boundary=\"m\"\r\n\r\n" +
		"--m\r\nContent-Type: text/plain\r\n\r\nfirst part\r\n" +
		"--m\r\nContent-Type: text/csv\r\nContent-Disposition: attachment; filename=\"a.csv\"\r\n\r\n1,2\r\n"

	msg := mustParse(t, raw)

	if msg.Text != "first part" {
		t.Errorf("Text = %q", msg.Text)
	}
}

func TestParse_MultipartWithoutBoundaryIsReadAsText(t *testing.T) {
	msg := mustParse(t, "From: a@example.com\r\nContent-Type: multipart/mixed\r\n\r\nhello there\r\n")

	if msg.Text != "hello there" {
		t.Errorf("Text = %q", msg.Text)
	}
}

func TestParse_RejectsOversizedOrFloodedInput(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "huge top-level header", raw: "X-Big: " + strings.Repeat("a", maxHeaderBytes) + "\r\n\r\nbody"},
		{name: "line longer than the limit", raw: "From: a@example.com\r\n\r\n" + strings.Repeat("a", maxLineBytes+1)},
		{name: "too many lines", raw: "From: a@example.com\r\n\r\n" + strings.Repeat("\n", maxLines+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tt.raw))

			if !errors.Is(err, ErrTooComplex) {
				t.Errorf("Parse() error = %v, want ErrTooComplex", err)
			}
		})
	}
}

func TestSanitizeHTML_RemovesDangerousMarkup(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		banned string
	}{
		{name: "javascript scheme, mixed case", input: `<a href="JaVaScRiPt:alert(1)">x</a>`, banned: "alert"},
		{name: "javascript scheme with a tab entity", input: `<a href="java&#x09;script:alert(1)">x</a>`, banned: "alert"},
		{name: "vbscript scheme", input: `<a href="vbscript:msgbox(1)">x</a>`, banned: "msgbox"},
		{name: "data URL", input: `<a href="data:text/html;base64,PHNjcmlwdD4=">x</a>`, banned: "data:"},
		{name: "relative URL hits our own origin", input: `<img src="/api/messages/1/delete">`, banned: "/api/"},
		{name: "protocol-relative URL", input: `<img src="//evil.example/x.gif">`, banned: "evil.example"},
		{name: "svg onload", input: `<svg onload="alert(1)"><circle/></svg>`, banned: "onload"},
		{name: "math element", input: `<math><mi xlink:href="javascript:alert(1)">x</mi></math>`, banned: "javascript"},
		{name: "form", input: `<form action="https://evil.example"><input name="pw"></form>`, banned: "<form"},
		{name: "base href", input: `<base href="https://evil.example/">`, banned: "<base"},
		{name: "meta refresh", input: `<meta http-equiv="refresh" content="0;url=https://evil.example">`, banned: "refresh"},
		{name: "style attribute", input: `<p style="background:url(https://evil.example/t)">x</p>`, banned: "style"},
		{name: "mXSS through noscript", input: `<noscript><p title="</noscript><img src=x onerror=alert(1)>"></noscript>`, banned: "onerror"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sanitizeHTML(tt.input)

			if strings.Contains(strings.ToLower(got), strings.ToLower(tt.banned)) {
				t.Errorf("sanitizeHTML(%q) = %q, still contains %q", tt.input, got, tt.banned)
			}
		})
	}
}

func TestSanitizeHTML_ExternalLinksOpenSafely(t *testing.T) {
	got := sanitizeHTML(`<a href="https://example.com/doc">doc</a>`)

	for _, want := range []string{`target="_blank"`, "noopener", "noreferrer"} {
		if !strings.Contains(got, want) {
			t.Errorf("sanitizeHTML() = %q, missing %q", got, want)
		}
	}
}

func TestParse_CleansAttachmentFilenamesAndContentIDs(t *testing.T) {
	raw := "From: a@example.com\r\nContent-Type: multipart/mixed; boundary=\"m\"\r\n\r\n" +
		"--m\r\nContent-Type: text/plain\r\n\r\nbody\r\n" +
		"--m\r\nContent-Type: application/octet-stream\r\n" +
		"Content-Disposition: attachment; filename*=utf-8''..%2F..%2Fetc%2Finvoice%E2%80%AEfdp.exe%0D%0AX-Evil%3A%201\r\n" +
		"Content-Id: <bad\x01id>\r\n\r\nxx\r\n--m--\r\n"

	msg := mustParse(t, raw)

	if len(msg.Attachments) != 1 {
		t.Fatalf("Attachments = %+v", msg.Attachments)
	}
	got := msg.Attachments[0]
	for _, banned := range []string{"/", "..", "\r", "\n", "\u202e"} {
		if strings.Contains(got.Filename, banned) {
			t.Errorf("Filename %q contains %q", got.Filename, banned)
		}
	}
	if strings.ContainsRune(got.ContentID, '\x01') {
		t.Errorf("ContentID %q contains a control character", got.ContentID)
	}
}

func TestParse_InlineFlagOnlyForImages(t *testing.T) {
	raw := "From: a@example.com\r\nContent-Type: multipart/related; boundary=\"r\"\r\n\r\n" +
		"--r\r\nContent-Type: text/html\r\n\r\n<p>see attached</p>\r\n" +
		"--r\r\nContent-Type: application/pdf\r\nContent-Id: <doc@x>\r\n" +
		"Content-Disposition: inline; filename=\"contract.pdf\"\r\n\r\n%PDF\r\n--r--\r\n"

	msg := mustParse(t, raw)

	if len(msg.Attachments) != 1 || msg.Attachments[0].Inline {
		t.Errorf("Attachments = %+v, want the PDF as a regular attachment", msg.Attachments)
	}
	if !msg.HasAttachments() {
		t.Error("HasAttachments() = false for an inline PDF")
	}
}

func TestParse_CapsHeaderDerivedFields(t *testing.T) {
	var refs strings.Builder
	for i := range 500 {
		fmt.Fprintf(&refs, "<r%d@x>\r\n ", i)
	}
	var to strings.Builder
	for i := range maxAddresses + 50 {
		if i > 0 {
			to.WriteString(", ")
		}
		fmt.Fprintf(&to, "u%d@example.com", i)
	}
	raw := "From: a@example.com\r\nSubject: " + strings.Repeat("ส", maxSubjectBytes) + "\r\n" +
		"To: " + to.String() + "\r\nReferences: " + refs.String() + "\r\n\r\nbody"

	msg := mustParse(t, raw)

	if len(msg.Subject) > maxSubjectBytes || !utf8.ValidString(msg.Subject) {
		t.Errorf("Subject is %d bytes or invalid UTF-8", len(msg.Subject))
	}
	if len(msg.To) > maxAddresses {
		t.Errorf("To has %d addresses, limit %d", len(msg.To), maxAddresses)
	}
	if len(msg.References) > maxReferences {
		t.Errorf("References has %d IDs, limit %d", len(msg.References), maxReferences)
	}
}

func TestParse_MessageIDWithoutBrackets(t *testing.T) {
	msg := mustParse(t, "From: a@example.com\r\nMessage-ID: abc123@host.example\r\n\r\nbody")

	if msg.MessageID != "abc123@host.example" {
		t.Errorf("MessageID = %q", msg.MessageID)
	}
}

func TestSplitAddressList_RespectsComments(t *testing.T) {
	got := splitAddressList("a@x.example (Smith, Anna), c@y.example")

	want := []string{"a@x.example (Smith, Anna)", "c@y.example"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("splitAddressList() = %q, want %q", got, want)
	}
}

func TestReadText_NormalizesLineEndsAndControls(t *testing.T) {
	got, err := readText(strings.NewReader("one\rtwo\r\nthree\x00\x07\tend"))

	if err != nil {
		t.Fatalf("readText() error: %v", err)
	}
	if got != "one\ntwo\nthree\tend" {
		t.Errorf("readText() = %q", got)
	}
}

func TestHTMLToText_SelfClosingScriptDoesNotHideText(t *testing.T) {
	got := htmlToText(`<p>before</p><script/><p>after</p>`)

	if !strings.Contains(got, "after") {
		t.Errorf("htmlToText() = %q, lost text after <script/>", got)
	}
}
