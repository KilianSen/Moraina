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

// The elevated rules with made-up folders: cleanable contents, other
// profiles under a profiles folder and elsewhere.
func TestElevatedRulesCheck(t *testing.T) {
	root := t.TempDir()
	sys := filepath.Join(root, "sys")
	users := filepath.Join(root, "users")
	r := elevatedRules{
		system:         []string{sys},
		cleanable:      []string{filepath.Join(sys, "Temp")},
		profileParents: []string{users},
		own:            []string{filepath.Join(users, "me")},
		others:         []string{filepath.Join(root, "elsewhere", "bob"), filepath.Join(users, "me")},
	}
	cases := []struct {
		path string
		want error
	}{
		{filepath.Join(sys, "x"), ErrInsideSystem},
		{sys, ErrInsideSystem},
		{filepath.Join(sys, "Temp"), ErrInsideSystem},
		{filepath.Join(sys, "Temp") + string(filepath.Separator), ErrInsideSystem},
		{filepath.Join(sys, "Temp", "a", "b"), nil},
		{filepath.Join(sys, "Tempo", "a"), ErrInsideSystem},
		{filepath.Join(users, "me", "Downloads", "x"), nil},
		{filepath.Join(users, "me"), nil},
		{filepath.Join(users, "meme", "x"), ErrOtherUser},
		{filepath.Join(users, "bob"), ErrOtherUser},
		{filepath.Join(users, "Public", "x"), ErrOtherUser},
		{filepath.Join(root, "elsewhere", "bob", "x"), ErrOtherUser},
		{filepath.Join(root, "elsewhere", "bobby"), nil},
		{users, nil}, // the folder of profiles itself: CheckSystem's
		{filepath.Join(root, "data", "x"), nil},
	}
	for _, c := range cases {
		err := r.check(c.path)
		if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("check(%q) = %v, want %v", c.path, err, c.want)
		}
	}
	if err := (elevatedRules{}).check(filepath.Join(sys, "x")); err != nil {
		t.Errorf("zero rules refused: %v", err)
	}
}
