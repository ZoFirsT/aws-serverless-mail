package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

const alice = "alice@company-a.com"

// keysNaming returns the PK and SK of every item whose key names the user.
func keysNaming(t *testing.T, client *dynamodb.Client, table, userID string) []string {
	t.Helper()
	var keys []string
	pages := dynamodb.NewScanPaginator(client, &dynamodb.ScanInput{TableName: aws.String(table), ConsistentRead: aws.Bool(true)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.Background())
		if err != nil {
			t.Fatalf("Scan: %v", err)
		}
		for _, item := range page.Items {
			if key := stringAttr(item, "PK") + " " + stringAttr(item, "SK"); strings.Contains(key, userID) {
				keys = append(keys, key)
			}
		}
	}
	return keys
}

func putKey(t *testing.T, client *dynamodb.Client, table, pk, sk string) {
	t.Helper()
	putRaw(t, client, table, map[string]string{"PK": pk, "SK": sk})
}

func mustDeleteAlice(t *testing.T, s *Store, user User, role auth.Role) {
	t.Helper()
	if _, err := s.DeleteUser(context.Background(), testActor, deletionOf(user, role)); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
}

func deletionOf(user User, role auth.Role) Deletion {
	return Deletion{Email: user.Email, UserID: user.ID, ExpectRole: role}
}

func TestDeleteUser_ClosesTheMailboxAtOnce(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	user := linkedUser(t, s, auth.RoleDomainAdmin)
	putKey(t, client, s.table, "RCV#"+user.ID, recoverySK)
	if _, err := s.Deliver(ctx, delivery(user.ID, "ses-1", "<1@x>")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	sub, err := s.DeleteUser(ctx, testActor, deletionOf(user, auth.RoleDomainAdmin))

	if err != nil || sub != "sub-a" {
		t.Fatalf("DeleteUser = %q, %v; want the sign-in to delete", sub, err)
	}
	if _, err := s.GetUser(ctx, alice); !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("GetUser error = %v, want ErrNoSuchUser", err)
	}
	if entry, err := s.GetAddress(ctx, alice); entry != nil || err != nil {
		t.Errorf("GetAddress = %+v, %v; want none", entry, err)
	}
	if p, err := s.GetPrincipal(ctx, "sub-a"); p != nil || err != nil {
		t.Errorf("GetPrincipal = %+v, %v; want none", p, err)
	}
	if item := getItem(t, client, s.table, "RCV#"+user.ID, recoverySK); item != nil {
		t.Errorf("the recovery address is still there: %v", item)
	}
	if _, err := s.Deliver(ctx, delivery(user.ID, "ses-2", "<2@x>")); !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("Deliver after the deletion = %v, want ErrNoSuchUser", err)
	}
	if got := auditActions(t, s)[0]; got != "user.delete alice@company-a.com role=DOMAIN_ADMIN" {
		t.Errorf("newest audit entry = %q", got)
	}
	deleted, err := s.ListDeletedUsers(ctx)
	if want := []DeletedUser{{UserID: user.ID, Sub: "sub-a", DeletedAt: s.now()}}; err != nil || !reflect.DeepEqual(deleted, want) {
		t.Errorf("ListDeletedUsers = %+v, %v; want %+v", deleted, err, want)
	}
}

func TestDeleteUser_WithoutASignIn(t *testing.T) {
	s, _ := newTestStore(t)
	user := createTestUser(t, s, alice)

	if sub, err := s.DeleteUser(context.Background(), testActor, deletionOf(user, "")); err != nil || sub != "" {
		t.Errorf("DeleteUser = %q, %v; want no sign-in to delete", sub, err)
	}

	if _, err := s.GetUser(context.Background(), alice); !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("GetUser error = %v, want ErrNoSuchUser", err)
	}
	if got := auditActions(t, s)[0]; got != "user.delete alice@company-a.com " {
		t.Errorf("newest audit entry = %q", got)
	}
}

// A new mailbox at the same address starts empty: it shares nothing with the
// deleted one, whose mail may still be waiting to be erased.
func TestDeleteUser_FreesTheAddressForAnEmptyMailbox(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	old := linkedUser(t, s, auth.RoleUser)
	if _, err := s.Deliver(ctx, delivery(old.ID, "ses-1", "<1@x>")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	mustDeleteAlice(t, s, old, auth.RoleUser)

	fresh := mustCreateUser(t, s, alice, 0)
	mustLink(t, s, linkFor(fresh, "sub-b", auth.RoleUser))

	got, err := s.GetUser(ctx, alice)
	if err != nil || got.UserID == old.ID || got.UsedBytes != 0 || !got.SignIn {
		t.Errorf("GetUser = %+v, %v; want a new empty mailbox", got, err)
	}
	if uids, err := s.ListExpired(ctx, fresh.ID, "inbox", s.now().Add(time.Hour), 10); err != nil || len(uids) != 0 {
		t.Errorf("the new inbox lists %v, %v; want nothing", uids, err)
	}
}

// A request sent twice must not reach the mailbox that has the address by then.
func TestDeleteUser_NeverDeletesAnotherMailboxAtTheAddress(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	old := createTestUser(t, s, alice)
	mustDeleteAlice(t, s, old, "")
	fresh := mustCreateUser(t, s, alice, 0)

	_, err := s.DeleteUser(ctx, testActor, deletionOf(old, ""))

	if !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("DeleteUser again = %v, want ErrNoSuchUser", err)
	}
	if got, err := s.GetUser(ctx, alice); err != nil || got.UserID != fresh.ID {
		t.Errorf("GetUser = %+v, %v; want the new mailbox kept", got, err)
	}
}

// Its old owner may still have a session, which would open the new mailbox.
func TestLinkPrincipal_RefusesTheSignInOfADeletedMailbox(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	mustDeleteAlice(t, s, linkedUser(t, s, auth.RoleUser), auth.RoleUser)
	fresh := mustCreateUser(t, s, alice, 0)

	err := s.LinkPrincipal(ctx, testActor, linkFor(fresh, "sub-a", auth.RoleUser))

	if !errors.Is(err, ErrPrincipalConflict) {
		t.Errorf("LinkPrincipal = %v, want ErrPrincipalConflict", err)
	}
	for sub, want := range map[string]bool{"sub-a": true, "sub-b": false, "": false} {
		if got, err := s.IsDeletedSignIn(ctx, sub); err != nil || got != want {
			t.Errorf("IsDeletedSignIn(%q) = %v, %v; want %v", sub, got, err, want)
		}
	}
}

func TestDeleteUser_RefusesAndChangesNothing(t *testing.T) {
	self := Actor{UserID: "u-admin", Email: "admin@company-a.com", Sub: "sub-a"}
	cases := []struct {
		name  string
		by    Actor
		email string
		role  auth.Role
		setup func(t *testing.T, s *Store)
		want  error
	}{
		{name: "another role than the caller saw", role: auth.RoleDomainAdmin, want: ErrUserChanged},
		{name: "a sign-in the caller did not see", role: "", want: ErrUserChanged},
		{name: "a super admin", role: auth.RoleSuperAdmin, want: ErrInvalidChange},
		{name: "an unknown role", role: "OWNER", want: ErrInvalidChange},
		{name: "the actor's own mailbox", by: self, role: auth.RoleUser, want: ErrInvalidChange},
		{name: "no actor", by: Actor{Email: "x"}, role: auth.RoleUser, want: ErrInvalidActor},
		{name: "a mailbox that is not there", email: "nobody@company-a.com", role: auth.RoleUser, want: ErrNoSuchUser},
		{name: "not an address", email: "Alice@company-a.com", role: auth.RoleUser, want: ErrInvalidEmail},
		{name: "a suspended domain", role: auth.RoleUser, want: ErrNoSuchDomain, setup: func(t *testing.T, s *Store) {
			change(t, s, DomainChange{Status: statusP("SUSPENDED"), ExpectStatus: "ACTIVE"})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			user := linkedUser(t, s, auth.RoleUser)
			if tc.setup != nil {
				tc.setup(t, s)
			}
			before := auditActions(t, s)
			by, email := testActor, alice
			if tc.by != (Actor{}) {
				by = tc.by
			}
			if tc.email != "" {
				email = tc.email
			}

			_, err := s.DeleteUser(context.Background(), by, Deletion{Email: email, UserID: user.ID, ExpectRole: tc.role})

			if !errors.Is(err, tc.want) {
				t.Errorf("DeleteUser = %v, want %v", err, tc.want)
			}
			if got, err := s.GetUser(context.Background(), alice); err != nil || !got.SignIn {
				t.Errorf("GetUser = %+v, %v; want alice as before", got, err)
			}
			if after := auditActions(t, s); !reflect.DeepEqual(after, before) {
				t.Errorf("audit = %q, want no new entry", after)
			}
		})
	}
}

// Mail that reaches the mailbox another way would be lost without a word: an
// alias with no mailbox behind it takes mail and delivers it nowhere.
func TestDeleteUser_RefusesAMailboxOtherAddressesNeed(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	hostAll(t, s)
	user := linkedUser(t, s, auth.RoleUser)
	change(t, s, DomainChange{CatchAll: stringP(alice), ExpectStatus: "ACTIVE"})
	for alias, targets := range map[string][]string{
		"team@company-a.com":  {"bob@company-a.com", alice},
		"other@company-a.com": {"bob@company-a.com"},
		"dmarc@company-b.com": {alice},
	} {
		if err := s.PutAlias(ctx, testActor, alias, targets); err != nil {
			t.Fatalf("PutAlias: %v", err)
		}
	}

	_, err := s.DeleteUser(ctx, testActor, deletionOf(user, auth.RoleUser))

	var used MailboxInUseError
	want := MailboxInUseError{CatchAll: true, Aliases: []string{"team@company-a.com", "dmarc@company-b.com"}}
	if !errors.As(err, &used) || !reflect.DeepEqual(used, want) {
		t.Errorf("DeleteUser = %#v, want %#v", err, want)
	}
	if strings.Contains(err.Error(), "@") {
		t.Errorf("the error text names an address: %q", err)
	}
	if _, err := s.GetUser(ctx, alice); err != nil {
		t.Errorf("GetUser = %v, want the mailbox kept", err)
	}
}

// The catch-all is checked again in the transaction, so one set just after the
// first look still keeps the mailbox.
func TestDeleteUser_RefusesACatchAllSetMeanwhile(t *testing.T) {
	s, _ := newTestStore(t)
	linkedUser(t, s, auth.RoleUser)
	entry, err := s.mailboxEntry(context.Background(), alice)
	if err != nil {
		t.Fatalf("mailboxEntry: %v", err)
	}
	change(t, s, DomainChange{CatchAll: stringP(alice), ExpectStatus: "ACTIVE"})

	err = s.closeMailbox(context.Background(), testActor, entry, auth.RoleUser)

	var used MailboxInUseError
	if !errors.As(err, &used) || !used.CatchAll {
		t.Errorf("closeMailbox = %v, want a MailboxInUseError for the catch-all", err)
	}
}

func change(t *testing.T, s *Store, c DomainChange) {
	t.Helper()
	if err := s.UpdateDomain(context.Background(), testActor, "company-a.com", c); err != nil {
		t.Fatalf("UpdateDomain: %v", err)
	}
}

func TestEraseDeletedUser_RemovesAllItLeftAndNothingElse(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	user := linkedUser(t, s, auth.RoleUser)
	bob := mustCreateUser(t, s, "bob@company-a.com", 0)
	for _, d := range []Delivery{
		delivery(user.ID, "shared", "<shared@x>"), delivery(bob.ID, "shared", "<shared@x>"),
		delivery(user.ID, "ses-2", "<2@x>"), delivery(user.ID, "ses-3", ""),
	} {
		if _, err := s.Deliver(ctx, d); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}
	bobsBefore := len(keysNaming(t, client, s.table, bob.ID))
	// The thread index keeps an entry of a message deleted before the mailbox.
	if err := s.ExpungeMessage(ctx, user.ID, "inbox", 2); err != nil {
		t.Fatalf("ExpungeMessage: %v", err)
	}
	mustDeleteAlice(t, s, user, auth.RoleUser)
	// A request that was under way may write this once more.
	putKey(t, client, s.table, "RCV#"+user.ID, recoverySK)

	if err := s.EraseThreadIndex(ctx, client, user.ID); err != nil {
		t.Fatalf("EraseThreadIndex: %v", err)
	}

	steps := 0
	for done := false; !done; steps++ {
		if steps > 100 {
			t.Fatal("EraseDeletedUser never finishes")
		}
		var err error
		if done, err = s.EraseDeletedUser(ctx, user.ID, 2); err != nil {
			t.Fatalf("EraseDeletedUser: %v", err)
		}
	}

	if left := keysNaming(t, client, s.table, user.ID); len(left) != 0 {
		t.Errorf("still there: %q", left)
	}
	if steps < 3 {
		t.Errorf("finished in %d steps, want batches of 2", steps)
	}
	if got := len(keysNaming(t, client, s.table, bob.ID)); got != bobsBefore {
		t.Errorf("bob has %d items, want the %d from before", got, bobsBefore)
	}
	for blob, want := range map[string]string{"shared": "1", "ses-2": "0", "ses-3": "0"} {
		if got := number(t, getItem(t, client, s.table, "BLOB#inbound/"+blob, "#"), "refs"); got != want {
			t.Errorf("%s has %s references, want %s", blob, got, want)
		}
	}
	if _, err := s.EraseDeletedUser(ctx, user.ID, 2); !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("EraseDeletedUser again = %v, want ErrNoSuchUser", err)
	}
}

func TestEraseDeletedUser_NeverTouchesAMailboxInUse(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	user := linkedUser(t, s, auth.RoleUser)
	before := keysNaming(t, client, s.table, user.ID)

	if _, err := s.EraseDeletedUser(ctx, user.ID, 25); !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("EraseDeletedUser of a live mailbox = %v, want ErrNoSuchUser", err)
	}
	if err := s.EraseThreadIndex(ctx, client, user.ID); !errors.Is(err, ErrNoSuchUser) {
		t.Errorf("EraseThreadIndex of a live mailbox = %v, want ErrNoSuchUser", err)
	}
	// Even a wrong entry in the list of deleted mailboxes erases nothing.
	putKey(t, client, s.table, deletedUsersPK, user.ID)
	if _, err := s.EraseDeletedUser(ctx, user.ID, 25); err == nil || errors.Is(err, ErrNoSuchUser) {
		t.Errorf("EraseDeletedUser of a listed live mailbox = %v, want a refusal", err)
	}
	if err := s.EraseThreadIndex(ctx, client, user.ID); !errors.Is(err, errMailboxInUse) {
		t.Errorf("EraseThreadIndex of a listed live mailbox = %v, want errMailboxInUse", err)
	}
	if after := keysNaming(t, client, s.table, user.ID); len(after) != len(before)+1 {
		t.Errorf("items = %q, want those from before and the list entry", after)
	}
	for _, bad := range []func() (bool, error){
		func() (bool, error) { return s.EraseDeletedUser(ctx, "a#b", 25) },
		func() (bool, error) { return s.EraseDeletedUser(ctx, user.ID, 0) },
		func() (bool, error) { return s.EraseDeletedUser(ctx, user.ID, eraseTogether+1) },
		func() (bool, error) { return false, s.EraseThreadIndex(ctx, client, "a#b") },
	} {
		if _, err := bad(); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("EraseDeletedUser(bad input) = %v, want ErrInvalidKey", err)
		}
	}
}

// Two runs at once, or one that failed half-way, give a raw message back once.
func TestEraseDeletedUser_ReleasesARawMessageOnce(t *testing.T) {
	s, client := newTestStore(t)
	ctx := context.Background()
	user := linkedUser(t, s, auth.RoleUser)
	if _, err := s.Deliver(ctx, delivery(user.ID, "ses-1", "<1@x>")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	item := getItem(t, client, s.table, "USR#"+user.ID, messageSK("inbox", 1))
	mustDeleteAlice(t, s, user, auth.RoleUser)

	// A late change to a message of a closed mailbox finds nothing, at once.
	if err := s.ExpungeMessage(ctx, user.ID, "inbox", 1); !errors.Is(err, ErrNoSuchMessage) {
		t.Errorf("ExpungeMessage = %v, want ErrNoSuchMessage", err)
	}

	for range 2 {
		if err := s.eraseMessage(ctx, user.ID, item); err != nil {
			t.Fatalf("eraseMessage: %v", err)
		}
	}

	if got := number(t, getItem(t, client, s.table, "BLOB#inbound/ses-1", "#"), "refs"); got != "0" {
		t.Errorf("references = %s, want 0", got)
	}
}

func TestListDeletedUsers_ReportsAFailedRead(t *testing.T) {
	s, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.ListDeletedUsers(ctx); err == nil {
		t.Error("ListDeletedUsers with a cancelled context succeeded")
	}
}
