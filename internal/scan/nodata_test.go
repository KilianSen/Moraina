package scan

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMapFilesNoData: a file with data but nothing allocated of its own
// (all holes here) is marked NoData for the disk map, which then does not
// ask about it; a further hard link of a file counted elsewhere, which
// also has nothing allocated, is not.
func TestMapFilesNoData(t *testing.T) {
	dir := t.TempDir()
	holes := filepath.Join(dir, "holes")
	if err := makeHoles(holes, 1<<20); err != nil {
		t.Skip("no sparse file:", err)
	}
	data := filepath.Join(dir, "data")
	if err := os.WriteFile(data, make([]byte, 64<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(data, filepath.Join(dir, "link")); err != nil {
		t.Skip("no hard links:", err)
	}
	s, err := Start(dir, 1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	got := map[string]MapFile{}
	for _, f := range s.Tree.MapFiles(s.Tree.Root.ID) {
		got[f.Name] = f
	}
	if f, ok := got["holes"]; !ok || f.Alloc != 0 {
		t.Skipf("the filesystem allocated the holes: %+v", f)
	}
	if !got["holes"].NoData {
		t.Error("holes: not NoData")
	}
	var linked MapFile
	for _, name := range []string{"data", "link"} {
		if got[name].NoData {
			t.Errorf("%s: NoData", name)
		}
		if got[name].Alloc == 0 {
			linked = got[name]
		}
	}
	if linked.Name == "" {
		t.Errorf("neither link has nothing allocated: %+v %+v", got["data"], got["link"])
	}
}
