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

func TestRefundForward_GivesBackOnlyWhatWasCounted(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if err := s.RefundForward(ctx, "u1"); err != nil {
		t.Fatalf("a refund of nothing: %v", err)
	}
	if ok, _ := s.CountForward(ctx, "u1", 1); !ok {
		t.Fatal("the first copy was not counted")
	}

	for range 2 {
		if err := s.RefundForward(ctx, "u1"); err != nil {
			t.Fatalf("RefundForward: %v", err)
		}
	}

	if ok, _ := s.CountForward(ctx, "u1", 1); !ok {
		t.Error("the copy given back is still counted")
	}
	if ok, _ := s.CountForward(ctx, "u1", 1); ok {
		t.Error("giving back twice made room for a copy over the limit")
	}
	if err := s.RefundForward(ctx, ""); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("a refund for no user = %v", err)
	}
}

// TestStopForwardingTo_SeveralBouncesAtOnceAreOneStop: the notice is named by
// the stop, so every caller must get the same one or none.
func TestStopForwardingTo_SeveralBouncesAtOnceAreOneStop(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	sentAt := confirmForwarding(t, s, "u1", "me@example.org").UpdatedAt.Add(time.Minute)
	var tick atomic.Int64
	s.now = func() time.Time { return sentAt.Add(time.Duration(tick.Add(1)) * time.Second) }

	const bounces = 8
	stops := make([]Forwarding, bounces)
	var wg sync.WaitGroup
	for i := range bounces {
		wg.Go(func() {
			got, ok, err := s.StopForwardingTo(ctx, "u1", "me@example.org", sentAt, ForwardingRefused)
			if err != nil {
				t.Errorf("StopForwardingTo: %v", err)
			}
			if ok {
				stops[i] = got
			}
		})
	}
	wg.Wait()

	saved, err := s.GetForwarding(ctx, "u1")
	if err != nil || saved.Stopped != ForwardingRefused {
		t.Fatalf("after the bounces = %+v, %v", saved, err)
	}
	for _, got := range stops {
		if got != (Forwarding{}) && got != saved {
			t.Errorf("a caller got the stop %+v, the table has %+v", got, saved)
		}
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

func confirmForwarding(t *testing.T, s *Store, userID, address string) Forwarding {
	t.Helper()
	ctx := context.Background()
	if _, err := s.StartForwarding(ctx, userID, address, "123456"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.VerifyForwarding(ctx, userID, "123456"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	f, err := s.GetForwarding(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestStopForwardingTo_TurnsOffAnAddressThatRefusesMailAndSaysWhy(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	on := confirmForwarding(t, s, "u1", "me@example.org")
	sentAt := on.UpdatedAt.Add(time.Minute)
	s.now = func() time.Time { return sentAt.Add(time.Minute) }

	stopped, ok, err := s.StopForwardingTo(ctx, "u1", "Me@Example.org", sentAt, ForwardingRefused)

	if err != nil || !ok {
		t.Fatalf("StopForwardingTo = %v, %v; want it turned off", ok, err)
	}
	got, err := s.GetForwarding(ctx, "u1")
	if err != nil || got != stopped || got.Verified || got.Pending || got.Address != "me@example.org" || got.Stopped != ForwardingRefused {
		t.Errorf("after the stop = %+v, %v; want the address kept, off, with the reason", got, err)
	}

	// A second bounce, or the same event again, finds the same stop.
	s.now = func() time.Time { return sentAt.Add(time.Hour) }
	again, ok, err := s.StopForwardingTo(ctx, "u1", "me@example.org", sentAt, ForwardingComplained)
	if err != nil || !ok || again != stopped {
		t.Errorf("a second stop = %+v, %v, %v; want the first one's", again, ok, err)
	}

	if _, err := s.StartForwarding(ctx, "u1", "me@example.org", "222222"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetForwarding(ctx, "u1"); got.Stopped != "" || !got.Pending {
		t.Errorf("after a new code = %+v; want the stop forgotten", got)
	}
}

func TestStopForwardingTo_LeavesWhatTheBounceIsNotAbout(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	on := confirmForwarding(t, s, "u1", "me@example.org")
	after := on.UpdatedAt.Add(time.Minute)

	for name, stop := range map[string]func() (Forwarding, bool, error){
		"another address": func() (Forwarding, bool, error) {
			return s.StopForwardingTo(ctx, "u1", "old@example.org", after, ForwardingRefused)
		},
		"a copy from before the address was confirmed again": func() (Forwarding, bool, error) {
			return s.StopForwardingTo(ctx, "u1", "me@example.org", on.UpdatedAt.Add(-time.Minute), ForwardingRefused)
		},
		"a user who never forwarded": func() (Forwarding, bool, error) {
			return s.StopForwardingTo(ctx, "u2", "me@example.org", after, ForwardingRefused)
		},
	} {
		if _, ok, err := stop(); err != nil || ok {
			t.Errorf("%s: stopped %v, %v; want nothing changed", name, ok, err)
		}
	}
	if got, _ := s.GetForwarding(ctx, "u1"); !got.Verified {
		t.Errorf("forwarding = %+v; want it still on", got)
	}
	if got, _ := s.GetForwarding(ctx, "u2"); got != (Forwarding{}) {
		t.Errorf("a user without forwarding got %+v", got)
	}
	for _, bad := range []struct {
		user string
		why  ForwardingStop
	}{{"bad#id", ForwardingRefused}, {"u1", ""}} {
		if _, _, err := s.StopForwardingTo(ctx, bad.user, "me@example.org", after, bad.why); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("StopForwardingTo(%+v) = %v, want ErrInvalidKey", bad, err)
		}
	}
}
