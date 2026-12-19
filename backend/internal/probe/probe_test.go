package probe

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/smithy-go"
)

var at = time.Date(2026, 12, 19, 8, 30, 0, 0, time.UTC)

type fakeSES struct {
	in  *sesv2.SendEmailInput
	err error
}

func (f *fakeSES) SendEmail(_ context.Context, in *sesv2.SendEmailInput, _ ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error) {
	f.in = in
	return &sesv2.SendEmailOutput{}, f.err
}

func TestRun_SendsAProbeThatIngestRecognizes(t *testing.T) {
	ses := &fakeSES{}

	err := Prober{Client: ses, From: "no-reply@example.net", Now: func() time.Time { return at }}.Run(context.Background())

	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	to := ses.in.Destination.ToAddresses
	if len(to) != 1 || to[0] != "mail-probe+20261219t0830@example.net" {
		t.Errorf("to = %v", to)
	}
	if from := aws.ToString(ses.in.FromEmailAddress); !Is(to, from, true) {
		t.Errorf("ingest would not recognize the probe from %s to %v", from, to)
	}
}

// A bounced address goes on the account's suppression list, and SES then
// drops all mail to it, also after the fault is fixed.
func TestRun_UsesANewAddressEachTime(t *testing.T) {
	ses := &fakeSES{}
	now := at
	p := Prober{Client: ses, From: "no-reply@example.net", Now: func() time.Time { return now }}
	_ = p.Run(context.Background())
	first := ses.in.Destination.ToAddresses[0]
	now = at.Add(time.Hour)

	_ = p.Run(context.Background())

	if second := ses.in.Destination.ToAddresses[0]; second == first {
		t.Errorf("both probes went to %s", first)
	}
}

func TestRun_FailsWithoutAddressesInTheError(t *testing.T) {
	ses := &fakeSES{err: &smithy.GenericAPIError{Code: "MessageRejected", Message: "Email address is not verified: no-reply@example.net"}}

	if err := (Prober{Client: ses, From: "no-reply@example.net", Now: time.Now}).Run(context.Background()); err == nil || strings.Contains(err.Error(), "@") || !strings.Contains(err.Error(), "MessageRejected") {
		t.Errorf("Run = %v, want the error code and no address", err)
	}
	if err := (Prober{Client: ses, From: "no-reply", Now: time.Now}).Run(context.Background()); err == nil {
		t.Error("Run without a sender domain returned nil")
	}
}

func TestIs(t *testing.T) {
	const probe, from = "mail-probe+20261219t0830@example.net", "no-reply@example.net"
	for name, tc := range map[string]struct {
		to            []string
		from          string
		authenticated bool
		want          bool
	}{
		"a probe":                  {[]string{probe}, from, true, true},
		"in capitals":              {[]string{strings.ToUpper(probe)}, strings.ToUpper(from), true, true},
		"with a display name":      {[]string{probe}, "Mail <" + from + ">", true, true},
		"a forged sender":          {[]string{probe}, from, false, false},
		"another domain's sender":  {[]string{probe}, "a@example.org", true, false},
		"a person's address":       {[]string{"alice@example.net"}, from, true, false},
		"no tag":                   {[]string{"mail-probe@example.net"}, from, true, false},
		"a person gets it as well": {[]string{probe, "alice@example.net"}, from, true, false},
		"no recipient":             {nil, from, true, false},
		"no sender":                {[]string{probe}, "", true, false},
	} {
		if got := Is(tc.to, tc.from, tc.authenticated); got != tc.want {
			t.Errorf("%s: Is = %v, want %v", name, got, tc.want)
		}
	}
}
