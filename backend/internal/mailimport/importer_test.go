package mailimport

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeMailbox keeps deliveries in the order they came.
type fakeMailbox struct {
	delivered []store.Delivery
	folders   map[string]string
	fail      map[string]error // by subject
	before    func()
}

func (f *fakeMailbox) EnsureFolder(_ context.Context, _, id, name string) error {
	if f.folders == nil {
		f.folders = map[string]string{}
	}
	f.folders[id] = name
	return nil
}

func (f *fakeMailbox) Deliver(_ context.Context, d store.Delivery) (store.Delivered, error) {
	if f.before != nil {
		f.before()
	}
	if err := f.fail[d.Message.Subject]; err != nil {
		return store.Delivered{}, err
	}
	f.delivered = append(f.delivered, d)
	return store.Delivered{UID: int64(len(f.delivered))}, nil
}

func (f *fakeMailbox) subjects() []string {
	var out []string
	for _, d := range f.delivered {
		out = append(out, d.Message.Subject)
	}
	return out
}

type fakeObjects struct {
	mu   sync.Mutex
	raw  map[string]string
	json map[string]*mailparse.Message
	err  error
}

func (f *fakeObjects) Put(_ context.Context, key string, body []byte, contentType string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if contentType != "message/rfc822" {
		return errors.New("content type " + contentType)
	}
	f.raw[key] = string(body)
	return f.err
}

func (f *fakeObjects) PutJSON(_ context.Context, key string, v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.json[key], _ = v.(*mailparse.Message)
	return nil
}

func newObjects() *fakeObjects {
	return &fakeObjects{raw: map[string]string{}, json: map[string]*mailparse.Message{}}
}

func TestRun_StoresEveryMessageOldestFirst(t *testing.T) {
	var messages, want []string
	for i := range 40 { // more than it uploads at a time, newest first in the file
		day := 40 - i
		messages = append(messages, message(fmt.Sprintf("m%02d", day), fmt.Sprintf("%02d %s 2024 00:00:00 +0000", (day-1)%28+1, []string{"Jan", "Feb"}[(day-1)/28])))
		want = append(want, fmt.Sprintf("m%02d", i+1))
	}
	p := planned(t, open(t, exported(t, map[string]string{"Inbox": mbox(messages...)})), nil)
	box, objects := &fakeMailbox{}, newObjects()
	var progress []int

	result, err := Importer{Mailbox: box, Objects: objects, Progress: func(done int) { progress = append(progress, done) }}.Run(context.Background(), "user-1", p)

	if err != nil || result.Stored != 40 || result.Unreadable != 0 {
		t.Fatalf("Run = %+v, %v", result, err)
	}
	if got := box.subjects(); !slices.Equal(got, want) {
		t.Errorf("order = %v", got)
	}
	first := box.delivered[0]
	id := p.Messages[0].ID
	if first.UserID != "user-1" || first.SESMessageID != id || first.BlobKey != "inbound/"+id || !first.Imported || !first.Seen || first.Draft {
		t.Errorf("delivery = %+v", first)
	}
	if raw := objects.raw["inbound/"+id]; int64(len(raw)) != first.Size || !strings.HasPrefix(raw, "Subject: m01\r\n") {
		t.Errorf("raw = %q, size %d", raw, first.Size)
	}
	if parsed := objects.json["parsed/"+id+".json"]; parsed == nil || parsed.Text == "" {
		t.Errorf("parsed = %+v", parsed)
	}
	if len(progress) != 40 || progress[39] != 40 {
		t.Errorf("progress = %v", progress)
	}
}

func TestRun_KeepsFoldersDraftsAndStars(t *testing.T) {
	p := planned(t, open(t, exported(t, map[string]string{
		"Clients": mbox(message("client", anyDay)),
		"Drafts":  mbox("Message-ID: <d@example.com>\nBcc: hidden@example.com\n" + message("draft", anyDay)),
		"Inbox":   mbox("X-Mozilla-Status: 0004\n" + message("star", anyDay)),
	})), nil)
	box := &fakeMailbox{}

	if _, err := (Importer{Mailbox: box, Objects: newObjects()}).Run(context.Background(), "user-1", p); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, d := range box.delivered {
		switch d.Message.Subject {
		case "client":
			if box.folders[string(d.Folder)] != "Clients" || len(box.folders) != 1 {
				t.Errorf("folders = %v, message in %q", box.folders, d.Folder)
			}
		case "draft":
			// A draft has no place in a thread, and keeps its Bcc (drafts).
			if !d.Draft || !d.Seen || d.Folder != store.DraftsFolder || d.Message.MessageID != "" || len(d.Message.Bcc) != 1 {
				t.Errorf("draft = %+v", d)
			}
		case "star":
			if d.Seen || !d.Flagged {
				t.Errorf("starred unread message = %+v", d)
			}
		}
	}
}

func TestRun_KeepsAMessageItCannotParse(t *testing.T) {
	p := planned(t, open(t, exported(t, map[string]string{"Inbox": mbox("Subject: =?utf-8?q?Broken_=E2=9C=93?=\nX-Big: " + strings.Repeat("a", 300<<10) + "\n\nbody")})), nil)
	box, objects := &fakeMailbox{}, newObjects()

	result, err := Importer{Mailbox: box, Objects: objects}.Run(context.Background(), "user-1", p)

	if err != nil || result.Stored != 1 || result.Unreadable != 1 {
		t.Fatalf("Run = %+v, %v", result, err)
	}
	if got := box.delivered[0].Message; got.Subject != "Broken ✓" || len(got.Warnings) != 1 {
		t.Errorf("placeholder = %+v", got)
	}
	if len(objects.raw) != 1 {
		t.Error("the raw message was not kept")
	}
}

func TestRun_StopsAtTheFirstFailure(t *testing.T) {
	root := exported(t, map[string]string{"Inbox": mbox(
		message("1", "01 Jan 2024 00:00:00 +0000"), message("2", "02 Jan 2024 00:00:00 +0000"), message("3", "03 Jan 2024 00:00:00 +0000"))})
	e := open(t, root)
	p := planned(t, e, nil)

	full := &fakeMailbox{fail: map[string]error{"2": store.ErrQuotaExceeded}}
	result, err := Importer{Mailbox: full, Objects: newObjects()}.Run(context.Background(), "user-1", p)
	if !errors.Is(err, store.ErrQuotaExceeded) || result.Stored != 1 || len(full.delivered) != 1 {
		t.Errorf("full mailbox: %+v, %v after %v; nothing may follow the failure", result, err, full.subjects())
	}

	objects := newObjects()
	objects.err = errors.New("no bucket")
	box := &fakeMailbox{}
	if _, err := (Importer{Mailbox: box, Objects: objects}).Run(context.Background(), "user-1", p); err == nil || len(box.delivered) != 0 {
		t.Errorf("failed upload: %v after %v; a message without its file must not be listed", err, box.subjects())
	}

	done, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Importer{Mailbox: box, Objects: newObjects()}).Run(done, "user-1", p); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}

	if err := os.WriteFile(filepath.Join(root, "Inbox"), []byte(mbox(message("other", anyDay))), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Importer{Mailbox: box, Objects: newObjects()}).Run(context.Background(), "user-1", p); !errors.Is(err, errChanged) {
		t.Errorf("changed file: %v, want errChanged", err)
	}
}

func TestRun_HoldsFewLargeMessagesAtATime(t *testing.T) {
	var messages []string
	for i := range 6 {
		messages = append(messages, message(fmt.Sprint(i), anyDay)+strings.Repeat("\n"+strings.Repeat("x", 99), 1000))
	}
	p := planned(t, open(t, exported(t, map[string]string{"Inbox": mbox(messages...)})), nil)
	box, objects := &fakeMailbox{}, newObjects()
	most := 0
	box.before = func() {
		objects.mu.Lock()
		defer objects.mu.Unlock()
		most = max(most, len(objects.raw)-len(box.delivered))
	}

	result, err := Importer{Mailbox: box, Objects: objects, maxAhead: 250_000}.Run(context.Background(), "user-1", p)

	if err != nil || result.Stored != 6 || most > 2 {
		t.Errorf("Run = %+v, %v, with %d messages at a time, want at most 2", result, err, most)
	}
	if _, err := (Importer{Mailbox: box, Objects: objects, maxAhead: 10}).Run(context.Background(), "user-1", p); err != nil {
		t.Errorf("a message above the limit: %v, want it alone", err)
	}
}
