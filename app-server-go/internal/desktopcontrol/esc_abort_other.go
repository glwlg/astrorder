//go:build !windows

package desktopcontrol

func hostEscMonitorSupported() bool { return false }

func sampleHostEscapeKey() (down bool, pressedSinceLast bool) {
	return false, false
}

func releaseHostInputAfterAbort() {}

func startHostTakeoverHook(_ func(kind string, x, y int32)) (func(), bool) {
	return func() {}, false
}
