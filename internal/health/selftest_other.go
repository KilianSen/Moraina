//go:build !windows && !linux

package health

// nativeSelfTestOps has nothing natively on macOS and the BSDs (see the
// package comment): smartctl runs the tests.
func nativeSelfTestOps() selfTestOps { return selfTestOps{} }
