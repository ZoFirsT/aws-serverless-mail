package outbound

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// DSNPrefix is where the bucket keeps delivery reports (#20), apart from
// the outbox, which the sender reads.
const DSNPrefix = "dsn/"

const (
	defaultDSNStatus = "5.0.0"
	dsnSubjectPrefix = "Undeliverable: "

	forwardingStoppedSubject = "Forwarding has stopped"
	maxDiagnosticBytes       = 300
	mailerDaemonName         = "Mail Delivery System"
)

var (
	dsnIDPattern = regexp.MustCompile(`^[0-9A-Za-z-]{1,100}$`)
	// dsnStatusPattern is an RFC 3463 status of a failure.
	dsnStatusPattern = regexp.MustCompile(`^[45]\.[0-9]{1,3}\.[0-9]{1,3}$`)
)

// Failure is one recipient a message did not reach. Status is an RFC 3463
// code such as 5.1.1; Diagnostic is the remote server's reply.
type Failure struct {
	Recipient  string
	Status     string
	Diagnostic string
}

// Report tells a sender that a message did not reach some recipients
// (RFC 3464). ID names the report: its key in the bucket and its delivery
// marker, so one report is delivered once. InReplyTo is the original's
// Message-ID with its angle brackets, so the report joins its thread.
type Report struct {
	ID        string
	Domain    string
	To        string
	Subject   string
	InReplyTo string
	Date      time.Time
	Failures  []Failure
	// ForwardingStopped makes this a notice that the platform no longer
	// forwards the user's mail to the one address that failed, instead of a
	// report about a message they sent.
	ForwardingStopped bool
}

func (r Report) subject() string {
	if r.ForwardingStopped {
		return forwardingStoppedSubject
	}
	return cutRunes(dsnSubjectPrefix+oneLine(r.Subject), MaxSubjectRunes)
}

func (r Report) validate() error {
	switch {
	case !dsnIDPattern.MatchString(r.ID):
		return invalid("report ID")
	case !dnsrecords.IsHostname(r.Domain):
		return invalid("report domain")
	case checkEmail(r.To) != nil:
		return invalid("report sender")
	case len(r.Failures) == 0 || len(r.Failures) > MaxRecipients:
		return invalid("%d failed recipients", len(r.Failures))
	}
	for i, f := range r.Failures {
		if checkEmail(f.Recipient) != nil {
			return invalid("failed recipient %d", i+1)
		}
	}
	return nil
}

// BuildDSN writes a report as multipart/report: a text for the person, and
// a message/delivery-status part for programs. What remote servers said is
// kept to one printable line, so it cannot add headers or parts.
func BuildDSN(r Report) ([]byte, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	var h gomail.Header
	h.SetDate(r.Date)
	h.SetMessageID(r.ID + "@" + r.Domain)
	setAddresses(&h, "From", []mail.Address{{Name: mailerDaemonName, Address: "mailer-daemon@" + r.Domain}})
	setAddresses(&h, "To", []mail.Address{{Address: r.To}})
	h.Set("Subject", encodeText(r.subject()))
	// RFC 3834: no one should auto-reply to a report.
	h.Set("Auto-Submitted", "auto-replied")
	if messageIDPattern.MatchString(r.InReplyTo) {
		h.SetMsgIDList("In-Reply-To", []string{bare(r.InReplyTo)})
		h.SetMsgIDList("References", []string{bare(r.InReplyTo)})
	}
	h.SetContentType("multipart/report", map[string]string{"report-type": "delivery-status"})
	var buf bytes.Buffer
	if err := writeReport(&buf, h, r); err != nil {
		return nil, fmt.Errorf("outbound: build delivery report: %w", err)
	}
	return buf.Bytes(), nil
}

func writeReport(w io.Writer, h gomail.Header, r Report) error {
	mw, err := message.CreateWriter(w, h.Header)
	if err != nil {
		return err
	}
	human, err := mw.CreatePart(inlineHeader("text/plain").Header)
	if err != nil {
		return err
	}
	if err := writeAndClose(human, humanReport(r)); err != nil {
		return err
	}
	var statusHeader message.Header
	statusHeader.SetContentType("message/delivery-status", nil)
	statusHeader.Set("Content-Transfer-Encoding", "7bit")
	status, err := mw.CreatePart(statusHeader)
	if err != nil {
		return err
	}
	if err := writeAndClose(status, deliveryStatus(r)); err != nil {
		return err
	}
	return mw.Close()
}

func humanReport(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "This is the mail system at %s.\r\n\r\n", r.Domain)
	if r.ForwardingStopped {
		b.WriteString("Your new mail is no longer forwarded to the address below, because it does not take the copies.\r\n")
	} else {
		b.WriteString("Your message could not be delivered to the recipients below.\r\n")
	}
	if subject := cutRunes(oneLine(r.Subject), MaxSubjectRunes); subject != "" {
		fmt.Fprintf(&b, "\r\nSubject: %s\r\n", subject)
	}
	for _, f := range r.Failures {
		fmt.Fprintf(&b, "\r\n  %s\r\n    %s", f.Recipient, failureStatus(f))
		if d := cutBytes(oneLine(f.Diagnostic), maxDiagnosticBytes); d != "" {
			fmt.Fprintf(&b, " %s", d)
		}
		b.WriteString("\r\n")
	}
	if r.ForwardingStopped {
		b.WriteString("\r\nAll your mail is still in this mailbox. To forward it again, open Forwarding in the account menu and confirm an address.\r\n")
	} else {
		b.WriteString("\r\nCheck the reason above before you send the message again.\r\n")
	}
	return b.String()
}

// deliveryStatus is the RFC 3464 part, in ASCII.
func deliveryStatus(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Reporting-MTA: dns; %s\r\nArrival-Date: %s\r\n", r.Domain, r.Date.UTC().Format(time.RFC1123Z))
	for _, f := range r.Failures {
		fmt.Fprintf(&b, "\r\nFinal-Recipient: rfc822; %s\r\nAction: failed\r\nStatus: %s\r\n", f.Recipient, failureStatus(f))
		if d := cutBytes(asciiLine(f.Diagnostic), maxDiagnosticBytes); d != "" {
			if !strings.Contains(d, ";") {
				d = "smtp; " + d
			}
			fmt.Fprintf(&b, "Diagnostic-Code: %s\r\n", d)
		}
	}
	return b.String()
}

func failureStatus(f Failure) string {
	if dsnStatusPattern.MatchString(f.Status) {
		return f.Status
	}
	return defaultDSNStatus
}

// oneLine turns control characters into spaces and squeezes the spaces.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)), " ")
}

// asciiLine is oneLine with anything outside printable ASCII as '?'.
func asciiLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII {
			return '?'
		}
		return r
	}, oneLine(s))
}

func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func cutRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

// ReportObjects keeps a report's raw and parsed forms in the bucket.
type ReportObjects interface {
	Put(ctx context.Context, key string, body []byte, contentType string) error
	PutJSON(ctx context.Context, key string, v any) error
}

// ReportInbox delivers a report to a mailbox.
type ReportInbox interface {
	Deliver(ctx context.Context, d store.Delivery) (store.Delivered, error)
}

// DeliverReport builds a report, keeps it in the bucket as the readers
// expect (raw under dsn/, parsed under parsed/), and puts it in the sender's
// Inbox, once per report ID. A full or deleted mailbox is returned as the
// store's error, for the caller to judge.
func DeliverReport(ctx context.Context, objs ReportObjects, inbox ReportInbox, userID string, r Report) error {
	raw, err := BuildDSN(r)
	if err != nil {
		return err
	}
	key := DSNPrefix + r.ID
	if err := objs.Put(ctx, key, raw, "message/rfc822"); err != nil {
		return fmt.Errorf("outbound: store report %s: %w", r.ID, err)
	}
	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("outbound: parse report %s: %w", r.ID, err)
	}
	if err := objs.PutJSON(ctx, "parsed/"+r.ID+".json", msg); err != nil {
		return fmt.Errorf("outbound: store parsed report %s: %w", r.ID, err)
	}
	_, err = inbox.Deliver(ctx, store.Delivery{
		UserID: userID, Folder: routing.FolderInbox, SESMessageID: r.ID, BlobKey: key,
		Size: int64(len(raw)), InternalDate: r.Date, Message: msg,
	})
	if err != nil {
		return fmt.Errorf("outbound: deliver report %s: %w", r.ID, err)
	}
	return nil
}
