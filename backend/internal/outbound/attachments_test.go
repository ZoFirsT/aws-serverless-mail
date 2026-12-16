package outbound

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
)

func TestCheckAttachment_AcceptsOrdinaryFiles(t *testing.T) {
	for _, tc := range []struct{ name, contentType string }{
		{"report.pdf", "application/pdf"},
		{"รายงาน ไตรมาส 3.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		{"photo.JPG", "image/jpeg"},
		{"notes", "text/plain"},
	} {
		if err := CheckAttachment(tc.name, tc.contentType); err != nil {
			t.Errorf("CheckAttachment(%q, %q) = %v, want nil", tc.name, tc.contentType, err)
		}
	}
}

func TestCheckAttachment_RefusesWhatSESOrMailCannotCarry(t *testing.T) {
	for _, tc := range []struct{ name, contentType string }{
		{"setup.exe", "application/octet-stream"},
		{"Script.JS", "text/javascript"},
		{"run.bat", "application/octet-stream"},
		{"trick.exe.", "application/octet-stream"},
		{"trick.exe  ", "application/octet-stream"},
		{"", "text/plain"},
		{"a/b.txt", "text/plain"},
		{`a\b.txt`, "text/plain"},
		{"line\nbreak.txt", "text/plain"},
		{"bidi\u202etxt.exe", "text/plain"},
		{strings.Repeat("a", 256) + ".txt", "text/plain"},
		{"ok.txt", "not a type"},
		{"ok.txt", "text/plain; charset=utf-8"},
		{"ok.txt", ""},
	} {
		if err := CheckAttachment(tc.name, tc.contentType); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("CheckAttachment(%q, %q) = %v, want ErrInvalidMessage", tc.name, tc.contentType, err)
		}
	}
}

func TestValidate_CapsTheNumberOfAttachments(t *testing.T) {
	m := sample()
	for range MaxAttachments + 1 {
		m.Attachments = append(m.Attachments, Attachment{Filename: "a.txt", ContentType: "text/plain", Ref: "upload:x"})
	}

	if err := m.Validate(); !errors.Is(err, ErrInvalidMessage) {
		t.Errorf("Validate = %v, want ErrInvalidMessage", err)
	}
}

func TestValidate_ChecksTheForwardedParts(t *testing.T) {
	for _, fwd := range []Forward{
		{Folder: "inbox", UID: 0, Parts: []string{"2"}},
		{Folder: "in#box", UID: 3, Parts: []string{"2"}},
		{Folder: "inbox", UID: 3, Parts: []string{"2.x"}},
		{Folder: "inbox", UID: 3, Parts: nil},
	} {
		m := sample()
		m.Forward = &fwd

		if err := m.Validate(); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("Validate with forward %+v = %v, want ErrInvalidMessage", fwd, err)
		}
	}
}

func TestCheckLoaded_CapsTheTotalSize(t *testing.T) {
	m := sample()
	half := MaxAttachmentBytes/2 + 1
	m.Attachments = []Attachment{
		{Filename: "a.bin", ContentType: "application/octet-stream", Data: make([]byte, half)},
		{Filename: "b.bin", ContentType: "application/octet-stream", Data: make([]byte, half)},
	}

	if err := m.CheckLoaded(); !errors.Is(err, ErrInvalidMessage) {
		t.Errorf("CheckLoaded = %v, want ErrInvalidMessage", err)
	}
	m.Attachments = m.Attachments[:1]
	if err := m.CheckLoaded(); err != nil {
		t.Errorf("CheckLoaded of one = %v, want nil", err)
	}
}

func TestBuild_SendsAttachmentsAfterTheText(t *testing.T) {
	m := sample()
	pdf := bytes.Repeat([]byte("%PDF-1.7 "), 1000)
	m.Attachments = []Attachment{
		{Filename: "รายงาน.pdf", ContentType: "application/pdf", Data: pdf},
		{Filename: "notes.txt", ContentType: "text/plain", Data: []byte("hello")},
	}

	raw, err := Build(m, "01OUT@company-a.com", time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC))

	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if msg.Text != m.Text || len(msg.Attachments) != 2 {
		t.Fatalf("parsed text %q, attachments %+v", msg.Text, msg.Attachments)
	}
	first := msg.Attachments[0]
	if first.Filename != "รายงาน.pdf" || first.ContentType != "application/pdf" || first.Size != int64(len(pdf)) || first.Inline {
		t.Errorf("first attachment = %+v", first)
	}
	for i, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Fatalf("line %d is %d bytes, over SMTP's limit", i, len(line))
		}
	}
}

func TestBuildDraft_KeepsItsAttachmentsAndBcc(t *testing.T) {
	m := sample()
	m.Attachments = []Attachment{{Filename: "a.txt", ContentType: "text/plain", Data: []byte("x")}}

	raw, err := BuildDraft(m, "draft-1@company-a.com", time.Now())

	if err != nil {
		t.Fatalf("BuildDraft: %v", err)
	}
	msg, _ := mailparse.ParseDraft(bytes.NewReader(raw))
	if msg == nil || len(msg.Attachments) != 1 || msg.Attachments[0].Filename != "a.txt" || len(msg.Bcc) != 1 {
		t.Errorf("draft = %+v; want its attachment and its Bcc (#86)", msg)
	}
	if sent, _ := Build(m, "m-1@company-a.com", time.Now()); bytes.Contains(sent, []byte("Bcc:")) {
		t.Errorf("a message to send keeps its Bcc")
	}
}

func TestCheckAttachment_RefusesTypesThatHoldParts(t *testing.T) {
	for _, ct := range []string{"multipart/mixed", "message/rfc822", "message/partial"} {
		if err := CheckAttachment("a.eml", ct); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("CheckAttachment(%q) = %v, want ErrInvalidMessage", ct, err)
		}
	}
}

func TestValidate_RefusesTheSameUploadTwice(t *testing.T) {
	m := sample()
	file := Attachment{Filename: "a.txt", ContentType: "text/plain", Ref: UploadRefPrefix + uploadID}
	m.Attachments = []Attachment{file, file}

	if err := m.Validate(); !errors.Is(err, ErrInvalidMessage) {
		t.Errorf("Validate = %v, want ErrInvalidMessage", err)
	}
}

func TestBuild_KeepsEveryLineWithinSMTPsLimit(t *testing.T) {
	m := sample()
	long := strings.Repeat("ไฟล์", 20) + ".pdf" // 244 bytes of UTF-8, near the 255-byte limit
	m.Attachments = []Attachment{
		{Filename: long, ContentType: "application/pdf", Data: bytes.Repeat([]byte{0xff, 0, '\n'}, 5000)},
		{Filename: "a.csv", ContentType: "text/csv", Charset: "utf-8", Data: []byte(strings.Repeat("x", 3000) + "\n")},
	}

	raw, err := Build(m, "01OUT@company-a.com", time.Now())

	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for i, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Fatalf("line %d is %d bytes", i, len(line))
		}
	}
	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil || len(msg.Attachments) != 2 || msg.Attachments[1].Size != 3001 {
		t.Errorf("parsed = %+v, %v", msg, err)
	}
	if !strings.Contains(string(raw), "text/csv; charset=utf-8") {
		t.Error("the CSV lost its charset")
	}
}

func TestBuildDraft_ItsPartsComeBackOutAsTheSameFiles(t *testing.T) {
	m := sample()
	m.Attachments = []Attachment{
		{Filename: "a.pdf", ContentType: "application/pdf", Data: []byte("%PDF-1.7 a")},
		{Filename: "b.txt", ContentType: "text/plain", Data: []byte("bee")},
	}
	raw, err := BuildDraft(m, "draft-1@company-a.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mailparse.ParseDraft(bytes.NewReader(raw))
	if err != nil || len(msg.Attachments) != 2 {
		t.Fatalf("parsed = %+v, %v", msg, err)
	}
	paths := []string{msg.Attachments[0].PartPath, msg.Attachments[1].PartPath}

	parts, err := mailparse.ExtractParts(bytes.NewReader(raw), paths, MaxAttachmentBytes)

	if err != nil || len(parts) != 2 || string(parts[0].Data) != "%PDF-1.7 a" || string(parts[1].Data) != "bee" {
		t.Errorf("parts %v of the draft came back as %+v, %v", paths, parts, err)
	}
}
