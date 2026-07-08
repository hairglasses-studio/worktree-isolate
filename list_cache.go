package worktree

// list_cache.go — TTL cache for expensive worktree listings. With 1000+
// linked worktrees, `git worktree list --porcelain` takes seconds and is called
// repeatedly per loop iteration across many agents — serialized git invocations
// contending on the object DB. A short-TTL cache collapses these to one call per
// window; Add/Remove invalidate it so freshness is preserved where it matters.

import (
	"sync"
	"time"
)

// DefaultListCacheTTL is the default freshness window for cached listings.
const DefaultListCacheTTL = 45 * time.Second

// ListCache memoizes a listing function per repo path with a TTL. Safe for
// concurrent use. nowFn defaults to time.Now.
type ListCache[T any] struct {
	mu      sync.Mutex
	ttl     time.Duration
	nowFn   func() time.Time
	entries map[string]cacheEntry[T]
}

type cacheEntry[T any] struct {
	val   T
	at    time.Time
	fresh bool
}

// NewListCache creates a cache with the given TTL (<=0 uses the default).
func NewListCache[T any](ttl time.Duration, nowFn func() time.Time) *ListCache[T] {
	if ttl <= 0 {
		ttl = DefaultListCacheTTL
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &ListCache[T]{ttl: ttl, nowFn: nowFn, entries: make(map[string]cacheEntry[T])}
}

// Get returns the cached value for key when fresh, else calls load, caches, and
// returns it. A load error is not cached.
func (c *ListCache[T]) Get(key string, load func() (T, error)) (T, error) {
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && e.fresh && c.nowFn().Sub(e.at) < c.ttl {
		c.mu.Unlock()
		return e.val, nil
	}
	c.mu.Unlock()

	val, err := load()
	if err != nil {
		var zero T
		return zero, err
	}
	c.mu.Lock()
	c.entries[key] = cacheEntry[T]{val: val, at: c.nowFn(), fresh: true}
	c.mu.Unlock()
	return val, nil
}

// Invalidate drops the cached entry for a key (call on Add/Remove).
func (c *ListCache[T]) Invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

// InvalidateAll drops every cached entry.
func (c *ListCache[T]) InvalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]cacheEntry[T])
}
