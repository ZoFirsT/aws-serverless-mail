package onboarding

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/platformmail"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeSend struct {
	in  []*sesv2.SendEmailInput
	err error
}

func (f *fakeSend) SendEmail(_ context.Context, in *sesv2.SendEmailInput, _ ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error) {
	f.in = append(f.in, in)
	return &sesv2.SendEmailOutput{}, f.err
}

func TestSESNotifier_SendsOneMessageFromThePlatformAddress(t *testing.T) {
	for _, kind := range []NoticeKind{NoticeActive, NoticeFailed} {
		t.Run(string(kind), func(t *testing.T) {
			ses := &fakeSend{}
			n := SESNotifier{Mail: platformmail.Sender{Client: ses, From: "noreply@example.org"}}

			if err := n.Notify(context.Background(), "root@example.org", Notice{Domain: "example.net", Kind: kind}); err != nil {
				t.Fatalf("Notify: %v", err)
			}

			in := ses.in[0]
			subject := aws.ToString(in.Content.Simple.Subject.Data)
			body := aws.ToString(in.Content.Simple.Body.Text.Data)
			if aws.ToString(in.FromEmailAddress) != "noreply@example.org" || len(in.Destination.ToAddresses) != 1 || in.Destination.ToAddresses[0] != "root@example.org" {
				t.Errorf("from %q to %v, want the platform address to one person", aws.ToString(in.FromEmailAddress), in.Destination.ToAddresses)
			}
			if !strings.Contains(subject, "example.net") || !strings.Contains(body, "example.net") || !strings.Contains(body, "โดเมน") {
				t.Errorf("subject %q, body %q: want the domain, in English and Thai", subject, body)
			}
		})
	}
}

func TestSESNotifier_SaysWhenSESRefuses(t *testing.T) {
	n := SESNotifier{Mail: platformmail.Sender{Client: &fakeSend{err: errors.New("throttled")}, From: "noreply@example.org"}}

	if err := n.Notify(context.Background(), "root@example.org", Notice{Domain: "example.net", Kind: NoticeActive}); err == nil {
		t.Fatal("Notify = nil, want the error")
	}
}

type failingSES struct{}

func (failingSES) Status(context.Context, string) (sesidentity.Status, error) {
	return sesidentity.Status{}, errors.New("throttled")
}

func TestRun_ErrorsCountedPerDomain(t *testing.T) {
	t.Run("SES cannot be reached", func(t *testing.T) {
		f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now))
		c := f.checker()
		c.Identities = failingSES{}

		if summary, err := c.Run(context.Background()); err != nil || summary.Errors != 1 {
			t.Errorf("Run = %+v, %v; want one error", summary, err)
		}
	})
	t.Run("the clock cannot be started", func(t *testing.T) {
		f := newFixture(store.DomainInfo{Domain: routing.Domain{Name: "gone.example", Status: routing.DomainPendingDNS}})
		c := f.checker()
		c.Domains = markThrottled{f.domains}

		if summary, err := c.Run(context.Background()); err != nil || summary.Errors != 1 {
			t.Errorf("Run = %+v, %v; want one error", summary, err)
		}
	})
	t.Run("the people to tell cannot be read", func(t *testing.T) {
		f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now))
		c := f.checker()
		c.Domains = auditFails{f.domains}

		if summary, err := c.Run(context.Background()); err != nil || summary.Activated != 1 || len(f.notifier.sent) != 0 {
			t.Errorf("Run = %+v, %v, sent %+v; want it active and nobody told", summary, err, f.notifier.sent)
		}
	})
}

type markFails struct{ *fakeDomains }

func (markFails) MarkChecking(context.Context, string, time.Time) (time.Time, error) {
	return time.Time{}, store.ErrNoSuchDomain
}

type auditFails struct{ *fakeDomains }

func (auditFails) ListAudit(context.Context, string, string, int) (store.AuditPage, error) {
	return store.AuditPage{}, errors.New("throttled")
}

func TestSESNotifier_SaysToMoveTheMailWhenItStillGoesElsewhere(t *testing.T) {
	for _, movesLater := range []bool{true, false} {
		ses := &fakeSend{}
		n := SESNotifier{Mail: platformmail.Sender{Client: ses, From: "noreply@example.org"}}

		if err := n.Notify(context.Background(), "root@example.org", Notice{Domain: "example.net", Kind: NoticeActive, MailElsewhere: movesLater}); err != nil {
			t.Fatalf("Notify: %v", err)
		}

		body := aws.ToString(ses.in[0].Content.Simple.Body.Text.Data)
		if got := strings.Contains(body, "MX record"); got != movesLater {
			t.Errorf("mail elsewhere %t: body %q names the MX record = %t", movesLater, body, got)
		}
	}
}

func TestRun_LogsNoAddressWhenANoticeFails(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now))
	f.notifier.err = &smithyError{code: "MessageRejected", message: "Email address is not verified: boss@example.net"}

	if _, err := f.checker().Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	logs := f.logs.String()
	if strings.Contains(logs, "@") || !strings.Contains(logs, "MessageRejected") {
		t.Errorf("logs = %s; want the error code and no address", logs)
	}
}

func TestRun_TellsNoAdderWhoseAddressIsNoLongerTheirs(t *testing.T) {
	f := newFixture(pendingDomain("example.net", routing.DomainVerifying, now.Add(-80*time.Hour)))
	f.dns.records = nil
	f.domains.address["root@example.org"] = &routing.AddressEntry{Email: "root@example.org", Type: routing.AddressUser, UserID: "u-someone-else"}

	if _, err := f.checker().Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(f.notifier.sent) != 0 {
		t.Errorf("sent = %+v, want nobody told", f.notifier.sent)
	}
}

func TestRun_StopsWhenTimeIsUp(t *testing.T) {
	f := newFixture(
		pendingDomain("example.net", routing.DomainVerifying, now),
		pendingDomain("example.org", routing.DomainVerifying, now),
	)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	summary, err := f.checker().Run(ctx)

	if err != nil || summary.Checked != 0 || len(f.domains.moves) != 0 {
		t.Errorf("Run = %+v, %v; want nothing checked once the time is up", summary, err)
	}
}

func TestRun_ADomainGoneMeanwhileIsNoError(t *testing.T) {
	f := newFixture(store.DomainInfo{Domain: routing.Domain{Name: "gone.example", Status: routing.DomainPendingDNS}})
	c := f.checker()
	c.Domains = markFails{f.domains}

	if summary, err := c.Run(context.Background()); err != nil || summary.Errors != 0 {
		t.Errorf("Run = %+v, %v; want no error", summary, err)
	}
}

type markThrottled struct{ *fakeDomains }

func (markThrottled) MarkChecking(context.Context, string, time.Time) (time.Time, error) {
	return time.Time{}, errors.New("throttled")
}

type smithyError struct{ code, message string }

func (e *smithyError) Error() string                 { return e.code + ": " + e.message }
func (e *smithyError) ErrorCode() string             { return e.code }
func (e *smithyError) ErrorMessage() string          { return e.message }
func (e *smithyError) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }
