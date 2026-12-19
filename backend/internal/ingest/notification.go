// Package ingest turns SES receipt notifications into stored mail: it routes
// the envelope recipients, parses the raw message from S3 once, delivers a
// copy to each mailbox and bounces unknown recipients (architecture section 4).
package ingest

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// ErrInvalidNotification means the SQS body is not a usable SES S3-action receipt.
var ErrInvalidNotification = errors.New("ingest: invalid SES notification")

// SES message IDs are alphanumeric; anything else could escape the object key.
var messageIDPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,128}$`)

type verdict struct {
	Status string `json:"status"`
}

// Notification is the SES receiving notification for an S3 action.
type Notification struct {
	NotificationType string `json:"notificationType"`
	Receipt          struct {
		Timestamp    time.Time `json:"timestamp"`
		Recipients   []string  `json:"recipients"`
		SpamVerdict  verdict   `json:"spamVerdict"`
		VirusVerdict verdict   `json:"virusVerdict"`
		SPFVerdict   verdict   `json:"spfVerdict"`
		DKIMVerdict  verdict   `json:"dkimVerdict"`
		DMARCVerdict verdict   `json:"dmarcVerdict"`
		Action       struct {
			Type       string `json:"type"`
			BucketName string `json:"bucketName"`
			ObjectKey  string `json:"objectKey"`
		} `json:"action"`
	} `json:"receipt"`
	Mail struct {
		Timestamp     time.Time `json:"timestamp"`
		Source        string    `json:"source"`
		MessageID     string    `json:"messageId"`
		CommonHeaders struct {
			From    []string `json:"from"`
			Subject string   `json:"subject"`
		} `json:"commonHeaders"`
	} `json:"mail"`
}

// ParseNotification reads an SQS body: the SES JSON itself (raw message
// delivery) or wrapped in an SNS envelope.
func ParseNotification(body string) (Notification, error) {
	var envelope struct {
		Type    string `json:"Type"`
		Message string `json:"Message"`
	}
	if json.Unmarshal([]byte(body), &envelope) == nil && envelope.Type == "Notification" && envelope.Message != "" {
		body = envelope.Message
	}
	var n Notification
	if err := json.Unmarshal([]byte(body), &n); err != nil {
		return Notification{}, fmt.Errorf("%w: %w", ErrInvalidNotification, err)
	}
	switch {
	case n.NotificationType != "Received":
		return Notification{}, fmt.Errorf("%w: type %q", ErrInvalidNotification, n.NotificationType)
	case n.Receipt.Action.Type != "S3" || n.Receipt.Action.ObjectKey == "":
		return Notification{}, fmt.Errorf("%w: not an S3 action with an object key", ErrInvalidNotification)
	case !messageIDPattern.MatchString(n.Mail.MessageID):
		return Notification{}, fmt.Errorf("%w: message ID %q", ErrInvalidNotification, n.Mail.MessageID)
	}
	return n, nil
}

// Verdicts returns the SES checks in the form routing uses.
func (n Notification) Verdicts() routing.Verdicts {
	r := n.Receipt
	return routing.Verdicts{
		SPF: r.SPFVerdict.Status, DKIM: r.DKIMVerdict.Status, DMARC: r.DMARCVerdict.Status,
		Spam: r.SpamVerdict.Status, Virus: r.VirusVerdict.Status,
	}
}

// receivedAt is when SES accepted the message; it orders the mailbox, since
// the Date header is set by the sender.
func (n Notification) receivedAt() time.Time {
	if !n.Receipt.Timestamp.IsZero() {
		return n.Receipt.Timestamp
	}
	return n.Mail.Timestamp
}

// from is the first From address as the message wrote it, or "".
func (n Notification) from() string {
	if len(n.Mail.CommonHeaders.From) == 0 {
		return ""
	}
	return n.Mail.CommonHeaders.From[0]
}
