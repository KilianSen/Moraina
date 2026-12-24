//go:build !linux && !darwin && !windows

package dupes

import "os"

func cloneOf(*os.File) cloneInfo { return cloneInfo{} }
