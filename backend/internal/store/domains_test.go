package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

func statusP(s routing.DomainStatus) *routing.DomainStatus { return &s }
func stringP(s string) *string                             { return &s }

func domainAudit(t *testing.T, s *Store, domain string) []AuditEntry {
	t.Helper()
	page, err := s.ListAudit(context.Background(), domain, "", MaxAuditPage)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	return page.Entries
}

func TestCreateDomain_IsAudited(t *testing.T) {
	s, _ := newTestStore(t)
	pending := routing.Domain{Name: "company-b.com", Status: routing.DomainPendingDNS, Type: routing.DomainPrimary}

	if err := s.CreateDomain(context.Background(), testActor, pending); err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}

	entries := domainAudit(t, s, "company-b.com")
	if len(entries) != 1 || entries[0].Action != AuditDomainCreate || entries[0].Target != "company-b.com" ||
		!reflect.DeepEqual(entries[0].Detail, []string{"status=PENDING_DNS"}) || entries[0].ActorID != testActor.UserID {
		t.Errorf("audit = %+v, want one domain.create by the actor with the status", entries)
	}
}

func TestCreateDomain_NeedsAnActiveSuperAdmin(t *testing.T) {
	cases := []struct {
		name   string
		role   auth.Role
		status auth.Status
		want   error
	}{
		{"active super admin", auth.RoleSuperAdmin, auth.StatusActive, nil},
		{"suspended super admin", auth.RoleSuperAdmin, auth.StatusSuspended, ErrActorNotAllowed},
		// Adding domains is the platform's job, never a domain admin's.
		{"domain admin", auth.RoleDomainAdmin, auth.StatusActive, ErrActorNotAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			host(t, s, "company-a.com")
			by := adminOf(t, s, tc.role, tc.status)

			err := s.CreateDomain(context.Background(), by, routing.Domain{Name: "company-b.com", Status: routing.DomainPendingDNS, Type: routing.DomainPrimary})

			if !errors.Is(err, tc.want) {
				t.Fatalf("CreateDomain = %v, want %v", err, tc.want)
			}
			if got, _ := s.GetDomain(context.Background(), "company-b.com"); (got != nil) != (tc.want == nil) {
				t.Errorf("domain after CreateDomain = %+v", got)
			}
		})
	}
}

func TestCreateDomain_NeedsAnActor(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.CreateDomain(context.Background(), Actor{}, primary("company-b.com")); !errors.Is(err, ErrInvalidActor) {
		t.Errorf("CreateDomain without an actor = %v, want ErrInvalidActor", err)
	}
}

func TestSetDomainDNS_IsAuditedAndNeedsASuperAdmin(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	dns := DomainDNS{DKIMTokens: []string{"t1", "t2", "t3"}, MailFromLabel: "bounce"}

	if err := s.SetDomainDNS(ctx, adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive), "company-a.com", dns); !errors.Is(err, ErrActorNotAllowed) {
		t.Fatalf("SetDomainDNS by a domain admin = %v, want ErrActorNotAllowed", err)
	}
	if err := s.SetDomainDNS(ctx, testActor, "company-a.com", dns); err != nil {
		t.Fatalf("SetDomainDNS: %v", err)
	}

	info, _ := s.GetDomainInfo(ctx, "company-a.com")
	if !reflect.DeepEqual(info.DNS, dns) {
		t.Errorf("DNS = %+v, want %+v", info.DNS, dns)
	}
	entries := domainAudit(t, s, "company-a.com")
	if entries[0].Action != AuditDomainDNS || !reflect.DeepEqual(entries[0].Detail, []string{"mailFrom=bounce"}) {
		t.Errorf("latest audit = %+v, want domain.dns with the MAIL FROM label", entries[0])
	}
}

func TestUpdateDomain_ChangesStatusAndCatchAll(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	mustCreateUser(t, s, "info@company-a.com", 0)

	err := s.UpdateDomain(ctx, testActor, "company-a.com", DomainChange{
		Status: statusP(routing.DomainSuspended), CatchAll: stringP("info@company-a.com"), ExpectStatus: routing.DomainActive,
	})
	if err != nil {
		t.Fatalf("UpdateDomain: %v", err)
	}

	got, _ := s.GetDomain(ctx, "company-a.com")
	if got.Status != routing.DomainSuspended || got.CatchAll != "info@company-a.com" {
		t.Errorf("domain = %+v, want SUSPENDED with the catch-all", got)
	}
	entries := domainAudit(t, s, "company-a.com")
	want := []string{"status=SUSPENDED", "catchAll=info@company-a.com"}
	if entries[0].Action != AuditDomainUpdate || !reflect.DeepEqual(entries[0].Detail, want) {
		t.Errorf("latest audit = %+v, want domain.update %v", entries[0], want)
	}
}

func TestUpdateDomain_ClearsTheCatchAll(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	mustCreateUser(t, s, "info@company-a.com", 0)
	set := DomainChange{CatchAll: stringP("info@company-a.com"), ExpectStatus: routing.DomainActive}
	if err := s.UpdateDomain(ctx, testActor, "company-a.com", set); err != nil {
		t.Fatalf("set catch-all: %v", err)
	}

	if err := s.UpdateDomain(ctx, testActor, "company-a.com", DomainChange{CatchAll: stringP(""), ExpectStatus: routing.DomainActive}); err != nil {
		t.Fatalf("clear catch-all: %v", err)
	}

	if got, _ := s.GetDomain(ctx, "company-a.com"); got.CatchAll != "" || got.Status != routing.DomainActive {
		t.Errorf("domain = %+v, want ACTIVE without a catch-all", got)
	}
	if entries := domainAudit(t, s, "company-a.com"); !reflect.DeepEqual(entries[0].Detail, []string{"catchAll="}) {
		t.Errorf("latest audit detail = %v, want catchAll=", entries[0].Detail)
	}
}

func TestUpdateDomain_Refusals(t *testing.T) {
	active := routing.DomainActive
	cases := []struct {
		name   string
		change DomainChange
		want   error
	}{
		{"nothing to change", DomainChange{ExpectStatus: active}, ErrInvalidChange},
		{"no expected status", DomainChange{Status: statusP(routing.DomainSuspended)}, ErrInvalidChange},
		{"a status the API does not set", DomainChange{Status: statusP(routing.DomainFailed), ExpectStatus: active}, ErrInvalidChange},
		{"catch-all on another domain", DomainChange{CatchAll: stringP("info@company-b.com"), ExpectStatus: active}, ErrInvalidChange},
		{"catch-all that is not an address", DomainChange{CatchAll: stringP("company-a.com"), ExpectStatus: active}, ErrInvalidChange},
		{"catch-all with a bad local part", DomainChange{CatchAll: stringP("a..b@company-a.com"), ExpectStatus: active}, ErrInvalidChange},
		{"catch-all that does not exist", DomainChange{CatchAll: stringP("nobody@company-a.com"), ExpectStatus: active}, ErrNoSuchAddress},
		{"the status changed since it was read", DomainChange{Status: statusP(routing.DomainSuspended), ExpectStatus: routing.DomainPendingDNS}, ErrDomainChanged},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			host(t, s, "company-a.com")
			before := len(domainAudit(t, s, "company-a.com"))

			err := s.UpdateDomain(context.Background(), testActor, "company-a.com", tc.change)

			if !errors.Is(err, tc.want) {
				t.Fatalf("UpdateDomain = %v, want %v", err, tc.want)
			}
			if got, _ := s.GetDomain(context.Background(), "company-a.com"); got.Status != routing.DomainActive {
				t.Errorf("status after a refused change = %s, want ACTIVE", got.Status)
			}
			if after := len(domainAudit(t, s, "company-a.com")); after != before {
				t.Errorf("audit entries %d -> %d, want no entry for a refused change", before, after)
			}
		})
	}
}

func TestUpdateDomain_MissingDomain(t *testing.T) {
	s, _ := newTestStore(t)
	err := s.UpdateDomain(context.Background(), testActor, "company-z.com", DomainChange{Status: statusP(routing.DomainSuspended), ExpectStatus: routing.DomainActive})
	if !errors.Is(err, ErrDomainChanged) {
		t.Errorf("UpdateDomain(missing) = %v, want ErrDomainChanged", err)
	}
}

func TestUpdateDomain_StatusNeedsASuperAdminButCatchAllOnlyTheDomainAdmin(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	mustCreateUser(t, s, "info@company-a.com", 0)
	by := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive)

	err := s.UpdateDomain(ctx, by, "company-a.com", DomainChange{Status: statusP(routing.DomainSuspended), ExpectStatus: routing.DomainActive})
	if !errors.Is(err, ErrActorNotAllowed) {
		t.Fatalf("status change by a domain admin = %v, want ErrActorNotAllowed", err)
	}
	if err := s.UpdateDomain(ctx, by, "company-a.com", DomainChange{CatchAll: stringP("info@company-a.com"), ExpectStatus: routing.DomainActive}); err != nil {
		t.Fatalf("catch-all change by the domain admin: %v", err)
	}
}

func TestUpdateDomain_NeedsAnActorAndAValidName(t *testing.T) {
	s, _ := newTestStore(t)
	change := DomainChange{Status: statusP(routing.DomainSuspended), ExpectStatus: routing.DomainActive}
	if err := s.UpdateDomain(context.Background(), Actor{}, "company-a.com", change); !errors.Is(err, ErrInvalidActor) {
		t.Errorf("UpdateDomain without an actor = %v, want ErrInvalidActor", err)
	}
	if err := s.UpdateDomain(context.Background(), testActor, "A#B.com", change); !errors.Is(err, ErrInvalidDomain) {
		t.Errorf("UpdateDomain(bad name) = %v, want ErrInvalidDomain", err)
	}
}

func TestUpdateDomain_AnActorWithoutRightsWinsOverAStaleStatus(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	by := adminOf(t, s, auth.RoleSuperAdmin, auth.StatusSuspended)

	err := s.UpdateDomain(context.Background(), by, "company-a.com", DomainChange{Status: statusP(routing.DomainSuspended), ExpectStatus: routing.DomainPendingDNS})

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Errorf("UpdateDomain = %v, want ErrActorNotAllowed: the caller must sign in again before retrying", err)
	}
}

func TestUpdateDomain_MakesAnAliasDomainAndBack(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	host(t, s, "company-a.net")
	if err := s.PutAlias(ctx, testActor, "info@company-a.net", []string{"x@company-a.com"}); err != nil {
		t.Fatalf("PutAlias: %v", err)
	}
	if err := s.UpdateDomain(ctx, testActor, "company-a.net", DomainChange{CatchAll: stringP("info@company-a.net"), ExpectStatus: routing.DomainActive}); err != nil {
		t.Fatalf("set catch-all: %v", err)
	}
	// The catch-all outlives its alias, and the domain is empty.
	if err := s.DeleteAlias(ctx, testActor, "info@company-a.net"); err != nil {
		t.Fatalf("DeleteAlias: %v", err)
	}

	err := s.UpdateDomain(ctx, testActor, "company-a.net", DomainChange{AliasOf: stringP("company-a.com"), ExpectStatus: routing.DomainActive})
	if err != nil {
		t.Fatalf("UpdateDomain alias: %v", err)
	}
	got, _ := s.GetDomain(ctx, "company-a.net")
	if got.Type != routing.DomainAlias || got.AliasOf != "company-a.com" || got.CatchAll != "" {
		t.Errorf("domain = %+v, want an alias of company-a.com without a catch-all", got)
	}
	if entries := domainAudit(t, s, "company-a.net"); !reflect.DeepEqual(entries[0].Detail, []string{"aliasOf=company-a.com"}) {
		t.Errorf("latest audit detail = %v, want aliasOf=company-a.com", entries[0].Detail)
	}

	if err := s.UpdateDomain(ctx, testActor, "company-a.net", DomainChange{AliasOf: stringP(""), ExpectStatus: routing.DomainActive}); err != nil {
		t.Fatalf("UpdateDomain primary: %v", err)
	}
	if got, _ := s.GetDomain(ctx, "company-a.net"); got.Type != routing.DomainPrimary || got.AliasOf != "" {
		t.Errorf("domain = %+v, want a primary domain again", got)
	}
}

func TestUpdateDomain_AliasRefusals(t *testing.T) {
	active := routing.DomainActive
	cases := []struct {
		name   string
		change DomainChange
		want   error
	}{
		{"an alias of itself", DomainChange{AliasOf: stringP("company-a.net"), ExpectStatus: active}, ErrInvalidChange},
		{"an alias of a name that is not a hostname", DomainChange{AliasOf: stringP("Company A"), ExpectStatus: active}, ErrInvalidChange},
		{"an alias with a catch-all", DomainChange{AliasOf: stringP("company-a.com"), CatchAll: stringP("info@company-a.net"), ExpectStatus: active}, ErrInvalidChange},
		{"an alias of a domain not hosted", DomainChange{AliasOf: stringP("company-z.com"), ExpectStatus: active}, ErrBadAliasTarget},
		{"an alias of an alias", DomainChange{AliasOf: stringP("company-a.org"), ExpectStatus: active}, ErrBadAliasTarget},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			ctx := context.Background()
			host(t, s, "company-a.com")
			host(t, s, "company-a.net")
			host(t, s, "company-a.org")
			if err := s.UpdateDomain(ctx, testActor, "company-a.org", DomainChange{AliasOf: stringP("company-a.com"), ExpectStatus: active}); err != nil {
				t.Fatalf("UpdateDomain company-a.org: %v", err)
			}

			err := s.UpdateDomain(ctx, testActor, "company-a.net", tc.change)

			if !errors.Is(err, tc.want) {
				t.Fatalf("UpdateDomain = %v, want %v", err, tc.want)
			}
			if got, _ := s.GetDomain(ctx, "company-a.net"); got.Type != routing.DomainPrimary {
				t.Errorf("domain after a refused change = %+v, want it primary", got)
			}
		})
	}
}

func TestUpdateDomain_AliasNeedsASuperAdmin(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	host(t, s, "company-a.net")
	admin := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive)

	err := s.UpdateDomain(context.Background(), admin, "company-a.com", DomainChange{AliasOf: stringP("company-a.net"), ExpectStatus: routing.DomainActive})

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Fatalf("UpdateDomain by a domain admin = %v, want ErrActorNotAllowed", err)
	}
}

func TestAliasDomain_TakesNoAddressesOfItsOwn(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	mustCreateUser(t, s, "ceo@company-a.com", 0)
	host(t, s, "company-a.net")
	if err := s.UpdateDomain(ctx, testActor, "company-a.net", DomainChange{AliasOf: stringP("company-a.com"), ExpectStatus: routing.DomainActive}); err != nil {
		t.Fatalf("UpdateDomain: %v", err)
	}

	if _, err := s.CreateUser(ctx, testActor, NewUser{Email: "ceo@company-a.net"}); !errors.Is(err, ErrNoSuchDomain) {
		t.Errorf("CreateUser on an alias domain = %v, want ErrNoSuchDomain", err)
	}
	if err := s.PutAlias(ctx, testActor, "team@company-a.net", []string{"ceo@company-a.com"}); !errors.Is(err, ErrNoSuchDomain) {
		t.Errorf("PutAlias on an alias domain = %v, want ErrNoSuchDomain", err)
	}
	err := s.UpdateDomain(ctx, testActor, "company-a.net", DomainChange{CatchAll: stringP("ceo@company-a.net"), ExpectStatus: routing.DomainActive})
	if !errors.Is(err, ErrInvalidChange) && !errors.Is(err, ErrDomainChanged) {
		t.Errorf("a catch-all on an alias domain = %v, want a refusal", err)
	}
}

func TestUpdateDomain_AliasChangeOnStaleTargetIsRefused(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	host(t, s, "company-b.com")
	host(t, s, "company-a.net")
	if err := s.UpdateDomain(ctx, testActor, "company-a.net", DomainChange{AliasOf: stringP("company-a.com"), ExpectStatus: routing.DomainActive}); err != nil {
		t.Fatalf("UpdateDomain: %v", err)
	}

	// Read as primary, changed since to an alias of company-a.com.
	err := s.UpdateDomain(ctx, testActor, "company-a.net", DomainChange{
		AliasOf: stringP("company-b.com"), ExpectStatus: routing.DomainActive, ExpectAliasOf: stringP(""),
	})

	if !errors.Is(err, ErrDomainChanged) {
		t.Fatalf("UpdateDomain on a stale alias = %v, want ErrDomainChanged", err)
	}
}

func TestUpdateDomain_PrimaryAgainWithAMissingCatchAllSaysTheCatchAll(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	host(t, s, "company-a.net")
	if err := s.UpdateDomain(ctx, testActor, "company-a.net", DomainChange{AliasOf: stringP("company-a.com"), ExpectStatus: routing.DomainActive}); err != nil {
		t.Fatalf("UpdateDomain: %v", err)
	}

	err := s.UpdateDomain(ctx, testActor, "company-a.net", DomainChange{
		AliasOf: stringP(""), CatchAll: stringP("nobody@company-a.net"), ExpectStatus: routing.DomainActive,
	})

	if !errors.Is(err, ErrNoSuchAddress) {
		t.Fatalf("UpdateDomain = %v, want ErrNoSuchAddress", err)
	}
}

func TestUpdateDomain_PausesSendingOnceAndResumesIt(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	host(t, s, "company-a.com")
	paused, resumed := true, false
	pause := DomainChange{SendingPaused: &paused, ExpectStatus: routing.DomainActive}

	if err := s.UpdateDomain(ctx, testActor, "company-a.com", pause); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if got, _ := s.GetDomain(ctx, "company-a.com"); !got.SendingPaused || got.Status != routing.DomainActive {
		t.Errorf("domain = %+v, want ACTIVE with sending paused", got)
	}
	if entries := domainAudit(t, s, "company-a.com"); !reflect.DeepEqual(entries[0].Detail, []string{"sendingPaused=true"}) {
		t.Errorf("latest audit detail = %v", entries[0].Detail)
	}
	// Two events can find the domain over the limit at once: one pauses it and tells the operators.
	if err := s.UpdateDomain(ctx, testActor, "company-a.com", pause); !errors.Is(err, ErrDomainChanged) {
		t.Errorf("pause again = %v, want ErrDomainChanged", err)
	}

	if err := s.UpdateDomain(ctx, testActor, "company-a.com", DomainChange{SendingPaused: &resumed, ExpectStatus: routing.DomainActive}); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if got, _ := s.GetDomain(ctx, "company-a.com"); got.SendingPaused {
		t.Error("sending is still paused")
	}
}

func TestUpdateDomain_OnlyASuperAdminPausesSending(t *testing.T) {
	s, _ := newTestStore(t)
	ctx := context.Background()
	admin := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive)
	resumed := false

	err := s.UpdateDomain(ctx, admin, "company-a.com", DomainChange{SendingPaused: &resumed, ExpectStatus: routing.DomainActive})

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Errorf("UpdateDomain = %v, want ErrActorNotAllowed", err)
	}
}
