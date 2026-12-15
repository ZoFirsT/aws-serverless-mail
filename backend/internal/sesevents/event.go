// Package sesevents turns SES's events of outbound mail (#20) into what the
// sender sees: each recipient's state on the Sent copy, a delivery report
// in the Inbox when a message bounced, and, when a domain's mail bounces or
// is complained about too often, a suspended domain (docs/architecture.md,
// section 5).
package sesevents

import "time"

// SESSource is the EventBridge source of SES's events.
const SESSource = "aws.ses"

// SES event types this package acts on; the rest (opens, clicks) are not
// published by the configuration set and are ignored if they come.
const (
	eventSend      = "Send"
	eventDelivery  = "Delivery"
	eventDelay     = "DeliveryDelay"
	eventBounce    = "Bounce"
	eventComplaint = "Complaint"
	eventReject    = "Reject"
)

// Envelope is an SES event as EventBridge delivers it.
type Envelope struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Detail Detail `json:"detail"`
}

// Detail is the SES event: the message it is about and what happened.
type Detail struct {
	EventType     string     `json:"eventType"`
	Mail          Mail       `json:"mail"`
	Bounce        *Bounce    `json:"bounce,omitempty"`
	Complaint     *Complaint `json:"complaint,omitempty"`
	Delivery      *Delivery  `json:"delivery,omitempty"`
	DeliveryDelay *Delay     `json:"deliveryDelay,omitempty"`
	Reject        *Reject    `json:"reject,omitempty"`
}

// Mail describes the message SES sent.
type Mail struct {
	Timestamp     time.Time           `json:"timestamp"`
	MessageID     string              `json:"messageId"`
	Source        string              `json:"source"`
	Destination   []string            `json:"destination"`
	Tags          map[string][]string `json:"tags"`
	CommonHeaders struct {
		Subject   string `json:"subject"`
		MessageID string `json:"messageId"`
	} `json:"commonHeaders"`
}

// Recipient is one recipient an event names.
type Recipient struct {
	EmailAddress   string `json:"emailAddress"`
	Status         string `json:"status"`
	DiagnosticCode string `json:"diagnosticCode"`
}

// Bounce is a message a recipient's server refused.
type Bounce struct {
	BounceType        string      `json:"bounceType"`
	BounceSubType     string      `json:"bounceSubType"`
	BouncedRecipients []Recipient `json:"bouncedRecipients"`
	Timestamp         time.Time   `json:"timestamp"`
	FeedbackID        string      `json:"feedbackId"`
}

// Complaint is a recipient marking the message as spam.
type Complaint struct {
	ComplainedRecipients []Recipient `json:"complainedRecipients"`
	Timestamp            time.Time   `json:"timestamp"`
	FeedbackID           string      `json:"feedbackId"`
}

// Delivery is a message the recipients' servers accepted.
type Delivery struct {
	Timestamp    time.Time `json:"timestamp"`
	Recipients   []string  `json:"recipients"`
	SMTPResponse string    `json:"smtpResponse"`
}

// Delay is a message SES still tries to deliver.
type Delay struct {
	Timestamp         time.Time   `json:"timestamp"`
	DelayedRecipients []Recipient `json:"delayedRecipients"`
}

// Reject is a message SES refused to send, such as one with a virus.
type Reject struct {
	Reason string `json:"reason"`
}
