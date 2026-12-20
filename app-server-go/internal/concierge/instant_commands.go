package concierge

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"
)

// DesktopInvoker bridges Concierge zero-model instant voice commands to the Desktop Control service.
type DesktopInvoker interface {
	InvokeCapability(ctx context.Context, capID string, payload map[string]any) (any, error)
	TriggerAbort(reason string)
	ClearGuide(ctx context.Context)
}

const instantScrollRepeatWindow = 15 * time.Second

type instantScrollMemory struct {
	direction string
	wheels    int
	at        time.Time
}

type instantDesktopIntent struct {
	kind         string // abort | clear_guide | scroll | repeat_scroll | shortcut | open_app
	direction    string
	wheels       int
	scale        float64
	shortcut     string
	browserOnly  bool
	appName      string
	displayLabel string
	reply        string
}

var (
	knownBrowserNames = map[string]struct{}{
		"chrome": {}, "msedge": {}, "edge": {}, "firefox": {}, "safari": {}, "brave": {},
		"arc": {}, "vivaldi": {}, "opera": {}, "zen": {}, "orion": {}, "chromium": {},
		"librewolf": {}, "waterfox": {}, "floorp": {}, "tor browser": {}, "yandex": {},
	}
	instantOpenAliases = map[string]string{
		"画图": "Paint", "画板": "Paint", "paint": "Paint",
		"记事本": "Notepad", "notepad": "Notepad",
		"计算器": "Calculator", "calculator": "Calculator",
		"微信": "WeChat", "wechat": "WeChat",
		"钉钉": "DingTalk", "dingtalk": "DingTalk",
		"飞书": "Feishu", "feishu": "Feishu",
		"浏览器": "Edge", "edge": "Edge", "chrome": "Chrome", "谷歌浏览器": "Chrome",
		"终端": "WindowsTerminal", "命令行": "cmd",
		"资源管理器": "Explorer", "文件夹": "Explorer", "设置": "Settings",
	}
	instantTaskyMarkers = []string{
		"然后", "并且", "顺便", "帮我", "搜索", "查找", "输入", "发给", "发送", "写", "回复", "删除", "看看", "分析",
		" and ", " then ", " into ", " with ", " for ", " to ", "?", "？", ",", "，", ";", "；",
	}
)

func isKnownBrowserApp(app string) bool {
	clean := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(app)), ".exe")
	if clean == "" {
		return false
	}
	if _, ok := knownBrowserNames[clean]; ok {
		return true
	}
	for _, prefix := range []string{"google chrome", "microsoft edge", "mozilla firefox", "brave", "safari", "opera", "chromium"} {
		if strings.HasPrefix(clean, prefix) {
			return true
		}
	}
	return false
}

func platformModKey() string {
	if runtime.GOOS == "darwin" {
		return "cmd"
	}
	return "ctrl"
}

func cleanInstantUtterance(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimRight(s, "。.!！,，")
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	for _, prefix := range []string{"请帮我", "麻烦", "请", "星序", "识海", "please ", "hey astrorder "} {
		if strings.HasPrefix(lower, prefix) {
			s = strings.TrimSpace(s[len(prefix):])
			lower = strings.ToLower(s)
		}
	}
	return s
}

// parseInstantDesktopIntent parses ultra-short, unambiguous voice desktop commands with 0 LLM latency.
// Anything complex or multi-step returns (zero, false) and falls through to normal Steward / Planner routing.
func parseInstantDesktopIntent(raw string, lastScroll instantScrollMemory, now time.Time) (instantDesktopIntent, bool) {
	clean := cleanInstantUtterance(raw)
	if clean == "" || len([]rune(clean)) > 20 {
		return instantDesktopIntent{}, false
	}
	lower := strings.ToLower(clean)

	// 1. Emergency stop & clear screen guidance (always highest priority)
	switch lower {
	case "停止操控", "停止控制", "别点了", "停下", "紧急停止", "中止操控", "stop", "stop clicking":
		return instantDesktopIntent{
			kind: "abort", displayLabel: "紧急停止桌面操控", reply: "已立即停止桌面操控。",
		}, true
	case "清除标注", "擦掉标注", "关闭标注", "取消标注", "清除指引", "clear guide", "clear":
		return instantDesktopIntent{
			kind: "clear_guide", displayLabel: "清除屏幕指引标注", reply: "已清除屏幕上的指引标注。",
		}, true
	}

	// 2. Scroll & repeat (with 15s memory for "再来一点" / "继续滚")
	switch lower {
	case "向下滚", "往下滚", "向下滚动", "往下滚动", "往下翻", "向下滑", "scroll down":
		return instantDesktopIntent{kind: "scroll", direction: "down", wheels: 4, displayLabel: "向下滚动", reply: "已向下滚动。"}, true
	case "向上滚", "往上滚", "向上滚动", "往上滚动", "往上翻", "向上滑", "scroll up":
		return instantDesktopIntent{kind: "scroll", direction: "up", wheels: 4, displayLabel: "向上滚动", reply: "已向上滚动。"}, true
	case "翻一页", "下一页", "向下翻页", "往下翻一页", "page down", "scroll down a page":
		return instantDesktopIntent{kind: "scroll", direction: "down", wheels: 10, displayLabel: "向下翻一页", reply: "已向下翻一页。"}, true
	case "上一页", "向上翻页", "往上翻一页", "page up", "scroll up a page":
		return instantDesktopIntent{kind: "scroll", direction: "up", wheels: 10, displayLabel: "向上翻一页", reply: "已向上翻一页。"}, true
	case "继续滚", "再滚一次", "再来一次", "again", "keep scrolling":
		if lastScroll.direction != "" && !lastScroll.at.IsZero() && now.Sub(lastScroll.at) <= instantScrollRepeatWindow {
			return instantDesktopIntent{
				kind: "repeat_scroll", direction: lastScroll.direction, wheels: lastScroll.wheels, scale: 1.0,
				displayLabel: "继续滚动", reply: "已继续滚动。",
			}, true
		}
		return instantDesktopIntent{}, false
	case "再来一点", "再滚一点", "再往下一点", "a little more", "a bit more":
		if lastScroll.direction != "" && !lastScroll.at.IsZero() && now.Sub(lastScroll.at) <= instantScrollRepeatWindow {
			w := lastScroll.wheels / 2
			if w < 2 {
				w = 2
			}
			return instantDesktopIntent{
				kind: "repeat_scroll", direction: lastScroll.direction, wheels: w, scale: 0.5,
				displayLabel: "微调滚动", reply: "已再滚一点。",
			}, true
		}
		return instantDesktopIntent{}, false
	}

	// 3. Direct safe shortcuts (global + browser-guarded)
	mod := platformModKey()
	switch lower {
	case "放大", "放大一点", "zoom in":
		return instantDesktopIntent{kind: "shortcut", shortcut: mod + "+=", displayLabel: "放大视图", reply: "已放大。"}, true
	case "缩小", "缩小一点", "zoom out":
		return instantDesktopIntent{kind: "shortcut", shortcut: mod + "+-", displayLabel: "缩小视图", reply: "已缩小。"}, true
	case "撤销", "撤回", "撤销上一步", "undo":
		return instantDesktopIntent{kind: "shortcut", shortcut: mod + "+z", displayLabel: "撤销", reply: "已撤销。"}, true
	case "下一个标签页", "切到下一个标签", "下一个标签", "next tab":
		return instantDesktopIntent{kind: "shortcut", shortcut: "ctrl+tab", displayLabel: "切换下一标签页", reply: "已切到下一个标签页。"}, true
	case "上一个标签页", "切到上一个标签", "上一个标签", "previous tab", "prev tab":
		return instantDesktopIntent{kind: "shortcut", shortcut: "ctrl+shift+tab", displayLabel: "切换上一标签页", reply: "已切到上一个标签页。"}, true
	case "刷新页面", "刷新一下", "刷新网页", "reload", "refresh":
		return instantDesktopIntent{kind: "shortcut", shortcut: mod + "+r", browserOnly: true, displayLabel: "刷新页面", reply: "已刷新页面。"}, true
	case "新建标签页", "开个新标签", "新标签页", "new tab":
		return instantDesktopIntent{kind: "shortcut", shortcut: mod + "+t", browserOnly: true, displayLabel: "新建标签页", reply: "已新建标签页。"}, true
	case "页面搜索", "页内查找", "打开查找栏", "find", "find on page":
		return instantDesktopIntent{kind: "shortcut", shortcut: mod + "+f", browserOnly: true, displayLabel: "页内查找", reply: "已打开页内查找栏。"}, true
	case "后退", "返回上一页", "go back":
		sc := "alt+left"
		if mod == "cmd" {
			sc = "cmd+["
		}
		return instantDesktopIntent{kind: "shortcut", shortcut: sc, browserOnly: true, displayLabel: "浏览器后退", reply: "已返回上一页。"}, true
	case "前进", "go forward":
		sc := "alt+right"
		if mod == "cmd" {
			sc = "cmd+]"
		}
		return instantDesktopIntent{kind: "shortcut", shortcut: sc, browserOnly: true, displayLabel: "浏览器前进", reply: "已前进一页。"}, true
	}

	// 4. Short single-app launch: "打开<应用>" / "open <app>" (reject multi-step sentences!)
	var targetApp string
	if strings.HasPrefix(clean, "打开") {
		targetApp = strings.TrimSpace(strings.TrimPrefix(clean, "打开"))
	} else if strings.HasPrefix(lower, "open ") {
		targetApp = strings.TrimSpace(clean[5:])
	}
	if targetApp != "" && len([]rune(targetApp)) <= 12 {
		lowerWithSpaces := " " + strings.ToLower(clean) + " "
		for _, m := range instantTaskyMarkers {
			if strings.Contains(lowerWithSpaces, m) {
				return instantDesktopIntent{}, false
			}
		}
		mapped := targetApp
		if alias, ok := instantOpenAliases[strings.ToLower(targetApp)]; ok {
			mapped = alias
		}
		return instantDesktopIntent{
			kind:         "open_app",
			appName:      mapped,
			displayLabel: "打开 " + targetApp,
			reply:        fmt.Sprintf("好的，正在打开 %s。", targetApp),
		}, true
	}

	return instantDesktopIntent{}, false
}

// tryInstantDesktopCommand executes matched zero-model voice desktop commands through
// the exact same desktopcontrol safety & mode gates.
func (s *Service) tryInstantDesktopCommand(ctx context.Context, text string) (string, PlannedAction, bool) {
	s.mu.RLock()
	invoker := s.desktopInvoker
	lastScroll := s.lastInstantScroll
	s.mu.RUnlock()
	if invoker == nil {
		return "", PlannedAction{}, false
	}

	intent, ok := parseInstantDesktopIntent(text, lastScroll, s.now())
	if !ok {
		return "", PlannedAction{}, false
	}

	switch intent.kind {
	case "abort":
		invoker.TriggerAbort("voice_stop")
		return intent.reply, PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: intent.displayLabel, Reason: "desktop_abort"}, true
	case "clear_guide":
		invoker.ClearGuide(ctx)
		return intent.reply, PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: intent.displayLabel, Reason: "guide_clear"}, true
	case "scroll", "repeat_scroll":
		_, err := invoker.InvokeCapability(ctx, "scroll", map[string]any{
			"direction":   intent.direction,
			"wheel_times": intent.wheels,
		})
		if err != nil {
			return fmt.Sprintf("未能执行滚动：%v", err), PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: intent.displayLabel, Reason: "desktop_scroll_error"}, true
		}
		s.mu.Lock()
		s.lastInstantScroll = instantScrollMemory{direction: intent.direction, wheels: intent.wheels, at: s.now()}
		s.mu.Unlock()
		return intent.reply, PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: intent.displayLabel, Reason: "instant_scroll"}, true
	case "shortcut":
		if intent.browserOnly {
			if !s.isActiveDesktopWindowBrowser(ctx, invoker) {
				// Non-browser app: do NOT risk sending Ctrl+R / Ctrl+F blindly; fall back to normal model!
				return "", PlannedAction{}, false
			}
		}
		_, err := invoker.InvokeCapability(ctx, "shortcut", map[string]any{
			"shortcut": intent.shortcut,
		})
		if err != nil {
			return fmt.Sprintf("未能执行快捷指令：%v", err), PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: intent.displayLabel, Reason: "instant_shortcut_error"}, true
		}
		return intent.reply, PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: intent.displayLabel, Reason: "instant_shortcut"}, true
	case "open_app":
		_, err := invoker.InvokeCapability(ctx, "app", map[string]any{
			"mode": "launch",
			"name": intent.appName,
		})
		if err != nil {
			return "", PlannedAction{}, false
		}
		return intent.reply, PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: intent.displayLabel, Reason: "instant_open"}, true
	}
	return "", PlannedAction{}, false
}

func (s *Service) isActiveDesktopWindowBrowser(ctx context.Context, invoker DesktopInvoker) bool {
	winCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	raw, err := invoker.InvokeCapability(winCtx, "windows", map[string]any{"on_screen_only": true})
	if err != nil || raw == nil {
		return false
	}
	type hasData interface {
		// unused; handle generic map/struct via simple check
	}
	_ = hasData(nil)
	// Extract first visible on-screen window's app_name via JSON round-trip or map inspection.
	if m, ok := raw.(map[string]any); ok {
		return firstWindowIsBrowserFromMap(m)
	}
	// Struct with Data field (desktopcontrol.CallResult)
	if dataHolder, ok := raw.(interface{ GetFirstAppName() string }); ok {
		return isKnownBrowserApp(dataHolder.GetFirstAppName())
	}
	// Fallback: inspect struct JSON cleanly without creating a package import cycle.
	if name := extractFirstWindowAppName(raw); name != "" {
		return isKnownBrowserApp(name)
	}
	return false
}

func firstWindowIsBrowserFromMap(m map[string]any) bool {
	for _, key := range []string{"windows", "items"} {
		if arr, ok := m[key].([]any); ok && len(arr) > 0 {
			if first, ok := arr[0].(map[string]any); ok {
				for _, ak := range []string{"app_name", "app", "process_name"} {
					if s, ok := first[ak].(string); ok && strings.TrimSpace(s) != "" {
						return isKnownBrowserApp(s)
					}
				}
			}
		}
	}
	return false
}

func extractFirstWindowAppName(raw any) string {
	// Light reflection-free helper using encoding/json on the small windows list.
	b, err := marshalCompact(raw)
	if err != nil {
		return ""
	}
	var parsed struct {
		Data map[string]any `json:"data"`
	}
	if err := unmarshalJSON(b, &parsed); err != nil {
		return ""
	}
	for _, key := range []string{"windows", "items"} {
		if arr, ok := parsed.Data[key].([]any); ok && len(arr) > 0 {
			if first, ok := arr[0].(map[string]any); ok {
				for _, ak := range []string{"app_name", "app", "process_name"} {
					if s, ok := first[ak].(string); ok && strings.TrimSpace(s) != "" {
						return s
					}
				}
			}
		}
	}
	return ""
}
