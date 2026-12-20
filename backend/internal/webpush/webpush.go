// Package webpush sends notifications to browsers through their push
// services (RFC 8030), encrypted for the one browser (RFC 8291) and signed
// with the platform's key (VAPID, RFC 8292).
package webpush

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	push "github.com/SherClockHolmes/webpush-go"
)

const (
	authBytes        = 16
	maxEndpointBytes = 1024
	// timeout is for one push service to answer.
	timeout = 5 * time.Second
	// keepFor is how long a push service keeps a notification for a browser
	// that is not reachable.
	keepFor = 24 * time.Hour
	// topic makes a new notification replace one that still waits, so a phone
	// that was off shows the newest mail and not a burst.
	topic = "new-mail"
	// recordOverhead is what encryption adds to a message. A record of just
	// that size has no padding: some phones do not show, or their service
	// refuses, a message padded to the full 4 KB.
	recordOverhead  = 103
	maxMessageBytes = 4096 - recordOverhead
	// maxAnswerBytes of an answer are read, so the connection is used again.
	maxAnswerBytes = 4 << 10
)

var (
	// ErrGone means that the browser no longer takes notifications.
	ErrGone = errors.New("webpush: the subscription is gone")
	// ErrUnavailable means that another try may work.
	ErrUnavailable = errors.New("webpush: the push service is not available")
	// ErrRefused means that another try would fail too.
	ErrRefused = errors.New("webpush: refused")
)

// The push services of Chrome and the browsers made from it (its test channels
// have their own), Firefox, Safari and Edge: a host, or all under a domain if
// it begins with a dot.
var pushServices = []string{
	"fcm.googleapis.com", "jmt17.google.com", "updates.push.services.mozilla.com", ".push.apple.com", ".notify.windows.com",
}

// Subscription is what a browser gives for its notifications (PushSubscription).
type Subscription struct {
	Endpoint string
	// P256dh and Auth are the browser's public key and secret, as base64url.
	P256dh string
	Auth   string
}

// Valid says whether a browser may have made the subscription.
func (s Subscription) Valid() bool {
	key, keyErr := base64.RawURLEncoding.DecodeString(s.P256dh)
	secret, secretErr := base64.RawURLEncoding.DecodeString(s.Auth)
	if keyErr != nil || secretErr != nil || len(secret) != authBytes || len(s.Endpoint) > maxEndpointBytes {
		return false
	}
	_, err := ecdh.P256().NewPublicKey(key)
	return err == nil && isPushService(s.Endpoint)
}

// isPushService keeps the server from making requests to any other host.
func isPushService(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Host)
	return slices.ContainsFunc(pushServices, func(service string) bool {
		if strings.HasPrefix(service, ".") {
			return strings.HasSuffix(host, service)
		}
		return host == service
	})
}

// Key is the platform's key pair. Browsers take notifications only from the
// key they subscribed with, so it must stay the same.
type Key struct{ private *ecdh.PrivateKey }

// NewKey makes a key pair.
func NewKey() (Key, error) {
	private, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return Key{}, fmt.Errorf("webpush: make a key: %w", err)
	}
	return Key{private}, nil
}

// ParseKey reads what Private wrote. Its error does not show the key.
func ParseKey(private string) (Key, error) {
	raw, err := base64.RawURLEncoding.DecodeString(private)
	if err != nil {
		return Key{}, errors.New("webpush: the private key is not base64url")
	}
	key, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		return Key{}, errors.New("webpush: not a P-256 private key")
	}
	return Key{key}, nil
}

// Private is the secret half, as base64url.
func (k Key) Private() string { return base64.RawURLEncoding.EncodeToString(k.private.Bytes()) }

// Public is what browsers subscribe with (applicationServerKey).
func (k Key) Public() string {
	return base64.RawURLEncoding.EncodeToString(k.private.PublicKey().Bytes())
}

// Sender sends notifications.
type Sender struct {
	key     Key
	contact string
	client  *http.Client
	allowed func(endpoint string) bool
}

// NewSender makes a Sender. Push services may use contact, an https: URL, to
// reach the operator.
func NewSender(key Key, contact string) Sender {
	return Sender{key: key, contact: contact, allowed: isPushService, client: &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Send gives a message to the browser's push service, which cannot read it.
// The error is ErrGone, ErrUnavailable or ErrRefused, and never shows the
// endpoint: who knows it can send to the browser.
func (s Sender) Send(ctx context.Context, to Subscription, message []byte) error {
	if !s.allowed(to.Endpoint) {
		return fmt.Errorf("%w: not a push service", ErrRefused)
	}
	if len(message) > maxMessageBytes {
		return fmt.Errorf("%w: a message of %d bytes", ErrRefused, len(message))
	}
	res, err := push.SendNotificationWithContext(ctx, message,
		&push.Subscription{Endpoint: to.Endpoint, Keys: push.Keys{P256dh: to.P256dh, Auth: to.Auth}},
		&push.Options{
			HTTPClient: s.client, Subscriber: s.contact,
			RecordSize: uint32(len(message) + recordOverhead), //nolint:gosec // at most 4096, checked above
			Topic:      topic, TTL: int(keepFor.Seconds()), Urgency: push.UrgencyHigh,
			VAPIDPublicKey: s.key.Public(), VAPIDPrivateKey: s.key.Private(),
		})
	var failed *url.Error
	switch {
	case errors.As(err, &failed):
		return fmt.Errorf("%w: %w", ErrUnavailable, failed.Err)
	case err != nil:
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxAnswerBytes))
	switch code := res.StatusCode; {
	case code >= 200 && code < 300:
		return nil
	case code == http.StatusNotFound || code == http.StatusGone:
		return ErrGone
	case code == http.StatusTooManyRequests || code >= 500:
		return fmt.Errorf("%w: status %d", ErrUnavailable, code)
	default:
		return fmt.Errorf("%w: status %d", ErrRefused, code)
	}
}
