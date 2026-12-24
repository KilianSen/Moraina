package fileops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// allowTmpfs lets a test trash in its temporary folder, which may be on a
// tmpfs.
func allowTmpfs(t *testing.T) {
	t.Helper()
	refuseTmpfs = false
	t.Cleanup(func() { refuseTmpfs = true })
}

// An item on a tmpfs is refused before anything is moved.
func TestTmpfsRefused(t *testing.T) {
	dir, err := os.MkdirTemp("/dev/shm", "diskvis-test-")
	if err != nil {
		t.Skip("no /dev/shm:", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil || st.Type != unix.TMPFS_MAGIC {
		t.Skip("/dev/shm is not a tmpfs")
	}
	if err := canTrash(dir, Expect{Kind: KindDir}); err == nil {
		t.Error("canTrash accepted an item on a tmpfs")
	}
}

// The home trash is protected where XDG_DATA_HOME puts it and where it
// usually is.
func TestProtectedTrashBoth(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "data"))
	for _, p := range []string{
		filepath.Join(os.Getenv("XDG_DATA_HOME"), "Trash", "files", "x"),
		filepath.Join(home, ".local", "share", "Trash", "files", "x"),
	} {
		if protectedPart(p) == "" {
			t.Errorf("%s is not protected", p)
		}
	}
}

func TestTrashSpec(t *testing.T) {
	allowTmpfs(t)
	tmp := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	trashDir := filepath.Join(tmp, "data", "Trash")

	// Two items with the same name, one a folder, and a name that needs escaping.
	paths := []string{
		filepath.Join(tmp, "a", "same name%.txt"),
		filepath.Join(tmp, "b", "same name%.txt"),
	}
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(paths[0], []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(paths[1], 0o755); err != nil {
		t.Fatal(err)
	}

	for _, p := range paths {
		if err := Trash(p, expectOf(t, p), 0); err != nil {
			t.Fatalf("Trash(%q) = %v", p, err)
		}
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%q still exists (%v)", p, err)
		}
	}

	if b, err := os.ReadFile(filepath.Join(trashDir, "files", "same name%.txt")); err != nil || string(b) != "first" {
		t.Fatalf("trashed file: %q, %v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(trashDir, "files", "same name%.txt.2")); err != nil || !fi.IsDir() {
		t.Fatalf("second item not trashed under a new name: %v", err)
	}
	info, err := os.ReadFile(filepath.Join(trashDir, "info", "same name%.txt.2.trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	want := "[Trash Info]\nPath=" + filepath.Join(tmp, "b") + "/same%20name%25.txt\nDeletionDate="
	if !strings.HasPrefix(string(info), want) {
		t.Fatalf("trashinfo = %q, want prefix %q", info, want)
	}
	date := strings.TrimSpace(strings.TrimPrefix(string(info), want))
	if _, err := time.ParseInLocation("2006-01-02T15:04:05", date, time.Local); err != nil {
		t.Fatalf("deletion date %q: %v", date, err)
	}
}

func TestTrashRelativeToTopdir(t *testing.T) {
	tmp := t.TempDir()
	trashDir := filepath.Join(tmp, ".Trash-1000")
	if err := makeTrashDir(trashDir); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(tmp, "dir", "f")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := moveToTrash(p, trashDir, tmp, time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	info, err := os.ReadFile(filepath.Join(trashDir, "info", "f.trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "[Trash Info]\nPath=dir/f\nDeletionDate=2026-01-02T03:04:05\n"; string(info) != want {
		t.Fatalf("trashinfo = %q, want %q", info, want)
	}
}

func TestTrashName(t *testing.T) {
	long := strings.Repeat("é", 200) // 400 bytes
	for _, i := range []int{1, 2, 1000} {
		name := trashName(long, i)
		if n := len(name + ".trashinfo"); n > maxName {
			t.Errorf("trashName(%d) info name is %d bytes", i, n)
		}
		if !utf8.ValidString(name) {
			t.Errorf("trashName(%d) split a character: %q", i, name)
		}
	}
	if got := trashName("a.txt", 3); got != "a.txt.3" {
		t.Errorf("trashName(a.txt, 3) = %q", got)
	}
}

// An item with a name too long for its .trashinfo file is stored under a
// shorter name; the info file keeps the full path.
func TestTrashLongName(t *testing.T) {
	allowTmpfs(t)
	tmp := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	p := filepath.Join(tmp, strings.Repeat("n", 250))
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Trash(p, expectOf(t, p), 0); err != nil {
		t.Fatal(err)
	}
	short := trashName(filepath.Base(p), 1)
	info, err := os.ReadFile(filepath.Join(tmp, "data", "Trash", "info", short+".trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(info), "Path="+p+"\n") {
		t.Fatalf("trashinfo = %q", info)
	}
}

// A trash directory (or its files/info) that is a symlink or writable by
// others is not used: the item could end up elsewhere or be removed.
func TestUnsafeTrashDir(t *testing.T) {
	tmp := t.TempDir()
	elsewhere := filepath.Join(tmp, "elsewhere")
	if err := os.MkdirAll(filepath.Join(elsewhere, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(tmp, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := makeTrashDir(filepath.Join(tmp, "linked")); err == nil {
		t.Error("makeTrashDir accepted a symlink")
	}

	open := filepath.Join(tmp, "open")
	if err := os.MkdirAll(filepath.Join(open, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(open, "files"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := makeTrashDir(open); err == nil {
		t.Error("makeTrashDir accepted a world-writable files directory")
	}

	created := filepath.Join(tmp, "new")
	if err := makeTrashDir(created); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{created, filepath.Join(created, "files"), filepath.Join(created, "info")} {
		if fi, err := os.Lstat(d); err != nil || fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: mode %v, %v; want private", d, fi.Mode(), err)
		}
	}
}

func TestRenameNoReplace(t *testing.T) {
	tmp := t.TempDir()
	src, dst := filepath.Join(tmp, "src"), filepath.Join(tmp, "dst")
	for _, p := range []string{src, dst} {
		if err := os.WriteFile(p, []byte(p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := renameNoReplace(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("renameNoReplace onto an existing file = %v, want ErrExist", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != dst {
		t.Fatal("existing file was replaced")
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != src {
		t.Fatal("file not moved")
	}
}

// fakeMount makes top look like the top of a file system of its own (device
// 2, everything else device 1) for devOfPath.
func fakeMount(t *testing.T, top string) {
	t.Helper()
	saved := devOfPath
	devOfPath = func(p string) (uint64, error) {
		if _, err := os.Lstat(p); err != nil {
			return 0, err
		}
		if p == top || strings.HasPrefix(p, top+"/") {
			return 2, nil
		}
		return 1, nil
	}
	t.Cleanup(func() { devOfPath = saved })
}

// onTmpfs skips the test if dir is on a file system in memory, which
// canTrash refuses.
func skipOnTmpfs(t *testing.T, dir string) {
	t.Helper()
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil || st.Type == unix.TMPFS_MAGIC || uint32(st.Type) == unix.RAMFS_MAGIC {
		t.Skipf("%s is on a tmpfs (set TMPDIR to a disk folder)", dir)
	}
}

// A symbolic link is checked on its own folder's file system: a dangling
// one, or one into a tmpfs, can be moved to the trash.
func TestCanTrashLink(t *testing.T) {
	tmp := t.TempDir()
	skipOnTmpfs(t, tmp)
	dangling := filepath.Join(tmp, "dangling")
	if err := os.Symlink(filepath.Join(tmp, "missing"), dangling); err != nil {
		t.Fatal(err)
	}
	if err := canTrash(dangling, Expect{Kind: KindLink}); err != nil {
		t.Errorf("canTrash(dangling link) = %v", err)
	}
	if shm, err := os.MkdirTemp("/dev/shm", "diskvis-test-"); err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(shm) })
		toShm := filepath.Join(tmp, "to-shm")
		if err := os.Symlink(shm, toShm); err != nil {
			t.Fatal(err)
		}
		if err := canTrash(toShm, Expect{Kind: KindLink}); err != nil {
			t.Errorf("canTrash(link into /dev/shm) = %v", err)
		}
	}

	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	if err := Trash(dangling, expectOf(t, dangling), 0); err != nil {
		t.Fatalf("Trash(dangling link) = %v", err)
	}
	if target, err := os.Readlink(filepath.Join(tmp, "data", "Trash", "files", "dangling")); err != nil ||
		target != filepath.Join(tmp, "missing") {
		t.Errorf("trashed link: %q, %v", target, err)
	}
}

func TestMountPoint(t *testing.T) {
	tmp := t.TempDir()
	top := filepath.Join(tmp, "top")
	item := filepath.Join(top, "a", "b", "item")
	if err := os.MkdirAll(item, 0o700); err != nil {
		t.Fatal(err)
	}
	fakeMount(t, top)
	if got, err := mountPoint(item, 2); err != nil || got != top {
		t.Errorf("mountPoint = %q, %v; want %q", got, err, top)
	}
	if got, err := mountPoint(filepath.Join(top, "x"), 2); err != nil || got != top {
		t.Errorf("mountPoint of an item at the top = %q, %v; want %q", got, err, top)
	}
	// One file system all the way up: the root.
	if got, err := mountPoint(filepath.Join(tmp, "y"), 1); err != nil || got != "/" {
		t.Errorf("mountPoint on the root file system = %q, %v", got, err)
	}
}

// The topdir trash: $top/.Trash/$uid if $top/.Trash is a real directory
// with the sticky bit, else $top/.Trash-$uid.
func TestTopdirTrash(t *testing.T) {
	uid := strconv.Itoa(os.Getuid())
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, top string)
		want  string
	}{
		{"none", func(*testing.T, string) {}, ".Trash-" + uid},
		{"sticky", func(t *testing.T, top string) {
			mkdirMode(t, filepath.Join(top, ".Trash"), 0o1777)
		}, filepath.Join(".Trash", uid)},
		{"not sticky", func(t *testing.T, top string) {
			mkdirMode(t, filepath.Join(top, ".Trash"), 0o777)
		}, ".Trash-" + uid},
		{"link", func(t *testing.T, top string) {
			mkdirMode(t, filepath.Join(top, "sticky"), 0o1777)
			if err := os.Symlink("sticky", filepath.Join(top, ".Trash")); err != nil {
				t.Fatal(err)
			}
		}, ".Trash-" + uid},
	} {
		t.Run(c.name, func(t *testing.T) {
			top := filepath.Join(t.TempDir(), "top")
			item := filepath.Join(top, "d", "item")
			if err := os.MkdirAll(item, 0o700); err != nil {
				t.Fatal(err)
			}
			c.setup(t, top)
			fakeMount(t, top)
			dir, gotTop, err := topdirTrash(item, 2)
			if err != nil || gotTop != top || dir != filepath.Join(top, c.want) {
				t.Fatalf("topdirTrash = %q, %q, %v; want %q", dir, gotTop, err, filepath.Join(top, c.want))
			}
			for _, d := range []string{dir, filepath.Join(dir, "files"), filepath.Join(dir, "info")} {
				if fi, err := os.Lstat(d); err != nil || !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 {
					t.Errorf("%s: %v, %v; want a private directory", d, fi, err)
				}
			}
		})
	}
}

func mkdirMode(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	perm := mode.Perm()
	if mode&0o1000 != 0 {
		perm |= os.ModeSticky
	}
	if err := os.Chmod(dir, perm); err != nil {
		t.Fatal(err)
	}
}

// An item on another file system than the home trash goes to the trash at
// the top of its own, recorded relative to the top.
func TestTrashItemOtherFilesystem(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	top := filepath.Join(tmp, "top")
	item := filepath.Join(top, "d", "item")
	if err := os.MkdirAll(filepath.Dir(item), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(item, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeMount(t, top)
	if err := trashItem(item, time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	trash := filepath.Join(top, ".Trash-"+strconv.Itoa(os.Getuid()))
	if b, err := os.ReadFile(filepath.Join(trash, "files", "item")); err != nil || string(b) != "x" {
		t.Fatalf("trashed item: %q, %v", b, err)
	}
	info, err := os.ReadFile(filepath.Join(trash, "info", "item.trashinfo"))
	if err != nil || !strings.Contains(string(info), "\nPath=d/item\n") {
		t.Fatalf("trashinfo = %q, %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "data", "Trash", "files", "item")); err == nil {
		t.Error("the item went to the home trash")
	}
}

// A bind mount shares its file system's device, but rename cannot cross
// it (EXDEV): the item then goes to the topdir trash.
func TestTrashItemBindMount(t *testing.T) {
	tmp := t.TempDir()
	top := filepath.Join(tmp, "top")
	home := filepath.Join(top, "data")
	t.Setenv("XDG_DATA_HOME", home)
	item := filepath.Join(top, "mnt", "item")
	if err := os.MkdirAll(filepath.Dir(item), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(item, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeMount(t, top)
	saved := renameIntoTrash
	triedHome := false
	renameIntoTrash = func(src, dst string) error {
		if strings.HasPrefix(dst, home+"/") {
			triedHome = true
			return &os.LinkError{Op: "rename", Old: src, New: dst, Err: unix.EXDEV}
		}
		return saved(src, dst)
	}
	t.Cleanup(func() { renameIntoTrash = saved })
	if err := trashItem(item, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !triedHome {
		t.Error("the home trash on the same device was not tried first")
	}
	trash := filepath.Join(top, ".Trash-"+strconv.Itoa(os.Getuid()))
	if _, err := os.Lstat(filepath.Join(trash, "files", "item")); err != nil {
		t.Fatalf("item not in the topdir trash: %v", err)
	}
	// The home trash keeps no info file for the failed attempt.
	if entries, _ := os.ReadDir(filepath.Join(home, "Trash", "info")); len(entries) != 0 {
		t.Errorf("leftover info files in the home trash: %v", entries)
	}
}

// On a file system without POSIX modes (FAT, exFAT, NTFS mounted with
// umask=000) a trash directory owned by the user is used although it looks
// writable by everyone.
func TestTrashDirWithoutModes(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, ".Trash-"+strconv.Itoa(os.Getuid()))
	for _, d := range []string{dir, filepath.Join(dir, "files"), filepath.Join(dir, "info")} {
		mkdirMode(t, d, 0o777)
	}
	saved := ignoresModes
	t.Cleanup(func() { ignoresModes = saved })

	ignoresModes = func(string) bool { return false }
	if err := makeTrashDir(dir); err == nil {
		t.Error("a world-writable trash directory was accepted on a file system with modes")
	}
	ignoresModes = func(string) bool { return true }
	if err := makeTrashDir(dir); err != nil {
		t.Errorf("on a file system without modes: %v", err)
	}
	// On a real (POSIX) file system the check stands.
	ignoresModes = saved
	if err := makeTrashDir(dir); err == nil {
		t.Error("the real check accepted a world-writable trash directory")
	}

	for typ, want := range map[int64]bool{
		msdosMagic: true, exfatMagic: true, ntfs3Magic: true, ntfsMagic: true, fuseMagic: true,
		unix.EXT4_SUPER_MAGIC: false, unix.BTRFS_SUPER_MAGIC: false, unix.TMPFS_MAGIC: false,
	} {
		if modelessFS(typ) != want {
			t.Errorf("modelessFS(%#x) = %v", typ, !want)
		}
	}
}
