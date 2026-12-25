package integration

import (
	"context"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/purge"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// scanningStore gives the purge its scan, as cmd/trash-purger does.
type scanningStore struct {
	*store.Store
	scanner store.Scanner
}

func (s scanningStore) EraseThreadIndex(ctx context.Context, userID string) error {
	return s.Store.EraseThreadIndex(ctx, s.scanner, userID)
}

// TestTenantIsolation_ADeletedMailboxIsClosedAtOnce: the session a user still
// has opens nothing any more, and the purge erases that user's mail and nobody
// else's.
func TestTenantIsolation_ADeletedMailboxIsClosedAtOnce(t *testing.T) {
	w := newWorld(t)
	w.deliver(t, w.alice, "for alice")
	w.deliver(t, w.bob, "for bob")
	bobs := w.itemsOf(t, w.bob)

	got := call(t, w.users, w.adminA, http.MethodDelete, "/api/admin/domains/"+domainA+"/users/alice?userId="+w.alice.userID, "")

	if got.status != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s, want 204", got.status, got.body)
	}
	if asked := w.logins.askedAbout(); !reflect.DeepEqual(asked, []string{w.alice.sub}) {
		t.Errorf("Cognito was asked about %v, want alice", asked)
	}
	if me := call(t, w.reads, w.alice, http.MethodGet, "/api/folders", ""); me.status != http.StatusForbidden {
		t.Errorf("alice's session = %d %s, want 403", me.status, me.body)
	}
	if list := call(t, w.reads, w.adminA, http.MethodGet, "/api/admin/domains/"+domainA+"/users", ""); strings.Contains(list.body, w.alice.email) {
		t.Errorf("the user list still has alice: %s", list.body)
	}

	later := func() time.Time { return time.Now().Add(24 * time.Hour) }
	summary, err := purge.Purger{Mail: scanningStore{w.db, w.client}, Logins: w.logins, Now: later, Log: slog.New(slog.DiscardHandler)}.Run(context.Background())

	if err != nil || summary.Erased != 1 {
		t.Errorf("purge = %+v, %v; want one mailbox erased", summary, err)
	}
	for _, item := range w.snapshot(t) {
		var key struct{ PK, SK string }
		if err := attributevalue.UnmarshalMap(item, &key); err != nil {
			t.Fatalf("decode a key: %v", err)
		}
		// The raw message's count stays, at zero, for the janitor.
		if strings.Contains(key.PK+" "+key.SK, w.alice.userID) && !strings.HasPrefix(key.PK, "BLOB#") {
			t.Errorf("alice still has %s %s", key.PK, key.SK)
		}
	}
	if after := w.itemsOf(t, w.bob); !reflect.DeepEqual(after, bobs) {
		t.Errorf("bob had %d items and has %d; want them untouched", len(bobs), len(after))
	}
}
