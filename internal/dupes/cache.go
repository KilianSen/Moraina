package dupes

import (
	"crypto/sha256"
	"sync"
)

// maxCacheEntries bounds the cache (about 150 bytes an entry); past it the
// cache starts over.
const maxCacheEntries = 500_000

// Cache keeps the hashes of files for the session, by file identity (or
// path where the file system has none), size and modification time: a file
// that changed gets a new key. A nil *Cache caches nothing.
type Cache struct {
	mu      sync.Mutex
	entries map[cacheKey]entry
}

type cacheKey struct {
	id      identity
	path    string // only without an identity
	size    int64
	mtimeNs int64
}

type entry struct {
	partial, full [sha256.Size]byte
	hasFull       bool
}

// NewCache returns an empty cache.
func NewCache() *Cache { return &Cache{entries: map[cacheKey]entry{}} }

// Len returns how many files the cache holds.
func (c *Cache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

func (c *Cache) key(st *state) cacheKey {
	k := cacheKey{id: st.id, size: st.f.Size, mtimeNs: st.mtimeNs}
	if !st.id.ok {
		k.path = st.f.Path
	}
	return k
}

func (c *Cache) get(k cacheKey) (entry, bool) {
	if c == nil {
		return entry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	return e, ok
}

func (c *Cache) put(k cacheKey, e entry) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCacheEntries {
		clear(c.entries)
	}
	c.entries[k] = e
}
