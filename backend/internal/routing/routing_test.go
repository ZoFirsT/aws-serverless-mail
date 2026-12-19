package routing

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type fakeDirectory struct {
	domains   map[string]*Domain
	addresses map[string]*AddressEntry
	err       error
}

func (f *fakeDirectory) GetDomain(_ context.Context, name string) (*Domain, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.domains[name], nil
}

func (f *fakeDirectory) GetAddress(_ context.Context, email string) (*AddressEntry, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.addresses[email], nil
}

func directory() *fakeDirectory {
	return &fakeDirectory{
		domains: map[string]*Domain{
			"company-a.com": {Name: "company-a.com", Status: DomainActive, Type: DomainPrimary, CatchAll: "info@company-a.com"},
			"company-b.com": {Name: "company-b.com", Status: DomainActive, Type: DomainPrimary},
			"a-alias.com":   {Name: "a-alias.com", Status: DomainActive, Type: DomainAlias, AliasOf: "company-a.com"},
			"pending.com":   {Name: "pending.com", Status: DomainPendingDNS, Type: DomainPrimary},
			"b-alias.com":   {Name: "b-alias.com", Status: DomainSuspended, Type: DomainAlias, AliasOf: "company-a.com"},
		},
		addresses: map[string]*AddressEntry{
			"alice@company-a.com": {Email: "alice@company-a.com", Type: AddressUser, UserID: "u-alice"},
			"bob@company-a.com":   {Email: "bob@company-a.com", Type: AddressUser, UserID: "u-bob"},
			"info@company-a.com":  {Email: "info@company-a.com", Type: AddressUser, UserID: "u-info"},
			"carol@company-b.com": {Email: "carol@company-b.com", Type: AddressUser, UserID: "u-carol"},
			"team@company-a.com": {
				Email: "team@company-a.com", Type: AddressAlias,
				Targets: []string{"alice@company-a.com", "bob@company-a.com", "someone@gmail.com"},
			},
			"all@company-a.com": {Email: "all@company-a.com", Type: AddressAlias, Targets: []string{"team@company-a.com"}},
			"loop@company-a.com": {
				Email: "loop@company-a.com", Type: AddressAlias, Targets: []string{"loop2@company-a.com"},
			},
			"loop2@company-a.com": {
				Email: "loop2@company-a.com", Type: AddressAlias, Targets: []string{"loop@company-a.com"},
			},
		},
	}
}

var clean = Verdicts{SPF: VerdictPass, DKIM: VerdictPass, DMARC: VerdictPass, Spam: VerdictPass, Virus: VerdictPass}

func TestResolve(t *testing.T) {
	tests := []struct {
		name       string
		recipients []string
		verdicts   Verdicts
		want       Decision
	}{
		{
			name:       "user address goes to the inbox",
			recipients: []string{"alice@company-a.com"},
			verdicts:   clean,
			want:       Decision{Deliver: []Target{{UserID: "u-alice", Email: "alice@company-a.com", Folder: FolderInbox, Recipient: "alice@company-a.com"}}},
		},
		{
			name:       "recipients are trimmed, lowercased and deduplicated",
			recipients: []string{" Alice@Company-A.com ", "alice@company-a.com"},
			verdicts:   clean,
			want:       Decision{Deliver: []Target{{UserID: "u-alice", Email: "alice@company-a.com", Folder: FolderInbox, Recipient: "alice@company-a.com"}}},
		},
		{
			name:       "alias fans out to local users once, skipping external targets",
			recipients: []string{"team@company-a.com", "bob@company-a.com"},
			verdicts:   clean,
			want: Decision{Deliver: []Target{
				{UserID: "u-alice", Email: "alice@company-a.com", Folder: FolderInbox, Recipient: "team@company-a.com"},
				{UserID: "u-bob", Email: "bob@company-a.com", Folder: FolderInbox, Recipient: "team@company-a.com"},
			}},
		},
		{
			name:       "alias of an alias resolves one more level",
			recipients: []string{"all@company-a.com"},
			verdicts:   clean,
			want: Decision{Deliver: []Target{
				{UserID: "u-alice", Email: "alice@company-a.com", Folder: FolderInbox, Recipient: "all@company-a.com"},
				{UserID: "u-bob", Email: "bob@company-a.com", Folder: FolderInbox, Recipient: "all@company-a.com"},
			}},
		},
		{
			name:       "alias loop delivers nothing and does not hang",
			recipients: []string{"loop@company-a.com"},
			verdicts:   clean,
			want:       Decision{},
		},
		{
			name:       "unknown address falls back to the domain catch-all",
			recipients: []string{"nobody@company-a.com"},
			verdicts:   clean,
			want:       Decision{Deliver: []Target{{UserID: "u-info", Email: "info@company-a.com", Folder: FolderInbox, Recipient: "nobody@company-a.com"}}},
		},
		{
			name:       "alias domain maps to the primary domain",
			recipients: []string{"alice@a-alias.com"},
			verdicts:   clean,
			want:       Decision{Deliver: []Target{{UserID: "u-alice", Email: "alice@company-a.com", Folder: FolderInbox, Recipient: "alice@a-alias.com"}}},
		},
		{
			name:       "unknown recipient is bounced when SPF passes and DMARC does not fail",
			recipients: []string{"ghost@company-b.com"},
			verdicts:   Verdicts{SPF: VerdictPass, DMARC: VerdictGray, Spam: VerdictPass, Virus: VerdictPass},
			want:       Decision{Bounce: []string{"ghost@company-b.com"}},
		},
		{
			name:       "unknown recipient is dropped silently when SPF does not pass (no backscatter)",
			recipients: []string{"ghost@company-b.com"},
			verdicts:   Verdicts{SPF: VerdictFail, DMARC: VerdictPass, Spam: VerdictPass, Virus: VerdictPass},
			want:       Decision{},
		},
		{
			name:       "unknown recipient is dropped silently when DMARC fails",
			recipients: []string{"ghost@company-b.com"},
			verdicts:   Verdicts{SPF: VerdictPass, DMARC: VerdictFail, Spam: VerdictPass, Virus: VerdictPass},
			want:       Decision{},
		},
		{
			name:       "a domain that is not active counts as an unknown recipient",
			recipients: []string{"x@pending.com"},
			verdicts:   clean,
			want:       Decision{Bounce: []string{"x@pending.com"}},
		},
		{
			name:       "an alias domain that is not active itself counts as an unknown recipient",
			recipients: []string{"alice@b-alias.com"},
			verdicts:   clean,
			want:       Decision{Bounce: []string{"alice@b-alias.com"}},
		},
		{
			name:       "a domain we do not host is ignored without a bounce",
			recipients: []string{"someone@elsewhere.net", "carol@company-b.com"},
			verdicts:   clean,
			want:       Decision{Deliver: []Target{{UserID: "u-carol", Email: "carol@company-b.com", Folder: FolderInbox, Recipient: "carol@company-b.com"}}},
		},
		{
			name:       "spam goes to junk",
			recipients: []string{"alice@company-a.com"},
			verdicts:   Verdicts{SPF: VerdictPass, DMARC: VerdictPass, Spam: VerdictFail, Virus: VerdictPass},
			want:       Decision{Deliver: []Target{{UserID: "u-alice", Email: "alice@company-a.com", Folder: FolderJunk, Recipient: "alice@company-a.com"}}},
		},
		{
			name:       "DMARC failure goes to junk",
			recipients: []string{"alice@company-a.com"},
			verdicts:   Verdicts{SPF: VerdictPass, DMARC: VerdictFail, Spam: VerdictPass, Virus: VerdictPass},
			want:       Decision{Deliver: []Target{{UserID: "u-alice", Email: "alice@company-a.com", Folder: FolderJunk, Recipient: "alice@company-a.com"}}},
		},
		{
			name:       "virus drops the whole message",
			recipients: []string{"alice@company-a.com", "ghost@company-b.com"},
			verdicts:   Verdicts{SPF: VerdictPass, DMARC: VerdictPass, Spam: VerdictPass, Virus: VerdictFail},
			want:       Decision{Drop: true},
		},
		{
			name:       "malformed recipients are ignored",
			recipients: []string{"", "no-at-sign", "@company-a.com", "alice@company-a.com"},
			verdicts:   clean,
			want:       Decision{Deliver: []Target{{UserID: "u-alice", Email: "alice@company-a.com", Folder: FolderInbox, Recipient: "alice@company-a.com"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve(context.Background(), directory(), tt.recipients, tt.verdicts)

			if err != nil {
				t.Fatalf("Resolve() error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Resolve() =\n %+v\nwant\n %+v", got, tt.want)
			}
		})
	}
}

func TestResolve_IgnoresCatchAllOnAnotherDomain(t *testing.T) {
	dir := directory()
	dir.domains["company-b.com"].CatchAll = "alice@company-a.com" // misconfigured: crosses tenants

	got, err := Resolve(context.Background(), dir, []string{"ghost@company-b.com"}, clean)

	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	if want := (Decision{Bounce: []string{"ghost@company-b.com"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve() = %+v, want %+v", got, want)
	}
}

func TestResolve_DirectoryErrorIsReturnedForRetry(t *testing.T) {
	dir := directory()
	dir.err = errors.New("throttled")

	_, err := Resolve(context.Background(), dir, []string{"alice@company-a.com"}, clean)

	if !errors.Is(err, dir.err) {
		t.Errorf("Resolve() error = %v, want the directory error", err)
	}
}

func TestShouldBounce(t *testing.T) {
	tests := []struct {
		spf, dmarc, spam string
		want             bool
	}{
		{VerdictPass, VerdictPass, VerdictPass, true},
		{VerdictPass, VerdictGray, VerdictPass, true},
		{VerdictPass, VerdictProcessingFailed, VerdictPass, true},
		{VerdictPass, VerdictFail, VerdictPass, false},
		{VerdictFail, VerdictPass, VerdictPass, false},
		{VerdictGray, VerdictPass, VerdictPass, false},
		{VerdictProcessingFailed, VerdictPass, VerdictPass, false},
		{VerdictPass, VerdictPass, VerdictFail, false}, // spam is never bounced
	}
	for _, tt := range tests {
		got := Verdicts{SPF: tt.spf, DMARC: tt.dmarc, Spam: tt.spam}.ShouldBounce()

		if got != tt.want {
			t.Errorf("ShouldBounce(SPF=%s, DMARC=%s, Spam=%s) = %v, want %v", tt.spf, tt.dmarc, tt.spam, got, tt.want)
		}
	}
}

func TestResolve_ErrorsDoNotCarryAddresses(t *testing.T) {
	dir := directory()
	dir.err = errors.New("throttled")

	_, err := Resolve(context.Background(), dir, []string{"alice@company-a.com"}, clean)

	if err == nil || strings.Contains(err.Error(), "alice@") {
		t.Errorf("Resolve() error = %v; addresses must not reach logs", err)
	}
}

// A suspended user's mail is kept for them; the target says not to act on it.
func TestResolve_MarksASuspendedUsersDelivery(t *testing.T) {
	dir := directory()
	dir.addresses["alice@company-a.com"].Suspended = true

	got, err := Resolve(context.Background(), dir, []string{"alice@company-a.com"}, Verdicts{SPF: VerdictPass})

	if err != nil || len(got.Deliver) != 1 || !got.Deliver[0].Suspended || len(got.Bounce) != 0 {
		t.Errorf("Resolve = %+v, %v; want one delivery marked suspended", got, err)
	}
}
