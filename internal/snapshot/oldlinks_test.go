package snapshot

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"moraina/internal/scan"
)

// The reader tells the format version, so that a scan saved before 1.2
// (whose further hard links read as files allocating nothing) can say its
// hard links may be counted twice; a current file flags them, and its
// tree hides none.
func TestOldFormatMayHideLinks(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "v1.1.moraina"))
	if err != nil {
		t.Fatal(err)
	}
	tr, meta, err := Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Minor != 1 || !tr.MayHideLinks() {
		t.Errorf("1.1 file: minor %d, may hide links %v; want 1 and true (b.bin allocates nothing)", meta.Minor, tr.MayHideLinks())
	}

	root := filepath.Join(t.TempDir(), "r")
	cur := buildTree(t, root, linkedRecords)
	sc := scan.Loaded(cur, 1, scan.Progress{RootPath: root, Done: true}, nil, nil)
	var buf bytes.Buffer
	if err := Write(context.Background(), &buf, cur, MetaFor(sc, "test")); err != nil {
		t.Fatal(err)
	}
	back, meta, err := Load(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Minor != minor || back.MayHideLinks() {
		t.Errorf("current file: minor %d, may hide links %v", meta.Minor, back.MayHideLinks())
	}
}
