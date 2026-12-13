package main

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

type fakeStore struct {
	domains   []routing.Domain
	users     []store.NewUser
	addresses []routing.AddressEntry
}

func (f *fakeStore) PutDomain(_ context.Context, d routing.Domain) error {
	f.domains = append(f.domains, d)
	return nil
}

func (f *fakeStore) CreateUser(_ context.Context, u store.NewUser) (store.User, error) {
	f.users = append(f.users, u)
	return store.User{ID: "u1", Email: strings.ToLower(u.Email)}, nil
}

func (f *fakeStore) PutAddress(_ context.Context, a routing.AddressEntry) error {
	f.addresses = append(f.addresses, a)
	return nil
}

func runWith(t *testing.T, args ...string) (*fakeStore, string, error) {
	t.Helper()
	s := &fakeStore{}
	var out bytes.Buffer
	err := run(context.Background(), args, &out, func(context.Context) (adminStore, error) { return s, nil })
	return s, out.String(), err
}

func TestRun_DomainAdd(t *testing.T) {
	s, out, err := runWith(t, "domain", "add", "--catch-all", "Info@Example.com", "Example.com")

	want := []routing.Domain{{Name: "example.com", Status: routing.DomainActive, Type: routing.DomainPrimary, CatchAll: "info@example.com"}}
	if err != nil || !reflect.DeepEqual(s.domains, want) || !strings.Contains(out, "ACTIVE") {
		t.Errorf("err=%v domains=%+v out=%q", err, s.domains, out)
	}
}

func TestRun_UserAddConvertsQuota(t *testing.T) {
	s, _, err := runWith(t, "user", "add", "--quota-mb", "5", "hello@example.com")

	if err != nil || len(s.users) != 1 || s.users[0].QuotaBytes != 5*bytesPerMB {
		t.Errorf("err=%v users=%+v", err, s.users)
	}
}

func TestRun_AliasAdd(t *testing.T) {
	s, _, err := runWith(t, "alias", "add", "Team@Example.com", "a@example.com, B@example.com")

	want := []routing.AddressEntry{{Email: "team@example.com", Type: routing.AddressAlias, Targets: []string{"a@example.com", "b@example.com"}}}
	if err != nil || !reflect.DeepEqual(s.addresses, want) {
		t.Errorf("err=%v addresses=%+v", err, s.addresses)
	}
}

func TestRun_DNSPrintsTheEightRecords(t *testing.T) {
	_, out, err := runWith(t, "dns", "--dkim", strings.Repeat("a", 32)+","+strings.Repeat("b", 32)+","+strings.Repeat("c", 32), "--mail-from", "gossip", "example.com")

	if err != nil {
		t.Fatalf("dns: %v", err)
	}
	if lines := strings.Count(out, "\tIN\t"); lines != 8 {
		t.Errorf("printed %d records, want 8:\n%s", lines, out)
	}
	if !strings.Contains(out, "gossip.example.com.") {
		t.Errorf("MAIL FROM label not used:\n%s", out)
	}
}

func TestRun_RejectsBadUsage(t *testing.T) {
	for _, args := range [][]string{
		{}, {"domain"}, {"domain", "remove", "x.com"}, {"domain", "add"}, {"user", "add", "--quota-mb", "-1", "a@b.c"},
		{"alias", "add", "only-one-arg"}, {"alias", "add", "a@b.c", " , "}, {"widget", "add", "x"}, {"dns"},
	} {
		if _, _, err := runWith(t, args...); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) error = %v, want errUsage", args, err)
		}
	}
}

func TestRun_DNSValidatesInput(t *testing.T) {
	if _, _, err := runWith(t, "dns", "--dkim", "short", "example.com"); err == nil || errors.Is(err, errUsage) {
		t.Errorf("dns with bad tokens: err = %v, want a validation error", err)
	}
}
