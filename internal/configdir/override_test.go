package configdir

import (
	"os"
	"testing"
)

func TestDropInheritedOverride(t *testing.T) {
	t.Cleanup(func() { droppedOverride = false })
	dir := t.TempDir()
	t.Setenv(EnvOverride, dir)
	if dropInheritedOverride(false) || DroppedOverride() {
		t.Fatal("dropped in a normal process")
	}
	if got, _ := Dir(); got != dir {
		t.Fatalf("normal process: Dir() = %q, want %q", got, dir)
	}
	if !dropInheritedOverride(true) || !DroppedOverride() {
		t.Fatal("kept in an elevated process")
	}
	if _, ok := os.LookupEnv(EnvOverride); ok {
		t.Fatal("still set")
	}
	if got, _ := Dir(); got == dir {
		t.Fatal("elevated process still uses the inherited folder")
	}
	if dropInheritedOverride(true) {
		t.Fatal("reported a drop with nothing set")
	}
}
