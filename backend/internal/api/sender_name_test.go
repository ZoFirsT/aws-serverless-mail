package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

// senderNameHandler is the mailbox API, which saves the name in names.
func senderNameHandler() (*fakeAdmin, http.Handler) {
	f := newFixture()
	return f.admin, Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Changes: &fakeChanges{}, SenderNameEdits: f.admin,
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
}

func TestSetSenderName_SavesItTidied(t *testing.T) {
	names, h := senderNameHandler()

	rec := change(t, h, http.MethodPut, "/api/settings/sender-name", `{"name": "  อลิซ   ใจดี "}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if got := names.names["u-alice"]; got != "อลิซ ใจดี" {
		t.Errorf("saved = %q, want single spaces and none around", got)
	}
	if data, _ := decode(t, rec)["data"].(map[string]any); data["name"] != "อลิซ ใจดี" {
		t.Errorf("answer = %v, want the saved name", data)
	}
}

func TestSetSenderName_AnEmptyNameClearsIt(t *testing.T) {
	names, h := senderNameHandler()
	names.names = map[string]string{"u-alice": "Alice"}

	rec := change(t, h, http.MethodPut, "/api/settings/sender-name", `{"name": "  "}`)

	if rec.Code != http.StatusOK || names.names["u-alice"] != "" {
		t.Errorf("status = %d, name = %q; want 200 and none", rec.Code, names.names["u-alice"])
	}
}

func TestSetSenderName_RefusesWhatCannotGoInFrom(t *testing.T) {
	for name, body := range map[string]string{
		"too long":      `{"name": "` + strings.Repeat("x", 65) + `"}`,
		"control":       `{"name": "a\u0007b"}`,
		"bidi override": `{"name": "a\u202eb"}`,
		"zero width":    `{"name": "a\u200bb"}`,
		"replacement":   `{"name": "a\ufffdb"}`,
		"looks encoded": `{"name": "=?utf-8?q?a?="}`,
		"unknown field": `{"name": "a", "email": "b@example.com"}`,
	} {
		t.Run(name, func(t *testing.T) {
			names, h := senderNameHandler()

			rec := change(t, h, http.MethodPut, "/api/settings/sender-name", body)

			if rec.Code != http.StatusBadRequest || names.names != nil {
				t.Errorf("status = %d, saved %v; want 400 and nothing saved", rec.Code, names.names)
			}
		})
	}
}

func TestSetSenderName_TakesTheLongestName(t *testing.T) {
	_, h := senderNameHandler()

	rec := change(t, h, http.MethodPut, "/api/settings/sender-name", `{"name": "`+strings.Repeat("ก", 64)+`"}`)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d: %s", rec.Code, rec.Body)
	}
}

func TestSetSenderName_StoreFailuresAreUnavailable(t *testing.T) {
	names, h := senderNameHandler()
	names.nameErr = errors.New("dynamodb down")

	rec := change(t, h, http.MethodPut, "/api/settings/sender-name", `{"name": "Alice"}`)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}
