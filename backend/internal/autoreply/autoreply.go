// Package autoreply answers mail for a user who is away (#23): it decides
// which messages may get an automatic reply, following RFC 3834 so that no
// program, list or forged sender is ever answered, and writes the reply.
package autoreply

import (
	"net/mail"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// Window is how long a sender waits for another reply (RFC 3834 suggests days).
const Window = 4 * 24 * time.Hour

// Incoming is a message just delivered to one mailbox.
type Incoming struct {
	// Recipient is the envelope address it came to: the mailbox or an alias.
	Recipient string
	Folder    routing.Folder
	// ReturnPath is the envelope sender, where RFC 3834 sends a reply.
	ReturnPath string
	Verdicts   routing.Verdicts
	Message    *mailparse.Message
}

// programs are local parts that belong to programs, not people.
var programs = []string{"noreply", "no-reply", "donotreply", "do-not-reply", "mailer-daemon", "postmaster", "listserv", "majordomo", "bounce", "bounces"}

func fromProgram(address string) bool {
	local, _, _ := strings.Cut(strings.ToLower(address), "@")
	for _, p := range programs {
		if local == p || strings.HasPrefix(local, p+"+") {
			return true
		}
	}
	return strings.HasPrefix(local, "owner-") || strings.HasSuffix(local, "-request") ||
		strings.HasSuffix(local, "-bounces") || strings.HasPrefix(local, "bounce-")
}

// Skip says why a message gets no reply, or "" when it may. It never names
// an address, so it can be logged.
func Skip(in Incoming) string {
	msg := in.Message
	switch {
	case in.Folder != routing.FolderInbox:
		return "folder"
	case !in.Verdicts.ShouldBounce():
		// The same test as a bounce: a reply to a forged sender is backscatter (ADR-008).
		return "unverified"
	case in.ReturnPath == "" || fromProgram(in.ReturnPath):
		return "program"
	case msg == nil:
		return "unparsed"
	case msg.Automated != "":
		return msg.Automated
	case strings.EqualFold(in.ReturnPath, in.Recipient):
		return "self"
	case !addressed(msg, in.Recipient):
		return "not-addressed"
	}
	for _, from := range msg.From {
		if fromProgram(from.Email) {
			return "program"
		}
	}
	return ""
}

// addressed is true when the recipient is named in To or Cc: mail that came
// by Bcc or through a list is not answered.
func addressed(msg *mailparse.Message, recipient string) bool {
	for _, list := range [][]mailparse.Address{msg.To, msg.Cc} {
		for _, a := range list {
			if strings.EqualFold(a.Email, recipient) {
				return true
			}
		}
	}
	return false
}

// Reply writes the automatic reply to in, from the address the sender wrote
// to, as the user's name.
func Reply(v store.Vacation, in Incoming, name string) outbound.Message {
	m := outbound.Message{
		From:      mail.Address{Name: name, Address: strings.ToLower(in.Recipient)},
		To:        []mail.Address{{Address: in.ReturnPath}},
		Subject:   v.Subject,
		Text:      v.Text,
		AutoReply: true,
	}
	if m.Subject == "" {
		m.Subject = replySubject(in.Message.Subject)
	}
	if id := in.Message.MessageID; id != "" {
		m.InReplyTo = "<" + id + ">"
		for _, ref := range in.Message.References {
			m.References = append(m.References, "<"+ref+">")
		}
		m.References = append(m.References, m.InReplyTo)
	}
	return m
}

func replySubject(subject string) string {
	if len(subject) >= 3 && strings.EqualFold(subject[:3], "re:") {
		return subject
	}
	return strings.TrimSpace("Re: " + subject)
}
