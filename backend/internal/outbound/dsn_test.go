package outbound

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func sampleReport() Report {
	return Report{
		ID:        "dsn-01OUT-abc123",
		Domain:    "company-a.com",
		To:        "hello@company-a.com",
		Subject:   "สวัสดี: plans",
		InReplyTo: "<01OUT@company-a.com>",
		Date:      time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
		Failures: []Failure{
			{Recipient: "carol@example.org", Status: "5.1.1", Diagnostic: "smtp; 550 5.1.1 user unknown"},
			{Recipient: "dave@example.org", Diagnostic: "mailbox full\r\nInjected: header"},
		},
	}
}

func TestBuildDSN_IsADeliveryReportTheReaderUnderstands(t *testing.T) {
	raw, err := BuildDSN(sampleReport())
	if err != nil {
		t.Fatalf("BuildDSN: %v", err)
	}

	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !bytes.Contains(raw, []byte("multipart/report")) || !bytes.Contains(raw, []byte("report-type=delivery-status")) {
		t.Error("not a multipart/report of delivery status")
	}
	if len(msg.From) != 1 || msg.From[0].Email != "mailer-daemon@company-a.com" {
		t.Errorf("From = %v, want mailer-daemon of the sender's domain", msg.From)
	}
	if len(msg.To) != 1 || msg.To[0].Email != "hello@company-a.com" {
		t.Errorf("To = %v", msg.To)
	}
	if msg.Subject != "Undeliverable: สวัสดี: plans" {
		t.Errorf("Subject = %q", msg.Subject)
	}
	if msg.MessageID != "dsn-01OUT-abc123@company-a.com" || len(msg.InReplyTo) != 1 || msg.InReplyTo[0] != "01OUT@company-a.com" {
		t.Errorf("Message-ID %q, In-Reply-To %v", msg.MessageID, msg.InReplyTo)
	}
	for _, want := range []string{"carol@example.org", "5.1.1 user unknown", "dave@example.org", "mailbox full"} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("text has no %q:\n%s", want, msg.Text)
		}
	}
}

func TestBuildDSN_WritesMachineReadableStatusAndNoInjectedHeaders(t *testing.T) {
	raw, err := BuildDSN(sampleReport())
	if err != nil {
		t.Fatalf("BuildDSN: %v", err)
	}
	text := string(raw)

	for _, want := range []string{
		"Content-Type: message/delivery-status",
		"Final-Recipient: rfc822; carol@example.org",
		"Status: 5.1.1",
		"Action: failed",
		"Final-Recipient: rfc822; dave@example.org",
		"Status: 5.0.0", // no status given
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report has no %q", want)
		}
	}
	if strings.Contains(text, "\nInjected:") {
		t.Error("a line break in the diagnostic reached the report")
	}
}

func TestBuildDSN_RejectsBadReports(t *testing.T) {
	cases := map[string]func(*Report){
		"bad ID":         func(r *Report) { r.ID = "a/b" },
		"bad domain":     func(r *Report) { r.Domain = "not a domain" },
		"bad sender":     func(r *Report) { r.To = "nobody" },
		"no failures":    func(r *Report) { r.Failures = nil },
		"bad recipient":  func(r *Report) { r.Failures[0].Recipient = "x\r\ny@example.org" },
		"too many fails": func(r *Report) { r.Failures = make([]Failure, MaxRecipients+1) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			r := sampleReport()
			change(&r)
			if _, err := BuildDSN(r); !errors.Is(err, ErrInvalidMessage) {
				t.Errorf("BuildDSN = %v, want ErrInvalidMessage", err)
			}
		})
	}
}

func TestBuildDSN_SaysThatForwardingStopped(t *testing.T) {
	r := sampleReport()
	r.Subject, r.InReplyTo, r.Failures, r.ForwardingStopped = "", "", r.Failures[:1], true

	raw, err := BuildDSN(r)
	if err != nil {
		t.Fatalf("BuildDSN: %v", err)
	}

	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if msg.Subject != "Forwarding has stopped" {
		t.Errorf("Subject = %q", msg.Subject)
	}
	for _, want := range []string{"no longer forwarded", "carol@example.org", "user unknown", "still in this mailbox", "confirm an address"} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("text has no %q:\n%s", want, msg.Text)
		}
	}
	if strings.Contains(msg.Text, "send the message again") || strings.Contains(msg.Text, "Your message could not") {
		t.Errorf("text speaks of a message the user never sent:\n%s", msg.Text)
	}
}

func TestBuildDSN_CutsALongOriginalSubject(t *testing.T) {
	r := sampleReport()
	r.Subject = strings.Repeat("ก", 10000)

	raw, err := BuildDSN(r)

	if err != nil || len(raw) > 8000 {
		t.Errorf("BuildDSN = %d bytes, %v; want the subject cut in the body too", len(raw), err)
	}
}

func TestBuildDSN_KeepsABadStatusOut(t *testing.T) {
	r := sampleReport()
	r.Failures[0].Status = "5.1.1\r\nX: y"

	raw, err := BuildDSN(r)

	if err != nil || bytes.Contains(raw, []byte("X: y")) || !bytes.Contains(raw, []byte("Status: 5.0.0")) {
		t.Errorf("BuildDSN = %v; want the status replaced by 5.0.0", err)
	}
}

type fakeReportObjects struct {
	raw  map[string][]byte
	json map[string]any
	err  error
}

func (o *fakeReportObjects) Put(_ context.Context, key string, body []byte, _ string) error {
	if o.err != nil {
		return o.err
	}
	if o.raw == nil {
		o.raw = map[string][]byte{}
	}
	o.raw[key] = body
	return nil
}

func (o *fakeReportObjects) PutJSON(_ context.Context, key string, v any) error {
	if o.json == nil {
		o.json = map[string]any{}
	}
	o.json[key] = v
	return nil
}

type fakeInbox struct {
	got []store.Delivery
	err error
}

func (b *fakeInbox) Deliver(_ context.Context, d store.Delivery) (store.Delivered, error) {
	if b.err != nil {
		return store.Delivered{}, b.err
	}
	b.got = append(b.got, d)
	return store.Delivered{UID: 1}, nil
}

func TestDeliverReport_StoresTheReportAndPutsItInTheSendersInbox(t *testing.T) {
	objs, box := &fakeReportObjects{}, &fakeInbox{}
	r := sampleReport()

	if err := DeliverReport(context.Background(), objs, box, "u-hello", r); err != nil {
		t.Fatalf("DeliverReport: %v", err)
	}

	raw := objs.raw[DSNPrefix+r.ID]
	if raw == nil {
		t.Fatal("the raw report was not stored")
	}
	if _, ok := objs.json["parsed/"+r.ID+".json"]; !ok {
		t.Error("the parsed report was not stored for the reader")
	}
	if len(box.got) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(box.got))
	}
	d := box.got[0]
	if d.UserID != "u-hello" || d.Folder != routing.FolderInbox || d.SESMessageID != r.ID || d.BlobKey != DSNPrefix+r.ID ||
		d.Size != int64(len(raw)) || !d.InternalDate.Equal(r.Date) || d.Message == nil || d.Seen {
		t.Errorf("delivery = %+v", d)
	}
}

func TestDeliverReport_PassesErrorsOn(t *testing.T) {
	r := sampleReport()
	if err := DeliverReport(context.Background(), &fakeReportObjects{err: errors.New("s3 down")}, &fakeInbox{}, "u-hello", r); err == nil {
		t.Error("DeliverReport with S3 down = nil, want an error")
	}
	err := DeliverReport(context.Background(), &fakeReportObjects{}, &fakeInbox{err: store.ErrQuotaExceeded}, "u-hello", r)
	if !errors.Is(err, store.ErrQuotaExceeded) {
		t.Errorf("DeliverReport to a full mailbox = %v, want ErrQuotaExceeded", err)
	}
	bad := r
	bad.ID = ""
	if err := DeliverReport(context.Background(), &fakeReportObjects{}, &fakeInbox{}, "u-hello", bad); !errors.Is(err, ErrInvalidMessage) {
		t.Errorf("DeliverReport of a bad report = %v, want ErrInvalidMessage", err)
	}
}
