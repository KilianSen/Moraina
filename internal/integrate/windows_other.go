//go:build !windows

package integrate

// newWindows is only available on Windows: the registry cannot be faked
// elsewhere.
func newWindows(App, string) backend { return none{} }
