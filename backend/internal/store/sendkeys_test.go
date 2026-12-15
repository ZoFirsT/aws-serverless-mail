package store

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestClaimSend_AFirstClaimTakesTheNewID(t *testing.T) {
	s, client := newTestStore(t)
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return start }

	claim, err := s.ClaimSend(context.Background(), "u-1", "key-1", "out-1")

	if err != nil || claim != (SendClaim{ID: "out-1"}) {
		t.Fatalf("ClaimSend = %+v, %v; want a new claim of out-1", claim, err)
	}
	item := getItem(t, client, s.table, "SNDK#u-1", "key-1")
	if got := number(t, item, "expiresAt"); got != strconv.FormatInt(start.Add(sendKeyTTL).Unix(), 10) {
		t.Errorf("expiresAt = %s, want a day on", got)
	}
}

func TestClaimSend_AFinishedSendAnswersWithItsReceipt(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1"); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := s.FinishSend(ctx, "u-1", "key-1", "<out-1@company-a.com>"); err != nil {
		t.Fatalf("FinishSend: %v", err)
	}

	claim, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2")

	want := SendClaim{ID: "out-1", MessageID: "<out-1@company-a.com>", Done: true}
	if err != nil || claim != want {
		t.Errorf("ClaimSend = %+v, %v; want %+v", claim, err, want)
	}
}

func TestClaimSend_RefusesASendStillInProgress(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1"); err != nil {
		t.Fatalf("first claim: %v", err)
	}

	_, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2")

	if !errors.Is(err, ErrSendInProgress) {
		t.Errorf("ClaimSend = %v, want ErrSendInProgress", err)
	}
}

func TestClaimSend_TakesOverAStaleClaimWithItsID(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return start }
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1"); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	// The function that claimed it stopped without finishing: a retry may
	// send again, as the same message, which the sender sends only once.
	s.now = func() time.Time { return start.Add(sendClaimTimeout + time.Second) }

	claim, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2")

	if err != nil || claim != (SendClaim{ID: "out-1"}) {
		t.Errorf("ClaimSend = %+v, %v; want out-1 again", claim, err)
	}
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-3"); !errors.Is(err, ErrSendInProgress) {
		t.Errorf("third claim = %v, want ErrSendInProgress", err)
	}
}

func TestReleaseSend_LetsARetryUseTheSameIDAtOnce(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1"); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := s.ReleaseSend(ctx, "u-1", "key-1"); err != nil {
		t.Fatalf("ReleaseSend: %v", err)
	}

	claim, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2")

	if err != nil || claim != (SendClaim{ID: "out-1"}) {
		t.Errorf("ClaimSend = %+v, %v; want out-1 again", claim, err)
	}
}

func TestReleaseSend_LeavesAFinishedSendAlone(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := s.FinishSend(ctx, "u-1", "key-1", "<out-1@company-a.com>"); err != nil {
		t.Fatalf("FinishSend: %v", err)
	}

	if err := s.ReleaseSend(ctx, "u-1", "key-1"); err != nil {
		t.Fatalf("ReleaseSend: %v", err)
	}

	if claim, _ := s.ClaimSend(ctx, "u-1", "key-1", "out-2"); !claim.Done {
		t.Errorf("claim = %+v, want the finished send", claim)
	}
}

func TestClaimSend_KeysAreTheUsersOwn(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}

	claim, err := s.ClaimSend(ctx, "u-2", "key-1", "out-2")

	if err != nil || claim != (SendClaim{ID: "out-2"}) {
		t.Errorf("ClaimSend for another user = %+v, %v; want its own claim", claim, err)
	}
}

func TestClaimSend_OneOfManyAtOnceWins(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.ClaimSend(ctx, "u-1", "key-1", "out-"+strconv.Itoa(i))
		}()
	}
	wg.Wait()

	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, ErrSendInProgress):
			t.Errorf("claim: %v", err)
		}
	}
	if won != 1 {
		t.Errorf("%d claims won, want 1", won)
	}
}

func TestSendKeys_RefuseBadKeys(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	for _, tc := range []struct{ user, key, id string }{
		{"", "key-1", "out-1"}, {"u-1", "", "out-1"}, {"u-1", "a#b", "out-1"}, {"u#1", "key-1", "out-1"}, {"u-1", "key-1", ""},
	} {
		if _, err := s.ClaimSend(ctx, tc.user, tc.key, tc.id); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ClaimSend(%q, %q, %q) = %v, want ErrInvalidKey", tc.user, tc.key, tc.id, err)
		}
	}
	if err := s.FinishSend(ctx, "u-1", "a#b", "<m@x>"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("FinishSend = %v, want ErrInvalidKey", err)
	}
	if err := s.ReleaseSend(ctx, "", "key-1"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("ReleaseSend = %v, want ErrInvalidKey", err)
	}
}
