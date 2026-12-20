// Package mailimport puts mail exported from another host into a mailbox
// (#163): mbox files, as Thunderbird, Apple Mail and readpst write them, and
// folders of .eml files. Open reads the export, Plan decides what goes where
// without writing anything, and Importer.Run stores it. Running it again
// stores only what is new.
package mailimport

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var (
	errNoMail  = errors.New("mailimport: no mail found there: it reads mbox files and folders of .eml files")
	errTooMuch = errors.New("mailimport: too much for one import; import a part of it at a time")
	errChanged = errors.New("mailimport: a file of the export changed while it was read; run the import again")
)

// limits bound what an import keeps in memory about an export.
type limits struct{ messages, folders int }

var defaultLimits = limits{messages: 500_000, folders: 1_000}

// Export is mail in files. It comes from someone else, so nothing outside
// its folder is read, whatever links it holds.
type Export struct {
	// Ignored are files that hold no mail it can read, by their path.
	Ignored []string
	// TooLarge are the messages above maxMessageBytes, which are left out.
	TooLarge []TooLarge
	// Expunged counts messages the mail program had deleted but not yet
	// removed from its file.
	Expunged int
	// Doubtful counts lines that may begin a message but have no date: what
	// follows them is imported as a part of the message before.
	Doubtful int

	root    *os.Root
	name    string // of the folder, for mail that lies directly in it
	limits  limits
	folders map[string]bool
	found   []found
}

// TooLarge is a message that is left out. Its owner can find it by its size.
type TooLarge struct {
	Folder string
	Size   int64
}

// found is one message of the export.
type found struct {
	folder       []string // the names of the folders it was in, outermost first
	file         string
	offset, size int64 // in the file
	fromMbox     bool
	// What clean made of it: its size, its hash and its state.
	cleanSize     int64
	sum           [sha256.Size]byte
	date          time.Time
	seen, flagged bool
}

// Open looks at every message of an export: one file, or a folder of them.
// Close it after the import.
func Open(ctx context.Context, name string) (*Export, error) {
	return openWithin(ctx, name, defaultLimits)
}

func openWithin(ctx context.Context, name string, most limits) (*Export, error) {
	name, err := filepath.Abs(name)
	if err != nil {
		return nil, fmt.Errorf("mailimport: %w", err)
	}
	if name, err = filepath.EvalSymlinks(name); err != nil {
		return nil, fmt.Errorf("mailimport: %w", err)
	}
	info, err := os.Stat(name)
	if err != nil {
		return nil, fmt.Errorf("mailimport: %w", err)
	}
	folder, start := name, "."
	if !info.IsDir() {
		folder, start = filepath.Split(name)
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, fmt.Errorf("mailimport: %w", err)
	}
	e := &Export{root: root, name: folderName(filepath.Base(folder)), limits: most, folders: map[string]bool{}}
	if err := e.read(ctx, start); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return e, nil
}

// Close releases the export's folder.
func (e *Export) Close() error { return e.root.Close() }

func (e *Export) read(ctx context.Context, start string) error {
	err := fs.WalkDir(e.root.FS(), start, func(file string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return fileError(file, err)
		case ctx.Err() != nil:
			return ctx.Err()
		case entry.IsDir() || housekeeping(entry.Name()):
			return nil
		case !entry.Type().IsRegular():
			e.Ignored = append(e.Ignored, file)
			return nil
		}
		if err := e.readFile(ctx, file); err != nil {
			return fileError(file, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(e.found) == 0 {
		return errNoMail
	}
	return nil
}

// fileError names the file of an error in quotes: whoever made the export
// chose the name, and it may hold control characters for the terminal.
func fileError(file string, err error) error {
	var inFile *fs.PathError
	if errors.As(err, &inFile) {
		err = inFile.Err
	}
	return fmt.Errorf("mailimport: read %q: %w", file, err)
}

// housekeeping tells the files that mail programs and macOS keep beside the mail.
func housekeeping(name string) bool {
	return name == ".DS_Store" || strings.HasPrefix(name, "._") || name == "table_of_contents" || path.Ext(name) == ".msf"
}

func (e *Export) readFile(ctx context.Context, file string) error {
	f, err := e.root.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	at := found{folder: e.folderOf(file), file: file, fromMbox: true}
	err = readMbox(f, func(m mboxMessage) error {
		at.offset, at.size = m.offset, m.size
		e.Doubtful += m.doubtful
		arrived := m.separated
		if !plausible(arrived) {
			arrived = info.ModTime()
		}
		return errors.Join(e.add(at, m.raw, arrived), ctx.Err())
	})
	switch {
	case !errors.Is(err, errNotMbox):
		return err
	case info.Size() == 0: // a folder without mail
		return nil
	case !isEML(file):
		e.Ignored = append(e.Ignored, file)
		return nil
	}
	at.offset, at.size, at.fromMbox = 0, info.Size(), false
	raw, err := readAt(f, at)
	if err != nil {
		return err
	}
	return e.add(at, raw, info.ModTime())
}

// add notes a message. raw is nil for one that is too large; otherwise is
// its date when it has none.
func (e *Export) add(at found, raw []byte, otherwise time.Time) error {
	folder := strings.Join(at.folder, "/")
	e.folders[folder] = true
	if len(e.folders) > e.limits.folders || len(e.found) >= e.limits.messages {
		return errTooMuch
	}
	if raw == nil {
		e.TooLarge = append(e.TooLarge, TooLarge{Folder: shown(folder), Size: at.size})
		return nil
	}
	c := clean(raw, at.fromMbox)
	if c.expunged {
		e.Expunged++
		return nil
	}
	at.cleanSize, at.sum, at.date, at.seen, at.flagged = int64(len(c.raw)), sha256.Sum256(c.raw), c.date, c.seen, c.flagged
	if at.date.IsZero() {
		at.date = otherwise.UTC()
	}
	e.found = append(e.found, at)
	return nil
}

// load reads a message again, to store it.
func (e *Export) load(at found) (cleaned, error) {
	f, err := e.root.Open(at.file)
	if err != nil {
		return cleaned{}, fileError(at.file, err)
	}
	defer func() { _ = f.Close() }()
	raw, err := readAt(f, at)
	if err != nil {
		return cleaned{}, fileError(at.file, err)
	}
	c := clean(raw, at.fromMbox)
	if sha256.Sum256(c.raw) != at.sum {
		return cleaned{}, errChanged
	}
	return c, nil
}

// readAt returns nil for a message above maxMessageBytes.
func readAt(f io.ReaderAt, at found) ([]byte, error) {
	if at.size > maxMessageBytes {
		return nil, nil
	}
	raw := make([]byte, at.size)
	if _, err := io.ReadFull(io.NewSectionReader(f, at.offset, at.size), raw); err != nil {
		return nil, errors.Join(errChanged, err)
	}
	return raw, nil
}

func isEML(file string) bool { return strings.EqualFold(path.Ext(file), ".eml") }

// folderOf names the mail folder a file belongs to. An mbox file is a folder
// itself; .eml files, and files that are just called "mbox", are named by the
// folder they lie in.
func (e *Export) folderOf(file string) []string {
	var names []string
	for _, part := range strings.Split(path.Dir(file), "/") {
		if part != "." {
			names = append(names, folderName(part))
		}
	}
	if base := path.Base(file); !isEML(base) && base != "mbox" {
		names = append(names, folderName(base))
	}
	if len(names) == 0 {
		names = []string{e.name}
	}
	return slices.Clip(names)
}

// folderName takes off what a mail program adds to the name of a folder.
func folderName(name string) string {
	return strings.TrimSuffix(strings.TrimSuffix(name, ".sbd"), ".mbox")
}
