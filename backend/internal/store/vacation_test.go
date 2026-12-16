package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestVacation_RoundTripsAndStartsOff(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	empty, err := s.GetVacation(ctx, "u1")
	if err != nil || empty.Enabled || !empty.UpdatedAt.IsZero() {
		t.Fatalf("GetVacation of a new user = %+v, %v; want off", empty, err)
	}
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	saved, err := s.PutVacation(ctx, "u1", Vacation{Enabled: true, Subject: "Away", Text: "Back on the 3rd.", Start: start})
	if err != nil {
		t.Fatalf("PutVacation: %v", err)
	}

	got, err := s.GetVacation(ctx, "u1")

	if err != nil || !got.Enabled || got.Subject != "Away" || got.Text != "Back on the 3rd." || !got.Start.Equal(start) || !got.End.IsZero() {
		t.Errorf("GetVacation = %+v, %v", got, err)
	}
	if !got.UpdatedAt.Equal(saved.UpdatedAt) || saved.UpdatedAt.IsZero() {
		t.Errorf("updatedAt = %v, saved %v", got.UpdatedAt, saved.UpdatedAt)
	}
	if _, err := s.GetVacation(ctx, "bad#id"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("bad user: err = %v", err)
	}
}

func TestVacation_IsOnOnlyWithinItsDates(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cases := []struct {
		name string
		v    Vacation
		want bool
	}{
		{"off", Vacation{Enabled: false}, false},
		{"on, no dates", Vacation{Enabled: true}, true},
		{"not started", Vacation{Enabled: true, Start: now.Add(day)}, false},
		{"started", Vacation{Enabled: true, Start: now.Add(-day)}, true},
		{"ended", Vacation{Enabled: true, End: now.Add(-time.Second)}, false},
		{"before the end", Vacation{Enabled: true, Start: now.Add(-day), End: now.Add(day)}, true},
	}
	for _, c := range cases {
		if got := c.v.ActiveAt(now); got != c.want {
			t.Errorf("%s: ActiveAt = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestClaimAutoReply_OncePerSenderPerWindow(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	window := 4 * 24 * time.Hour

	first, err := s.ClaimAutoReply(ctx, "u1", "Alice@Example.org", window)
	if err != nil || !first {
		t.Fatalf("first claim = %v, %v; want true", first, err)
	}
	again, err := s.ClaimAutoReply(ctx, "u1", "alice@example.org", window)
	if err != nil || again {
		t.Errorf("second claim = %v, %v; want false (same sender, any case)", again, err)
	}
	other, err := s.ClaimAutoReply(ctx, "u2", "alice@example.org", window)
	if err != nil || !other {
		t.Errorf("another user's claim = %v, %v; want true", other, err)
	}

	later := s.now().Add(window + time.Minute)
	s.now = func() time.Time { return later }
	expired, err := s.ClaimAutoReply(ctx, "u1", "alice@example.org", window)
	if err != nil || !expired {
		t.Errorf("claim after the window = %v, %v; want true even before TTL removes the old one", expired, err)
	}
}

func TestReleaseAutoReply_LetsTheSenderBeAnsweredAgain(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if ok, err := s.ClaimAutoReply(ctx, "u1", "alice@example.org", time.Hour); err != nil || !ok {
		t.Fatalf("claim = %v, %v", ok, err)
	}

	if err := s.ReleaseAutoReply(ctx, "u1", "ALICE@example.org"); err != nil {
		t.Fatalf("ReleaseAutoReply: %v", err)
	}

	if ok, err := s.ClaimAutoReply(ctx, "u1", "alice@example.org", time.Hour); err != nil || !ok {
		t.Errorf("claim after release = %v, %v; want true", ok, err)
	}
}

func TestCountAutoReply_StopsAtTheDailyLimit(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	for i := range 2 {
		if ok, err := s.CountAutoReply(ctx, "u1", 2); err != nil || !ok {
			t.Fatalf("reply %d: %v, %v; want counted", i+1, ok, err)
		}
	}
	if ok, err := s.CountAutoReply(ctx, "u1", 2); err != nil || ok {
		t.Errorf("third reply: %v, %v; want refused", ok, err)
	}
	if ok, err := s.CountAutoReply(ctx, "u2", 2); err != nil || !ok {
		t.Errorf("another user: %v, %v; want counted", ok, err)
	}
	tomorrow := s.now().Add(24 * time.Hour)
	s.now = func() time.Time { return tomorrow }
	if ok, err := s.CountAutoReply(ctx, "u1", 2); err != nil || !ok {
		t.Errorf("next day: %v, %v; want counted", ok, err)
	}
	if _, err := s.CountAutoReply(ctx, "bad#id", 2); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("bad user: err = %v", err)
	}
}
