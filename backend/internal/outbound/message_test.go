package outbound

import (
	"bytes"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
)

func addr(email string) mail.Address { return mail.Address{Address: email} }

func sample() Message {
	return Message{
		From:       mail.Address{Name: "Hello Team", Address: "hello@company-a.com"},
		To:         []mail.Address{{Name: "Alice", Address: "alice@example.org"}},
		Cc:         []mail.Address{addr("carol@company-a.com")},
		Bcc:        []mail.Address{addr("secret@example.org")},
		Subject:    "สวัสดี: plans",
		Text:       "Hi Alice,\n\nSee you soon.",
		HTML:       "<p>Hi Alice,</p><p>See you soon.</p>",
		InReplyTo:  "<parent@example.org>",
		References: []string{"<root@example.org>", "<parent@example.org>"},
	}
}

func TestBuild_WritesAMessageAnyClientCanRead(t *testing.T) {
	date := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)

	raw, err := Build(sample(), "01ABC@company-a.com", date)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse built message: %v", err)
	}

	if msg.Subject != "สวัสดี: plans" || msg.MessageID != "01ABC@company-a.com" || !msg.Date.Equal(date) {
		t.Errorf("subject, id, date = %q, %q, %v", msg.Subject, msg.MessageID, msg.Date)
	}
	if len(msg.From) != 1 || msg.From[0].Name != "Hello Team" || msg.From[0].Email != "hello@company-a.com" {
		t.Errorf("from = %+v", msg.From)
	}
	if len(msg.To) != 1 || msg.To[0].Email != "alice@example.org" || len(msg.Cc) != 1 || msg.Cc[0].Email != "carol@company-a.com" {
		t.Errorf("to, cc = %+v, %+v", msg.To, msg.Cc)
	}
	if strings.TrimSpace(msg.Text) != "Hi Alice,\n\nSee you soon." || !strings.Contains(msg.HTML, "See you soon.") {
		t.Errorf("text, html = %q, %q", msg.Text, msg.HTML)
	}
	if strings.Join(msg.InReplyTo, ",") != "parent@example.org" || strings.Join(msg.References, ",") != "root@example.org,parent@example.org" {
		t.Errorf("in-reply-to, references = %v, %v", msg.InReplyTo, msg.References)
	}
	// The multipart boundary is random hex, so look for the header, not the letters.
	if bytes.Contains(bytes.ToLower(raw), []byte("\nbcc:")) || bytes.Contains(raw, []byte("secret@")) {
		t.Error("the Bcc recipient is in the message; it must only be in the envelope")
	}
}

// A sender name is free text a user types: whatever it holds, the message
// keeps one From with the real address, and no header of its own.
func TestBuild_ANameCannotChangeTheFromAddress(t *testing.T) {
	for _, name := range []string{
		`Doe, John`, `John "Jack" Doe`, `back\slash`, `Support <help@example.org>`, `a@example.org, b`,
		`อลิซ <help@example.org>, "x"`, `(comment)`, `;:`, `'`,
	} {
		m := Message{
			From: mail.Address{Name: name, Address: "hello@company-a.com"}, To: []mail.Address{{Address: "bob@example.net"}},
			Subject: "hi", Text: "x",
		}

		raw, err := Build(m, "id@company-a.com", time.Unix(0, 0))

		if err != nil {
			t.Errorf("%q: %v", name, err)
			continue
		}
		got, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("%q: read back: %v", name, err)
		}
		from, err := got.Header.AddressList("From")
		if err != nil || len(from) != 1 || from[0].Address != "hello@company-a.com" || from[0].Name != name {
			t.Errorf("%q: From = %v, %v; want that name on the one real address\n%s", name, from, err, got.Header.Get("From"))
		}
	}
}

func TestBuild_KeepsLinesShortAndSendsOnlyThePartsGiven(t *testing.T) {
	m := sample()
	m.HTML = ""
	m.Text = strings.Repeat("long line ", 300)

	raw, err := Build(m, "01ABC@company-a.com", time.Now())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	for i, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Fatalf("line %d is %d bytes; SMTP allows 998", i, len(line))
		}
	}
	if bytes.Contains(raw, []byte("multipart/alternative")) || bytes.Contains(raw, []byte("text/html")) {
		t.Error("a text-only message has an HTML part")
	}
	msg, _ := mailparse.Parse(bytes.NewReader(raw))
	if strings.TrimSpace(msg.Text) != strings.TrimSpace(m.Text) {
		t.Error("the long text did not survive encoding")
	}
}

func TestBuild_FoldsALongNonASCIISubjectIntoShortLines(t *testing.T) {
	m := sample()
	m.Subject = strings.Repeat("สวัสดีครับ", MaxSubjectRunes/10)
	m.From.Name = strings.Repeat("ทีม", 21)
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	raw, err := Build(m, "01ABC@company-a.com", time.Now())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	for i, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 78 && !strings.HasPrefix(line, "=") && i < 20 {
			t.Errorf("header line %d is %d bytes: %.60s…", i, len(line), line)
		}
	}
	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil || msg.Subject != m.Subject || msg.From[0].Name != m.From.Name {
		t.Errorf("parsed subject %q, name %q, %v", msg.Subject, msg.From[0].Name, err)
	}
}

func TestBuild_KeepsASubjectWholeWhenItsLastWordIsASCII(t *testing.T) {
	// The first 39 bytes of this subject are one encoded word; the rest,
	// "s", is plain ASCII, which must still be an encoded word, or readers
	// keep the space between the two.
	m := sample()
	m.Subject = "Undeliverable: สวัสดี: plans"

	raw, err := Build(m, "01ABC@company-a.com", time.Now())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil || msg.Subject != m.Subject {
		t.Errorf("parsed subject %q, %v; want %q", msg.Subject, err, m.Subject)
	}
}

func TestASCIIEmail_TurnsOnlyTheDomainIntoASCII(t *testing.T) {
	for in, want := range map[string]string{
		"a@ไทย.com":           "a@xn--o3cw4h.com",
		"a@Exämple.org":       "a@xn--exmple-cua.org",
		"a@example.org":       "a@example.org",
		"A+b@EXAMPLE.org":     "A+b@EXAMPLE.org",
		"สมชาย@example.org":   "สมชาย@example.org",
		"no address":          "no address",
		"a@\u0e48.com":        "a@\u0e48.com",
		"a@ไทย.com@elsewhere": "a@ไทย.com@elsewhere",
	} {
		if got := ASCIIEmail(in); got != want {
			t.Errorf("ASCIIEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidate_AcceptsAGoodMessage(t *testing.T) {
	if err := sample().Validate(); err != nil {
		t.Errorf("Validate = %v", err)
	}
}

func TestValidate_RefusesWhatCouldHarmTheAccountOrTheHeaders(t *testing.T) {
	many := make([]mail.Address, MaxRecipients+1)
	for i := range many {
		many[i] = addr(strings.Repeat("a", i+1) + "@example.org")
	}
	cases := []struct {
		name   string
		change func(*Message)
	}{
		{"no recipients", func(m *Message) { m.To, m.Cc, m.Bcc = nil, nil, nil }},
		{"too many recipients", func(m *Message) { m.To = many }},
		{"a bad recipient", func(m *Message) { m.To = []mail.Address{addr("not-an-address")} }},
		{"an IDN recipient", func(m *Message) { m.To = []mail.Address{addr("a@exämple.com")} }},
		{"a non-ASCII local part", func(m *Message) { m.To = []mail.Address{addr("é@example.com")} }},
		{"an IP literal", func(m *Message) { m.To = []mail.Address{addr("a@[1.2.3.4]")} }},
		{"a domain label starting with a hyphen", func(m *Message) { m.To = []mail.Address{addr("a@-x.com")} }},
		{"a hash in the local part", func(m *Message) { m.To = []mail.Address{addr("a#b@example.com")} }},
		{"a local part too long", func(m *Message) { m.To = []mail.Address{addr(strings.Repeat("a", 65) + "@example.com")} }},
		{"an encoded-looking name", func(m *Message) { m.From.Name = "=?utf-8?b?QWRtaW4=?=" }},
		{"a bidi override in a name", func(m *Message) { m.From.Name = "Bob\u202Emoc.evil" }},
		{"a control character in the subject", func(m *Message) { m.Subject = "hi\x07" }},
		{"a subject over the character limit", func(m *Message) { m.Subject = strings.Repeat("ก", MaxSubjectRunes+1) }},
		{"a recipient with a newline", func(m *Message) { m.To = []mail.Address{addr("a@example.org\r\nBcc: x@y.z")} }},
		{"a bad sender", func(m *Message) { m.From = addr("nobody") }},
		{"a sender name with a newline", func(m *Message) { m.From.Name = "Eve\r\nBcc: x@y.z" }},
		{"a subject with a newline", func(m *Message) { m.Subject = "hi\r\nBcc: x@y.z" }},
		{"a subject too long", func(m *Message) { m.Subject = strings.Repeat("x", MaxSubjectBytes+1) }},
		{"a subject that is not UTF-8", func(m *Message) { m.Subject = "\xff" }},
		{"a body too large", func(m *Message) { m.Text = strings.Repeat("x", MaxBodyBytes); m.HTML = "x" }},
		{"a bad In-Reply-To", func(m *Message) { m.InReplyTo = "parent@example.org" }},
		{"a reference with a space", func(m *Message) { m.References = []string{"<a b@example.org>"} }},
		{"too many references", func(m *Message) { m.References = make([]string, maxReferences+1) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := sample()
			tc.change(&m)
			if err := m.Validate(); !errors.Is(err, ErrInvalidMessage) {
				t.Errorf("Validate = %v, want ErrInvalidMessage", err)
			}
		})
	}
}

func TestRecipients_AreTheEnvelopeOnceEach(t *testing.T) {
	m := sample()
	m.Bcc = append(m.Bcc, addr("Alice@Example.org"))

	got := m.Recipients()

	want := []string{"alice@example.org", "carol@company-a.com", "secret@example.org"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Recipients = %v, want %v", got, want)
	}
}

func TestValidateDraft_AllowsAnUnfinishedMessage(t *testing.T) {
	empty := Message{From: addr("hello@company-a.com")}
	if err := empty.ValidateDraft(); err != nil {
		t.Errorf("ValidateDraft(no recipients, no subject, no body) = %v, want nil", err)
	}
}

func TestValidateDraft_RefusesWhatCouldHarmTheHeaders(t *testing.T) {
	cases := map[string]func(*Message){
		"bad sender":    func(m *Message) { m.From = addr("not an address") },
		"bad recipient": func(m *Message) { m.Bcc = []mail.Address{addr("x@")} },
		"subject break": func(m *Message) { m.Subject = "a\r\nBcc: x@example.org" },
		"big body":      func(m *Message) { m.Text = strings.Repeat("x", MaxBodyBytes+1) },
		"bad reference": func(m *Message) { m.References = []string{"nope"} },
		"too many": func(m *Message) {
			m.To = nil
			for i := range MaxRecipients + 1 {
				m.To = append(m.To, addr(fmt.Sprintf("r%d@example.org", i)))
			}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			m := sample()
			change(&m)

			if err := m.ValidateDraft(); !errors.Is(err, ErrInvalidMessage) {
				t.Errorf("ValidateDraft = %v, want ErrInvalidMessage", err)
			}
		})
	}
}

func TestBuildDraft_KeepsTheBccAndMarksTheDraft(t *testing.T) {
	date := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)

	raw, err := BuildDraft(sample(), "draft-01ABC@company-a.com", date)
	if err != nil {
		t.Fatalf("BuildDraft: %v", err)
	}
	msg, err := mailparse.ParseDraft(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse draft: %v", err)
	}

	if len(msg.Bcc) != 1 || msg.Bcc[0].Email != "secret@example.org" {
		t.Errorf("bcc = %+v, want the draft's Bcc kept", msg.Bcc)
	}
	if msg.Subject != "สวัสดี: plans" || msg.MessageID != "draft-01ABC@company-a.com" || !strings.Contains(msg.HTML, "See you soon.") {
		t.Errorf("subject, id, html = %q, %q, %q", msg.Subject, msg.MessageID, msg.HTML)
	}
}

func TestBuildDraft_WritesAnEmptyDraft(t *testing.T) {
	raw, err := BuildDraft(Message{From: addr("hello@company-a.com")}, "d@company-a.com", time.Unix(0, 0))
	if err != nil {
		t.Fatalf("BuildDraft: %v", err)
	}
	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil || len(msg.To) != 0 || strings.TrimSpace(msg.Text) != "" {
		t.Errorf("empty draft = %+v, %v", msg, err)
	}
}

func TestBuild_MarksAnAutomaticReply(t *testing.T) {
	m := Message{
		From: mail.Address{Address: "bob@example.net"}, To: []mail.Address{{Address: "alice@example.org"}},
		Subject: "Re: hi", Text: "Away.", AutoReply: true,
	}

	raw, err := Build(m, "a1@example.net", time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))

	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(string(raw), "Auto-Submitted: auto-replied\r\n") || !strings.Contains(string(raw), "X-Auto-Response-Suppress: All\r\n") {
		t.Errorf("headers missing:\n%s", raw)
	}
	plain, _ := Build(Message{From: m.From, To: m.To, Subject: "hi", Text: "x"}, "a2@example.net", time.Now())
	if strings.Contains(string(plain), "Auto-Submitted") {
		t.Errorf("an ordinary message is marked automatic")
	}
}
