package desktopcontrol

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/pluginhost"
	"astrorder.dev/app-server/internal/store"
)

//go:embed SKILL.md
var desktopControlSkillMD string

const (
	// PluginID is the canonical extension ID for the builtin Desktop Control plugin.
	PluginID = "desktop-control"

	maxExtBodyBytes = 1 << 20
)

var (
	_ pluginhost.BuiltinPlugin        = (*Service)(nil)
	_ pluginhost.BuiltinSkillProvider = (*Service)(nil)
	_ pluginhost.BuiltinLifecycle     = (*Service)(nil)
)

// Options configures the desktop-control builtin plugin service.
type Options struct {
	// ReadConfig loads persisted plugin KV values (typically backed by pluginhost.Manager.GetConfig).
	ReadConfig func(ctx context.Context) (map[string]any, error)
	// Driver optionally injects a custom Driver (e.g. fake driver in unit tests).
	// When nil, the platform default driver is selected (Windows-MCP on Windows, stub on other OSes).
	Driver Driver
	// Store enables multimodal visual state-guard and visual_check via the configured System One decision model.
	Store *store.Store
	// EventPublisher optionally broadcasts transient desktop_control.overlay_yield events
	// so full-screen always-on-top overlays (e.g. Noosphere Avatar) auto-hide during control.
	EventPublisher EventPublisher
	// ShouldYield optionally gates overlay yield (e.g. only when Noosphere Avatar plugin is enabled).
	ShouldYield func(ctx context.Context) bool
	// IsStewardBusy reports whether a Steward voice turn is currently running so multi-step
	// desktop control holds yield cleanly across Agent thinking pauses without flickering.
	IsStewardBusy func() bool
	// ControlAvatarDisplay handles the "avatar_display" capability (fullscreen | mini | hidden | status).
	ControlAvatarDisplay func(ctx context.Context, mode, corner string, keepVoice *bool, reason string) (map[string]any, error)
	HTTPClient           *http.Client
	Logger               *slog.Logger
}

// Service implements Astrorder's platform-abstracted Desktop Control builtin plugin.
type Service struct {
	readConfigFn         func(ctx context.Context) (map[string]any, error)
	driver               Driver
	store                *store.Store
	eventPub             EventPublisher
	overlayYield         *overlayYieldCoordinator
	escAbort             *escAbortMonitor
	snapIndex            *SnapshotIndex
	controlAvatarDisplay func(ctx context.Context, mode, corner string, keepVoice *bool, reason string) (map[string]any, error)
	httpClient           *http.Client
	logger               *slog.Logger
}

// NewService creates a new Desktop Control plugin service.
func NewService(opts Options) *Service {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	svc := &Service{
		readConfigFn:         opts.ReadConfig,
		store:                opts.Store,
		eventPub:             opts.EventPublisher,
		snapIndex:            newSnapshotIndex(),
		controlAvatarDisplay: opts.ControlAvatarDisplay,
		httpClient:           opts.HTTPClient,
		logger:               logger,
	}
	if opts.EventPublisher != nil {
		svc.overlayYield = newOverlayYieldCoordinator(opts.EventPublisher, opts.ShouldYield, opts.IsStewardBusy, overlayYieldConfig{})
	}
	if opts.Driver != nil {
		svc.driver = opts.Driver
	} else {
		svc.driver = newPlatformDriver(svc.EffectiveConfig)
	}
	svc.escAbort = newEscAbortMonitor(escAbortConfig{}, svc.handleUserAbort)
	return svc
}

func (s *Service) handleUserAbort(ctx context.Context, reason string, cooldown time.Duration) {
	if s.logger != nil {
		s.logger.Warn("desktop control aborted by user emergency stop", "reason", reason, "cooldown_sec", int(cooldown.Seconds()))
	}
	// Terminate any active driver subprocess immediately so ongoing drags/batches halt instantly.
	if s.driver != nil {
		_ = s.driver.Close(ctx)
	}
	releaseHostInputAfterAbort()
	if s.overlayYield != nil {
		s.overlayYield.ReleaseNow(ctx, "user_aborted")
	}
	if s.eventPub != nil {
		cdSec := int(cooldown.Seconds())
		msg := fmt.Sprintf("检测到双击 Esc，已立即中止桌面操控并暂停交互 %d 秒", cdSec)
		if reason == "user_takeover" {
			msg = fmt.Sprintf("检测到你移动鼠标或按键，已自动让出控制权并暂停自动化 %d 秒", cdSec)
		}
		_ = s.eventPub.Publish(ctx, EventUserAborted, map[string]any{
			"plugin_id":    PluginID,
			"reason":       reason,
			"trigger":      reason,
			"cooldown_sec": cdSec,
			"message":      msg,
		})
	}
}

// SetAvatarDisplayController wires late-initialized concierge display control & steward busy hooks.
func (s *Service) SetAvatarDisplayController(
	controlFn func(ctx context.Context, mode, corner string, keepVoice *bool, reason string) (map[string]any, error),
	isStewardBusy func() bool,
) {
	if s == nil {
		return
	}
	s.controlAvatarDisplay = controlFn
	if s.overlayYield != nil && isStewardBusy != nil {
		s.overlayYield.mu.Lock()
		s.overlayYield.isStewardBusy = isStewardBusy
		s.overlayYield.mu.Unlock()
	}
}

// NotifyExplicitOverlayMode cancels pending temporary yield auto-restore when the Agent
// or user explicitly chose the avatar's display mode ("fullscreen", "mini", or "hidden").
func (s *Service) NotifyExplicitOverlayMode(mode string) {
	if s == nil || s.overlayYield == nil {
		return
	}
	s.overlayYield.NotifyExplicitOverlayMode(mode)
}

// EffectiveConfig returns the normalized plugin Config from persisted KV values.
func (s *Service) EffectiveConfig(ctx context.Context) Config {
	if s.readConfigFn == nil {
		return DefaultConfig()
	}
	values, err := s.readConfigFn(ctx)
	if err != nil {
		return DefaultConfig()
	}
	return ParseConfig(values)
}

// Skills returns the embedded astrorder-desktop-control SKILL.md when the plugin is enabled.
func (s *Service) Skills() []pluginhost.PluginSkillEntry {
	return []pluginhost.PluginSkillEntry{
		{
			PluginID:    PluginID,
			Name:        "astrorder-desktop-control",
			DisplayName: "电脑控制（桌面 GUI 自动化）",
			Description: "通过星序查看宿主机桌面屏幕、窗口列表、UI 控件树并操控原生桌面应用（优先使用 Cua Driver 后台静默驱动，兼容 Windows-MCP 回退，支持 Windows / macOS / Linux）",
			Content:     desktopControlSkillMD,
		},
	}
}

// Manifest returns the declarative extension manifest for the Desktop Control builtin plugin.
func (s *Service) Manifest() pluginhost.Manifest {
	defaultOff := false
	minIdle := 0.0
	maxIdle := 3600.0
	stepIdle := 30.0
	minEscCD := 0.0
	maxEscCD := 300.0
	stepEscCD := 5.0

	return pluginhost.Manifest{
		SchemaVersion:  1,
		ID:             PluginID,
		Name:           "电脑控制",
		Version:        "1.1.0",
		Category:       "workspace",
		Description:    "让 Agent 通过统一抽象层查看与操控宿主机桌面应用（支持后台静默点击/拖拽/输入、窗口级截图、UI 控件树、批量步骤、快捷键与剪贴板）。默认自动优先使用原生 Cua Driver（trycua/cua，跨平台支持 Windows/macOS/Linux 且不抢鼠标/焦点），未安装时 Windows 端自动回退 Windows-MCP；全程受星序只读模式、快捷键黑名单与视觉安全护栏保护。",
		Author:         "Astrorder",
		Homepage:       "https://github.com/trycua/cua",
		Icon:           "device-desktop",
		DefaultEnabled: &defaultOff,
		Permissions: []string{
			pluginhost.PermAgentCapabilities,
			pluginhost.PermStorageKV,
			pluginhost.PermDesktopControl,
		},
		Backend: pluginhost.BackendSpec{
			Type: pluginhost.BackendTypeBuiltin,
		},
		Settings: pluginhost.SettingsSpec{
			Mode:         pluginhost.SettingsModeSchema,
			TestEndpoint: "/test-connection",
			Schema: []pluginhost.SettingField{
				{
					Key:          "backend",
					Label:        "桌面驱动引擎",
					Description:  "「自动」检测到 cua-driver 时优先启用（支持 UIA 后台操作、批量步骤与跨平台），未安装时 Windows 端自动回退 Windows-MCP",
					Type:         "select",
					DefaultValue: BackendAuto,
					Options: []pluginhost.SettingOption{
						{Label: "自动（优先 Cua Driver，未装则回退 Windows-MCP）", Value: BackendAuto},
						{Label: "Cua Driver（trycua/cua · 原生跨平台）", Value: BackendCuaDriver},
						{Label: "Windows-MCP（CursorTouch · 仅 Windows）", Value: BackendWindowsMCP},
					},
				},
				{
					Key:          "foreground_policy",
					Label:        "前台切换策略（防闪屏）",
					Description:  "「自动稳态前置」UIA 控件走真后台，遇到画布/Electron 等需前台场景时一次性前置保持，避免每笔操作反复切窗闪烁；「始终前台」操作前直接前置目标窗口",
					Type:         "select",
					DefaultValue: ForegroundPolicyAutoHold,
					Options: []pluginhost.SettingOption{
						{Label: "自动稳态前置（推荐 · 零闪屏）", Value: ForegroundPolicyAutoHold},
						{Label: "始终前台（直接前置目标窗口）", Value: ForegroundPolicyAlways},
						{Label: "严格单步闪回（原版 Cua 逐笔切出并还原）", Value: ForegroundPolicyStrictBackground},
					},
				},
				{
					Key:          "mode",
					Label:        "控制模式",
					Description:  "「完整交互」允许点击、输入与快捷键；「仅观察（只读）」仅允许查看显示器、窗口列表、控件树、截屏与读取剪贴板",
					Type:         "select",
					DefaultValue: ModeInteractive,
					Options: []pluginhost.SettingOption{
						{Label: "完整交互（可操作桌面）", Value: ModeInteractive},
						{Label: "仅观察（只读，禁止输入与点击）", Value: ModeReadOnly},
					},
				},
				{
					Key:          "blocked_shortcuts",
					Label:        "禁止的快捷键组合",
					Description:  "逗号分隔的高危快捷键黑名单（忽略大小写与键序），命中时由星序安全层直接拦截",
					Type:         "string",
					Placeholder:  DefaultBlockedShortcuts,
					DefaultValue: DefaultBlockedShortcuts,
				},
				{
					Key:          "cua_command",
					Label:        "Cua Driver 可执行路径",
					Description:  "默认自动探测 PATH、%LOCALAPPDATA%\\Programs\\Cua\\cua-driver\\bin\\cua-driver.exe 及 ~/.cua-driver；如自定义位置可填写绝对路径",
					Type:         "string",
					Placeholder:  DefaultCuaCommand,
					DefaultValue: DefaultCuaCommand,
				},
				{
					Key:          "uvx_command",
					Label:        "uvx 可执行路径（Windows-MCP 回退用）",
					Description:  "使用 Windows-MCP 引擎时自动查找 PATH 与 ~/.local/bin/uvx.exe；如自定义安装位置可填写绝对路径",
					Type:         "string",
					Placeholder:  DefaultUVXCommand,
					DefaultValue: DefaultUVXCommand,
				},
				{
					Key:          "package_spec",
					Label:        "Windows-MCP 包规格（Windows-MCP 回退用）",
					Description:  "传给 uvx 的包名或固定版本（例如 windows-mcp>=0.9.1）",
					Type:         "string",
					Placeholder:  DefaultPackageSpec,
					DefaultValue: DefaultPackageSpec,
				},
				{
					Key:          "idle_timeout_sec",
					Label:        "空闲自动回收时间（秒）",
					Description:  "超过该时长无调用时自动关闭后台桌面驱动子进程以节省内存（0 表示不自动回收）",
					Type:         "number",
					DefaultValue: DefaultIdleTimeoutSec,
					Min:          &minIdle,
					Max:          &maxIdle,
					Step:         &stepIdle,
				},
				{
					Key:          "esc_abort_cooldown_sec",
					Label:        "双击 Esc 急停退出冷却时间（秒）",
					Description:  "前台或活跃操控期间随时双击 Esc 立即中断操作并暂停 Agent 桌面交互该时长（0 表示关闭双击 Esc 监听）",
					Type:         "number",
					DefaultValue: DefaultEscAbortCooldownSec,
					Min:          &minEscCD,
					Max:          &maxEscCD,
					Step:         &stepEscCD,
				},
				{
					Key:          "takeover_enabled",
					Label:        "人机抢占自动让权（Takeover）",
					Description:  "前台自动操作期间，只要检测到用户物理移动鼠标（≥28px）、点击或敲击键盘，立即中止自动化并释放所有按住的修饰键（自动忽略驱动注入事件）",
					Type:         "boolean",
					DefaultValue: true,
				},
				{
					Key:          "takeover_cooldown_sec",
					Label:        "人机抢占后暂停时长（秒）",
					Description:  "用户抢占鼠标/键盘后暂停桌面自动化的冷却时间",
					Type:         "number",
					DefaultValue: DefaultTakeoverCooldownSec,
					Min:          &minEscCD,
					Max:          &maxEscCD,
					Step:         &stepEscCD,
				},
				{
					Key:          "high_risk_guard",
					Label:        "高危操作确定性兜底门禁",
					Description:  "硬拦截破坏性 Shell 命令；点击名称含发送/删除/支付/提交等高危按钮、按 Shift+Delete 或操作密码框时自动暂停并在屏幕标出目标等待确认",
					Type:         "boolean",
					DefaultValue: true,
				},
				{
					Key:          "confirm_on_newline_type",
					Label:        "聊天/邮件窗口换行发送确认",
					Description:  "向微信、钉钉、飞书、Telegram、Slack、邮件等窗口输入含换行符或自动回车文本前需确认，防止误发送",
					Type:         "boolean",
					DefaultValue: true,
				},
				{
					Key:          "excluded_apps",
					Label:        "截屏隐私屏蔽应用列表",
					Description:  "逗号分隔的应用名或窗口关键词；全屏截屏时自动将这些窗口区域像素级涂黑，防止密码管理器等敏感画面外传",
					Type:         "string",
					Placeholder:  DefaultExcludedApps,
					DefaultValue: DefaultExcludedApps,
				},
			},
		},
		Contributes: pluginhost.ContributesSpec{
			AgentCapabilities: []pluginhost.AgentCapabilityContribution{
				{
					ID:          "status",
					Summary:     "Inspect desktop control driver platform, backend version, running state, safety mode, and blocked shortcut policy.",
					InputSchema: map[string]any{},
				},
				{
					ID:          "displays",
					Summary:     "List connected host displays including monitor bounds, work area, resolution, primary flag, DPI, and scale.",
					InputSchema: map[string]any{},
				},
				{
					ID:      "windows",
					Summary: "List open top-level desktop windows with pid, window_id, app_name, title, bounds, and visibility (read-only).",
					InputSchema: map[string]any{
						"app":            "optional case-insensitive app name substring filter",
						"pid":            "optional process ID filter",
						"on_screen_only": "optional bool: only return currently visible on-screen windows",
					},
				},
				{
					ID:      "snapshot",
					Summary: "Capture host desktop or window accessibility UI tree with labeled interactive elements and optional screenshot.",
					InputSchema: map[string]any{
						"pid":                   "optional target process ID (window-scoped background read on cua-driver)",
						"window_id":             "optional target native window handle HWND (paired with pid)",
						"app":                   "optional target app name to resolve window in background",
						"window":                "optional window title substring filter",
						"query":                 "optional case-insensitive element filter (e.g. 'Save|OK') on cua-driver",
						"since":                 "optional snapshot_id or 'latest' for diff-only re-reads on cua-driver",
						"max_elements":          "optional int max accessibility nodes walked",
						"max_depth":             "optional int max tree depth",
						"max_image_dimension":   "optional int long-edge screenshot cap (0 = native resolution)",
						"use_vision":            "optional bool (default false): attach screenshot image",
						"use_annotation":        "optional bool (default true): draw numbered element labels on screenshot",
						"use_ui_tree":           "optional bool (default true): include interactive/scrollable UI tree text",
						"use_dom":               "optional bool (default false): extract browser DOM elements when focused on a browser",
						"display":               "optional display index list (e.g. [0] or '0,1')",
						"region":                "optional [left,top,right,bottom] rectangle in virtual-desktop pixels (takes precedence over display; saves tokens)",
						"width_reference_line":  "optional int reference grid columns",
						"height_reference_line": "optional int reference grid rows",
					},
				},
				{
					ID:      "screenshot",
					Summary: "Capture host desktop or background window screenshot image (materialized to local file path by aoa) with automatic multimodal visual_guard blocker detection.",
					InputSchema: map[string]any{
						"pid":                   "optional target process ID for background window screenshot (cua-driver)",
						"window_id":             "optional target window handle HWND (paired with pid)",
						"app":                   "optional target app name for background window screenshot",
						"window":                "optional window title substring filter",
						"max_image_dimension":   "optional int long-edge cap (0 = native 1:1 resolution)",
						"use_annotation":        "optional bool (default false): annotate UI elements",
						"display":               "optional display index list (e.g. [0] or '0,1')",
						"region":                "optional [left,top,right,bottom] rectangle in pixels",
						"width_reference_line":  "optional int reference grid columns",
						"height_reference_line": "optional int reference grid rows",
						"expected_goal":         "optional string: describe the expected goal so visual_guard checks whether it is achieved",
						"skip_visual_guard":     "optional bool (default false): skip multimodal screen guard evaluation",
					},
				},
				{
					ID:      "visual_check",
					Summary: "Run multimodal UI visual regression QA (layout overlap/crushing, text clipping, contrast/theme, blank render) and screen-blocker guard on provided screenshot path(s) or a fresh desktop screenshot.",
					InputSchema: map[string]any{
						"image_path":     "optional local screenshot path to inspect instead of capturing the live desktop",
						"image_paths":    "optional list of 1..4 local screenshot paths to inspect together",
						"context":        "optional description of the UI view or change being verified",
						"viewport_hint":  "optional viewport/theme hint (e.g. 'desktop 1440x900 light')",
						"display":        "optional display index list when capturing live desktop",
						"use_annotation": "optional bool (default false) when capturing live desktop",
					},
				},
				{
					ID:      "app",
					Summary: "Launch, switch focus to, or resize a native desktop application window.",
					InputSchema: map[string]any{
						"mode":        "action mode: launch | launch_executable | switch | resize (default launch)",
						"name":        "application or window name",
						"window_loc":  "optional [x,y] target top-left position for resize",
						"window_size": "optional [width,height] target size for resize",
						"executable":  "optional executable path for mode=launch_executable",
						"args":        "optional arguments array/string for mode=launch_executable",
						"cwd":         "optional working directory for mode=launch_executable",
					},
				},
				{
					ID:      "click",
					Summary: "Click or hover on a UI element by snapshot label (preferred) or screen coordinates [x,y].",
					InputSchema: map[string]any{
						"label":  "optional integer element label from snapshot (preferred)",
						"loc":    "optional [x,y] coordinates (accepts [x,y] or 'x,y')",
						"button": "optional mouse button: left | right | middle (default left)",
						"clicks": "optional click count: 0=hover, 1=single, 2=double (default 1)",
					},
				},
				{
					ID:      "type",
					Summary: "Type text into a UI element by label or coordinates, optionally clearing first or pressing Enter.",
					InputSchema: map[string]any{
						"text":           "required text to type",
						"label":          "optional integer element label from snapshot",
						"loc":            "optional [x,y] coordinates",
						"clear":          "optional bool: select-all and clear existing text first",
						"caret_position": "optional: start | idle | end (default idle)",
						"press_enter":    "optional bool: press Enter after typing",
					},
				},
				{
					ID:      "scroll",
					Summary: "Scroll vertically or horizontally at a UI element or screen coordinates.",
					InputSchema: map[string]any{
						"label":       "optional integer element label from snapshot",
						"loc":         "optional [x,y] coordinates",
						"type":        "optional scroll axis: vertical | horizontal (default vertical)",
						"direction":   "optional direction: up | down | left | right (default down)",
						"wheel_times": "optional integer number of scroll wheel ticks (default 1)",
					},
				},
				{
					ID:      "move",
					Summary: "Move mouse cursor or drag-and-drop to a UI element or screen coordinates.",
					InputSchema: map[string]any{
						"label":    "optional integer target element label from snapshot",
						"loc":      "optional target [x,y] coordinates",
						"drag":     "optional bool: hold left button while moving",
						"from_loc": "optional start [x,y] coordinates when drag=true",
						"duration": "optional movement duration in seconds",
					},
				},
				{
					ID:      "shortcut",
					Summary: "Press a keyboard shortcut combination (e.g. 'ctrl+c', 'alt+tab'), subject to Astrorder's blocked shortcut policy.",
					InputSchema: map[string]any{
						"shortcut": "required key combination string (e.g. 'ctrl+s', 'alt+tab')",
					},
				},
				{
					ID:      "wait",
					Summary: "Pause for a fixed duration (seconds, fractional allowed) or wait until a UI condition is met (text_exists, active_window, element_exists, element_enabled, focused_element).",
					InputSchema: map[string]any{
						"duration":    "wait duration in seconds (supports decimals e.g. 0.5; used when condition is omitted)",
						"condition":   "optional UI wait condition: text_exists | active_window | element_exists | element_enabled | focused_element",
						"text":        "optional text or element name to match for condition",
						"window_name": "optional window title for active_window condition",
						"timeout":     "optional max wait seconds for condition (default 10)",
						"interval":    "optional poll interval seconds (default 0.25)",
						"use_dom":     "optional bool: search browser DOM for condition",
					},
				},
				{
					ID:      "multi_select",
					Summary: "Select multiple UI items (files, folders, checkboxes) in a single call by snapshot labels or coordinates.",
					InputSchema: map[string]any{
						"labels":     "optional list of integer labels from snapshot (e.g. [3,5,7] or '3,5,7')",
						"locs":       "optional list of [x,y] coordinates (e.g. [[100,200],[100,240]])",
						"press_ctrl": "optional bool (default true): hold Ctrl while selecting",
					},
				},
				{
					ID:      "multi_edit",
					Summary: "Fill multiple input fields in a single call using [[label, text], ...] or [[x, y, text], ...].",
					InputSchema: map[string]any{
						"labels": "optional array of [label, text] pairs from snapshot (e.g. [[12,\"Alice\"],[14,\"alice@example.com\"]])",
						"locs":   "optional array of [x, y, text] triples",
					},
				},
				{
					ID:      "steps",
					Summary: "Execute a bounded batch (1..64) of GUI input steps (click, drag, type_text, set_value, press_key, hotkey, scroll, move_cursor) in one round-trip with optional post-batch observe; every step is checked against Astrorder's tool allowlist and blocked shortcut policy.",
					InputSchema: map[string]any{
						"steps":               "required JSON array of 1..64 steps: [{tool, args}, ...]",
						"pid":                 "optional default process ID for window-scoped steps",
						"window_id":           "optional default window HWND for window-scoped steps",
						"app":                 "optional default app name",
						"window":              "optional default window title substring",
						"delivery_mode":       "optional 'background' (default) or 'foreground'",
						"foreground_fallback": "optional bool: retry steps rejected by background input once in foreground",
						"delay_ms":            "optional int pause between steps in ms (0..2000)",
						"observe":             "optional bool or object ({include_screenshot, since, max_elements}) to read window state after batch",
					},
				},
				{
					ID:      "clipboard",
					Summary: "Read or set host system clipboard text ('set' requires interactive mode).",
					InputSchema: map[string]any{
						"mode":       "get | set (default get)",
						"text":       "text to write when mode='set'",
						"image_path": "optional absolute local image path when mode='set' on cua-driver",
						"file_path":  "optional absolute local file path when mode='set' on cua-driver",
					},
				},
				{
					ID:      "avatar_display",
					Summary: "Switch Astrorder desktop holographic avatar between fullscreen, corner mini orb, or completely hidden (with voice mic & TTS kept active), or query status.",
					InputSchema: map[string]any{
						"mode":       "fullscreen | mini | hidden | status",
						"corner":     "optional corner for mini mode: bottom_right | bottom_left | top_right | top_left",
						"keep_voice": "optional bool (default true): keep hands-free voice mic & TTS active while hidden",
						"reason":     "optional brief reason (e.g. watching video, background music)",
					},
				},
				{
					ID:      "guide",
					Summary: "Visual-only screen guidance overlay (box, circle, arrow, numbered step badge, label, answer card, or clear). Never clicks or types; allowed in read_only mode.",
					InputSchema: map[string]any{
						"marks":         "optional array of guide marks: [{kind, x, y, w, h, r, x2, y2, step_num, label, title, text, color, target, element_label}]",
						"kind":          "shorthand single mark kind: box | circle | arrow | step | label | card | clear",
						"target":        "optional semantic UI element description (e.g. '搜索框', 'Save button') auto-resolved to screen coordinates",
						"element_label": "optional UIA [N] element label from snapshot",
						"label":         "short caption displayed next to the annotation",
						"text":          "card body text when kind='card'",
						"ttl_ms":        "optional auto-fade duration in ms (1500..30000, default 8000)",
						"clear":         "optional bool: clear all screen annotations immediately",
					},
				},
				{
					ID:      "find_target",
					Summary: "Two-tier semantic UI element locator: matches local UIA tree first (0ms, zero model cost) and falls back to vision grounding when needed.",
					InputSchema: map[string]any{
						"target":   "required natural-language element description (e.g. '搜索框', '第二个结果', 'Apply button')",
						"app":      "optional target app name",
						"pid":      "optional target process ID",
						"uia_only": "optional bool: skip vision grounding fallback",
						"refresh":  "optional bool: force a fresh UIA snapshot before matching",
					},
				},
			},
		},
	}
}

// ServeExtension serves /api/v1/ext/desktop-control/status, /test-connection, /abort, and /resume.
func (s *Service) ServeExtension(w http.ResponseWriter, r *http.Request, subpath string) {
	clean := "/" + strings.Trim(strings.TrimSpace(subpath), "/")
	switch clean {
	case "/status":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		writeJSON(w, http.StatusOK, s.buildStatus(r.Context()))
	case "/test-connection":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleTestConnection(w, r)
	case "/abort":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		if s.escAbort != nil {
			s.escAbort.TriggerAbort("manual_api")
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": s.buildStatus(r.Context())})
	case "/resume":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		if s.escAbort != nil {
			s.escAbort.Resume()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": s.buildStatus(r.Context())})
	default:
		writeJSONError(w, http.StatusNotFound, "Not Found")
	}
}

// InvokeCapability executes an OS-neutral desktop control action after enforcing
// Astrorder's cross-platform safety policies (read-only mode + blocked shortcuts).
func (s *Service) InvokeCapability(ctx context.Context, capID string, payload map[string]any) (any, error) {
	action := strings.ToLower(strings.TrimSpace(capID))
	if action == "status" {
		return s.buildStatus(ctx), nil
	}
	if action == "avatar_display" {
		return s.invokeAvatarDisplay(ctx, payload)
	}
	if action == "guide" {
		return s.invokeGuide(ctx, payload)
	}
	if action == "find_target" {
		return s.ResolveTarget(ctx, payload)
	}

	// Validate action name before checking mode so typos surface clearly.
	switch action {
	case "displays", "windows", "snapshot", "screenshot", "visual_check", "app", "click", "type", "scroll", "move", "shortcut", "wait", "clipboard", "multi_select", "multi_edit", "steps":
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnknownAction, capID)
	}

	cfg := s.EffectiveConfig(ctx)
	mutating := IsMutatingAction(action, payload)
	if cfg.Mode == ModeReadOnly && mutating {
		return nil, fmt.Errorf("%w: action %q is blocked while mode=%s (switch to interactive mode in plugin settings)", ErrReadOnlyMode, action, cfg.Mode)
	}
	if action == "shortcut" {
		sc := payloadString(payload, "shortcut", "keys")
		if err := CheckBlockedShortcut(sc, cfg.BlockedShortcuts); err != nil {
			return nil, err
		}
	}
	if action == "steps" {
		if _, err := ValidateBatchSteps(payload["steps"], cfg.BlockedShortcuts); err != nil {
			return nil, err
		}
	}

	// Semantic @"target" auto-resolution for click/type when no explicit label/token/loc was supplied.
	effectivePayload := payload
	if (action == "click" || action == "type") && payloadString(payload, "target") != "" &&
		payload["label"] == nil && payloadString(payload, "element_token") == "" && payload["loc"] == nil {
		resolved, rErr := s.ResolveTarget(ctx, payload)
		if rErr != nil {
			return nil, rErr
		}
		if !resolved.Found {
			return nil, fmt.Errorf("%w: 无法在当前界面定位目标控件 %q（UIA 与视觉定位均未命中）", ErrInvalidInput, payloadString(payload, "target"))
		}
		cloned := make(map[string]any, len(payload)+3)
		for k, v := range payload {
			cloned[k] = v
		}
		if resolved.ElementToken != "" {
			cloned["element_token"] = resolved.ElementToken
		} else if resolved.Label > 0 {
			cloned["label"] = resolved.Label
		} else {
			cloned["loc"] = []int{resolved.X, resolved.Y}
		}
		effectivePayload = cloned
	}

	// Deterministic 4-tier safety gate (hard-deny destructive commands, Shift+Del, password fields,
	// high-risk buttons Send/Delete/Pay, and newline Enter in messaging windows).
	if mutating {
		verdict := EvaluateActionSafety(cfg, action, effectivePayload, s.snapIndex)
		switch verdict.Decision {
		case "deny":
			return nil, fmt.Errorf("%w: %s", ErrBlockedShortcut, verdict.Reason)
		case "confirm":
			s.publishRiskConfirmationGuide(ctx, verdict)
			if s.eventPub != nil {
				_ = s.eventPub.Publish(ctx, EventConfirmationRequired, map[string]any{
					"plugin_id":    PluginID,
					"action":       action,
					"risk_kind":    verdict.RiskKind,
					"element_name": verdict.ElementName,
					"bounds":       verdict.Bounds,
					"reason":       verdict.Reason,
				})
			}
			return nil, fmt.Errorf("%w: %s", ErrConfirmationRequired, verdict.Reason)
		}
	}

	invokeCtx := ctx
	if mutating && s.escAbort != nil {
		opCtx, releaseEsc, err := s.escAbort.BeginOperationWithConfig(ctx, cfg, action, effectivePayload)
		if err != nil {
			return nil, err
		}
		defer releaseEsc()
		invokeCtx = opCtx
	}

	if requiresOverlayYield(action, effectivePayload) && s.overlayYield != nil {
		releaseYield := s.overlayYield.Acquire(invokeCtx, action)
		defer releaseYield()
	}

	if action == "visual_check" {
		return s.invokeVisualCheck(invokeCtx, effectivePayload)
	}

	res, err := s.driver.Invoke(invokeCtx, action, effectivePayload)
	if err != nil {
		if mutating && s.escAbort != nil && s.escAbort.WasAborted() {
			st := s.escAbort.Status(cfg.EscAbortCooldownSec)
			return nil, formatAbortError(st.AbortTrigger, st.RemainingSec)
		}
		return nil, err
	}
	if action == "snapshot" && res != nil {
		RedactPasswordFields(res)
		if s.snapIndex != nil {
			s.snapIndex.Update(res)
		}
	}
	if action == "app" && res != nil && res.Data != nil && s.snapIndex != nil {
		pid, _ := coerceInt(res.Data["pid"])
		wid, _ := coerceInt(res.Data["window_id"])
		s.snapIndex.UpdateWindowContext(
			firstMapString(res.Data, "app_name", "app"),
			firstMapString(res.Data, "title", "window_title"),
			pid,
			wid,
		)
	}
	if (action == "screenshot" || action == "snapshot") && res != nil && len(res.Images) > 0 {
		s.applyConfiguredPrivacyMasks(ctx, res, effectivePayload)
	}
	if (action == "screenshot" || action == "snapshot") && res != nil && len(res.Images) > 0 && s.store != nil && !payloadBool(effectivePayload, "skip_visual_guard") {
		s.attachVisualGuard(ctx, res, payloadString(effectivePayload, "expected_goal", "goal"))
	}
	return res, nil
}

// applyConfiguredPrivacyMasks blacks out excluded sensitive applications (e.g. password managers)
// and optional private-only window masks before screenshots leave the host.
func (s *Service) applyConfiguredPrivacyMasks(ctx context.Context, res *CallResult, payload map[string]any) {
	if s == nil || res == nil || len(res.Images) == 0 || s.driver == nil {
		return
	}
	cfg := s.EffectiveConfig(ctx)
	excluded := append([]string(nil), cfg.ExcludedApps...)
	if extra := payloadString(payload, "exclude_apps"); extra != "" {
		excluded = normalizeStringList(append(excluded, parseStringList(extra)...))
	}
	privateApp := payloadString(payload, "private_app")
	privateOnly := payloadBool(payload, "private_only", "private_mask") || privateApp != ""
	// Window-scoped captures already contain only the targeted window; desktop-level captures need masking.
	if len(excluded) == 0 && !privateOnly {
		return
	}
	if !privateOnly && (payload["pid"] != nil || payload["window_id"] != nil || payloadString(payload, "app") != "") {
		return
	}
	winCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	winRes, err := s.driver.Invoke(winCtx, "windows", map[string]any{"on_screen_only": true})
	if err != nil || winRes == nil {
		return
	}
	rects := ParseWindowPrivacyRects(winRes)
	if len(rects) == 0 {
		return
	}
	var keepOnly *WindowPrivacyRect
	if privateOnly {
		targetApp := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(firstNonEmptyString(privateApp, payloadString(payload, "app"))), ".exe"))
		targetPID, _ := coerceInt(payload["pid"])
		targetWID, _ := coerceInt(payload["window_id"])
		for i := range rects {
			r := rects[i]
			if (targetWID > 0 && r.WindowID == targetWID) ||
				(targetPID > 0 && r.PID == targetPID) ||
				(targetApp != "" && strings.Contains(strings.ToLower(strings.TrimSuffix(r.AppName, ".exe")), targetApp)) {
				cp := r
				keepOnly = &cp
				break
			}
		}
	}
	ApplyPrivacyMasks(res, rects, excluded, keepOnly)
}

// TriggerAbort manually halts active desktop control (used by voice instant commands like "停止操控").
func (s *Service) TriggerAbort(reason string) {
	if s != nil && s.escAbort != nil {
		s.escAbort.TriggerAbort(firstNonEmptyString(reason, "voice_stop"))
	}
}

// ClearGuide immediately clears all active screen guidance annotations.
func (s *Service) ClearGuide(ctx context.Context) {
	if s != nil {
		_, _ = s.invokeGuide(ctx, map[string]any{"clear": true})
	}
}

// CapturePrivacyMaskedFrame captures a single privacy-masked JPEG/PNG desktop frame for
// multimodal live vision streaming (e.g. Gemini Live Duplex 1fps feed).
func (s *Service) CapturePrivacyMaskedFrame(ctx context.Context, maxDim int) ([]byte, string, error) {
	if s == nil || s.driver == nil {
		return nil, "", errors.New("desktop control driver unavailable")
	}
	if maxDim <= 0 {
		maxDim = 1280
	}
	res, err := s.driver.Invoke(ctx, "screenshot", map[string]any{
		"max_image_dimension": maxDim,
		"skip_visual_guard":   true,
	})
	if err != nil || res == nil || len(res.Images) == 0 {
		if err == nil {
			err = errors.New("empty desktop screenshot")
		}
		return nil, "", err
	}
	s.applyConfiguredPrivacyMasks(ctx, res, map[string]any{})
	raw, err := base64DecodeString(res.Images[0].DataBase64)
	if err != nil {
		return nil, "", err
	}
	return raw, firstNonEmptyString(res.Images[0].MimeType, "image/png"), nil
}

func (s *Service) attachVisualGuard(ctx context.Context, res *CallResult, expectedGoal string) {
	if s.store == nil || res == nil || len(res.Images) == 0 {
		return
	}
	first := res.Images[0]
	if strings.TrimSpace(first.DataBase64) == "" {
		return
	}
	guardCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	verdict, err := decision.EvaluateScreenGuard(guardCtx, s.store, decision.ScreenGuardRequest{
		Source: "desktop",
		Image: decision.ImageInput{
			MediaType: first.MimeType,
			DataURI:   first.DataBase64,
		},
		ExpectedGoal: expectedGoal,
		HTTPClient:   s.httpClient,
	})
	if err != nil {
		return
	}
	res.VisualGuard = verdict
}

func (s *Service) invokeAvatarDisplay(ctx context.Context, payload map[string]any) (any, error) {
	if s.controlAvatarDisplay == nil {
		return nil, errors.New("noosphere avatar display controller is not configured")
	}
	mode := payloadString(payload, "mode", "state")
	corner := payloadString(payload, "corner", "position")
	reason := payloadString(payload, "reason", "note")
	var keepVoice *bool
	if raw, ok := payload["keep_voice"]; ok && raw != nil {
		b := payloadBool(payload, "keep_voice")
		keepVoice = &b
	}
	res, err := s.controlAvatarDisplay(ctx, mode, corner, keepVoice, reason)
	if err != nil {
		return nil, err
	}
	// If Agent explicitly hid or shrank the avatar right before a subsequent desktop capture,
	// give Windows DWM a brief settle moment so the window finishes updating cleanly.
	lowerMode := strings.ToLower(strings.TrimSpace(mode))
	if lowerMode == "hidden" || lowerMode == "hide" || lowerMode == "mini" || lowerMode == "compact" {
		timer := time.NewTimer(160 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
	}
	return res, nil
}

func (s *Service) invokeVisualCheck(ctx context.Context, payload map[string]any) (any, error) {
	if s.store == nil {
		return nil, errors.New("decision model store is not configured")
	}
	paths := extractStringSlice(payload, "image_paths")
	if single := payloadString(payload, "image_path", "path"); single != "" {
		paths = append([]string{single}, paths...)
	}

	inputs := make([]decision.ImageInput, 0, 4)
	labels := make([]string, 0, 4)
	var captured *CallResult

	if len(paths) > 0 {
		for _, p := range paths {
			inputs = append(inputs, decision.ImageInput{FilePath: p})
			labels = append(labels, p)
		}
	} else {
		shotPayload := map[string]any{}
		for _, k := range []string{"display", "use_annotation", "pid", "window_id", "app", "window", "region"} {
			if v, ok := payload[k]; ok {
				shotPayload[k] = v
			}
		}
		res, err := s.driver.Invoke(ctx, "screenshot", shotPayload)
		if err != nil {
			return nil, err
		}
		captured = res
		for i, img := range res.Images {
			if strings.TrimSpace(img.DataBase64) == "" {
				continue
			}
			inputs = append(inputs, decision.ImageInput{
				MediaType: img.MimeType,
				DataURI:   img.DataBase64,
			})
			labels = append(labels, fmt.Sprintf("desktop_capture_%d", i+1))
		}
	}
	if len(inputs) == 0 {
		return nil, fmt.Errorf("%w: no screenshot image available for visual_check", ErrInvalidInput)
	}

	uiVerdict, err := decision.EvaluateUIVisualHealth(ctx, s.store, decision.UIVisualCheckRequest{
		Images:       inputs,
		Labels:       labels,
		Context:      payloadString(payload, "context", "description"),
		ViewportHint: payloadString(payload, "viewport_hint", "viewport"),
		HTTPClient:   s.httpClient,
	})
	if err != nil {
		if errors.Is(err, decision.ErrUnconfigured) || errors.Is(err, decision.ErrBlockedExternal) {
			reason := "decision_model_unconfigured"
			msg := "未配置多模态决策模型，已跳过自动视觉评分；请调用方 Agent 直接查看本次返回的截图自行核验桌面界面效果（无需网关或决策模型）。"
			if errors.Is(err, decision.ErrBlockedExternal) {
				reason = "external_channel_blocked"
				msg = "当前决策模型通道受脱敏安全策略限制，已跳过自动视觉评分；请调用方 Agent 直接查看本次返回的截图自行核验桌面界面效果。"
			}
			out := map[string]any{
				"ok":          true,
				"action":      "visual_check",
				"skipped":     true,
				"skip_reason": reason,
				"message":     msg,
			}
			if captured != nil {
				out["platform"] = captured.Platform
				out["backend"] = captured.Backend
				out["images"] = captured.Images
			}
			return out, nil
		}
		return nil, err
	}

	guardVerdict, _ := decision.EvaluateScreenGuard(ctx, s.store, decision.ScreenGuardRequest{
		Source:       "desktop",
		Image:        inputs[0],
		ExpectedGoal: payloadString(payload, "expected_goal", "goal"),
		HTTPClient:   s.httpClient,
	})

	out := map[string]any{
		"ok":           uiVerdict.Passed,
		"action":       "visual_check",
		"visual_check": uiVerdict,
	}
	if guardVerdict != nil {
		out["visual_guard"] = guardVerdict
	}
	if captured != nil {
		out["platform"] = captured.Platform
		out["backend"] = captured.Backend
		out["images"] = captured.Images
	}
	return out, nil
}

func payloadBool(payload map[string]any, keys ...string) bool {
	for _, k := range keys {
		raw, ok := payload[k]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case bool:
			return v
		case string:
			s := strings.ToLower(strings.TrimSpace(v))
			if s == "true" || s == "1" || s == "yes" {
				return true
			}
		}
	}
	return false
}

func extractStringSlice(payload map[string]any, key string) []string {
	raw, ok := payload[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case string:
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// CollectSignals returns no signals for the desktop-control plugin.
func (s *Service) CollectSignals(_ context.Context, _ string, _ pluginhost.SignalQuery) ([]pluginhost.SignalItem, error) {
	return nil, nil
}

// OnEnabledChanged immediately tears down any running desktop driver subprocess when disabled.
func (s *Service) OnEnabledChanged(ctx context.Context, enabled bool) {
	if !enabled {
		if err := s.driver.Close(ctx); err != nil && s.logger != nil {
			s.logger.Warn("failed to close desktop control driver on disable", "error", err)
		}
	}
}

// ReleaseOverlayYieldNow immediately restores any yielded full-screen overlay when
// no desktop-control call is currently in flight (e.g. right after a voice turn finishes).
func (s *Service) ReleaseOverlayYieldNow(ctx context.Context, reason string) bool {
	if s == nil || s.overlayYield == nil {
		return false
	}
	return s.overlayYield.ReleaseNow(ctx, reason)
}

// Close releases the underlying desktop driver process on server shutdown.
func (s *Service) Close(ctx context.Context) error {
	if s.escAbort != nil {
		s.escAbort.Close()
	}
	if s.overlayYield != nil {
		s.overlayYield.Close(ctx)
	}
	return s.driver.Close(ctx)
}

func (s *Service) buildStatus(ctx context.Context) map[string]any {
	cfg := s.EffectiveConfig(ctx)
	info := s.driver.Info(ctx)
	excluded := ExcludedWindowsMCPTools
	if info.Backend == CuaDriverBackendName {
		excluded = ExcludedCuaDriverTools
	}
	escSt := escAbortStatus{}
	if s.escAbort != nil {
		escSt = s.escAbort.Status(cfg.EscAbortCooldownSec)
	}
	return map[string]any{
		"plugin_id":              PluginID,
		"platform":               info.Platform,
		"backend":                info.Backend,
		"configured_backend":     cfg.Backend,
		"foreground_policy":      cfg.ForegroundPolicy,
		"supported":              info.Supported,
		"running":                info.Running,
		"version":                info.Version,
		"command":                info.Command,
		"detail":                 info.Detail,
		"mode":                   cfg.Mode,
		"blocked_shortcuts":      cfg.BlockedShortcuts,
		"idle_timeout_sec":       cfg.IdleTimeoutSec,
		"esc_abort_cooldown_sec":  cfg.EscAbortCooldownSec,
		"esc_abort_enabled":       escSt.Enabled,
		"esc_abort_armed":         escSt.Armed,
		"takeover_enabled":        cfg.TakeoverEnabled,
		"takeover_cooldown_sec":   cfg.TakeoverCooldownSec,
		"takeover_armed":          escSt.TakeoverArmed,
		"high_risk_guard":         cfg.HighRiskGuard,
		"confirm_on_newline_type": cfg.ConfirmOnNewlineType,
		"excluded_apps":           cfg.ExcludedApps,
		"user_aborted":            escSt.Aborted,
		"abort_trigger":           escSt.AbortTrigger,
		"abort_remaining_sec":     escSt.RemainingSec,
		"excluded_tools":          excluded,
	}
}

func (s *Service) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Values map[string]any `json:"values"`
	}
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxExtBodyBytes))
		if err == nil && len(strings.TrimSpace(string(raw))) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
	}

	var override *Config
	if len(body.Values) > 0 {
		merged := DefaultConfig()
		if s.readConfigFn != nil {
			if saved, err := s.readConfigFn(r.Context()); err == nil {
				merged = ParseConfig(saved)
			}
		}
		// Apply draft overrides on top of saved config.
		combined := map[string]any{
			"backend":           merged.Backend,
			"foreground_policy": merged.ForegroundPolicy,
			"mode":              merged.Mode,
			"blocked_shortcuts": merged.BlockedShortcuts,
			"cua_command":       merged.CuaCommand,
			"uvx_command":       merged.UVXCommand,
			"package_spec":      merged.PackageSpec,
			"idle_timeout_sec":  merged.IdleTimeoutSec,
		}
		for k, v := range body.Values {
			combined[k] = v
		}
		parsed := ParseConfig(combined)
		override = &parsed
	}

	probeCtx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	info, msg, err := s.driver.TestConnection(probeCtx, override)
	if err != nil {
		detail := msg
		if detail == "" {
			detail = err.Error()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        false,
			"message":   detail,
			"platform":  info.Platform,
			"backend":   info.Backend,
			"supported": info.Supported,
			"version":   info.Version,
			"command":   info.Command,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"message":   msg,
		"platform":  info.Platform,
		"backend":   info.Backend,
		"supported": info.Supported,
		"running":   info.Running,
		"version":   info.Version,
		"command":   info.Command,
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}

var _ = errors.Is
