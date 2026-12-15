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

	claim, err := s.ClaimSend(context.Background(), "u-1", "key-1", "out-1", "fp-1")

	if err != nil || claim.ID != "out-1" || claim.Done {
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
	first, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1")
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := s.FinishSend(ctx, "u-1", "key-1", first.Token, "<out-1@company-a.com>"); err != nil {
		t.Fatalf("FinishSend: %v", err)
	}

	claim, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-1")

	if err != nil || claim.ID != "out-1" || claim.MessageID != "<out-1@company-a.com>" || !claim.Done {
		t.Errorf("ClaimSend = %+v, %v; want the finished send of out-1", claim, err)
	}
}

func TestClaimSend_RefusesASendStillInProgress(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1"); err != nil {
		t.Fatalf("first claim: %v", err)
	}

	_, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-1")

	if !errors.Is(err, ErrSendInProgress) {
		t.Errorf("ClaimSend = %v, want ErrSendInProgress", err)
	}
}

func TestClaimSend_TakesOverAStaleClaimWithItsID(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return start }
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1"); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	// The function that claimed it stopped without finishing: a retry may
	// send again, as the same message, which the sender sends only once.
	s.now = func() time.Time { return start.Add(sendClaimTimeout + time.Second) }

	claim, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-1")

	if err != nil || claim.ID != "out-1" || claim.Done {
		t.Errorf("ClaimSend = %+v, %v; want out-1 again", claim, err)
	}
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-3", "fp-1"); !errors.Is(err, ErrSendInProgress) {
		t.Errorf("third claim = %v, want ErrSendInProgress", err)
	}
}

func TestReleaseSend_LetsARetryUseTheSameIDAtOnce(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	first, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1")
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := s.ReleaseSend(ctx, "u-1", "key-1", first.Token); err != nil {
		t.Fatalf("ReleaseSend: %v", err)
	}

	claim, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-1")

	if err != nil || claim.ID != "out-1" || claim.Done {
		t.Errorf("ClaimSend = %+v, %v; want out-1 again", claim, err)
	}
}

func TestReleaseSend_LeavesAFinishedSendAlone(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	first, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := s.FinishSend(ctx, "u-1", "key-1", first.Token, "<out-1@company-a.com>"); err != nil {
		t.Fatalf("FinishSend: %v", err)
	}

	if err := s.ReleaseSend(ctx, "u-1", "key-1", first.Token); err != nil {
		t.Fatalf("ReleaseSend: %v", err)
	}

	if claim, _ := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-1"); !claim.Done {
		t.Errorf("claim = %+v, want the finished send", claim)
	}
}

func TestClaimSend_KeysAreTheUsersOwn(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}

	claim, err := s.ClaimSend(ctx, "u-2", "key-1", "out-2", "fp-1")

	if err != nil || claim.ID != "out-2" || claim.Done {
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
			_, errs[i] = s.ClaimSend(ctx, "u-1", "key-1", "out-"+strconv.Itoa(i), "fp-1")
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
		if _, err := s.ClaimSend(ctx, tc.user, tc.key, tc.id, "fp-1"); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ClaimSend(%q, %q, %q) = %v, want ErrInvalidKey", tc.user, tc.key, tc.id, err)
		}
	}
	if err := s.FinishSend(ctx, "u-1", "a#b", 0, "<m@x>"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("FinishSend = %v, want ErrInvalidKey", err)
	}
	if err := s.ReleaseSend(ctx, "", "key-1", 0); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("ReleaseSend = %v, want ErrInvalidKey", err)
	}
}

func TestClaimSend_RefusesAKeyUsedForAnotherMessage(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return start }
	first, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1")
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}

	// In progress, given up, or done: another message never takes the key.
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-2"); !errors.Is(err, ErrKeyReused) {
		t.Errorf("while in progress = %v, want ErrKeyReused", err)
	}
	if err := s.ReleaseSend(ctx, "u-1", "key-1", first.Token); err != nil {
		t.Fatalf("ReleaseSend: %v", err)
	}
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-2"); !errors.Is(err, ErrKeyReused) {
		t.Errorf("after a release = %v, want ErrKeyReused", err)
	}
	again, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-1")
	if err != nil {
		t.Fatalf("retry of the same message: %v", err)
	}
	if err := s.FinishSend(ctx, "u-1", "key-1", again.Token, "<out-1@company-a.com>"); err != nil {
		t.Fatalf("FinishSend: %v", err)
	}
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-3", "fp-2"); !errors.Is(err, ErrKeyReused) {
		t.Errorf("when done = %v, want ErrKeyReused", err)
	}
}

func TestSendKeys_OnlyTheHolderFinishesOrReleasesItsClaim(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return start }
	slow, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1")
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	s.now = func() time.Time { return start.Add(sendClaimTimeout + time.Second) }
	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-1"); err != nil {
		t.Fatalf("takeover: %v", err)
	}

	// The slow first try ends after the takeover: it must not touch the new claim.
	_ = s.ReleaseSend(ctx, "u-1", "key-1", slow.Token)
	if err := s.FinishSend(ctx, "u-1", "key-1", slow.Token, "<out-1@company-a.com>"); err == nil {
		t.Error("FinishSend by the old holder succeeded, want an error")
	}

	if _, err := s.ClaimSend(ctx, "u-1", "key-1", "out-3", "fp-1"); !errors.Is(err, ErrSendInProgress) {
		t.Errorf("claim after the old holder's release = %v, want ErrSendInProgress", err)
	}
}

func TestClaimSend_AnExpiredKeyIsNew(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return start }
	first, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1")
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := s.FinishSend(ctx, "u-1", "key-1", first.Token, "<out-1@company-a.com>"); err != nil {
		t.Fatalf("FinishSend: %v", err)
	}
	// DynamoDB deletes expired items late; the key is over all the same.
	s.now = func() time.Time { return start.Add(sendKeyTTL + time.Second) }

	claim, err := s.ClaimSend(ctx, "u-1", "key-1", "out-2", "fp-2")

	if err != nil || claim.ID != "out-2" || claim.Done {
		t.Errorf("ClaimSend = %+v, %v; want a new claim of out-2", claim, err)
	}
}

func TestClaimSend_OneTakeoverOfManyWins(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	first, err := s.ClaimSend(ctx, "u-1", "key-1", "out-1", "fp-1")
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := s.ReleaseSend(ctx, "u-1", "key-1", first.Token); err != nil {
		t.Fatalf("ReleaseSend: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.ClaimSend(ctx, "u-1", "key-1", "out-"+strconv.Itoa(i+2), "fp-1")
		}()
	}
	wg.Wait()

	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d takeovers won, want 1: %v", won, errs)
	}
}
