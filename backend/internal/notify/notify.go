// Package notify tells a user's devices of new mail (#28). Deliveries only
// put an event on a queue, so mail never waits for a push service; the
// notifier reads the queue and sends to the devices the user turned on.
package notify

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/webpush"
)

// A notification shows about this much, and a push takes at most 4 KB.
const (
	maxSenderChars  = 100
	maxSubjectChars = 200
)

// arrived names a message that was just stored. It holds no mail.
type arrived struct {
	UserID string `json:"userId"`
	Folder string `json:"folder"`
	UID    int64  `json:"uid"`
}

// SQSAPI is the part of SQS the Queue uses.
type SQSAPI interface {
	SendMessage(ctx context.Context, in *sqs.SendMessageInput, opts ...func(*sqs.Options)) (*sqs.SendMessageOutput, error)
}

// Queue is the side of the deliveries (newmail.Notices).
type Queue struct {
	SQS SQSAPI
	URL string
}

// Notify asks for the user's devices to be told of a message.
func (q Queue) Notify(ctx context.Context, userID string, folder routing.Folder, uid int64) error {
	body, err := json.Marshal(arrived{UserID: userID, Folder: string(folder), UID: uid})
	if err != nil {
		return fmt.Errorf("notify: encode an event: %w", err)
	}
	if _, err := q.SQS.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: aws.String(q.URL), MessageBody: aws.String(string(body))}); err != nil {
		return fmt.Errorf("notify: queue an event: %w", err)
	}
	return nil
}

// Store is what the notifier reads, and the devices it forgets.
type Store interface {
	PushDevices(ctx context.Context, userID string) ([]store.PushDevice, error)
	RemovePushDevice(ctx context.Context, userID, id string) error
	GetNotificationSettings(ctx context.Context, userID string) (store.NotificationSettings, error)
	GetMessage(ctx context.Context, userID, folder string, uid int64) (*store.Message, error)
}

// Pusher sends to one device (webpush.Sender).
type Pusher interface {
	Send(ctx context.Context, to webpush.Subscription, message []byte) error
}

// Notifier is the SQS-triggered function.
type Notifier struct {
	Store Store
	Push  Pusher
	Now   func() time.Time
	Log   *slog.Logger
}

// Handle tells devices of one batch of messages. It reports only the events
// that failed, so SQS tries those again.
func (n Notifier) Handle(ctx context.Context, batch events.SQSEvent) (events.SQSEventResponse, error) {
	var response events.SQSEventResponse
	for _, record := range batch.Records {
		var m arrived
		if err := json.Unmarshal([]byte(record.Body), &m); err != nil {
			// Another try cannot read it either.
			n.Log.Error("dropping an event that cannot be read", "sqsMessageId", record.MessageId)
			continue
		}
		if err := n.notify(ctx, m); err != nil {
			n.Log.Error("notification failed", "sqsMessageId", record.MessageId, "userId", m.UserID, "error", err.Error())
			response.BatchItemFailures = append(response.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: record.MessageId})
		}
	}
	return response, nil
}

func (n Notifier) notify(ctx context.Context, m arrived) error {
	devices, err := n.Store.PushDevices(ctx, m.UserID)
	if err != nil || len(devices) == 0 {
		return err
	}
	settings, err := n.Store.GetNotificationSettings(ctx, m.UserID)
	if err != nil || settings.Quiet.At(n.Now()) {
		return err
	}
	// Gone: moved or deleted since. Seen: the user has it open.
	msg, err := n.Store.GetMessage(ctx, m.UserID, m.Folder, m.UID)
	if err != nil || msg == nil || slices.Contains(msg.Flags, `\Seen`) {
		return err
	}
	var name, address string
	if len(msg.From) > 0 {
		name, address = msg.From[0].Name, msg.From[0].Email
	}
	if !settings.Wants(address) {
		return nil
	}
	p := payload{UID: m.UID}
	if !settings.HideSubject {
		p.From, p.Subject = oneLine(cmp.Or(name, address), maxSenderChars), oneLine(msg.Subject, maxSubjectChars)
	}
	text, err := p.encode()
	if err != nil {
		return err
	}
	return n.send(ctx, m.UserID, devices, text)
}

// send tells every device at once. It fails, for another try, only if no
// device got the message: a second try would tell the others twice.
func (n Notifier) send(ctx context.Context, userID string, devices []store.PushDevice, text []byte) error {
	results := make([]error, len(devices))
	var all sync.WaitGroup
	for i, d := range devices {
		all.Go(func() {
			results[i] = n.Push.Send(ctx, webpush.Subscription{Endpoint: d.Endpoint, P256dh: d.P256dh, Auth: d.Auth}, text)
		})
	}
	all.Wait()
	sent := 0
	var unavailable error
	for i, err := range results {
		switch {
		case err == nil:
			sent++
		case errors.Is(err, webpush.ErrGone):
			n.Log.Info("forgetting a device that is gone", "userId", userID, "deviceId", devices[i].ID)
			if err := n.Store.RemovePushDevice(ctx, userID, devices[i].ID); err != nil {
				n.Log.Warn("device not removed", "userId", userID, "error", err.Error())
			}
		default:
			n.Log.Warn("device not notified", "userId", userID, "deviceId", devices[i].ID, "error", err.Error())
			if errors.Is(err, webpush.ErrUnavailable) {
				unavailable = err
			}
		}
	}
	n.Log.Info("devices notified", "userId", userID, "sent", sent, "of", len(devices))
	if sent > 0 {
		return nil
	}
	return unavailable
}

// payload is what web/public/sw.js shows. Without a sender and a subject it
// shows only that there is new mail.
type payload struct {
	UID     int64  `json:"uid"`
	From    string `json:"from,omitempty"`
	Subject string `json:"subject,omitempty"`
}

func (p payload) encode() ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // a "<" would take six bytes of the few there are
	if err := enc.Encode(p); err != nil {
		return nil, fmt.Errorf("notify: encode a message: %w", err)
	}
	return bytes.TrimSpace(out.Bytes()), nil
}

// oneLine is the start of a text that a stranger wrote, without characters
// that could make the rest of the notification read as something else.
func oneLine(s string, most int) string {
	visible := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.In(r, unicode.Cc, unicode.Bidi_Control):
			return -1
		}
		return r
	}, s)
	r := []rune(strings.Join(strings.Fields(visible), " "))
	return string(r[:min(len(r), most)])
}
