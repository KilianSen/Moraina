package drive

// maxCompressCluster is the largest cluster NTFS compression works with.
const maxCompressCluster = 4096

// NTFSCompression tells whether NTFS compression (compact /c) works on
// the volume path is on: NTFS that reports FILE_FILE_COMPRESSION, with
// clusters of at most 4 KiB. ReFS (Dev Drives), exFAT, FAT32 and NTFS with
// larger clusters cannot compress. known is false when that could not be
// asked (and always off Windows).
func NTFSCompression(path string) (ok, known bool) {
	fs, flags, cluster, known := volumeCompression(path)
	if !known {
		return false, false
	}
	return compressible(fs, flags, cluster), true
}

// fileFileCompression is FILE_FILE_COMPRESSION of GetVolumeInformation's
// flags.
const fileFileCompression = 0x10

func compressible(fs string, flags uint32, cluster int64) bool {
	return fs == "NTFS" && flags&fileFileCompression != 0 && cluster > 0 && cluster <= maxCompressCluster
}
