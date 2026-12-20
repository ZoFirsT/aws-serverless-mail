package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailimport"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeImports is a mailbox that remembers what was imported.
type fakeImports struct {
	state    store.ImportState
	recorded []string
	stored   []store.Delivery
	err      error
}

func (f *fakeImports) ImportState(context.Context, string, []string) (store.ImportState, error) {
	return f.state, f.err
}

func (f *fakeImports) RecordImport(_ context.Context, by store.Actor, email string, messages int, _ int64) error {
	if by != operator || messages == 0 {
		return errors.New("wrong audit entry")
	}
	f.recorded = append(f.recorded, email)
	return nil
}

func (f *fakeImports) EnsureFolder(context.Context, string, string, string) error { return nil }

func (f *fakeImports) Deliver(_ context.Context, d store.Delivery) (store.Delivered, error) {
	f.stored = append(f.stored, d)
	return store.Delivered{}, nil
}

type fakeObjects struct{}

func (fakeObjects) Put(context.Context, string, []byte, string) error { return nil }
func (fakeObjects) PutJSON(context.Context, string, any) error        { return nil }

const separatorLine = "From - Sat Jan 03 01:05:34 2026\n"

// export is a folder with two messages in Inbox, one in Work and one in Big=1.
func export(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range map[string]string{
		"Inbox":     separatorLine + "Subject: secret one\n\nx\n\n" + separatorLine + "X-Mozilla-Status: 0000\nSubject: two\n\nx\n",
		"Work":      separatorLine + "Subject: three\n\nx\n\n" + separatorLine + "X-Mozilla-Status: 0008\nSubject: gone\n\nx\n",
		"Big=1":     separatorLine + "Subject: huge\n\n" + strings.Repeat(strings.Repeat("x", 1<<20)+"\n", 50) + "\n" + separatorLine + "Subject: four\n\nx\n\nFrom someone\nSubject: hidden\n",
		"notes.txt": "x",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func runImport(t *testing.T, imports *fakeImports, args ...string) (string, error) {
	t.Helper()
	s := withDomains("company-a.com")
	s.addresses = []routing.AddressEntry{
		{Email: "alice@company-a.com", Type: routing.AddressUser, UserID: "user-1"},
		{Email: "team@company-a.com", Type: routing.AddressAlias, Targets: []string{"alice@company-a.com"}},
	}
	var out bytes.Buffer
	err := run(context.Background(), append([]string{"import"}, args...), &out, func(context.Context) (services, error) {
		return services{store: s, imports: imports, objects: func(context.Context) (mailimport.Objects, error) { return fakeObjects{}, nil }}, nil
	})
	return out.String(), err
}

func TestImport_OnlyLooksUnlessToldToWrite(t *testing.T) {
	imports := &fakeImports{}

	out, err := runImport(t, imports, "alice@company-a.com", export(t))

	if err != nil || len(imports.stored) != 0 || len(imports.recorded) != 0 {
		t.Fatalf("err %v, stored %d, recorded %v; want nothing written", err, len(imports.stored), imports.recorded)
	}
	for _, want := range []string{"Inbox", "Work (new folder)", "4 messages", "1 message deleted", "1 message too large", "50.0 MB in Big=1", "1 line may begin", "notes.txt", "Nothing was written", "--yes"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret") {
		t.Errorf("output shows a subject:\n%s", out)
	}
}

func TestImport_WritesAndRecordsIt(t *testing.T) {
	imports := &fakeImports{}

	out, err := runImport(t, imports, "--yes", "--folder", "Work=archive", "--folder", "Big=1=junk", "Alice@company-a.com", export(t))

	if err != nil || len(imports.stored) != 4 || len(imports.recorded) != 1 || imports.recorded[0] != "alice@company-a.com" {
		t.Fatalf("err %v, stored %d, recorded %v\n%s", err, len(imports.stored), imports.recorded, out)
	}
	archived := 0
	for _, d := range imports.stored {
		if d.UserID != "user-1" {
			t.Errorf("delivered to %q", d.UserID)
		}
		if d.Folder == "archive" {
			archived++
		}
	}
	if archived != 1 || !strings.Contains(out, "Imported 4 messages") {
		t.Errorf("%d in the archive, want 1\n%s", archived, out)
	}
}

func TestImport_AgainHasNothingToDo(t *testing.T) {
	first := &fakeImports{}
	root := export(t)
	if _, err := runImport(t, first, "--yes", "alice@company-a.com", root); err != nil {
		t.Fatal(err)
	}
	again := &fakeImports{state: store.ImportState{Imported: map[string]bool{}}}
	for _, d := range first.stored {
		again.state.Imported[d.SESMessageID] = true
	}

	out, err := runImport(t, again, "--yes", "alice@company-a.com", root)

	if err != nil || len(again.stored) != 0 || len(again.recorded) != 0 || !strings.Contains(out, "Everything was imported before") {
		t.Errorf("err %v, stored %d, recorded %v\n%s", err, len(again.stored), again.recorded, out)
	}
}

func TestImport_StopsBeforeWritingWhenTheMailboxIsTooSmall(t *testing.T) {
	imports := &fakeImports{state: store.ImportState{UsedBytes: 90, QuotaBytes: 100}}

	out, err := runImport(t, imports, "--yes", "alice@company-a.com", export(t))

	if !errors.Is(err, errNoSpace) || len(imports.stored) != 0 || len(imports.recorded) != 0 {
		t.Errorf("err %v, stored %d\n%s", err, len(imports.stored), out)
	}
	// Looking is always allowed, and says so too.
	if out, err := runImport(t, imports, "alice@company-a.com", export(t)); err != nil || !strings.Contains(out, "quota") {
		t.Errorf("look only: %v\n%s", err, out)
	}
}

func TestImport_Refuses(t *testing.T) {
	root := export(t)
	for name, args := range map[string][]string{
		"no folder":         {"alice@company-a.com"},
		"an alias":          {"team@company-a.com", root},
		"an unknown person": {"bob@company-a.com", root},
		"a missing export":  {"alice@company-a.com", filepath.Join(root, "missing")},
		"a late option":     {"alice@company-a.com", root, "--yes"},
		"a bad folder":      {"--folder", "Work", "alice@company-a.com", root},
		"an unknown target": {"--folder", "Work=attic", "alice@company-a.com", root},
	} {
		if out, err := runImport(t, &fakeImports{}, args...); err == nil {
			t.Errorf("%s: no error\n%s", name, out)
		}
	}
	if _, err := runImport(t, &fakeImports{err: errors.New("no table")}, "alice@company-a.com", root); err == nil {
		t.Error("no error when the table cannot be read")
	}
}

type fakeSTS struct{ err error }

func (f fakeSTS) GetCallerIdentity(context.Context, *sts.GetCallerIdentityInput, ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	return &sts.GetCallerIdentityOutput{Account: aws.String("000000000000")}, f.err
}

func TestMailBucket_IsTheAccountsOwn(t *testing.T) {
	if got, err := mailBucket(context.Background(), fakeSTS{}); err != nil || got != "aws-serverless-mail-store-000000000000-ap-southeast-1" {
		t.Errorf("bucket = %q, %v", got, err)
	}
	if _, err := mailBucket(context.Background(), fakeSTS{err: errors.New("expired")}); err == nil {
		t.Error("no error without a caller")
	}
	t.Setenv("BUCKET_NAME", "other")
	if got, err := mailBucket(context.Background(), fakeSTS{err: errors.New("not asked")}); err != nil || got != "other" {
		t.Errorf("bucket = %q, %v; want the one given", got, err)
	}
}

func TestSize(t *testing.T) {
	for bytes, want := range map[int64]string{0: "0 KB", 1: "1 KB", 900 << 10: "900 KB", 3 << 20: "3.0 MB", 5 << 30: "5.0 GB"} {
		if got := size(bytes); got != want {
			t.Errorf("size(%d) = %q, want %q", bytes, got, want)
		}
	}
}
