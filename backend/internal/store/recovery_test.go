package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

const outside = "alice@elsewhere.org"

// recoverable is alice, with a confirmed recovery address.
func recoverable(t *testing.T, s *Store) (auth.Principal, Recovery) {
	t.Helper()
	ctx := context.Background()
	host(t, s, "company-a.com")
	user := linkedUser(t, s, auth.RoleUser)
	if _, err := s.StartRecovery(ctx, user.ID, outside, "first"); err != nil {
		t.Fatalf("StartRecovery: %v", err)
	}
	if ok, err := s.VerifyRecovery(ctx, user.ID, "first"); err != nil || !ok {
		t.Fatalf("VerifyRecovery = %v, %v", ok, err)
	}
	r, err := s.GetRecovery(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	return auth.Principal{Sub: "sub-a", UserID: user.ID, Email: user.Email, Domain: "company-a.com", Role: auth.RoleUser, Status: auth.StatusActive}, r
}

func tick(s *Store, by time.Duration) {
	later := s.now().Add(by)
	s.now = func() time.Time { return later }
}

func TestRecovery_AddressCountsOnlyOnceConfirmed(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	if none, err := s.GetRecovery(ctx, "u1"); err != nil || none != (Recovery{}) {
		t.Fatalf("a new user's recovery = %+v, %v; want none", none, err)
	}

	started, err := s.StartRecovery(ctx, "u1", " Me@Example.org ", "right")
	if err != nil || started.Address != "me@example.org" || started.Verified || !started.Pending {
		t.Fatalf("StartRecovery = %+v, %v", started, err)
	}
	if ok, err := s.VerifyRecovery(ctx, "u1", "wrong"); err != nil || ok {
		t.Errorf("a wrong code = %v, %v", ok, err)
	}
	if ok, err := s.VerifyRecovery(ctx, "u1", "right"); err != nil || !ok {
		t.Fatalf("the right code = %v, %v", ok, err)
	}
	if got, err := s.GetRecovery(ctx, "u1"); err != nil || got.Address != "me@example.org" || !got.Verified || got.Pending {
		t.Errorf("after confirming = %+v, %v", got, err)
	}

	if err := s.RemoveRecovery(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetRecovery(ctx, "u1"); err != nil || got != (Recovery{}) {
		t.Errorf("after removing = %+v, %v", got, err)
	}
}

func TestRecovery_RefusesBadInput(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	for _, c := range [][3]string{{"", outside, "c"}, {"a#b", outside, "c"}, {"u1", "not an address", "c"}, {"u1", outside, ""}} {
		if _, err := s.StartRecovery(ctx, c[0], c[1], c[2]); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("StartRecovery(%q) = %v, want ErrInvalidKey", c, err)
		}
	}
	for name, err := range map[string]error{
		"GetRecovery":    second(s.GetRecovery(ctx, "")),
		"VerifyRecovery": second(s.VerifyRecovery(ctx, "", "c")),
		"RemoveRecovery": s.RemoveRecovery(ctx, "a#b"),
		"PutResetCode":   s.PutResetCode(ctx, "a#b", Recovery{Address: outside, Verified: true}, "c"),
	} {
		if !errors.Is(err, ErrInvalidKey) {
			t.Errorf("%s = %v, want ErrInvalidKey", name, err)
		}
	}
	if err := s.PutResetCode(ctx, "u1", Recovery{Address: outside}, "c"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("PutResetCode for an unconfirmed address = %v, want ErrInvalidKey", err)
	}
}

func second[T any](_ T, err error) error { return err }

func TestResetCode_WorksOnceAndIsAudited(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	alice, r := recoverable(t, s)
	for _, code := range []string{"one", "two"} {
		if err := s.PutResetCode(ctx, alice.UserID, r, code); err != nil {
			t.Fatalf("PutResetCode: %v", err)
		}
	}
	if _, err := s.AddPushDevice(ctx, alice.UserID, s.now(), device(1)); err != nil {
		t.Fatal(err)
	}

	if ok, err := s.RedeemResetCode(ctx, alice, r, "three"); err != nil || ok {
		t.Errorf("a wrong code = %v, %v", ok, err)
	}
	// Wrong tries, by anyone, do not use up the right code.
	if ok, err := s.RedeemResetCode(ctx, alice, r, "one"); err != nil || !ok {
		t.Fatalf("the right code = %v, %v", ok, err)
	}
	if got := auditActions(t, s)[0]; got != AuditPasswordRecover+" alice@company-a.com " {
		t.Errorf("newest audit entry = %q", got)
	}
	if left := devices(t, s, alice.UserID); len(left) != 0 {
		t.Errorf("devices that show new mail after a reset = %+v, want none", left)
	}

	// The same code, and any other sent before, are good for nothing now.
	again, err := s.GetRecovery(ctx, alice.UserID)
	if err != nil || again.Address != outside || !again.Verified {
		t.Fatalf("the address after a reset = %+v, %v; want it kept", again, err)
	}
	for _, code := range []string{"one", "two"} {
		for _, read := range []Recovery{r, again} {
			if ok, err := s.RedeemResetCode(ctx, alice, read, code); err != nil || ok {
				t.Errorf("%q after the reset = %v, %v; want it refused", code, ok, err)
			}
		}
	}
}

func TestResetCode_IsGoodForAnHourAndForOneUserAndAddress(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	alice, r := recoverable(t, s)
	if err := s.PutResetCode(ctx, alice.UserID, r, "code"); err != nil {
		t.Fatal(err)
	}

	other := r
	other.Address = "mallory@elsewhere.org"
	if ok, err := s.RedeemResetCode(ctx, alice, other, "code"); err != nil || ok {
		t.Errorf("for another address = %v, %v", ok, err)
	}
	bob := alice
	bob.UserID = "u-bob"
	if ok, err := s.RedeemResetCode(ctx, bob, r, "code"); err != nil || ok {
		t.Errorf("for another user = %v, %v", ok, err)
	}

	// The address changed, even to the same one, after the code was sent.
	tick(s, time.Minute)
	if _, err := s.StartRecovery(ctx, alice.UserID, outside, "again"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.RedeemResetCode(ctx, alice, r, "code"); err != nil || ok {
		t.Errorf("after the address changed = %v, %v", ok, err)
	}

	if ok, err := s.VerifyRecovery(ctx, alice.UserID, "again"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	r, err := s.GetRecovery(ctx, alice.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutResetCode(ctx, alice.UserID, r, "late"); err != nil {
		t.Fatal(err)
	}
	tick(s, addressCodeTTL+time.Second)
	if ok, err := s.RedeemResetCode(ctx, alice, r, "late"); err != nil || ok {
		t.Errorf("after an hour = %v, %v", ok, err)
	}
}

func TestResetCode_IsRefusedOnceTheUserIsSuspended(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	alice, r := recoverable(t, s)
	if err := s.PutResetCode(ctx, alice.UserID, r, "code"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateUser(ctx, testActor, alice.Email, UserChange{Status: auth.StatusSuspended, ExpectRole: auth.RoleUser}); err != nil {
		t.Fatal(err)
	}
	before := len(auditActions(t, s))

	if ok, err := s.RedeemResetCode(ctx, alice, r, "code"); err != nil || ok || len(auditActions(t, s)) != before {
		t.Errorf("RedeemResetCode = %v, %v; want it refused and not audited", ok, err)
	}
}

func TestResetCode_RedeemedAtOnceWorksOnce(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	alice, r := recoverable(t, s)
	if err := s.PutResetCode(ctx, alice.UserID, r, "code"); err != nil {
		t.Fatal(err)
	}
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			// Losing a race may also be an error: never a second success.
			if ok, err := s.RedeemResetCode(ctx, alice, r, "code"); err == nil && ok {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Errorf("one code was redeemed %d times", won.Load())
	}
}

// Two transactions on one item can cancel each other, and an error would tell
// that the account exists: wrong codes must never get that far.
func TestResetCode_WrongOnesAtOnceAreOnlyWrong(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	alice, r := recoverable(t, s)
	db := &countingDB{DB: s.db}
	s.db = db
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if ok, err := s.RedeemResetCode(ctx, alice, r, "wrong"); err != nil || ok {
				t.Errorf("a wrong code = %v, %v", ok, err)
			}
		})
	}
	wg.Wait()
	if n := db.transactions.Load(); n != 0 {
		t.Errorf("wrong codes made %d transactions", n)
	}
}

// countingDB counts transactions.
type countingDB struct {
	DB
	transactions atomic.Int32
}

func (d *countingDB) TransactWriteItems(ctx context.Context, in *dynamodb.TransactWriteItemsInput, opts ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	d.transactions.Add(1)
	return d.DB.TransactWriteItems(ctx, in, opts...)
}

func TestRecordReset_ForgetsTheRecoveryAddress(t *testing.T) {
	for _, action := range []string{AuditPasswordReset, AuditTotpReset} {
		s, _ := newTestStore(t)
		ctx := context.Background()
		alice, r := recoverable(t, s)
		if err := s.PutResetCode(ctx, alice.UserID, r, "code"); err != nil {
			t.Fatal(err)
		}

		if err := s.RecordReset(ctx, testActor, alice.Email, action, auth.RoleUser); err != nil {
			t.Fatalf("RecordReset: %v", err)
		}

		if got, err := s.GetRecovery(ctx, alice.UserID); err != nil || got != (Recovery{}) {
			t.Errorf("%s left %+v, %v", action, got, err)
		}
		if ok, err := s.RedeemResetCode(ctx, alice, r, "code"); err != nil || ok {
			t.Errorf("a code sent before the %s = %v, %v", action, ok, err)
		}
	}
}

func TestSignInOf_FindsTheMailboxsSignIn(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	linkedUser(t, s, auth.RoleUser)
	createTestUser(t, s, "bob@company-a.com")

	if sub, err := s.SignInOf(ctx, "alice@company-a.com"); err != nil || sub != "sub-a" {
		t.Errorf("SignInOf = %q, %v", sub, err)
	}
	for email, want := range map[string]error{"bob@company-a.com": ErrNoSignIn, "nobody@company-a.com": ErrNoSuchUser, "no one@x": ErrNoSuchUser, "alice": ErrNoSuchUser} {
		if _, err := s.SignInOf(ctx, email); !errors.Is(err, want) {
			t.Errorf("SignInOf(%q) = %v, want %v", email, err, want)
		}
	}
}

func TestRecoveryCounts_AreApart(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	for name, count := range map[string]func(context.Context, string, int) (bool, error){
		"CountRecoveryStart": s.CountRecoveryStart, "CountResetCode": s.CountResetCode,
	} {
		if ok, err := count(ctx, "u1", 1); err != nil || !ok {
			t.Errorf("%s, the first = %v, %v", name, ok, err)
		}
		if ok, err := count(ctx, "u1", 1); err != nil || ok {
			t.Errorf("%s, over the limit = %v, %v", name, ok, err)
		}
	}
}
