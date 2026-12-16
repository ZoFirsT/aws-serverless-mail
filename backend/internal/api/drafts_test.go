package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/drafts"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeDrafts struct {
	userID   string
	message  outbound.Message
	replaces int64
	uid      int64
	err      error
	// attachments are the parts the saved draft has.
	attachments []mailparse.Attachment
	sources     []string
}

func (d *fakeDrafts) Save(_ context.Context, userID string, m outbound.Message, replaces int64) (store.SavedDraft, error) {
	d.userID, d.message, d.replaces = userID, m, replaces
	return store.SavedDraft{UID: 12, ModSeq: 99, Attachments: d.attachments, Sources: d.sources}, d.err
}

func (d *fakeDrafts) Discard(_ context.Context, userID string, uid int64) error {
	d.userID, d.uid = userID, uid
	return d.err
}

func draftsFixture() (*fakeDrafts, http.Handler) {
	f := newFixture()
	drafts := &fakeDrafts{}
	h := Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Changes: &fakeChanges{}, Drafts: drafts,
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
	return drafts, h
}

func TestSaveDraft_SavesTheUsersDraft(t *testing.T) {
	drafts, h := draftsFixture()
	body := `{"from":{"address":"bob@company-a.com"},"to":[],"bcc":[{"name":"","address":"x@example.org"}],` +
		`"subject":"Plans","text":"so far","html":"<p>so far</p>","replaces":4}`

	rec := change(t, h, http.MethodPost, "/api/drafts", body)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var got struct {
		Data struct {
			UID    int64 `json:"uid"`
			ModSeq int64 `json:"modseq"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Data.UID != 12 || got.Data.ModSeq != 99 {
		t.Errorf("body = %s (%v)", rec.Body, err)
	}
	m := drafts.message
	if drafts.userID != "u-alice" || drafts.replaces != 4 || m.Subject != "Plans" || len(m.Bcc) != 1 || m.HTML != "<p>so far</p>" {
		t.Errorf("saved %q replacing %d: %+v", drafts.userID, drafts.replaces, m)
	}
}

func TestSaveDraft_TellsTheUserWhatWentWrong(t *testing.T) {
	cases := map[string]struct {
		err  error
		code int
	}{
		"bad draft":    {outbound.ErrInvalidMessage, http.StatusBadRequest},
		"a file gone":  {outbound.ErrAttachmentGone, http.StatusGone},
		"replaced":     {drafts.ErrReplaced, http.StatusConflict},
		"not yours":    {outbound.ErrFromNotAllowed, http.StatusForbidden},
		"gone":         {store.ErrNoSuchMessage, http.StatusNotFound},
		"mailbox full": {store.ErrQuotaExceeded, http.StatusInsufficientStorage},
		"busy":         {store.ErrContention, http.StatusServiceUnavailable},
		"broken":       {errors.New("s3 down"), http.StatusServiceUnavailable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			drafts, h := draftsFixture()
			drafts.err = tc.err

			rec := change(t, h, http.MethodPost, "/api/drafts", `{"from":{"address":"bob@company-a.com"}}`)

			if rec.Code != tc.code {
				t.Errorf("status = %d, want %d: %s", rec.Code, tc.code, rec.Body)
			}
		})
	}
}

func TestSaveDraft_RefusesABadRequest(t *testing.T) {
	cases := map[string]string{
		"negative replaces": `{"from":{"address":"bob@company-a.com"},"replaces":-1}`,
		"unknown field":     `{"from":{"address":"bob@company-a.com"},"nonsense":[]}`,
		"too large":         `{"text":"` + strings.Repeat("x", maxSendBodyBytes) + `"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			drafts, h := draftsFixture()

			rec := change(t, h, http.MethodPost, "/api/drafts", body)

			if rec.Code < 400 || rec.Code >= 500 || drafts.userID != "" {
				t.Errorf("status = %d, saved = %v: want a 4xx and nothing saved", rec.Code, drafts.userID != "")
			}
		})
	}
}

func TestDiscardDraft_DeletesTheDraftForGood(t *testing.T) {
	drafts, h := draftsFixture()

	rec := change(t, h, http.MethodDelete, "/api/drafts/5", "")

	if rec.Code != http.StatusNoContent || drafts.uid != 5 || drafts.userID != "u-alice" {
		t.Errorf("status = %d, discarded %d of %q", rec.Code, drafts.uid, drafts.userID)
	}
}

func TestDiscardDraft_AnswersForAMissingOrBadDraft(t *testing.T) {
	drafts, h := draftsFixture()
	if rec := change(t, h, http.MethodDelete, "/api/drafts/0", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("UID 0: status = %d, want 400", rec.Code)
	}
	drafts.err = store.ErrNoSuchMessage

	if rec := change(t, h, http.MethodDelete, "/api/drafts/5", ""); rec.Code != http.StatusNotFound {
		t.Errorf("missing draft: status = %d, want 404", rec.Code)
	}
}

func TestDrafts_AreServedOnlyWhereTheyAreSet(t *testing.T) {
	_, _, h := changesFixture()

	rec := change(t, h, http.MethodPost, "/api/drafts", `{}`)

	if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want the route missing", rec.Code)
	}
}

func TestDeleteMessage_DiscardsADraftInDraftsForGood(t *testing.T) {
	drafts, h := draftsFixture()

	rec := change(t, h, http.MethodDelete, "/api/messages/drafts/5", "")

	if rec.Code != http.StatusNoContent || drafts.uid != 5 {
		t.Errorf("status = %d, discarded %d; want draft 5 gone for good", rec.Code, drafts.uid)
	}
}

func TestDeleteMessage_MovesMailThatIsNotADraftToTheTrash(t *testing.T) {
	f := newFixture()
	drafts := &fakeDrafts{err: store.ErrNoSuchMessage}
	changes := &fakeChanges{}
	h := Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Changes: changes, Drafts: drafts,
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()

	rec := change(t, h, http.MethodDelete, "/api/messages/drafts/5", "")

	if rec.Code != http.StatusOK || len(changes.calls) != 1 || changes.calls[0].op != "move" || changes.calls[0].to != "trash" {
		t.Errorf("status = %d, calls = %+v; want a move to the trash", rec.Code, changes.calls)
	}
}

func TestSaveDraft_KeepsAttachmentsAndListsTheDraftsParts(t *testing.T) {
	drafts, h := draftsFixture()
	drafts.attachments = []mailparse.Attachment{{PartPath: "2", Filename: "report.pdf", ContentType: "application/pdf", Size: 15}}
	drafts.sources = []string{"upload:01JFQ8Z5T3E6V9W2X4Y7A1B0CD"}
	body := `{"from":{"address":"bob@company-a.com"},"attachments":[{"uploadId":"01JFQ8Z5T3E6V9W2X4Y7A1B0CD","filename":"report.pdf","contentType":"application/pdf"}],` +
		`"forward":{"folder":"drafts","uid":4,"parts":["3"]},"replaces":4}`

	rec := change(t, h, http.MethodPost, "/api/drafts", body)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	m := drafts.message
	if len(m.Attachments) != 1 || m.Forward == nil || m.Forward.Folder != "drafts" || m.Forward.UID != 4 {
		t.Errorf("saved %+v", m)
	}
	var got struct {
		Data struct {
			Attachments []struct {
				Part string `json:"part"`
				From string `json:"from"`
			} `json:"attachments"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Data.Attachments) != 1 || got.Data.Attachments[0].Part != "2" || got.Data.Attachments[0].From != "upload:01JFQ8Z5T3E6V9W2X4Y7A1B0CD" {
		t.Errorf("body = %s (%v)", rec.Body, err)
	}
}
