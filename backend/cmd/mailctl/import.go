package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailimport"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// progressEvery is how many messages lie between two lines of progress.
	progressEvery = 100
	// maxShown bounds each list of what is left out.
	maxShown    = 20
	importUsage = `mailctl import [--yes] [--folder "Name in the export=inbox"]... alice@example.com <export>`
)

var errNoSpace = errors.New("the mailbox has too little space")

// importStore is the part of the store an import uses.
type importStore interface {
	mailimport.Mailbox
	ImportState(ctx context.Context, userID string, ids []string) (store.ImportState, error)
	RecordImport(ctx context.Context, by store.Actor, email string, messages int, bytes int64) error
}

// folderNames collects --folder "Name in the export=folder here".
type folderNames map[string]string

func (f folderNames) String() string { return "" }

func (f folderNames) Set(value string) error {
	at := strings.LastIndexByte(value, '=') // the name in the export may have one
	if at <= 0 || at == len(value)-1 {
		return errors.New(`want "Name in the export=inbox"`)
	}
	f[value[:at]] = value[at+1:]
	return nil
}

// importMail shows what an export holds and where it would go, and with
// --yes puts it in the mailbox. It prints folder names and counts, never
// what a message says.
func importMail(ctx context.Context, svc services, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	write := fs.Bool("yes", false, "import the mail; without it, only show what would happen")
	names := folderNames{}
	fs.Var(names, "folder", `put a folder of the export in a system folder: "Name in the export=inbox" (repeatable)`)
	if err := fs.Parse(args); err != nil || fs.NArg() != 2 {
		return fmt.Errorf("usage, with the options first: %s", importUsage)
	}
	email := normalize(fs.Arg(0))
	entry, err := svc.store.GetAddress(ctx, email)
	if err != nil {
		return err
	}
	if entry == nil || entry.Type != routing.AddressUser {
		return fmt.Errorf("%s is not a mailbox; create it with `mailctl user add`", email)
	}
	export, err := mailimport.Open(ctx, fs.Arg(1))
	if err != nil {
		return err
	}
	defer func() { _ = export.Close() }()
	plan, err := export.Plan(entry.UserID, names)
	if err != nil {
		return err
	}
	state, err := svc.imports.ImportState(ctx, entry.UserID, plan.IDs())
	if err != nil {
		return err
	}
	left := plan.Without(state.Imported)
	if err := printPlan(out, email, export, left); err != nil {
		return err
	}
	if len(left.Messages) == 0 {
		_, err := fmt.Fprintln(out, "Everything was imported before.")
		return err
	}
	space := checkSpace(state, left.Size())
	if !*write {
		if space != nil {
			if _, err := fmt.Fprintf(out, "It does not fit yet: %v.\n", space); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintln(out, "Nothing was written. Run the command again with --yes to import.")
		return err
	}
	if space != nil {
		return space
	}
	objects, err := svc.objects(ctx)
	if err != nil {
		return err
	}
	if err := svc.imports.RecordImport(ctx, operator, email, len(left.Messages), left.Size()); err != nil {
		return err
	}
	importer := mailimport.Importer{Mailbox: svc.imports, Objects: objects, Progress: func(done int) {
		if done%progressEvery == 0 {
			_, _ = fmt.Fprintf(out, "%d of %d\n", done, len(left.Messages))
		}
	}}
	result, err := importer.Run(ctx, entry.UserID, left)
	if err != nil {
		return fmt.Errorf("stopped after %d of %d messages; run the command again to go on: %w", result.Stored, len(left.Messages), err)
	}
	_, err = fmt.Fprintf(out, "Imported %s into %s.\n", count(result.Stored, "message"), email)
	if err == nil && result.Unreadable > 0 {
		_, err = fmt.Fprintf(out, "%s could not be displayed: the mailbox has a placeholder with the original to download.\n", count(result.Unreadable, "message"))
	}
	return err
}

// checkSpace fails when the mail does not fit, and says what quota it takes.
func checkSpace(state store.ImportState, need int64) error {
	if state.QuotaBytes == 0 || state.UsedBytes+need <= state.QuotaBytes {
		return nil
	}
	return fmt.Errorf("%w: it uses %s of its %s and the mail needs %s more; a super admin can set a larger quota in the webmail",
		errNoSpace, size(state.UsedBytes), size(state.QuotaBytes), size(need))
}

func printPlan(out io.Writer, email string, e *mailimport.Export, p mailimport.Plan) error {
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(table, "FOLDER IN THE EXPORT\tGOES TO\tMESSAGES\tNEW\tUNREAD\tSIZE\n")
	for _, f := range p.Folders {
		to := f.Name
		if f.Own {
			to += " (new folder)"
		}
		_, _ = fmt.Fprintf(table, "%s\t%s\t%d\t%d\t%d\t%s\n", f.From, to, f.Messages, f.New, f.Unread, size(f.Size))
	}
	if err := table.Flush(); err != nil {
		return err
	}
	lines := []string{"", fmt.Sprintf("To import into %s: %s, %s.", email, count(len(p.Messages), "message"), size(p.Size()))}
	for _, note := range []struct {
		n    int
		text string
	}{
		{p.Repeated, "in the same folder twice: imported once"},
		{e.Expunged, "deleted in the mail program: left out"},
	} {
		if note.n > 0 {
			lines = append(lines, fmt.Sprintf("%s %s.", count(note.n, "message"), note.text))
		}
	}
	if e.Doubtful > 0 {
		lines = append(lines, fmt.Sprintf("WARNING: %s may begin a message, but without a date. What follows is imported as part of the message before it.", count(e.Doubtful, "line")))
	}
	if n := len(e.TooLarge); n > 0 {
		lines = append(lines, fmt.Sprintf("WARNING: %s too large, left out:", count(n, "message")))
		for _, m := range e.TooLarge[:min(n, maxShown)] {
			lines = append(lines, fmt.Sprintf("  %s in %s", size(m.Size), m.Folder))
		}
	}
	if n := len(e.Ignored); n > 0 {
		lines = append(lines, fmt.Sprintf("%s without mail it can read:", count(n, "file")))
		for _, name := range e.Ignored[:min(n, maxShown)] {
			lines = append(lines, fmt.Sprintf("  %q", name))
		}
	}
	_, err := fmt.Fprintln(out, strings.Join(lines, "\n"))
	return err
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// size rounds up to whole KB, so that no mail is never 0 KB.
func size(bytes int64) string {
	switch {
	case bytes >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30))
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
	default:
		return fmt.Sprintf("%d KB", (bytes+1023)>>10)
	}
}

// callerAPI is the STS call that tells the account.
type callerAPI interface {
	GetCallerIdentity(ctx context.Context, in *sts.GetCallerIdentityInput, opts ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error)
}

// mailBucket is the mail store's name (mailStoreBucketName in infra/lib/names.ts).
func mailBucket(ctx context.Context, caller callerAPI) (string, error) {
	if name := os.Getenv("BUCKET_NAME"); name != "" {
		return name, nil
	}
	out, err := caller.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", fmt.Errorf("read the account for the bucket name: %w", err)
	}
	return fmt.Sprintf("aws-serverless-mail-store-%s-%s", aws.ToString(out.Account), defaultRegion), nil
}
