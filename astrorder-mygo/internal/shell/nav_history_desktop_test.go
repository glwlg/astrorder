//go:build !js

package shell

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
)

func TestSettingsWindowMouseSideButtonsUI(t *testing.T) {
	ui.TakeTurn(t)
	st := seedNavTestStore(t)
	wb := NewWorkbench(st, nil, nil)
	defer wb.Stop()
	mgr := wb.settingsWin

	wb.settingsPage.SetTab(state.SettingsTabGeneral)
	tt := ui.NewTester(mgr.viewWindow, 1080, 740)
	t.Cleanup(tt.Close)
	tt.Frame()

	wb.settingsPage.SetTab(state.SettingsTabModels)
	tt.Frame()
	wb.settingsPage.SetTab(state.SettingsTabPlugins)
	tt.Frame()

	// Mouse Back: plugins -> models -> general
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if got := wb.settingsPage.ActiveTab(); got != state.SettingsTabModels {
		t.Fatalf("settings KeyBack #1 got %q, want %q", got, state.SettingsTabModels)
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if got := wb.settingsPage.ActiveTab(); got != state.SettingsTabGeneral {
		t.Fatalf("settings KeyBack #2 got %q, want %q", got, state.SettingsTabGeneral)
	}

	// Mouse Forward: general -> models -> plugins
	tt.Key(0, ui.KeyForward)
	tt.Frame()
	if got := wb.settingsPage.ActiveTab(); got != state.SettingsTabModels {
		t.Fatalf("settings KeyForward #1 got %q, want %q", got, state.SettingsTabModels)
	}
	tt.Key(0, ui.KeyForward)
	tt.Frame()
	if got := wb.settingsPage.ActiveTab(); got != state.SettingsTabPlugins {
		t.Fatalf("settings KeyForward #2 got %q, want %q", got, state.SettingsTabPlugins)
	}
	assertCleanShellReactivity(t, tt)
}
