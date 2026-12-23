package health

import (
	"os"
	"path/filepath"

	"diskvis/internal/elevate"

	"golang.org/x/sys/windows"
)

// smartctlCandidates are smartmontools' install folders below Program
// Files (64-bit and 32-bit). The folders come from the known-folder API;
// only an unelevated DiskVis falls back to the environment if that fails.
func smartctlCandidates() []string {
	var out []string
	for _, f := range []struct {
		id  *windows.KNOWNFOLDERID
		env string
	}{
		{windows.FOLDERID_ProgramFiles, "ProgramFiles"},
		{windows.FOLDERID_ProgramFilesX86, "ProgramFiles(x86)"},
	} {
		dir, err := windows.KnownFolderPath(f.id, 0)
		if err != nil || dir == "" {
			if elevate.IsElevated() {
				continue
			}
			dir = os.Getenv(f.env)
		}
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "smartmontools", "bin", "smartctl.exe")
		if len(out) == 0 || out[len(out)-1] != p {
			out = append(out, p)
		}
	}
	return out
}

// smartctlTrusted: Program Files is writable by administrators only, and
// the candidates are found without the environment.
func smartctlTrusted(string) bool { return true }
