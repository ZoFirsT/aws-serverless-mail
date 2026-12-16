package ingest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/autoreply"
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

func TestProcess_OffersNoReplyForJunkDuplicatesOrABounce(t *testing.T) {
	f := newFixture()
	replies := &fakeReplies{}
	f.processor.Replies = replies

	spam := notification([]string{"bob@company-a.com"}, "PASS", "PASS", "FAIL", "PASS")
	if err := f.processor.Process(context.Background(), spam); err != nil {
		t.Fatalf("Process: %v", err)
	}
	f.mailboxes.duplicate = map[string]bool{"u-bob": true}
	f.mailboxes.ingested = map[string]bool{}
	if err := f.processor.Process(context.Background(), clean("bob@company-a.com")); err != nil {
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
