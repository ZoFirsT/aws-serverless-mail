package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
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
	for _, bad := range []string{"", "Name <me@example.org>", "a@b.com, c@d.com", "not an address", "me@example.org\r\nBcc: x@y"} {
		if _, err := s.StartForwarding(ctx, "u1", bad, "123456"); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("address %q: %v", bad, err)
		}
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

func TestVerifyForwarding_GuessesAtOnceStillCountEach(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.StartForwarding(ctx, "u1", "me@example.org", "123456"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = s.VerifyForwarding(ctx, "u1", fmt.Sprintf("%06d", i))
		}()
	}
	wg.Wait()

	if ok, _ := s.VerifyForwarding(ctx, "u1", "123456"); ok {
		t.Errorf("the right code verified after 20 wrong guesses at once")
	}
}

func TestVerifyForwarding_TheRightCodeAtOnceVerifiesOnce(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.StartForwarding(ctx, "u1", "me@example.org", "123456"); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := s.VerifyForwarding(ctx, "u1", "123456"); ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()

	if wins.Load() != 1 {
		t.Errorf("verified %d times, want once", wins.Load())
	}
}

func TestCountForwardingStart_BoundsTheCodesSent(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if ok, _ := s.CountForwardingStart(ctx, "u1", 1); !ok {
		t.Fatal("the first start was refused")
	}
	if ok, _ := s.CountForwardingStart(ctx, "u1", 1); ok {
		t.Error("a start over the limit was counted")
	}
}

func TestClaimForward_OncePerMessageAndBackAfterARelease(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()

	if ok, err := s.ClaimForward(ctx, "u1", "m1@example.org", time.Hour); err != nil || !ok {
		t.Fatalf("first claim = %v, %v", ok, err)
	}
	if ok, _ := s.ClaimForward(ctx, "u1", "m1@example.org", time.Hour); ok {
		t.Error("the same message claimed twice")
	}
	if ok, _ := s.ClaimAutoReply(ctx, "u1", "m1@example.org", time.Hour); !ok {
		t.Error("a forward claim blocked an automatic reply")
	}
	if err := s.ReleaseForward(ctx, "u1", "m1@example.org"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimForward(ctx, "u1", "m1@example.org", time.Hour); !ok {
		t.Error("a released claim could not be taken again")
	}
}
