//go:build js

package shell

// SettingsWindowTitle is the product title used for the Settings view.
const SettingsWindowTitle = "星序 · 设置"

// settingsWindowManager is a no-op on Browser WASM so Workbench renders
// the crisp in-window RouteSettings view with its × close button returning
// to the previous route.
type settingsWindowManager struct{}

func newSettingsWindowManager(_ *Workbench) *settingsWindowManager {
	return &settingsWindowManager{}
}

func (m *settingsWindowManager) Open(_ string) bool { return false }
func (m *settingsWindowManager) IsOpen() bool       { return false }
func (m *settingsWindowManager) Hide()              {}
func (m *settingsWindowManager) Invalidate()        {}
func (m *settingsWindowManager) Close()             {}
