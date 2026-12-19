package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeSends struct {
	authors  []outbound.Author
	messages []outbound.Message
	err      error
}

func (f *fakeSends) Submit(_ context.Context, author outbound.Author, m outbound.Message) (outbound.Receipt, error) {
	f.authors = append(f.authors, author)
	f.messages = append(f.messages, m)
	if f.err != nil {
		return outbound.Receipt{}, f.err
	}
	return outbound.Receipt{ID: "01OUT", MessageID: "<01OUT@example.com>"}, nil
}

func sendFixture() (*fixture, *fakeSends, http.Handler) {
	f := newFixture()
	sends := &fakeSends{}
	principals := NewPrincipalCache(f.dir, time.Minute)
	h := Server{
		Principals: principals, Sends: sends, Region: "ap-southeast-1",
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
	return f, sends, h
}

// postSend posts as alice, a USER: anyone signed in may send as themselves.
func postSend(t *testing.T, h http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/send", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(WithClaims(req.Context(), accessClaims(userSub)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const goodSend = `{
	"from": {"name": "Alice", "address": "alice@example.com"},
	"to": [{"name": "Carol", "address": "carol@example.org"}],
	"cc": [{"address": "bob@example.com"}],
	"bcc": [{"address": "secret@example.org"}],
	"subject": "Plans",
	"text": "Hi",
	"html": "<p>Hi</p>",
	"inReplyTo": "<parent@example.org>",
	"references": ["<root@example.org>", "<parent@example.org>"]
}`

func TestSend_QueuesTheMessageAsTheSignedInUser(t *testing.T) {
	_, sends, h := sendFixture()

	rec := postSend(t, h, goodSend)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body)
	}
	data, _ := decode(t, rec)["data"].(map[string]any)
	if data["id"] != "01OUT" || data["messageId"] != "<01OUT@example.com>" {
		t.Errorf("data = %v", data)
	}
	if len(sends.authors) != 1 || sends.authors[0].UserID != "u-alice" {
		t.Errorf("author = %+v, want u-alice", sends.authors)
	}
	m := sends.messages[0]
	if m.From.Name != "Alice" || m.From.Address != "alice@example.com" || len(m.To) != 1 || m.To[0].Address != "carol@example.org" ||
		len(m.Cc) != 1 || len(m.Bcc) != 1 || m.Subject != "Plans" || m.Text != "Hi" || m.HTML != "<p>Hi</p>" ||
		m.InReplyTo != "<parent@example.org>" || len(m.References) != 2 {
		t.Errorf("message = %+v", m)
	}
}

func TestSend_TakesARecipientOnAThaiDomain(t *testing.T) {
	_, sends, h := sendFixture()

	rec := postSend(t, h, strings.Replace(goodSend, "carol@example.org", "carol@ไทย.com", 1))

	if rec.Code != http.StatusAccepted || len(sends.messages) != 1 || sends.messages[0].To[0].Address != "carol@xn--o3cw4h.com" {
		t.Errorf("status %d, messages %+v; want the domain in ASCII", rec.Code, sends.messages)
	}
}

func TestSend_AnswersEachRefusalWithWhatToDo(t *testing.T) {
	cases := []struct {
		err      error
		wantCode int
		wantErr  string
	}{
		{fmt.Errorf("%w: recipient 2: not an address", outbound.ErrInvalidMessage), http.StatusBadRequest, "invalid_message"},
		{outbound.ErrFromNotAllowed, http.StatusForbidden, "sender_not_allowed"},
		{outbound.ErrDomainNotActive, http.StatusConflict, "domain_inactive"},
		{outbound.ErrSendingPaused, http.StatusConflict, "sending_paused"},
		{store.ErrSendLimit, http.StatusTooManyRequests, "send_limit"},
		{errors.New("queue down"), http.StatusServiceUnavailable, "unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.wantErr, func(t *testing.T) {
			f, sends, h := sendFixture()
			sends.err = tc.err

			rec := postSend(t, h, goodSend)

			if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantErr {
				t.Errorf("status = %d %q, want %d %q: %s", rec.Code, errorCode(t, rec), tc.wantCode, tc.wantErr, rec.Body)
			}
			if strings.Contains(f.logs.String(), "@") {
				t.Errorf("logs name an address: %s", f.logs)
			}
		})
	}
}

func TestSend_SaysWhichFieldIsWrong(t *testing.T) {
	_, sends, h := sendFixture()
	sends.err = fmt.Errorf("%w: recipient 2: not an address", outbound.ErrInvalidMessage)

	rec := postSend(t, h, goodSend)

	if !strings.Contains(rec.Body.String(), "recipient 2: not an address") {
		t.Errorf("body = %s, want the field named", rec.Body)
	}
}

func TestSend_RefusesBodiesItCannotRead(t *testing.T) {
	_, sends, h := sendFixture()

	for name, body := range map[string]string{
		"unknown field": `{"to": [], "priority": "high"}`,
		"not JSON":      `{`,
		"too large":     `{"text": "` + strings.Repeat("x", maxSendBodyBytes) + `"}`,
	} {
		rec := postSend(t, h, body)
		if rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("%s: status = %d, want a 4xx", name, rec.Code)
		}
	}
	if len(sends.messages) != 0 {
		t.Error("an unreadable body reached the submitter")
	}
}

func TestSend_OnlyThisFunctionServesTheRoute(t *testing.T) {
	f, _, h := sendFixture()

	if rec := f.doWith(t, httptest.NewRequest(http.MethodPost, "/api/send", strings.NewReader(goodSend)), accessClaims(userSub)); rec.Code != http.StatusNotFound {
		t.Errorf("webmail function: POST /api/send = %d, want 404", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/folders", nil).WithContext(WithClaims(context.Background(), accessClaims(userSub)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("send function: GET /api/folders = %d, want 404", rec.Code)
	}
}

func TestSend_PassesTheIdempotencyKeyOn(t *testing.T) {
	_, sends, h := sendFixture()
	req := httptest.NewRequest(http.MethodPost, "/api/send", strings.NewReader(goodSend))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "6f1c2b0e-8d4a-4f7e-9a51-2c3d4e5f6a7b")
	req = req.WithContext(WithClaims(req.Context(), accessClaims(userSub)))
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted || len(sends.authors) != 1 || sends.authors[0].IdempotencyKey != "6f1c2b0e-8d4a-4f7e-9a51-2c3d4e5f6a7b" {
		t.Errorf("status = %d, authors = %+v; want the key passed on", rec.Code, sends.authors)
	}
}

func TestSend_ASendStillInProgressIsAConflict(t *testing.T) {
	_, sends, h := sendFixture()
	sends.err = store.ErrSendInProgress

	rec := postSend(t, h, goodSend)

	if rec.Code != http.StatusConflict || errorCode(t, rec) != "in_progress" || rec.Header().Get("Retry-After") == "" {
		t.Errorf("status = %d, headers = %v, body = %s; want 409 in_progress with Retry-After", rec.Code, rec.Header(), rec.Body)
	}
}

func TestSend_AKeyUsedForAnotherMessageIsRefused(t *testing.T) {
	_, sends, h := sendFixture()
	sends.err = store.ErrKeyReused

	rec := postSend(t, h, goodSend)

	if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "key_reused" {
		t.Errorf("status = %d, body = %s; want 422 key_reused", rec.Code, rec.Body)
	}
}

func TestSend_PassesFilesAndTheForwardedMessageOn(t *testing.T) {
	_, sends, h := sendFixture()
	body := strings.Replace(goodSend, `"text": "Hi",`, `"text": "Hi",
		"attachments": [{"uploadId": "01JFQ8Z5T3E6V9W2X4Y7A1B0CD", "filename": "a.pdf", "contentType": "application/pdf"}],
		"forward": {"folder": "inbox", "uid": 7, "parts": ["2", "3"]},`, 1)

	rec := postSend(t, h, body)

	if rec.Code != http.StatusAccepted || len(sends.messages) != 1 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	m := sends.messages[0]
	if len(m.Attachments) != 1 || m.Attachments[0].Ref != outbound.UploadRefPrefix+"01JFQ8Z5T3E6V9W2X4Y7A1B0CD" ||
		m.Attachments[0].Filename != "a.pdf" || m.Attachments[0].ContentType != "application/pdf" {
		t.Errorf("attachments = %+v", m.Attachments)
	}
	if m.Forward == nil || m.Forward.Folder != "inbox" || m.Forward.UID != 7 || strings.Join(m.Forward.Parts, ",") != "2,3" {
		t.Errorf("forward = %+v", m.Forward)
	}
}

func TestSend_AFileThatIsGoneIsSaidSo(t *testing.T) {
	_, sends, h := sendFixture()
	sends.err = outbound.ErrAttachmentGone

	rec := postSend(t, h, goodSend)

	if rec.Code != http.StatusGone || errorCode(t, rec) != "attachment_gone" {
		t.Errorf("status = %d, body = %s; want 410 attachment_gone", rec.Code, rec.Body)
	}
}

func TestSend_NamesWhatIsWrongWithAMessageOnce(t *testing.T) {
	_, sends, h := sendFixture()
	sends.err = fmt.Errorf("%w: recipient 2: not an address", outbound.ErrInvalidMessage)

	rec := postSend(t, h, goodSend)

	if !strings.Contains(rec.Body.String(), `"message":"recipient 2: not an address"`) {
		t.Errorf("body = %s, want the detail without the code's own meaning", rec.Body)
	}
}
