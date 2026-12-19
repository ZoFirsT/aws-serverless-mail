package integration

import (
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var mailedCode = regexp.MustCompile(`[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}`)

// setRecovery gives p a confirmed recovery address, as the settings do.
func (w *world) setRecovery(t *testing.T, p person, address string) {
	t.Helper()
	if got := call(t, w.recovery, p, http.MethodPut, "/api/settings/recovery", `{"address":"`+address+`"}`); got.status != http.StatusOK {
		t.Fatalf("PUT the recovery address of %s = %d %s", p.email, got.status, got.body)
	}
	if got := call(t, w.recovery, p, http.MethodPost, "/api/settings/recovery/verify", `{"code":"`+w.codeTo(t, address)+`"}`); got.status != http.StatusOK {
		t.Fatalf("verify the recovery address of %s = %d %s", p.email, got.status, got.body)
	}
}

// codeTo returns the code in the newest platform mail to address.
func (w *world) codeTo(t *testing.T, address string) string {
	t.Helper()
	for _, l := range slices.Backward(w.letters.all()) {
		if l.to == address {
			if code := mailedCode.FindString(l.text); code != "" {
				return code
			}
		}
	}
	t.Fatalf("no code was mailed to %s", address)
	return ""
}

// TestTenantIsolation_ARecoveryCodeIsGoodForItsOwnAccount: nobody but Bob
// gets Bob's reset code, and it resets no other password.
func TestTenantIsolation_ARecoveryCodeIsGoodForItsOwnAccount(t *testing.T) {
	w := newWorld(t)
	w.setRecovery(t, w.alice, "alice-out@example.info")
	w.setRecovery(t, w.bob, "bob-out@example.info")
	if got := call(t, w.recovery, w.alice, http.MethodGet, "/api/settings/recovery", ""); got.status != http.StatusOK || strings.Contains(got.body, "bob") || !strings.Contains(got.body, "alice-out") {
		t.Errorf("Alice's recovery address = %d %s", got.status, got.body)
	}
	before := len(w.letters.all())
	anyone := person{}
	if got := call(t, w.recovery, anyone, http.MethodPost, "/api/recovery/code", `{"email":"`+w.bob.email+`"}`); got.status != http.StatusAccepted {
		t.Fatalf("ask for Bob's code = %d %s", got.status, got.body)
	}
	if sent := w.letters.all()[before:]; len(sent) != 1 || sent[0].to != "bob-out@example.info" {
		t.Fatalf("Bob's code went to %+v", sent)
	}
	code := w.codeTo(t, "bob-out@example.info")
	bobBefore := w.itemsOf(t, w.bob)
	redeem := func(email string) response {
		return call(t, w.recovery, anyone, http.MethodPost, "/api/recovery/password", fmt.Sprintf(`{"email":%q,"code":%q}`, email, code))
	}

	if got := redeem(w.alice.email); got.status != http.StatusBadRequest || got.errorCode() != "wrong_code" {
		t.Errorf("Bob's code for Alice = %d %s", got.status, got.body)
	}
	// Alice changes and removes hers; Bob's stays.
	call(t, w.recovery, w.alice, http.MethodPut, "/api/settings/recovery", `{"address":"alice-new@example.info"}`)
	if got := call(t, w.recovery, w.alice, http.MethodDelete, "/api/settings/recovery", ""); got.status != http.StatusNoContent {
		t.Errorf("DELETE Alice's = %d %s", got.status, got.body)
	}
	if bobAfter := w.itemsOf(t, w.bob); !reflect.DeepEqual(bobBefore, bobAfter) {
		t.Error("Alice's requests changed Bob's recovery")
	}
	if asked := w.logins.askedAbout(); len(asked) != 0 {
		t.Errorf("Cognito was asked about %v before a right code", asked)
	}

	if got := redeem(w.bob.email); got.status != http.StatusOK || !strings.Contains(got.body, "temporaryPassword") {
		t.Errorf("Bob's code for Bob = %d %s", got.status, got.body)
	}
	for _, email := range w.logins.askedAbout() {
		if email != w.bob.email {
			t.Errorf("Cognito was asked about %s", email)
		}
	}
	if got := redeem(w.bob.email); got.status != http.StatusBadRequest {
		t.Errorf("the same code twice = %d %s", got.status, got.body)
	}
}

// TestRecovery_AnAdminResetForgetsTheRecoveryAddress: someone who planted an
// address in an account they got into keeps no way back in after the reset.
func TestRecovery_AnAdminResetForgetsTheRecoveryAddress(t *testing.T) {
	for _, reset := range []string{"password-reset", "totp-reset"} {
		w := newWorld(t)
		w.setRecovery(t, w.alice, "planted@example.info")
		if got := call(t, w.recovery, person{}, http.MethodPost, "/api/recovery/code", `{"email":"`+w.alice.email+`"}`); got.status != http.StatusAccepted {
			t.Fatalf("ask for a code = %d %s", got.status, got.body)
		}
		code := w.codeTo(t, "planted@example.info")

		if got := call(t, w.users, w.adminA, http.MethodPost, "/api/admin/domains/"+domainA+"/users/alice/"+reset, ""); got.status != http.StatusOK && got.status != http.StatusNoContent {
			t.Fatalf("%s = %d %s", reset, got.status, got.body)
		}

		if got := call(t, w.recovery, person{}, http.MethodPost, "/api/recovery/password", `{"email":"`+w.alice.email+`","code":"`+code+`"}`); got.status != http.StatusBadRequest {
			t.Errorf("after %s, the code mailed before = %d %s", reset, got.status, got.body)
		}
		if got := call(t, w.recovery, w.alice, http.MethodGet, "/api/settings/recovery", ""); strings.Contains(got.body, "planted") {
			t.Errorf("after %s, the address is still there: %s", reset, got.body)
		}
	}
}
