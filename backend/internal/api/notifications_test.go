package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeNotifications struct {
	settings map[string]store.NotificationSettings
	devices  map[string][]store.PushDevice
	err      error
	// signedInAt is the session of the last device added.
	signedInAt time.Time
}

func (f *fakeNotifications) PushDevices(_ context.Context, userID string) ([]store.PushDevice, error) {
	return f.devices[userID], f.err
}

func (f *fakeNotifications) AddPushDevice(_ context.Context, userID string, signedInAt time.Time, d store.PushDevice) (store.PushDevice, error) {
	f.signedInAt = signedInAt
	if f.err != nil {
		return store.PushDevice{}, f.err
	}
	d.ID, d.AddedAt = "d1", time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	f.devices[userID] = append(f.devices[userID], d)
	return d, nil
}

func (f *fakeNotifications) RemovePushDevice(_ context.Context, userID, id string) error {
	f.devices[userID] = slices.DeleteFunc(f.devices[userID], func(d store.PushDevice) bool { return d.ID == id })
	return f.err
}

func (f *fakeNotifications) GetNotificationSettings(_ context.Context, userID string) (store.NotificationSettings, error) {
	return f.settings[userID], nil
}

func (f *fakeNotifications) PutNotificationSettings(_ context.Context, userID string, s store.NotificationSettings) error {
	if f.err == nil {
		f.settings[userID] = s
	}
	return f.err
}

func notificationsHandler() (*fakeNotifications, http.Handler) {
	f := newFixture()
	kept := &fakeNotifications{settings: map[string]store.NotificationSettings{}, devices: map[string][]store.PushDevice{}}
	return kept, Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Changes: &fakeChanges{}, Notifications: kept, PushPublicKey: "public",
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
}

const (
	notificationsPath = "/api/settings/notifications"
	// A key and secret of the size browsers make (the example of RFC 8291).
	goodKeys = `"p256dh":"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4","auth":"BTBZMqHH6r4Tts7J_aSIgg"`
)

func deviceBody(endpoint, name string) string {
	return fmt.Sprintf(`{"endpoint":%q,%s,"name":%q}`, endpoint, goodKeys, name)
}

func TestNotifications_StartEmpty(t *testing.T) {
	_, h := notificationsHandler()

	rec := change(t, h, http.MethodGet, notificationsPath, "")

	const want = `{"hideSubject":false,"onlyFrom":[],"quiet":null,"publicKey":"public","devices":[]}`
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("GET = %d %s, want %s", rec.Code, rec.Body, want)
	}
}

func TestNotifications_ADeviceIsAddedAndRemoved(t *testing.T) {
	kept, h := notificationsHandler()

	added := change(t, h, http.MethodPost, notificationsPath+"/devices", deviceBody("https://fcm.googleapis.com/fcm/send/secret", "  Chrome  on Mac "))
	listed := change(t, h, http.MethodGet, notificationsPath, "")

	if added.Code != http.StatusCreated || kept.devices["u-alice"][0].Name != "Chrome on Mac" {
		t.Fatalf("POST = %d %s, kept %+v", added.Code, added.Body, kept.devices)
	}
	for _, answer := range []string{added.Body.String(), listed.Body.String()} {
		if strings.Contains(answer, "secret") || strings.Contains(answer, "BTBZ") || !strings.Contains(answer, `"id":"d1","name":"Chrome on Mac"`) {
			t.Errorf("answer = %s, want the device without its endpoint and keys", answer)
		}
	}
	if rec := change(t, h, http.MethodDelete, notificationsPath+"/devices/d1", ""); rec.Code != http.StatusNoContent || len(kept.devices["u-alice"]) != 0 {
		t.Errorf("DELETE = %d, left %+v", rec.Code, kept.devices)
	}
}

func TestAddDevice_Refuses(t *testing.T) {
	const service = "https://web.push.apple.com/x"
	for name, tc := range map[string]struct{ body, code string }{
		"another host":   {deviceBody("https://169.254.169.254/x", "a"), "push_not_supported"},
		"bad keys":       {`{"endpoint":"` + service + `","p256dh":"AA","auth":"AA","name":"a"}`, "push_not_supported"},
		"no name":        {deviceBody(service, " "), "bad_request"},
		"a long name":    {deviceBody(service, strings.Repeat("x", 61)), "bad_request"},
		"a hidden char":  {deviceBody(service, "a\u202eb"), "bad_request"},
		"unknown fields": {`{"userId":"u-bob"}`, "bad_request"},
	} {
		kept, h := notificationsHandler()
		rec := change(t, h, http.MethodPost, notificationsPath+"/devices", tc.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"`+tc.code+`"`) || len(kept.devices) != 0 {
			t.Errorf("%s: %d %s, want %s", name, rec.Code, rec.Body, tc.code)
		}
	}
}

func TestSetNotifications_SavesItTidied(t *testing.T) {
	kept, h := notificationsHandler()

	rec := change(t, h, http.MethodPut, notificationsPath,
		`{"hideSubject":true,"onlyFrom":[" Boss@Example.com ","@example.net","boss@example.com"],"quiet":{"from":"22:00","to":"7:05","zone":"Asia/Bangkok"}}`)

	got := kept.settings["u-alice"]
	if rec.Code != http.StatusOK || !got.HideSubject || !slices.Equal(got.OnlyFrom, []string{"boss@example.com", "@example.net"}) ||
		got.Quiet != (store.QuietHours{From: "22:00", To: "07:05", Zone: "Asia/Bangkok"}) {
		t.Errorf("PUT = %d %s, kept %+v", rec.Code, rec.Body, got)
	}
	if rec := change(t, h, http.MethodPut, notificationsPath, `{"hideSubject":false,"onlyFrom":[],"quiet":null}`); rec.Code != http.StatusOK || kept.settings["u-alice"].HideSubject {
		t.Errorf("clearing it = %d, kept %+v", rec.Code, kept.settings["u-alice"])
	}
}

func TestSetNotifications_Refuses(t *testing.T) {
	many := make([]string, 0, maxOnlyFrom+1)
	for i := range maxOnlyFrom + 1 {
		many = append(many, fmt.Sprintf(`"a%d@example.com"`, i))
	}
	quiet := func(from, to, zone string) string {
		return fmt.Sprintf(`{"quiet":{"from":%q,"to":%q,"zone":%q}}`, from, to, zone)
	}
	for name, body := range map[string]string{
		"no address":       `{"onlyFrom":["boss"]}`,
		"no full domain":   `{"onlyFrom":["@example"]}`,
		"a name with it":   `{"onlyFrom":["Boss <boss@example.com>"]}`,
		"a hidden char":    `{"onlyFrom":["bo\u200bss@example.com"]}`,
		"too many":         `{"onlyFrom":[` + strings.Join(many, ",") + `]}`,
		"a time like 25":   quiet("25:00", "07:00", "UTC"),
		"the same times":   quiet("07:00", "07:00", "UTC"),
		"no zone":          quiet("22:00", "07:00", ""),
		"the server's own": quiet("22:00", "07:00", "Local"),
		"an unknown zone":  quiet("22:00", "07:00", "../etc/passwd"),
	} {
		kept, h := notificationsHandler()
		if rec := change(t, h, http.MethodPut, notificationsPath, body); rec.Code != http.StatusBadRequest || len(kept.settings) != 0 {
			t.Errorf("%s: %d, kept %+v", name, rec.Code, kept.settings)
		}
	}
}

func TestNotifications_StoreFailures(t *testing.T) {
	for _, tc := range []struct {
		method, path, body string
		err                error
		want               int
	}{
		{http.MethodGet, "", "", errors.New("down"), http.StatusServiceUnavailable},
		{http.MethodPut, "", `{}`, errors.New("down"), http.StatusServiceUnavailable},
		{http.MethodPost, "/devices", deviceBody("https://web.push.apple.com/x", "a"), errors.New("down"), http.StatusServiceUnavailable},
		{http.MethodPost, "/devices", deviceBody("https://web.push.apple.com/x", "a"), store.ErrTooManyDevices, http.StatusConflict},
		{http.MethodPost, "/devices", deviceBody("https://web.push.apple.com/x", "a"), store.ErrSessionReset, http.StatusUnauthorized},
		{http.MethodDelete, "/devices/d1", "", errors.New("down"), http.StatusServiceUnavailable},
	} {
		kept, h := notificationsHandler()
		kept.err = tc.err
		if rec := change(t, h, tc.method, notificationsPath+tc.path, tc.body); rec.Code != tc.want {
			t.Errorf("%s %s with %v = %d, want %d", tc.method, tc.path, tc.err, rec.Code, tc.want)
		}
	}
}

// The store compares it with the user's last reset.
func TestNotifications_ADeviceIsAddedByASessionOfKnownAge(t *testing.T) {
	for claim, want := range map[string]int64{"1766200000": 1766200000, "1.7662E9": 1766200000, "": 0, "soon": 0} {
		kept, h := notificationsHandler()
		claims := accessClaims(userSub)
		claims["auth_time"] = claim
		req := httptest.NewRequest(http.MethodPost, notificationsPath+"/devices", strings.NewReader(deviceBody("https://web.push.apple.com/x", "a")))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req.WithContext(WithClaims(req.Context(), claims)))

		if rec.Code != http.StatusCreated || kept.signedInAt.Unix() != want {
			t.Errorf("auth_time %q: %d, signed in at %d, want %d", claim, rec.Code, kept.signedInAt.Unix(), want)
		}
	}
}
