package client

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestCacheHitMissAndExpiration(t *testing.T) {
	c := NewCache(5*time.Minute, 10)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	if _, ok := c.Get("missing"); ok {
		t.Fatal("expected cache miss for absent key")
	}

	c.Set("k1", []byte("valor-1"))
	if c.Len() != 1 {
		t.Fatalf("expected len 1, got %d", c.Len())
	}

	got, ok := c.Get("k1")
	if !ok || string(got) != "valor-1" {
		t.Fatalf("expected hit with valor-1, got ok=%v val=%q", ok, got)
	}

	// Advance just before expiration.
	now = now.Add(4*time.Minute + 59*time.Second)
	if _, ok := c.Get("k1"); !ok {
		t.Fatal("expected key to remain valid before TTL")
	}

	// Advance to exact expiration boundary.
	now = now.Add(1 * time.Second)
	if _, ok := c.Get("k1"); ok {
		t.Fatal("expected key to expire at TTL boundary")
	}
	if c.Len() != 0 {
		t.Fatalf("expected expired key to be evicted on Get, got len=%d", c.Len())
	}
}

func TestCacheLRUEvictionAndUpdate(t *testing.T) {
	c := NewCache(5*time.Minute, 2)

	c.Set("a", []byte("1"))
	c.Set("b", []byte("2"))

	// Access "a" so "b" becomes least recently used.
	if _, ok := c.Get("a"); !ok {
		t.Fatal("expected hit for a")
	}

	// Adding "c" should evict "b".
	c.Set("c", []byte("3"))

	if _, ok := c.Get("b"); ok {
		t.Fatal("expected b to be evicted as LRU")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("expected a to remain in cache")
	}
	if _, ok := c.Get("c"); !ok {
		t.Fatal("expected c to remain in cache")
	}

	// Overwrite "a" updates value and refreshes recency; inserting "d" should evict "c".
	c.Set("a", []byte("1-actualizado"))
	c.Set("d", []byte("4"))

	if got, ok := c.Get("a"); !ok || string(got) != "1-actualizado" {
		t.Fatalf("expected updated a, got ok=%v val=%q", ok, got)
	}
	if _, ok := c.Get("c"); ok {
		t.Fatal("expected c to be evicted after updating a")
	}
}

func TestCacheDefensiveCopies(t *testing.T) {
	c := NewCache(5*time.Minute, 5)
	src := []byte("original")
	c.Set("k", src)
	src[0] = 'X'

	got, ok := c.Get("k")
	if !ok {
		t.Fatal("expected hit")
	}
	if string(got) != "original" {
		t.Fatalf("mutating input affected cache: %q", got)
	}

	got[0] = 'Y'
	gotAgain, ok := c.Get("k")
	if !ok || string(gotAgain) != "original" {
		t.Fatalf("mutating returned slice affected cache: %q", gotAgain)
	}
}

func TestCacheDisabled(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ttl        time.Duration
		maxEntries int
	}{
		{name: "zero ttl", ttl: 0, maxEntries: 10},
		{name: "zero maxEntries", ttl: time.Minute, maxEntries: 0},
		{name: "negative ttl", ttl: -time.Second, maxEntries: 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewCache(tc.ttl, tc.maxEntries)
			c.Set("k", []byte("v"))
			if _, ok := c.Get("k"); ok {
				t.Fatal("expected disabled cache to always miss")
			}
			if c.Len() != 0 {
				t.Fatalf("expected len 0, got %d", c.Len())
			}
			c.Delete("k") // must not panic
		})
	}
}

func TestCacheConcurrency(t *testing.T) {
	c := NewCache(time.Minute, 50)
	var wg sync.WaitGroup

	for i := range 20 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range 100 {
				key := fmt.Sprintf("k-%d-%d", id%5, j%15)
				c.Set(key, []byte("payload"))
				c.Get(key)
				if j%17 == 0 {
					c.Delete(key)
				}
			}
		}(i)
	}

	wg.Wait()
	if c.Len() > 50 {
		t.Fatalf("cache exceeded maxEntries: %d", c.Len())
	}
}
