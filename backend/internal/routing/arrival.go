package routing

import "github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"

// Arrival is a message just stored in a user's mailbox: by ingest, for mail
// from outside, or by the sender, for mail from a user of the platform.
// Automatic replies and forwarding are offered each one (#23).
type Arrival struct {
	Target Target
	// ReturnPath is the envelope sender; "" is a null sender (a bounce).
	ReturnPath string
	Verdicts   Verdicts
	Message    *mailparse.Message
	// RawKey is the raw message's object key.
	RawKey string
	// MessageID names the message once, for claims: the SES message ID of
	// inbound mail, or the outbound ID of mail the platform sent.
	MessageID string
	// Again is set when an earlier try stored the message already.
	Again bool
}
