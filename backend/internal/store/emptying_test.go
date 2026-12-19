package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

func aliasOf(target string) DomainChange {
	return DomainChange{AliasOf: stringP(target), ExpectStatus: routing.DomainActive}
}

// hostAll hosts company-a.com, company-b.com and company-c.com.
func hostAll(t *testing.T, s *Store) {
	t.Helper()
	for _, name := range []string{"company-a.com", "company-b.com", "company-c.com"} {
		host(t, s, name)
	}
}

func TestUpdateDomain_OnlyAnEmptyDomainBecomesAnAlias(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		setup func(t *testing.T, s *Store)
	}{
		{"a mailbox", func(t *testing.T, s *Store) { mustCreateUser(t, s, "alice@company-b.com", 0) }},
		{"an alias", func(t *testing.T, s *Store) {
			if err := s.PutAlias(ctx, testActor, "team@company-b.com", []string{"x@company-a.com"}); err != nil {
				t.Fatalf("PutAlias: %v", err)
			}
		}},
		{"a domain that is an alias of it", func(t *testing.T, s *Store) {
			if err := s.UpdateDomain(ctx, testActor, "company-c.com", aliasOf("company-b.com")); err != nil {
				t.Fatalf("UpdateDomain: %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			hostAll(t, s)
			tc.setup(t, s)

			err := s.UpdateDomain(ctx, testActor, "company-b.com", aliasOf("company-a.com"))

			if !errors.Is(err, ErrDomainInUse) {
				t.Errorf("UpdateDomain = %v, want ErrDomainInUse", err)
			}
			if d, _ := s.GetDomain(ctx, "company-b.com"); d.Type != routing.DomainPrimary {
				t.Errorf("domain = %+v, want it primary", d)
			}
			// The refused change holds nothing: the domain takes addresses again.
			if _, err := s.CreateUser(ctx, testActor, NewUser{Email: "new@company-b.com"}); err != nil {
				t.Errorf("CreateUser after the refusal: %v", err)
			}
		})
	}
}

func TestUpdateDomain_ADomainAdminLearnsNothingAndHoldsNothing(t *testing.T) {
	s, _ := newTestStore(t)
	hostAll(t, s)
	by := adminOf(t, s, auth.RoleDomainAdmin, auth.StatusActive)

	err := s.UpdateDomain(context.Background(), by, "company-a.com", aliasOf("company-b.com"))

	if !errors.Is(err, ErrActorNotAllowed) {
		t.Errorf("UpdateDomain by a domain admin = %v, want ErrActorNotAllowed", err)
	}
	if _, err := s.CreateUser(context.Background(), testActor, NewUser{Email: "new@company-a.com"}); err != nil {
		t.Errorf("CreateUser after the refusal: %v", err)
	}
}

func TestWhileEmpty_TheDomainGainsNothing(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	now := s.now()

	err := s.whileEmpty(ctx, testActor, "company-b.com", func(ctx context.Context, _ string) error {
		_, createErr := s.CreateUser(ctx, testActor, NewUser{Email: "alice@company-b.com"})
		if !errors.Is(createErr, ErrNoSuchDomain) {
			t.Errorf("CreateUser = %v, want ErrNoSuchDomain", createErr)
		}
		if err := s.PutAlias(ctx, testActor, "team@company-b.com", []string{"x@company-a.com"}); !errors.Is(err, ErrNoSuchDomain) {
			t.Errorf("PutAlias = %v, want ErrNoSuchDomain", err)
		}
		if err := s.UpdateDomain(ctx, testActor, "company-c.com", aliasOf("company-b.com")); !errors.Is(err, ErrBadAliasTarget) {
			t.Errorf("another alias of it = %v, want ErrBadAliasTarget", err)
		}
		if err := s.UpdateDomain(ctx, testActor, "company-b.com", aliasOf("company-a.com")); !errors.Is(err, ErrBusy) {
			t.Errorf("a second change = %v, want ErrBusy", err)
		}
		// A hold whose holder died ends by itself.
		s.now = func() time.Time { return now.Add(emptyingTTL + time.Second) }
		if _, err := s.CreateUser(ctx, testActor, NewUser{Email: "late@company-b.com"}); err != nil {
			t.Errorf("CreateUser after the hold ran out = %v", err)
		}
		return errors.New("stop here")
	})
	if err == nil || err.Error() != "stop here" {
		t.Errorf("whileEmpty = %v, want the change's own error", err)
	}
}

func TestWhileEmpty_AFailedChangeEndsTheHoldAtOnce(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	stop := errors.New("stop here")

	err := s.whileEmpty(ctx, testActor, "company-b.com", func(context.Context, string) error { return stop })

	if !errors.Is(err, stop) {
		t.Errorf("whileEmpty = %v, want the change's own error", err)
	}
	// The clock has not moved, so only the release can have ended the hold.
	if _, err := s.CreateUser(ctx, testActor, NewUser{Email: "new@company-b.com"}); err != nil {
		t.Errorf("CreateUser after the failed change = %v", err)
	}
}

// beforeFirstQuery runs a function just before the first Query it passes on.
type beforeFirstQuery struct {
	DB
	once sync.Once
	run  func()
}

func (q *beforeFirstQuery) Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	q.once.Do(q.run)
	return q.DB.Query(ctx, in, opts...)
}

// TestUpdateDomain_HoldsTheDomainBeforeItLooks adds a mailbox between the two
// steps. Were the order the other way round, it would be accepted unseen.
func TestUpdateDomain_HoldsTheDomainBeforeItLooks(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	other := *s
	var createErr error
	s.db = &beforeFirstQuery{DB: s.db, run: func() {
		_, createErr = other.CreateUser(ctx, testActor, NewUser{Email: "alice@company-b.com"})
	}}

	err := s.UpdateDomain(ctx, testActor, "company-b.com", aliasOf("company-a.com"))

	if !errors.Is(createErr, ErrNoSuchDomain) {
		t.Errorf("CreateUser while the domain is looked at = %v, want ErrNoSuchDomain", createErr)
	}
	if err != nil {
		t.Errorf("UpdateDomain = %v, want the empty domain to become an alias", err)
	}
}

func TestUpdateDomain_AnOldHoldCannotFinish(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	hostAll(t, s)
	now := s.now()

	err := s.whileEmpty(ctx, testActor, "company-b.com", func(ctx context.Context, held string) error {
		s.now = func() time.Time { return now.Add(emptyingTTL + time.Second) }
		if err := s.UpdateDomain(ctx, testActor, "company-b.com", aliasOf("company-a.com")); err != nil {
			t.Errorf("a new change after the hold ran out = %v", err)
		}
		return s.writeDomainChange(ctx, testActor, "company-b.com", aliasOf("company-c.com"), held)
	})

	if !errors.Is(err, ErrDomainChanged) {
		t.Errorf("the old change = %v, want ErrDomainChanged", err)
	}
	if d, _ := s.GetDomain(ctx, "company-b.com"); d.AliasOf != "company-a.com" {
		t.Errorf("domain = %+v, want the alias of company-a.com", d)
	}
}

func TestUpdateDomain_AMissingDomainIsNotHeld(t *testing.T) {
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")

	err := s.UpdateDomain(context.Background(), testActor, "company-z.com", aliasOf("company-a.com"))

	if !errors.Is(err, ErrDomainChanged) {
		t.Errorf("UpdateDomain(missing) = %v, want ErrDomainChanged", err)
	}
	if d, _ := s.GetDomainInfo(context.Background(), "company-z.com"); d != nil {
		t.Errorf("domain = %+v, want none created", d)
	}
}

// TestUpdateDomain_RacesWithANewMailbox runs both at once: a domain must
// never end up as an alias with a mailbox no mail reaches.
func TestUpdateDomain_RacesWithANewMailbox(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	const rounds = 15
	for i := range rounds {
		name := fmt.Sprintf("race-%d.example", i)
		host(t, s, name)
		var wg sync.WaitGroup
		var createErr, aliasErr error
		wg.Go(func() { _, createErr = s.CreateUser(ctx, testActor, NewUser{Email: "alice@" + name}) })
		wg.Go(func() { aliasErr = s.UpdateDomain(ctx, testActor, name, aliasOf("company-a.com")) })
		wg.Wait()

		if createErr == nil && aliasErr == nil {
			t.Fatalf("round %d: the domain has a mailbox and is an alias", i)
		}
	}
}
