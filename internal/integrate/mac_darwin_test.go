package integrate

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The macOS files, written to a temporary home folder, checked with the
// system's own tools: plutil reads every plist, and Automator runs the
// Quick Action, which must start Moraina (here a stand-in script) with
// --scan and the folder. Turning both off leaves no file behind.
func TestMacFilesOnAMac(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "Alice's Apps & é", "Moraina.app", "Contents", "MacOS")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	got := filepath.Join(home, "args.txt")
	exe := filepath.Join(bin, "Moraina")
	// It writes its arguments after a moment: the Quick Action does not
	// wait for it, so this also checks it outlives the workflow.
	script := "#!/bin/sh\nsleep 1\nprintf '%s\\n' \"$@\" > " + shellQuote(got) + "\n"
	if err := os.WriteFile(exe, []byte(script), 0o700); err != nil { //nolint:gosec // a test stand-in for Moraina
		t.Fatal(err)
	}
	in := NewWith(App{Exe: exe, Name: "Moraina", ID: "com.kiliansen.moraina"}, Options{Home: home})
	if err := in.SetAutostart(true); err != nil {
		t.Fatal(err)
	}
	if err := in.SetContextMenu(true); err != nil {
		t.Fatal(err)
	}
	a, _ := in.Autostart()
	c, _ := in.ContextMenu()
	if !a.Current || !c.Current {
		t.Errorf("not current: autostart %+v, context menu %+v", a, c)
	}

	agent := filepath.Join(home, "Library", "LaunchAgents", "com.kiliansen.moraina.plist")
	workflow := filepath.Join(home, "Library", "Services", "Scan with Moraina.workflow")
	if _, err := exec.LookPath("plutil"); err == nil {
		for _, p := range []string{agent, filepath.Join(workflow, "Contents", "Info.plist"), filepath.Join(workflow, "Contents", "document.wflow")} {
			if out, err := run(t, "plutil", "-lint", p); err != nil {
				t.Errorf("plutil -lint %s: %v\n%s", p, err, out)
			}
		}
		for key, want := range map[string]string{
			"Label": "com.kiliansen.moraina", "ProgramArguments.0": exe, "ProgramArguments.1": TrayArg, "RunAtLoad": "true",
		} {
			if out, err := run(t, "plutil", "-extract", key, "raw", agent); err != nil || strings.TrimSpace(out) != want {
				t.Errorf("launch agent %s = %q, %v; want %q", key, out, err, want)
			}
		}
		info := filepath.Join(workflow, "Contents", "Info.plist")
		if out, _ := run(t, "plutil", "-extract", "NSServices.0.NSSendFileTypes.0", "raw", info); strings.TrimSpace(out) != "public.folder" {
			t.Errorf("Info.plist NSSendFileTypes = %q", out)
		}
	}

	if _, err := exec.LookPath("automator"); err != nil {
		t.Log("no automator: the Quick Action was not run")
	} else {
		folder := filepath.Join(home, "scan me 'x' \"y\" é")
		if err := os.Mkdir(folder, 0o750); err != nil {
			t.Fatal(err)
		}
		if out, err := run(t, "automator", "-i", folder, workflow); err != nil {
			t.Fatalf("automator: %v\n%s", err, out)
		}
		var args []byte
		for range 50 {
			if args, _ = os.ReadFile(got); len(args) > 0 { //nolint:gosec // the test's own file
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		// Automator may hand the path over in another Unicode
		// normalization (é decomposed), the same folder on APFS.
		lines := strings.Split(strings.TrimSuffix(string(args), "\n"), "\n")
		want, _ := os.Stat(folder)
		if len(lines) != 2 || lines[0] != ScanArg {
			t.Errorf("the Quick Action started Moraina with %q, want --scan and %q", args, folder)
		} else if fi, err := os.Stat(lines[1]); err != nil || !os.SameFile(fi, want) {
			t.Errorf("the Quick Action passed %q, not %q (%v)", lines[1], folder, err)
		}
	}

	if err := in.SetContextMenu(false); err != nil {
		t.Fatal(err)
	}
	if err := in.SetAutostart(false); err != nil {
		t.Fatal(err)
	}
	var left []string
	_ = filepath.WalkDir(filepath.Join(home, "Library"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			left = append(left, p)
		}
		return nil
	})
	if len(left) > 0 || slices.ContainsFunc([]string{agent, workflow}, exists) {
		t.Errorf("left behind: %v", left)
	}
}

func run(t *testing.T, name string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}
