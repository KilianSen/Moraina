package owner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOf(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, f} {
		got, err := Of(p)
		if err != nil || got == "" {
			t.Fatalf("Of(%s) = %q, %v; want an owner", p, got, err)
		}
		// The second lookup comes from the cache and agrees.
		if again, _ := Of(p); again != got {
			t.Errorf("Of(%s) again = %q, want %q", p, again, got)
		}
	}
	if _, err := Of(filepath.Join(dir, "missing")); err == nil {
		t.Error("Of(missing) succeeded")
	}
}

func TestCacheLooksUpOnce(t *testing.T) {
	var c cache
	calls := 0
	lookup := func() string { calls++; return "" }
	c.name("S-1-5-99", lookup)
	c.name("S-1-5-99", lookup)
	if calls != 1 {
		t.Errorf("looked up %d times, want 1 (a failed lookup is cached too)", calls)
	}
}
