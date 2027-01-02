package sidecar

import (
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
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

func (p *Panel) renderBlackboardTab(c *ui.Context) {
	rev := p.localRev()
	ui.Dynamic(func() {
		_ = p.store.SidecarSig().Get()
		_ = p.store.ActiveSessionSig().Get()
		_ = p.store.DarkSig().Get()
		rev.Track()

		snap := p.snapshot()
		pal := theme.For(snap.dark)
		ns := p.blackboardNamespace(snap)
		entries := snap.sidecar.Blackboard

		mdOpts := p.newMarkdownOptions(pal, snap, "", c)

		// Blackboard namespace & refresh toolbar.
		ui.Row().
			Key("sidecar-bb-toolbar").
			Style(s.Height(38), s.Width(s.Fill), s.Padding(0, 10), s.Gap(6), s.Align(s.Center), s.BorderColor(pal.Border), s.Background(pal.SidebarBg), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				// Scope switcher (会话 / 全局).
				ui.Row().
					Style(s.Padding(2, 2), s.Gap(2), s.Radius(7), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.NoShrink(true)).
					Children(func() {
						sessActive := p.bbScope != "global" && snap.sessionKey != ""
						sessBtn := diffModeButton(pal, "会话", "当前会话黑板", sessActive)
						sessBtn.OnClick(func() {
							if snap.sessionKey == "" {
								return
							}
							p.bbScope = "session"
							rev.Bump()
							if p.canFetch() {
								p.fetchBlackboard(snap.sessionKey, "session:"+snap.sessionKey)
							}
						})
						globalBtn := diffModeButton(pal, "全局", "全局黑板 (global)", !sessActive)
						globalBtn.OnClick(func() {
							p.bbScope = "global"
							rev.Bump()
							if p.canFetch() {
								p.fetchBlackboard(snap.sessionKey, "global")
							}
						})
					})

				// Namespace badge.
				ui.Text(ns).
					Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Subtle), s.NoWrap(true), s.Grow(1)).TruncateMiddle()

				// Refresh blackboard button.
				refBtn := compactKeycap(pal, "refresh", "刷新黑板", "重新拉取黑板条目", false)
				refBtn.OnClick(func() {
					if p.canFetch() {
						p.fetchBlackboard(snap.sessionKey, ns)
					}
				})
			})

		if len(entries) == 0 {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24, 16), s.Gap(8)).Children(func() {
				if snap.sidecar.Loading {
					theme.LiveSpinner(pal, 20)
					ui.Text("正在读取黑板数据...").Style(s.FontSize(12.5), s.TextColor(pal.Muted))
					return
				}
				if svg := theme.Icon("blackboard"); svg != nil {
					ui.Icon(svg).Style(s.FontSize(24), s.TextColor(pal.Subtle))
				}
				ui.Text("黑板暂无条目").Style(s.FontSize(13), s.FontWeight(550), s.TextColor(pal.Muted))
				ui.Text("协作智能体写入的共享状态与摘要将在此实时呈现。").Style(s.FontSize(11.5), s.TextColor(pal.Subtle))
			})
			return
		}

		ui.ScrollView().Key("sidecar-bb-scroll").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(10, 10), s.Gap(10)).Children(func() {
				for _, entry := range entries {
					p.renderBlackboardCard(pal, entry, mdOpts, c)
				}
			})
		})
	})
}

func (p *Panel) renderBlackboardCard(pal theme.Palette, entry api.BlackboardEntry, mdOpts *markdown.Options, c *ui.Context) {
	mdSrc, kindLabel := formatBlackboardMarkdown(entry.Value)
	charCount := utf8.RuneCountInString(entry.Value)

	ui.Column().
		Key("bb-entry-"+entry.Key).
		Style(s.Width(s.Fill), s.Radius(10), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Overflow(s.Clip)).
		Children(func() {
			// Card header: key pill + metadata badges + copy action.
			ui.Row().
				Style(s.Width(s.Fill), s.Padding(7, 10), s.Gap(6), s.Align(s.Center), s.Background(pal.CardActive), s.BorderColor(pal.Border), s.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					// Key badge.
					ui.Row().
						Style(s.Padding(2, 7), s.Gap(4), s.Align(s.Center), s.Radius(6), s.Background(pal.OrangeSoft), s.Shrink(1)).
						Children(func() {
							if svg := theme.Icon("hash"); svg != nil {
								ui.Icon(svg).Style(s.FontSize(11), s.TextColor(pal.Orange))
							}
							ui.Text(entry.Key).
								Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(650), s.TextColor(pal.Orange), s.NoWrap(true), s.Ellipsis("…"))
						})

					// Format metadata badge.
					ui.Box().
						Style(s.Padding(2, 6), s.Radius(5), s.Background(pal.WellBg), s.NoShrink(true)).
						Children(func() {
							ui.Text(kindLabel).Style(s.Font("monospace"), s.FontSize(10), s.FontWeight(600), s.TextColor(pal.Muted), s.NoWrap(true))
						})

					ui.Box().Style(s.Grow(1))

					if entry.UpdatedAt != "" {
						ui.Text(compactTimestamp(entry.UpdatedAt)).
							Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle), s.NoWrap(true), s.NoShrink(true))
					} else {
						ui.Textf("%d 字", charCount).
							Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle), s.NoWrap(true), s.NoShrink(true))
					}

					copyBtn := ui.Box().
						Style(
							s.Width(22), s.Height(22),
							s.Align(s.Center), s.Justify(s.Center),
							s.Radius(5), s.Cursor(s.CursorPointer),
							s.Hover(s.Background(pal.CardHover)),
						).
						Label("复制 " + entry.Key).
						Tooltip("复制条目内容")
					copyBtn.Children(func() {
						if svg := theme.Icon("copy"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(12), s.TextColor(pal.Muted))
						}
					})
					copyBtn.OnClick(func() {
						writeClipboard(c, entry.Value)
						p.store.PushToast("已复制黑板条目: "+entry.Key, state.ToastSuccess, 2*time.Second)
					})
				})

			// Card body rendered cleanly via ui/markdown.
			ui.Column().
				Style(s.Width(s.Fill), s.Padding(10, 12)).
				Children(func() {
					markdown.View(mdSrc, mdOpts).Style(s.Width(s.Fill))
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

func (p *Panel) fetchBlackboard(sessionKey, namespace string) {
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
		p.localRev().Notify()
	}()
}
