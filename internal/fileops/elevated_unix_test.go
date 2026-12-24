//go:build linux || darwin

package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// As root, other users' home folders are refused and the acting user's
// own is not; as a normal user nothing is. Only paths are compared.
func TestElevatedRulesRoot(t *testing.T) {
	oldRoot, oldUser := isRoot, actingUser
	t.Cleanup(func() { isRoot, actingUser = oldRoot, oldUser })
	parent := profileParents()[0]
	other := filepath.Join(parent, "someone-else-diskvis-test", "x")

	isRoot = func() bool { return false }
	if err := currentElevatedRules().check(other); err != nil {
		t.Errorf("not root: %v", err)
	}

	isRoot = func() bool { return true }
	actingUser = func() string { return strconv.Itoa(os.Getuid()) }
	if err := currentElevatedRules().check(other); !errors.Is(err, ErrOtherUser) {
		t.Errorf("root: check(%q) = %v, want ErrOtherUser", other, err)
	}
	home, err := os.UserHomeDir()
	if err != nil || filepath.Dir(home) != parent || os.Getuid() == 0 {
		return
	}
	if err := currentElevatedRules().check(filepath.Join(home, "Downloads", "x")); err != nil {
		t.Errorf("root acting for this user, own home refused: %v", err)
	}
}

// ownedHomes finds the folders the user owns.
func TestOwnedHomes(t *testing.T) {
	dir := t.TempDir()
	mine := filepath.Join(dir, "me")
	if err := os.Mkdir(mine, 0o700); err != nil {
		t.Fatal(err)
	}
	uid := strconv.Itoa(os.Getuid())
	got := ownedHomes([]string{dir}, uid)
	if os.Getuid() == 0 {
		if len(got) != 0 {
			t.Errorf("uid 0: %v", got)
		}
		return
	}
	if len(got) != 1 || got[0] != mine {
		t.Errorf("ownedHomes = %v, want [%s]", got, mine)
	}
}
