//go:build !windows

package desktopcontrol

func hostEscMonitorSupported() bool { return false }

func sampleHostEscapeKey() (down bool, pressedSinceLast bool) {
	return false, false
}

func releaseHostInputAfterAbort() {}
