package integration

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
)

// mailWorld gives Alice two messages and Bob three, so UIDs 1 and 2 name a
// message in both mailboxes and UID 3 only one of Bob's. Every subject
// carries "invoice" and its owner's marker.
type mailWorld struct {
	*world
	shared, bobsOnly int64
}

func newMailWorld(t *testing.T) mailWorld {
	t.Helper()
	w := newWorld(t)
	a1 := w.deliver(t, w.alice, "alice-one invoice")
	w.deliver(t, w.alice, "alice-two invoice")
	b1 := w.deliver(t, w.bob, "bob-one invoice")
	w.deliver(t, w.bob, "bob-two invoice")
	b3 := w.deliver(t, w.bob, "bob-three invoice")
	if a1 != b1 {
		t.Fatalf("Alice's first UID %d differs from Bob's %d; the collision tests need them equal", a1, b1)
	}
	return mailWorld{world: w, shared: a1, bobsOnly: b3}
}

// noneOfBobs fails if anything Alice did read one of Bob's objects or
// answered with one of his markers.
func (w mailWorld) noneOfBobs(t *testing.T, answers ...response) {
	t.Helper()
	if keys := w.bucket.readKeysWith(w.bob.userID); len(keys) != 0 {
		t.Errorf("Bob's objects were read: %v", keys)
	}
	for _, a := range answers {
		if strings.Contains(a.body, "bob-") || strings.Contains(a.body, w.bob.email) || strings.Contains(a.body, w.bob.userID) {
			t.Errorf("an answer to Alice holds Bob's data: %s", a.body)
		}
	}
}

// TestTenantIsolation_AUIDOnlyBobHasIsNotFoundForAlice: every message route
// with Bob's UID 3, which Alice lacks, answers 404 and changes nothing.
func TestTenantIsolation_AUIDOnlyBobHasIsNotFoundForAlice(t *testing.T) {
	w := newMailWorld(t)
	before := w.snapshot(t)
	path := fmt.Sprintf("/api/messages/inbox/%d", w.bobsOnly)

	var answers []response
	for _, r := range []route{
		{"reads", http.MethodGet, path, ""},
		{"reads", http.MethodGet, path + "/raw", ""},
		{"reads", http.MethodGet, path + "/parts/2", ""},
		{"mailbox", http.MethodPatch, path, `{"seen":true}`},
		{"mailbox", http.MethodPost, path + "/move", `{"folder":"trash"}`},
		{"mailbox", http.MethodDelete, path, ""},
		{"mailbox", http.MethodDelete, fmt.Sprintf("/api/drafts/%d", w.bobsOnly), ""},
	} {
		got := call(t, w.handlerFor(r.fn), w.alice, r.method, r.path, r.body)
		if got.status != http.StatusNotFound {
			t.Errorf("%s %s (only Bob's) as Alice = %d %s, want 404", r.method, r.path, got.status, got.body)
		}
		answers = append(answers, got)
	}
	if after := w.snapshot(t); !reflect.DeepEqual(before, after) {
		t.Error("Alice's requests for Bob's UID changed the table")
	}
	w.noneOfBobs(t, answers...)
}

// TestTenantIsolation_ASharedUIDNamesTheCallersOwnMessage: UID 1 is in both
// mailboxes. Every route Alice uses on it reads or changes her message, and
// Bob's mailbox stays as it was.
func TestTenantIsolation_ASharedUIDNamesTheCallersOwnMessage(t *testing.T) {
	w := newMailWorld(t)
	bobBefore := w.itemsOf(t, w.bob)
	aliceBefore := w.itemsOf(t, w.alice)
	path := fmt.Sprintf("/api/messages/inbox/%d", w.shared)

	read := call(t, w.reads, w.alice, http.MethodGet, path, "")
	if read.status != http.StatusOK || !strings.Contains(read.body, "alice-one") {
		t.Errorf("GET %s as Alice = %d %s; want her own message", path, read.status, read.body)
	}
	answers := []response{read}
	for _, r := range []route{
		{"reads", http.MethodGet, path + "/raw", ""},
		{"reads", http.MethodGet, path + "/parts/2", ""},
		{"mailbox", http.MethodPatch, path, `{"seen":true,"flagged":true}`},
		{"mailbox", http.MethodPost, "/api/messages/inbox/bulk", `{"uids":[1,2],"action":"flags","seen":true}`},
		{"mailbox", http.MethodPost, fmt.Sprintf("/api/messages/inbox/%d/move", w.shared+1), `{"folder":"archive"}`},
		{"mailbox", http.MethodDelete, path, ""},
	} {
		got := call(t, w.handlerFor(r.fn), w.alice, r.method, r.path, r.body)
		if got.status < 200 || got.status > 299 {
			t.Errorf("%s %s as Alice = %d %s, want 2xx on her own message", r.method, r.path, got.status, got.body)
		}
		answers = append(answers, got)
	}
	if bobAfter := w.itemsOf(t, w.bob); !reflect.DeepEqual(bobBefore, bobAfter) {
		t.Error("Alice's changes to UID 1 changed Bob's mailbox")
	}
	if aliceAfter := w.itemsOf(t, w.alice); reflect.DeepEqual(aliceBefore, aliceAfter) {
		t.Error("Alice's changes did not change her own mailbox; the check above would be vacuous")
	}
	w.noneOfBobs(t, answers...)
}

// TestTenantIsolation_ListsAndSearchShowOnlyTheCallersMail: both mailboxes
// hold "invoice"; Alice finds only hers.
func TestTenantIsolation_ListsAndSearchShowOnlyTheCallersMail(t *testing.T) {
	w := newMailWorld(t)
	var answers []response
	for _, path := range []string{
		"/api/folders/inbox/messages", "/api/folders/inbox/search?q=invoice", "/api/folders", "/api/changes",
	} {
		got := call(t, w.reads, w.alice, http.MethodGet, path, "")
		if got.status != http.StatusOK {
			t.Errorf("GET %s as Alice = %d %s", path, got.status, got.body)
		}
		answers = append(answers, got)
	}
	for _, own := range []string{"alice-one", "alice-two"} {
		if !strings.Contains(answers[0].body, own) || !strings.Contains(answers[1].body, own) {
			t.Errorf("Alice's list or search lacks her %s: %s / %s", own, answers[0].body, answers[1].body)
		}
	}
	w.noneOfBobs(t, answers...)
}

// TestTenantIsolation_SettingsAreTheCallersOwn: Bob's settings never show
// for Alice, and hers never change his.
func TestTenantIsolation_SettingsAreTheCallersOwn(t *testing.T) {
	w := newMailWorld(t)
	for _, r := range []route{
		{"mailbox", http.MethodPut, "/api/settings/signature", `{"text":"bob-signature"}`},
		{"mailbox", http.MethodPut, "/api/settings/sender-name", `{"name":"bob-name"}`},
		{"mailbox", http.MethodPut, "/api/settings/vacation", `{"enabled":true,"subject":"bob-away","text":"bob-away"}`},
		{"mailbox", http.MethodPut, "/api/settings/forwarding", `{"address":"bob-forward@example.info"}`},
		{"mailbox", http.MethodPut, "/api/settings/notifications", `{"onlyFrom":["bob-boss@example.info"]}`},
		{"mailbox", http.MethodPost, "/api/settings/notifications/devices", pushDevice("bob-phone")},
	} {
		if got := call(t, w.handlerFor(r.fn), w.bob, r.method, r.path, r.body); got.status < 200 || got.status > 299 {
			t.Fatalf("Bob's %s %s = %d %s", r.method, r.path, got.status, got.body)
		}
	}
	bobBefore := w.itemsOf(t, w.bob)
	bobsDevices, err := w.db.PushDevices(t.Context(), w.bob.userID)
	if err != nil || len(bobsDevices) != 1 {
		t.Fatalf("Bob's devices = %v, %v", bobsDevices, err)
	}

	var answers []response
	for _, path := range []string{"/api/me", "/api/identities", "/api/settings/signature", "/api/settings/vacation", "/api/settings/forwarding"} {
		got := call(t, w.reads, w.alice, http.MethodGet, path, "")
		if got.status != http.StatusOK {
			t.Errorf("GET %s as Alice = %d %s", path, got.status, got.body)
		}
		answers = append(answers, got)
	}
	for _, r := range []route{
		{"mailbox", http.MethodPut, "/api/settings/signature", `{"text":"alice-signature"}`},
		{"mailbox", http.MethodPut, "/api/settings/sender-name", `{"name":"alice-name"}`},
		{"mailbox", http.MethodPut, "/api/settings/vacation", `{"enabled":false}`},
		{"mailbox", http.MethodPut, "/api/settings/forwarding", `{"address":"alice-forward@example.info"}`},
		{"mailbox", http.MethodPost, "/api/settings/forwarding/verify", `{"code":"000000"}`},
		{"mailbox", http.MethodDelete, "/api/settings/forwarding", ""},
		{"mailbox", http.MethodGet, "/api/settings/notifications", ""},
		{"mailbox", http.MethodPut, "/api/settings/notifications", `{"hideSubject":true}`},
		{"mailbox", http.MethodPost, "/api/settings/notifications/devices", pushDevice("alice-phone")},
		{"mailbox", http.MethodDelete, "/api/settings/notifications/devices/" + bobsDevices[0].ID, ""},
	} {
		answers = append(answers, call(t, w.handlerFor(r.fn), w.alice, r.method, r.path, r.body))
	}
	if bobAfter := w.itemsOf(t, w.bob); !reflect.DeepEqual(bobBefore, bobAfter) {
		t.Error("Alice's settings changed Bob's")
	}
	if left, err := w.db.PushDevices(t.Context(), w.bob.userID); err != nil || !reflect.DeepEqual(left, bobsDevices) {
		t.Errorf("Alice changed Bob's devices to %v, %v", left, err)
	}
	w.noneOfBobs(t, answers...)
}

// pushDevice is a browser that asks to be told of new mail.
func pushDevice(name string) string {
	return fmt.Sprintf(`{"endpoint":"https://web.push.apple.com/%s","name":%q,
		"p256dh":"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4","auth":"BTBZMqHH6r4Tts7J_aSIgg"}`, name, name)
}

// bobsUpload puts a file in Bob's uploads and returns its ID.
func (w mailWorld) bobsUpload() string {
	id := w.newID()
	w.bucket.put(outbound.UploadKey(w.bob.userID, id), []byte("bob-upload"))
	return id
}

// TestTenantIsolation_SendsAndDraftsUseOnlyTheCallersAddressesAndFiles:
// Alice cannot send as Bob, attach Bob's upload, forward Bob's message, or
// replace Bob's draft.
func TestTenantIsolation_SendsAndDraftsUseOnlyTheCallersAddressesAndFiles(t *testing.T) {
	w := newMailWorld(t)
	bobsDraft := call(t, w.mailbox, w.bob, http.MethodPost, "/api/drafts",
		`{"from":{"address":"`+w.bob.email+`"},"subject":"bob-draft"}`)
	if bobsDraft.status != http.StatusOK && bobsDraft.status != http.StatusCreated {
		t.Fatalf("Bob's draft = %d %s", bobsDraft.status, bobsDraft.body)
	}
	bobBefore := w.itemsOf(t, w.bob)
	upload := w.bobsUpload()
	to := `"to":[{"address":"someone@example.info"}]`
	asAlice := `"from":{"address":"` + w.alice.email + `"}`

	attachBobs := `"attachments":[{"uploadId":"` + upload + `","filename":"f.txt","contentType":"text/plain"}]`
	forwardBobs := fmt.Sprintf(`"forward":{"folder":"inbox","uid":%d,"parts":["2"]}`, w.bobsOnly)
	var answers []response
	for _, c := range []struct {
		route
		code string
	}{
		{route{"submit", http.MethodPost, "/api/send", `{"from":{"address":"` + w.bob.email + `"},` + to + `,"subject":"spoof"}`}, "sender_not_allowed"},
		{route{"submit", http.MethodPost, "/api/send", `{` + asAlice + `,` + to + `,"subject":"x",` + attachBobs + `}`}, "attachment_gone"},
		{route{"submit", http.MethodPost, "/api/send", `{` + asAlice + `,` + to + `,"subject":"x",` + forwardBobs + `}`}, "attachment_gone"},
		{route{"mailbox", http.MethodPost, "/api/drafts", `{"from":{"address":"` + w.bob.email + `"},"subject":"spoof"}`}, "sender_not_allowed"},
		{route{"mailbox", http.MethodPost, "/api/drafts", `{` + asAlice + `,"subject":"x",` + attachBobs + `}`}, "attachment_gone"},
		{route{"mailbox", http.MethodPost, "/api/drafts", fmt.Sprintf(`{%s,"subject":"x","replaces":%d}`, asAlice, w.bobsOnly+1)}, "not_found"},
	} {
		got := call(t, w.handlerFor(c.fn), w.alice, c.method, c.path, c.body)
		if got.errorCode() != c.code {
			t.Errorf("%s %s %s as Alice = %d %s, want %s", c.method, c.path, c.body, got.status, got.body, c.code)
		}
		answers = append(answers, got)
	}
	if jobs, _ := w.outbox.queued(); len(jobs) != 0 {
		t.Errorf("refused sends were queued: %+v", jobs)
	}

	if bobAfter := w.itemsOf(t, w.bob); !reflect.DeepEqual(bobBefore, bobAfter) {
		t.Error("Alice's sends and drafts changed Bob's mailbox")
	}

	// Her own forward of the shared UID attaches her file, not Bob's.
	own := call(t, w.submit, w.alice, http.MethodPost, "/api/send",
		fmt.Sprintf(`{%s,%s,"subject":"fwd","forward":{"folder":"inbox","uid":%d,"parts":["2"]}}`, asAlice, to, w.shared))
	if own.status != http.StatusAccepted {
		t.Fatalf("Alice's forward of her own message = %d %s", own.status, own.body)
	}
	if _, raws := w.outbox.queued(); len(raws) != 1 || !strings.Contains(string(raws[0]), "alice-one") || strings.Contains(string(raws[0]), "bob-") {
		t.Errorf("the forward carries the wrong file: %q", raws)
	}
	w.noneOfBobs(t, answers...)
}

// TestTenantIsolation_UploadsGoUnderTheCallersOwnPrefix: the signed PUT
// names a key in the caller's own uploads.
func TestTenantIsolation_UploadsGoUnderTheCallersOwnPrefix(t *testing.T) {
	w := newWorld(t)
	got := call(t, w.submit, w.alice, http.MethodPost, "/api/uploads", `{"filename":"a.txt","contentType":"text/plain","size":5}`)
	if got.status < 200 || got.status > 299 || !strings.Contains(got.body, outbound.UploadPrefix+w.alice.userID+"/") {
		t.Errorf("Alice's upload = %d %s; want a key under her own prefix", got.status, got.body)
	}
}
