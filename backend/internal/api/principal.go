package api

import (
	"context"
	"sync"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
)

// maxCachedPrincipals bounds the cache of one Lambda instance.
const maxCachedPrincipals = 10_000

// PrincipalCache authorizes Cognito users with auth.Authorize, the rules of
// the sign-in guard, and keeps allowed principals for a TTL. A suspension
// therefore takes effect within the TTL. Denials are not cached.
type PrincipalCache struct {
	dir     auth.Directory
	ttl     time.Duration
	now     func() time.Time
	mu      sync.Mutex
	entries map[string]cachedPrincipal
}

type cachedPrincipal struct {
	principal auth.Principal
	expires   time.Time
}

// NewPrincipalCache returns a cache that reads principals from dir.
func NewPrincipalCache(dir auth.Directory, ttl time.Duration) *PrincipalCache {
	return &PrincipalCache{dir: dir, ttl: ttl, now: time.Now, entries: map[string]cachedPrincipal{}}
}

// Authorize returns the principal of sub, from the cache when it is fresh.
func (c *PrincipalCache) Authorize(ctx context.Context, sub string) (auth.Principal, error) {
	if p, ok := c.get(sub); ok {
		return p, nil
	}
	p, err := auth.Authorize(ctx, c.dir, sub)
	if err != nil {
		return auth.Principal{}, err
	}
	c.put(sub, p)
	return *p, nil
}

func (c *PrincipalCache) get(sub string) (auth.Principal, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[sub]
	if !ok || !c.now().Before(e.expires) {
		return auth.Principal{}, false
	}
	return e.principal, true
}

func (c *PrincipalCache) put(sub string, p *auth.Principal) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCachedPrincipals {
		clear(c.entries)
	}
	c.entries[sub] = cachedPrincipal{principal: *p, expires: c.now().Add(c.ttl)}
}
