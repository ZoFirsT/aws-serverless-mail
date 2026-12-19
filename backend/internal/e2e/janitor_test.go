package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/janitor"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type scannedRecords struct{ env *Env }

func (r scannedRecords) BlobUse(ctx context.Context) (store.BlobUse, error) {
	return r.env.DB.BlobUse(ctx, r.env.dynamo)
}

func (r scannedRecords) ForgetBlob(ctx context.Context, key string) (bool, error) {
	return r.env.DB.ForgetBlob(ctx, key)
}

// messagesOf lists what a mailbox holds, as folder/uid.
func messagesOf(t *testing.T, server *httptest.Server, email string) []string {
	t.Helper()
	var found []string
	for _, folder := range []string{"inbox", "sent", "drafts", "trash", "junk"} {
		code, body := request(t, server, email, http.MethodGet, "/api/folders/"+folder+"/messages", "")
		var page struct {
			Data []struct {
				UID int64 `json:"uid"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &page); code != http.StatusOK || err != nil {
			t.Fatalf("%s of %s = %d %s", folder, email, code, body)
		}
		for _, m := range page.Data {
			found = append(found, fmt.Sprintf("%s/%d", folder, m.UID))
		}
	}
	return found
}

func objects(t *testing.T, env *Env, prefix string) map[string]bool {
	t.Helper()
	out, err := env.S3.ListObjectsV2(context.Background(), &s3.ListObjectsV2Input{Bucket: aws.String(Bucket), Prefix: aws.String(prefix)})
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, o := range out.Contents {
		keys[aws.ToString(o.Key)] = true
	}
	return keys
}

// TestEnv_TheJanitorLeavesEveryMailboxReadable runs the janitor a month
// later, over mail that the real functions received, sent, drafted and
// deleted: what is left in a mailbox still opens, and the rest is gone.
func TestEnv_TheJanitorLeavesEveryMailboxReadable(t *testing.T) {
	env, server := startEnv(t)
	send := func(from, to, subject string) {
		t.Helper()
		body := fmt.Sprintf(`{"from":{"address":%q},"to":[{"address":%q}],"subject":%q,"text":"hi"}`, from, to, subject)
		if code, out := request(t, server, from, http.MethodPost, "/api/send", body); code != http.StatusAccepted {
			t.Fatalf("send = %d %s", code, out)
		}
	}
	expunge := func(email, folder string, uid int64) {
		t.Helper()
		principal, err := env.DB.GetPrincipal(context.Background(), SubFor(email))
		if err != nil {
			t.Fatal(err)
		}
		if err := env.DB.ExpungeMessage(context.Background(), principal.UserID, folder, uid); err != nil {
			t.Fatalf("expunge %s/%d of %s: %v", folder, uid, email, err)
		}
	}
	send(SuperAdmin, User, "both keep it")
	send(SuperAdmin, User, "only the sender keeps it")
	send(User, "friend@example.info", "nobody keeps it")
	for _, subject := range []string{"first", "second"} {
		draft := fmt.Sprintf(`{"from":{"address":%q},"to":[],"subject":%q,"text":"…"}`, User, subject)
		if code, out := request(t, server, User, http.MethodPost, "/api/drafts", draft); code >= http.StatusMultipleChoices {
			t.Fatalf("draft = %d %s", code, out)
		}
	}
	expunge(User, "inbox", 3) // "only the sender keeps it"; 1 is the welcome
	expunge(User, "sent", 1)
	expunge(User, "drafts", 1)
	before := map[string][]string{SuperAdmin: messagesOf(t, server, SuperAdmin), User: messagesOf(t, server, User)}
	raw := len(objects(t, env, "outbound/"))

	sum, err := janitor.Janitor{
		Bucket: janitor.S3Bucket{Client: env.S3, Name: Bucket}, Records: scannedRecords{env},
		Now: func() time.Time { return time.Now().AddDate(0, 0, janitor.KeepDays+1) },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}.Run(context.Background())

	// Gone: the message to the friend, and the draft.
	if err != nil || sum.Deleted != 2 || sum.Mismatched != 0 || sum.Unclaimed != 0 {
		t.Errorf("Run = %+v, %v; want two messages deleted", sum, err)
	}
	if got := len(objects(t, env, "outbound/")); got != raw-1 || len(objects(t, env, "envelopes/")) != got || len(objects(t, env, "drafts/")) != 1 {
		t.Errorf("%d sent messages, %d envelopes, %d drafts stored", got, len(objects(t, env, "envelopes/")), len(objects(t, env, "drafts/")))
	}
	for email, messages := range before {
		if len(messages) < 2 {
			t.Errorf("%s has only %v: the test proves nothing", email, messages)
		}
		for _, m := range messages {
			if code, body := request(t, server, email, http.MethodGet, "/api/messages/"+m, ""); code != http.StatusOK || !strings.Contains(body, `"subject"`) {
				t.Errorf("%s of %s = %d %s; want it readable", m, email, code, body)
			}
			if code, body := request(t, server, email, http.MethodGet, "/api/messages/"+m+"/raw", ""); code != http.StatusOK {
				t.Errorf("the source of %s of %s = %d %s", m, email, code, body)
			}
		}
	}
	if sum, err := (janitor.Janitor{
		Bucket: janitor.S3Bucket{Client: env.S3, Name: Bucket}, Records: scannedRecords{env},
		Now: func() time.Time { return time.Now().AddDate(0, 0, janitor.KeepDays+1) },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}).Run(context.Background()); err != nil || sum.Deleted != 0 || sum.Forgotten != 0 {
		t.Errorf("a second run = %+v, %v; want nothing left to do", sum, err)
	}
}
