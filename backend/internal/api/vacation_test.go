package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeVacations struct {
	byUser map[string]store.Vacation
	err    error
}

func (f *fakeVacations) GetVacation(_ context.Context, userID string) (store.Vacation, error) {
	return f.byUser[userID], f.err
}

func (f *fakeVacations) PutVacation(_ context.Context, userID string, v store.Vacation) (store.Vacation, error) {
	if f.err != nil {
		return store.Vacation{}, f.err
	}
	v.UpdatedAt = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	f.byUser[userID] = v
	return v, nil
}

func vacationHandlers() (*fakeVacations, http.Handler, http.Handler) {
	f := newFixture()
	vacations := &fakeVacations{byUser: map[string]store.Vacation{}}
	log := slog.New(slog.NewJSONHandler(f.logs, nil))
	principals := NewPrincipalCache(f.dir, time.Minute)
	webmail := Server{
		Principals: principals, Mailbox: f.mailbox, Blobs: f.blobs, Vacations: vacations,
		ClientID: testClientID, Issuer: testIssuer, Log: log,
	}.Handler()
	mailbox := Server{
		Principals: principals, Changes: &fakeChanges{}, VacationEdits: vacations,
		ClientID: testClientID, Issuer: testIssuer, Log: log,
	}.Handler()
	return vacations, webmail, mailbox
}

func TestVacation_SavesAndReadsTheUsersAutomaticReply(t *testing.T) {
	vacations, webmail, mailbox := vacationHandlers()

	before := getPart(t, webmail, "/api/settings/vacation", "sub-alice")
	saved := change(t, mailbox, http.MethodPut, "/api/settings/vacation",
		`{"enabled": true, "subject": "  Away  ", "text": "Back on the 3rd.\r\nThanks.  \n\n", "start": "2026-12-20T00:00:00Z", "end": "2027-01-03T00:00:00Z"}`)
	after := getPart(t, webmail, "/api/settings/vacation", "sub-alice")

	if before.Code != http.StatusOK || saved.Code != http.StatusOK || after.Code != http.StatusOK {
		t.Fatalf("statuses %d, %d, %d: %s", before.Code, saved.Code, after.Code, saved.Body)
	}
	if data, _ := decode(t, before)["data"].(map[string]any); data["enabled"] != false || data["updatedAt"] != nil {
		t.Errorf("before = %v", data)
	}
	got := vacations.byUser["u-alice"]
	if !got.Enabled || got.Subject != "Away" || got.Text != "Back on the 3rd.\nThanks." ||
		!got.Start.Equal(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)) || got.End.IsZero() {
		t.Errorf("saved %+v", got)
	}
	data, _ := decode(t, after)["data"].(map[string]any)
	if data["subject"] != "Away" || data["start"] != "2026-12-20T00:00:00Z" || data["updatedAt"] == nil {
		t.Errorf("after = %v", data)
	}
}

func TestVacation_RefusesWhatItCannotSend(t *testing.T) {
	vacations, _, mailbox := vacationHandlers()
	for _, body := range []string{
		`{"enabled": true, "text": "   "}`,
		`{"enabled": true, "text": "x", "subject": "two\nlines"}`,
		`{"enabled": true, "text": "x", "subject": "` + strings.Repeat("s", 201) + `"}`,
		`{"enabled": true, "text": "` + strings.Repeat("t", 4001) + `"}`,
		`{"enabled": true, "text": "hidden\u202Etext"}`,
		`{"enabled": true, "text": "x", "start": "2027-01-03T00:00:00Z", "end": "2026-12-20T00:00:00Z"}`,
		`{"enabled": true, "text": "x", "start": "soon"}`,
	} {
		if rec := change(t, mailbox, http.MethodPut, "/api/settings/vacation", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, rec.Code)
		}
	}
	if len(vacations.byUser) != 0 {
		t.Errorf("saved %+v", vacations.byUser)
	}
	// Off, it may keep an empty text.
	if rec := change(t, mailbox, http.MethodPut, "/api/settings/vacation", `{"enabled": false, "text": ""}`); rec.Code != http.StatusOK {
		t.Errorf("turning off: status %d", rec.Code)
	}
}

func TestVacation_SaysWhenItFails(t *testing.T) {
	vacations, webmail, mailbox := vacationHandlers()
	vacations.err = errors.New("table down")

	if rec := getPart(t, webmail, "/api/settings/vacation", "sub-alice"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("read: status %d", rec.Code)
	}
	if rec := change(t, mailbox, http.MethodPut, "/api/settings/vacation", `{"enabled": false, "text": ""}`); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("write: status %d", rec.Code)
	}
}
