package api

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

func identitiesOf(t *testing.T, f *fixture, sub string) []any {
	t.Helper()
	rec := f.get(t, "/api/identities", sub)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	data, _ := decode(t, rec)["data"].([]any)
	return data
}

func TestIdentities_ListTheMailboxThenTheAliasesThatForwardToIt(t *testing.T) {
	f := newFixture()

	got := identitiesOf(t, f, "sub-bob")

	want := []any{
		map[string]any{"address": "bob@example.com", "kind": "mailbox"},
		map[string]any{"address": "team@example.com", "kind": "alias"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("identities = %v, want %v", got, want)
	}
}

func TestIdentities_LeaveOutAliasesForSomeoneElse(t *testing.T) {
	f := newFixture()

	got := identitiesOf(t, f, "sub-alice")

	want := []any{map[string]any{"address": "alice@example.com", "kind": "mailbox"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("identities = %v, want only alice's mailbox", got)
	}
}

func TestIdentities_MatchTargetsAsTheSenderCheckDoes(t *testing.T) {
	f := newFixture()
	f.admin.aliases = []store.Alias{
		{Email: "sales@example.com", Targets: []string{" Alice@Example.com "}},
		{Email: "help@example.com", Targets: []string{"carol@example.com", "alice@example.com"}},
		{Email: "abroad@example.com", Targets: []string{"alice@example.org"}},
	}

	got := identitiesOf(t, f, "sub-alice")

	want := []any{
		map[string]any{"address": "alice@example.com", "kind": "mailbox"},
		map[string]any{"address": "help@example.com", "kind": "alias"},
		map[string]any{"address": "sales@example.com", "kind": "alias"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("identities = %v, want %v", got, want)
	}
}

func TestIdentities_CarryTheUsersOwnSenderName(t *testing.T) {
	f := newFixture()
	f.admin.names = map[string]string{"u-bob": "Bob Example"}

	bobs, alices := identitiesOf(t, f, "sub-bob"), identitiesOf(t, f, "sub-alice")

	want := []any{
		map[string]any{"address": "bob@example.com", "kind": "mailbox", "name": "Bob Example"},
		map[string]any{"address": "team@example.com", "kind": "alias", "name": "Bob Example"},
	}
	if !reflect.DeepEqual(bobs, want) {
		t.Errorf("bob's identities = %v, want %v", bobs, want)
	}
	if strings.Contains(fmt.Sprint(alices), "Bob") {
		t.Errorf("alice's identities = %v, want no name of bob's", alices)
	}
}

func TestIdentities_FailWhenTheNameCannotBeRead(t *testing.T) {
	f := newFixture()
	f.admin.nameErr = errors.New("throttled")

	// Better no list than mail that goes out without the name.
	if rec := f.get(t, "/api/identities", "sub-alice"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

func TestIdentities_FailWhenTheDirectoryCannotBeRead(t *testing.T) {
	f := newFixture()
	f.admin.listErr = errors.New("throttled")

	rec := f.get(t, "/api/identities", "sub-alice")

	// The API's answer to any store failure: try again later.
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}
