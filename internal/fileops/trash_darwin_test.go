package fileops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// These tests move files Moraina's tests make to the real Trash, through
// Finder (which needs the Automation grant of the program running the
// test) and NSFileManager, and then delete exactly those from the Trash.
// They run only with MORAINA_TEST_TRASH=1.

func realTrashOnly(t *testing.T) {
	t.Helper()
	if os.Getenv("MORAINA_TEST_TRASH") != "1" {
		t.Skip("moves files to the real Trash; set MORAINA_TEST_TRASH=1")
	}
}

// uniqueTag keeps the test's names apart from anything in the Trash.
func uniqueTag() string {
	return "mtt-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

// trashed returns where Finder or NSFileManager put name: in trashDir,
// under its own name. Finder renames an item whose name is taken, which
// uniqueTag avoids.
func trashed(t *testing.T, trashDir, name string) string {
	t.Helper()
	p := filepath.Join(trashDir, name)
	if _, err := os.Lstat(p); err != nil {
		t.Errorf("%q is not in %s: %v", name, trashDir, err)
		return ""
	}
	return p
}

// removeFromTrash deletes an item this test put in the Trash.
func removeFromTrash(t *testing.T, p string) {
	t.Helper()
	if p == "" || !strings.Contains(filepath.Base(p), "mtt-") {
		return
	}
	_ = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(q, 0o700) //nolint:gosec // our own test folders, made writable to empty them
		}
		return nil
	})
	// Not os.RemoveAll: it opens the folder p is in, and macOS lets only
	// programs with Full Disk Access list the Trash; rm opens p itself.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/bin/rm", "-rf", "--", p).CombinedOutput(); err != nil {
		t.Errorf("cleaning up %s: %v %s", p, err, out)
	}
}

func TestTrashReal(t *testing.T) {
	realTrashOnly(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	homeTrash := filepath.Join(home, ".Trash")
	dir := t.TempDir()
	tag := uniqueTag()

	// A bystander next to the items must stay untouched.
	bystander := filepath.Join(dir, tag+"-bystander")
	write(t, bystander, "stay")

	names := []string{
		tag + " plain.txt",
		tag + " unicode é (NFC) e\u0301 (NFD) 日本語 🗑.txt",
		tag + ` quotes 'single' "double" it’s $(echo x) ` + "`bt`" + ` \ back.txt`,
		tag + " colon:in:name.txt",
		tag + " tab\tand\nnewline.txt",
		"-" + tag + " leading dash",
	}
	for _, n := range names {
		p := filepath.Join(dir, n)
		write(t, p, n)
		if err := Trash(p, expectOf(t, p), 0); err != nil {
			t.Errorf("Trash(%q): %v", n, err)
			continue
		}
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%q is still there", n)
		}
		if got := trashed(t, homeTrash, n); got != "" {
			if data, err := os.ReadFile(got); err != nil || string(data) != n {
				t.Errorf("%q in the Trash holds %q, %v", n, data, err)
			}
			removeFromTrash(t, got)
		}
	}

	t.Run("folder", func(t *testing.T) {
		d := filepath.Join(dir, tag+" folder")
		write(t, filepath.Join(d, "sub", "a.txt"), "a")
		trashAndCheck(t, homeTrash, d, func(got string) {
			if _, err := os.Stat(filepath.Join(got, "sub", "a.txt")); err != nil {
				t.Errorf("folder contents: %v", err)
			}
		})
	})

	t.Run("read-only file", func(t *testing.T) {
		p := filepath.Join(dir, tag+" read-only.txt")
		write(t, p, "ro")
		if err := os.Chmod(p, 0o444); err != nil {
			t.Fatal(err)
		}
		trashAndCheck(t, homeTrash, p, nil)
	})

	t.Run("read-only folder", func(t *testing.T) {
		d := filepath.Join(dir, tag+" read-only folder")
		write(t, filepath.Join(d, "a.txt"), "a")
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(d, 0o700) }) //nolint:gosec // our own test folder
		trashAndCheck(t, homeTrash, d, nil)
	})

	// Links go through NSFileManager: the link moves, never its target.
	t.Run("symbolic links", func(t *testing.T) {
		target := filepath.Join(dir, tag+" target.txt")
		write(t, target, "target")
		targetDir := filepath.Join(dir, tag+" target dir")
		write(t, filepath.Join(targetDir, "inner.txt"), "inner")
		links := map[string]string{
			tag + " link to file":      target,
			tag + " link to folder":    targetDir,
			tag + " dangling link":     filepath.Join(dir, "nowhere"),
			tag + " relative link 'q'": filepath.Base(target),
		}
		for name, to := range links {
			l := filepath.Join(dir, name)
			if err := os.Symlink(to, l); err != nil {
				t.Fatal(err)
			}
			trashAndCheck(t, homeTrash, l, func(got string) {
				fi, err := os.Lstat(got)
				if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
					t.Errorf("%q in the Trash is not a link: %v", name, err)
				}
			})
		}
		if data, err := os.ReadFile(target); err != nil || string(data) != "target" {
			t.Errorf("the link's target was touched: %q, %v", data, err)
		}
		if _, err := os.Stat(filepath.Join(targetDir, "inner.txt")); err != nil {
			t.Errorf("the folder link's target was touched: %v", err)
		}
	})

	if data, err := os.ReadFile(bystander); err != nil || string(data) != "stay" {
		t.Errorf("the bystander was touched: %q, %v", data, err)
	}
}

// TestTrashRealOtherVolume trashes a file on a disk image it attaches,
// which goes to that volume's .Trashes/<uid>, and checks that the volume's
// root is refused.
func TestTrashRealOtherVolume(t *testing.T) {
	realTrashOnly(t)
	if _, err := exec.LookPath("hdiutil"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	tag := uniqueTag()
	img := filepath.Join(dir, tag+".dmg")
	if out, err := hdiutil(t, "create", "-size", "16m", "-fs", "APFS", "-volname", tag, img); err != nil {
		t.Skipf("hdiutil create: %v\n%s", err, out)
	}
	mnt := filepath.Join(dir, "mnt")
	if out, err := hdiutil(t, "attach", "-nobrowse", "-mountpoint", mnt, img); err != nil {
		t.Skipf("hdiutil attach: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		if out, err := hdiutil(t, "detach", mnt); err != nil {
			_, _ = hdiutil(t, "detach", "-force", mnt)
			t.Logf("hdiutil detach: %v\n%s", err, out)
		}
	})

	if err := CanTrash(mnt, Expect{Kind: KindDir}); err == nil {
		t.Error("CanTrash allowed the root of a volume")
	}
	p := filepath.Join(mnt, tag+" on the image.txt")
	write(t, p, "x")
	if err := Trash(p, expectOf(t, p), 0); err != nil {
		t.Fatalf("Trash on another volume: %v", err)
	}
	trashDir := filepath.Join(mnt, ".Trashes", strconv.Itoa(os.Getuid()))
	if got := trashed(t, trashDir, filepath.Base(p)); got != "" {
		removeFromTrash(t, got)
	}
}

func hdiutil(t *testing.T, args ...string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "/usr/bin/hdiutil", args...)
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.Bytes(), err
}

// trashAndCheck trashes p, checks it is in trashDir and gone from its
// folder, runs check on the trashed copy and deletes it from the Trash.
func trashAndCheck(t *testing.T, trashDir, p string, check func(got string)) {
	t.Helper()
	if err := Trash(p, expectOf(t, p), 0); err != nil {
		t.Errorf("Trash(%q): %v", filepath.Base(p), err)
		return
	}
	if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%q is still there (%v)", filepath.Base(p), err)
	}
	got := trashed(t, trashDir, filepath.Base(p))
	if got != "" && check != nil {
		check(got)
	}
	removeFromTrash(t, got)
}

func write(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(fmt.Errorf("write %q: %w", p, err))
	}
}
