package cache

import (
	"context"
	"sync"
	"time"
)

// Config controls the lifetime of mount-local file data and directory listings.
type Config struct {
	DiskPath    string
	DataTTL     time.Duration
	MetadataTTL time.Duration
}

type cacheEntry[V any] struct {
	value V
	until time.Time
	used  uint64
}

type cacheLoad[V any] struct {
	done  chan struct{}
	value V
	err   error
	retry bool
}

type Cache[K comparable, V any] struct {
	mu         sync.Mutex
	ttl        time.Duration
	limit      int
	generation uint64
	access     uint64
	entries    map[K]cacheEntry[V]
	loads      map[K]*cacheLoad[V]
}

func New[K comparable, V any](ttl time.Duration, limit int) *Cache[K, V] {
	return &Cache[K, V]{ttl: ttl, limit: limit}
}

func (c *Cache[K, V]) Enabled() bool {
	return c != nil && c.ttl > 0
}

func (c *Cache[K, V]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	clear(c.entries)
	clear(c.loads)
}

// Delete invalidates a key and prevents in-flight loads from restoring it.
func (c *Cache[K, V]) Delete(key K) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	delete(c.entries, key)
	delete(c.loads, key)
}

// Update modifies a live cached value without extending its lifetime.
// In-flight loads cannot replace the updated value.
func (c *Cache[K, V]) Update(key K, update func(V)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	delete(c.loads, key)
	if entry, found := c.entries[key]; found && time.Now().Before(entry.until) {
		update(entry.value)
	}
}

func (c *Cache[K, V]) Load(key K, fetch func() (V, error)) (V, error) {
	return c.load(nil, key, fetch)
}

// LoadCoalesced shares a concurrent fetch for the same key. Each waiter
// can stop waiting independently of the caller performing the fetch.
func (c *Cache[K, V]) LoadCoalesced(ctx context.Context, key K, fetch func() (V, error)) (V, error) {
	return c.load(ctx, key, fetch)
}

func (c *Cache[K, V]) load(ctx context.Context, key K, fetch func() (V, error)) (V, error) {
	if c == nil || (ctx == nil && !c.Enabled()) {
		return fetch()
	}
retry:
	if ctx != nil && ctx.Err() != nil {
		var zero V
		return zero, ctx.Err()
	}
	c.mu.Lock()
	entry, found := c.entries[key]
	if found && time.Now().Before(entry.until) {
		c.access++
		entry.used = c.access
		c.entries[key] = entry
		c.mu.Unlock()
		return entry.value, nil
	}
	generation := c.generation
	var pending *cacheLoad[V]
	if ctx != nil {
		if current := c.loads[key]; current != nil {
			c.mu.Unlock()
			select {
			case <-current.done:
				if current.retry {
					goto retry
				}
				return current.value, current.err
			case <-ctx.Done():
				var zero V
				return zero, ctx.Err()
			}
		}
		if c.loads == nil {
			c.loads = make(map[K]*cacheLoad[V])
		}
		pending = &cacheLoad[V]{done: make(chan struct{})}
		c.loads[key] = pending
	}
	c.mu.Unlock()

	value, err := fetch()
	c.mu.Lock()
	defer c.mu.Unlock()
	valid := generation == c.generation
	if pending != nil {
		valid = c.loads[key] == pending
		if valid {
			delete(c.loads, key)
		}
		pending.value, pending.err = value, err
		pending.retry = !valid || (err != nil && ctx.Err() != nil)
		close(pending.done)
	}
	if err == nil && valid && c.Enabled() && c.limit > 0 {
		if c.entries == nil {
			c.entries = make(map[K]cacheEntry[V])
		}
		now := time.Now()
		if _, exists := c.entries[key]; !exists && len(c.entries) >= c.limit {
			var evict K
			oldest := c.access + 1
			for candidate, entry := range c.entries {
				if !now.Before(entry.until) {
					evict = candidate
					break
				}
				if entry.used < oldest {
					evict, oldest = candidate, entry.used
				}
			}
			delete(c.entries, evict)
		}
		c.access++
		c.entries[key] = cacheEntry[V]{value: value, until: now.Add(c.ttl), used: c.access}
	}
	return value, err
}
