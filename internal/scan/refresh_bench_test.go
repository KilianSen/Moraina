package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkRefreshUnchanged lists a folder of 10,000 small files again
// when nothing changed: the cost of a refresh in a busy folder.
func BenchmarkRefreshUnchanged(b *testing.B) {
	root := b.TempDir()
	dir := filepath.Join(root, "many")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		b.Fatal(err)
	}
	for i := range 10_000 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%05d.bin", i)), make([]byte, 100), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	s, err := Start(root, 1, Options{})
	if err != nil {
		b.Fatal(err)
	}
	<-s.Idle()
	b.ResetTimer()
	for range b.N {
		if _, err := s.Refresh([]Dirty{{Path: dir}}); err != nil {
			b.Fatal(err)
		}
	}
}
