package shell

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/settings"
	"astrorder.dev/mygo/internal/theme"
)

// ShellPrefs captures locally persisted desktop/web shell appearance, notification,
// and cached shortcut preferences so cold starts never flash the wrong theme or
// lose user overrides before backend hydration finishes.
type ShellPrefs struct {
	ThemeMode     string            `json:"theme_mode,omitempty"` // "system" | "light" | "dark"
	OLEDBlack     bool              `json:"oled_black,omitempty"`
	AccentPreset  string            `json:"accent_preset,omitempty"` // "braun-orange" | ...
	DesktopNotify *bool             `json:"desktop_notify,omitempty"`
	Shortcuts     map[string]string `json:"shortcuts,omitempty"`
}

var (
	shellPrefsPathMu       sync.RWMutex
	shellPrefsPathOverride string
	shellPrefsIOMu         sync.Mutex
)

// SetShellPrefsPathForTest overrides the shell preferences file path for isolated tests
// and returns a restore function.
func SetShellPrefsPathForTest(path string) (restore func()) {
	shellPrefsPathMu.Lock()
	prev := shellPrefsPathOverride
	shellPrefsPathOverride = path
	shellPrefsPathMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			shellPrefsPathMu.Lock()
			shellPrefsPathOverride = prev
			shellPrefsPathMu.Unlock()
		})
	}
}

func getShellPrefsPathOverride() string {
	shellPrefsPathMu.RLock()
	p := shellPrefsPathOverride
	shellPrefsPathMu.RUnlock()
	return p
}

// EnableShellPrefsPersistence toggles disk/localStorage persistence for ShellPrefs.
// Defaults to false in NewWorkbench so headless tests never touch user config dirs.
func (w *Workbench) EnableShellPrefsPersistence(enabled bool) {
	if w == nil {
		return
	}
	w.shellPrefsEnabled.Store(enabled)
}

// SnapshotShellPrefs returns a detached snapshot of the Workbench's persistable shell preferences.
func (w *Workbench) SnapshotShellPrefs() ShellPrefs {
	var prefs ShellPrefs
	if w == nil {
		return prefs
	}
	w.mu.Lock()
	mode := settings.NormalizeThemeMode(w.themeMode)
	oled := w.oledBlack
	accent := theme.NormalizeAccentPreset(w.accentPreset)
	notify := w.desktopNotify
	var sc map[string]string
	if len(w.shortcutBindings) > 0 {
		sc = make(map[string]string, len(w.shortcutBindings))
		for k, v := range w.shortcutBindings {
			sc[k] = v
		}
	}
	w.mu.Unlock()

	prefs.ThemeMode = mode
	prefs.OLEDBlack = oled
	prefs.AccentPreset = accent
	prefs.DesktopNotify = &notify
	prefs.Shortcuts = sc
	return prefs
}

// LoadShellPrefs loads locally persisted ShellPrefs (when persistence is enabled)
// and applies theme mode, OLED black, accent preset, desktop notifications, and cached shortcuts.
func (w *Workbench) LoadShellPrefs() error {
	if w == nil || !w.shellPrefsEnabled.Load() {
		return nil
	}
	shellPrefsIOMu.Lock()
	prefs, found, err := loadShellPrefsPlatform()
	shellPrefsIOMu.Unlock()
	if err != nil || !found {
		return err
	}

	w.applyLoadedShellPrefs(prefs)
	return nil
}

func (w *Workbench) applyLoadedShellPrefs(prefs ShellPrefs) {
	if w == nil {
		return
	}
	mode := settings.NormalizeThemeMode(prefs.ThemeMode)
	oled := prefs.OLEDBlack
	accent := theme.NormalizeAccentPreset(prefs.AccentPreset)
	notify := true
	if prefs.DesktopNotify != nil {
		notify = *prefs.DesktopNotify
	}

	w.mu.Lock()
	w.themeMode = mode
	w.userThemeSet = mode != "system"
	w.oledBlack = oled
	w.accentPreset = accent
	w.desktopNotify = notify
	w.mu.Unlock()

	theme.SetAppearance(oled, accent)
	w.applyThemeModeToStoreAndOS(mode)

	if w.settingsPage != nil {
		w.settingsPage.SyncAppearance(settings.AppearanceState{
			ThemeMode:    mode,
			OLEDBlack:    oled,
			AccentPreset: accent,
		})
		w.settingsPage.SyncDesktopNotify(notify)
	}
	if len(prefs.Shortcuts) > 0 {
		w.ApplyShortcutBindings(prefs.Shortcuts, false)
		if w.settingsPage != nil {
			w.settingsPage.SyncShortcutBindings(prefs.Shortcuts)
		}
	}
}

// SaveShellPrefs atomically persists the current ShellPrefs when persistence is enabled.
func (w *Workbench) SaveShellPrefs() error {
	if w == nil || !w.shellPrefsEnabled.Load() {
		return nil
	}
	prefs := w.SnapshotShellPrefs()
	shellPrefsIOMu.Lock()
	defer shellPrefsIOMu.Unlock()
	return saveShellPrefsPlatform(prefs)
}

func (w *Workbench) applyThemeModeToStoreAndOS(mode string) {
	if w == nil {
		return
	}
	norm := settings.NormalizeThemeMode(mode)
	switch norm {
	case "dark":
		if w.store != nil {
			w.store.SetDark(true)
		}
		if mygo.App.IsReady() {
			mygo.Theme.SetSource(mygo.ThemeDark)
		}
	case "light":
		if w.store != nil {
			w.store.SetDark(false)
		}
		if mygo.App.IsReady() {
			mygo.Theme.SetSource(mygo.ThemeLight)
		}
	default: // "system"
		if mygo.App.IsReady() {
			mygo.Theme.SetSource(mygo.ThemeSystem)
			if w.store != nil {
				w.store.SetDark(mygo.Theme.IsDark())
			}
		}
	}
	if w.capsule != nil {
		w.capsule.invalidate()
	}
	if w.hud != nil {
		w.hud.invalidatePlatformIfVisible()
	}
}

// Appearance returns the Workbench's current persisted appearance state.
func (w *Workbench) Appearance() settings.AppearanceState {
	if w == nil {
		return settings.AppearanceState{ThemeMode: "system", AccentPreset: theme.AccentPresetDefault}
	}
	w.mu.Lock()
	a := settings.AppearanceState{
		ThemeMode:    settings.NormalizeThemeMode(w.themeMode),
		OLEDBlack:    w.oledBlack,
		AccentPreset: theme.NormalizeAccentPreset(w.accentPreset),
	}
	w.mu.Unlock()
	return a
}

// SetAppearance updates theme mode ("system"|"light"|"dark"), OLED pure black, and
// accent preset, synchronizes all windows & OS theme source, and persists both locally
// and to backend configs["client:appearance"].
func (w *Workbench) SetAppearance(next settings.AppearanceState) {
	if w == nil {
		return
	}
	w.appearanceSeq.Add(1)
	w.applyAppearance(next, true)
}

func (w *Workbench) applyAppearance(next settings.AppearanceState, persist bool) {
	norm := settings.AppearanceState{
		ThemeMode:    settings.NormalizeThemeMode(next.ThemeMode),
		OLEDBlack:    next.OLEDBlack,
		AccentPreset: theme.NormalizeAccentPreset(next.AccentPreset),
	}

	w.mu.Lock()
	w.themeMode = norm.ThemeMode
	w.userThemeSet = norm.ThemeMode != "system"
	w.oledBlack = norm.OLEDBlack
	w.accentPreset = norm.AccentPreset
	notify := w.desktopNotify
	w.mu.Unlock()

	theme.SetAppearance(norm.OLEDBlack, norm.AccentPreset)
	w.applyThemeModeToStoreAndOS(norm.ThemeMode)

	if w.settingsPage != nil {
		w.settingsPage.SyncAppearance(norm)
	}
	w.localRev().Notify()
	if persist {
		_ = w.SaveShellPrefs()
		w.persistAppearanceBackendAsync(norm, notify)
	}
}

// DesktopNotifyEnabled reports whether native desktop notifications are enabled.
func (w *Workbench) DesktopNotifyEnabled() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	v := w.desktopNotify
	w.mu.Unlock()
	return v
}

// SetDesktopNotifyEnabled updates and persists the native desktop notification preference.
func (w *Workbench) SetDesktopNotifyEnabled(enabled bool) {
	if w == nil {
		return
	}
	w.appearanceSeq.Add(1)
	w.mu.Lock()
	w.desktopNotify = enabled
	appear := settings.AppearanceState{
		ThemeMode:    settings.NormalizeThemeMode(w.themeMode),
		OLEDBlack:    w.oledBlack,
		AccentPreset: theme.NormalizeAccentPreset(w.accentPreset),
	}
	w.mu.Unlock()

	if w.settingsPage != nil {
		w.settingsPage.SyncDesktopNotify(enabled)
	}
	_ = w.SaveShellPrefs()
	w.persistAppearanceBackendAsync(appear, enabled)
}

func (w *Workbench) persistAppearanceBackendAsync(a settings.AppearanceState, desktopNotify bool) {
	if w == nil || w.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = w.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
			Configs: map[string]map[string]any{
				"client:appearance": {
					"theme_mode":     a.ThemeMode,
					"oled_black":     a.OLEDBlack,
					"accent_preset":  a.AccentPreset,
					"desktop_notify": desktopNotify,
				},
			},
		})
	}()
}

func parseAppearanceConfig(configs map[string]map[string]any) (a settings.AppearanceState, desktopNotify *bool, ok bool) {
	if len(configs) == 0 {
		return a, nil, false
	}
	cfg, exists := configs["client:appearance"]
	if !exists || len(cfg) == 0 {
		return a, nil, false
	}
	if rawMode, exists := cfg["theme_mode"]; exists {
		if str, isStr := rawMode.(string); isStr && strings.TrimSpace(str) != "" {
			a.ThemeMode = settings.NormalizeThemeMode(str)
			ok = true
		}
	}
	if rawOLED, exists := cfg["oled_black"]; exists {
		if b, isBool := rawOLED.(bool); isBool {
			a.OLEDBlack = b
			ok = true
		}
	}
	if rawAccent, exists := cfg["accent_preset"]; exists {
		if str, isStr := rawAccent.(string); isStr && strings.TrimSpace(str) != "" {
			a.AccentPreset = theme.NormalizeAccentPreset(str)
			ok = true
		}
	}
	if rawNotify, exists := cfg["desktop_notify"]; exists {
		if b, isBool := rawNotify.(bool); isBool {
			cp := b
			desktopNotify = &cp
			ok = true
		}
	}
	if a.ThemeMode == "" {
		a.ThemeMode = "system"
	}
	if a.AccentPreset == "" {
		a.AccentPreset = theme.AccentPresetDefault
	}
	return a, desktopNotify, ok
}

func parseShortcutBindingsConfig(configs map[string]map[string]any) (map[string]string, bool) {
	if len(configs) == 0 {
		return nil, false
	}
	cfg, exists := configs["client:shortcuts"]
	if !exists || len(cfg) == 0 {
		return nil, false
	}
	out := make(map[string]string, len(cfg))
	for k, raw := range cfg {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if raw == nil {
			out[key] = ""
			continue
		}
		if s, ok := raw.(string); ok {
			out[key] = strings.TrimSpace(s)
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func encodeShellPrefsJSON(prefs ShellPrefs) ([]byte, error) {
	return json.MarshalIndent(prefs, "", "  ")
}

func decodeShellPrefsJSON(raw []byte) (ShellPrefs, error) {
	var prefs ShellPrefs
	err := json.Unmarshal(raw, &prefs)
	return prefs, err
}
