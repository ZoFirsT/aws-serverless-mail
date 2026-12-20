package webpush

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func subscription(t *testing.T, endpoint string) Subscription {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, authBytes)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	return Subscription{
		Endpoint: endpoint, P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
		Auth: base64.RawURLEncoding.EncodeToString(secret),
	}
}

func TestSubscription_Valid(t *testing.T) {
	good := subscription(t, "https://fcm.googleapis.com/fcm/send/abc")
	if !good.Valid() {
		t.Fatal("a good subscription is refused")
	}
	for name, change := range map[string]func(*Subscription){
		"a key that is not a point": func(s *Subscription) { s.P256dh = base64.RawURLEncoding.EncodeToString(make([]byte, 65)) },
		"a key that is not base64":  func(s *Subscription) { s.P256dh = "***" },
		"a short secret":            func(s *Subscription) { s.Auth = "AAAA" },
		"another host":              func(s *Subscription) { s.Endpoint = "https://example.com/x" },
		"a long endpoint":           func(s *Subscription) { s.Endpoint += strings.Repeat("x", maxEndpointBytes) },
	} {
		bad := good
		change(&bad)
		if bad.Valid() {
			t.Errorf("%s is accepted", name)
		}
	}
}

// The server makes requests to endpoints users give it, so only those of the
// browsers' push services count.
func TestPushService_AllowsOnlyTheBrowsersServices(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc:def":                  true,
		"https://jmt17.google.com/fcm/send/abc":                        true,
		"https://updates.push.services.mozilla.com/wpush/v2/abc":       true,
		"https://web.push.apple.com/QAbc":                              true,
		"https://wns2-sg2p.notify.windows.com/w/?token=abc":            true,
		"http://fcm.googleapis.com/fcm/send/abc":                       false,
		"https://fcm.googleapis.com:8443/fcm/send/abc":                 false,
		"https://user@fcm.googleapis.com/x":                            false,
		"https://fcm.googleapis.com.example.com/x":                     false,
		"https://evilpush.apple.com/x":                                 false,
		"https://169.254.169.254/latest/meta-data":                     false,
		"https://localhost/x":                                          false,
		"https://":                                                     false,
		"fcm.googleapis.com/x":                                         false,
		"https://example.com/?u=https://fcm.googleapis.com/fcm/send/a": false,
	} {
		if got := isPushService(endpoint); got != want {
			t.Errorf("isPushService(%q) = %v, want %v", endpoint, got, want)
		}
	}
}

func TestNewKey_IsAPairThatIsReadBack(t *testing.T) {
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	same, err := ParseKey(key.Private())
	if err != nil || same.Public() != key.Public() || len(key.Public()) != 87 {
		t.Errorf("ParseKey = %q, %v; want %q", same.Public(), err, key.Public())
	}
	for _, bad := range []string{"", "***", "AAAA"} {
		if _, err := ParseKey(bad); err == nil {
			t.Errorf("ParseKey(%q) is accepted", bad)
		}
	}
}

func sender(t *testing.T, answer http.HandlerFunc) (Sender, string) {
	t.Helper()
	service := httptest.NewTLSServer(answer)
	t.Cleanup(service.Close)
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	s := NewSender(key, "https://mail.example.net")
	s.client.Transport = service.Client().Transport
	s.allowed = func(string) bool { return true }
	return s, service.URL + "/push/1"
}

func TestSend_EncryptsAndSigns(t *testing.T) {
	var got *http.Request
	var body []byte
	s, endpoint := sender(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	})

	if err := s.Send(context.Background(), subscription(t, endpoint), []byte(`{"subject":"secret"}`)); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if got.Method != http.MethodPost || !strings.HasPrefix(got.Header.Get("Authorization"), "vapid t=") ||
		got.Header.Get("Content-Encoding") != "aes128gcm" || got.Header.Get("Topic") != topic || got.Header.Get("TTL") == "0" {
		t.Errorf("request = %s %v", got.Method, got.Header)
	}
	if strings.Contains(string(body), "secret") {
		t.Errorf("the push service can read the message")
	}
	if len(body) != len(`{"subject":"secret"}`)+recordOverhead {
		t.Errorf("the body has %d bytes: phones do not show a padded one", len(body))
	}
}

func TestSend_SaysWhatBecameOfIt(t *testing.T) {
	for status, want := range map[int]error{
		http.StatusOK: nil, http.StatusCreated: nil, http.StatusNotFound: ErrGone, http.StatusGone: ErrGone,
		http.StatusForbidden: ErrRefused, http.StatusBadRequest: ErrRefused,
		http.StatusTooManyRequests: ErrUnavailable, http.StatusServiceUnavailable: ErrUnavailable,
	} {
		s, endpoint := sender(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		if err := s.Send(context.Background(), subscription(t, endpoint), []byte("{}")); !errors.Is(err, want) {
			t.Errorf("%d: Send = %v, want %v", status, err, want)
		}
	}
}

func TestSend_FollowsNoRedirect(t *testing.T) {
	requests := 0
	s, endpoint := sender(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	})

	if err := s.Send(context.Background(), subscription(t, endpoint), []byte("{}")); !errors.Is(err, ErrRefused) || requests != 1 {
		t.Errorf("Send = %v after %d requests, want one that is refused", err, requests)
	}
}

func TestSend_AnErrorHidesTheEndpoint(t *testing.T) {
	s, endpoint := sender(t, func(http.ResponseWriter, *http.Request) { time.Sleep(50 * time.Millisecond) })
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()

	err := s.Send(ctx, subscription(t, endpoint), []byte("{}"))

	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "/push/1") {
		t.Errorf("Send = %v, want ErrUnavailable without the endpoint: it is a secret", err)
	}
}

func TestSend_RefusesWhatItCannotSend(t *testing.T) {
	s, endpoint := sender(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was made") })
	if err := s.Send(context.Background(), subscription(t, endpoint), make([]byte, maxMessageBytes+1)); !errors.Is(err, ErrRefused) {
		t.Errorf("a long message: %v", err)
	}
	s.allowed = isPushService
	if err := s.Send(context.Background(), subscription(t, endpoint), []byte("{}")); !errors.Is(err, ErrRefused) {
		t.Errorf("a host that is no push service: %v", err)
	}
}
