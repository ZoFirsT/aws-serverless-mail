package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeSignatures keeps one signature per user ID.
type fakeSignatures struct {
	byUser map[string]store.Signature
	err    error
}

func (f *fakeSignatures) GetSignature(_ context.Context, userID string) (store.Signature, error) {
	return f.byUser[userID], f.err
}

func (f *fakeSignatures) PutSignature(_ context.Context, userID, text string) (store.Signature, error) {
	if f.err != nil {
		return store.Signature{}, f.err
	}
	saved := store.Signature{Text: text, UpdatedAt: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	f.byUser[userID] = saved
	return saved, nil
}

// signatureHandlers are the webmail API (reads) and the mailbox API (writes), sharing one store.
func signatureHandlers() (*fakeSignatures, http.Handler, http.Handler) {
	f := newFixture()
	sigs := &fakeSignatures{byUser: map[string]store.Signature{}}
	log := slog.New(slog.NewJSONHandler(f.logs, nil))
	principals := NewPrincipalCache(f.dir, time.Minute)
	webmail := Server{
		Principals: principals, Mailbox: f.mailbox, Blobs: f.blobs, Signatures: sigs,
		ClientID: testClientID, Issuer: testIssuer, Log: log,
	}.Handler()
	mailbox := Server{
		Principals: principals, Changes: &fakeChanges{}, SignatureEdits: sigs,
		ClientID: testClientID, Issuer: testIssuer, Log: log,
	}.Handler()
	return sigs, webmail, mailbox
}

func putSignature(t *testing.T, h http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	return change(t, h, http.MethodPut, "/api/settings/signature", body)
}

func signatureOf(t *testing.T, h http.Handler) map[string]any {
	t.Helper()
	rec := change(t, h, http.MethodGet, "/api/settings/signature", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", rec.Code, rec.Body)
	}
	data, _ := decode(t, rec)["data"].(map[string]any)
	return data
}

func TestSignature_IsEmptyUntilSaved(t *testing.T) {
	_, webmail, _ := signatureHandlers()

	got := signatureOf(t, webmail)

	if got["text"] != "" || got["updatedAt"] != nil {
		t.Errorf("signature = %v, want empty text and no time", got)
	}
}

func TestSignature_SavedByTheMailboxAPIAndReadByTheWebmailAPI(t *testing.T) {
	sigs, webmail, mailbox := signatureHandlers()

	rec := putSignature(t, mailbox, `{"text": "Alice\r\nCompany A  \n\n"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body)
	}
	// Line endings become \n, and trailing spaces and blank lines go.
	if saved := sigs.byUser["u-alice"].Text; saved != "Alice\nCompany A" {
		t.Errorf("saved = %q", saved)
	}
	got := signatureOf(t, webmail)
	if got["text"] != "Alice\nCompany A" || got["updatedAt"] != "2026-12-15T09:00:00Z" {
		t.Errorf("signature = %v", got)
	}
}

func TestSignature_RefusesWhatCannotGoUnderAMessage(t *testing.T) {
	_, _, mailbox := signatureHandlers()
	cases := map[string]string{
		"too long":       `{"text": "` + strings.Repeat("x", maxSignatureChars+1) + `"}`,
		"control":        `{"text": "a\u0007b"}`,
		"bidi override":  `{"text": "a\u202eb"}`,
		"zero width":     `{"text": "a\u200bb"}`,
		"line separator": `{"text": "a\u2028b"}`,
		"replacement":    `{"text": "a\ufffdb"}`,
		"21 lines":       `{"text": "` + strings.Repeat("x\\n", maxSignatureLines) + `x"}`,
		"quoted line":    `{"text": "Alice\n> not a quote"}`,
		"unknown field":  `{"text": "a", "html": "<b>a</b>"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := putSignature(t, mailbox, body)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestSignature_AcceptsTabsAndTheLongestAllowed(t *testing.T) {
	_, _, mailbox := signatureHandlers()

	tab := putSignature(t, mailbox, `{"text": "a\tb"}`)
	longest := putSignature(t, mailbox, `{"text": "`+strings.Repeat("é", maxSignatureChars)+`"}`)
	mostLines := putSignature(t, mailbox, `{"text": "`+strings.Repeat("x\\n", maxSignatureLines-1)+`x"}`)

	if tab.Code != http.StatusOK || longest.Code != http.StatusOK || mostLines.Code != http.StatusOK {
		t.Errorf("statuses = %d, %d, %d; want 200", tab.Code, longest.Code, mostLines.Code)
	}
}

func TestSignature_StoreFailuresAreUnavailable(t *testing.T) {
	sigs, webmail, mailbox := signatureHandlers()
	sigs.err = errors.New("dynamodb down")

	read := change(t, webmail, http.MethodGet, "/api/settings/signature", "")
	write := putSignature(t, mailbox, `{"text": "Alice"}`)

	if read.Code != http.StatusServiceUnavailable || write.Code != http.StatusServiceUnavailable {
		t.Errorf("statuses = %d, %d; want 503", read.Code, write.Code)
	}
}

func TestSignature_EachAPIServesOnlyItsOwnRoute(t *testing.T) {
	_, webmail, mailbox := signatureHandlers()

	if rec := putSignature(t, webmail, `{"text": "a"}`); rec.Code != http.StatusNotFound {
		t.Errorf("webmail PUT = %d, want 404", rec.Code)
	}
	if rec := change(t, mailbox, http.MethodGet, "/api/settings/signature", ""); rec.Code != http.StatusNotFound {
		t.Errorf("mailbox GET = %d, want 404", rec.Code)
	}
}
