package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

const (
	// maxCachedPrincipals bounds the cache of one Lambda instance.
	maxCachedPrincipals = 10_000
	// denialTTL keeps a denied user from making every request cost table reads.
	denialTTL = 10 * time.Second
)

// PrincipalCache authorizes Cognito users with auth.Authorize, the rules of
// the sign-in guard. It keeps allowed principals for a TTL, so a suspension or
// a role change takes effect within it, and denials for denialTTL. Directory
// errors are never cached.
type PrincipalCache struct {
	dir     auth.Directory
	ttl     time.Duration
	now     func() time.Time
	mu      sync.Mutex
	entries map[string]cachedPrincipal
}

type cachedPrincipal struct {
	principal auth.Principal
	err       error
	expires   time.Time
}

// NewPrincipalCache returns a cache that reads principals from dir.
func NewPrincipalCache(dir auth.Directory, ttl time.Duration) *PrincipalCache {
	return &PrincipalCache{dir: dir, ttl: ttl, now: time.Now, entries: map[string]cachedPrincipal{}}
}

// Authorize returns the principal of sub, from the cache when it is fresh.
func (c *PrincipalCache) Authorize(ctx context.Context, sub string) (auth.Principal, error) {
	if e, ok := c.get(sub); ok {
		return e.principal, e.err
	}
	return c.AuthorizeFresh(ctx, sub)
}

// AuthorizeFresh reads the principal of sub from the table, never from the
// cache, and caches the result. Writes, admin routes and links use it
// (needsFreshPrincipal), so a demotion or suspension stops them at once
// instead of after the cache TTL.
func (c *PrincipalCache) AuthorizeFresh(ctx context.Context, sub string) (auth.Principal, error) {
	p, err := auth.Authorize(ctx, c.dir, sub)
	switch {
	case errors.Is(err, auth.ErrNotActive):
		c.store(sub, cachedPrincipal{err: err}, denialTTL)
		return auth.Principal{}, err
	case err != nil:
		return auth.Principal{}, err
	}
	c.put(sub, p)
	return *p, nil
}

func (c *PrincipalCache) get(sub string) (cachedPrincipal, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[sub]
	if !ok || !c.now().Before(e.expires) {
		return cachedPrincipal{}, false
	}
	return e, true
}

func (c *PrincipalCache) put(sub string, p *auth.Principal) {
	c.store(sub, cachedPrincipal{principal: *p}, c.ttl)
}

func (c *PrincipalCache) store(sub string, e cachedPrincipal, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCachedPrincipals {
		clear(c.entries)
	}
	e.expires = c.now().Add(ttl)
	c.entries[sub] = e
}
