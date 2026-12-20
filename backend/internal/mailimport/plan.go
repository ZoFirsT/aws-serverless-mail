package mailimport

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// idPrefix starts the ID of every imported message and folder.
	idPrefix = "import-"
	// Enough of a SHA-256 that no two messages of a mailbox share an ID.
	messageIDBytes = 20
	folderIDBytes  = 8
	maxFolderName  = 100
)

// ErrFolder is a folder name the plan cannot use.
var ErrFolder = errors.New("mailimport: unknown folder")

// knownFolders are the names that mail programs and hosts give the folders
// every mailbox has here.
var knownFolders = map[string]routing.Folder{
	"inbox": routing.FolderInbox,
	"sent":  "sent", "sent items": "sent", "sent messages": "sent", "sent mail": "sent",
	"drafts": store.DraftsFolder, "draft": store.DraftsFolder,
	"junk": routing.FolderJunk, "junk email": routing.FolderJunk, "junk e-mail": routing.FolderJunk,
	"spam": routing.FolderJunk, "bulk mail": routing.FolderJunk,
	"trash": routing.FolderTrash, "deleted items": routing.FolderTrash, "deleted messages": routing.FolderTrash,
	"archive": "archive", "archives": "archive",
}

// Plan is what an import does: its messages, oldest first, and a summary by
// folder of the export.
type Plan struct {
	Messages []Message
	Folders  []FolderPlan
	// Repeated counts messages that are in the same folder more than once.
	Repeated int

	export *Export
}

// Message is one message to import.
type Message struct {
	ID            string
	Folder        routing.Folder
	Date          time.Time
	Size          int64
	Seen, Flagged bool

	at  found
	row int // in Folders
}

// FolderPlan is one folder of the export and the folder it goes to.
type FolderPlan struct {
	From string
	ID   routing.Folder
	Name string
	// Own is set for a folder that is not one of those every mailbox has.
	Own bool
	// New is how many of the Messages were not imported before.
	Messages, New, Unread int
	Size                  int64
}

// Plan decides where each message goes in the user's mailbox. names maps
// folders of the export to system folders here, for names it does not know.
func (e *Export) Plan(userID string, names map[string]string) (Plan, error) {
	given, err := givenFolders(names)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{export: e}
	shared := sharedFolders(e.found)
	rows := map[string]int{}
	copies := map[[sha256.Size]byte][]routing.Folder{}
	for _, f := range e.found {
		from := strings.Join(f.folder[shared:], "/")
		row, known := rows[from]
		if !known {
			row = len(p.Folders)
			rows[from] = row
			p.Folders = append(p.Folders, folderPlan(f.folder[shared:], given))
		}
		to := &p.Folders[row]
		in := copies[f.sum]
		if slices.Contains(in, to.ID) {
			p.Repeated++
			continue
		}
		copies[f.sum] = append(in, to.ID)
		m := Message{
			ID: messageID(userID, f.sum, len(in)), Folder: to.ID, Date: f.date, Size: f.cleanSize, Seen: f.seen, Flagged: f.flagged, at: f, row: row,
		}
		p.Messages = append(p.Messages, m)
		to.Messages, to.Size = to.Messages+1, to.Size+m.Size
		if !m.Seen {
			to.Unread++
		}
	}
	for name := range given {
		if !slices.ContainsFunc(p.Folders, func(f FolderPlan) bool { return strings.EqualFold(f.From, name) }) {
			return Plan{}, fmt.Errorf("%w: %q is not in the export", ErrFolder, name)
		}
	}
	p.sort()
	return p.Without(nil), nil
}

// sort puts the messages oldest first, so that they get their UIDs, and with
// them their place in the list, in that order; and the folders by name.
func (p *Plan) sort() {
	slices.SortStableFunc(p.Messages, func(a, b Message) int { return a.Date.Compare(b.Date) })
	order := make([]int, len(p.Folders))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return cmp.Compare(p.Folders[a].From, p.Folders[b].From) })
	sorted := make([]FolderPlan, len(order))
	place := make([]int, len(order))
	for i, old := range order {
		sorted[i], place[old] = p.Folders[old], i
	}
	for i := range p.Messages {
		p.Messages[i].row = place[p.Messages[i].row]
	}
	p.Folders = sorted
}

// IDs lists the messages.
func (p Plan) IDs() []string {
	ids := make([]string, len(p.Messages))
	for i, m := range p.Messages {
		ids[i] = m.ID
	}
	return ids
}

// Size is the space the messages need.
func (p Plan) Size() int64 {
	var size int64
	for _, m := range p.Messages {
		size += m.Size
	}
	return size
}

// Without returns the plan without the messages that were imported before.
func (p Plan) Without(imported map[string]bool) Plan {
	left := p
	left.Messages = nil
	left.Folders = slices.Clone(p.Folders)
	for i := range left.Folders {
		left.Folders[i].New = 0
	}
	for _, m := range p.Messages {
		if !imported[m.ID] {
			left.Messages = append(left.Messages, m)
			left.Folders[m.row].New++
		}
	}
	return left
}

// sharedFolders is how many outer folders all mail lies in: the account or
// the date an export is named after, which says nothing about the mail.
func sharedFolders(all []found) int {
	for shared := 0; ; shared++ {
		for _, f := range all {
			if len(f.folder) < shared+2 || f.folder[shared] != all[0].folder[shared] {
				return shared
			}
		}
	}
}

func givenFolders(names map[string]string) (map[string]routing.Folder, error) {
	given := make(map[string]routing.Folder, len(names))
	for from, to := range names {
		id := routing.Folder(strings.ToLower(to))
		if !slices.Contains(store.SystemFolders(), id) {
			return nil, fmt.Errorf("%w: %q; use one of %v", ErrFolder, to, store.SystemFolders())
		}
		given[strings.ToLower(from)] = id
	}
	return given, nil
}

func folderPlan(folder []string, given map[string]routing.Folder) FolderPlan {
	from := strings.Join(folder, "/")
	plan := FolderPlan{From: shown(from)}
	id, ok := given[strings.ToLower(from)]
	if !ok {
		// Some hosts keep every folder inside the Inbox.
		for len(folder) > 1 && strings.EqualFold(folder[0], "inbox") {
			folder = folder[1:]
		}
		id, ok = knownFolders[strings.ToLower(strings.Join(folder, "/"))]
	}
	if ok {
		plan.ID, plan.Name = id, strings.ToUpper(string(id[:1]))+string(id[1:])
		return plan
	}
	name := strings.Join(folder, "/")
	sum := sha256.Sum256([]byte(name))
	plan.ID, plan.Name, plan.Own = routing.Folder(idPrefix+hex.EncodeToString(sum[:folderIDBytes])), shown(name), true
	return plan
}

// shown makes the name of a folder safe to show: without control and
// invisible characters, and not too long.
func shown(name string) string {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name)
	if runes := []rune(name); len(runes) > maxFolderName {
		name = string(runes[:maxFolderName])
	}
	return cmp.Or(strings.TrimSpace(name), "Unnamed")
}

// messageID is the same each time a message is imported into a mailbox, and
// never the same for two mailboxes: they share no stored mail. copied counts
// the other folders that have the message too. It says nothing of the folder
// itself, so a message that was moved between two exports, or whose folder got
// another name, is not imported again.
func messageID(userID string, sum [sha256.Size]byte, copied int) string {
	id := sha256.Sum256(fmt.Appendf(nil, "%s\x00%x\x00%d", userID, sum, copied))
	return idPrefix + hex.EncodeToString(id[:messageIDBytes])
}
