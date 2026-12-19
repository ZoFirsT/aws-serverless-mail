package platformmail

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/smithy-go"
)

type fakeSES struct {
	in  []*sesv2.SendEmailInput
	err error
}

func (f *fakeSES) SendEmail(_ context.Context, in *sesv2.SendEmailInput, _ ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error) {
	f.in = append(f.in, in)
	return &sesv2.SendEmailOutput{}, f.err
}

func TestSend_OneMessageFromThePlatformAddress(t *testing.T) {
	ses := &fakeSES{}

	err := Sender{Client: ses, From: "noreply@example.net"}.Send(context.Background(), "alice@elsewhere.org", "Hello / สวัสดี", "text")

	if err != nil || len(ses.in) != 1 {
		t.Fatalf("Send = %v after %d messages", err, len(ses.in))
	}
	in := ses.in[0]
	if aws.ToString(in.FromEmailAddress) != "noreply@example.net" || strings.Join(in.Destination.ToAddresses, ",") != "alice@elsewhere.org" ||
		aws.ToString(in.Content.Simple.Subject.Data) != "Hello / สวัสดี" || aws.ToString(in.Content.Simple.Body.Text.Data) != "text" {
		t.Errorf("sent %+v to %v", in.Content.Simple, in.Destination.ToAddresses)
	}
}

func TestSend_SaysWhenSESRefusesWithoutTheAddress(t *testing.T) {
	refused := errors.New("throttled")

	err := Sender{Client: &fakeSES{err: refused}, From: "noreply@example.net"}.Send(context.Background(), "alice@elsewhere.org", "s", "t")

	if !errors.Is(err, refused) || strings.Contains(err.Error(), "alice") {
		t.Errorf("Send = %v", err)
	}

	// SES's own words can name the recipient, and errors go to the log.
	rejected := &smithy.GenericAPIError{Code: "MessageRejected", Message: "Email address is not verified: alice@elsewhere.org"}

	err = Sender{Client: &fakeSES{err: rejected}, From: "noreply@example.net"}.Send(context.Background(), "alice@elsewhere.org", "s", "t")

	if err == nil || strings.Contains(err.Error(), "alice") || !strings.Contains(err.Error(), "MessageRejected") {
		t.Errorf("Send = %v", err)
	}
}
