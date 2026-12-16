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
