package sidecar

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Panel) blackboardNamespace(snap panelSnapshot) string {
	if p.bbScope == "global" || snap.sessionKey == "" {
		return "global"
	}
	return "session:" + snap.sessionKey
}

func (p *Panel) renderBlackboardTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	ns := p.blackboardNamespace(snap)
	entries := snap.sidecar.Blackboard

	// Configure markdown theme aligned with Braun ET66 palette.
	p.mdOpts.Theme = theme.MarkdownTheme(pal)
	p.mdOpts.WrapCode = true

	// Blackboard namespace & refresh toolbar.
	ui.Row(c).
		Key("sidecar-bb-toolbar").
		Height(38).
		FillWidth().
		Padding(0, 10).
		Gap(6).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Background(pal.SidebarBg).
		Shrink(0).
		Children(func() {
			// Scope switcher (会话 / 全局).
			ui.Row(c).
				Padding(2, 2).
				Gap(2).
				Radius(7).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Shrink(0).
				Children(func() {
					sessActive := p.bbScope != "global" && snap.sessionKey != ""
					sessBtn := diffModeButton(c, pal, "会话", "当前会话黑板", sessActive)
					if sessBtn.Clicked() && snap.sessionKey != "" {
						p.bbScope = "session"
						if p.canFetch() {
							p.fetchBlackboard(snap.sessionKey, "session:"+snap.sessionKey, svc)
						}
					}
					globalBtn := diffModeButton(c, pal, "全局", "全局黑板 (global)", !sessActive)
					if globalBtn.Clicked() {
						p.bbScope = "global"
						if p.canFetch() {
							p.fetchBlackboard(snap.sessionKey, "global", svc)
						}
					}
				})

			// Namespace badge.
			ui.Text(c, ns).
				Font("monospace").
				FontSize(11).
				TextColor(pal.Subtle).
				NoWrap().
				TruncateMiddle().
				Grow(1)

			// Refresh blackboard button.
			refBtn := compactKeycap(c, pal, "refresh", "刷新黑板", "重新拉取黑板条目", false)
			if refBtn.Clicked() && p.canFetch() {
				p.fetchBlackboard(snap.sessionKey, ns, svc)
			}
		})

	if len(entries) == 0 {
		ui.Column(c).Grow(1).FillWidth().Center().Padding(24, 16).Gap(8).Children(func() {
			if snap.sidecar.Loading {
				theme.LiveSpinner(c, pal, 20)
				ui.Text(c, "正在读取黑板数据...").FontSize(12.5).TextColor(pal.Muted)
				return
			}
			if svg := theme.Icon("blackboard"); svg != nil {
				ui.Icon(c, svg).FontSize(24).TextColor(pal.Subtle)
			}
			ui.Text(c, "黑板暂无条目").FontSize(13).FontWeight(550).TextColor(pal.Muted)
			ui.Text(c, "协作智能体写入的共享状态与摘要将在此实时呈现。").FontSize(11.5).TextColor(pal.Subtle)
		})
		return
	}

	ui.Scroll(c).Key("sidecar-bb-scroll").Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(10, 10).Gap(10).Children(func() {
			for _, entry := range entries {
				p.renderBlackboardCard(c, pal, entry, svc)
			}
		})
	})
}

func (p *Panel) renderBlackboardCard(c *ui.Context, pal theme.Palette, entry api.BlackboardEntry, svc ui.Services) {
	mdSrc, kindLabel := formatBlackboardMarkdown(entry.Value)
	charCount := utf8.RuneCountInString(entry.Value)

	ui.Column(c).
		Key("bb-entry-"+entry.Key).
		FillWidth().
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Clip().
		Children(func() {
			// Card header: key pill + metadata badges + copy action.
			ui.Row(c).
				FillWidth().
				Padding(7, 10).
				Gap(6).
				AlignItems(ui.Center).
				Background(pal.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Children(func() {
					// Key badge.
					ui.Row(c).
						Padding(2, 7).
						Gap(4).
						AlignItems(ui.Center).
						Radius(6).
						Background(pal.OrangeSoft).
						Shrink(1).
						Children(func() {
							if svg := theme.Icon("hash"); svg != nil {
								ui.Icon(c, svg).FontSize(11).TextColor(pal.Orange)
							}
							ui.Text(c, entry.Key).
								Font("monospace").
								FontSize(11.5).
								FontWeight(650).
								TextColor(pal.Orange).
								NoWrap().
								Ellipsis("…")
						})

					// Format metadata badge.
					ui.Box(c).
						Padding(2, 6).
						Radius(5).
						Background(pal.WellBg).
						Shrink(0).
						Children(func() {
							ui.Text(c, kindLabel).Font("monospace").FontSize(10).FontWeight(600).TextColor(pal.Muted).NoWrap()
						})

					ui.Box(c).Grow(1)

					if entry.UpdatedAt != "" {
						ui.Text(c, compactTimestamp(entry.UpdatedAt)).
							Font("monospace").
							FontSize(10.5).
							TextColor(pal.Subtle).
							NoWrap().
							Shrink(0)
					} else {
						ui.Text(c, fmt.Sprintf("%d 字", charCount)).
							Font("monospace").
							FontSize(10.5).
							TextColor(pal.Subtle).
							NoWrap().
							Shrink(0)
					}

					copyBtn := ui.Box(c).
						Size(22, 22).
						Center().
						Radius(5).
						Cursor(ui.CursorPointer).
						Label("复制 "+entry.Key).
						Tooltip("复制条目内容")
					if copyBtn.Hovered() {
						copyBtn.Background(pal.CardHover)
					}
					copyBtn.Children(func() {
						if svg := theme.Icon("copy"); svg != nil {
							ui.Icon(c, svg).FontSize(12).TextColor(pal.Muted)
						}
					})
					if copyBtn.Clicked() {
						svc.WriteClipboard(entry.Value)
						p.store.PushToast("已复制黑板条目: "+entry.Key, state.ToastSuccess, 2*time.Second)
					}
				})

			// Card body rendered cleanly via ui/markdown.
			ui.Column(c).
				FillWidth().
				Padding(10, 12).
				Children(func() {
					markdown.View(c, mdSrc, &p.mdOpts).FillWidth()
				})
		})
}

func formatBlackboardMarkdown(val string) (md string, kindLabel string) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return "_(空)_", "EMPTY"
	}
	if (strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) ||
		(strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")) {
		return "```json\n" + trimmed + "\n```", "JSON"
	}
	return trimmed, "MD"
}

func compactTimestamp(ts string) string {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, ts); err == nil {
			return parsed.Local().Format("01-02 15:04")
		}
	}
	if len(ts) > 16 {
		return ts[:16]
	}
	return ts
}

func (p *Panel) fetchBlackboard(sessionKey, namespace string, svc ui.Services) {
	reqID := p.blackboardSeq.Add(1)
	p.setLoading(true, "")
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		resp, err := p.client.GetBlackboard(ctx, namespace)
		if p.blackboardSeq.Load() != reqID {
			return
		}
		p.store.Update(func(st *state.State) {
			if st.ActiveSessionKey != sessionKey {
				return
			}
			st.Sidecar.Loading = false
			if err != nil {
				st.Sidecar.Error = "加载黑板失败: " + err.Error()
				return
			}
			st.Sidecar.Blackboard = resp.Entries
			st.Sidecar.Error = ""
		})
		svc.Invalidate()
	}()
}
