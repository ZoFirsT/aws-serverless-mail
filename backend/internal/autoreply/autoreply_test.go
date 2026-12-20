package autoreply

import (
	"net/mail"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

var genuine = routing.Verdicts{SPF: routing.VerdictPass, DKIM: routing.VerdictPass, DMARC: routing.VerdictPass, Spam: routing.VerdictPass, Virus: routing.VerdictPass}

func incoming() Incoming {
	return Incoming{
		Recipient:  "bob@example.net",
		Folder:     routing.FolderInbox,
		ReturnPath: "alice@example.org",
		Verdicts:   genuine,
		Message: &mailparse.Message{
			MessageID:  "m1@example.org",
			References: []string{"m0@example.org", "bad id with spaces"},
			Subject:    "Chosen by the sender",
			From:       []mailparse.Address{{Name: "Alice", Email: "Alice@Example.org"}},
			To:         []mailparse.Address{{Email: "Bob@Example.net"}},
		},
	}
}

func TestSkip_AnswersOnlyMailItsFromDomainVouchesForAndAddressedToTheUser(t *testing.T) {
	if why := Skip(incoming()); why != "" {
		t.Fatalf("a plain message is skipped: %q", why)
	}
	cases := []struct {
		name   string
		change func(*Incoming)
		want   Outcome
	}{
		{"junk", func(in *Incoming) { in.Folder = routing.FolderJunk }, "folder"},
		{"no DMARC", func(in *Incoming) { in.Verdicts.DMARC = "GRAY" }, "unverified"},
		{"DMARC fail", func(in *Incoming) { in.Verdicts.DMARC = routing.VerdictFail }, "unverified"},
		{"spam", func(in *Incoming) { in.Verdicts.Spam = routing.VerdictFail }, "unverified"},
		{"virus", func(in *Incoming) { in.Verdicts.Virus = routing.VerdictFail }, "unverified"},
		{"bounce", func(in *Incoming) { in.ReturnPath = "" }, "program"},
		{"daemon", func(in *Incoming) { in.ReturnPath = "MAILER-DAEMON@example.org" }, "program"},
		{"list owner", func(in *Incoming) { in.ReturnPath = "owner-news@example.org" }, "program"},
		{"list request", func(in *Incoming) { in.ReturnPath = "news-request@example.org" }, "program"},
		{"a bulk sender's return path", func(in *Incoming) { in.ReturnPath = "bounces+x@mailer.example.org" }, "program"},
		{"unparsed", func(in *Incoming) { in.Message = nil }, "unparsed"},
		{"automated", func(in *Incoming) { in.Message.Automated = "list" }, "list"},
		{"two senders", func(in *Incoming) {
			in.Message.From = append(in.Message.From, mailparse.Address{Email: "c@example.org"})
		}, "from"},
		{"noreply from", func(in *Incoming) { in.Message.From = []mailparse.Address{{Email: "noreply+x@example.org"}} }, "program"},
		{"self", func(in *Incoming) { in.Message.From = []mailparse.Address{{Email: "BOB@example.net"}} }, "self"},
		{"not addressed", func(in *Incoming) { in.Message.To = []mailparse.Address{{Email: "team@example.net"}} }, "not-addressed"},
	}
	for _, c := range cases {
		in := incoming()
		msg := *in.Message
		in.Message = &msg
		c.change(&in)
		if got := Skip(in); got != c.want {
			t.Errorf("%s: Skip = %q, want %q", c.name, got, c.want)
		}
	}
	cc := incoming()
	cc.Message.To = nil
	cc.Message.Cc = []mailparse.Address{{Email: "bob@example.net"}}
	if why := Skip(cc); why != "" {
		t.Errorf("addressed by Cc: skipped %q", why)
	}
}

func TestReply_AnswersTheAuthenticatedFromWithoutEchoingTheSubject(t *testing.T) {
	m := Reply(store.Vacation{Enabled: true, Text: "Away until the 3rd."}, "", incoming())

	if m.From != (mail.Address{Address: "bob@example.net"}) || len(m.To) != 1 || m.To[0].Address != "alice@example.org" {
		t.Errorf("from %v to %v", m.From, m.To)
	}
	if m.Subject != DefaultSubject || m.Text != "Away until the 3rd." || m.InReplyTo != "<m1@example.org>" || !m.AutoReply {
		t.Errorf("message = %+v", m)
	}
	if len(m.References) != 2 || m.References[0] != "<m0@example.org>" || m.References[1] != "<m1@example.org>" {
		t.Errorf("references = %v; want the good one, then the message", m.References)
	}
	if err := m.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	if own := Reply(store.Vacation{Subject: "Out of office", Text: "x"}, "", incoming()); own.Subject != "Out of office" {
		t.Errorf("subject = %q", own.Subject)
	}
}

func TestReply_IsSafeWithoutAMessage(t *testing.T) {
	in := incoming()
	in.Message = nil

	m := Reply(store.Vacation{Text: "x"}, "", in)

	if len(m.To) != 0 || m.Validate() == nil {
		t.Errorf("a reply to nothing = %+v; want no recipient, refused", m)
	}
}
