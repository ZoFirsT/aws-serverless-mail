package onboarding

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// NoticeKind is what a notice says about a domain.
type NoticeKind string

// Notice kinds.
const (
	NoticeActive NoticeKind = "active"
	NoticeFailed NoticeKind = "failed"
)

// Notice tells about one domain.
type Notice struct {
	Domain string
	Kind   NoticeKind
	// MailElsewhere says an active domain's MX record does not point here yet.
	MailElsewhere bool
}

// Bounds on the lists read for recipients: the audit of a domain being set
// up is short, and a domain has few admins.
const (
	auditPages = 5
	userPages  = 20
	pageSize   = 100
)

// tell sends the notice to whoever added the domain and, once it is active,
// its active domain admins, each once. A notice that cannot be sent is
// logged: the status has changed already.
func (c Checker) tell(ctx context.Context, info store.DomainInfo, notice Notice) {
	if c.Notifier == nil {
		return
	}
	to, err := c.recipients(ctx, info.Domain.Name, notice.Kind)
	if err != nil {
		c.Log.WarnContext(ctx, "notice not sent", "kind", string(notice.Kind), "cause", cause(err))
		return
	}
	for _, address := range to {
		if err := c.Notifier.Notify(ctx, address, notice); err != nil {
			c.Log.WarnContext(ctx, "notice not sent", "kind", string(notice.Kind), "cause", cause(err))
		}
	}
}

func (c Checker) recipients(ctx context.Context, domain string, kind NoticeKind) ([]string, error) {
	var to []string
	add := func(address string) {
		if address != "" && !slices.Contains(to, address) {
			to = append(to, address)
		}
	}
	adder, err := c.adder(ctx, domain)
	if err != nil {
		return nil, err
	}
	add(adder)
	// The domain admins' mailboxes are on the domain: they get mail only once it is active.
	if kind != NoticeActive {
		return to, nil
	}
	cursor := ""
	for range userPages {
		page, err := c.Domains.ListUsers(ctx, domain, cursor, pageSize)
		if err != nil {
			return nil, fmt.Errorf("onboarding: list users: %w", err)
		}
		for _, u := range page.Users {
			if u.Role == auth.RoleDomainAdmin && u.Status == auth.StatusActive {
				add(u.Email)
			}
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	return to, nil
}

// adder is the address of whoever added the domain, from its audit log,
// while that address is still their mailbox: one changed or given to
// someone else since is not told. "" when there is none.
func (c Checker) adder(ctx context.Context, domain string) (string, error) {
	cursor := ""
	for range auditPages {
		page, err := c.Domains.ListAudit(ctx, domain, cursor, pageSize)
		if err != nil {
			return "", fmt.Errorf("onboarding: read the audit log: %w", err)
		}
		for _, e := range page.Entries {
			if e.Action == store.AuditDomainCreate {
				return c.stillTheirs(ctx, e)
			}
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	return "", nil
}

func (c Checker) stillTheirs(ctx context.Context, e store.AuditEntry) (string, error) {
	if e.ActorEmail == "" {
		return "", nil
	}
	entry, err := c.Domains.GetAddress(ctx, e.ActorEmail)
	if err != nil {
		return "", fmt.Errorf("onboarding: look the adder up: %w", err)
	}
	if entry == nil || entry.Type != routing.AddressUser || entry.UserID != e.ActorID {
		return "", nil
	}
	return e.ActorEmail, nil
}

// SendEmailAPI is the part of the SES v2 client the notifier uses.
type SendEmailAPI interface {
	SendEmail(ctx context.Context, in *sesv2.SendEmailInput, opts ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error)
}

// SESNotifier mails notices from the platform's own address (the one
// Cognito sends invitations from), one message per person, in English and Thai.
type SESNotifier struct {
	Client SendEmailAPI
	From   string
}

// Notify implements Notifier.
func (n SESNotifier) Notify(ctx context.Context, to string, notice Notice) error {
	subject, body := noticeText(notice)
	_, err := n.Client.SendEmail(ctx, &sesv2.SendEmailInput{
		FromEmailAddress: aws.String(n.From),
		Destination:      &types.Destination{ToAddresses: []string{to}},
		Content: &types.EmailContent{Simple: &types.Message{
			Subject: &types.Content{Data: aws.String(subject), Charset: aws.String("UTF-8")},
			Body:    &types.Body{Text: &types.Content{Data: aws.String(body), Charset: aws.String("UTF-8")}},
		}},
	})
	if err != nil {
		return fmt.Errorf("onboarding: send the notice: %w", err)
	}
	return nil
}

func noticeText(n Notice) (subject, body string) {
	var b strings.Builder
	if n.Kind == NoticeActive && n.MailElsewhere {
		subject = n.Domain + " is active: move its mail next / เปิดใช้งานแล้ว เหลือย้ายเมล"
		fmt.Fprintf(&b, "%s is now active, and its mailboxes can send mail. Mail to the domain does not come here yet: that is the last step.\n", n.Domain)
		b.WriteString("First create a mailbox for every address in use. Then replace the domain's MX record with the one on its page in the admin area.\n\n")
		fmt.Fprintf(&b, "เปิดใช้งานโดเมน %s แล้ว กล่องจดหมายส่งเมลได้ แต่เมลที่ส่งมาหาโดเมนนี้ยังไม่เข้าที่นี่ เหลือขั้นตอนสุดท้าย\n", n.Domain)
		b.WriteString("สร้างกล่องจดหมายให้ครบทุกที่อยู่ที่ใช้อยู่ก่อน แล้วเปลี่ยน MX record ของโดเมนเป็นค่าที่แสดงในหน้าโดเมนของส่วนผู้ดูแล\n")
		return subject, b.String()
	}
	if n.Kind == NoticeActive {
		subject = n.Domain + " is ready for mail / พร้อมใช้งานอีเมลแล้ว"
		fmt.Fprintf(&b, "The DNS records of %s are in place, and the domain is now active: its mailboxes can send and receive mail.\n\n", n.Domain)
		fmt.Fprintf(&b, "ตั้งค่า DNS ของ %s ครบแล้ว และเปิดใช้งานโดเมนแล้ว กล่องจดหมายของโดเมนนี้รับและส่งเมลได้\n", n.Domain)
		return subject, b.String()
	}
	subject = n.Domain + " could not be set up / ตั้งค่าโดเมนไม่สำเร็จ"
	fmt.Fprintf(&b, "The DNS records of %s were still not all in place 72 hours after it was added, so the domain has failed.\n", n.Domain)
	b.WriteString("Publish the records shown on the domain's page in the admin area, then choose Check again.\n\n")
	fmt.Fprintf(&b, "ผ่านไป 72 ชั่วโมงหลังเพิ่ม %s แล้ว DNS records ยังไม่ครบ ระบบจึงตั้งสถานะโดเมนเป็นไม่สำเร็จ\n", n.Domain)
	b.WriteString("ตั้ง records ตามที่แสดงในหน้าโดเมนของส่วนผู้ดูแล แล้วกด \"ตรวจอีกครั้ง\"\n")
	return subject, b.String()
}
