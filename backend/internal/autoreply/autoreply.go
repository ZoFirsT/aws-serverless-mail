// Package autoreply answers mail for a user who is away (#23): it decides
// which messages may get an automatic reply, following RFC 3834 so that no
// program, list or forged sender is ever answered, and writes the reply.
package autoreply

import (
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	// Window is how long a sender waits for another reply (RFC 3834 suggests days).
	Window = 4 * 24 * time.Hour
	// DailyLimit bounds one user's automatic replies a day, apart from what
	// they may send, so mail cannot turn the replies into a flood (#23).
	DailyLimit = 50
	// DefaultSubject is the reply's subject when the user sets none. The
	// incoming subject is never echoed: a sender could choose it.
	DefaultSubject = "Automatic reply"
)

// Outcome says what became of a message offered for a reply. It never
// names an address, so it can be logged.
type Outcome string

// The outcomes besides the reasons Skip gives.
const (
	Sent        Outcome = "sent"
	Off         Outcome = "off"
	Recent      Outcome = "recent"
	Limit       Outcome = "limit"
	NotSendable Outcome = "not-sendable"
	Invalid     Outcome = "invalid"
)

// Incoming is a message just delivered to one mailbox.
type Incoming struct {
	// Recipient is the envelope address it came to: the mailbox or an alias.
	Recipient string
	Folder    routing.Folder
	// ReturnPath is the envelope sender; a null one marks a bounce.
	ReturnPath string
	Verdicts   routing.Verdicts
	Message    *mailparse.Message
}

// programs are local parts that belong to programs, not people.
var programs = map[string]bool{
	"noreply": true, "no-reply": true, "donotreply": true, "do-not-reply": true, "mailer-daemon": true,
	"postmaster": true, "listserv": true, "majordomo": true, "bounce": true, "bounces": true,
}

func fromProgram(address string) bool {
	local, _, _ := strings.Cut(strings.ToLower(address), "@")
	base, _, _ := strings.Cut(local, "+")
	return programs[base] || strings.HasPrefix(local, "owner-") || strings.HasSuffix(local, "-request") ||
		strings.HasSuffix(local, "-bounces") || strings.HasPrefix(local, "bounce-")
}

// Skip says why a message gets no reply, or "" when it may. A reply goes to
// the From address, so only mail whose From domain vouches for it (DMARC
// pass) is answered: a sender cannot point a reply at someone else.
func Skip(in Incoming) Outcome {
	msg, v := in.Message, in.Verdicts
	switch {
	case in.Folder != routing.FolderInbox:
		return "folder"
	case v.DMARC != routing.VerdictPass || v.Spam == routing.VerdictFail || v.Virus == routing.VerdictFail:
		return "unverified"
	case in.ReturnPath == "" || fromProgram(in.ReturnPath):
		return "program"
	case msg == nil:
		return "unparsed"
	case msg.Automated != "":
		return Outcome(msg.Automated)
	case len(msg.From) != 1:
		return "from"
	case fromProgram(msg.From[0].Email):
		return "program"
	case strings.EqualFold(msg.From[0].Email, in.Recipient):
		return "self"
	case !addressed(msg, in.Recipient):
		return "not-addressed"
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

// safeID is a Message-ID fit to quote: printable, without spaces or brackets.
var safeID = regexp.MustCompile(`^[!-;=?-~]{1,250}@[!-;=?-~]{1,250}$`)

// Reply writes the automatic reply to a message Skip passed: from the address
// written to, under the user's sender name, to the From address, with the
// user's subject or DefaultSubject.
// It is nil-safe, but a message Skip refuses gets a reply with no recipient,
// which Validate refuses.
func Reply(v store.Vacation, name string, in Incoming) outbound.Message {
	m := outbound.Message{
		From:      mail.Address{Name: name, Address: strings.ToLower(in.Recipient)},
		Subject:   v.Subject,
		Text:      v.Text,
		AutoReply: true,
	}
	if m.Subject == "" {
		m.Subject = DefaultSubject
	}
	msg := in.Message
	if msg == nil || len(msg.From) != 1 {
		return m
	}
	m.To = []mail.Address{{Address: strings.ToLower(msg.From[0].Email)}}
	if safeID.MatchString(msg.MessageID) {
		m.InReplyTo = "<" + msg.MessageID + ">"
		for _, ref := range msg.References {
			if safeID.MatchString(ref) {
				m.References = append(m.References, "<"+ref+">")
			}
		}
		m.References = append(m.References, m.InReplyTo)
	}
	return m
}
