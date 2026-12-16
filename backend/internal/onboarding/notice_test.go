package onboarding

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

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
			n := SESNotifier{Client: ses, From: "noreply@example.org"}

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
	n := SESNotifier{Client: &fakeSend{err: errors.New("throttled")}, From: "noreply@example.org"}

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
		c.Domains = markFails{f.domains}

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

func TestRecordChecks(t *testing.T) {
	if hasDMARC([]string{"v=DMARC1; p=none", "v=DMARC1; p=reject"}) {
		t.Error("two DMARC records pass, want them refused")
	}
	if spfAllowsSES([]string{"v=spf1 include:_spf.example ~all"}) {
		t.Error("an SPF record without SES passes")
	}
	if !spfAllowsSES([]string{"V=SPF1 INCLUDE:AMAZONSES.COM -all"}) {
		t.Error("an SPF record in capitals fails")
	}
}
