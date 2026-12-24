//go:build windows

package integrate

import (
	"crypto/rand"
	"encoding/hex"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// testBase returns a throwaway key below HKCU\Software\MorainaTest that
// stands in for HKCU\Software, deleted when the test ends. The real Run
// key and Classes are never touched.
func testBase(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	base := `Software\MorainaTest\` + hex.EncodeToString(b)
	t.Cleanup(func() {
		if err := deleteTree(registry.CURRENT_USER, base); err != nil {
			t.Errorf("cleanup: %v", err)
		}
		// Remove the parent too if no other test uses it.
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\MorainaTest`)
		if k, err := registry.OpenKey(registry.CURRENT_USER, base, registry.QUERY_VALUE); err == nil {
			_ = k.Close()
			t.Errorf("%s was not deleted", base)
		}
	})
	return base
}

func readString(t *testing.T, key, name string) string {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("open %s: %v", key, err)
	}
	defer func() { _ = k.Close() }()
	v, _, err := k.GetStringValue(name)
	if err != nil {
		t.Fatalf("read %s\\%s: %v", key, name, err)
	}
	return v
}

var winApp = App{Exe: `C:\Program Files\Moraina\moraina.exe`, Name: "Moraina", ID: "com.kiliansen.moraina"}

func TestWindowsAutostart(t *testing.T) {
	base := testBase(t)
	in := NewWith(winApp, Options{GOOS: "windows", RegistryBase: base})
	st, err := in.Autostart()
	if err != nil || st.Installed || !st.Supported {
		t.Fatalf("before: %+v, %v", st, err)
	}
	if err := in.SetAutostart(true); err != nil {
		t.Fatal(err)
	}
	run := base + `\Microsoft\Windows\CurrentVersion\Run`
	if got, want := readString(t, run, "Moraina"), `"C:\Program Files\Moraina\moraina.exe" --tray`; got != want {
		t.Fatalf("Run value %q, want %q", got, want)
	}
	st, err = in.Autostart()
	if err != nil || !st.Installed || !st.Current || len(st.Where) != 1 {
		t.Fatalf("after: %+v, %v", st, err)
	}
	// Another copy of Moraina registered: installed, not current.
	other := NewWith(App{Exe: `D:\old\moraina.exe`, Name: "Moraina"}, Options{GOOS: "windows", RegistryBase: base})
	if st, _ := other.Autostart(); !st.Installed || st.Current {
		t.Fatalf("seen from another copy: %+v", st)
	}
	if err := in.SetAutostart(false); err != nil {
		t.Fatal(err)
	}
	if st, _ := in.Autostart(); st.Installed {
		t.Fatalf("still installed: %+v", st)
	}
	// Removing twice is fine.
	if err := in.SetAutostart(false); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsContextMenu(t *testing.T) {
	base := testBase(t)
	in := NewWith(winApp, Options{GOOS: "windows", RegistryBase: base})
	if err := in.SetContextMenu(true); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{`Directory\shell`, `Drive\shell`, `Directory\Background\shell`} {
		key := base + `\Classes\` + verb + `\Moraina`
		if got := readString(t, key, ""); got != "Scan with Moraina" {
			t.Errorf("%s label %q", verb, got)
		}
		if got := readString(t, key, "Icon"); got != `"C:\Program Files\Moraina\moraina.exe",0` {
			t.Errorf("%s icon %q", verb, got)
		}
		if got, want := readString(t, key+`\command`, ""), `"C:\Program Files\Moraina\moraina.exe" --scan "%V"`; got != want {
			t.Errorf("%s command %q, want %q", verb, got, want)
		}
	}
	st, err := in.ContextMenu()
	if err != nil || !st.Installed || !st.Current || len(st.Where) != 3 || st.Note == "" {
		t.Fatalf("status %+v, %v", st, err)
	}
	if err := in.SetContextMenu(false); err != nil {
		t.Fatal(err)
	}
	if st, _ := in.ContextMenu(); st.Installed {
		t.Fatalf("still installed: %+v", st)
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, base+`\Classes\Directory\shell\Moraina`, registry.QUERY_VALUE); err == nil {
		_ = k.Close()
		t.Fatal("verb key left behind")
	}
	if err := in.SetContextMenu(false); err != nil {
		t.Fatal(err)
	}
}
