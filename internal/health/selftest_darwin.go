package health

// nativeSelfTestOps has nothing natively on macOS (see the package
// comment): smartctl runs the tests. Its status only keeps smartctl off a
// disk that may be asleep (see macSelfTestGate).
func nativeSelfTestOps() selfTestOps {
	return selfTestOps{status: func(dev Device) (SelfTestStatus, error) {
		return macSelfTestGate(dev, func(dev Device) bool {
			d, _ := macDiskIdentity(dev.Path, runIoreg)
			return macDiskAwake(macCountersDevice(dev, d))
		})
	}}
}
