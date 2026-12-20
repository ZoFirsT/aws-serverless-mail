package mailimport

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const separatorLine = "From - Sat Jan 03 01:05:34 2026\n"

func mbox(messages ...string) string {
	var b strings.Builder
	for _, m := range messages {
		b.WriteString(separatorLine + m + "\n\n")
	}
	return b.String()
}

func message(subject, date string) string {
	return "Subject: " + subject + "\nDate: " + date + "\n\nbody of " + subject
}

// exported writes files under a new folder and returns its path.
func exported(t *testing.T, files map[string]string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "export")
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func open(t *testing.T, path string) *Export {
	t.Helper()
	e, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })
	return e
}

func planned(t *testing.T, e *Export, names map[string]string) Plan {
	t.Helper()
	p, err := e.Plan("user-1", names)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	return p
}

// folders lists "name in the export -> name here (messages)".
func folders(p Plan) []string {
	var out []string
	for _, f := range p.Folders {
		out = append(out, f.From+" -> "+f.Name+" "+strings.Repeat("*", f.Messages))
	}
	return out
}

const anyDay = "Mon, 6 May 2024 07:08:09 +0000"

func TestPlan_FindsTheFoldersOfEveryKindOfExport(t *testing.T) {
	one := func(n string) string { return message(n, anyDay) }
	for name, tc := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"Thunderbird, structured": {
			files: map[string]string{
				"Inbox": mbox(one("1"), one("2")), "Inbox.msf": "// <!-- <mdb:mork", "Sent Items": mbox(one("3")), "Drafts": "",
				"Clients": mbox(one("4")), "Clients.sbd/2025": mbox(one("5")), "Inbox.sbd/Sent": mbox(one("6")), "Inbox.sbd/Team": mbox(one("7")),
			},
			want: []string{"Clients -> Clients *", "Clients/2025 -> Clients/2025 *", "Inbox -> Inbox **", "Inbox/Sent -> Sent *", "Inbox/Team -> Team *", "Sent Items -> Sent *"},
		},
		"one account inside": {
			files: map[string]string{"GoodHost.sbd/INBOX": mbox(one("1")), "GoodHost.sbd/Junk E-mail": mbox(one("2")), "GoodHost": ""},
			want:  []string{"INBOX -> Inbox *", "Junk E-mail -> Junk *"},
		},
		"folders of eml files": {
			files: map[string]string{"Inbox/1.eml": one("1"), "Inbox/2.EML": one("2"), "Deleted Items/a.eml": one("3"), "Inbox/index.html": "<html>"},
			want:  []string{"Deleted Items -> Trash *", "Inbox -> Inbox **"},
		},
		"Apple Mail": {
			files: map[string]string{"Archive.mbox/mbox": mbox(one("1")), "Archive.mbox/table_of_contents": "x", "Sent Messages.mbox/mbox": mbox(one("2"))},
			want:  []string{"Archive -> Archive *", "Sent Messages -> Sent *"},
		},
		"readpst": {
			files: map[string]string{"Top/Inbox/mbox": mbox(one("1")), "Top/Drafts/mbox": mbox(one("2"))},
			want:  []string{"Drafts -> Drafts *", "Inbox -> Inbox *"},
		},
	} {
		if got := folders(planned(t, open(t, exported(t, tc.files)), nil)); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}
}

func TestPlan_ReadsOneFileOrOneFolder(t *testing.T) {
	root := exported(t, map[string]string{"Inbox.mbox": mbox(message("1", anyDay)), "Sent/1.eml": message("2", anyDay)})

	for path, want := range map[string]string{"Inbox.mbox": "Inbox -> Inbox *", "Sent": "Sent -> Sent *", "Sent/1.eml": "Sent -> Sent *"} {
		if got := folders(planned(t, open(t, filepath.Join(root, path)), nil)); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

func TestPlan_TheOperatorNamesAFolder(t *testing.T) {
	e := open(t, exported(t, map[string]string{"กล่องจดหมายเข้า": mbox(message("1", anyDay)), "Old": mbox(message("2", anyDay))}))

	got := folders(planned(t, e, map[string]string{"กล่องจดหมายเข้า": "inbox", "OLD": "archive"}))

	if want := []string{"Old -> Archive *", "กล่องจดหมายเข้า -> Inbox *"}; !slices.Equal(got, want) {
		t.Errorf("folders = %q, want %q", got, want)
	}
	for name, names := range map[string]map[string]string{
		"no such folder here":      {"Old": "attic"},
		"no such folder in export": {"Older": "archive"},
	} {
		if _, err := e.Plan("user-1", names); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestPlan_OldestFirstWithTheirState(t *testing.T) {
	e := open(t, exported(t, map[string]string{
		"Inbox": separatorLine + "X-Mozilla-Status: 0000\n" + message("newest", "Wed, 8 May 2024 00:00:00 +0000") + "\n\n" +
			separatorLine + "X-Mozilla-Status: 0005\n" + message("oldest", "Mon, 6 May 2024 00:00:00 +0000") + "\n\n" +
			separatorLine + "X-Mozilla-Status: 0009\n" + message("deleted", anyDay) + "\n\n" +
			separatorLine + "Subject: no date\n\nx\n",
		"Sent": mbox(message("between", "Tue, 7 May 2024 00:00:00 +0000")),
	}))

	p := planned(t, e, nil)

	var dates []string
	for _, m := range p.Messages {
		dates = append(dates, m.Date.Format(time.DateOnly))
	}
	// Without a date of its own a message has its separator's.
	if want := []string{"2024-05-06", "2024-05-07", "2024-05-08", "2026-01-03"}; !slices.Equal(dates, want) {
		t.Errorf("dates = %v, want %v", dates, want)
	}
	if oldest := p.Messages[0]; !oldest.Seen || !oldest.Flagged || p.Messages[2].Seen {
		t.Errorf("state was lost: %+v", p.Messages)
	}
	if e.Expunged != 1 || p.Folders[0].Unread != 1 || p.Size() <= 0 {
		t.Errorf("expunged = %d, unread = %d, size = %d", e.Expunged, p.Folders[0].Unread, p.Size())
	}
}

// The ID is what keeps a second import from storing a message again.
func TestPlan_AnIDIsACopyOfAMessageInAMailbox(t *testing.T) {
	same := message("same", anyDay)
	ids := func(userID string, files map[string]string) []string {
		p, err := open(t, exported(t, files)).Plan(userID, nil)
		if err != nil {
			t.Fatal(err)
		}
		return p.IDs()
	}
	first := planned(t, open(t, exported(t, map[string]string{"Inbox": mbox(same, same), "Work": mbox(same)})), nil)
	if len(first.Messages) != 2 || first.Repeated != 1 || first.Messages[0].ID == first.Messages[1].ID {
		t.Fatalf("messages = %+v, repeated %d; want one in each folder and the repeated one counted", first.Messages, first.Repeated)
	}

	for name, files := range map[string]map[string]string{
		"read since, in another format": {"INBOX/7.eml": "X-Mozilla-Status: 0001\r\n" + same},
		"moved at the old host":         {"Archive": mbox(same)},
		"only a part of the folders":    {"Work": mbox(same)},
		"both, in renamed folders":      {"Clients.sbd/2025": mbox(same), "Clients.sbd/2026": mbox(same)},
	} {
		for _, id := range ids("user-1", files) {
			if !slices.Contains(first.IDs(), id) {
				t.Errorf("%s: would be imported again", name)
			}
		}
	}
	if later := ids("user-1", map[string]string{"Inbox": mbox(same), "Work": mbox(same), "Third": mbox(same)}); len(later) != 3 || slices.Contains(first.IDs(), later[2]) {
		t.Errorf("a third copy has the IDs %v of %v", later, first.IDs())
	}
	if other := ids("user-2", map[string]string{"Inbox": mbox(same)}); slices.Contains(first.IDs(), other[0]) {
		t.Error("two mailboxes share an ID")
	}
}

func TestPlan_WithoutWhatWasImported(t *testing.T) {
	p := planned(t, open(t, exported(t, map[string]string{"Inbox": mbox(message("1", anyDay), message("2", anyDay))})), nil)

	left := p.Without(map[string]bool{p.Messages[0].ID: true})

	if len(left.Messages) != 1 || left.Messages[0].ID != p.Messages[1].ID || len(p.Messages) != 2 {
		t.Errorf("left = %+v of %+v", left.Messages, p.Messages)
	}
	if left.Folders[0].Messages != 2 || left.Folders[0].New != 1 {
		t.Errorf("folder = %+v, want 1 new of 2", left.Folders[0])
	}
}

func TestOpen_NamesWhatItCannotRead(t *testing.T) {
	root := exported(t, map[string]string{"Inbox": mbox(message("1", anyDay)), "notes.txt": "hello", "contacts.vcf": "BEGIN:VCARD", ".DS_Store": "x", "Inbox.msf": "x"})
	secret := filepath.Join(t.TempDir(), "secret.eml")
	if err := os.WriteFile(secret, []byte(message("secret", anyDay)), 0o600); err != nil {
		t.Fatal(err)
	}
	// The export comes from someone else: a link in it must not pull in a
	// file of the operator's.
	if err := os.Symlink(secret, filepath.Join(root, "link.eml")); err != nil {
		t.Fatal(err)
	}

	e := open(t, root)

	if want := []string{"contacts.vcf", "link.eml", "notes.txt"}; !slices.Equal(e.Ignored, want) {
		t.Errorf("ignored = %q, want %q", e.Ignored, want)
	}
	if p := planned(t, e, nil); len(p.Messages) != 1 {
		t.Errorf("%d messages, want 1", len(p.Messages))
	}
}

func TestOpen_Fails(t *testing.T) {
	if _, err := Open(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("no error for a missing folder")
	}
	if _, err := Open(context.Background(), exported(t, map[string]string{"a.txt": "x"})); err == nil {
		t.Error("no error for an export without mail")
	}
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(done, exported(t, map[string]string{"Inbox": mbox(message("1", anyDay))})); err == nil {
		t.Error("no error after a cancel")
	}
}

func TestPlan_AFolderNameIsSafeToShow(t *testing.T) {
	e := open(t, exported(t, map[string]string{"Bad\x1b[31m\u202ename": mbox(message("1", anyDay)), strings.Repeat("ก", 80): mbox(message("2", anyDay))}))

	for _, f := range planned(t, e, nil).Folders {
		if strings.ContainsAny(f.Name+f.From, "\x1b\u202e") || f.Name == "" || len([]rune(f.Name)) > maxFolderName {
			t.Errorf("folder = %q from %q", f.Name, f.From)
		}
	}
}

func TestOpen_AnErrorNamesTheFileSafely(t *testing.T) {
	root := exported(t, map[string]string{"in\x1b]0;x\abox": mbox(message("1", anyDay))})
	if err := os.Chmod(filepath.Join(root, "in\x1b]0;x\abox"), 0); err != nil {
		t.Fatal(err)
	}

	_, err := Open(context.Background(), root)

	if err == nil || strings.ContainsAny(err.Error(), "\x1b\a") || !strings.Contains(err.Error(), "box") {
		t.Errorf("error = %q, want the name without its control characters", err)
	}
}

func TestOpen_HasLimits(t *testing.T) {
	root := exported(t, map[string]string{"Inbox": mbox(message("1", anyDay), message("2", anyDay)), "Work": mbox(message("3", anyDay))})
	for name, limit := range map[string]limits{"messages": {messages: 2, folders: 9}, "folders": {messages: 9, folders: 1}} {
		if _, err := openWithin(context.Background(), root, limit); !errors.Is(err, errTooMuch) {
			t.Errorf("%s: %v, want errTooMuch", name, err)
		}
	}
}

func TestOpen_ReportsWhatItLeavesOutAndDoubts(t *testing.T) {
	big := "Subject: big\n\n" + strings.Repeat(strings.Repeat("x", 1<<20)+"\n", maxMessageBytes>>20)
	e := open(t, exported(t, map[string]string{"Inbox": mbox(big, message("1", anyDay)+"\n\nFrom someone\nSubject: hidden")}))

	if len(e.TooLarge) != 1 || e.TooLarge[0].Folder != "Inbox" || e.TooLarge[0].Size <= maxMessageBytes || e.Doubtful != 1 {
		t.Errorf("too large %+v, doubtful %d", e.TooLarge, e.Doubtful)
	}
}
