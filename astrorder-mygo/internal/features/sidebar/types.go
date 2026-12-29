// Package sidebar implements the Braun ET66 far-left navigation rail,
// collapsible session/project sidebar, inline rename dialog, and project appearance modal.
package sidebar

import (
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
	OnFocusSearch       func()
	OnRefresh           func()
	IsMeetingRecording  func() bool
	IsGroupsBusy        func() bool
	RenderPeekContent   func(c *ui.Context)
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

func braunPopoverMenuOptions(p theme.Palette) ui.PopoverMenuOptions {
	shadow := ui.RGBA(18, 19, 24, 0.16)
	if p.Dark {
		shadow = ui.RGBA(0, 0, 0, 0.52)
	}
	return ui.PopoverMenuOptions{
		Panel: func(panel ui.Element) {
			panel.Background(p.CardBg).
				Border(1, p.BorderStrong).
				Radius(10).
				Padding(4).
				NoShadow().
				Shadow(0, 12, 28, -4, shadow)
		},
		Item: func(item ui.Element) {
			item.Padding(6, 10).Radius(6).FontSize(12.5)
		},
	}
}

func braunPopoverMenuButtonOptions(p theme.Palette) ui.PopoverMenuButtonOptions {
	opts := braunPopoverMenuOptions(p)
	return ui.PopoverMenuButtonOptions{
		At:    ui.AnchorBottomEnd,
		Self:  ui.AnchorTopEnd,
		Panel: opts.Panel,
		Item:  opts.Item,
	}
}
