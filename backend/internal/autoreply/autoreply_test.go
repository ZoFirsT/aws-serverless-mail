package autoreply

import (
	"net/mail"
	"strings"
	"testing"
	"time"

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
			MessageID: "m1@example.org",
			Subject:   "Lunch?",
			From:      []mailparse.Address{{Name: "Alice", Email: "alice@example.org"}},
			To:        []mailparse.Address{{Email: "Bob@Example.net"}},
		},
	}
}

func TestSkip_AnswersOnlyGenuineMailAddressedToTheUser(t *testing.T) {
	if why := Skip(incoming()); why != "" {
		t.Fatalf("a plain message is skipped: %q", why)
	}
	cases := map[string]func(*Incoming){
		"folder":        func(in *Incoming) { in.Folder = routing.FolderJunk },
		"spam":          func(in *Incoming) { in.Verdicts.Spam = routing.VerdictFail },
		"unverified":    func(in *Incoming) { in.Verdicts.SPF = routing.VerdictFail },
		"dmarc":         func(in *Incoming) { in.Verdicts.DMARC = routing.VerdictFail },
		"no sender":     func(in *Incoming) { in.ReturnPath = "" },
		"noreply":       func(in *Incoming) { in.ReturnPath = "no-reply@example.org" },
		"daemon":        func(in *Incoming) { in.ReturnPath = "MAILER-DAEMON@example.org" },
		"bounces":       func(in *Incoming) { in.ReturnPath = "news-bounces@example.org" },
		"list owner":    func(in *Incoming) { in.ReturnPath = "owner-news@example.org" },
		"request":       func(in *Incoming) { in.ReturnPath = "news-request@example.org" },
		"noreply from":  func(in *Incoming) { in.Message.From = []mailparse.Address{{Email: "noreply@example.org"}} },
		"automated":     func(in *Incoming) { in.Message.Automated = "list" },
		"not addressed": func(in *Incoming) { in.Message.To = []mailparse.Address{{Email: "team@example.net"}} },
		"self":          func(in *Incoming) { in.ReturnPath = "bob@example.net" },
	}
	for name, change := range cases {
		in := incoming()
		msg := *in.Message
		in.Message = &msg
		change(&in)
		if Skip(in) == "" {
			t.Errorf("%s: not skipped", name)
		}
	}
	cc := incoming()
	cc.Message.To = nil
	cc.Message.Cc = []mailparse.Address{{Email: "bob@example.net"}}
	if why := Skip(cc); why != "" {
		t.Errorf("addressed by Cc: skipped %q", why)
	}
}

func TestReply_AnswersTheSenderFromTheAddressTheyWrote(t *testing.T) {
	v := store.Vacation{Enabled: true, Text: "Away until the 3rd."}

	m := Reply(v, incoming(), "Bob")

	if m.From != (mail.Address{Name: "Bob", Address: "bob@example.net"}) || len(m.To) != 1 || m.To[0].Address != "alice@example.org" {
		t.Errorf("from %v to %v", m.From, m.To)
	}
	if m.Subject != "Re: Lunch?" || m.Text != "Away until the 3rd." || m.InReplyTo != "<m1@example.org>" || !m.AutoReply {
		t.Errorf("message = %+v", m)
	}
	if len(m.References) != 1 || m.References[0] != "<m1@example.org>" {
		t.Errorf("references = %v", m.References)
	}
	if err := m.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestReply_UsesTheUsersSubjectAndKeepsReOnce(t *testing.T) {
	in := incoming()
	in.Message.Subject = "RE: Lunch?"
	if m := Reply(store.Vacation{Text: "x"}, in, ""); m.Subject != "RE: Lunch?" {
		t.Errorf("subject = %q", m.Subject)
	}
	if m := Reply(store.Vacation{Subject: "Out of office", Text: "x"}, in, ""); m.Subject != "Out of office" {
		t.Errorf("subject = %q", m.Subject)
	}
	in.Message.Subject = ""
	if m := Reply(store.Vacation{Text: "x"}, in, ""); !strings.HasPrefix(m.Subject, "Re:") {
		t.Errorf("subject = %q", m.Subject)
	}
}

func TestWindow(t *testing.T) {
	if Window != 4*24*time.Hour {
		t.Errorf("Window = %v", Window)
	}
}
