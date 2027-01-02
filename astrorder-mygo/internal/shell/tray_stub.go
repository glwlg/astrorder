//go:build js

package shell

// DesktopOptions controls opt-in OS desktop integration features (no-op on Browser WASM).
type DesktopOptions struct {
	EnableTray    bool
	EnableHotkeys bool
}

type desktopTrayManager struct{}

func newDesktopTrayManager(_ *Workbench) *desktopTrayManager              { return &desktopTrayManager{} }
func (*desktopTrayManager) Setup(_ DesktopOptions)                        {}
func (*desktopTrayManager) Close()                                        {}
func (*desktopTrayManager) TriggerDaemonUpdate()                          {}
func (*desktopTrayManager) ReloadHotkeys(_, _ string) map[string]error    { return nil }
func (*desktopTrayManager) IsActionGloballyRegistered(_ string) bool      { return false }
