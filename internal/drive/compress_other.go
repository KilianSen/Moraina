//go:build !windows

package drive

func volumeCompression(string) (fs string, flags uint32, cluster int64, known bool) {
	return "", 0, 0, false
}
