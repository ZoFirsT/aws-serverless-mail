package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// The seeded world the browser tests sign in to.
const (
	Domain       = "example.com"
	SuperAdmin   = "root@" + Domain
	User         = "alice@" + Domain
	WelcomeTitle = "Welcome to the E2E mailbox"
	WelcomeFile  = "agenda.txt"
)

// logoPNG is a picture of one pixel, inside the welcome message.
const logoPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

var operator = store.Actor{UserID: "e2e-seed"}

// SubFor is the sub the fake Cognito puts in the tokens of email, and the
// one every seeded or created sign-in is linked to.
func SubFor(email string) string { return "e2e-" + email }

func (e *Env) seed(ctx context.Context) error {
	d := routing.Domain{Name: Domain, Status: routing.DomainActive, Type: routing.DomainPrimary}
	if err := e.DB.CreateDomain(ctx, operator, d); err != nil {
		return fmt.Errorf("e2e: seed domain: %w", err)
	}
	for email, role := range map[string]auth.Role{SuperAdmin: auth.RoleSuperAdmin, User: auth.RoleUser} {
		u, err := e.DB.CreateUser(ctx, operator, store.NewUser{Email: email})
		if err != nil {
			return fmt.Errorf("e2e: seed user: %w", err)
		}
		link := auth.Link{Sub: SubFor(email), UserID: u.ID, Email: email, Domain: Domain, Role: role}
		if err := e.DB.LinkPrincipal(ctx, operator, link); err != nil {
			return fmt.Errorf("e2e: seed sign-in: %w", err)
		}
		if email == User {
			if err := e.receive(ctx, u.ID, welcome()); err != nil {
				return err
			}
		}
	}
	return nil
}

func welcome() []byte {
	return []byte("From: News <news@example.info>\r\nTo: " + User + "\r\nSubject: " + WelcomeTitle +
		"\r\nDate: Fri, 18 Dec 2026 09:00:00 +0700\r\nMessage-ID: <welcome@example.info>\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: multipart/related; boundary=r\r\n\r\n" +
		"--r\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Hello from the end-to-end tests. <img alt=\"Logo\" src=\"cid:logo@example.info\"></p>\r\n" +
		"--r\r\nContent-Type: image/png\r\nContent-Disposition: inline; filename=\"logo.png\"\r\nContent-ID: <logo@example.info>\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + logoPNG + "\r\n--r--\r\n" +
		"--b\r\nContent-Type: text/plain; name=\"" + WelcomeFile + "\"\r\nContent-Disposition: attachment; filename=\"" + WelcomeFile + "\"\r\n\r\n" +
		"1. Read mail\r\n2. Send mail\r\n--b--\r\n")
}

// receive stores raw the way ingest does: the raw and parsed objects in the
// bucket, then the message in the user's inbox.
func (e *Env) receive(ctx context.Context, userID string, raw []byte) error {
	msg, err := mailparse.Parse(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("e2e: parse seed message: %w", err)
	}
	id := "seed-" + userID
	parsed, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("e2e: encode seed message: %w", err)
	}
	for key, body := range map[string][]byte{"inbound/" + id: raw, "parsed/" + id + ".json": parsed} {
		_, err := e.S3.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(Bucket), Key: aws.String(key), Body: bytes.NewReader(body)})
		if err != nil {
			return fmt.Errorf("e2e: store seed object: %w", err)
		}
	}
	_, err = e.DB.Deliver(ctx, store.Delivery{
		UserID: userID, Folder: routing.FolderInbox, SESMessageID: id, BlobKey: "inbound/" + id,
		Size: int64(len(raw)), InternalDate: time.Now(), Message: msg,
	})
	if err != nil {
		return fmt.Errorf("e2e: deliver seed message: %w", err)
	}
	return nil
}
