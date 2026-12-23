//go:build !windows && !linux && !darwin

package drive

func query(string) (Info, error) {
	return Info{Kind: KindUnknown}, ErrUnsupported
}
