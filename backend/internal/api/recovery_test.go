package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type sentMail struct{ to, subject, text string }

type fakePlatformMail struct {
	sent []sentMail
	err  error
	// stuck answers only once the request gives up.
	stuck bool
}

func (f *fakePlatformMail) Send(ctx context.Context, to, subject, text string) error {
	if f.stuck {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, sentMail{to, subject, text})
	return nil
}

func (f *fakePlatformMail) to() []string {
	var to []string
	for _, m := range f.sent {
		to = append(to, m.to)
	}
	return to
}

type fakeRecoveries struct {
	byUser  map[string]store.Recovery
	confirm map[string]string
	resets  map[string]string
	subs    map[string]string
	over    bool
	err     error
	// redeemErr fails only the redeeming of a code.
	redeemErr error
}

func (f *fakeRecoveries) GetRecovery(_ context.Context, userID string) (store.Recovery, error) {
	return f.byUser[userID], f.err
}

func (f *fakeRecoveries) StartRecovery(_ context.Context, userID, address, code string) (store.Recovery, error) {
	f.confirm[userID] = code
	f.byUser[userID] = store.Recovery{Address: address, Pending: true}
	return f.byUser[userID], nil
}

func (f *fakeRecoveries) VerifyRecovery(_ context.Context, userID, code string) (bool, error) {
	if f.confirm[userID] != code {
		return false, nil
	}
	f.byUser[userID] = store.Recovery{Address: f.byUser[userID].Address, Verified: true}
	return true, nil
}

func (f *fakeRecoveries) RemoveRecovery(_ context.Context, userID string) error {
	delete(f.byUser, userID)
	return nil
}

func (f *fakeRecoveries) CountRecoveryStart(_ context.Context, _ string, limit int) (bool, error) {
	return !f.over && limit == maxRecoveryStarts, nil
}

func (f *fakeRecoveries) CountResetCode(_ context.Context, _ string, limit int) (bool, error) {
	return !f.over && limit == maxResetCodes, nil
}

func (f *fakeRecoveries) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	if name == "example.com" {
		return &routing.Domain{Name: name, Status: routing.DomainActive}, nil
	}
	return nil, nil
}

func (f *fakeRecoveries) SignInOf(_ context.Context, email string) (string, error) {
	switch sub := f.subs[email]; {
	case f.err != nil:
		return "", f.err
	case sub == "":
		return "", store.ErrNoSuchUser
	case sub == "none":
		return "", store.ErrNoSignIn
	default:
		return sub, nil
	}
}

func (f *fakeRecoveries) PutResetCode(_ context.Context, userID string, r store.Recovery, code string) error {
	if !r.Verified {
		return errors.New("a code for an address nobody confirmed")
	}
	f.resets[userID] = code
	return nil
}

func (f *fakeRecoveries) RedeemResetCode(_ context.Context, p auth.Principal, _ store.Recovery, code string) (bool, error) {
	if f.redeemErr != nil {
		return false, f.redeemErr
	}
	ok := f.resets[p.UserID] != "" && f.resets[p.UserID] == code
	if ok {
		delete(f.resets, p.UserID)
	}
	return ok, nil
}

type fakeRecoveryLogins struct {
	calls    []string
	resetErr error
	outErr   error
}

func (f *fakeRecoveryLogins) CreateLogin(context.Context, string, string) (cognito.Login, error) {
	return cognito.Login{}, errors.New("recovery creates no sign-in")
}

func (f *fakeRecoveryLogins) ResetTotp(context.Context, string) error {
	return errors.New("recovery never touches two-step verification")
}

func (f *fakeRecoveryLogins) ResetPassword(_ context.Context, email string) (string, error) {
	f.calls = append(f.calls, "reset "+email)
	return "Temp-Pass-word-1234", f.resetErr
}

func (f *fakeRecoveryLogins) DeleteLogin(context.Context, string) error {
	return errors.New("recovery deletes no sign-ins")
}

func (f *fakeRecoveryLogins) SignOut(_ context.Context, email string) error {
	f.calls = append(f.calls, "sign out "+email)
	return f.outErr
}

type recoveryFixture struct {
	*fixture
	store  *fakeRecoveries
	mail   *fakePlatformMail
	logins *fakeRecoveryLogins
	h      http.Handler
}

const codeURL, passwordURL, settingsURL = "/api/recovery/code", "/api/recovery/password", "/api/settings/recovery"

func newRecoveryFixture(least time.Duration) recoveryFixture {
	f := recoveryFixture{
		fixture: newFixture(),
		store: &fakeRecoveries{
			byUser: map[string]store.Recovery{"u-alice": {Address: "alice@elsewhere.org", Verified: true}}, confirm: map[string]string{},
			resets: map[string]string{}, subs: map[string]string{"alice@example.com": "sub-alice", "invited@example.com": "none", "gone@example.com": "sub-nobody"},
		},
		mail: &fakePlatformMail{}, logins: &fakeRecoveryLogins{},
	}
	f.h = Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Recoveries: f.store, Logins: f.logins, Mail: f.mail, RecoveryTime: least,
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
	return f
}

// post is a request with no sign-in.
func (f recoveryFixture) post(t *testing.T, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, r)
	return rec
}

func TestRecovery_ResetsAForgottenPasswordWithACodeFromTheOutsideAddress(t *testing.T) {
	f := newRecoveryFixture(0)

	if rec := f.post(t, codeURL, `{"email": " Alice@Example.com "}`); rec.Code != http.StatusAccepted {
		t.Fatalf("ask for a code = %d %s", rec.Code, rec.Body)
	}
	if got := f.mail.to(); len(got) != 1 || got[0] != "alice@elsewhere.org" {
		t.Fatalf("mailed %v, want only the recovery address", got)
	}
	typed := regexp.MustCompile(`[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}`).FindString(f.mail.sent[0].text)
	if strings.ReplaceAll(typed, "-", "") != f.store.resets["u-alice"] {
		t.Fatalf("the mail says %q, the store keeps %q", typed, f.store.resets["u-alice"])
	}

	if rec := f.post(t, passwordURL, `{"email": "alice@example.com", "code": "0000-0000-0000"}`); rec.Code != http.StatusBadRequest || errorCode(t, rec) != "wrong_code" || len(f.logins.calls) != 0 {
		t.Errorf("a wrong code = %d %s, Cognito %v", rec.Code, rec.Body, f.logins.calls)
	}
	rec := f.post(t, passwordURL, fmt.Sprintf(`{"email": "ALICE@example.com", "code": %q}`, strings.ToLower(typed)))

	data, _ := decode(t, rec)["data"].(map[string]any)
	if rec.Code != http.StatusOK || data["temporaryPassword"] != "Temp-Pass-word-1234" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("the right code = %d %v %v", rec.Code, data, rec.Header())
	}
	if want := "reset alice@example.com,sign out alice@example.com"; strings.Join(f.logins.calls, ",") != want {
		t.Errorf("Cognito %v, want %s", f.logins.calls, want)
	}
	if got := f.mail.to(); len(got) != 2 || got[1] != "alice@example.com" {
		t.Errorf("mailed %v, want the mailbox told of the reset", got)
	}
	if logs := f.logs.String(); strings.Contains(logs, "@") || strings.Contains(logs, "Temp-Pass") || strings.Contains(logs, typed) {
		t.Errorf("the log holds an address, a code or a password:\n%s", logs)
	}
	if !strings.Contains(f.logs.String(), `"route":"POST /api/recovery/password"`) {
		t.Errorf("the access log has no route:\n%s", f.logs)
	}
}

func TestRecovery_AnswersTheSameForEveryAddress(t *testing.T) {
	code := func(f recoveryFixture) string {
		rec := f.post(t, codeURL, `{"email": "`+f.email()+`"}`)
		return fmt.Sprint(rec.Code, rec.Body, rec.Header())
	}
	password := func(f recoveryFixture) string {
		rec := f.post(t, passwordURL, `{"email": "`+f.email()+`", "code": "0000-0000-0000"}`)
		return fmt.Sprint(rec.Code, rec.Body, rec.Header())
	}
	wantCode, wantPassword := code(newRecoveryFixture(0)), password(newRecoveryFixture(0))

	for name, change := range map[string]func(*recoveryFixture){
		"nobody has the address":          func(f *recoveryFixture) { f.store.subs = nil },
		"the mailbox has no sign-in":      func(f *recoveryFixture) { f.store.subs["alice@example.com"] = "none" },
		"the sign-in has no principal":    func(f *recoveryFixture) { f.store.subs["alice@example.com"] = "sub-nobody" },
		"another mailbox has the sign-in": func(f *recoveryFixture) { f.store.subs["alice@example.com"] = "sub-admin" },
		"no recovery address":             func(f *recoveryFixture) { f.store.byUser = map[string]store.Recovery{} },
		"a recovery address not confirmed": func(f *recoveryFixture) {
			f.store.byUser["u-alice"] = store.Recovery{Address: "a@elsewhere.org", Pending: true}
		},
		"too many codes today": func(f *recoveryFixture) { f.store.over = true },
	} {
		f := newRecoveryFixture(0)
		change(&f)
		if got := code(f); got != wantCode || len(f.mail.sent) != 0 || len(f.store.resets) != 0 {
			t.Errorf("%s: a code = %s, want %s and no mail; sent %v", name, got, wantCode, f.mail.to())
		}
		if got := password(f); got != wantPassword || len(f.logins.calls) != 0 {
			t.Errorf("%s: a reset = %s, want %s; Cognito %v", name, got, wantPassword, f.logins.calls)
		}
	}

	// The mail cannot go out: the person is not told, but the operator is.
	f := newRecoveryFixture(0)
	f.mail.err = errors.New("throttled")
	if got := code(f); got != wantCode || !strings.Contains(f.logs.String(), `"level":"ERROR","msg":"reset code not sent"`) {
		t.Errorf("with no mail: %s, want %s and an error in the log\n%s", got, wantCode, f.logs)
	}
}

func (recoveryFixture) email() string { return "alice@example.com" }

func TestRecovery_TakesAsLongForNobodyAsForSomebody(t *testing.T) {
	const least = 60 * time.Millisecond
	f := newRecoveryFixture(least)
	for _, r := range []struct{ path, body string }{
		{codeURL, `{"email": "nobody@example.com"}`},
		{passwordURL, `{"email": "nobody@example.com", "code": "0000-0000-0000"}`},
	} {
		start := time.Now()
		f.post(t, r.path, r.body)
		if took := time.Since(start); took < least {
			t.Errorf("%s answered in %v, want at least %v", r.path, took, least)
		}
	}

	// Nor does a slow mail service show that there is somebody.
	f.mail.stuck = true
	start := time.Now()
	rec := f.post(t, codeURL, `{"email": "alice@example.com"}`)
	if took := time.Since(start); rec.Code != http.StatusAccepted || took < least || took > 10*least {
		t.Errorf("with a stuck mail service: %d in %v, want 202 in about %v", rec.Code, took, least)
	}
	if !strings.Contains(f.logs.String(), `"level":"ERROR","msg":"reset code not sent"`) {
		t.Errorf("nothing tells the operator\n%s", f.logs)
	}
}

func TestRecovery_RefusesWhatIsNoRequest(t *testing.T) {
	f := newRecoveryFixture(0)
	for _, c := range []struct{ path, body, code string }{
		{codeURL, `{"email": "not an address"}`, "not_an_address"},
		{codeURL, `{"email": "A <a@example.com>"}`, "not_an_address"},
		{codeURL, `{"email": "a@example"}`, "not_an_address"},
		{codeURL, `{"email": "\uff41@example.com"}`, "not_an_address"},
		{codeURL, `{"email": "a@[192.0.2.1]"}`, "not_an_address"},
		{codeURL, `{"mail": "a@example.com"}`, "bad_request"},
		{passwordURL, `{"email": "x", "code": "0000-0000-0000"}`, "not_an_address"},
		{passwordURL, `{"email": "alice@example.com", "code": "123"}`, "wrong_code"},
		{passwordURL, `[]`, "bad_request"},
	} {
		if rec := f.post(t, c.path, c.body); rec.Code != http.StatusBadRequest || errorCode(t, rec) != c.code {
			t.Errorf("%s %s = %d %s, want %s", c.path, c.body, rec.Code, rec.Body, c.code)
		}
	}
	// The other routes still need a sign-in.
	for _, path := range []string{settingsURL, settingsURL + "/verify", "/api/recovery/other"} {
		if rec := f.post(t, path, `{}`); rec.Code != http.StatusUnauthorized {
			t.Errorf("POST %s with no sign-in = %d", path, rec.Code)
		}
	}
}

func TestRecovery_SaysWhenAResetFails(t *testing.T) {
	ask := `{"email": "alice@example.com", "code": "0000-0000-0000"}`
	for name, c := range map[string]struct {
		change func(recoveryFixture)
		status int
		code   string
	}{
		"the table cannot be read":       {func(f recoveryFixture) { f.store.err = errors.New("busy") }, http.StatusServiceUnavailable, "unavailable"},
		"the code cannot be used":        {func(f recoveryFixture) { f.store.redeemErr = store.ErrBusy }, http.StatusServiceUnavailable, "unavailable"},
		"Cognito sets no password":       {func(f recoveryFixture) { f.logins.resetErr = errors.New("down") }, http.StatusBadGateway, "recovery_failed"},
		"Cognito does not sign them out": {func(f recoveryFixture) { f.logins.outErr = errors.New("down") }, http.StatusBadGateway, "recovery_failed"},
	} {
		f := newRecoveryFixture(0)
		f.store.resets["u-alice"] = "000000000000"
		c.change(f)

		rec := f.post(t, passwordURL, ask)

		if rec.Code != c.status || errorCode(t, rec) != c.code || strings.Contains(rec.Body.String(), "Temp") {
			t.Errorf("%s: %d %s, want %d %s", name, rec.Code, rec.Body, c.status, c.code)
		}
	}
	f := newRecoveryFixture(0)
	f.store.err = errors.New("busy")
	if rec := f.post(t, codeURL, `{"email": "alice@example.com"}`); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a code from a table that cannot be read = %d", rec.Code)
	}
}

func TestRecoverySettings_ConfirmAnOutsideAddressAndTellTheMailbox(t *testing.T) {
	f := newRecoveryFixture(0)
	view := func() map[string]any {
		data, _ := decode(t, getPart(t, f.h, settingsURL, "sub-alice"))["data"].(map[string]any)
		return data
	}
	if got := view(); got["address"] != "alice@elsewhere.org" || got["verified"] != true {
		t.Fatalf("the settings show %v", got)
	}

	if rec := change(t, f.h, http.MethodPut, settingsURL, `{"address": " New@Elsewhere.org "}`); rec.Code != http.StatusOK {
		t.Fatalf("a new address = %d %s", rec.Code, rec.Body)
	}
	if got := view(); got["address"] != "new@elsewhere.org" || got["verified"] != false || got["pending"] != true {
		t.Errorf("then they show %v", got)
	}
	// The new address gets the code, and the one before hears it was replaced.
	if got := strings.Join(f.mail.to(), ","); got != "new@elsewhere.org,alice@elsewhere.org" {
		t.Errorf("mailed %s", got)
	}
	if strings.Contains(f.mail.sent[1].text, "new@") {
		t.Errorf("the address before is told the new one:\n%s", f.mail.sent[1].text)
	}

	if rec := change(t, f.h, http.MethodPost, settingsURL+"/verify", `{"code": "1111-1111-1111"}`); rec.Code != http.StatusBadRequest || errorCode(t, rec) != "wrong_code" {
		t.Errorf("a wrong code = %d %s", rec.Code, rec.Body)
	}
	if rec := change(t, f.h, http.MethodPost, settingsURL+"/verify", fmt.Sprintf(`{"code": %q}`, f.store.confirm["u-alice"])); rec.Code != http.StatusOK {
		t.Fatalf("the right code = %d %s", rec.Code, rec.Body)
	}
	if got := f.mail.to(); len(got) != 3 || got[2] != "alice@example.com" || !strings.Contains(f.mail.sent[2].text, "new@elsewhere.org") {
		t.Errorf("mailed %v, want the mailbox told of its new recovery address", got)
	}

	if rec := change(t, f.h, http.MethodDelete, settingsURL, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(f.mail.to()[3:], ","); got != "new@elsewhere.org,alice@example.com" {
		t.Errorf("after removing it, mailed %s", got)
	}
	if rec := change(t, f.h, http.MethodDelete, settingsURL, ""); rec.Code != http.StatusNoContent || len(f.mail.sent) != 5 {
		t.Errorf("removing nothing = %d, mailed %v", rec.Code, f.mail.to())
	}
}

func TestRecoverySettings_Refuse(t *testing.T) {
	for _, c := range []struct {
		method, path, body string
		over               bool
		status             int
		code               string
	}{
		{http.MethodPut, settingsURL, `{"address": "nope"}`, false, http.StatusBadRequest, "not_an_address"},
		{http.MethodPut, settingsURL, `{"address": "alice@example.com"}`, false, http.StatusBadRequest, "recovery_hosted"},
		{http.MethodPut, settingsURL, `{"address": "a@elsewhere.org"}`, true, http.StatusTooManyRequests, "too_many"},
		{http.MethodPost, settingsURL + "/verify", `{"code": "12"}`, false, http.StatusBadRequest, "bad_request"},
	} {
		f := newRecoveryFixture(0)
		f.store.over = c.over
		rec := change(t, f.h, c.method, c.path, c.body)
		if rec.Code != c.status || errorCode(t, rec) != c.code || len(f.mail.sent) != 0 || !f.store.byUser["u-alice"].Verified {
			t.Errorf("%s %s = %d %s, want %s and nothing changed", c.method, c.body, rec.Code, rec.Body, c.code)
		}
	}

	f := newRecoveryFixture(0)
	f.mail.err = errors.New("throttled")
	if rec := change(t, f.h, http.MethodPut, settingsURL, `{"address": "a@elsewhere.org"}`); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a code that cannot go out = %d", rec.Code)
	}
	if got := f.store.byUser["u-alice"]; got.Address != "alice@elsewhere.org" || !got.Verified {
		t.Errorf("a code that cannot go out left %+v, want the address from before", got)
	}
}
