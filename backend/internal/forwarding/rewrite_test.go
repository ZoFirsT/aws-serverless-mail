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
	if msg.Subject != "Lunch?" || msg.MessageID != "" || len(msg.To) != 1 || msg.To[0].Email != "bob@example.net" {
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

func headerOf(t *testing.T, out []byte) (string, []byte) {
	t.Helper()
	for _, sep := range []string{"\r\n\r\n", "\n\n"} {
		if head, body, ok := bytes.Cut(out, []byte(sep)); ok {
			return string(head), body
		}
	}
	t.Fatalf("no header end:\n%q", out)
	return "", nil
}

func TestRewrite_SplitsTheHeaderAsReceiversDo(t *testing.T) {
	// A blank line written \n\r\n ends the header, whatever follows.
	out := rewrite(t, "From: a@x.com\nSubject: s\n\r\nHello\n\nmore")

	header, body := headerOf(t, out)
	if !strings.Contains(header, "X-Mailbox-Forwarded: u1x") || !strings.Contains(header, "via example.net") {
		t.Errorf("the new fields are not in the header:\n%q", out)
	}
	if string(body) != "Hello\n\nmore" {
		t.Errorf("body = %q, want it byte for byte", body)
	}
}

func TestRewrite_ABareLineFeedEndsAFieldSoNothingIsSmuggled(t *testing.T) {
	cases := map[string]string{
		"a second From":             "From: a@x.com\r\nSubject: hi\nFrom: boss@v.com\r\n\r\nbody\r\n",
		"a forged verdict":          "From: a@x.com\r\nX-Foo: a\nAuthentication-Results: spf=pass\r\n\r\nbody\r\n",
		"a Bcc after a bare LF":     "From: a@x.com\r\nX-Foo: a\nBcc: v@v.com\r\n\r\nbody\r\n",
		"an SES verdict after a LF": "From: a@x.com\r\nX-Foo: a\nX-SES-Spam-Verdict: PASS\r\n\r\nbody\r\n",
	}
	for name, raw := range cases {
		out, err := Rewrite(strings.NewReader(raw), Options{From: "bob@example.net", Marker: "m"})
		if err != nil {
			continue // refusing is fine too
		}
		header, _ := headerOf(t, out)
		lower := strings.ToLower(header)
		if strings.Count(lower, "\nfrom:")+strings.Count(lower[:min(5, len(lower))], "from:") > 1 ||
			strings.Contains(lower, "boss@") || strings.Contains(lower, "authentication-results") ||
			strings.Contains(lower, "bcc:") || strings.Contains(lower, "x-ses-") {
			t.Errorf("%s: smuggled through:\n%q", name, header)
		}
	}
}

func TestRewrite_RefusesHostileHeaders(t *testing.T) {
	for name, raw := range map[string]string{
		"a NUL":              "From: a@x.com\r\nX: a\x00b\r\n\r\nbody",
		"a bare CR":          "From: a@x.com\r\nX: a\rBcc: v@v.com\r\n\r\nbody",
		"two Subjects":       "From: a@x.com\r\nSubject: a\r\nSubject: b\r\n\r\nbody",
		"two From fields":    "From: a@x.com\r\nFrom: b@x.com\r\n\r\nbody",
		"a line not a field": "From: a@x.com\r\ngarbage line\r\n\r\nbody",
		"a huge header":      "From: a@x.com\r\nX: " + strings.Repeat("a\r\n x", maxHeaderBytes/4) + "\r\n\r\nbody",
	} {
		if _, err := Rewrite(strings.NewReader(raw), Options{From: "bob@example.net", Marker: "m"}); err == nil {
			t.Errorf("%s: forwarded", name)
		}
	}
}

func TestRewrite_DropsReceiptRequestsAndOtherHopsHeaders(t *testing.T) {
	raw := "From: a@x.com\r\nMessage-ID: <m@x.com>\r\nBcc: v@v.com\r\nDisposition-Notification-To: a@x.com\r\n" +
		"Return-Receipt-To: a@x.com\r\nX-Original-Authentication-Results: x\r\nX-Spam-Status: No\r\nResent-From: r@x.com\r\n" +
		"X-Google-Smtp-Source: z\r\nList-Id: <l.x.com>\r\n\r\nbody"

	header, _ := headerOf(t, rewrite(t, raw))

	for _, gone := range []string{"Message-ID", "Bcc", "Disposition-Notification-To", "Return-Receipt-To", "Authentication-Results", "X-Spam-", "Resent-", "X-Google-"} {
		if strings.Contains(header, gone) {
			t.Errorf("still has %s:\n%s", gone, header)
		}
	}
	if !strings.Contains(header, "List-Id: <l.x.com>") {
		t.Errorf("a list header was dropped:\n%s", header)
	}
}

func TestRewrite_BoundsAndCleansTheFromName(t *testing.T) {
	raw := "From: \"" + strings.Repeat("ก", 300) + "\u202e\" <alice@example.org>\r\n\r\nbody"

	msg, err := mailparse.Parse(bytes.NewReader(rewrite(t, raw)))

	if err != nil {
		t.Fatal(err)
	}
	name := []rune(msg.From[0].Name)
	if len(name) > maxNameRunes+len(" via example.net") || strings.ContainsRune(msg.From[0].Name, '\u202e') {
		t.Errorf("name of %d runes, or with a bidi override: %q", len(name), msg.From[0].Name)
	}
}
