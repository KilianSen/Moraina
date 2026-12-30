package scan

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A dataless placeholder can only be made by a file provider, so this
// checks the flag test and that ordinary files and folders are not taken
// for placeholders.
func TestDataless(t *testing.T) {
	if !dataless(&unix.Stat_t{Flags: sfDataless | 0x20}) { // with UF_COMPRESSED, as OneDrive sets it
		t.Error("SF_DATALESS not seen")
	}
	if dataless(&unix.Stat_t{Flags: 0x20}) {
		t.Error("UF_COMPRESSED taken for dataless")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cloudDir(dir) {
		t.Error("a local folder taken for a cloud folder")
	}
	es, err := listDir(dir, nil)
	if err != nil || len(es) != 1 || es[0].cloud {
		t.Fatalf("listDir = %+v, %v; want one local file", es, err)
	}
	fi, err := os.Lstat(file)
	if err != nil || stdCloud(fi) {
		t.Fatalf("stdCloud = true, %v; want a local file", err)
	}
}
