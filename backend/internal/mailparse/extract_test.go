package mailparse

import (
	"errors"
	"strings"
	"testing"
)

const withFiles = "From: a@example.com\r\nTo: b@example.com\r\nSubject: files\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=b1\r\n\r\n" +
	"--b1\r\nContent-Type: text/plain\r\n\r\nSee attached.\r\n" +
	"--b1\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"../report.pdf\"\r\n" +
	"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjc=\r\n" +
	"--b1\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment\r\n\r\nraw bytes\r\n" +
	"--b1--\r\n"

func TestExtractParts_ReturnsTheDecodedFiles(t *testing.T) {
	parts, err := ExtractParts(strings.NewReader(withFiles), []string{"2", "3"}, 1<<20)

	if err != nil {
		t.Fatalf("ExtractParts: %v", err)
	}
	if len(parts) != 2 {
		t.Fatalf("parts = %+v, want 2", parts)
	}
	if p := parts[0]; p.Path != "2" || p.Filename != "report.pdf" || p.ContentType != "application/pdf" || string(p.Data) != "%PDF-1.7" {
		t.Errorf("first = %+v (%q)", p, p.Data)
	}
	// A file with no name gets one, so it can still be sent.
	if p := parts[1]; p.Filename != "attachment" || string(p.Data) != "raw bytes" {
		t.Errorf("second = %+v (%q)", p, p.Data)
	}
}

func TestExtractParts_RefusesMissingPartsAndTheBody(t *testing.T) {
	for _, paths := range [][]string{{"9"}, {"1"}} {
		if _, err := ExtractParts(strings.NewReader(withFiles), paths, 1<<20); !errors.Is(err, ErrNoSuchPart) {
			t.Errorf("ExtractParts(%v) = %v, want ErrNoSuchPart", paths, err)
		}
	}
}

func TestExtractParts_StopsAtTheSizeLimit(t *testing.T) {
	if _, err := ExtractParts(strings.NewReader(withFiles), []string{"2", "3"}, 10); !errors.Is(err, ErrPartsTooLarge) {
		t.Errorf("ExtractParts = %v, want ErrPartsTooLarge", err)
	}
}

// A second inline text part is an attachment to Parse, so it can be forwarded.
const twoTexts = "From: a@example.com\r\nSubject: t\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=b1\r\n\r\n" +
	"--b1\r\nContent-Type: text/plain\r\n\r\nThe text.\r\n" +
	"--b1\r\nContent-Type: text/plain; charset=iso-8859-1\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\ncaf=E9\r\n" +
	"--b1\r\nContent-Type: multipart/alternative\r\n\r\nno boundary\r\n" +
	"--b1--\r\n"

func TestExtractParts_FindsEveryAttachmentParseLists(t *testing.T) {
	for _, raw := range []string{withFiles, twoTexts} {
		msg, err := Parse(strings.NewReader(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		var paths []string
		for _, a := range msg.Attachments {
			paths = append(paths, a.PartPath)
		}

		parts, err := ExtractParts(strings.NewReader(raw), paths, 1<<20)

		if err != nil || len(parts) != len(paths) {
			t.Errorf("ExtractParts(%v) = %+v, %v", paths, parts, err)
		}
	}
}

func TestExtractParts_DeclaresTextItConvertedToUTF8(t *testing.T) {
	parts, err := ExtractParts(strings.NewReader(twoTexts), []string{"2"}, 1<<20)

	if err != nil || len(parts) != 1 || string(parts[0].Data) != "café" || parts[0].Charset != "utf-8" {
		t.Errorf("ExtractParts = %+v, %v; want café as UTF-8", parts, err)
	}
}
