package integration

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// bucket stands in for the mail bucket. It records every key read, so a
// test can show one user's objects were never touched for another.
type bucket struct {
	mu      sync.Mutex
	objects map[string][]byte
	read    []string
}

func newBucket() *bucket { return &bucket{objects: map[string][]byte{}} }

func (b *bucket) put(key string, body []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.objects[key] = body
}

func (b *bucket) get(key string) ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.read = append(b.read, key)
	body, ok := b.objects[key]
	return body, ok
}

// readKeysWith returns the keys read that contain s.
func (b *bucket) readKeysWith(s string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var keys []string
	for _, k := range b.read {
		if strings.Contains(k, s) {
			keys = append(keys, k)
		}
	}
	return keys
}

// Get implements outbound.Blobs.
func (b *bucket) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	body, ok := b.get(key)
	if !ok {
		return nil, 0, &types.NoSuchKey{}
	}
	return io.NopCloser(bytes.NewReader(body)), int64(len(body)), nil
}

// Put and Delete implement drafts.Objects.
func (b *bucket) Put(_ context.Context, key string, body []byte, _ string) error {
	b.put(key, body)
	return nil
}

func (b *bucket) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.objects, key)
	return nil
}

// ReadParsed and PresignDownload implement api.Blobs.
func (b *bucket) ReadParsed(_ context.Context, key string) ([]byte, error) {
	body, _ := b.get(key)
	return body, nil
}

func (b *bucket) PresignDownload(_ context.Context, key string) (string, error) {
	b.get(key)
	return "https://s3.example.invalid/" + key, nil
}

// PresignPart implements api.Parts.
func (b *bucket) PresignPart(_ context.Context, blobKey string, part mailparse.Attachment) (string, error) {
	b.get(blobKey)
	return "https://s3.example.invalid/" + blobKey + "/" + part.PartPath, nil
}

// PresignPutObject implements api.PutPresigner: the URL is the key.
func (b *bucket) PresignPutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.PresignOptions)) (*v4.PresignedHTTPRequest, error) {
	return &v4.PresignedHTTPRequest{URL: "https://s3.example.invalid/" + *in.Key, Method: "PUT"}, nil
}

// outbox stands in for the outbound queue and records what was queued.
type outbox struct {
	mu   sync.Mutex
	jobs []outbound.Job
	raws [][]byte
}

func (o *outbox) Put(_ context.Context, job outbound.Job, raw []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.jobs = append(o.jobs, job)
	o.raws = append(o.raws, raw)
	return nil
}

func (o *outbox) queued() ([]outbound.Job, [][]byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]outbound.Job(nil), o.jobs...), append([][]byte(nil), o.raws...)
}

// logins stands in for Cognito and records whom it was asked about.
type logins struct {
	mu    sync.Mutex
	asked []string
}

func (l *logins) CreateLogin(_ context.Context, email, _ string) (cognito.Login, error) {
	l.record(email)
	return cognito.Login{Sub: "sub-new-" + email, Created: true}, nil
}

func (l *logins) ResetPassword(_ context.Context, email string) (string, error) {
	l.record(email)
	return "Temp-reset-2", nil
}

func (l *logins) ResetTotp(_ context.Context, email string) error {
	l.record(email)
	return nil
}

func (l *logins) SignOut(_ context.Context, email string) error {
	l.record(email)
	return nil
}

func (l *logins) DeleteLogin(_ context.Context, sub string) error {
	l.record(sub)
	return nil
}

func (l *logins) record(email string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked = append(l.asked, email)
}

func (l *logins) askedAbout() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.asked...)
}

// refusingIdentities stands in for SES; no isolation test may reach it.
type refusingIdentities struct{}

func (refusingIdentities) Delete(context.Context, string) error {
	return fmt.Errorf("SES must not be called")
}

func (refusingIdentities) Provision(context.Context, string) (store.DomainDNS, error) {
	return store.DomainDNS{}, fmt.Errorf("SES must not be called")
}

func (refusingIdentities) Verified(context.Context, string) (bool, error) {
	return false, fmt.Errorf("SES must not be called")
}

// storingChecks stands in for the domain checker: it looks nothing up, and
// stores a check as the checker does, so one on the wrong domain shows.
type storingChecks struct{ db *store.Store }

func (c storingChecks) CheckNow(ctx context.Context, info store.DomainInfo) error {
	states := map[string]dnsrecords.State{"MX " + info.Domain.Name: dnsrecords.StateMissing}
	return c.db.RecordDNSCheck(ctx, info.Domain.Name, store.DNSCheck{At: time.Now(), States: states})
}

// letter is one message from the platform's own address.
type letter struct{ to, subject, text string }

// letters stands in for SES sending platform mail.
type letters struct {
	mu   sync.Mutex
	sent []letter
}

func (l *letters) Send(_ context.Context, to, subject, text string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, letter{to, subject, text})
	return nil
}

func (l *letters) all() []letter {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]letter(nil), l.sent...)
}
