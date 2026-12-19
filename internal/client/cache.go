package client

import (
	"bytes"
	"container/list"
	"sync"
	"time"
)

type cacheEntry struct {
	key       string
	value     []byte
	expiresAt time.Time
}

// Cache is a thread-safe in-memory LRU cache with per-entry TTL.
// A Cache created with ttl <= 0 or maxEntries <= 0 acts as a disabled no-op.
type Cache struct {
	mu         sync.Mutex
	ttl        time.Duration
	maxEntries int
	now        func() time.Time
	items      map[string]*list.Element
	order      *list.List // front = most recently used, back = least recently used
}

// NewCache creates a new LRU+TTL cache. Passing ttl <= 0 or maxEntries <= 0 disables caching.
func NewCache(ttl time.Duration, maxEntries int) *Cache {
	if ttl <= 0 || maxEntries <= 0 {
		return &Cache{now: time.Now}
	}
	return &Cache{
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        time.Now,
		items:      make(map[string]*list.Element, maxEntries),
		order:      list.New(),
	}
}

func (c *Cache) enabled() bool {
	return c != nil && c.ttl > 0 && c.maxEntries > 0 && c.items != nil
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

// Set stores a defensive copy of val under key, evicting the least recently used entry if needed.
func (c *Cache) Set(key string, val []byte) {
	if !c.enabled() {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	expiresAt := c.now().Add(c.ttl)
	cloned := bytes.Clone(val)

	if elem, ok := c.items[key]; ok {
		entry := elem.Value.(*cacheEntry)
		entry.value = cloned
		entry.expiresAt = expiresAt
		c.order.MoveToFront(elem)
		return
	}

	c.evictExpiredLocked()
	for len(c.items) >= c.maxEntries {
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
	delete(c.items, entry.key)
}
