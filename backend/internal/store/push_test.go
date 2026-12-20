package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

func device(n int) PushDevice {
	return PushDevice{Endpoint: fmt.Sprintf("https://push.example.com/%d", n), P256dh: "key", Auth: "auth", Name: fmt.Sprintf("Browser %d", n)}
}

func devices(t *testing.T, s *Store, userID string) []PushDevice {
	t.Helper()
	list, err := s.PushDevices(context.Background(), userID)
	if err != nil {
		t.Fatalf("PushDevices: %v", err)
	}
	return list
}

func TestPushDevices_AreKeptPerUserOldestFirst(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if none := devices(t, s, "u1"); len(none) != 0 {
		t.Fatalf("a new user has %v", none)
	}

	first, err := s.AddPushDevice(ctx, "u1", s.now(), device(1))
	if err != nil || first.ID == "" || first.AddedAt.IsZero() {
		t.Fatalf("AddPushDevice = %+v, %v", first, err)
	}
	tick(s, time.Minute)
	if _, err := s.AddPushDevice(ctx, "u1", s.now(), device(2)); err != nil {
		t.Fatal(err)
	}

	got := devices(t, s, "u1")
	if len(got) != 2 || got[0] != first || got[1].Name != "Browser 2" {
		t.Errorf("devices = %+v", got)
	}
	if other := devices(t, s, "u2"); len(other) != 0 {
		t.Errorf("another user sees %v", other)
	}
}

func TestAddPushDevice_TheSameBrowserIsOneDevice(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	for range 2 {
		if _, err := s.AddPushDevice(ctx, "u1", s.now(), device(1)); err != nil {
			t.Fatal(err)
		}
	}
	if got := devices(t, s, "u1"); len(got) != 1 {
		t.Errorf("devices = %+v, want one", got)
	}
}

func TestAddPushDevice_HasALimit(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	for n := range MaxPushDevices {
		if _, err := s.AddPushDevice(ctx, "u1", s.now(), device(n)); err != nil {
			t.Fatalf("device %d: %v", n, err)
		}
	}

	if _, err := s.AddPushDevice(ctx, "u1", s.now(), device(MaxPushDevices)); !errors.Is(err, ErrTooManyDevices) {
		t.Errorf("one more = %v, want ErrTooManyDevices", err)
	}
	if _, err := s.AddPushDevice(ctx, "u1", s.now(), device(0)); err != nil {
		t.Errorf("a known device again = %v", err)
	}
}

func TestRemovePushDevice_IsDoneOnceOrMore(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if err := s.RemovePushDevice(ctx, "u1", "none"); err != nil {
		t.Errorf("a user without devices: %v", err)
	}
	added, err := s.AddPushDevice(ctx, "u1", s.now(), device(1))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.RemovePushDevice(ctx, "u1", added.ID); err != nil {
			t.Fatalf("RemovePushDevice: %v", err)
		}
	}
	if got := devices(t, s, "u1"); len(got) != 0 {
		t.Errorf("devices = %+v, want none", got)
	}
}

// Someone else may have got into the account and turned notifications on.
func TestRecordReset_ForgetsTheDevices(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	user := linkedUser(t, s, auth.RoleUser)
	if _, err := s.AddPushDevice(ctx, user.ID, s.now(), device(1)); err != nil {
		t.Fatal(err)
	}

	if err := s.RecordReset(ctx, testActor, user.Email, AuditPasswordReset, auth.RoleUser); err != nil {
		t.Fatalf("RecordReset: %v", err)
	}

	if got := devices(t, s, user.ID); len(got) != 0 {
		t.Errorf("devices after a reset = %+v, want none", got)
	}

	// The other session's token still works for some minutes; the user's next one is new.
	before := s.now().Add(-time.Minute)
	if _, err := s.AddPushDevice(ctx, user.ID, before, device(1)); !errors.Is(err, ErrSessionReset) {
		t.Errorf("a session from before the reset adds a device: %v", err)
	}
	if _, err := s.AddPushDevice(ctx, user.ID, s.now(), device(2)); err != nil {
		t.Errorf("a session from after the reset: %v", err)
	}
}

func TestNotificationSettings_RoundTrip(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if none, err := s.GetNotificationSettings(ctx, "u1"); err != nil || none.HideSubject || len(none.OnlyFrom) != 0 || none.Quiet != (QuietHours{}) {
		t.Fatalf("a new user's settings = %+v, %v", none, err)
	}
	want := NotificationSettings{HideSubject: true, OnlyFrom: []string{"boss@example.com", "@example.net"}, Quiet: QuietHours{From: "22:00", To: "07:00", Zone: "Asia/Bangkok"}}

	if err := s.PutNotificationSettings(ctx, "u1", want); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetNotificationSettings(ctx, "u1")
	if err != nil || !got.HideSubject || len(got.OnlyFrom) != 2 || got.OnlyFrom[1] != "@example.net" || got.Quiet != want.Quiet {
		t.Errorf("settings = %+v, %v", got, err)
	}
}

func TestNotificationSettings_Wants(t *testing.T) {
	settings := NotificationSettings{OnlyFrom: []string{"boss@example.com", "@example.net"}}
	for sender, want := range map[string]bool{
		"boss@example.com": true, "Boss@Example.com": true, "anyone@example.net": true,
		"other@example.com": false, "a@sub.example.net": false, "a@notexample.net": false, "": false,
	} {
		if got := settings.Wants(sender); got != want {
			t.Errorf("Wants(%q) = %v, want %v", sender, got, want)
		}
	}
	if !(NotificationSettings{}).Wants("anyone@example.org") {
		t.Error("without a list, every sender is wanted")
	}
}

func TestQuietHours_At(t *testing.T) {
	at := func(clock string) time.Time {
		day, err := time.Parse(time.RFC3339, "2026-12-20T"+clock+":00+07:00")
		if err != nil {
			t.Fatal(err)
		}
		return day.UTC()
	}
	night := QuietHours{From: "22:00", To: "07:00", Zone: "Asia/Bangkok"}
	noon := QuietHours{From: "12:00", To: "13:30", Zone: "Asia/Bangkok"}
	for _, tc := range []struct {
		name  string
		quiet QuietHours
		clock string
		want  bool
	}{
		{"before the night", night, "21:59", false},
		{"as it begins", night, "22:00", true},
		{"after midnight", night, "03:00", true},
		{"as it ends", night, "07:00", false},
		{"in a lunch break", noon, "12:30", true},
		{"after it", noon, "13:30", false},
		{"none set", QuietHours{}, "03:00", false},
		{"a zone nobody knows", QuietHours{From: "00:00", To: "23:59", Zone: "Nowhere/City"}, "03:00", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.quiet.At(at(tc.clock)); got != tc.want {
				t.Errorf("At(%s) = %v, want %v", tc.clock, got, tc.want)
			}
		})
	}
}

func TestPush_RefusesABadUserID(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	_, listErr := s.PushDevices(ctx, "a#b")
	_, addErr := s.AddPushDevice(ctx, "", s.now(), device(1))
	_, getErr := s.GetNotificationSettings(ctx, "a#b")
	for name, err := range map[string]error{
		"PushDevices": listErr, "AddPushDevice": addErr, "RemovePushDevice": s.RemovePushDevice(ctx, "a#b", "x"),
		"GetNotificationSettings": getErr, "PutNotificationSettings": s.PutNotificationSettings(ctx, "", NotificationSettings{}),
	} {
		if !errors.Is(err, ErrInvalidKey) {
			t.Errorf("%s = %v, want ErrInvalidKey", name, err)
		}
	}
}
