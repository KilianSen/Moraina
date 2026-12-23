package scan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsVolumeRoot(t *testing.T) {
	drive := filepath.VolumeName(os.TempDir()) + `\`
	for path, want := range map[string]bool{
		drive:         true,
		drive[:2]:     true,
		t.TempDir():   false,
		`\\srv\share`: false,
	} {
		if got := isVolumeRoot(path); got != want {
			t.Errorf("isVolumeRoot(%q) = %v, want %v", path, got, want)
		}
	}
}

// Auto reads a folder by listing, without opening the volume: the MFT is
// read whole, which costs seconds for a folder listed in milliseconds.
func TestAutoListsFolders(t *testing.T) {
	old := openMFTHook
	t.Cleanup(func() { openMFTHook = old })
	opened := false
	openMFTHook = func(string) (*mftSource, error) {
		opened = true
		return old("")
	}
	s, err := Start(t.TempDir(), 1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	if opened || s.Progress().Method != string(MethodListing) {
		t.Fatalf("opened %v, method %q", opened, s.Progress().Method)
	}
}
