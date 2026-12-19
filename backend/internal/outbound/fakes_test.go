package outbound

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// fakeDirectory hosts company-a.com (active) and company-b.com (suspended).
type fakeDirectory struct {
	domains   map[string]*routing.Domain
	addresses map[string]*routing.AddressEntry
	err       error
}

func newDirectory() *fakeDirectory {
	return &fakeDirectory{
		domains: map[string]*routing.Domain{
			"company-a.com": {Name: "company-a.com", Status: routing.DomainActive, Type: routing.DomainPrimary},
			"company-b.com": {Name: "company-b.com", Status: routing.DomainSuspended, Type: routing.DomainPrimary},
		},
		addresses: map[string]*routing.AddressEntry{
			"hello@company-a.com": {Email: "hello@company-a.com", Type: routing.AddressUser, UserID: "u-hello"},
			"carol@company-a.com": {Email: "carol@company-a.com", Type: routing.AddressUser, UserID: "u-carol"},
			"sales@company-a.com": {Email: "sales@company-a.com", Type: routing.AddressAlias, Targets: []string{"hello@company-a.com", "carol@company-a.com"}},
			"ops@company-a.com":   {Email: "ops@company-a.com", Type: routing.AddressAlias, Targets: []string{"carol@company-a.com"}},
			"boss@company-b.com":  {Email: "boss@company-b.com", Type: routing.AddressUser, UserID: "u-boss"},
		},
	}
}

func (d *fakeDirectory) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	return d.domains[name], d.err
}

func (d *fakeDirectory) GetAddress(_ context.Context, email string) (*routing.AddressEntry, error) {
	return d.addresses[email], d.err
}

type countCall struct {
	userID, domain string
	n              int
}

type fakeLimits struct {
	calls    []countCall
	refunded []countCall
	err      error
}

func (l *fakeLimits) RefundSend(_ context.Context, userID, domain string, n int) error {
	l.refunded = append(l.refunded, countCall{userID, domain, n})
	return nil
}

func (l *fakeLimits) CountSend(_ context.Context, userID, domain string, n int, _ store.SendLimits) error {
	l.calls = append(l.calls, countCall{userID, domain, n})
	return l.err
}

type fakeOutbox struct {
	jobs  []Job
	raw   map[string][]byte
	err   error
	onPut func()
}

func (o *fakeOutbox) Put(_ context.Context, job Job, raw []byte) error {
	if o.onPut != nil {
		o.onPut()
	}
	if o.err != nil {
		return o.err
	}
	if o.raw == nil {
		o.raw = map[string][]byte{}
	}
	o.jobs = append(o.jobs, job)
	o.raw[job.ID] = raw
	return nil
}

// fakeMailboxes is the directory plus a record of deliveries and sends.
type fakeMailboxes struct {
	*fakeDirectory
	delivered []store.Delivery
	sent      map[string]string
	records   []store.SentRecord
	full      map[string]bool
	gone      map[string]bool
	// stored holds the users who already have this message: a retry.
	stored     map[string]bool
	deliverErr error
	// markFails makes MarkSent fail this many times first.
	markFails int
	markErr   error
}

func (m *fakeMailboxes) Deliver(_ context.Context, d store.Delivery) (store.Delivered, error) {
	if m.full[d.UserID] {
		return store.Delivered{}, store.ErrQuotaExceeded
	}
	if m.gone[d.UserID] {
		return store.Delivered{}, store.ErrNoSuchUser
	}
	if m.deliverErr != nil {
		return store.Delivered{}, m.deliverErr
	}
	if m.stored[d.UserID] {
		return store.Delivered{Duplicate: true}, nil
	}
	m.delivered = append(m.delivered, d)
	return store.Delivered{UID: int64(len(m.delivered))}, nil
}

func (m *fakeMailboxes) SentAs(_ context.Context, id string) (string, error) {
	return m.sent[id], nil
}

func (m *fakeMailboxes) MarkSent(_ context.Context, r store.SentRecord) error {
	if m.markErr != nil {
		return m.markErr
	}
	if m.markFails > 0 {
		m.markFails--
		return errors.New("table busy")
	}
	if m.sent == nil {
		m.sent = map[string]string{}
	}
	m.sent[r.ID] = r.SESMessageID
	m.records = append(m.records, r)
	return nil
}

type fakeObjects struct {
	blobs map[string][]byte
	json  map[string]any
	err   error
}

func (o *fakeObjects) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	if o.err != nil {
		return nil, 0, o.err
	}
	b, ok := o.blobs[key]
	if !ok {
		return nil, 0, errors.New("no such key")
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
}

func (o *fakeObjects) Put(_ context.Context, key string, body []byte, _ string) error {
	if o.err != nil {
		return o.err
	}
	o.blobs[key] = body
	return nil
}

func (o *fakeObjects) PutJSON(_ context.Context, key string, v any) error {
	if o.json == nil {
		o.json = map[string]any{}
	}
	o.json[key] = v
	return nil
}

type sendCall struct {
	id   string
	from string
	to   []string
	raw  []byte
}

type fakeMailer struct {
	calls []sendCall
	err   error
}

func (m *fakeMailer) SendRaw(_ context.Context, id, from string, to []string, raw []byte) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	m.calls = append(m.calls, sendCall{id, from, to, raw})
	return "ses-" + strings.Repeat("x", len(m.calls)), nil
}
