package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailimport"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
)

// PutJSON, with Put, implements mailimport.Objects.
func (b *bucket) PutJSON(_ context.Context, key string, v any) error {
	body, err := json.Marshal(v)
	b.put(key, body)
	return err
}

// importFor runs an import as mailctl does and returns how many messages it
// stored.
func (w *world) importFor(t *testing.T, p person, root string) int {
	t.Helper()
	ctx := context.Background()
	export, err := mailimport.Open(ctx, root)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = export.Close() }()
	plan, err := export.Plan(p.userID, nil)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	state, err := w.db.ImportState(ctx, p.userID, plan.IDs())
	if err != nil {
		t.Fatalf("ImportState: %v", err)
	}
	result, err := mailimport.Importer{Mailbox: w.db, Objects: w.bucket}.Run(ctx, p.userID, plan.Without(state.Imported))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return result.Stored
}

func writeExport(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// answer decodes the data of an answer that must be 200.
func answer[T any](t *testing.T, got response) T {
	t.Helper()
	var env struct {
		Data T `json:"data"`
	}
	if got.status != http.StatusOK || json.Unmarshal([]byte(got.body), &env) != nil {
		t.Fatalf("answer = %d %s", got.status, got.body)
	}
	return env.Data
}

type listed struct {
	UID          int64    `json:"uid"`
	Subject      string   `json:"subject"`
	InternalDate string   `json:"internalDate"`
	Flags        []string `json:"flags"`
}

func list(t *testing.T, w *world, p person, folder string) []listed {
	t.Helper()
	return answer[[]listed](t, call(t, w.reads, p, http.MethodGet, "/api/folders/"+folder+"/messages", ""))
}

// TestImport_TheWebmailTreatsImportedMailAsItsOwn: mail of another host
// (#163) is listed by date, opens, downloads, moves and is edited as any
// other, and does not come back when the import runs again.
func TestImport_TheWebmailTreatsImportedMailAsItsOwn(t *testing.T) {
	w := newWorld(t)
	const separator = "From - Sat Jan 03 01:05:34 2026\n"
	dated := func(subject, date string) string {
		return strings.Replace(string(raw(w.alice.email, subject)), "MIME-Version", "Date: "+date+"\r\nMIME-Version", 1)
	}
	root := t.TempDir()
	writeExport(t, root, map[string]string{
		"Inbox": separator + "X-Mozilla-Status: 0000\n" + dated("second", "Tue, 7 May 2024 07:08:09 +0000") + "\n" +
			separator + "X-Mozilla-Status: 0005\n" + dated("first", "Mon, 6 May 2024 07:08:09 +0000") + "\n",
		"Clients": separator + dated("order", "Mon, 6 May 2024 07:08:09 +0000"),
		"Drafts":  separator + "From: " + w.alice.email + "\nSubject: unfinished\n\nDear",
	})

	if got := w.importFor(t, w.alice, root); got != 4 {
		t.Fatalf("imported %d, want 4", got)
	}

	inbox := list(t, w, w.alice, "inbox")
	if len(inbox) != 2 || inbox[0].Subject != "second" || inbox[1].Subject != "first" || inbox[1].InternalDate != "2024-05-06T07:08:09Z" {
		t.Fatalf("inbox = %+v, want the newest first with its own date", inbox)
	}
	if len(inbox[0].Flags) != 0 || strings.Join(inbox[1].Flags, " ") != `\Flagged \Seen` {
		t.Errorf("flags = %v and %v", inbox[0].Flags, inbox[1].Flags)
	}
	clients := ""
	for _, f := range answer[[]struct{ ID, Name, Role string }](t, call(t, w.reads, w.alice, http.MethodGet, "/api/folders", "")) {
		if f.Name == "Clients" && f.Role == "" {
			clients = f.ID
		}
	}
	if clients == "" || len(list(t, w, w.alice, clients)) != 1 {
		t.Errorf("the folder Clients (%q) does not have its message", clients)
	}

	path := fmt.Sprintf("/api/messages/inbox/%d", inbox[1].UID)
	opened := answer[struct {
		Body mailparse.Message `json:"body"`
	}](t, call(t, w.reads, w.alice, http.MethodGet, path, ""))
	if len(opened.Body.Attachments) != 1 || opened.Body.Attachments[0].Filename != "first.txt" {
		t.Errorf("opened = %+v, want its attachment", opened)
	}
	for _, r := range []route{{"reads", http.MethodGet, path + "/raw", ""}, {"reads", http.MethodGet, path + "/parts/2", ""}} {
		if got := call(t, w.reads, w.alice, r.method, r.path, ""); got.status >= http.StatusBadRequest {
			t.Errorf("%s = %d %s", r.path, got.status, got.body)
		}
	}

	draft := list(t, w, w.alice, "drafts")[0]
	saved := call(t, w.mailbox, w.alice, http.MethodPost, "/api/drafts",
		fmt.Sprintf(`{"from":{"address":%q},"subject":"finished","replaces":%d}`, w.alice.email, draft.UID))
	if drafts := list(t, w, w.alice, "drafts"); saved.status >= http.StatusBadRequest || len(drafts) != 1 || drafts[0].Subject != "finished" {
		t.Errorf("save over the imported draft = %d %s, drafts %+v", saved.status, saved.body, drafts)
	}
	if got := call(t, w.mailbox, w.alice, http.MethodPost, path+"/move", `{"folder":"trash"}`); got.status >= http.StatusBadRequest {
		t.Errorf("move = %d %s", got.status, got.body)
	}

	// A later export: one message was read since, and one is new.
	writeExport(t, root, map[string]string{
		"Inbox": separator + "X-Mozilla-Status: 0001\n" + dated("second", "Tue, 7 May 2024 07:08:09 +0000") + "\n" +
			separator + "X-Mozilla-Status: 0005\n" + dated("first", "Mon, 6 May 2024 07:08:09 +0000") + "\n" +
			separator + "X-Mozilla-Status: 0000\n" + dated("late", "Wed, 8 May 2024 07:08:09 +0000") + "\n",
	})
	if got := w.importFor(t, w.alice, root); got != 1 {
		t.Errorf("the second import stored %d messages, want only the late one", got)
	}
	if inbox := list(t, w, w.alice, "inbox"); len(inbox) != 2 || inbox[0].Subject != "late" || inbox[1].Subject != "second" {
		t.Errorf("inbox = %+v; a message that was moved away must not come back", inbox)
	}
	if got := w.importFor(t, w.bob, root); got != 4+1 {
		t.Errorf("Bob's own import stored %d messages, want all 5", got)
	}
}
