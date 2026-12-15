package api

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// A signature is a few short lines under each message the user writes.
const (
	maxSignatureChars = 1000
	maxSignatureLines = 20
)

// SignatureReader reads the user's signature; the webmail function has it.
type SignatureReader interface {
	GetSignature(ctx context.Context, userID string) (store.Signature, error)
}

// SignatureWriter saves it. Only the mailbox function has it, as its role
// already writes the user's own items (USR#{id}).
type SignatureWriter interface {
	PutSignature(ctx context.Context, userID, text string) (store.Signature, error)
}

type signatureView struct {
	Text      string     `json:"text"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

type signatureRequest struct {
	Text string `json:"text"`
}

func viewSignature(sig store.Signature) signatureView {
	v := signatureView{Text: sig.Text}
	if !sig.UpdatedAt.IsZero() {
		at := sig.UpdatedAt.UTC()
		v.UpdatedAt = &at
	}
	return v
}

func (s Server) signature(w http.ResponseWriter, r *http.Request) {
	sig, err := s.Signatures.GetSignature(r.Context(), principalFrom(r.Context()).UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: viewSignature(sig)})
}

func (s Server) setSignature(w http.ResponseWriter, r *http.Request) {
	var req signatureRequest
	if !readBody(w, r, &req) {
		return
	}
	text, ok := cleanSignature(req.Text)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request",
			"a signature is plain text of at most 1000 characters on 20 lines, with no hidden characters or lines starting with '>'")
		return
	}
	sig, err := s.SignatureEdits.PutSignature(r.Context(), principalFrom(r.Context()).UserID, text)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: viewSignature(sig)})
}

// cleanSignature makes line endings \n and drops trailing spaces and blank
// lines. It refuses control characters other than tab and newline; format
// characters (zero-width, bidirectional overrides), line and paragraph
// separators and U+FFFD (what JSON makes of invalid UTF-8), which could hide
// or disguise text; and lines starting with '>', which mail clients and the
// editor show as quotes.
func cleanSignature(text string) (string, bool) {
	if !utf8.ValidString(text) {
		return "", false
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRightFunc(line, unicode.IsSpace)
	}
	cleaned := strings.TrimRight(strings.Join(lines, "\n"), "\n")
	if utf8.RuneCountInString(cleaned) > maxSignatureChars || strings.Count(cleaned, "\n") >= maxSignatureLines {
		return "", false
	}
	for _, line := range lines {
		if strings.HasPrefix(line, ">") {
			return "", false
		}
	}
	return cleaned, !strings.ContainsFunc(cleaned, hiddenRune)
}

func hiddenRune(c rune) bool {
	switch {
	case c == '\n' || c == '\t':
		return false
	case unicode.IsControl(c), unicode.Is(unicode.Cf, c), unicode.In(c, unicode.Zl, unicode.Zp):
		return true
	default:
		return c == utf8.RuneError
	}
}
