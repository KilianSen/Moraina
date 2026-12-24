package ntfs

import (
	"slices"
	"strings"
)

// Dirs indexes the entries of every folder of a table, to find a file by
// its path one folder at a time: the disk map matches the files of a scan
// to their records this way, folder by folder, without building paths.
//
// An entry takes 8 bytes (the index of its name in the table and its
// record) and every record 4 more for where its folder's entries start.
// A folder's entries are sorted by name the first time one is looked up
// in it, so a lookup costs a binary search and folders never looked in
// cost nothing. Dirs is not safe for concurrent use.
type Dirs struct {
	t      *Table
	start  []uint32 // entries of folder r: ents[start[r]:start[r+1]]
	ents   []dirEnt
	sorted []uint64 // a bit per folder whose entries are sorted
}

type dirEnt struct {
	name int32 // index in Table.names
	rec  uint32
}

// Dirs builds the folder index of the table: the names Names reports,
// each under its parent folder. The root, which is its own parent, is in
// no folder.
func (t *Table) Dirs() *Dirs {
	n := len(t.Files)
	count := make([]uint32, n+1)
	each := func(fn func(parent uint32, e dirEnt)) {
		for rec := range t.Files {
			if !t.Files[rec].InUse() {
				continue
			}
			t.eachName(uint32(rec), func(i int32) {
				if p := t.names[i].parent; p != uint32(rec) {
					fn(p, dirEnt{i, uint32(rec)})
				}
			})
		}
	}
	each(func(p uint32, _ dirEnt) { count[p+1]++ })
	for i := 1; i <= n; i++ {
		count[i] += count[i-1]
	}
	d := &Dirs{t: t, start: count, ents: make([]dirEnt, count[n]), sorted: make([]uint64, (n+63)/64)}
	next := slices.Clone(count[:n])
	each(func(p uint32, e dirEnt) {
		d.ents[next[p]] = e
		next[p]++
	})
	return d
}

func (d *Dirs) of(dir uint32) []dirEnt {
	if int(dir)+1 >= len(d.start) {
		return nil
	}
	return d.ents[d.start[dir]:d.start[dir+1]]
}

func (d *Dirs) name(e dirEnt) string { return d.t.names[e.name].name }

// Each calls fn for each entry of folder dir, in no particular order.
func (d *Dirs) Each(dir uint32, fn func(name string, rec uint32)) {
	for _, e := range d.of(dir) {
		fn(d.name(e), e.rec)
	}
}

// Lookup returns the record of the entry of folder dir named exactly
// name. Names are compared as stored, as a folder listing returns them:
// in a case-sensitive folder "a" and "A" are two files. ok is false if
// there is no such entry, or more than one (a damaged index).
func (d *Dirs) Lookup(dir uint32, name string) (rec uint32, ok bool) {
	if int(dir) >= len(d.t.Files) {
		return 0, false
	}
	ents := d.of(dir)
	if word, bit := dir/64, uint64(1)<<(dir%64); d.sorted[word]&bit == 0 {
		slices.SortFunc(ents, func(a, b dirEnt) int { return strings.Compare(d.name(a), d.name(b)) })
		d.sorted[word] |= bit
	}
	i, found := slices.BinarySearchFunc(ents, name, func(e dirEnt, name string) int { return strings.Compare(d.name(e), name) })
	if !found || (i+1 < len(ents) && d.name(ents[i+1]) == name) {
		return 0, false
	}
	return ents[i].rec, true
}

// LookupFold is Lookup ignoring case, as Windows matches a path typed by
// the user. ok is false if no entry or several match.
func (d *Dirs) LookupFold(dir uint32, name string) (rec uint32, ok bool) {
	n := 0
	for _, e := range d.of(dir) {
		if strings.EqualFold(d.name(e), name) {
			rec = e.rec
			n++
		}
	}
	return rec, n == 1
}
