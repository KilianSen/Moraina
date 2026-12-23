package update

import (
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"
)

// helperWait bounds how long the helper waits for DiskVis to quit.
const helperWait = 2 * time.Minute

// RunHelper is the installer helper (DiskVis started with HelperFlag
// first, from a copy outside the install folder): it waits for the
// DiskVis that started it to exit, verifies the installer once more, runs
// it silently into the install folder (Windows asks for administrator
// rights if it installs for all users) and starts the installed DiskVis
// again with the arguments after "--". If the installer fails or the user
// declines, the old DiskVis, still in place, starts again. It returns the
// exit code.
func RunHelper(args []string) int {
	fs := flag.NewFlagSet("update-helper", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pid := fs.Int(WaitFlag[2:], 0, "")
	installer := fs.String("installer", "", "")
	sum := fs.String("sha256", "", "")
	dir := fs.String("dir", "", "")
	exe := fs.String("exe", "diskvis.exe", "")
	if err := fs.Parse(args); err != nil {
		log.Printf("update helper: %v", err)
		return 2
	}
	WaitForExit(*pid, helperWait)
	if *dir == "" || !filepath.IsAbs(*dir) || filepath.Base(*exe) != *exe {
		log.Print("update helper: bad arguments")
		return 2
	}
	err := installVerified(*installer, *sum, *dir)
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

// installVerified checks the installer against its checksum and runs it.
func installVerified(installer, sum, dir string) error {
	var want [32]byte
	b, err := hex.DecodeString(sum)
	if err != nil || len(b) != len(want) {
		return fmt.Errorf("bad checksum %q", sum)
	}
	copy(want[:], b)
	if err := VerifyFile(installer, want); err != nil {
		return err
	}
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	return runInstaller(installer, dir)
}
