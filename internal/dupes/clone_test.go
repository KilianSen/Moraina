package dupes

import (
	"encoding/binary"
	"testing"

	"diskvis/internal/scan"
)

func TestCloneSets(t *testing.T) {
	sets, may := cloneSets([]cloneInfo{
		{key: 7, shares: true}, {}, {key: 7, shares: true}, {key: 9, shares: true}, {key: 3}, {key: 3},
	})
	wantSets := []int{1, 0, 1, 0, 2, 2}
	wantMay := []bool{false, false, false, true, false, false}
	for i := range sets {
		if sets[i] != wantSets[i] || may[i] != wantMay[i] {
			t.Errorf("file %d: set %d may %v, want %d %v", i, sets[i], may[i], wantSets[i], wantMay[i])
		}
	}
}

func TestReclaimable(t *testing.T) {
	for _, c := range []struct {
		name  string
		sets  []int
		may   []bool
		space []int64
		want  int64
	}{
		{"independent copies", []int{0, 0, 0}, []bool{false, false, false}, []int64{10, 10, 10}, 20},
		{"two clones", []int{1, 1}, []bool{false, false}, []int64{10, 10}, 0},
		{"clones and a copy", []int{1, 1, 0}, []bool{false, false, false}, []int64{10, 10, 10}, 10},
		{"may share", []int{0, 0}, []bool{false, true}, []int64{10, 10}, 0},
		{"two sets", []int{1, 2, 1, 2}, []bool{false, false, false, false}, []int64{10, 10, 10, 10}, 10},
		{"alloc mode keeps the largest", []int{0, 0}, []bool{false, false}, []int64{4, 10}, 4},
	} {
		if got := Reclaimable(c.sets, c.may, c.space); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// TestConfirmClones: a group's clones are numbered and kept out of the
// wasted space.
func TestConfirmClones(t *testing.T) {
	f := &finder{}
	g := &sizeGroup{size: 100, links: map[*state][]*state{}}
	files := []*state{
		{f: scan.DupFile{ID: 1}, clone: cloneInfo{key: 5, shares: true}},
		{f: scan.DupFile{ID: 2}, clone: cloneInfo{key: 5, shares: true}},
		{f: scan.DupFile{ID: 3}},
	}
	f.confirm(g, files)
	grp := f.groups[0]
	if grp.Files[0].Clone != 1 || grp.Files[1].Clone != 1 || grp.Files[2].Clone != 0 {
		t.Errorf("clone sets: %+v", grp.Files)
	}
	if f.wasted != 100 || wastedOf(grp) != 100 {
		t.Errorf("wasted %d, want one copy's 100", f.wasted)
	}
}

// TestParseCloneReply reads getattrlist replies as APFS gives them.
func TestParseCloneReply(t *testing.T) {
	reply := func(returned uint32, cloneID, flags uint64) []byte {
		b := make([]byte, attrReplySize)
		le := binary.LittleEndian
		le.PutUint32(b[0:], attrReplySize)
		le.PutUint32(b[attrReturnedForkattrs:], returned)
		le.PutUint64(b[attrReplyCloneID:], cloneID)
		le.PutUint64(b[attrReplyExtFlags:], flags)
		return b
	}
	both := uint32(attrCmnExtCloneID | attrCmnExtExtFlags)
	a := parseCloneReply(reply(both, 42, efMayShareBlocks|efSharesAllBlocks))
	b := parseCloneReply(reply(both, 42, efMayShareBlocks))
	if a.key == 0 || a.key != b.key || !a.shares {
		t.Errorf("clones: %+v %+v", a, b)
	}
	if c := parseCloneReply(reply(both, 43, 0)); c != (cloneInfo{}) {
		t.Errorf("file sharing nothing: %+v", c)
	}
	if c := parseCloneReply(reply(attrCmnExtCloneID, 42, efMayShareBlocks)); c != (cloneInfo{}) {
		t.Errorf("flags not returned: %+v", c)
	}
	if c := parseCloneReply(reply(both, 42, efMayShareBlocks)[:20]); c != (cloneInfo{}) {
		t.Errorf("short reply: %+v", c)
	}
}
