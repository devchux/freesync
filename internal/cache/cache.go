package cache

import (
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

type Cache[K comparable, V any] struct {
	mu         sync.Mutex
	ttl        time.Duration
	limit      int
	generation uint64
	access     uint64
	entries    map[K]cacheEntry[V]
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
}

func (c *Cache[K, V]) Load(key K, fetch func() (V, error)) (V, error) {
	if !c.Enabled() {
		return fetch()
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
	c.mu.Unlock()

	value, err := fetch()
	if err != nil {
		return value, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation == c.generation && c.limit > 0 {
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
	return value, nil
}
