//go:build !windows && !linux && !darwin

package health

// nativeSelfTestOps has nothing natively on the BSDs: smartctl runs the
// tests.
func nativeSelfTestOps() selfTestOps { return selfTestOps{} }
