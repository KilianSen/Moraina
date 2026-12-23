package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// CheckSystem only compares paths: nothing here touches the disk.
func TestCheckSystem(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	root := filepath.VolumeName(home) + string(filepath.Separator)
	for _, p := range []string{root, home, filepath.Join(home, "Documents"), filepath.Join(home, "Downloads")} {
		if err := CheckSystem(p); !errors.Is(err, ErrSystemFolder) {
			t.Errorf("CheckSystem(%q) = %v, want ErrSystemFolder", p, err)
		}
	}
	// A folder holding the home folder.
	if err := CheckSystem(filepath.Dir(home)); !errors.Is(err, ErrSystemFolder) {
		t.Errorf("CheckSystem(parent of home) = %v", err)
	}
	// What is inside is fine.
	for _, p := range []string{filepath.Join(home, "Downloads", "big.iso"), filepath.Join(home, "proj", "node_modules"), t.TempDir()} {
		if err := CheckSystem(p); err != nil {
			t.Errorf("CheckSystem(%q) = %v, want nil", p, err)
		}
	}
}

// CanTrash refuses a system folder before anything is moved.
func TestCanTrashSystem(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	if err := CanTrash(home, Expect{Kind: KindDir}); !errors.Is(err, ErrSystemFolder) {
		t.Errorf("CanTrash(home) = %v, want ErrSystemFolder", err)
	}
}
