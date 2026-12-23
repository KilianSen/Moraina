// Package volumes lists the drives and mount points a user may want to scan.
package volumes

// Volume is a drive (Windows) or mount point (macOS, Linux).
type Volume struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	FS    string `json:"fs"`
	Total int64  `json:"total"`
	Free  int64  `json:"free"`
}
