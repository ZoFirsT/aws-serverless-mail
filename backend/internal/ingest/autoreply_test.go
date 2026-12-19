package ingest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/autoreply"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/forwarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

type fakeReplies struct {
	calls []struct {
		userID string
		in     autoreply.Incoming
	}
	outcome autoreply.Outcome
	err     error
}

func (f *fakeReplies) Respond(_ context.Context, userID string, in autoreply.Incoming) (autoreply.Outcome, error) {
	f.calls = append(f.calls, struct {
		userID string
		in     autoreply.Incoming
	}{userID, in})
	return f.outcome, f.err
}

func TestProcess_OffersEachInboxDeliveryForAnAutomaticReply(t *testing.T) {
	f := newFixture()
	replies := &fakeReplies{outcome: autoreply.Sent}
	f.processor.Replies = replies
	n := clean("bob@company-a.com", "carol@company-a.com")
	n.Mail.Source = "alice@example.com"

	if err := f.processor.Process(context.Background(), n); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(replies.calls) != 2 {
		t.Fatalf("offered %d deliveries, want 2", len(replies.calls))
	}
	first := replies.calls[0]
	if first.userID != "u-bob" || first.in.Recipient != "bob@company-a.com" || first.in.Folder != routing.FolderInbox ||
		first.in.ReturnPath != "alice@example.com" || first.in.Verdicts.SPF != "PASS" || first.in.Message == nil || first.in.Message.Subject != "Lunch?" {
		t.Errorf("offered %+v", first)
	}
}

func TestProcess_OffersNoReplyForJunkOrABounce(t *testing.T) {
	f := newFixture()
	replies := &fakeReplies{}
	f.processor.Replies = replies

	spam := notification([]string{"bob@company-a.com"}, "PASS", "PASS", "FAIL", "PASS")
	if err := f.processor.Process(context.Background(), spam); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(replies.calls) != 0 {
		t.Errorf("offered %d deliveries, want none", len(replies.calls))
	}
	if returnPath("<>") != "" || returnPath(" alice@example.com ") != "alice@example.com" {
		t.Errorf("returnPath does not treat a null sender as none")
	}
}

func TestProcess_AFailedReplyDoesNotFailTheDelivery(t *testing.T) {
	f := newFixture()
	logs := &bytes.Buffer{}
	f.processor.Log = slog.New(slog.NewJSONHandler(logs, nil))
	f.processor.Replies = &fakeReplies{err: errors.New("queue down")}

	err := f.processor.Process(context.Background(), clean("bob@company-a.com"))

	if err != nil || !f.mailboxes.ingested["ses1"] {
		t.Errorf("Process = %v, ingested %v; want the message stored and done", err, f.mailboxes.ingested["ses1"])
	}
	if !strings.Contains(logs.String(), "automatic reply failed") || strings.Contains(logs.String(), "@") {
		t.Errorf("logs = %s; want a warning that names no address", logs)
	}
}

type fakeForwards struct {
	calls []forwarding.Incoming
	users []string
	err   error
}

func (f *fakeForwards) Forward(_ context.Context, userID string, in forwarding.Incoming) (forwarding.Outcome, error) {
	f.calls, f.users = append(f.calls, in), append(f.users, userID)
	return forwarding.Sent, f.err
}

func TestProcess_OffersEachInboxDeliveryForForwarding(t *testing.T) {
	f := newFixture()
	forwards := &fakeForwards{}
	f.processor.Forwards = forwards

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com")); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if len(forwards.calls) != 1 {
		t.Fatalf("offered %d, want 1", len(forwards.calls))
	}
	in := forwards.calls[0]
	if forwards.users[0] != "u-bob" || in.Mailbox != "bob@company-a.com" || in.RawKey != "inbound/ses1" || in.SESMessageID != "ses1" ||
		in.Folder != routing.FolderInbox || in.Message == nil {
		t.Errorf("offered %+v", in)
	}
}

// TestProcess_AFailedForwardIsTriedAgainWithTheMessageStored: the queue's
// retry finds the message delivered, and offers it for forwarding once more.
func TestProcess_AFailedForwardIsTriedAgainWithTheMessageStored(t *testing.T) {
	f := newFixture()
	logs := &bytes.Buffer{}
	f.processor.Log = slog.New(slog.NewJSONHandler(logs, nil))
	down := errors.New("queue down")
	forwards := &fakeForwards{err: down}
	f.processor.Forwards = forwards
	n := clean("bob@company-a.com", "nobody@company-a.com")

	err := f.processor.Process(context.Background(), n)

	if !errors.Is(err, down) || f.mailboxes.ingested["ses1"] || strings.Contains(err.Error()+logs.String(), "@") {
		t.Errorf("Process = %v, ingested %v, logs %s; want it tried again, with no address logged", err, f.mailboxes.ingested["ses1"], logs)
	}
	if len(f.mailboxes.deliveries) != 1 || len(f.bouncer.bounces) != 1 {
		t.Errorf("delivered %d, bounced %d; want both done all the same", len(f.mailboxes.deliveries), len(f.bouncer.bounces))
	}

	replies := &fakeReplies{}
	f.processor.Replies = replies
	forwards.err = nil
	f.mailboxes.duplicate = map[string]bool{"u-bob": true}
	if err := f.processor.Process(context.Background(), n); err != nil || len(forwards.calls) != 2 || !f.mailboxes.ingested["ses1"] {
		t.Errorf("the retry = %v after %d offers, ingested %v; want the copy forwarded", err, len(forwards.calls), f.mailboxes.ingested["ses1"])
	}
	if len(replies.calls) != 0 {
		t.Errorf("the retry answered mail that was delivered before: %d replies", len(replies.calls))
	}
}

func TestProcess_JunkIsNotOfferedForForwarding(t *testing.T) {
	spam := newFixture()
	forwards := &fakeForwards{}
	spam.processor.Forwards = forwards
	_ = spam.processor.Process(context.Background(), notification([]string{"bob@company-a.com"}, "PASS", "PASS", "FAIL", "PASS"))
	if len(forwards.calls) != 0 {
		t.Errorf("Junk was offered for forwarding")
	}
}
