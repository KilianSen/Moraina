package drive

import (
	"os"
	"runtime"
	"testing"
)

func TestCompressible(t *testing.T) {
	for _, c := range []struct {
		fs      string
		flags   uint32
		cluster int64
		want    bool
	}{
		{"NTFS", fileFileCompression, 4096, true},
		{"NTFS", fileFileCompression, 512, true},
		{"NTFS", fileFileCompression, 65536, false}, // large clusters
		{"NTFS", 0, 4096, false},
		{"ReFS", fileFileCompression, 4096, false}, // Dev Drive
		{"exFAT", 0, 32768, false},
		{"FAT32", 0, 4096, false},
	} {
		if got := compressible(c.fs, c.flags, c.cluster); got != c.want {
			t.Errorf("compressible(%s, %#x, %d) = %v", c.fs, c.flags, c.cluster, got)
		}
	}
}

func TestNTFSCompressionLive(t *testing.T) {
	ok, known := NTFSCompression(os.TempDir())
	t.Logf("temp folder: ok %v known %v", ok, known)
	if runtime.GOOS != "windows" && known {
		t.Error("known off Windows")
	}
	if runtime.GOOS == "windows" && !known {
		t.Error("not known for the temp folder")
	}
}
