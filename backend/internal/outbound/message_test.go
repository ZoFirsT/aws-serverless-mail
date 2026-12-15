package outbound

import (
	"bytes"
	"errors"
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
