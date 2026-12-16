package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestForwarding_IsVerifiedOnlyWithTheRightCodeInTime(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	none, err := s.GetForwarding(ctx, "u1")
	if err != nil || none.Address != "" || none.Verified {
		t.Fatalf("a new user's forwarding = %+v, %v; want none", none, err)
	}
	started, err := s.StartForwarding(ctx, "u1", "Me@Example.org", "123456")
	if err != nil || started.Address != "me@example.org" || started.Verified || !started.Pending {
		t.Fatalf("StartForwarding = %+v, %v", started, err)
	}

	if ok, err := s.VerifyForwarding(ctx, "u1", "654321"); err != nil || ok {
		t.Errorf("a wrong code = %v, %v; want refused", ok, err)
	}
	if ok, err := s.VerifyForwarding(ctx, "u2", "123456"); err != nil || ok {
		t.Errorf("another user's code = %v, %v; want refused", ok, err)
	}
	if ok, err := s.VerifyForwarding(ctx, "u1", "123456"); err != nil || !ok {
		t.Fatalf("the right code = %v, %v; want verified", ok, err)
	}

	got, err := s.GetForwarding(ctx, "u1")
	if err != nil || got.Address != "me@example.org" || !got.Verified || got.Pending || got.UpdatedAt.IsZero() {
		t.Errorf("after verifying = %+v, %v", got, err)
	}
	if ok, _ := s.VerifyForwarding(ctx, "u1", "123456"); ok {
		t.Errorf("a used code verified again")
	}
}

func TestForwarding_RefusesAnExpiredCodeOrTooManyTries(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.StartForwarding(ctx, "u1", "me@example.org", "123456"); err != nil {
		t.Fatal(err)
	}
	for range maxForwardingAttempts {
		_, _ = s.VerifyForwarding(ctx, "u1", "000000")
	}
	if ok, _ := s.VerifyForwarding(ctx, "u1", "123456"); ok {
		t.Errorf("the right code after %d wrong ones verified", maxForwardingAttempts)
	}

	if _, err := s.StartForwarding(ctx, "u1", "me@example.org", "222222"); err != nil {
		t.Fatal(err)
	}
	later := s.now().Add(forwardingCodeTTL + time.Minute)
	s.now = func() time.Time { return later }
	if ok, _ := s.VerifyForwarding(ctx, "u1", "222222"); ok {
		t.Errorf("an expired code verified")
	}
}

func TestForwarding_StopsAndRefusesBadInput(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.StartForwarding(ctx, "u1", "me@example.org", "123456"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.VerifyForwarding(ctx, "u1", "123456"); err != nil || !ok {
		t.Fatal(ok, err)
	}

	if err := s.StopForwarding(ctx, "u1"); err != nil {
		t.Fatalf("StopForwarding: %v", err)
	}

	if got, err := s.GetForwarding(ctx, "u1"); err != nil || got.Address != "" || got.Verified {
		t.Errorf("after stopping = %+v, %v", got, err)
	}
	if _, err := s.StartForwarding(ctx, "bad#id", "me@example.org", "123456"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("bad user: %v", err)
	}
	if _, err := s.StartForwarding(ctx, "u1", "", "123456"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("no address: %v", err)
	}
}

func TestCountForward_HasItsOwnDailyLimit(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	if ok, _ := s.CountForward(ctx, "u1", 1); !ok {
		t.Fatal("the first forward was refused")
	}
	if ok, _ := s.CountForward(ctx, "u1", 1); ok {
		t.Error("a forward over the limit was counted")
	}
	if ok, _ := s.CountAutoReply(ctx, "u1", 1); !ok {
		t.Error("forwards used up the automatic replies")
	}
}
