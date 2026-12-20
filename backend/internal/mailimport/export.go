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
	errChanged = errors.New("mailimport: a file of the export changed while it was read; run the import again")
)

// Export is mail in files. It comes from someone else, so nothing outside
// its folder is read, whatever links it holds.
type Export struct {
	// Ignored are files that hold no mail it can read, by their path.
	Ignored []string
	// Expunged counts messages the mail program had deleted but not yet
	// removed from its file, TooLarge those above maxMessageBytes.
	Expunged, TooLarge int

	root  *os.Root
	name  string // of the folder, for mail that lies directly in it
	found []found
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
	e := &Export{root: root, name: folderName(filepath.Base(folder))}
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
			return err
		case ctx.Err() != nil:
			return ctx.Err()
		case entry.IsDir() || housekeeping(entry.Name()):
			return nil
		case !entry.Type().IsRegular():
			e.Ignored = append(e.Ignored, file)
			return nil
		}
		return e.readFile(ctx, file)
	})
	if err != nil {
		return fmt.Errorf("mailimport: read the export: %w", err)
	}
	if len(e.found) == 0 {
		return errNoMail
	}
	return nil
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
		e.add(at, m.raw, m.separated)
		return ctx.Err()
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
	e.add(at, raw, info.ModTime())
	return nil
}

// add notes a message. raw is nil for one that is too large; otherwise is
// its date when it has none.
func (e *Export) add(at found, raw []byte, otherwise time.Time) {
	if raw == nil {
		e.TooLarge++
		return
	}
	c := clean(raw, at.fromMbox)
	if c.expunged {
		e.Expunged++
		return
	}
	at.cleanSize, at.sum, at.date, at.seen, at.flagged = int64(len(c.raw)), sha256.Sum256(c.raw), c.date, c.seen, c.flagged
	if at.date.IsZero() {
		at.date = otherwise.UTC()
	}
	e.found = append(e.found, at)
}

// load reads a message again, to store it.
func (e *Export) load(at found) (cleaned, error) {
	f, err := e.root.Open(at.file)
	if err != nil {
		return cleaned{}, fmt.Errorf("mailimport: %w", err)
	}
	defer func() { _ = f.Close() }()
	raw, err := readAt(f, at)
	if err != nil {
		return cleaned{}, fmt.Errorf("mailimport: %w", err)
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
