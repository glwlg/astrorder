// Package sidebar implements the Braun ET66 far-left navigation rail,
// collapsible session/project sidebar, inline rename dialog, and project appearance modal.
package sidebar

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Callbacks wires user actions from NavRail and Sidebar into the host workbench.
type Callbacks struct {
	OnSelectSession     func(agentID, sessionID string)
	OnPrefetchSession   func(agentID, sessionID string)
	OnQuoteSession      func(ref state.ComposerSessionRef)
	OnAddProject        func()
	OnNewSession        func(projectID string)
	OnOpenBot           func(botID string)
	OnSwitchMode        func(mode string) // "chat" | "noosphere" (legacy M1 compatibility)
	OnNavigate          func(route state.Route, subTab string)
	OnOpenPluginPage    func(pluginID, pageID, title, targetURL string)
	OnReturnChatHome    func() // triggered when clicking 会话 while already inside a chat session
	OnOpenAccountTarget func(platform, envID string)
	OnOpenSettings      func(tab string)
	OnOpenIntegration   func(item api.IntegrationItem)
	OnOpenQuickHUD      func()
	OnToggleCapsule     func()
	OnOpenPerfHUD       func()
	OnToggleTheme       func()
	OnAppProfileChange  func(mode string) // "developer" | "office"
	OnFocusSearch       func()
	OnRefresh           func()
	IsMeetingRecording  func() bool
	IsGroupsBusy        func() bool
	RenderPeekContent   func()
}

// ProjectIconOption defines one of the 6 selectable project folder icons.
type ProjectIconOption struct {
	ID    string
	Label string
}

// ProjectColorOption defines one of the 7 selectable project tint colors.
type ProjectColorOption struct {
	ID    string
	Label string
}

// ProjectIconOptions lists the 6 glass folder art icons matching theme.ProjectArtBitmap.
var ProjectIconOptions = []ProjectIconOption{
	{ID: "glass-orbit", Label: "星环"},
	{ID: "glass-prism", Label: "紫晶"},
	{ID: "glass-rocket", Label: "启航"},
	{ID: "glass-layers", Label: "叠光"},
	{ID: "glass-cube", Label: "冰方"},
	{ID: "glass-flower", Label: "绽放"},
}

// ProjectLineIconOptions lists popular Lucide/vector project icons matching theme.ProjectIconSVG.
var ProjectLineIconOptions = []ProjectIconOption{
	{ID: "rocket", Label: "火箭"},
	{ID: "coffee", Label: "咖啡"},
	{ID: "dashboard", Label: "仪表盘"},
	{ID: "package", Label: "软件包"},
	{ID: "code", Label: "代码"},
	{ID: "terminal", Label: "终端"},
	{ID: "database", Label: "数据库"},
	{ID: "globe", Label: "地球"},
}

// ProjectColorOptions lists the 7 Braun-curated project folder tint colors
// matching theme.ProjectTintColor.
var ProjectColorOptions = []ProjectColorOption{
	{ID: "orange", Label: "橙色"},
	{ID: "blue", Label: "钴蓝"},
	{ID: "emerald", Label: "翡翠"},
	{ID: "violet", Label: "紫罗兰"},
	{ID: "amber", Label: "琥珀"},
	{ID: "rose", Label: "蔷薇"},
	{ID: "slate", Label: "石板灰"},
}

func braunMenuPanelStyle(p theme.Palette) s.Attr {
	shadow := s.RGBA(18, 19, 24, 0.16)
	if p.Dark {
		shadow = s.RGBA(0, 0, 0, 0.52)
	}
	return s.Of(
		s.Background(p.CardBg),
		s.BorderWidth(1),
		s.BorderColor(p.BorderStrong),
		s.Radius(10),
		s.Padding(4),
		s.Shadow(s.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: -4, Color: shadow}),
	)
}

func braunMenuItemStyle() s.Attr {
	return s.Of(
		s.Padding(6, 10),
		s.Radius(6),
		s.FontSize(12.5),
	)
}

func braunApplyMenuStyle(m *ui.Menu, p theme.Palette) {
	if m == nil {
		return
	}
	m.Style(braunMenuPanelStyle(p))
	m.ItemStyle(braunMenuItemStyle())
}

func braunPopoverMenuButtonOptions(p theme.Palette) ui.PopoverMenuButtonOptions {
	return ui.PopoverMenuButtonOptions{
		Placement: ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4},
		Panel:     braunMenuPanelStyle(p),
		Item:      braunMenuItemStyle(),
	}
}

func modalPanelShadow(dark bool) s.BoxShadow {
	col := s.RGBA(18, 19, 24, 0.24)
	if dark {
		col = s.RGBA(0, 0, 0, 0.62)
	}
	return s.BoxShadow{X: 0, Y: 20, Blur: 44, Spread: -8, Color: col}
}

func uiTimeNow(c *ui.Context) time.Time {
	if c != nil {
		if now := c.Now(); !now.IsZero() {
			return now
		}
	}
	return time.Now()
}

// renderBraunDialog binds a struct/mutex-backed modal open flag to MyGo 1.0's
// retained ui.DialogBase. It synchronizes both directions:
//   - Programmatic/goroutine opens & closes via rev.Bump / rev.Notify update openSig on the UI thread.
//   - Backdrop click or Escape sets openSig=false; if canDismiss() returns false (e.g. submitting),
//     dismissal is refused by restoring openSig=true, otherwise onDismiss() runs and bumps rev.
func renderBraunDialog(
	rev *state.LocalRev,
	isOpen func() bool,
	canDismiss func() bool,
	onDismiss func(),
	body func(backdrop, panel ui.Element),
) {
	openSig := ui.NewSignal(isOpen()).OwnedWrite()
	ui.Watch(rev.Get, func(_, _ uint64) {
		want := isOpen()
		if openSig.Peek() != want {
			openSig.Set(want)
		}
	})
	ui.Watch(openSig.Get, func(cur, prev bool) {
		if !cur && prev && isOpen() {
			if canDismiss != nil && !canDismiss() {
				openSig.Set(true)
				return
			}
			if onDismiss != nil {
				onDismiss()
			}
			if rev != nil {
				rev.Bump()
			}
		}
	})
	ui.DialogBase(openSig, body)
}

// syncTextSignal creates a UI-thread *ui.Signal[string] backed by a mutex-guarded
// struct string field and epoch counter. When programmatic/async code mutates the
// field and increments epoch + notifies rev, the signal updates on the UI thread;
// user typing updates the signal directly (and writes back via OnChange without
// bumping epoch) so TextInput never loses focus or caret position.
func syncTextSignal(rev *state.LocalRev, read func() (val string, epoch uint64)) *ui.Signal[string] {
	initVal, lastEpoch := read()
	sig := ui.NewSignal(initVal).OwnedWrite()
	ui.Watch(rev.Get, func(_, _ uint64) {
		val, ep := read()
		if ep != lastEpoch {
			lastEpoch = ep
			if sig.Peek() != val {
				sig.Set(val)
			}
		}
	})
	return sig
}
