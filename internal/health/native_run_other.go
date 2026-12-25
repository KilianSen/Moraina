//go:build !windows

package health

// runNative reads dev in a goroutine and sends the result on ch. The
// returned stop does nothing here: a stuck sysfs read or ioctl cannot be
// interrupted, and its goroutine stays until the OS lets go.
func runNative(dev Device, ch chan<- Health) (stop func()) {
	go func() { ch <- readNative(dev) }()
	return func() {}
}
