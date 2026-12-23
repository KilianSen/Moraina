package scan

// MapFile is a file to place on the disk map (internal/diskmap).
type MapFile struct {
	ID    uint32
	Name  string // the base name; Tree.Path gives the whole path
	Alloc int64
}

// MapFiles returns the files below id that take space on the volume, in
// no particular order: hidden ones too (their space is as real), but not
// links (not followed), cloud placeholders (no local data) or files with
// nothing allocated. nil if id is unknown. Paths are not built here: on a
// volume of millions of files they would take gigabytes at once.
func (t *Tree) MapFiles(id uint32) []MapFile {
	r := t.rlock()
	n := t.lookup(id)
	if n == nil {
		r.unlock()
		return nil
	}
	var files []*Node
	if !n.IsDir() {
		if !n.has(flagLink) {
			files = append(files, n)
		}
	} else {
		walkFiles(r, n, false, func(f *Node) { files = append(files, f) })
	}
	r.unlock()
	out := make([]MapFile, 0, len(files))
	for _, f := range files {
		if f.has(flagCloud|flagRemoved) || f.Alloc() <= 0 {
			continue
		}
		out = append(out, MapFile{ID: f.ID, Name: f.Name, Alloc: f.Alloc()})
	}
	return out
}

// FileIDs returns the IDs of the files below id (or id itself for a
// file), links left out: the nodes whose data the disk map highlights.
// nil if id is unknown.
func (t *Tree) FileIDs(id uint32) []uint32 {
	r := t.rlock()
	defer r.unlock()
	n := t.lookup(id)
	if n == nil {
		return nil
	}
	if !n.IsDir() {
		return []uint32{n.ID}
	}
	var out []uint32
	walkFiles(r, n, false, func(f *Node) { out = append(out, f.ID) })
	return out
}
