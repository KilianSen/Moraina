// Package owner tells who owns files: the account on Windows, the user
// elsewhere. A lookup reads the file's metadata (one call per file) and
// names are cached per account, so it suits a few dozen files at a time,
// the rows on screen, not a whole scan.
package owner

import "sync"

// cache maps an account (a SID or a uid) to its name.
type cache struct {
	mu    sync.Mutex
	names map[string]string
}

var names cache

// name returns the cached name of key, looking it up with lookup the
// first time. A failed lookup is cached too (as ""), so an unknown
// account costs one lookup.
func (c *cache) name(key string, lookup func() string) string {
	c.mu.Lock()
	n, ok := c.names[key]
	c.mu.Unlock()
	if ok {
		return n
	}
	n = lookup()
	c.mu.Lock()
	if c.names == nil {
		c.names = map[string]string{}
	}
	c.names[key] = n
	c.mu.Unlock()
	return n
}

// Of returns the owner of the file or folder at path, not following a link
// at the end of it: "DOMAIN\account" on Windows, the user name elsewhere,
// or the raw SID or uid when the account has no name here.
func Of(path string) (string, error) { return of(path) }
