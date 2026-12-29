package main

import (
	"context"
	"errors"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// DesktopService exposes capabilities only to the main window. The internal
// ShellService remains usable by native tray callbacks without page authority.
type DesktopService struct{ shell *ShellService }

func requireWindow(ctx context.Context, expected *application.WebviewWindow) error {
	caller, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || expected == nil || caller.ID() != expected.ID() {
		return errors.New("desktop capability is not available to this window")
	}
	return nil
}

func (d *DesktopService) callerAppWindow(ctx context.Context) (*application.WebviewWindow, error) {
	caller, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok {
		return nil, errors.New("desktop capability is not available to this window")
	}
	if d.shell.window != nil && caller.ID() == d.shell.window.ID() {
		return d.shell.window, nil
	}
	d.shell.settingsMu.Lock()
	settingsWin := d.shell.settingsWindow
	d.shell.settingsMu.Unlock()
	if settingsWin != nil && caller.ID() == settingsWin.ID() {
		return settingsWin, nil
	}
	if popupWin, ok := d.shell.lookupPopupWindow(caller.ID()); ok {
		return popupWin, nil
	}
	return nil, errors.New("desktop capability is not available to this window")
}

func (d *DesktopService) requireAppWindow(ctx context.Context) error {
	_, err := d.callerAppWindow(ctx)
	return err
}

func (d *DesktopService) Info(ctx context.Context) (ShellInfo, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return ShellInfo{}, err
	}
	return d.shell.Info(), nil
}
func (d *DesktopService) Status(ctx context.Context) (map[string]any, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return nil, err
	}
	return d.shell.Status()
}
func (d *DesktopService) Run(ctx context.Context, target, action string) (map[string]any, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return nil, err
	}
	return d.shell.Run(target, action)
}
func (d *DesktopService) GetStartupSettings(ctx context.Context) (StartupSettings, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return StartupSettings{}, err
	}
	return d.shell.GetStartupSettings()
}
func (d *DesktopService) SetStartupEnabled(ctx context.Context, enabled bool) (StartupSettings, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return StartupSettings{}, err
	}
	return d.shell.SetStartupEnabled(enabled)
}
func (d *DesktopService) SetClipboardFiles(ctx context.Context, paths []string) (bool, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return false, err
	}
	return d.shell.SetClipboardFiles(paths)
}
func (d *DesktopService) Notify(ctx context.Context, title, body, path string) (bool, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return false, err
	}
	return d.shell.Notify(title, body, path)
}
func (d *DesktopService) OpenSettings(ctx context.Context, tab string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	return d.shell.OpenSettings(tab)
}
func (d *DesktopService) OpenPopupWindow(ctx context.Context, key, path, title string, width, height int) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	return d.shell.OpenPopupWindow(key, path, title, width, height)
}
func (d *DesktopService) FocusMain(ctx context.Context, path string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	return d.shell.FocusMain(path)
}
func (d *DesktopService) Minimize(ctx context.Context) error {
	win, err := d.callerAppWindow(ctx)
	if err != nil {
		return err
	}
	win.Minimise()
	return nil
}
func (d *DesktopService) Maximize(ctx context.Context) (bool, error) {
	win, err := d.callerAppWindow(ctx)
	if err != nil {
		return false, err
	}
	win.ToggleMaximise()
	return win.IsMaximised(), nil
}
func (d *DesktopService) Close(ctx context.Context) error {
	win, err := d.callerAppWindow(ctx)
	if err != nil {
		return err
	}
	if win == d.shell.window {
		d.shell.Close()
		return nil
	}
	d.shell.settingsMu.Lock()
	settingsWin := d.shell.settingsWindow
	d.shell.settingsMu.Unlock()
	if win == settingsWin {
		win.Hide()
		return nil
	}
	d.shell.removePopupWindow(win)
	if d.shell.webAI != nil {
		d.shell.webAI.hideForHost(win)
	}
	win.Close()
	return nil
}
func (d *DesktopService) IsMaximized(ctx context.Context) (bool, error) {
	win, err := d.callerAppWindow(ctx)
	if err != nil {
		return false, err
	}
	return win.IsMaximised(), nil
}
func (d *DesktopService) IsForeground(ctx context.Context) (bool, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return false, err
	}
	return d.shell.IsForeground(), nil
}
func (d *DesktopService) OpenDirectoryDialog(ctx context.Context, path string) (string, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return "", err
	}
	return d.shell.OpenDirectoryDialog(path)
}
func (d *DesktopService) OpenFileDialog(ctx context.Context, path string) (string, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return "", err
	}
	return d.shell.OpenFileDialog(path)
}
func (d *DesktopService) OpenExternal(ctx context.Context, url string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	return d.shell.OpenExternal(url)
}
func (d *DesktopService) ShowEmbeddedPage(ctx context.Context, address string, bounds StatisticsBounds, refresh bool) error {
	if err := requireWindow(ctx, d.shell.window); err != nil {
		return err
	}
	return d.shell.statistics.show(address, bounds, refresh)
}
func (d *DesktopService) HideEmbeddedPage(ctx context.Context) error {
	if err := requireWindow(ctx, d.shell.window); err != nil {
		return err
	}
	d.shell.statistics.hide()
	return nil
}
func (d *DesktopService) ShowStatistics(ctx context.Context, address string, bounds StatisticsBounds, refresh bool) error {
	return d.ShowEmbeddedPage(ctx, address, bounds, refresh)
}
func (d *DesktopService) HideStatistics(ctx context.Context) error {
	return d.HideEmbeddedPage(ctx)
}
func (d *DesktopService) ShowWebAI(ctx context.Context, slot, address string, bounds StatisticsBounds, refresh bool) error {
	win, err := d.callerAppWindow(ctx)
	if err != nil {
		return err
	}
	if d.shell.webAI == nil {
		return errors.New("Web AI 视图服务尚未初始化")
	}
	return d.shell.webAI.showForWindow(win, slot, address, bounds, refresh)
}
func (d *DesktopService) HideWebAI(ctx context.Context, slot string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.webAI != nil {
		d.shell.webAI.hide(slot)
	}
	return nil
}
func (d *DesktopService) NavigateWebAI(ctx context.Context, slot, address string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.webAI == nil {
		return errors.New("Web AI 视图服务尚未初始化")
	}
	return d.shell.webAI.navigate(slot, address)
}
func (d *DesktopService) FocusWebAI(ctx context.Context, slot string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.webAI != nil {
		d.shell.webAI.focus(slot)
	}
	return nil
}
func (d *DesktopService) ExtractWebAI(ctx context.Context, slot string) (ClipboardPayload, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return ClipboardPayload{}, err
	}
	if d.shell.webAI == nil {
		return ClipboardPayload{}, errors.New("Web AI 视图服务尚未初始化")
	}
	return d.shell.webAI.extractActive(slot)
}
func (d *DesktopService) SetWebAIZoom(ctx context.Context, slot string, factor float64) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.webAI == nil {
		return errors.New("Web AI 视图服务尚未初始化")
	}
	return d.shell.webAI.setZoom(slot, factor)
}
func (d *DesktopService) WebAIGoBack(ctx context.Context, slot string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.webAI == nil {
		return errors.New("Web AI 视图服务尚未初始化")
	}
	return d.shell.webAI.goBack(slot)
}
func (d *DesktopService) WebAIGoForward(ctx context.Context, slot string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.webAI == nil {
		return errors.New("Web AI 视图服务尚未初始化")
	}
	return d.shell.webAI.goForward(slot)
}
func (d *DesktopService) SetWebAITheme(ctx context.Context, theme string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.webAI != nil {
		d.shell.webAI.setTheme(theme)
	}
	return nil
}
func (d *DesktopService) SyncWebAITargets(ctx context.Context, targets []WebAITargetSession) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.webAI != nil {
		d.shell.webAI.syncTargets(targets)
	}
	return nil
}
func (d *DesktopService) AskWebAI(ctx context.Context, slot, prompt string, autoSubmit bool) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.webAI == nil {
		return errors.New("Web AI 视图服务尚未初始化")
	}
	return d.shell.webAI.ask(slot, prompt, autoSubmit)
}
func (d *DesktopService) ReadClipboard(ctx context.Context) (ClipboardPayload, error) {
	win, err := d.callerAppWindow(ctx)
	if err != nil {
		return ClipboardPayload{}, err
	}
	return readOSClipboard(uintptr(win.NativeWindow()))
}
func (d *DesktopService) OpenPreview(ctx context.Context, payload PreviewPayload) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	return d.shell.preview.open(payload)
}
func (d *DesktopService) ShowMeetingCapsule(ctx context.Context, state MeetingCapsuleState) error {
	if err := requireWindow(ctx, d.shell.window); err != nil {
		return err
	}
	if d.shell.meetingCapsule == nil {
		return errors.New("meeting capsule service not available")
	}
	return d.shell.meetingCapsule.show(state)
}
func (d *DesktopService) UpdateMeetingCapsule(ctx context.Context, state MeetingCapsuleState) error {
	if err := requireWindow(ctx, d.shell.window); err != nil {
		return err
	}
	if d.shell.meetingCapsule == nil {
		return errors.New("meeting capsule service not available")
	}
	return d.shell.meetingCapsule.update(state)
}
func (d *DesktopService) HideMeetingCapsule(ctx context.Context) error {
	if err := requireWindow(ctx, d.shell.window); err != nil {
		return err
	}
	if d.shell.meetingCapsule != nil {
		d.shell.meetingCapsule.hide()
	}
	return nil
}
func (d *DesktopService) SetMeetingRecordingHotkey(ctx context.Context, spec string) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.meetingHotkey != nil {
		d.shell.meetingHotkey.SetSpec(spec)
	}
	return nil
}
func (d *DesktopService) ShowNoosphereAvatar(ctx context.Context) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.noosphereAvatar == nil {
		return errors.New("noosphere avatar service not available")
	}
	return d.shell.noosphereAvatar.show()
}
func (d *DesktopService) HideNoosphereAvatar(ctx context.Context) error {
	if err := d.requireAppWindow(ctx); err != nil {
		return err
	}
	if d.shell.noosphereAvatar != nil {
		d.shell.noosphereAvatar.hide()
	}
	return nil
}
func (d *DesktopService) ToggleNoosphereAvatar(ctx context.Context) (bool, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return false, err
	}
	if d.shell.noosphereAvatar == nil {
		return false, errors.New("noosphere avatar service not available")
	}
	return d.shell.noosphereAvatar.toggle()
}
func (d *DesktopService) NoosphereAvatarVisible(ctx context.Context) (bool, error) {
	if err := d.requireAppWindow(ctx); err != nil {
		return false, err
	}
	if d.shell.noosphereAvatar == nil {
		return false, nil
	}
	return d.shell.noosphereAvatar.isVisible(), nil
}
func (d *DesktopService) ReportReady(ctx context.Context) error {
	if err := requireWindow(ctx, d.shell.window); err != nil {
		return err
	}
	return d.shell.ReportReady()
}
