package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const rawMessage = "From: Alice <alice@example.com>\r\nTo: bob@company-a.com\r\nSubject: Lunch?\r\n" +
	"Message-ID: <lunch-1@example.com>\r\n\r\nAre you free at noon?\r\n"

var receivedAt = time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)

// --- fakes ---

type fakeMailboxes struct {
	domains    map[string]*routing.Domain
	addresses  map[string]*routing.AddressEntry
	ingested   map[string]bool
	deliveries []store.Delivery
	deliverErr map[string]error
	lookupErr  error
}

func newMailboxes() *fakeMailboxes {
	return &fakeMailboxes{
		domains: map[string]*routing.Domain{
			"company-a.com": {Name: "company-a.com", Status: routing.DomainActive, Type: routing.DomainPrimary},
		},
		addresses: map[string]*routing.AddressEntry{
			"bob@company-a.com":   {Email: "bob@company-a.com", Type: routing.AddressUser, UserID: "u-bob"},
			"carol@company-a.com": {Email: "carol@company-a.com", Type: routing.AddressUser, UserID: "u-carol"},
		},
		ingested:   map[string]bool{},
		deliverErr: map[string]error{},
	}
}

func (f *fakeMailboxes) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	return f.domains[name], f.lookupErr
}

func (f *fakeMailboxes) GetAddress(_ context.Context, email string) (*routing.AddressEntry, error) {
	return f.addresses[email], f.lookupErr
}

func (f *fakeMailboxes) WasIngested(_ context.Context, id string) (bool, error) {
	return f.ingested[id], nil
}

func (f *fakeMailboxes) MarkIngested(_ context.Context, id string) error {
	f.ingested[id] = true
	return nil
}

func (f *fakeMailboxes) Deliver(_ context.Context, d store.Delivery) (store.Delivered, error) {
	if err := f.deliverErr[d.UserID]; err != nil {
		return store.Delivered{}, err
	}
	f.deliveries = append(f.deliveries, d)
	return store.Delivered{UID: int64(len(f.deliveries))}, nil
}

type fakeObjects struct {
	objects map[string][]byte
	json    map[string][]byte
	deleted []string
	getErr  error
}

func newObjects() *fakeObjects {
	return &fakeObjects{objects: map[string][]byte{"inbound/ses-1": []byte(rawMessage)}, json: map[string][]byte{}}
}

func (f *fakeObjects) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	if f.getErr != nil {
		return nil, 0, f.getErr
	}
	data, ok := f.objects[key]
	if !ok {
		return nil, 0, errors.New("no such key")
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
}

func (f *fakeObjects) PutJSON(_ context.Context, key string, v any) error {
	data, err := json.Marshal(v)
	f.json[key] = data
	return err
}

func (f *fakeObjects) Delete(_ context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	return nil
}

type fakeBouncer struct {
	bounces []Bounce
	err     error
}

func (f *fakeBouncer) Bounce(_ context.Context, b Bounce) error {
	f.bounces = append(f.bounces, b)
	return f.err
}

type fixture struct {
	mailboxes *fakeMailboxes
	objects   *fakeObjects
	bouncer   *fakeBouncer
	processor *Processor
}

func newFixture() fixture {
	f := fixture{mailboxes: newMailboxes(), objects: newObjects(), bouncer: &fakeBouncer{}}
	f.processor = &Processor{
		Mailboxes: f.mailboxes, Objects: f.objects, Bouncer: f.bouncer,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return f
}

func notification(recipients []string, spf, dmarc, spam, virus string) Notification {
	n := Notification{NotificationType: "Received"}
	n.Receipt.Timestamp = receivedAt
	n.Receipt.Recipients = recipients
	n.Receipt.SPFVerdict.Status, n.Receipt.DMARCVerdict.Status = spf, dmarc
	n.Receipt.SpamVerdict.Status, n.Receipt.VirusVerdict.Status = spam, virus
	n.Receipt.Action.Type, n.Receipt.Action.ObjectKey = "S3", "inbound/ses-1"
	n.Mail.MessageID = "ses-1"
	n.Mail.CommonHeaders.Subject = "Lunch?"
	return n
}

func clean(recipients ...string) Notification {
	return notification(recipients, "PASS", "PASS", "PASS", "PASS")
}

// --- notification parsing ---

const sesJSON = `{"notificationType":"Received",
 "receipt":{"timestamp":"2026-12-13T03:00:00.000Z","recipients":["bob@company-a.com"],
  "spamVerdict":{"status":"PASS"},"virusVerdict":{"status":"PASS"},"spfVerdict":{"status":"PASS"},
  "dkimVerdict":{"status":"PASS"},"dmarcVerdict":{"status":"GRAY"},
  "action":{"type":"S3","topicArn":"arn:aws:sns:ap-southeast-1:111122223333:t","bucketName":"b","objectKey":"inbound/ses-1"}},
 "mail":{"timestamp":"2026-12-13T03:00:00.000Z","source":"alice@example.com","messageId":"ses-1",
  "commonHeaders":{"from":["Alice <alice@example.com>"],"subject":"Lunch?"}}}`

func TestParseNotification_RawAndSNSWrapped(t *testing.T) {
	envelope, _ := json.Marshal(map[string]string{"Type": "Notification", "Message": sesJSON})
	for name, body := range map[string]string{"raw": sesJSON, "SNS envelope": string(envelope)} {
		t.Run(name, func(t *testing.T) {
			n, err := ParseNotification(body)

			if err != nil {
				t.Fatalf("ParseNotification() error: %v", err)
			}
			if n.Mail.MessageID != "ses-1" || n.Receipt.Action.ObjectKey != "inbound/ses-1" {
				t.Errorf("ids = %q, %q", n.Mail.MessageID, n.Receipt.Action.ObjectKey)
			}
			want := routing.Verdicts{SPF: "PASS", DKIM: "PASS", DMARC: "GRAY", Spam: "PASS", Virus: "PASS"}
			if got := n.Verdicts(); got != want {
				t.Errorf("Verdicts() = %+v, want %+v", got, want)
			}
			if !n.Receipt.Timestamp.Equal(receivedAt) || !reflect.DeepEqual(n.Receipt.Recipients, []string{"bob@company-a.com"}) {
				t.Errorf("receipt = %+v", n.Receipt)
			}
		})
	}
}

func TestParseNotification_RejectsUnusableNotifications(t *testing.T) {
	tests := map[string]string{
		"not JSON":             "{",
		"not a receipt":        strings.Replace(sesJSON, `"Received"`, `"Bounce"`, 1),
		"not an S3 action":     strings.Replace(sesJSON, `"type":"S3"`, `"type":"Lambda"`, 1),
		"missing object key":   strings.Replace(sesJSON, `"objectKey":"inbound/ses-1"`, `"objectKey":""`, 1),
		"message ID with hash": strings.Replace(sesJSON, `"messageId":"ses-1"`, `"messageId":"a#b"`, 1),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseNotification(body); !errors.Is(err, ErrInvalidNotification) {
				t.Errorf("ParseNotification() error = %v, want ErrInvalidNotification", err)
			}
		})
	}
}

// --- processing ---

func TestProcess_DeliversParsedMessageToEachMailbox(t *testing.T) {
	f := newFixture()

	err := f.processor.Process(context.Background(), clean("bob@company-a.com", "carol@company-a.com"))

	if err != nil {
		t.Fatalf("Process() error: %v", err)
	}
	if len(f.mailboxes.deliveries) != 2 {
		t.Fatalf("deliveries = %+v", f.mailboxes.deliveries)
	}
	d := f.mailboxes.deliveries[0]
	if d.UserID != "u-bob" || d.Folder != routing.FolderInbox || d.SESMessageID != "ses-1" ||
		d.BlobKey != "inbound/ses-1" || d.Size != int64(len(rawMessage)) || !d.InternalDate.Equal(receivedAt) {
		t.Errorf("delivery = %+v", d)
	}
	if d.Message == nil || d.Message.Subject != "Lunch?" || d.Message.Snippet != "Are you free at noon?" {
		t.Errorf("parsed message = %+v", d.Message)
	}
	if _, ok := f.objects.json["parsed/ses-1.json"]; !ok {
		t.Error("parsed/ses-1.json was not written")
	}
	if !f.mailboxes.ingested["ses-1"] || len(f.objects.deleted) != 0 || len(f.bouncer.bounces) != 0 {
		t.Errorf("ingested=%v deleted=%v bounces=%v", f.mailboxes.ingested, f.objects.deleted, f.bouncer.bounces)
	}
}

func TestProcess_SkipsMessagesAlreadyIngested(t *testing.T) {
	f := newFixture()
	f.mailboxes.ingested["ses-1"] = true

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com")); err != nil {
		t.Fatalf("Process() error: %v", err)
	}
	if len(f.mailboxes.deliveries) != 0 {
		t.Errorf("delivered again: %+v", f.mailboxes.deliveries)
	}
}

func TestProcess_VirusDeletesTheRawMessage(t *testing.T) {
	f := newFixture()

	err := f.processor.Process(context.Background(), notification([]string{"bob@company-a.com"}, "PASS", "PASS", "PASS", "FAIL"))

	if err != nil {
		t.Fatalf("Process() error: %v", err)
	}
	if len(f.mailboxes.deliveries) != 0 || !reflect.DeepEqual(f.objects.deleted, []string{"inbound/ses-1"}) {
		t.Errorf("deliveries=%v deleted=%v", f.mailboxes.deliveries, f.objects.deleted)
	}
	if !f.mailboxes.ingested["ses-1"] {
		t.Error("virus message not marked ingested")
	}
}

func TestProcess_UnknownRecipientIsBouncedAndRawDeleted(t *testing.T) {
	f := newFixture()

	if err := f.processor.Process(context.Background(), clean("ghost@company-a.com")); err != nil {
		t.Fatalf("Process() error: %v", err)
	}

	want := []Bounce{{
		SESMessageID: "ses-1", Sender: "MAILER-DAEMON@company-a.com",
		Recipients: []BouncedRecipient{{Email: "ghost@company-a.com", Reason: ReasonDoesNotExist}},
	}}
	if !reflect.DeepEqual(f.bouncer.bounces, want) {
		t.Errorf("bounces = %+v, want %+v", f.bouncer.bounces, want)
	}
	if !reflect.DeepEqual(f.objects.deleted, []string{"inbound/ses-1"}) {
		t.Errorf("deleted = %v; mail for nobody must not be kept", f.objects.deleted)
	}
}

func TestProcess_ForgedSenderIsNotBounced(t *testing.T) {
	f := newFixture()

	err := f.processor.Process(context.Background(), notification([]string{"ghost@company-a.com"}, "FAIL", "PASS", "PASS", "PASS"))

	if err != nil || len(f.bouncer.bounces) != 0 {
		t.Errorf("err=%v bounces=%v; want no backscatter", err, f.bouncer.bounces)
	}
}

func TestProcess_FullMailboxIsBouncedOthersStillDelivered(t *testing.T) {
	f := newFixture()
	f.mailboxes.deliverErr["u-bob"] = store.ErrQuotaExceeded

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com", "carol@company-a.com")); err != nil {
		t.Fatalf("Process() error: %v", err)
	}

	if len(f.mailboxes.deliveries) != 1 || f.mailboxes.deliveries[0].UserID != "u-carol" {
		t.Errorf("deliveries = %+v", f.mailboxes.deliveries)
	}
	if len(f.bouncer.bounces) != 1 || f.bouncer.bounces[0].Recipients[0] != (BouncedRecipient{Email: "bob@company-a.com", Reason: ReasonExceededQuota}) {
		t.Errorf("bounces = %+v", f.bouncer.bounces)
	}
}

func TestProcess_UnreadableMessageIsStillDelivered(t *testing.T) {
	f := newFixture()
	f.objects.objects["inbound/ses-1"] = []byte("garbage without a header separator \x00")

	if err := f.processor.Process(context.Background(), clean("bob@company-a.com")); err != nil {
		t.Fatalf("Process() error: %v", err)
	}

	if len(f.mailboxes.deliveries) != 1 {
		t.Fatalf("deliveries = %+v; an unreadable message must not be dropped", f.mailboxes.deliveries)
	}
	msg := f.mailboxes.deliveries[0].Message
	if msg.Subject != "Lunch?" || len(msg.Warnings) == 0 {
		t.Errorf("fallback message = %+v, want the SES subject and a warning", msg)
	}
}

func TestProcess_TransientErrorsAreReturnedAndNotMarked(t *testing.T) {
	tests := map[string]func(*fixture){
		"directory": func(f *fixture) { f.mailboxes.lookupErr = errors.New("throttled") },
		"S3 read":   func(f *fixture) { f.objects.getErr = errors.New("timeout") },
		"delivery":  func(f *fixture) { f.mailboxes.deliverErr["u-bob"] = errors.New("conflict") },
	}
	for name, breakIt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			breakIt(&f)

			err := f.processor.Process(context.Background(), clean("bob@company-a.com"))

			if err == nil || f.mailboxes.ingested["ses-1"] {
				t.Errorf("err=%v ingested=%v; want an error and no marker so SQS retries", err, f.mailboxes.ingested["ses-1"])
			}
		})
	}
}

func TestProcess_BounceFailureDoesNotFailTheMessage(t *testing.T) {
	f := newFixture()
	f.bouncer.err = errors.New("message too old to bounce")

	err := f.processor.Process(context.Background(), clean("ghost@company-a.com"))

	if err != nil || !f.mailboxes.ingested["ses-1"] {
		t.Errorf("err=%v ingested=%v; a failed bounce is logged, not retried", err, f.mailboxes.ingested["ses-1"])
	}
}

func TestProcess_MissingUserStateIsSkippedNotRetried(t *testing.T) {
	f := newFixture()
	f.mailboxes.deliverErr["u-bob"] = store.ErrNoSuchUser

	err := f.processor.Process(context.Background(), clean("bob@company-a.com", "carol@company-a.com"))

	if err != nil || len(f.mailboxes.deliveries) != 1 {
		t.Errorf("err=%v deliveries=%+v", err, f.mailboxes.deliveries)
	}
}

// --- SQS handler ---

func TestHandler_ReportsOnlyFailedRecords(t *testing.T) {
	f := newFixture()
	h := Handler{Processor: f.processor, Log: f.processor.Log}
	event := events.SQSEvent{Records: []events.SQSMessage{
		{MessageId: "good", Body: sesJSON},
		{MessageId: "bad", Body: "not json"},
	}}

	resp, err := h.Handle(context.Background(), event)

	if err != nil {
		t.Fatalf("Handle() error: %v", err)
	}
	want := []events.SQSBatchItemFailure{{ItemIdentifier: "bad"}}
	if !reflect.DeepEqual(resp.BatchItemFailures, want) {
		t.Errorf("BatchItemFailures = %+v, want %+v", resp.BatchItemFailures, want)
	}
	if len(f.mailboxes.deliveries) != 1 {
		t.Errorf("good record not delivered: %+v", f.mailboxes.deliveries)
	}
}

func TestFallbackMessage_UsesSESHeaders(t *testing.T) {
	n := clean("bob@company-a.com")
	n.Mail.CommonHeaders.From = []string{"Alice <alice@example.com>"}

	msg := fallbackMessage(n, errors.New("bad MIME"))

	want := []mailparse.Address{{Name: "Alice", Email: "alice@example.com"}}
	if !reflect.DeepEqual(msg.From, want) || msg.Subject != "Lunch?" || msg.Snippet == "" {
		t.Errorf("fallbackMessage() = %+v", msg)
	}
}
