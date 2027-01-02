package sidecar

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type webAIPreset struct {
	ID    string
	Label string
	URL   string
}

var webAIPresets = []webAIPreset{
	{ID: "chatgpt", Label: "ChatGPT", URL: "https://chatgpt.com"},
	{ID: "gemini", Label: "Gemini", URL: "https://gemini.google.com"},
	{ID: "claude", Label: "Claude", URL: "https://claude.ai"},
	{ID: "grok", Label: "Grok", URL: "https://grok.com"},
	{ID: "notebooklm", Label: "NotebookLM", URL: "https://notebooklm.google.com"},
}

func lookupWebAIPreset(id string) webAIPreset {
	needle := strings.ToLower(strings.TrimSpace(id))
	for _, p := range webAIPresets {
		if p.ID == needle {
			return p
		}
	}
	return webAIPresets[0]
}

func (p *Panel) activeWebAIPreset() webAIPreset {
	p.mu.Lock()
	id := p.webAIProviderID
	p.mu.Unlock()
	return lookupWebAIPreset(id)
}

func (p *Panel) setWebAIProvider(id string) {
	preset := lookupWebAIPreset(id)
	p.mu.Lock()
	p.webAIProviderID = preset.ID
	p.mu.Unlock()
	p.localRev().Notify()
}

type webAIRouteKey struct {
	providerID string
	compact    bool
}

// renderWebAITab renders the dedicated AI 网页台 Sidecar tab (state.SidecarWebAI),
// supporting multi-provider presets (ChatGPT / Gemini / Claude / Grok / NotebookLM)
// and consuming PendingWebAIAsk handoffs from Chat header & message context actions.
func (p *Panel) renderWebAITab(c *ui.Context) {
	winSize := c.Size()

	// Synchronize PendingWebAIAsk provider selection & clipboard-ready ask text off-build.
	ui.Watch(func() uint64 {
		sc := p.trackedSidecar()
		if sc.PendingWebAIAsk == nil {
			return 0
		}
		return sc.PendingWebAIAsk.Seq
	}, func(seq, _ uint64) {
		if seq == 0 {
			return
		}
		var ask *state.PendingWebAIAsk
		p.store.Read(func(st *state.State) {
			if st.Sidecar.PendingWebAIAsk != nil && st.Sidecar.PendingWebAIAsk.Seq == seq {
				cp := *st.Sidecar.PendingWebAIAsk
				ask = &cp
			}
		})
		if ask == nil {
			return
		}
		provider := strings.TrimSpace(ask.ProviderID)
		if provider == "" && len(ask.ProviderIDs) > 0 {
			provider = strings.TrimSpace(ask.ProviderIDs[0])
		}
		if provider != "" {
			p.setWebAIProvider(provider)
		}
		if txt := strings.TrimSpace(ask.Text); txt != "" {
			p.mu.Lock()
			p.webAIPendingAskSeq = ask.Seq
			p.webAIPendingAskText = txt
			p.mu.Unlock()
			writeClipboard(c, txt)
			p.store.PushToast("已携带问题内容打开 AI 网页台并复制到剪贴板，可直接粘贴提问", state.ToastInfo, 3200*time.Millisecond)
			p.localRev().Bump()
		}
	})

	routeMemo := ui.NewMemo(func() webAIRouteKey {
		sc := p.trackedSidecar()
		p.localRev().Track()
		_, maxW := p.effectiveSplitLimits(winSize.Get().Width)
		w := clampedSidecarWidth(sc.Width, maxW)
		return webAIRouteKey{
			providerID: p.activeWebAIPreset().ID,
			compact:    w < 760,
		}
	})

	ui.Column().
		Key("sidecar-webai-root").
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
		Children(func() {
			// Provider preset switcher bar + external open button.
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				p.localRev().Track()
				active := p.activeWebAIPreset()

				p.mu.Lock()
				askSeq := p.webAIPendingAskSeq
				askText := p.webAIPendingAskText
				p.mu.Unlock()

				ui.Row().
					Key("sidecar-webai-bar").
					Style(s.Height(36), s.Width(s.Fill), s.Padding(0, 8), s.Gap(4), s.Align(s.Center), s.Background(pal.SidebarBg), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						for _, preset := range webAIPresets {
							pr := preset
							isAct := pr.ID == active.ID
							btn := compactKeycap(pal, "", pr.Label, "切换到 "+pr.Label+" ("+pr.URL+")", isAct)
							btn.OnClick(func() {
								p.setWebAIProvider(pr.ID)
							})
						}
						ui.Box().Style(s.Grow(1))
						extBtn := iconKeycapSized(pal, "external-link", "在浏览器中打开", "在系统浏览器中打开 "+active.Label, false, 24)
						extBtn.OnClick(func() {
							spec := plugins_host.ViewerSpec{
								Kind:      plugins_host.KindBrowserMirror,
								PluginID:  "web-ai-viewer",
								Title:     "AI 网页台 · " + active.Label,
								TargetURL: active.URL,
							}
							p.effectivePluginHost().OpenSpecExternal(spec, c)
						})
					})

				// Pending ask prompt handoff banner (from Chat "问 AI 网页台").
				if askText != "" {
					preview := strings.Join(strings.Fields(askText), " ")
					if len([]rune(preview)) > 88 {
						preview = string([]rune(preview)[:88]) + "…"
					}
					ui.Row().
						Key("sidecar-webai-ask-banner").
						Style(s.Height(34), s.Width(s.Fill), s.Padding(0, 10), s.Gap(6), s.Align(s.Center), s.Background(pal.CardActive), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							if svg := theme.Icon("sparkles"); svg != nil {
								ui.Icon(svg).Style(s.FontSize(12.5), s.TextColor(pal.Orange), s.NoShrink(true))
							}
							ui.Text("待问内容").Style(s.FontSize(11), s.FontWeight(650), s.TextColor(pal.Ink), s.NoWrap(true), s.NoShrink(true))
							ui.Text(preview).Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
							cpBtn := compactKeycap(pal, "copy", "复制提问", "复制待问内容到剪贴板", true)
							cpBtn.OnClick(func() {
								writeClipboard(c, askText)
								p.store.PushToast("已复制待问内容", state.ToastSuccess, 2*time.Second)
							})
							dismiss := iconKeycapSized(pal, "x", "关闭待问提示", "关闭待问内容提示条", false, 22)
							dismiss.OnClick(func() {
								p.mu.Lock()
								p.webAIPendingAskSeq = 0
								p.webAIPendingAskText = ""
								p.mu.Unlock()
								if askSeq > 0 {
									p.store.ClearPendingWebAIAsk(askSeq)
								}
								p.localRev().Bump()
							})
						})
				}
			})

			// Embedded WebView host targeting the selected AI provider.
			ui.DynamicOn(routeMemo.Get, func(rk webAIRouteKey) {
				preset := lookupWebAIPreset(rk.providerID)
				spec := plugins_host.ViewerSpec{
					Kind:             plugins_host.KindBrowserMirror,
					PluginID:         "web-ai-viewer",
					Title:            "AI 网页台 · " + preset.Label,
					Subtitle:         preset.URL,
					TargetURL:        preset.URL,
					Compact:          rk.compact,
					HideCloseButtons: true,
					HideToolbar:      true,
				}
				p.mu.Lock()
				p.previewActive = true
				p.mu.Unlock()
				host := p.effectivePluginHost()
				host.View(spec, func() {
					p.CloseTab(state.SidecarWebAI)
				})
			})
		})
}
