package app

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// The scripts that the administrator prompt would run, run here without
// it on a temporary folder: they make the links, then remove them, and
// leave someone else's file alone. Paths have spaces and quotes.
func TestCLIScriptsRun(t *testing.T) {
	root := filepath.Join(t.TempDir(), `it's "here" é`)
	exe := fakeApp(t, root, true)
	bin := filepath.Join(root, "usr local", "bin") // made by the script
	sh := func(script string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "/bin/sh", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
	}

	c := cliStatusFor(exe, bin)
	script, err := installScript(c)
	if err != nil {
		t.Fatal(err)
	}
	sh(script)
	c = cliStatusFor(exe, bin)
	if !slices.Equal(states(c), []string{"moraina=installed", "moraina-cli=installed"}) {
		t.Fatalf("after install: %v", states(c))
	}
	for _, l := range c.Links {
		if got, err := os.Readlink(l.Path); err != nil || got != l.Target {
			t.Errorf("%s points to %q, %v; want %q", l.Path, got, err, l.Target)
		}
	}

	// Another copy's link is replaced; a foreign file blocks install and
	// survives uninstall.
	other := fakeApp(t, filepath.Join(root, "old"), true)
	cli := filepath.Join(bin, cliName)
	if err := os.Remove(cli); err != nil {
		t.Fatal(err)
	}
	symlink(t, filepath.Join(filepath.Dir(other), cliName), cli)
	script, err = installScript(cliStatusFor(exe, bin))
	if err != nil {
		t.Fatal(err)
	}
	sh(script)
	if c = cliStatusFor(exe, bin); !slices.Equal(states(c), []string{"moraina=installed", "moraina-cli=installed"}) {
		t.Fatalf("after replacing the other copy's link: %v", states(c))
	}

	sh(uninstallScript(c))
	if c = cliStatusFor(exe, bin); !slices.Equal(states(c), []string{"moraina=missing", "moraina-cli=missing"}) {
		t.Fatalf("after uninstall: %v", states(c))
	}
	if err := os.WriteFile(cli, []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := installScript(cliStatusFor(exe, bin)); err == nil {
		t.Error("install would replace a foreign file")
	}
	if s := uninstallScript(cliStatusFor(exe, bin)); s != "" {
		t.Errorf("uninstall would run %q", s)
	}
	if data, err := os.ReadFile(cli); err != nil || string(data) != "theirs" {
		t.Errorf("the foreign file: %q, %v", data, err)
	}
}

// The AppleScript that asks for the administrator password compiles with
// odd paths in it; compiling runs nothing, so no prompt shows.
func TestAdminScriptCompiles(t *testing.T) {
	if _, err := exec.LookPath("osacompile"); err != nil {
		t.Skip(err)
	}
	root := filepath.Join(t.TempDir(), `it's "here" \ é`) //nolint:gocritic // a backslash is an ordinary character in a macOS file name
	exe := fakeApp(t, root, true)
	script, err := installScript(cliStatusFor(exe, filepath.Join(root, "bin")))
	if err != nil || script == "" {
		t.Fatalf("installScript: %q, %v", script, err)
	}
	args := adminArgs(script)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out := filepath.Join(t.TempDir(), "x.scpt")
	if b, err := exec.CommandContext(ctx, "osacompile", "-o", out, args[0], args[1]).CombinedOutput(); err != nil {
		t.Fatalf("osacompile: %v\n%s\n%s", err, b, args[1])
	}
	// Decompiled, the shell script is the same.
	b, err := exec.CommandContext(ctx, "osadecompile", out).CombinedOutput()
	if err != nil {
		t.Fatalf("osadecompile: %v\n%s", err, b)
	}
	if want := "do shell script " + appleScriptString(script) + " with administrator privileges"; string(bytes.TrimSpace(b)) != want {
		t.Errorf("decompiled:\n%s\nwant:\n%s", b, want)
	}
}
