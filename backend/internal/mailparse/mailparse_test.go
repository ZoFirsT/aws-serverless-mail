package mailparse

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func parseFixture(t *testing.T, name string) *Message {
	t.Helper()
	raw, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	msg, err := Parse(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse(%s) unexpected error: %v", name, err)
	}
	return msg
}

func TestParse_PlainMessageHeaders(t *testing.T) {
	msg := parseFixture(t, "plain.eml")

	wantFrom := []Address{{Name: "Alice Example", Email: "alice@example.com"}}
	wantTo := []Address{{Email: "bob@company-a.com"}, {Name: "Carol C.", Email: "carol@company-a.com"}}
	wantCc := []Address{{Email: "dave@company-a.com"}}
	if !reflect.DeepEqual(msg.From, wantFrom) {
		t.Errorf("From = %+v, want %+v", msg.From, wantFrom)
	}
	if !reflect.DeepEqual(msg.To, wantTo) {
		t.Errorf("To = %+v, want %+v", msg.To, wantTo)
	}
	if !reflect.DeepEqual(msg.Cc, wantCc) {
		t.Errorf("Cc = %+v, want %+v", msg.Cc, wantCc)
	}
	if want := time.Date(2026, 12, 11, 2, 30, 0, 0, time.UTC); !msg.Date.Equal(want) {
		t.Errorf("Date = %v, want %v", msg.Date, want)
	}
	if msg.MessageID != "plain-1@example.com" {
		t.Errorf("MessageID = %q", msg.MessageID)
	}
	if msg.Subject != "Weekly report" {
		t.Errorf("Subject = %q", msg.Subject)
	}
	if !strings.Contains(msg.Text, "The weekly report is attached") {
		t.Errorf("Text = %q", msg.Text)
	}
	if msg.HTML != "" || len(msg.Attachments) != 0 {
		t.Errorf("unexpected HTML %q or attachments %+v", msg.HTML, msg.Attachments)
	}
	if want := "Hi Bob, The weekly report is attached in the shared drive. Thanks, Alice"; msg.Snippet != want {
		t.Errorf("Snippet = %q, want %q", msg.Snippet, want)
	}
}

func TestParse_AlternativeSanitizesHTML(t *testing.T) {
	msg := parseFixture(t, "alternative.eml")

	if msg.Subject != "นัดประชุมวันจันทร์" {
		t.Errorf("Subject = %q", msg.Subject)
	}
	if len(msg.From) != 1 || msg.From[0].Name != "สมชาย ใจดี" {
		t.Errorf("From = %+v", msg.From)
	}
	if msg.Text != "สวัสดีครับ Bob นัดประชุมวันจันทร์ 10 โมง" {
		t.Errorf("Text = %q", msg.Text)
	}
	for _, banned := range []string{"<script", "alert(1)", "onclick", "onerror", "javascript:", "<iframe", "<style", "color:red"} {
		if strings.Contains(msg.HTML, banned) {
			t.Errorf("sanitized HTML still contains %q: %s", banned, msg.HTML)
		}
	}
	for _, kept := range []string{"<b>Bob</b>", `href="https://example.com/doc"`} {
		if !strings.Contains(msg.HTML, kept) {
			t.Errorf("sanitized HTML lost %q: %s", kept, msg.HTML)
		}
	}
}

func TestParse_ThaiLegacyCharsets(t *testing.T) {
	tests := []struct {
		fixture     string
		wantSubject string
		wantText    []string
		wantHTML    []string
	}{
		{
			fixture:     "thai-tis620.eml",
			wantSubject: "ใบเสนอราคา",
			wantText:    []string{"สวัสดีครับ", "เอกสารแนบตามที่คุยกันไว้"},
		},
		{
			fixture:     "windows-874.eml",
			wantSubject: "แจ้งหนี้",
			wantText:    []string{"ยอดชำระ 1,000 บาท"},
			wantHTML:    []string{"ยอดชำระ", "<b>1,000</b>"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			msg := parseFixture(t, tt.fixture)

			if msg.Subject != tt.wantSubject {
				t.Errorf("Subject = %q, want %q", msg.Subject, tt.wantSubject)
			}
			for _, want := range tt.wantText {
				if !strings.Contains(msg.Text, want) {
					t.Errorf("Text %q does not contain %q", msg.Text, want)
				}
			}
			for _, want := range tt.wantHTML {
				if !strings.Contains(msg.HTML, want) {
					t.Errorf("HTML %q does not contain %q", msg.HTML, want)
				}
			}
			if !utf8.ValidString(msg.Text) || !utf8.ValidString(msg.Subject) {
				t.Error("output is not valid UTF-8")
			}
		})
	}
}

func TestParse_TIS620SenderName(t *testing.T) {
	msg := parseFixture(t, "thai-tis620.eml")

	want := []Address{{Name: "บริษัท ตัวอย่าง", Email: "info@legacy.co.th"}}
	if !reflect.DeepEqual(msg.From, want) {
		t.Errorf("From = %+v, want %+v", msg.From, want)
	}
}

func TestParse_AttachmentsAndInlineImages(t *testing.T) {
	msg := parseFixture(t, "mixed-attachments.eml")

	want := []Attachment{
		{PartPath: "1.2", Filename: "logo.png", ContentType: "image/png", ContentID: "logo@example.com", Inline: true, Size: 70},
		{PartPath: "2", Filename: "รายงาน ประจำเดือน.pdf", ContentType: "application/pdf", Size: 2030},
		{PartPath: "3", Filename: "ยอดขาย.csv", ContentType: "text/csv", Size: 18},
	}
	if !reflect.DeepEqual(msg.Attachments, want) {
		t.Errorf("Attachments =\n %+v\nwant\n %+v", msg.Attachments, want)
	}
	if msg.Text != "See the logo and the attached report." {
		t.Errorf("Text = %q (an attached text/csv must not become the body)", msg.Text)
	}
	if !strings.Contains(msg.HTML, `src="cid:logo@example.com"`) {
		t.Errorf("HTML lost the cid: image reference: %s", msg.HTML)
	}
	if !msg.HasAttachments() {
		t.Error("HasAttachments() = false")
	}
}

func TestParse_ThreadHeaders(t *testing.T) {
	msg := parseFixture(t, "reply.eml")

	if msg.MessageID != "reply-2@company-a.com" {
		t.Errorf("MessageID = %q", msg.MessageID)
	}
	if want := []string{"plain-1@example.com"}; !reflect.DeepEqual(msg.InReplyTo, want) {
		t.Errorf("InReplyTo = %v, want %v", msg.InReplyTo, want)
	}
	if want := []string{"root-0@example.com", "plain-1@example.com"}; !reflect.DeepEqual(msg.References, want) {
		t.Errorf("References = %v, want %v", msg.References, want)
	}
	if want := []string{"root-0@example.com", "plain-1@example.com"}; !reflect.DeepEqual(msg.ThreadParents(), want) {
		t.Errorf("ThreadParents() = %v, want %v", msg.ThreadParents(), want)
	}
}

func TestThreadParents_AddsInReplyToMissingFromReferences(t *testing.T) {
	msg := &Message{References: []string{"a@x"}, InReplyTo: []string{"b@x", "a@x"}}

	if want := []string{"a@x", "b@x"}; !reflect.DeepEqual(msg.ThreadParents(), want) {
		t.Errorf("ThreadParents() = %v, want %v", msg.ThreadParents(), want)
	}
}

func TestParse_UnknownCharsetKeepsBody(t *testing.T) {
	msg := parseFixture(t, "unknown-charset.eml")

	if msg.Text != "plain ascii body still readable" {
		t.Errorf("Text = %q", msg.Text)
	}
}

func TestParse_HTMLOnlyDerivesText(t *testing.T) {
	msg := parseFixture(t, "html-only.eml")

	if want := "December news Line one Line two & more"; msg.Snippet != want {
		t.Errorf("Snippet = %q, want %q", msg.Snippet, want)
	}
	if !strings.Contains(msg.Text, "Line two & more") {
		t.Errorf("Text = %q", msg.Text)
	}
	if !strings.Contains(msg.HTML, "<h1>") {
		t.Errorf("HTML = %q", msg.HTML)
	}
}

func TestParse_BrokenHeadersAreLenient(t *testing.T) {
	msg := parseFixture(t, "broken-headers.eml")

	if len(msg.From) != 0 {
		t.Errorf("From = %+v, want none", msg.From)
	}
	if want := []Address{{Email: "bob@company-a.com"}}; !reflect.DeepEqual(msg.To, want) {
		t.Errorf("To = %+v, want %+v", msg.To, want)
	}
	if !msg.Date.IsZero() {
		t.Errorf("Date = %v, want zero", msg.Date)
	}
	if msg.Subject != "Broken but readable" || msg.Text != "body survives" {
		t.Errorf("Subject = %q, Text = %q", msg.Subject, msg.Text)
	}
}

func TestSplitAddressList_RespectsQuotesAndBrackets(t *testing.T) {
	got := splitAddressList(`"Doe, John" <john@example.com>, <odd,local@example.com>, c@example.com`)

	want := []string{`"Doe, John" <john@example.com>`, `<odd,local@example.com>`, "c@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("splitAddressList() = %q, want %q", got, want)
	}
}

func TestParse_LenientAddressListKeepsQuotedNames(t *testing.T) {
	raw := "From: a@example.com\r\nTo: \"Doe, John\" <john@example.com>, ,,\r\n\r\nbody"

	msg, err := Parse(strings.NewReader(raw))

	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if want := []Address{{Name: "Doe, John", Email: "john@example.com"}}; !reflect.DeepEqual(msg.To, want) {
		t.Errorf("To = %+v, want %+v", msg.To, want)
	}
}

func TestHasAttachments_IgnoresInlineImages(t *testing.T) {
	msg := &Message{Attachments: []Attachment{{PartPath: "1.2", Inline: true}}}

	if msg.HasAttachments() {
		t.Error("HasAttachments() = true for inline images only")
	}
}

func TestSnippet_CollapsesWhitespaceAndCutsOnRunes(t *testing.T) {
	long := strings.Repeat("ภาษาไทย ", 100)

	got := snippet("  line\n\n\tone  " + long)

	if !strings.HasPrefix(got, "line one ภาษาไทย") {
		t.Errorf("snippet prefix = %q", got[:40])
	}
	if n := utf8.RuneCountInString(got); n != snippetRunes {
		t.Errorf("snippet has %d runes, want %d", n, snippetRunes)
	}
	if !utf8.ValidString(got) {
		t.Error("snippet is not valid UTF-8")
	}
}

func TestSearchText_IsLowercaseAndBounded(t *testing.T) {
	msg := &Message{
		Subject: "Quarterly REPORT",
		From:    []Address{{Name: "Alice Example", Email: "Alice@Example.com"}},
		Text:    strings.Repeat("Body ", 2000),
	}

	got := msg.SearchText()

	for _, want := range []string{"quarterly report", "alice example", "alice@example.com", "body body"} {
		if !strings.Contains(got, want) {
			t.Errorf("SearchText() missing %q", want)
		}
	}
	if got != strings.ToLower(got) {
		t.Error("SearchText() is not lowercase")
	}
	if len(got) > searchTextMaxBytes || !utf8.ValidString(got) {
		t.Errorf("SearchText() is %d bytes or invalid UTF-8", len(got))
	}
}

func TestParse_TruncatesHugeTextBody(t *testing.T) {
	line := strings.Repeat("ก", 100) + "\n" // 301 bytes; 5,000 lines is well over the limit
	raw := "From: a@example.com\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + strings.Repeat(line, 5000)

	msg, err := Parse(strings.NewReader(raw))

	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if len(msg.Text) > maxTextBytes || !utf8.ValidString(msg.Text) {
		t.Errorf("Text is %d bytes or invalid UTF-8, limit %d", len(msg.Text), maxTextBytes)
	}
	if len(msg.Warnings) == 0 || !strings.Contains(msg.Warnings[0], "truncated") {
		t.Errorf("Warnings = %q, want a truncation note", msg.Warnings)
	}
}

func TestParse_RejectsOverlyComplexMessages(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "too deep", raw: nestedMultipart(maxDepth + 2)},
		{name: "too many parts", raw: wideMultipart(maxParts + 1)},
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

func TestParse_RejectsUnreadableInput(t *testing.T) {
	_, err := Parse(strings.NewReader("no header separator and \x00 garbage"))

	if err == nil {
		t.Error("Parse() of garbage returned nil error")
	}
}

func nestedMultipart(depth int) string {
	var b strings.Builder
	b.WriteString("From: a@example.com\r\n")
	for i := range depth {
		fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=\"b%d\"\r\n\r\n--b%d\r\n", i, i)
	}
	b.WriteString("Content-Type: text/plain\r\n\r\nleaf\r\n")
	for i := depth - 1; i >= 0; i-- {
		fmt.Fprintf(&b, "--b%d--\r\n", i)
	}
	return b.String()
}

func wideMultipart(parts int) string {
	var b strings.Builder
	b.WriteString("From: a@example.com\r\nContent-Type: multipart/mixed; boundary=\"w\"\r\n\r\n")
	for i := range parts {
		fmt.Fprintf(&b, "--w\r\nContent-Type: text/plain\r\n\r\npart %d\r\n", i)
	}
	b.WriteString("--w--\r\n")
	return b.String()
}

func TestParse_ShowsNoBccOfReceivedMail(t *testing.T) {
	raw := "From: a@example.com\r\nTo: b@example.com\r\nBcc: Eve <eve@example.org>\r\nSubject: s\r\n\r\nbody\r\n"

	msg, err := Parse(strings.NewReader(raw))

	if err != nil || len(msg.Bcc) != 0 {
		t.Errorf("Parse = %+v, %v; want no Bcc", msg.Bcc, err)
	}
}

func TestParseDraft_KeepsTheDraftsBcc(t *testing.T) {
	raw := "From: a@example.com\r\nTo: b@example.com\r\nBcc: Eve <eve@example.org>, f@example.org\r\nSubject: s\r\n\r\nbody\r\n"

	msg, err := ParseDraft(strings.NewReader(raw))

	if err != nil {
		t.Fatalf("ParseDraft: %v", err)
	}
	want := []Address{{Name: "Eve", Email: "eve@example.org"}, {Email: "f@example.org"}}
	if !reflect.DeepEqual(msg.Bcc, want) || msg.Subject != "s" {
		t.Errorf("Bcc = %+v, want %+v", msg.Bcc, want)
	}
}
