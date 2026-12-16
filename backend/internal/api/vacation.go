package api

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// An automatic reply is a short plain-text note (#23).
const (
	maxVacationSubjectChars = 200
	maxVacationTextChars    = 4000
	maxVacationTextLines    = 100
)

// VacationReader reads the user's automatic reply; the webmail function has it.
type VacationReader interface {
	GetVacation(ctx context.Context, userID string) (store.Vacation, error)
}

// VacationWriter saves it; only the mailbox function has it, as its role
// already writes the user's own items (USR#{id}).
type VacationWriter interface {
	PutVacation(ctx context.Context, userID string, v store.Vacation) (store.Vacation, error)
}

type vacationView struct {
	Enabled   bool       `json:"enabled"`
	Subject   string     `json:"subject"`
	Text      string     `json:"text"`
	Start     *time.Time `json:"start,omitempty"`
	End       *time.Time `json:"end,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

type vacationRequest struct {
	Enabled bool       `json:"enabled"`
	Subject string     `json:"subject"`
	Text    string     `json:"text"`
	Start   *time.Time `json:"start"`
	End     *time.Time `json:"end"`
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func viewVacation(v store.Vacation) vacationView {
	return vacationView{
		Enabled: v.Enabled, Subject: v.Subject, Text: v.Text,
		Start: timeOrNil(v.Start), End: timeOrNil(v.End), UpdatedAt: timeOrNil(v.UpdatedAt),
	}
}

func (s Server) vacation(w http.ResponseWriter, r *http.Request) {
	v, err := s.Vacations.GetVacation(r.Context(), principalFrom(r.Context()).UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: viewVacation(v)})
}

func (s Server) setVacation(w http.ResponseWriter, r *http.Request) {
	var req vacationRequest
	if !readBody(w, r, &req) {
		return
	}
	v, ok := req.clean()
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request",
			"an automatic reply has a one-line subject of at most 200 characters, a text of at most 4000 characters on 100 lines "+
				"(required when it is on), no hidden characters, and a start before its end")
		return
	}
	saved, err := s.VacationEdits.PutVacation(r.Context(), principalFrom(r.Context()).UserID, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope{Data: viewVacation(saved)})
}

// clean trims and checks the request as the reply will be sent: the subject
// is a header line, the text plain text.
func (req vacationRequest) clean() (store.Vacation, bool) {
	subject := strings.TrimSpace(req.Subject)
	text, okText := cleanReplyText(req.Text)
	okSubject := utf8.ValidString(subject) && utf8.RuneCountInString(subject) <= maxVacationSubjectChars &&
		!strings.ContainsFunc(subject, func(c rune) bool { return c == '\n' || c == '\t' || hiddenRune(c) })
	v := store.Vacation{Enabled: req.Enabled, Subject: subject, Text: text}
	if req.Start != nil {
		v.Start = req.Start.UTC()
	}
	if req.End != nil {
		v.End = req.End.UTC()
	}
	inOrder := v.Start.IsZero() || v.End.IsZero() || v.Start.Before(v.End)
	return v, okText && okSubject && inOrder && (!v.Enabled || text != "")
}

// cleanReplyText makes line endings \n, drops trailing spaces and blank
// lines, and refuses hidden characters.
func cleanReplyText(text string) (string, bool) {
	if !utf8.ValidString(text) {
		return "", false
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRightFunc(line, unicode.IsSpace)
	}
	cleaned := strings.Trim(strings.Join(lines, "\n"), "\n")
	if utf8.RuneCountInString(cleaned) > maxVacationTextChars || strings.Count(cleaned, "\n") >= maxVacationTextLines {
		return "", false
	}
	return cleaned, !strings.ContainsFunc(cleaned, hiddenRune)
}
