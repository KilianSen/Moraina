package update

import (
	"flag"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// helperWait bounds how long the helper waits for Moraina to quit.
const helperWait = 2 * time.Minute

// RunHelper is the installer helper (Moraina started with HelperFlag
// first, from its copy in <updates>/helper): it waits for the Moraina that
// started it to exit, verifies the installer once more, runs it silently
// into the install folder (Windows asks for administrator rights if it
// installs for all users) and starts the installed Moraina again with the
// arguments after "--". If the installer fails or the user declines, the
// old Moraina, still in place, starts again. It returns the exit code.
//
// Anyone can start Moraina with these arguments, so nothing in them is
// trusted: the installer must be a staged update in the updater's folder
// (the one the helper runs from) whose checksum is in the release's
// SHA256SUMS signed with the built-in key, and it is held open from the
// check until it has run, so that it cannot be swapped while Windows asks
// for administrator rights; the install folder must be one the installer
// installed Moraina into.
func RunHelper(args []string) int {
	updates := ""
	if exe, err := os.Executable(); err == nil {
		updates = filepath.Dir(filepath.Dir(exe))
	}
	return runHelper(args, helperConfig{
		key: BuiltinKey(), updates: updates, installDir: installDirOK,
		target: Target{OS: runtime.GOOS, Arch: runtime.GOARCH, Kind: KindInstaller},
	})
}

func runHelper(args []string, cfg helperConfig) int {
	fs := flag.NewFlagSet("update-helper", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pid := fs.Int(WaitFlag[2:], 0, "")
	installer := fs.String("installer", "", "")
	dir := fs.String("dir", "", "")
	exe := fs.String("exe", "moraina.exe", "")
	if err := fs.Parse(args); err != nil {
		log.Printf("update helper: %v", err)
		return 2
	}
	WaitForExit(*pid, helperWait)
	if *dir == "" || !filepath.IsAbs(*dir) || filepath.Base(*exe) != *exe {
		log.Print("update helper: bad arguments")
		return 2
	}
	if !cfg.installDir(*dir) {
		log.Printf("update helper: %s: %v", *dir, errNotInstallDir)
		return 2
	}
	err := installVerified(*installer, *dir, cfg)
	if err != nil {
		log.Printf("update helper: %v", err)
	}
	app := filepath.Join(*dir, *exe)
	if serr := startProcess(app, fs.Args()); serr != nil {
		log.Printf("update helper: starting %s: %v", app, serr)
		return 1
	}
	if err != nil {
		return 1
	}
	return 0
}

// installVerified checks the installer (checkInstaller) and runs it into
// dir, holding it open until it has run.
func installVerified(installer, dir string, cfg helperConfig) error {
	f, err := checkInstaller(installer, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	return runInstaller(installer, dir)
}
