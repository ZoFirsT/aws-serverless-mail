package drafts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/mail"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

var errBoom = errors.New("boom")

type fakeDirectory struct{}

func (fakeDirectory) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	status := routing.DomainActive
	if name == "company-b.com" {
		status = routing.DomainSuspended
	}
	return &routing.Domain{Name: name, Status: status, Type: routing.DomainPrimary}, nil
}

func (fakeDirectory) GetAddress(_ context.Context, email string) (*routing.AddressEntry, error) {
	switch email {
	case "bob@company-a.com", "bob@company-b.com":
		return &routing.AddressEntry{Email: email, Type: routing.AddressUser, UserID: "u-bob"}, nil
	case "carol@company-a.com":
		return &routing.AddressEntry{Email: email, Type: routing.AddressUser, UserID: "u-carol"}, nil
	}
	return nil, nil
}

type fakeObjects struct {
	objects map[string][]byte
	deleted []string
	putErr  error
	delErr  error
}

func (o *fakeObjects) Put(_ context.Context, key string, body []byte, _ string) error {
	if o.putErr != nil {
		return o.putErr
	}
	o.objects[key] = body
	return nil
}

func (o *fakeObjects) Delete(_ context.Context, key string) error {
	o.deleted = append(o.deleted, key)
	delete(o.objects, key)
	return o.delErr
}

type fakeMailboxes struct {
	saved      []store.Delivery
	replaces   []int64
	replaced   *store.Message
	discarded  store.Message
	saveErr    error
	discardErr error
}

func (m *fakeMailboxes) SaveDraft(_ context.Context, d store.Delivery, replaces int64) (store.SavedDraft, error) {
	if m.saveErr != nil {
		return store.SavedDraft{}, m.saveErr
	}
	m.saved, m.replaces = append(m.saved, d), append(m.replaces, replaces)
	return store.SavedDraft{UID: 7, ModSeq: 40, Replaced: m.replaced}, nil
}

func (m *fakeMailboxes) DiscardDraft(_ context.Context, _ string, _ int64) (store.Message, error) {
	return m.discarded, m.discardErr
}

func newService() (Service, *fakeObjects, *fakeMailboxes) {
	objs := &fakeObjects{objects: map[string][]byte{}}
	boxes := &fakeMailboxes{}
	return Service{
		Directory: fakeDirectory{}, Objects: objs, Mailboxes: boxes,
		Now:   func() time.Time { return time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC) },
		NewID: func() string { return "01DRAFT" },
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, objs, boxes
}

func message() outbound.Message {
	return outbound.Message{
		From:    mail.Address{Address: "Bob@Company-A.com"},
		Bcc:     []mail.Address{{Address: "secret@example.org"}},
		Subject: "Plans", Text: "Not done yet", HTML: "<p>Not done yet</p>",
	}
}

func TestSave_StoresTheDraftAndItsParsedForm(t *testing.T) {
	svc, objs, boxes := newService()

	saved, err := svc.Save(context.Background(), "u-bob", message(), 0)

	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.UID != 7 {
		t.Errorf("UID = %d, want 7", saved.UID)
	}
	raw := objs.objects["drafts/01DRAFT"]
	msg, err := mailparse.ParseDraft(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse stored draft: %v", err)
	}
	if len(msg.Bcc) != 1 || msg.From[0].Email != "bob@company-a.com" || msg.MessageID != "draft-01DRAFT@company-a.com" {
		t.Errorf("stored draft = %+v", msg)
	}
	if !bytes.Contains(objs.objects["parsed/draft-01DRAFT.json"], []byte(`"subject":"Plans"`)) {
		t.Errorf("parsed = %s", objs.objects["parsed/draft-01DRAFT.json"])
	}
	d := boxes.saved[0]
	if d.UserID != "u-bob" || d.SESMessageID != "draft-01DRAFT" || d.BlobKey != "drafts/01DRAFT" || d.Size != int64(len(raw)) {
		t.Errorf("delivery = %+v", d)
	}
	if d.Message == nil || d.Message.Subject != "Plans" || !d.InternalDate.Equal(svc.Now()) {
		t.Errorf("delivery message = %+v", d.Message)
	}
}

func TestSave_DeletesTheObjectsOfTheDraftItReplaced(t *testing.T) {
	svc, objs, boxes := newService()
	boxes.replaced = &store.Message{BlobKey: "drafts/01OLD", SESMessageID: "draft-01OLD"}

	if _, err := svc.Save(context.Background(), "u-bob", message(), 3); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if boxes.replaces[0] != 3 {
		t.Errorf("replaces = %d, want 3", boxes.replaces[0])
	}
	if !slices.Equal(objs.deleted, []string{"drafts/01OLD", "parsed/draft-01OLD.json"}) {
		t.Errorf("deleted = %v", objs.deleted)
	}
}

func TestSave_KeepsTheObjectsOfAMessageThatIsNotADraftsOwn(t *testing.T) {
	svc, objs, boxes := newService()
	boxes.replaced = &store.Message{BlobKey: "inbound/ses-1", SESMessageID: "ses-1"}

	if _, err := svc.Save(context.Background(), "u-bob", message(), 3); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if len(objs.deleted) != 0 {
		t.Errorf("deleted = %v, want nothing", objs.deleted)
	}
}

func TestSave_AFailedCleanupDoesNotFailTheSave(t *testing.T) {
	svc, objs, boxes := newService()
	boxes.replaced = &store.Message{BlobKey: "drafts/01OLD", SESMessageID: "draft-01OLD"}
	objs.delErr = errBoom

	if _, err := svc.Save(context.Background(), "u-bob", message(), 3); err != nil {
		t.Errorf("Save = %v, want nil", err)
	}
}

func TestSave_AllowsAnUnfinishedDraftAndAnInactiveDomain(t *testing.T) {
	svc, _, _ := newService()
	m := outbound.Message{From: mail.Address{Address: "bob@company-b.com"}}

	if _, err := svc.Save(context.Background(), "u-bob", m, 0); err != nil {
		t.Errorf("Save = %v, want nil", err)
	}
}

func TestSave_RefusesWhatCannotBeADraft(t *testing.T) {
	cases := map[string]struct {
		change func(*outbound.Message)
		want   error
	}{
		"bad subject":     {func(m *outbound.Message) { m.Subject = "a\r\nb" }, outbound.ErrInvalidMessage},
		"someone else's":  {func(m *outbound.Message) { m.From.Address = "carol@company-a.com" }, outbound.ErrFromNotAllowed},
		"unknown address": {func(m *outbound.Message) { m.From.Address = "nobody@company-a.com" }, outbound.ErrFromNotAllowed},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc, objs, _ := newService()
			m := message()
			tc.change(&m)

			_, err := svc.Save(context.Background(), "u-bob", m, 0)

			if !errors.Is(err, tc.want) {
				t.Errorf("Save = %v, want %v", err, tc.want)
			}
			if len(objs.objects) != 0 {
				t.Errorf("objects = %d, want none stored", len(objs.objects))
			}
		})
	}
}

func TestSave_RemovesItsObjectsWhenTheMailboxRefuses(t *testing.T) {
	svc, objs, boxes := newService()
	boxes.saveErr = store.ErrQuotaExceeded

	_, err := svc.Save(context.Background(), "u-bob", message(), 0)

	if !errors.Is(err, store.ErrQuotaExceeded) {
		t.Errorf("Save = %v, want ErrQuotaExceeded", err)
	}
	if len(objs.objects) != 0 || !slices.Equal(objs.deleted, []string{"drafts/01DRAFT", "parsed/draft-01DRAFT.json"}) {
		t.Errorf("objects left = %v, deleted = %v", objs.objects, objs.deleted)
	}
}

func TestSave_ReportsAFailedUpload(t *testing.T) {
	svc, objs, boxes := newService()
	objs.putErr = errBoom

	_, err := svc.Save(context.Background(), "u-bob", message(), 0)

	if !errors.Is(err, errBoom) || len(boxes.saved) != 0 {
		t.Errorf("Save = %v, saved = %d; want the upload error and nothing saved", err, len(boxes.saved))
	}
}

func TestDiscard_DeletesTheDraftAndItsObjects(t *testing.T) {
	svc, objs, boxes := newService()
	boxes.discarded = store.Message{BlobKey: "drafts/01OLD", SESMessageID: "draft-01OLD"}

	if err := svc.Discard(context.Background(), "u-bob", 3); err != nil {
		t.Fatalf("Discard: %v", err)
	}

	if !slices.Equal(objs.deleted, []string{"drafts/01OLD", "parsed/draft-01OLD.json"}) {
		t.Errorf("deleted = %v", objs.deleted)
	}
}

func TestDiscard_ReportsTheMailboxError(t *testing.T) {
	svc, objs, boxes := newService()
	boxes.discardErr = store.ErrNoSuchMessage

	if err := svc.Discard(context.Background(), "u-bob", 3); !errors.Is(err, store.ErrNoSuchMessage) {
		t.Errorf("Discard = %v, want ErrNoSuchMessage", err)
	}
	if len(objs.deleted) != 0 {
		t.Errorf("deleted = %v, want nothing", objs.deleted)
	}
}

func TestSave_AnEmptyDraftHasAnEmptyBody(t *testing.T) {
	svc, objs, _ := newService()
	m := message()
	m.Text, m.HTML = "", ""

	if _, err := svc.Save(context.Background(), "u-bob", m, 0); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if strings.Contains(string(objs.objects["parsed/draft-01DRAFT.json"]), "Not done yet") {
		t.Error("the parsed form has text the draft does not")
	}
}

func TestSave_KeepsItsObjectsWhenTheDraftMayHaveBeenSaved(t *testing.T) {
	svc, objs, boxes := newService()
	// A lost answer: the change may have gone in, and its draft needs the objects.
	boxes.saveErr = errBoom

	if _, err := svc.Save(context.Background(), "u-bob", message(), 0); !errors.Is(err, errBoom) {
		t.Fatalf("Save = %v, want errBoom", err)
	}

	if len(objs.deleted) != 0 || len(objs.objects) != 2 {
		t.Errorf("deleted = %v, objects = %d; want both kept", objs.deleted, len(objs.objects))
	}
}

type fakeFiles struct {
	uploads   map[string][]byte
	forwarded []outbound.Attachment
	forwards  []outbound.Forward
}

func (f *fakeFiles) Upload(_ context.Context, _, id string, budget int64) ([]byte, error) {
	data, ok := f.uploads[id]
	if !ok {
		return nil, outbound.ErrAttachmentGone
	}
	if int64(len(data)) > budget {
		return nil, errors.New("over budget")
	}
	return data, nil
}

func (f *fakeFiles) Forwarded(_ context.Context, _ string, fwd outbound.Forward, _ int64) ([]outbound.Attachment, error) {
	f.forwards = append(f.forwards, fwd)
	return f.forwarded, nil
}

func TestSave_KeepsTheAttachmentsInTheDraftAndListsThem(t *testing.T) {
	svc, objs, boxes := newService()
	files := &fakeFiles{
		uploads:   map[string][]byte{"up1": []byte("%PDF-1.7 report")},
		forwarded: []outbound.Attachment{{Filename: "photo.jpg", ContentType: "image/jpeg", Ref: "part:drafts/5/2", Data: []byte("JFIF")}},
	}
	svc.Files = files
	m := message()
	m.Attachments = []outbound.Attachment{{Filename: "report.pdf", ContentType: "application/pdf", Ref: outbound.UploadRefPrefix + "up1"}}
	m.Forward = &outbound.Forward{Folder: "drafts", UID: 5, Parts: []string{"2"}}

	saved, err := svc.Save(context.Background(), "u-bob", m, 5)

	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	msg, err := mailparse.ParseDraft(bytes.NewReader(objs.objects["drafts/01DRAFT"]))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, a := range msg.Attachments {
		names = append(names, a.Filename)
	}
	if len(names) != 2 || names[0] != "photo.jpg" || names[1] != "report.pdf" || len(msg.Bcc) != 1 {
		t.Errorf("draft attachments %v, Bcc %v; want the forwarded file, then the upload, and the Bcc kept", names, msg.Bcc)
	}
	if len(saved.Attachments) != 2 || saved.Attachments[0].PartPath == "" || saved.Attachments[1].Filename != "report.pdf" {
		t.Errorf("saved.Attachments = %+v; want the draft's parts", saved.Attachments)
	}
	if len(saved.Sources) != 2 || saved.Sources[0] != "part:drafts/5/2" || saved.Sources[1] != outbound.UploadRefPrefix+"up1" {
		t.Errorf("saved.Sources = %v; want each part's ref, in the draft's order", saved.Sources)
	}
	if boxes.saved[0].Size != int64(len(objs.objects["drafts/01DRAFT"])) {
		t.Errorf("the draft's size does not count its attachments")
	}
	if len(files.forwards) != 1 || files.forwards[0].Folder != "drafts" || files.forwards[0].UID != 5 {
		t.Errorf("forwards = %+v", files.forwards)
	}
}

func TestSave_RefusesAttachmentsItCannotRead(t *testing.T) {
	svc, _, boxes := newService()
	m := message()
	m.Attachments = []outbound.Attachment{{Filename: "a.pdf", ContentType: "application/pdf", Ref: outbound.UploadRefPrefix + "up1"}}
	if _, err := svc.Save(context.Background(), "u-bob", m, 0); !errors.Is(err, outbound.ErrInvalidMessage) {
		t.Errorf("no file store: err %v", err)
	}

	svc.Files = &fakeFiles{uploads: map[string][]byte{}}
	if _, err := svc.Save(context.Background(), "u-bob", m, 0); !errors.Is(err, outbound.ErrAttachmentGone) {
		t.Errorf("an expired upload: err %v", err)
	}
	m.Attachments[0].Ref = "elsewhere:up1"
	if _, err := svc.Save(context.Background(), "u-bob", m, 0); !errors.Is(err, outbound.ErrInvalidMessage) {
		t.Errorf("a ref that is not an upload: err %v", err)
	}
	if len(boxes.saved) != 0 {
		t.Errorf("saved %d drafts", len(boxes.saved))
	}
}

type goneFiles struct{}

func (goneFiles) Upload(context.Context, string, string, int64) ([]byte, error) {
	return nil, outbound.ErrAttachmentGone
}

func (goneFiles) Forwarded(context.Context, string, outbound.Forward, int64) ([]outbound.Attachment, error) {
	return nil, outbound.ErrAttachmentGone
}

func TestSave_SaysTheDraftWasReplacedWhenItsOwnFilesAreGone(t *testing.T) {
	svc, _, _ := newService()
	svc.Files = goneFiles{}
	m := message()
	m.Forward = &outbound.Forward{Folder: "drafts", UID: 5, Parts: []string{"2"}}

	if _, err := svc.Save(context.Background(), "u-bob", m, 5); !errors.Is(err, ErrReplaced) {
		t.Errorf("its own files gone: err %v, want ErrReplaced", err)
	}
	m.Forward.UID = 9
	if _, err := svc.Save(context.Background(), "u-bob", m, 5); !errors.Is(err, outbound.ErrAttachmentGone) {
		t.Errorf("another message's files gone: err %v, want ErrAttachmentGone", err)
	}
}
