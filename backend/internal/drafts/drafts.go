// Package drafts keeps the messages a user is writing in the Drafts folder
// (#18). A draft is stored as mail is: its MIME (Bcc kept, as mail clients
// keep it in a draft) under drafts/, its parsed form under parsed/, and a
// message in the Drafts folder marked \Draft. Every save stores a new draft
// in place of the one before; a draft that has been sent is discarded.
package drafts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// BlobPrefix is where the MIME of drafts is kept.
	BlobPrefix = "drafts/"
	// idPrefix starts the ID of every draft, so its parsed form is under
	// parsed/draft-, which only drafts use.
	idPrefix     = "draft-"
	parsedPrefix = "parsed/"
)

// ErrReplaced means the draft a save names was already replaced, as by a
// save from another window: its files went with it.
var ErrReplaced = errors.New("drafts: the draft was replaced")

// Objects stores and deletes objects of the mail bucket.
type Objects interface {
	Put(ctx context.Context, key string, body []byte, contentType string) error
	Delete(ctx context.Context, key string) error
}

// Mailboxes keeps drafts in the user's Drafts folder.
type Mailboxes interface {
	SaveDraft(ctx context.Context, d store.Delivery, replaces int64) (store.SavedDraft, error)
	DiscardDraft(ctx context.Context, userID string, uid int64) (store.Message, error)
}

// Service saves and discards drafts.
type Service struct {
	Directory outbound.Directory
	// Files reads the draft's uploads and the files it takes from another
	// message, its own previous draft among them (#86).
	Files     outbound.Files
	Objects   Objects
	Mailboxes Mailboxes
	Now       func() time.Time
	NewID     func() string
	Log       *slog.Logger
}

// Save stores a draft of the user's, in place of the draft replaces if that
// is not zero. A draft may lack recipients, a subject and a body, but it is
// otherwise checked as a message to send, and its sender must be one of the
// user's addresses (on any domain status: a draft is not sent).
func (s Service) Save(ctx context.Context, userID string, m outbound.Message, replaces int64) (store.SavedDraft, error) {
	if err := m.ValidateDraft(); err != nil {
		return store.SavedDraft{}, err
	}
	m.From.Address = strings.ToLower(m.From.Address)
	err := outbound.MaySendAs(ctx, s.Directory, userID, m.From.Address)
	if err != nil && !errors.Is(err, outbound.ErrDomainNotActive) {
		return store.SavedDraft{}, err
	}
	fromItself := m.Forward != nil && m.Forward.Folder == string(store.DraftsFolder) && m.Forward.UID == replaces && replaces != 0
	if m, err = outbound.LoadFiles(ctx, s.Files, userID, m); err != nil {
		if fromItself && errors.Is(err, outbound.ErrAttachmentGone) {
			// Its own files are gone with it: another window replaced this draft.
			return store.SavedDraft{}, ErrReplaced
		}
		return store.SavedDraft{}, err
	}
	now := s.Now().UTC()
	id := idPrefix + s.NewID()
	_, domain, _ := strings.Cut(m.From.Address, "@")
	raw, err := outbound.BuildDraft(m, id+"@"+domain, now)
	if err != nil {
		return store.SavedDraft{}, err
	}
	msg, err := mailparse.ParseDraft(bytes.NewReader(raw))
	if err != nil {
		return store.SavedDraft{}, fmt.Errorf("drafts: parse draft: %w", err)
	}
	if err := s.putObjects(ctx, id, raw, msg); err != nil {
		return store.SavedDraft{}, err
	}
	saved, err := s.Mailboxes.SaveDraft(ctx, store.Delivery{
		UserID: userID, SESMessageID: id, BlobKey: blobKey(id), Size: int64(len(raw)), InternalDate: now, Message: msg,
	}, replaces)
	if err != nil {
		if notSaved(err) {
			s.deleteObjects(ctx, id)
		}
		return store.SavedDraft{}, err
	}
	if saved.Replaced != nil {
		s.deleteDraftObjects(ctx, *saved.Replaced)
	}
	saved.Attachments = msg.Attachments
	// The draft holds the files in the order they were loaded, so each part
	// is the file in the same place.
	if len(m.Attachments) == len(msg.Attachments) {
		for _, a := range m.Attachments {
			saved.Sources = append(saved.Sources, a.Ref)
		}
	}
	return saved, nil
}

// notSaved tells the errors after which the draft is surely not stored, so
// its objects can go. After any other error (a timeout, a lost answer) the
// change may have gone in, and the objects stay.
func notSaved(err error) bool {
	for _, refused := range []error{
		store.ErrQuotaExceeded, store.ErrNoSuchMessage, store.ErrNoSuchUser, store.ErrInvalidDelivery,
		store.ErrInvalidKey, store.ErrContention,
	} {
		if errors.Is(err, refused) {
			return true
		}
	}
	return false
}

// Discard deletes a draft of the user's for good, with its objects.
func (s Service) Discard(ctx context.Context, userID string, uid int64) error {
	gone, err := s.Mailboxes.DiscardDraft(ctx, userID, uid)
	if err != nil {
		return err
	}
	s.deleteDraftObjects(ctx, gone)
	return nil
}

func (s Service) putObjects(ctx context.Context, id string, raw []byte, msg *mailparse.Message) error {
	parsed, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("drafts: encode parsed draft: %w", err)
	}
	if err := s.Objects.Put(ctx, blobKey(id), raw, "message/rfc822"); err != nil {
		return fmt.Errorf("drafts: store draft: %w", err)
	}
	if err := s.Objects.Put(ctx, parsedKey(id), parsed, "application/json"); err != nil {
		s.deleteObjects(ctx, id)
		return fmt.Errorf("drafts: store parsed draft: %w", err)
	}
	return nil
}

// deleteDraftObjects deletes the objects of a message that was a draft
// stored here; a received message moved to Drafts keeps its objects, which
// other copies may share.
func (s Service) deleteDraftObjects(ctx context.Context, m store.Message) {
	if !strings.HasPrefix(m.SESMessageID, idPrefix) || m.BlobKey != blobKey(m.SESMessageID) {
		return
	}
	s.deleteObjects(ctx, m.SESMessageID)
}

// deleteObjects is best effort: nothing points at the objects any more, so
// a failure leaves only an unused object behind, which is logged.
func (s Service) deleteObjects(ctx context.Context, id string) {
	for _, key := range []string{blobKey(id), parsedKey(id)} {
		if err := s.Objects.Delete(ctx, key); err != nil {
			s.Log.WarnContext(ctx, "draft object not deleted", "key", key, "error", err)
		}
	}
}

// blobKey is drafts/{ULID} for the draft draft-{ULID}.
func blobKey(id string) string   { return BlobPrefix + strings.TrimPrefix(id, idPrefix) }
func parsedKey(id string) string { return parsedPrefix + id + ".json" }
