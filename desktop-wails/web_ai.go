package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const webAIIdleSuspendAfter = 15 * time.Minute

var validWebAISlotRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`)

func validateWebAISlot(slot string) (string, error) {
	trimmed := strings.TrimSpace(slot)
	if !validWebAISlotRe.MatchString(trimmed) {
		return "", errors.New("无效的 Web AI 站点槽位标识")
	}
	return trimmed, nil
}

type webAIInstance struct {
	window        *application.WebviewWindow
	hostWindow    *application.WebviewWindow
	address       string
	visible       bool
	hasCutouts    bool
	lastBounds    StatisticsBounds
	hasLastBounds bool
	lastHiddenAt  time.Time
	suspended     bool
	zoom          float64
}

// WebAIViewPool maintains a pool of persistent native child WebViews keyed by
// provider slot (e.g. chatgpt, gemini, grok, notebooklm). Switching between
// providers hides inactive WebViews without reloading them, preserving live
// conversations, Deep Research jobs, and image generation across tabs while
// sharing Astrorder's persistent WebView2 user profile. Inactive tabs idle for
// over 15 minutes are suspended via TrySuspend to reclaim background RAM/CPU.
type WebAIViewPool struct {
	shell          *ShellService
	mu             sync.Mutex
	views          map[string]*webAIInstance
	zoomBySlot     map[string]float64
	activeSlot     string
	theme          string
	janitorStarted bool
}

func (p *WebAIViewPool) ensureJanitorLocked() {
	if p.janitorStarted {
		return
	}
	p.janitorStarted = true
	go func() {
		ticker := time.NewTicker(3 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			p.suspendIdleHiddenViews()
		}
	}()
}

func (p *WebAIViewPool) suspendIdleHiddenViews() {
	p.mu.Lock()
	if p.shell == nil || p.shell.app == nil {
		p.mu.Unlock()
		return
	}
	now := time.Now()
	var toSuspend []string
	for slot, inst := range p.views {
		if inst == nil || inst.window == nil || inst.visible || inst.suspended || inst.lastHiddenAt.IsZero() {
			continue
		}
		if now.Sub(inst.lastHiddenAt) >= webAIIdleSuspendAfter {
			inst.suspended = true
			toSuspend = append(toSuspend, slot)
		}
	}
	app := p.shell.app
	p.mu.Unlock()

	for _, slot := range toSuspend {
		app.Event.Emit("astrorder:webai-internal", "cmd|web-ai-"+slot+"|suspend")
	}
}

func (p *WebAIViewPool) emitSlotCmd(slot, cmd string) {
	if p == nil || p.shell == nil || p.shell.app == nil {
		return
	}
	p.shell.app.Event.Emit("astrorder:webai-internal", "cmd|web-ai-"+slot+"|"+cmd)
}

func (p *WebAIViewPool) show(slot string, address string, bounds StatisticsBounds, refresh bool) error {
	return p.showForWindow(nil, slot, address, bounds, refresh)
}

func (p *WebAIViewPool) showForWindow(hostWin *application.WebviewWindow, slot string, address string, bounds StatisticsBounds, refresh bool) error {
	cleanSlot, err := validateWebAISlot(slot)
	if err != nil {
		return err
	}
	if err := validateStatisticsAddress(address); err != nil {
		return err
	}
	if err := bounds.validate(); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.shell == nil || p.shell.app == nil || p.shell.window == nil {
		return errors.New("桌面端主窗口尚未就绪")
	}
	if hostWin == nil {
		hostWin = p.shell.window
	}
	if p.views == nil {
		p.views = make(map[string]*webAIInstance)
	}
	p.ensureJanitorLocked()

	now := time.Now()
	// Hide any other currently visible provider slot without destroying it.
	for id, other := range p.views {
		if id != cleanSlot && other != nil && other.visible && other.window != nil {
			other.window.Hide()
			other.visible = false
			other.hasLastBounds = false
			other.lastHiddenAt = now
		}
	}

	inst := p.views[cleanSlot]
	if inst != nil && inst.visible && !refresh && address == inst.address && inst.hostWindow == hostWin && inst.hasLastBounds && statisticsBoundsEqual(inst.lastBounds, bounds) {
		p.activeSlot = cleanSlot
		return nil
	}
	if inst == nil {
		initW := max(int(math.Round(bounds.Width)), 320)
		initH := max(int(math.Round(bounds.Height)), 320)
		bg := application.NewRGB(248, 247, 243)
		winTheme := application.Light
		if p.theme == "dark" {
			bg = application.NewRGB(22, 24, 29)
			winTheme = application.Dark
		}
		initZoom := 1.0
		if p.zoomBySlot != nil && p.zoomBySlot[cleanSlot] >= 0.5 && p.zoomBySlot[cleanSlot] <= 3.0 {
			initZoom = p.zoomBySlot[cleanSlot]
		}
		win := p.shell.app.Window.NewWithOptions(application.WebviewWindowOptions{
			Name:               "web-ai-" + cleanSlot,
			Title:              "AI 网页台 · " + cleanSlot,
			URL:                address,
			JS:                 webAIPreloadScript,
			Width:              initW,
			Height:             initH,
			Zoom:               initZoom,
			ZoomControlEnabled: true,
			Hidden:             true,
			Frameless:          true,
			DisableResize:      true,
			BackgroundColour:   bg,
			Windows: application.WindowsWindow{
				HiddenOnTaskbar:                   true,
				DisableFramelessWindowDecorations: true,
				Theme:                             winTheme,
			},
		})
		win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			e.Cancel()
			go p.hide(cleanSlot)
		})
		inst = &webAIInstance{
			window:  win,
			address: address,
			zoom:    initZoom,
		}
		p.views[cleanSlot] = inst
	} else if refresh {
		if address != inst.address {
			inst.window.SetURL(address)
			inst.address = address
		} else {
			inst.window.Reload()
		}
	} else if address != inst.address {
		inst.window.SetURL(address)
		inst.address = address
	}

	if bounds.Width < 1 || bounds.Height < 1 {
		inst.window.Hide()
		inst.visible = false
		inst.hasLastBounds = false
		inst.lastHiddenAt = now
		if p.activeSlot == cleanSlot {
			p.activeSlot = ""
		}
		return nil
	}

	if inst.suspended {
		inst.suspended = false
		p.emitSlotCmd(cleanSlot, "resume")
	}

	var placeErr error
	var hasCutouts bool
	application.InvokeSync(func() {
		hasCutouts, placeErr = placeStatisticsWindow(inst.window, hostWin, bounds, inst.hasCutouts)
	})
	if placeErr != nil {
		inst.window.Hide()
		inst.visible = false
		inst.hasLastBounds = false
		inst.lastHiddenAt = now
		return placeErr
	}
	inst.hostWindow = hostWin
	inst.hasCutouts = hasCutouts
	inst.lastBounds = cloneStatisticsBounds(bounds)
	inst.hasLastBounds = true
	inst.lastHiddenAt = time.Time{}
	if !inst.visible {
		inst.window.Show()
		inst.visible = true
	}
	p.activeSlot = cleanSlot
	return nil
}

func (p *WebAIViewPool) hideForHost(hostWin *application.WebviewWindow) {
	if hostWin == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for slot, inst := range p.views {
		if inst == nil || inst.hostWindow != hostWin {
			continue
		}
		if inst.window != nil && inst.visible {
			inst.window.Hide()
		}
		inst.visible = false
		inst.hasLastBounds = false
		inst.lastHiddenAt = now
		inst.hostWindow = nil
		if p.activeSlot == slot {
			p.activeSlot = ""
		}
	}
}

func (p *WebAIViewPool) hide(slot string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if slot == "" {
		for _, inst := range p.views {
			if inst != nil && inst.window != nil && inst.visible {
				inst.window.Hide()
				inst.visible = false
				inst.hasLastBounds = false
				inst.lastHiddenAt = now
			}
		}
		p.activeSlot = ""
		return
	}
	if inst := p.views[slot]; inst != nil && inst.window != nil && inst.visible {
		inst.window.Hide()
		inst.visible = false
		inst.hasLastBounds = false
		inst.lastHiddenAt = now
	}
	if p.activeSlot == slot {
		p.activeSlot = ""
	}
}

func (p *WebAIViewPool) invalidateBounds() {
	p.mu.Lock()
	var visibleWins []*application.WebviewWindow
	for _, inst := range p.views {
		if inst == nil {
			continue
		}
		inst.hasLastBounds = false
		if inst.visible && inst.window != nil {
			visibleWins = append(visibleWins, inst.window)
		}
	}
	p.mu.Unlock()
	for _, win := range visibleWins {
		nudgeWebView2Bounds(win)
	}
}

func (p *WebAIViewPool) setZoom(slot string, factor float64) error {
	cleanSlot, err := validateWebAISlot(slot)
	if err != nil {
		return err
	}
	if math.IsNaN(factor) || math.IsInf(factor, 0) {
		return errors.New("无效的缩放比例")
	}
	if factor < 0.65 {
		factor = 0.65
	}
	if factor > 1.5 {
		factor = 1.5
	}
	p.mu.Lock()
	if p.zoomBySlot == nil {
		p.zoomBySlot = make(map[string]float64)
	}
	p.zoomBySlot[cleanSlot] = factor
	inst := p.views[cleanSlot]
	if inst != nil {
		inst.zoom = factor
	}
	p.mu.Unlock()
	if inst != nil && inst.window != nil {
		inst.window.SetZoom(factor)
	}
	return nil
}

func (p *WebAIViewPool) goBack(slot string) error {
	cleanSlot, err := validateWebAISlot(slot)
	if err != nil {
		return err
	}
	p.emitSlotCmd(cleanSlot, "back")
	return nil
}

func (p *WebAIViewPool) goForward(slot string) error {
	cleanSlot, err := validateWebAISlot(slot)
	if err != nil {
		return err
	}
	p.emitSlotCmd(cleanSlot, "forward")
	return nil
}

func (p *WebAIViewPool) setTheme(theme string) {
	normalized := "light"
	if strings.EqualFold(strings.TrimSpace(theme), "dark") {
		normalized = "dark"
	}
	p.mu.Lock()
	p.theme = normalized
	slots := make([]string, 0, len(p.views))
	for id, inst := range p.views {
		if inst != nil && inst.window != nil {
			slots = append(slots, id)
		}
	}
	p.mu.Unlock()
	cmd := "theme-light"
	if normalized == "dark" {
		cmd = "theme-dark"
	}
	for _, id := range slots {
		p.emitSlotCmd(id, cmd)
	}
}

func (p *WebAIViewPool) syncTargets(targets []WebAITargetSession) {
	if p == nil || p.shell == nil || p.shell.app == nil {
		return
	}
	if len(targets) > 8 {
		targets = targets[:8]
	}
	encoded, err := json.Marshal(targets)
	if err != nil {
		return
	}
	p.shell.app.Event.Emit("astrorder:webai-internal", "targets|"+string(encoded))
}

func (p *WebAIViewPool) ask(slot string, prompt string, autoSubmit bool) error {
	cleanSlot := strings.TrimSpace(slot)
	p.mu.Lock()
	if cleanSlot == "" {
		cleanSlot = p.activeSlot
	}
	inst := p.views[cleanSlot]
	p.mu.Unlock()
	if cleanSlot == "" {
		return errors.New("请先在右侧打开目标网页 AI 站点")
	}
	if _, err := validateWebAISlot(cleanSlot); err != nil {
		return err
	}
	trimmed := truncateWebAIRunes(strings.TrimSpace(prompt), maxWebAIActionTextRunes)
	if trimmed == "" {
		return errors.New("提问内容不能为空")
	}
	if inst == nil || inst.window == nil {
		p.deliverActionToMain(webAIFrontendActionEvent{
			Slot:   cleanSlot,
			Action: "ask_fallback",
			Text:   trimmed,
		})
		return nil
	}
	promptJSON, _ := json.Marshal(trimmed)
	script := fmt.Sprintf(
		`(function(){
  if (typeof window.__astrorderInjectPrompt === 'function') {
    window.__astrorderInjectPrompt(%s, %v);
  } else if (window.chrome && window.chrome.webview) {
    window.chrome.webview.postMessage(JSON.stringify({type:'astrorder:webai-action',action:'ask_fallback',text:%s}));
  }
})();`,
		string(promptJSON),
		autoSubmit,
		string(promptJSON),
	)
	inst.window.ExecJS(script)
	return nil
}

func (p *WebAIViewPool) navigate(slot string, address string) error {
	cleanSlot, err := validateWebAISlot(slot)
	if err != nil {
		return err
	}
	if err := validateStatisticsAddress(address); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	inst := p.views[cleanSlot]
	if inst == nil || inst.window == nil {
		return nil
	}
	inst.window.SetURL(address)
	inst.address = address
	return nil
}

func (p *WebAIViewPool) focus(slot string) {
	p.mu.Lock()
	target := slot
	if target == "" {
		target = p.activeSlot
	}
	inst := p.views[target]
	p.mu.Unlock()
	if inst != nil && inst.window != nil && inst.visible {
		inst.window.Focus()
	}
}

// webAIExtractCopyScript reads only what is already rendered in the user's own
// visible WebView (current text selection, or otherwise the latest visible
// assistant response text) and places it onto the clipboard when triggered by
// an explicit user click on the Astrorder "Share to Agent" button.
const webAIExtractCopyScript = `(function(){
  try {
    var sel = (window.getSelection && window.getSelection().toString() || '').trim();
    var text = sel;
    if (!text) {
      var selectors = [
        '[data-message-author-role="assistant"] .markdown',
        '[data-message-author-role="assistant"]',
        'model-response .markdown',
        'model-response message-content',
        'message-content',
        '.response-content',
        '[data-testid*="assistant"]',
        '[data-testid*="response"]',
        'main article'
      ];
      for (var i = 0; i < selectors.length; i++) {
        var nodes = document.querySelectorAll(selectors[i]);
        for (var j = nodes.length - 1; j >= 0; j--) {
          var t = (nodes[j].innerText || '').trim();
          if (t && t.length > 4) {
            text = t;
            break;
          }
        }
        if (text) break;
      }
    }
    if (!text) return;
    var ta = document.createElement('textarea');
    ta.value = text.slice(0, 12000);
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '-9999px';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); } catch (e) {}
    document.body.removeChild(ta);
  } catch (e) {}
})();`

// extractActive copies the user's current selection (or latest rendered reply)
// from the active Web AI WebView into the OS clipboard and immediately reads it
// back for Astrorder's frontend composer.
func (p *WebAIViewPool) extractActive(slot string) (ClipboardPayload, error) {
	p.mu.Lock()
	target := slot
	if target == "" {
		target = p.activeSlot
	}
	inst := p.views[target]
	owner := uintptr(0)
	if p.shell != nil && p.shell.window != nil {
		owner = uintptr(p.shell.window.NativeWindow())
	}
	p.mu.Unlock()

	if inst == nil || inst.window == nil || !inst.visible {
		return readOSClipboard(owner)
	}

	inst.window.Focus()
	inst.window.ExecJS(webAIExtractCopyScript)
	time.Sleep(110 * time.Millisecond)
	return readOSClipboard(owner)
}
