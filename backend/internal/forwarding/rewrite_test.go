package forwarding

import (
	"bytes"
	"net/mail"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
)

const original = "Return-Path: <alice@example.org>\r\n" +
	"Received: from mx.example.org by inbound-smtp\r\n" +
	"DKIM-Signature: v=1; a=rsa-sha256; d=example.org;\r\n\tb=abc\r\n" +
	"ARC-Seal: i=1; cv=none\r\n" +
	"X-SES-Spam-Verdict: PASS\r\n" +
	"From: =?UTF-8?B?4Liq4Lih4LiK4Liy4Lii?= <alice@example.org>\r\n" +
	"To: bob@example.net\r\n" +
	"Subject: Lunch?\r\n" +
	"Message-ID: <m1@example.org>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n" +
	"\r\n" +
	"Are you free at noon?\r\n"

func rewrite(t *testing.T, raw string) []byte {
	t.Helper()
	out, err := Rewrite(strings.NewReader(raw), Options{From: "bob@example.net", Marker: "u1x"})
	if err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	return out
}

func TestRewrite_SendsAsTheUserWithRepliesToTheSender(t *testing.T) {
	out := rewrite(t, original)

	msg, err := mailparse.Parse(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("parse forwarded: %v", err)
	}
	if len(msg.From) != 1 || msg.From[0].Email != "bob@example.net" || msg.From[0].Name != "สมชาย via example.net" {
		t.Errorf("From = %+v", msg.From)
	}
	if len(msg.ReplyTo) != 1 || msg.ReplyTo[0].Email != "alice@example.org" {
		t.Errorf("Reply-To = %+v", msg.ReplyTo)
	}
	if msg.Subject != "Lunch?" || msg.MessageID != "m1@example.org" || len(msg.To) != 1 || msg.To[0].Email != "bob@example.net" {
		t.Errorf("kept headers: %+v", msg)
	}
	if !bytes.HasSuffix(out, []byte("\r\n\r\nAre you free at noon?\r\n")) {
		t.Errorf("the body changed:\n%s", out)
	}
	if len(msg.Forwarded) != 1 || msg.Forwarded[0] != "u1x" {
		t.Errorf("loop marker = %v", msg.Forwarded)
	}
}

func TestRewrite_DropsHeadersTheChangeWouldBreakOrThatBelongToTheHop(t *testing.T) {
	out := string(rewrite(t, original))

	for _, gone := range []string{"Return-Path:", "Received:", "DKIM-Signature:", "b=abc", "ARC-Seal:", "X-SES-Spam-Verdict:", "=?UTF-8?B?4Liq4Lih4LiK4Liy4Lii?= <alice"} {
		if strings.Contains(out, gone) {
			t.Errorf("still has %q:\n%s", gone, out)
		}
	}
}

func TestRewrite_KeepsTheSendersOwnReplyToAndHandlesBareLineFeeds(t *testing.T) {
	raw := strings.ReplaceAll("From: alice@example.org\r\nReply-To: Team <team@example.org>\r\nSubject: x\r\n\r\nbody\r\n", "\r\n", "\n")

	out := rewrite(t, raw)

	msg, err := mailparse.Parse(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("parse forwarded: %v", err)
	}
	if len(msg.ReplyTo) != 1 || msg.ReplyTo[0].Email != "team@example.org" {
		t.Errorf("Reply-To = %+v; want the sender's own", msg.ReplyTo)
	}
	if msg.From[0].Name != "alice@example.org via example.net" {
		t.Errorf("From name = %q", msg.From[0].Name)
	}
	if !bytes.HasSuffix(out, []byte("\n\nbody\n")) {
		t.Errorf("the body changed:\n%q", out)
	}
}

func TestRewrite_RefusesWhatItCannotForward(t *testing.T) {
	for name, raw := range map[string]string{
		"no body separator": "From: alice@example.org\r\nSubject: x\r\n",
		"no From":           "Subject: x\r\n\r\nbody\r\n",
		"bad From":          "From: not an address\r\n\r\nbody\r\n",
	} {
		if _, err := Rewrite(strings.NewReader(raw), Options{From: "bob@example.net", Marker: "m"}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := Rewrite(strings.NewReader(original), Options{From: "not-an-address", Marker: "m"}); err == nil {
		t.Errorf("a bad forwarder address: no error")
	}
}

func TestRewrite_TheFromNameIsSafe(t *testing.T) {
	raw := "From: \"Evil\\r\\nBcc: x@y\" <alice@example.org>\r\nSubject: x\r\n\r\nbody\r\n"

	out := rewrite(t, raw)

	head, _, found := bytes.Cut(out, []byte("\r\n\r\n"))
	if !found {
		t.Fatalf("no header end:\n%s", out)
	}
	header := string(head)
	if strings.Contains(header, "\r\nBcc:") {
		t.Errorf("a header was injected:\n%s", header)
	}
	if _, err := mail.ReadMessage(bytes.NewReader(out)); err != nil {
		t.Errorf("not a message: %v", err)
	}
}
