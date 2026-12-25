package dupes

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"moraina/internal/fsutil"
	"moraina/internal/settings"
)

// maxCacheEntries bounds the cache in memory (about 150 bytes an entry);
// past it the least recently used half is dropped.
const maxCacheEntries = 500_000

// Limits of the cache file: the most recently used entries are kept, at
// most maxSavedEntries (121 bytes each: about 12 MB), and none unused for
// maxSavedAge.
const (
	maxSavedEntries = 100_000
	maxSavedAge     = 180 * 24 * time.Hour
)

// Cache keeps the hashes of files by file identity (or path where the
// file system has none), size, modification time and change time: a file
// that changed gets a new key, and an entry is only used for a file that
// matches it in all of them. A nil *Cache caches nothing.
//
// A cache made by OpenCache also keeps the entries of files with an
// identity in a file (Save), read the first time the cache is used, so
// that a search after a restart reads only what changed. Entries by path
// (network shares without file IDs, where times may be coarse) are kept
// for the session only.
type Cache struct {
	mu      sync.Mutex
	entries map[cacheKey]entry

	// path is the cache file, "" for a cache of the session only.
	path   string
	load   sync.Once
	saveMu sync.Mutex
	dirty  bool
	// now is the clock; tests replace it.
	now func() time.Time
}

type cacheKey struct {
	id      identity
	path    string // only without an identity
	size    int64
	mtimeNs int64
	ctimeNs int64
}

type entry struct {
	partial, full [sha256.Size]byte
	hasFull       bool
	// used is when the entry was last made or used, unix seconds.
	used int64
}

// NewCache returns an empty cache for the session.
func NewCache() *Cache { return &Cache{entries: map[cacheKey]entry{}, now: time.Now} }

// OpenCache returns a cache kept in the file at path between sessions. The
// file is read when the cache is first used; a file that is missing,
// damaged or of another version is ignored (the cache starts empty).
func OpenCache(path string) *Cache {
	c := NewCache()
	c.path = path
	return c
}

// Len returns how many files the cache holds.
func (c *Cache) Len() int {
	if c == nil {
		return 0
	}
	c.loadOnce()
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

func (c *Cache) key(st *state) cacheKey {
	k := cacheKey{id: st.id, size: st.f.Size, mtimeNs: st.mtimeNs, ctimeNs: st.ctimeNs}
	if !st.id.ok {
		k.path = st.f.Path
	}
	return k
}

func (c *Cache) get(k cacheKey) (entry, bool) {
	if c == nil {
		return entry{}, false
	}
	c.loadOnce()
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if ok {
		if now := c.now().Unix(); e.used != now {
			e.used = now
			c.entries[k] = e
			c.dirty = true
		}
	}
	return e, ok
}

func (c *Cache) put(k cacheKey, e entry) {
	if c == nil {
		return
	}
	c.loadOnce()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCacheEntries {
		c.evict(maxCacheEntries / 2)
	}
	e.used = c.now().Unix()
	c.entries[k] = e
	c.dirty = true
}

// evict drops all but the keep most recently used entries. Caller holds
// c.mu.
func (c *Cache) evict(keep int) {
	if len(c.entries) <= keep {
		return
	}
	used := make([]int64, 0, len(c.entries))
	for _, e := range c.entries {
		used = append(used, e.used)
	}
	slices.Sort(used)
	cut := used[len(used)-keep] // keep entries used at cut or later
	for k, e := range c.entries {
		if e.used < cut {
			delete(c.entries, k)
		}
	}
	// Entries used in the same second as cut may still be too many.
	for k := range c.entries {
		if len(c.entries) <= keep {
			break
		}
		delete(c.entries, k)
	}
}

// loadOnce reads the cache file the first time the cache is used.
func (c *Cache) loadOnce() {
	if c.path == "" {
		return
	}
	c.load.Do(func() {
		saved := readCacheFile(c.path, c.now())
		c.mu.Lock()
		defer c.mu.Unlock()
		for k, e := range saved {
			if have, ok := c.entries[k]; !ok || have.used < e.used {
				c.entries[k] = e
			}
		}
	})
}

// Save writes the entries of files with an identity to the cache file,
// merged with what another Moraina saved there meanwhile: the most
// recently used maxSavedEntries, none unused for maxSavedAge. It does
// nothing for a cache of the session only, or if nothing changed since
// the last Save. The file is replaced atomically.
func (c *Cache) Save() error {
	if c == nil || c.path == "" {
		return nil
	}
	c.loadOnce()
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	if !c.dirty {
		c.mu.Unlock()
		return nil
	}
	now := c.now()
	oldest := now.Add(-maxSavedAge).Unix()
	recs := make([]record, 0, min(len(c.entries), maxSavedEntries))
	for k, e := range c.entries {
		if k.id.ok && e.used >= oldest {
			recs = append(recs, record{k, e})
		}
	}
	c.dirty = false
	c.mu.Unlock()

	release := fsutil.Lock(c.path)
	defer release()
	have := map[cacheKey]bool{}
	for i := range recs {
		have[recs[i].k] = true
	}
	for k, e := range readCacheFile(c.path, now) {
		if !have[k] {
			recs = append(recs, record{k, e})
		}
	}
	// The most recently used first; ties in a fixed order.
	slices.SortFunc(recs, func(a, b record) int {
		if x := cmp.Compare(b.e.used, a.e.used); x != 0 {
			return x
		}
		return cmp.Compare(a.k.id.ino[0], b.k.id.ino[0])
	})
	if len(recs) > maxSavedEntries {
		recs = recs[:maxSavedEntries]
	}
	err := settings.WriteAtomicFunc(c.path, func(w io.Writer) error {
		return writeCache(w, recs)
	})
	if err != nil {
		c.mu.Lock()
		c.dirty = true
		c.mu.Unlock()
	}
	return err
}

type record struct {
	k cacheKey
	e entry
}

// The cache file:
//
//	magic    4 bytes "MDH1"
//	count    uint32, little endian
//	records  count × recordLen bytes: volume, file ID (two halves), size,
//	         mtime and ctime (ns), last used (unix s), all 8 bytes little
//	         endian; a flags byte (1: the full hash is known); the partial
//	         and the full hash (zero if unknown)
//	sum      SHA-256 of everything before it
const (
	cacheMagic = "MDH1"
	recordLen  = 7*8 + 1 + 2*sha256.Size
)

var errCacheFile = errors.New("not a duplicates cache file")

func writeCache(w io.Writer, recs []record) error {
	h := sha256.New()
	mw := io.MultiWriter(w, h)
	head := make([]byte, 8)
	copy(head, cacheMagic)
	binary.LittleEndian.PutUint32(head[4:], uint32(len(recs)))
	if _, err := mw.Write(head); err != nil {
		return err
	}
	var b [recordLen]byte
	for i := range recs {
		r := &recs[i]
		le := binary.LittleEndian
		le.PutUint64(b[0:], r.k.id.vol)
		le.PutUint64(b[8:], r.k.id.ino[0])
		le.PutUint64(b[16:], r.k.id.ino[1])
		le.PutUint64(b[24:], uint64(r.k.size))
		le.PutUint64(b[32:], uint64(r.k.mtimeNs))
		le.PutUint64(b[40:], uint64(r.k.ctimeNs))
		le.PutUint64(b[48:], uint64(r.e.used))
		b[56] = 0
		if r.e.hasFull {
			b[56] = 1
		}
		copy(b[57:], r.e.partial[:])
		full := r.e.full
		if !r.e.hasFull {
			full = [sha256.Size]byte{}
		}
		copy(b[57+sha256.Size:], full[:])
		if _, err := mw.Write(b[:]); err != nil {
			return err
		}
	}
	_, err := w.Write(h.Sum(nil))
	return err
}

// readCacheFile returns the entries of the cache file at path that are not
// older than maxSavedAge at now; nil if it cannot be read or is damaged.
func readCacheFile(path string, now time.Time) map[cacheKey]entry {
	f, err := os.Open(path) //nolint:gosec // our own file in the config folder
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 8+maxSavedEntries*recordLen+sha256.Size+1))
	if err != nil {
		return nil
	}
	out, err := parseCache(data, now.Add(-maxSavedAge).Unix())
	if err != nil {
		return nil
	}
	return out
}

func parseCache(data []byte, oldest int64) (map[cacheKey]entry, error) {
	if len(data) < 8+sha256.Size || string(data[:4]) != cacheMagic {
		return nil, errCacheFile
	}
	body, sum := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	if got := sha256.Sum256(body); !bytes.Equal(got[:], sum) {
		return nil, errCacheFile
	}
	n := int(binary.LittleEndian.Uint32(data[4:]))
	if n > maxSavedEntries || len(body) != 8+n*recordLen {
		return nil, errCacheFile
	}
	out := make(map[cacheKey]entry, n)
	le := binary.LittleEndian
	for i := range n {
		b := body[8+i*recordLen : 8+(i+1)*recordLen]
		k := cacheKey{
			id:      identity{vol: le.Uint64(b[0:]), ino: [2]uint64{le.Uint64(b[8:]), le.Uint64(b[16:])}, ok: true},
			size:    int64(le.Uint64(b[24:])),
			mtimeNs: int64(le.Uint64(b[32:])),
			ctimeNs: int64(le.Uint64(b[40:])),
		}
		e := entry{used: int64(le.Uint64(b[48:])), hasFull: b[56]&1 != 0}
		if e.used < oldest || k.size < 0 {
			continue
		}
		copy(e.partial[:], b[57:])
		if e.hasFull {
			copy(e.full[:], b[57+sha256.Size:])
		}
		out[k] = e
	}
	return out, nil
}
