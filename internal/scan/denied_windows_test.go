package scan

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// TestDeniedByACL scans a folder whose ACL denies the current user
// listing it: it counts as denied, not just as an error.
func TestDeniedByACL(t *testing.T) {
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	write(t, filepath.Join(locked, "a.bin"), 10)
	write(t, filepath.Join(root, "b.bin"), 20)

	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	who := "*" + user.User.Sid.String()
	icacls := func(args ...string) error {
		out, err := exec.CommandContext(context.Background(), "icacls", append([]string{locked}, args...)...).CombinedOutput()
		if err != nil {
			t.Logf("icacls %v: %s", args, out)
		}
		return err
	}
	if err := icacls("/deny", who+":(RX)"); err != nil {
		t.Skip("cannot change the folder's ACL")
	}
	// Registered after TempDir, so it runs before the folder is removed.
	t.Cleanup(func() { _ = icacls("/remove:d", who) })
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("the deny entry does not apply (elevated with backup privilege?)")
	}

	// Listing: the MFT (used when elevated) does not go through ACLs.
	s, err := Start(root, 1, Options{Workers: 2, Method: MethodListing})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	p := s.Progress()
	if p.Errors != 1 || p.Denied != 1 || p.Files != 1 {
		t.Fatalf("progress = %+v, want one denied folder and the readable file", p)
	}
	if got := s.DeniedPaths(5); len(got) != 1 || got[0] != locked {
		t.Fatalf("DeniedPaths = %v, want [%s]", got, locked)
	}
}
