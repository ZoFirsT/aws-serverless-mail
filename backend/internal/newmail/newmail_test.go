package newmail

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/autoreply"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/forwarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

type fakeReplies struct {
	calls   []autoreply.Incoming
	users   []string
	outcome autoreply.Outcome
	err     error
}

func (f *fakeReplies) Respond(_ context.Context, userID string, in autoreply.Incoming) (autoreply.Outcome, error) {
	f.users = append(f.users, userID)
	f.calls = append(f.calls, in)
	return f.outcome, f.err
}

type fakeForwards struct {
	calls   []forwarding.Incoming
	users   []string
	outcome forwarding.Outcome
	err     error
}

func (f *fakeForwards) Forward(_ context.Context, userID string, in forwarding.Incoming) (forwarding.Outcome, error) {
	f.users = append(f.users, userID)
	f.calls = append(f.calls, in)
	return f.outcome, f.err
}

var pass = routing.Verdicts{
	SPF: routing.VerdictPass, DKIM: routing.VerdictPass, DMARC: routing.VerdictPass,
	Spam: routing.VerdictPass, Virus: routing.VerdictPass,
}

func arrival(folder routing.Folder) routing.Arrival {
	return routing.Arrival{
		Target: routing.Target{
			UserID: "01USER", Email: "alice@example.com", Folder: folder, Recipient: "sales@example.com",
		},
		ReturnPath: "bob@example.net",
		Verdicts:   pass,
		Message:    &mailparse.Message{Subject: "hello"},
		RawKey:     "outbound/01OUT",
		MessageID:  "01OUT",
	}
}

func logTo(buf *bytes.Buffer) *slog.Logger { return slog.New(slog.NewJSONHandler(buf, nil)) }

func TestOffer_GivesAnInboxArrivalToRepliesAndForwards(t *testing.T) {
	replies := &fakeReplies{outcome: autoreply.Sent}
	forwards := &fakeForwards{outcome: forwarding.Sent}
	var logs bytes.Buffer
	a := arrival(routing.FolderInbox)

	_ = Offers{Replies: replies, Forwards: forwards, Service: "Sender"}.Offer(context.Background(), a, logTo(&logs))

	if len(replies.calls) != 1 || replies.users[0] != "01USER" {
		t.Fatalf("replies = %+v for %v, want one call for 01USER", replies.calls, replies.users)
	}
	got := replies.calls[0]
	if got.Recipient != "sales@example.com" || got.Folder != routing.FolderInbox || got.ReturnPath != "bob@example.net" ||
		got.Verdicts != pass || got.Message != a.Message {
		t.Errorf("reply input = %+v, want the arrival's recipient, folder, return path, verdicts and message", got)
	}
	if len(forwards.calls) != 1 || forwards.users[0] != "01USER" {
		t.Fatalf("forwards = %+v for %v, want one call for 01USER", forwards.calls, forwards.users)
	}
	fwd := forwards.calls[0]
	if fwd.Mailbox != "alice@example.com" || fwd.Folder != routing.FolderInbox || fwd.Verdicts != pass ||
		fwd.Message != a.Message || fwd.RawKey != "outbound/01OUT" || fwd.SESMessageID != "01OUT" {
		t.Errorf("forward input = %+v, want the mailbox, folder, verdicts, message, raw key and message ID", fwd)
	}
	for _, want := range []string{`"AutoReplies":1`, `"Forwards":1`, `"Service":"Sender"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs lack %s:\n%s", want, logs.String())
		}
	}
}

func TestOffer_IgnoresOtherFolders(t *testing.T) {
	replies, forwards := &fakeReplies{}, &fakeForwards{}

	_ = Offers{Replies: replies, Forwards: forwards, Service: "Ingest"}.Offer(context.Background(), arrival(routing.FolderJunk), logTo(&bytes.Buffer{}))

	if len(replies.calls) != 0 || len(forwards.calls) != 0 {
		t.Errorf("calls for a Junk delivery: replies %d, forwards %d; want none", len(replies.calls), len(forwards.calls))
	}
}

func TestOffer_OnlyLogsAFailedReplyButReturnsAFailedForward(t *testing.T) {
	replies := &fakeReplies{err: errors.New("table busy")}
	down := errors.New("queue down")
	forwards := &fakeForwards{err: down}
	var logs bytes.Buffer

	err := Offers{Replies: replies, Forwards: forwards, Service: "Ingest"}.Offer(context.Background(), arrival(routing.FolderInbox), logTo(&logs))

	if !errors.Is(err, down) {
		t.Errorf("Offer = %v, want the failed forward, so that the delivery is tried again", err)
	}
	if err := (Offers{Replies: replies, Service: "Ingest"}).Offer(context.Background(), arrival(routing.FolderInbox), logTo(&logs)); err != nil {
		t.Errorf("Offer with a failed reply = %v, want it only logged", err)
	}
	for _, want := range []string{"automatic reply failed", "forwarding failed", `"ForwardFailures":1`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs lack %q:\n%s", want, logs.String())
		}
	}
}

func TestOffer_LogsWhyNothingWasSent(t *testing.T) {
	replies := &fakeReplies{outcome: autoreply.Outcome("already answered")}
	forwards := &fakeForwards{outcome: forwarding.Outcome("spam")}
	var logs bytes.Buffer

	_ = Offers{Replies: replies, Forwards: forwards, Service: "Ingest"}.Offer(context.Background(), arrival(routing.FolderInbox), logTo(&logs))

	for _, want := range []string{"no automatic reply", "already answered", "not forwarded", "spam"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs lack %q:\n%s", want, logs.String())
		}
	}
	if strings.Contains(logs.String(), `"AutoReplies"`) || strings.Contains(logs.String(), `"Forwards"`) {
		t.Errorf("counted a reply or forward that was not sent:\n%s", logs.String())
	}
}

func TestOffer_StaysQuietWhenBothAreOff(t *testing.T) {
	replies := &fakeReplies{outcome: autoreply.Off}
	forwards := &fakeForwards{outcome: forwarding.Off}
	var logs bytes.Buffer

	_ = Offers{Replies: replies, Forwards: forwards, Service: "Ingest"}.Offer(context.Background(), arrival(routing.FolderInbox), logTo(&logs))

	if logs.Len() != 0 {
		t.Errorf("logged for a user with neither feature on:\n%s", logs.String())
	}
}

func TestOffer_WorksWithoutEitherFeature(t *testing.T) {
	var logs bytes.Buffer

	// Neither set: nothing to offer, and no panic.
	_ = Offers{Service: "Ingest"}.Offer(context.Background(), arrival(routing.FolderInbox), logTo(&logs))

	if logs.Len() != 0 {
		t.Errorf("logged with neither feature set:\n%s", logs.String())
	}
}

// TestOffer_ForwardsButDoesNotAnswerMailDeliveredBefore: the retry is for the
// copy that did not go; the user may have turned the reply on since.
func TestOffer_ForwardsButDoesNotAnswerMailDeliveredBefore(t *testing.T) {
	replies, forwards := &fakeReplies{outcome: autoreply.Sent}, &fakeForwards{outcome: forwarding.Sent}
	a := arrival(routing.FolderInbox)
	a.Again = true

	err := Offers{Replies: replies, Forwards: forwards, Service: "Ingest"}.Offer(context.Background(), a, logTo(&bytes.Buffer{}))

	if err != nil || len(replies.calls) != 0 || len(forwards.calls) != 1 {
		t.Errorf("Offer = %v: replies %d, forwards %d; want the forward only", err, len(replies.calls), len(forwards.calls))
	}
}

func TestOffer_SendsNothingForASuspendedUser(t *testing.T) {
	replies, forwards := &fakeReplies{outcome: autoreply.Sent}, &fakeForwards{outcome: forwarding.Sent}
	a := arrival(routing.FolderInbox)
	a.Target.Suspended = true

	_ = Offers{Replies: replies, Forwards: forwards, Service: "Ingest"}.Offer(context.Background(), a, logTo(&bytes.Buffer{}))

	if len(replies.calls) != 0 || len(forwards.calls) != 0 {
		t.Errorf("calls for a suspended user: replies %d, forwards %d; want none", len(replies.calls), len(forwards.calls))
	}
}

type fakeNotices struct {
	uids []int64
	err  error
}

func (f *fakeNotices) Notify(_ context.Context, _ string, _ routing.Folder, uid int64) error {
	f.uids = append(f.uids, uid)
	return f.err
}

func TestOffer_NotifiesOncePerInboxCopy(t *testing.T) {
	inbox, junk, again, suspended := arrival(routing.FolderInbox), arrival(routing.FolderJunk), arrival(routing.FolderInbox), arrival(routing.FolderInbox)
	inbox.UID, junk.UID, again.Again, suspended.Target.Suspended = 7, 8, true, true
	notices := &fakeNotices{err: errors.New("queue down")}

	for _, a := range []routing.Arrival{inbox, junk, again, suspended} {
		if err := (Offers{Notices: notices}).Offer(context.Background(), a, slog.New(slog.DiscardHandler)); err != nil {
			t.Errorf("Offer = %v: mail must not wait for a notification", err)
		}
	}

	if len(notices.uids) != 1 || notices.uids[0] != 7 {
		t.Errorf("notified of %v, want only the new Inbox copy", notices.uids)
	}
}

// slowNotices is a queue that takes the request and never answers.
type slowNotices struct{}

func (slowNotices) Notify(ctx context.Context, _ string, _ routing.Folder, _ int64) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestOffer_DoesNotWaitLongForASlowQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		if err := (Offers{Notices: slowNotices{}}).Offer(t.Context(), arrival(routing.FolderInbox), slog.New(slog.DiscardHandler)); err != nil {
			t.Errorf("Offer: %v", err)
		}
		if waited := time.Since(start); waited != noticeTimeout {
			t.Errorf("mail waited %s for a notification, want %s", waited, noticeTimeout)
		}
	})
}
