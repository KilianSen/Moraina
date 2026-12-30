//go:build !windows

package health

import "context"

// runBounded runs fn in a goroutine and waits for it until ctx ends or
// selfTestNativeTimeout passes; it reports whether fn returned. A stuck
// ioctl cannot be interrupted here: its goroutine stays until the OS lets
// go.
func runBounded(ctx context.Context, fn func()) bool {
	ctx, cancel := context.WithTimeout(ctx, selfTestNativeTimeout)
	defer cancel()
	done := make(chan struct{})
	go func() {
		fn()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}
