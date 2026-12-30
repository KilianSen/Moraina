package main

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// TestEditPathRegistry runs editPath on a throwaway key below
// HKCU\Software\MorainaTest (never the real Environment key), deleted
// afterwards.
func TestEditPathRegistry(t *testing.T) {
	if testing.Short() {
		t.Skip("writes to the registry")
	}
	parent := `Software\MorainaTest`
	keyPath := fmt.Sprintf(`%s\editPath-%d`, parent, os.Getpid())
	t.Cleanup(func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, keyPath)
		_ = registry.DeleteKey(registry.CURRENT_USER, parent) // only if empty
	})
	folder := `C:\Moraina Test\bin`

	if changed, err := editPath(registry.CURRENT_USER, keyPath, false, folder); err != nil || changed {
		t.Fatalf("remove from a missing key: %v %v", changed, err)
	}
	if changed, err := editPath(registry.CURRENT_USER, keyPath, true, folder); err != nil || !changed {
		t.Fatalf("add to a missing key: %v %v", changed, err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, keyPath, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = k.Close() }()
	read := func() (string, uint32) {
		t.Helper()
		v, kind, err := k.GetStringValue("Path")
		if err != nil {
			t.Fatal(err)
		}
		return v, kind
	}
	if v, kind := read(); v != folder || kind != registry.EXPAND_SZ {
		t.Fatalf("new value %q kind %d", v, kind)
	}

	// A REG_SZ value stays REG_SZ, and %VARIABLES% stay unexpanded.
	if err := k.SetStringValue("Path", `%SystemRoot%\system32;;C:\Tools`); err != nil {
		t.Fatal(err)
	}
	if changed, err := editPath(registry.CURRENT_USER, keyPath, true, folder); err != nil || !changed {
		t.Fatalf("add: %v %v", changed, err)
	}
	if v, kind := read(); v != `%SystemRoot%\system32;C:\Tools;`+folder || kind != registry.SZ {
		t.Fatalf("after add %q kind %d", v, kind)
	}
	if changed, err := editPath(registry.CURRENT_USER, keyPath, true, folder+`\`); err != nil || changed {
		t.Fatalf("add again: %v %v", changed, err)
	}
	if changed, err := editPath(registry.CURRENT_USER, keyPath, false, folder); err != nil || !changed {
		t.Fatalf("remove: %v %v", changed, err)
	}
	if v, kind := read(); v != `%SystemRoot%\system32;C:\Tools` || kind != registry.SZ {
		t.Fatalf("after remove %q kind %d", v, kind)
	}
}

// TestRunPathRefuses checks the arguments runPath refuses before it opens
// the registry.
func TestRunPathRefuses(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"add"},
		{"add", "--scope", "user"},
		{"add", "--scope", "user", "--dir", `relative\bin`},
		{"add", "--scope", "user", "--dir", `""`},
		{"toggle", "--scope", "user", "--dir", `C:\Moraina\bin`},
		{"add", "--scope", "everyone", "--dir", `C:\Moraina\bin`},
		{"add", "--scope", "user", "--dir", `C:\Moraina\bin`, "extra"},
		{"add", "--bogus", "--scope", "user", "--dir", `C:\Moraina\bin`},
	} {
		if got := runPath(args); got != exitFailed {
			t.Errorf("runPath(%q) = %d, want %d", args, got, exitFailed)
		}
	}
}
