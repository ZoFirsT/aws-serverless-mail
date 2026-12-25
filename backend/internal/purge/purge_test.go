package purge

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

var now = time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)

// fakeMail holds the expired messages of each "user/folder".
type fakeMail struct {
	domains   []string
	users     map[string][]store.UserPage // by domain, one entry per page
	expired   map[string][]int64
	listErr   error
	usersErr  error
	expireErr map[string]error // by "user/folder"
	deleteErr map[string]error // by "user/folder"
	cutoffs   []time.Time
	deleted   map[string][]int64
	closed    string // a mailbox deleted during the run: its messages stay listed

	gone      []store.DeletedUser
	goneErr   error
	batches   map[string]int // how many calls erase each deleted mailbox
	eraseErr  map[string]error
	erased    []string
	eraseSize int32
	steps     []string         // what was done for the deleted mailboxes, in order
	loginErr  map[string]error // by sub
}

// DeleteLogin makes fakeMail stand in for Cognito too, to see the order.
func (f *fakeMail) DeleteLogin(_ context.Context, sub string) error {
	if err := f.loginErr[sub]; err != nil {
		return err
	}
	f.steps = append(f.steps, "sign-in "+sub)
	return nil
}

func (f *fakeMail) EraseThreadIndex(_ context.Context, userID string) error {
	f.steps = append(f.steps, "threads "+userID)
	return nil
}

func (f *fakeMail) ListDeletedUsers(context.Context) ([]store.DeletedUser, error) {
	return f.gone, f.goneErr
}

func (f *fakeMail) EraseDeletedUser(_ context.Context, userID string, limit int32) (bool, error) {
	f.eraseSize = limit
	if err := f.eraseErr[userID]; err != nil {
		return false, err
	}
	f.batches[userID]--
	if f.batches[userID] > 0 {
		return false, nil
	}
	f.erased = append(f.erased, userID)
	f.steps = append(f.steps, "erased "+userID)
	return true, nil
}

func (f *fakeMail) ListDomains(context.Context) ([]store.DomainInfo, error) {
	infos := make([]store.DomainInfo, len(f.domains))
	for i, name := range f.domains {
		infos[i] = store.DomainInfo{Domain: routing.Domain{Name: name}}
	}
	return infos, f.listErr
}

func (f *fakeMail) ListUsers(_ context.Context, domain, cursor string, _ int) (store.UserPage, error) {
	if f.usersErr != nil {
		return store.UserPage{}, f.usersErr
	}
	pages := f.users[domain]
	if len(pages) == 0 {
		return store.UserPage{}, nil
	}
	if cursor == "" {
		return pages[0], nil
	}
	return pages[1], nil
}

func (f *fakeMail) ListExpired(_ context.Context, userID, folder string, before time.Time, limit int32) ([]int64, error) {
	f.cutoffs = append(f.cutoffs, before)
	key := userID + "/" + folder
	if err := f.expireErr[key]; err != nil {
		return nil, err
	}
	return slices.Clone(f.expired[key][:min(len(f.expired[key]), int(limit))]), nil
}

func (f *fakeMail) ExpungeMessage(_ context.Context, userID, folder string, uid int64) error {
	if userID == f.closed {
		return store.ErrNoSuchMessage
	}
	key := userID + "/" + folder
	err := f.deleteErr[key]
	if err != nil && !errors.Is(err, store.ErrNoSuchMessage) {
		return err
	}
	f.expired[key] = slices.DeleteFunc(slices.Clone(f.expired[key]), func(u int64) bool { return u == uid })
	if err == nil {
		f.deleted[key] = append(f.deleted[key], uid)
	}
	return err
}

func uids(n int) []int64 {
	list := make([]int64, n)
	for i := range list {
		list[i] = int64(i + 1)
	}
	return list
}

func newMail() *fakeMail {
	return &fakeMail{
		domains: []string{"company-a.com", "company-b.com"},
		users: map[string][]store.UserPage{
			"company-a.com": {
				{Users: []store.UserSummary{{UserID: "u-alice", Email: "alice@company-a.com"}}, NextCursor: "alice"},
				{Users: []store.UserSummary{{UserID: "u-bob", Email: "bob@company-a.com"}}},
			},
			"company-b.com": {{Users: []store.UserSummary{{UserID: "u-carol", Email: "carol@company-b.com"}}}},
		},
		expired: map[string][]int64{
			"u-alice/trash": uids(batch + 1), "u-bob/junk": {7}, "u-carol/trash": {3}, "u-carol/inbox": {1},
		},
		deleted: map[string][]int64{},
	}
}

func run(ctx context.Context, f *fakeMail) (Summary, string, error) {
	var logs bytes.Buffer
	p := Purger{Mail: f, Logins: f, Now: func() time.Time { return now }, Log: slog.New(slog.NewJSONHandler(&logs, nil))}
	summary, err := p.Run(ctx)
	return summary, logs.String(), err
}

func TestRun_DeletesOldTrashAndJunkOfEveryMailboxAndNothingElse(t *testing.T) {
	f := newMail()

	summary, _, err := run(context.Background(), f)

	if err != nil || summary != (Summary{Mailboxes: 3, Deleted: batch + 3}) {
		t.Fatalf("Run = %+v, %v", summary, err)
	}
	want := map[string][]int64{"u-alice/trash": uids(batch + 1), "u-bob/junk": {7}, "u-carol/trash": {3}}
	if !reflect.DeepEqual(f.deleted, want) {
		t.Errorf("deleted = %v, want %v", f.deleted, want)
	}
	for _, cutoff := range f.cutoffs {
		if !cutoff.Equal(now.AddDate(0, 0, -30)) {
			t.Fatalf("cutoff = %v, want 30 days before %v", cutoff, now)
		}
	}
}

func TestRun_AMessageRestoredMeanwhileIsLeftAlone(t *testing.T) {
	f := newMail()
	f.deleteErr = map[string]error{"u-carol/trash": store.ErrNoSuchMessage}

	summary, _, err := run(context.Background(), f)

	if err != nil || summary.Failed != 0 || len(f.deleted["u-carol/trash"]) != 0 {
		t.Errorf("Run = %+v, %v, deleted %v; want no failure and nothing deleted for carol", summary, err, f.deleted)
	}
}

// Its messages stay in the table until the mailbox is erased, so the same full
// batch would come back until the run is out of time.
func TestRun_AMailboxDeletedMeanwhileDoesNotHoldUpTheOthers(t *testing.T) {
	f := newMail()
	f.closed = "u-alice"
	ctx, cancel := context.WithTimeout(context.Background(), timeToStop+500*time.Millisecond)
	defer cancel()

	summary, logs, err := run(ctx, f)

	if err != nil || summary != (Summary{Mailboxes: 3, Deleted: 2}) {
		t.Errorf("Run = %+v, %v; want bob's and carol's message deleted", summary, err)
	}
	if strings.Contains(logs, "the next run continues") {
		t.Errorf("logs = %s, want a run that finished", logs)
	}
}

// One mailbox's trouble neither stops the others nor passes unseen.
func TestRun_OneFailingFolderDoesNotStopTheOthers(t *testing.T) {
	f := newMail()
	f.expireErr = map[string]error{"u-alice/junk": errors.New("throttled for alice@company-a.com")}
	f.deleteErr = map[string]error{"u-alice/trash": store.ErrContention}

	summary, logs, err := run(context.Background(), f)

	if err == nil || summary.Failed != 2 {
		t.Errorf("Run = %+v, %v; want two failures reported", summary, err)
	}
	if len(f.deleted["u-bob/junk"]) != 1 || len(f.deleted["u-carol/trash"]) != 1 {
		t.Errorf("deleted = %v, want the other mailboxes done", f.deleted)
	}
	if !strings.Contains(logs, "u-alice") || strings.Contains(logs, "@") {
		t.Errorf("logs = %s; want the user ID and no address", logs)
	}
}

func TestRun_FailsWhenItCannotListTheMailboxes(t *testing.T) {
	for name, f := range map[string]*fakeMail{
		"domains": {listErr: errors.New("boom")},
		"users":   {domains: []string{"company-a.com"}, usersErr: errors.New("boom")},
	} {
		if _, _, err := run(context.Background(), f); err == nil {
			t.Errorf("%s: Run returned nil error", name)
		}
	}
}

func TestRun_StopsBeforeItsDeadline(t *testing.T) {
	f := newMail()
	ctx, cancel := context.WithTimeout(context.Background(), timeToStop/2)
	defer cancel()

	summary, logs, err := run(ctx, f)

	if err != nil || summary.Deleted != 0 || len(f.deleted) != 0 {
		t.Errorf("Run = %+v, %v; want nothing started", summary, err)
	}
	if !strings.Contains(logs, "the next run continues") {
		t.Errorf("logs = %s, want a note that the run stopped early", logs)
	}
}

func withDeleted(f *fakeMail) *fakeMail {
	longAgo := now.Add(-48 * time.Hour)
	f.gone = []store.DeletedUser{
		{UserID: "u-dan", Sub: "sub-dan", DeletedAt: longAgo}, {UserID: "u-eve", DeletedAt: now.Add(-settle)}, {UserID: "u-new", DeletedAt: now.Add(-settle / 2)},
	}
	f.batches = map[string]int{"u-dan": 3, "u-eve": 1, "u-new": 1}
	return f
}

// A mailbox deleted moments ago waits for the next run: a request or a queued
// message that was under way may still write to it.
func TestRun_ErasesTheMailboxesDeletedAWhileAgo(t *testing.T) {
	f := withDeleted(newMail())

	summary, logs, err := run(context.Background(), f)

	if err != nil || summary != (Summary{Mailboxes: 3, Deleted: batch + 3, Erased: 2}) {
		t.Errorf("Run = %+v, %v", summary, err)
	}
	if !reflect.DeepEqual(f.erased, []string{"u-dan", "u-eve"}) || f.eraseSize != batch {
		t.Errorf("erased %v in batches of %d, want u-dan and u-eve in batches of %d", f.erased, f.eraseSize, batch)
	}
	if !strings.Contains(logs, `"erased":2`) {
		t.Errorf("logs = %s, want how many were erased", logs)
	}
}

// The last call takes the mailbox off the list, so all else comes before it.
func TestRun_DeletesTheSignInAndTheThreadIndexFirst(t *testing.T) {
	f := withDeleted(newMail())

	if _, _, err := run(context.Background(), f); err != nil {
		t.Fatalf("Run: %v", err)
	}

	want := []string{"sign-in sub-dan", "threads u-dan", "erased u-dan", "threads u-eve", "erased u-eve"}
	if !reflect.DeepEqual(f.steps, want) {
		t.Errorf("steps = %q, want %q", f.steps, want)
	}
}

func TestRun_KeepsAMailboxListedWhileItsSignInIsLeft(t *testing.T) {
	f := withDeleted(newMail())
	f.loginErr = map[string]error{"sub-dan": &smithy.GenericAPIError{Code: "TooManyRequestsException"}}

	summary, logs, err := run(context.Background(), f)

	if err == nil || summary.Failed != 1 || !reflect.DeepEqual(f.erased, []string{"u-eve"}) {
		t.Errorf("Run = %+v, %v, erased %v; want u-dan left for the next run", summary, err, f.erased)
	}
	if !strings.Contains(logs, "u-dan") || !strings.Contains(logs, "TooManyRequestsException") {
		t.Errorf("logs = %s, want the user ID and the cause", logs)
	}
}

func TestRun_ADeletedMailboxThatFailsDoesNotStopTheOthers(t *testing.T) {
	f := withDeleted(newMail())
	f.eraseErr = map[string]error{"u-dan": store.ErrContention}

	summary, logs, err := run(context.Background(), f)

	if err == nil || summary.Failed != 1 || !reflect.DeepEqual(f.erased, []string{"u-eve"}) {
		t.Errorf("Run = %+v, %v, erased %v; want one failure and u-eve erased", summary, err, f.erased)
	}
	if !strings.Contains(logs, "u-dan") || !strings.Contains(logs, "contention") {
		t.Errorf("logs = %s, want the user ID and the cause", logs)
	}
}

// Another run may have finished it since the list was read.
func TestRun_ADeletedMailboxErasedMeanwhileIsNoFailure(t *testing.T) {
	f := withDeleted(newMail())
	f.eraseErr = map[string]error{"u-dan": store.ErrNoSuchUser}

	if summary, _, err := run(context.Background(), f); err != nil || summary.Failed != 0 {
		t.Errorf("Run = %+v, %v; want no failure", summary, err)
	}
}

func TestRun_FailsWhenItCannotListTheDeletedMailboxes(t *testing.T) {
	f := newMail()
	f.goneErr = errors.New("boom")

	if summary, _, err := run(context.Background(), f); err == nil || summary.Deleted != batch+3 {
		t.Errorf("Run = %+v, %v; want an error after the old mail is deleted", summary, err)
	}
}

func TestRun_StopsErasingBeforeItsDeadline(t *testing.T) {
	f := withDeleted(&fakeMail{})
	ctx, cancel := context.WithTimeout(context.Background(), timeToStop/2)
	defer cancel()

	summary, logs, err := run(ctx, f)

	if err != nil || summary.Erased != 0 || len(f.erased) != 0 {
		t.Errorf("Run = %+v, %v, erased %v; want nothing started", summary, err, f.erased)
	}
	if !strings.Contains(logs, "the next run continues") {
		t.Errorf("logs = %s, want a note that the run stopped early", logs)
	}
}
