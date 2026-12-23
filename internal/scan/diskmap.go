package scan

// MapFile is a file to place on the disk map (internal/diskmap).
type MapFile struct {
	ID    uint32
	Name  string // the base name; Tree.Path gives the whole path
	Alloc int64
	// NoData: the file has data but no space of its own (inline in its
	// metadata, or all holes), and is not a further hard link of a file
	// counted elsewhere. See flagNoData.
	NoData bool
}

// MapFiles returns the files below id that take space on the volume, in
// no particular order: hidden ones too (their space is as real), but not
// links (not followed), cloud placeholders (no local data) or empty files.
// Files with data but nothing allocated are included: they are mostly
// further hard links of a file whose space the scan counted at its first
// link, and the disk map shows their data as theirs too (it maps it once).
// nil if id is unknown. Paths are not built here: on a volume of millions
// of files they would take gigabytes at once.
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
		if f.has(flagCloud|flagRemoved) || (f.Alloc() <= 0 && f.Size() <= 0) {
			continue
		}
		out = append(out, MapFile{ID: f.ID, Name: f.Name, Alloc: f.Alloc(), NoData: f.Alloc() <= 0 && f.has(flagNoData)})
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

// Parent returns the folder that holds the node id and id's base name,
// for the disk map to find files on the volume folder by folder. ok is
// false for the root and for unknown IDs. Names and parents never change
// once a node is in the tree.
func (t *Tree) Parent(id uint32) (parent uint32, name string, ok bool) {
	n := t.Get(id)
	if n == nil || n.Parent == nil {
		return 0, "", false
	}
	return n.Parent.ID, n.Name, true
}
