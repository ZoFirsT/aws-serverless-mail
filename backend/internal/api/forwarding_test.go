package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/onetimecode"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeForwardings struct {
	byUser  map[string]store.Forwarding
	codes   map[string]string
	starts  int
	limit   int
	stopped bool
	hosted  map[string]bool
}

func (f *fakeForwardings) GetForwarding(_ context.Context, userID string) (store.Forwarding, error) {
	return f.byUser[userID], nil
}

func (f *fakeForwardings) StartForwarding(_ context.Context, userID, address, code string) (store.Forwarding, error) {
	f.codes[userID] = code
	fwd := store.Forwarding{Address: address, Pending: true}
	f.byUser[userID] = fwd
	return fwd, nil
}

func (f *fakeForwardings) VerifyForwarding(_ context.Context, userID, code string) (bool, error) {
	if f.codes[userID] == "" || f.codes[userID] != code {
		return false, nil
	}
	f.byUser[userID] = store.Forwarding{Address: f.byUser[userID].Address, Verified: true}
	return true, nil
}

func (f *fakeForwardings) StopForwarding(_ context.Context, userID string) error {
	f.stopped = true
	f.byUser[userID] = store.Forwarding{}
	return nil
}

func (f *fakeForwardings) CountForwardingStart(_ context.Context, _ string, limit int) (bool, error) {
	if limit != maxForwardingStarts {
		return false, errors.New("wrong limit")
	}
	f.starts++
	return f.limit == 0 || f.starts <= f.limit, nil
}

func (f *fakeForwardings) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	if f.hosted[name] {
		return &routing.Domain{Name: name, Status: routing.DomainActive}, nil
	}
	return nil, nil
}

type fakeCodeOutbox struct {
	jobs []outbound.Job
	raw  [][]byte
}

func (f *fakeCodeOutbox) Put(_ context.Context, job outbound.Job, raw []byte) error {
	f.jobs, f.raw = append(f.jobs, job), append(f.raw, raw)
	return nil
}

func forwardingHandlers() (*fakeForwardings, *fakeCodeOutbox, http.Handler, http.Handler) {
	f := newFixture()
	fwd := &fakeForwardings{byUser: map[string]store.Forwarding{}, codes: map[string]string{}, hosted: map[string]bool{"example.net": true}}
	outbox := &fakeCodeOutbox{}
	log := slog.New(slog.NewJSONHandler(f.logs, nil))
	principals := NewPrincipalCache(f.dir, time.Minute)
	webmail := Server{
		Principals: principals, Mailbox: f.mailbox, Blobs: f.blobs, Forwardings: fwd,
		ClientID: testClientID, Issuer: testIssuer, Log: log,
	}.Handler()
	mailbox := Server{
		Principals: principals, Changes: &fakeChanges{}, ForwardingEdits: fwd, Forwardings: fwd,
		Codes:    CodeSender{Outbox: outbox, NewID: func() string { return "01CODE" }, Now: time.Now},
		ClientID: testClientID, Issuer: testIssuer, Log: log,
	}.Handler()
	return fwd, outbox, webmail, mailbox
}

func TestForwarding_SendsACodeThenForwardsOnlyOnceItIsEntered(t *testing.T) {
	fwd, outbox, webmail, mailbox := forwardingHandlers()

	started := change(t, mailbox, http.MethodPut, "/api/settings/forwarding", `{"address": "  Me@Elsewhere.org "}`)

	if started.Code != http.StatusOK {
		t.Fatalf("start: %d %s", started.Code, started.Body)
	}
	if len(outbox.jobs) != 1 {
		t.Fatalf("codes sent: %d", len(outbox.jobs))
	}
	job := outbox.jobs[0]
	if job.ID != outbound.ShortLivedPrefix+"01CODE" || job.From != "alice@example.com" || len(job.Recipients) != 1 || job.Recipients[0] != "me@elsewhere.org" || !job.Confirm || job.Auto || job.UserID != "u-alice" {
		t.Errorf("job = %+v", job)
	}
	msg, err := mailparse.Parse(strings.NewReader(string(outbox.raw[0])))
	code := fwd.codes["u-alice"]
	if err != nil || msg.Automated != "auto-submitted" || len(code) != onetimecode.Length || !strings.Contains(msg.Text, onetimecode.Format(code)) {
		t.Errorf("code mail = %+v, %v; code %q", msg, err, code)
	}
	if data, _ := decode(t, getPart(t, webmail, "/api/settings/forwarding", "sub-alice"))["data"].(map[string]any); data["pending"] != true || data["verified"] != false {
		t.Errorf("pending view = %v", data)
	}

	if rec := change(t, mailbox, http.MethodPost, "/api/settings/forwarding/verify", `{"code": "0000-0000-0000"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a wrong code: %d", rec.Code)
	}
	if rec := change(t, mailbox, http.MethodPost, "/api/settings/forwarding/verify", `{"code": " `+strings.ToLower(onetimecode.Format(code))+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("the right code: %d %s", rec.Code, rec.Body)
	}
	data, _ := decode(t, getPart(t, webmail, "/api/settings/forwarding", "sub-alice"))["data"].(map[string]any)
	if data["address"] != "me@elsewhere.org" || data["verified"] != true {
		t.Errorf("verified view = %v", data)
	}

	if rec := change(t, mailbox, http.MethodDelete, "/api/settings/forwarding", ""); rec.Code != http.StatusNoContent || !fwd.stopped {
		t.Errorf("stop: %d, stopped %v", rec.Code, fwd.stopped)
	}
}

func TestForwarding_RefusesAddressesItMustNotForwardTo(t *testing.T) {
	fwd, outbox, _, mailbox := forwardingHandlers()
	for _, body := range []string{
		`{"address": ""}`,
		`{"address": "not an address"}`,
		`{"address": "Name <me@elsewhere.org>"}`,
		`{"address": "a@elsewhere.org, b@elsewhere.org"}`,
		`{"address": "bob@example.net"}`,
		`{"address": "me@[192.0.2.1]"}`,
	} {
		if rec := change(t, mailbox, http.MethodPut, "/api/settings/forwarding", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, rec.Code)
		}
	}
	for _, code := range []string{`""`, `"12345678"`, `"ABCD-EFGH-JKMNP"`, `"ABCD-EFGH-JKM!"`} {
		if rec := change(t, mailbox, http.MethodPost, "/api/settings/forwarding/verify", `{"code": `+code+`}`); rec.Code != http.StatusBadRequest {
			t.Errorf("code %s: %d, want 400", code, rec.Code)
		}
	}
	if len(outbox.jobs) != 0 || fwd.starts != 0 {
		t.Errorf("sent %d codes, counted %d starts", len(outbox.jobs), fwd.starts)
	}
}

func TestForwarding_TakesAnAddressOnAThaiDomain(t *testing.T) {
	fwd, outbox, _, mailbox := forwardingHandlers()

	rec := change(t, mailbox, http.MethodPut, "/api/settings/forwarding", `{"address": "me@ไทย.com"}`)

	if rec.Code != http.StatusOK || len(outbox.jobs) != 1 || outbox.jobs[0].Recipients[0] != "me@xn--o3cw4h.com" {
		t.Errorf("status %d, jobs %+v; want the code sent to the domain in ASCII", rec.Code, outbox.jobs)
	}
	fwd.hosted["xn--o3cw4h.com"] = true
	if rec := change(t, mailbox, http.MethodPut, "/api/settings/forwarding", `{"address": "me@ไทย.com"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("the same domain hosted here: %d, want it refused", rec.Code)
	}
}

func TestForwarding_SaysWhyThePlatformStoppedIt(t *testing.T) {
	fwd, _, webmail, _ := forwardingHandlers()
	fwd.byUser["u-alice"] = store.Forwarding{Address: "me@elsewhere.org", Stopped: store.ForwardingRefused}

	data, _ := decode(t, getPart(t, webmail, "/api/settings/forwarding", "sub-alice"))["data"].(map[string]any)

	if data["address"] != "me@elsewhere.org" || data["verified"] != false || data["stopped"] != "refused" {
		t.Errorf("view = %v, want the address and why it was stopped", data)
	}
}

func TestForwarding_LimitsTheCodesSent(t *testing.T) {
	fwd, outbox, _, mailbox := forwardingHandlers()
	fwd.limit = 1

	first := change(t, mailbox, http.MethodPut, "/api/settings/forwarding", `{"address": "me@elsewhere.org"}`)
	second := change(t, mailbox, http.MethodPut, "/api/settings/forwarding", `{"address": "me@elsewhere.org"}`)

	if first.Code != http.StatusOK || second.Code != http.StatusTooManyRequests || len(outbox.jobs) != 1 {
		t.Errorf("statuses %d, %d; codes sent %d", first.Code, second.Code, len(outbox.jobs))
	}
}
