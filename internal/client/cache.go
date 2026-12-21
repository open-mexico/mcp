package client

import (
	"bytes"
	"container/list"
	"sync"
	"time"
)

const (
	// DefaultCacheMaxBytes is the default total memory budget for cached entries (32 MiB).
	DefaultCacheMaxBytes int64 = 32 << 20
	// maxCacheEntryBytes prevents a single oversized response from dominating the cache (2 MiB).
	maxCacheEntryBytes int64 = 2 << 20
)

type cacheEntry struct {
	key       string
	value     []byte
	expiresAt time.Time
}

// Cache is a thread-safe in-memory LRU cache with per-entry TTL and total byte budget.
// A Cache created with ttl <= 0, maxEntries <= 0, or maxBytes <= 0 acts as a disabled no-op.
type Cache struct {
	mu         sync.Mutex
	ttl        time.Duration
	maxEntries int
	maxBytes   int64
	totalBytes int64
	now        func() time.Time
	items      map[string]*list.Element
	order      *list.List // front = most recently used, back = least recently used
}

// NewCache creates a new LRU+TTL cache using DefaultCacheMaxBytes.
// Passing ttl <= 0 or maxEntries <= 0 disables caching.
func NewCache(ttl time.Duration, maxEntries int) *Cache {
	return NewCacheWithLimits(ttl, maxEntries, DefaultCacheMaxBytes)
}

// NewCacheWithLimits creates a new LRU+TTL cache bounded by both entry count and total bytes.
// Passing ttl <= 0, maxEntries <= 0, or maxBytes <= 0 disables caching.
func NewCacheWithLimits(ttl time.Duration, maxEntries int, maxBytes int64) *Cache {
	if ttl <= 0 || maxEntries <= 0 || maxBytes <= 0 {
		return &Cache{now: time.Now}
	}
	return &Cache{
		ttl:        ttl,
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		now:        time.Now,
		items:      make(map[string]*list.Element, maxEntries),
		order:      list.New(),
	}
}

func (c *Cache) enabled() bool {
	return c != nil && c.ttl > 0 && c.maxEntries > 0 && c.maxBytes > 0 && c.items != nil
}

// Get returns a defensive copy of the cached value if present and not expired.
func (c *Cache) Get(key string) ([]byte, bool) {
	if !c.enabled() {
		return nil, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	elem, ok := c.items[key]
	if !ok {
		return nil, false
	}

	entry := elem.Value.(*cacheEntry)
	if !c.now().Before(entry.expiresAt) {
		c.removeElement(elem)
		return nil, false
	}

	c.order.MoveToFront(elem)
	return bytes.Clone(entry.value), true
}

// Set stores a defensive copy of val under key, evicting expired and LRU entries to respect
// both maxEntries and maxBytes. Oversized single entries are skipped.
func (c *Cache) Set(key string, val []byte) {
	if !c.enabled() {
		return
	}

	entrySize := int64(len(val))
	entryCap := min(maxCacheEntryBytes, max(1, c.maxBytes/4))
	if entrySize > entryCap || entrySize > c.maxBytes {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	expiresAt := c.now().Add(c.ttl)
	cloned := bytes.Clone(val)

	if elem, ok := c.items[key]; ok {
		entry := elem.Value.(*cacheEntry)
		c.totalBytes -= int64(len(entry.value))
		entry.value = cloned
		entry.expiresAt = expiresAt
		c.totalBytes += entrySize
		c.order.MoveToFront(elem)
		c.evictToFitLocked()
		return
	}

	if len(c.items) >= c.maxEntries || c.totalBytes+entrySize > c.maxBytes {
		c.evictExpiredLocked()
	}
	for len(c.items) >= c.maxEntries || c.totalBytes+entrySize > c.maxBytes {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.removeElement(back)
	}

	elem := c.order.PushFront(&cacheEntry{
		key:       key,
		value:     cloned,
		expiresAt: expiresAt,
	})
	c.items[key] = elem
	c.totalBytes += entrySize
}

// Delete removes key from the cache if present.
func (c *Cache) Delete(key string) {
	if !c.enabled() {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, ok := c.items[key]; ok {
		c.removeElement(elem)
	}
}

// Len returns the current number of entries stored in the cache (including not-yet-purged expired ones).
func (c *Cache) Len() int {
	if !c.enabled() {
		return 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.items)
}

// Bytes returns the total number of value bytes currently held in the cache.
func (c *Cache) Bytes() int64 {
	if !c.enabled() {
		return 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	return c.totalBytes
}

func (c *Cache) evictToFitLocked() {
	for len(c.items) > c.maxEntries || c.totalBytes > c.maxBytes {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.removeElement(back)
	}
}

func (c *Cache) evictExpiredLocked() {
	now := c.now()
	for elem := c.order.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*cacheEntry)
		if !now.Before(entry.expiresAt) {
			c.removeElement(elem)
		}
		elem = prev
	}
}

func (c *Cache) removeElement(elem *list.Element) {
	c.order.Remove(elem)
	entry := elem.Value.(*cacheEntry)
	c.totalBytes -= int64(len(entry.value))
	delete(c.items, entry.key)
}
