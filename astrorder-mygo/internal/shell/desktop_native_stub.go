//go:build js

package shell

type desktopNativeHooks struct{}

func (*Workbench) setupDesktopNativeHooks()     {}
func (*Workbench) closeDesktopNativeHooks()     {}
func (*Workbench) SyncRecordingPowerLock(_ bool) {}
