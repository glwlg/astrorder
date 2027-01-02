package shell

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/features/settings"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	hudPanelWidth      = 680
	hudPanelHeight     = 520
	maxHUDDisplayItems = 40
)

type hudCategory string

const (
	hudCatAll     hudCategory = "all"
	hudCatAction  hudCategory = "action"
	hudCatRoute   hudCategory = "route"
	hudCatPlugin  hudCategory = "plugin"
	hudCatSession hudCategory = "session"
	hudCatInbox   hudCategory = "inbox"
)

type hudItem struct {
	ID         string
	Category   hudCategory
	CatLabel   string
	Icon       string
	Title      string
	Subtitle   string
	Badge      string
	Shortcut   string
	Keywords   string
	Accent     bool
	KeepHidden bool
	Run        func()
}

type hudState struct {
	wb *Workbench

	openFlag atomic.Bool

	// Async-fetched meetings & pending Self decisions guarded by mu.
	mu          sync.RWMutex
	loading     bool
	lastFetchAt time.Time
	meetings    []api.MeetingRecord
	decisions   []api.NoosphereDecisionRecord

	// UI-thread-only interactive state.
	query       string
	lastQuery   string
	category    hudCategory
	selectedIdx int
	inputEpoch  int

	revMu sync.Mutex
	rev   *state.LocalRev

	platform *hudPlatform
}

func newHUDState(wb *Workbench) *hudState {
	hs := &hudState{
		wb:       wb,
		category: hudCatAll,
		rev:      state.NewLocalRev(),
	}
	hs.platform = newHUDPlatform(hs)
	return hs
}

func (h *hudState) localRev() *state.LocalRev {
	if h == nil {
		return nil
	}
	h.revMu.Lock()
	if h.rev == nil {
		h.rev = state.NewLocalRev()
	}
	r := h.rev
	h.revMu.Unlock()
	return r
}

func (h *hudState) notify() {
	if h == nil {
		return
	}
	h.localRev().Notify()
	if h.platform != nil {
		h.platform.invalidate()
	}
}

func (h *hudState) invalidatePlatformIfVisible() {
	if h == nil || h.platform == nil || !h.platform.isVisible() {
		return
	}
	h.platform.invalidate()
}

func (h *hudState) IsOpen() bool {
	if h == nil {
		return false
	}
	return h.openFlag.Load()
}

// Open opens the in-window Braun Spotlight Quick Command HUD overlay.
func (h *hudState) Open() {
	if h == nil {
		return
	}
	h.openFlag.Store(true)
	h.refreshAsync(false)
	h.notify()
}

// Close closes both the in-window HUD overlay and any native desktop HUD panel.
func (h *hudState) Close() {
	if h == nil {
		return
	}
	wasOpen := h.openFlag.Swap(false)
	if h.platform != nil {
		h.platform.hide()
	}
	if wasOpen {
		h.notify()
	}
}

// Toggle toggles the in-window Quick Command HUD overlay.
func (h *hudState) Toggle() {
	if h == nil {
		return
	}
	if h.IsOpen() {
		h.Close()
	} else {
		h.openFresh()
	}
}

func (h *hudState) openFresh() {
	h.mu.Lock()
	h.query = ""
	h.lastQuery = ""
	h.category = hudCatAll
	h.selectedIdx = 0
	h.inputEpoch++
	h.mu.Unlock()
	h.openFlag.Store(true)
	h.refreshAsync(false)
	h.notify()
}

// ToggleDesktopPanel opens or hides the native OS Spotlight HUD panel on desktop
// (falling back to the in-window overlay on WASM or headless tests).
func (h *hudState) ToggleDesktopPanel() {
	if h == nil {
		return
	}
	if h.platform != nil && h.platform.supported() {
		if h.platform.isVisible() {
			h.platform.hide()
			return
		}
		h.mu.Lock()
		h.query = ""
		h.lastQuery = ""
		h.category = hudCatAll
		h.selectedIdx = 0
		h.inputEpoch++
		h.mu.Unlock()
		h.refreshAsync(false)
		h.notify()
		h.platform.show()
		return
	}
	h.Toggle()
}

// ClosePlatform destroys any native desktop HUD panel on shutdown.
func (h *hudState) ClosePlatform() {
	if h == nil {
		return
	}
	h.openFlag.Store(false)
	if h.platform != nil {
		h.platform.destroy()
	}
}

// SeedData populates recent meetings and pending decisions for offline tests & snapshots.
func (h *hudState) SeedData(meetings []api.MeetingRecord, decisions []api.NoosphereDecisionRecord) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.meetings = append([]api.MeetingRecord(nil), meetings...)
	h.decisions = append([]api.NoosphereDecisionRecord(nil), decisions...)
	h.mu.Unlock()
	h.notify()
}

// SetQuery sets the search query programmatically (helpful for tests & deep links).
func (h *hudState) SetQuery(q string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.query = q
	h.lastQuery = q
	h.selectedIdx = 0
	h.inputEpoch++
	h.mu.Unlock()
	h.notify()
}

func (h *hudState) refreshAsync(force bool) {
	if h == nil || h.wb == nil || h.wb.client == nil {
		return
	}
	h.mu.Lock()
	if h.loading {
		h.mu.Unlock()
		return
	}
	if !force && !h.lastFetchAt.IsZero() && time.Since(h.lastFetchAt) < 12*time.Second {
		h.mu.Unlock()
		return
	}
	h.loading = true
	h.mu.Unlock()
	h.notify()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		var (
			wg        sync.WaitGroup
			meetings  []api.MeetingRecord
			mErr      error
			decisions api.NoosphereDecisionsResponse
			dErr      error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			meetings, mErr = h.wb.client.ListMeetings(ctx)
		}()
		go func() {
			defer wg.Done()
			decisions, dErr = h.wb.client.ListNoosphereDecisions(ctx, "", "pending")
		}()
		wg.Wait()

		h.mu.Lock()
		h.loading = false
		h.lastFetchAt = time.Now()
		if mErr == nil {
			h.meetings = meetings
		}
		if dErr == nil {
			h.decisions = decisions.Items
		}
		h.mu.Unlock()
		h.notify()
	}()
}

func (h *hudState) snapshotForRender(now time.Time, queryOverride string, useOverride bool) (items []hudItem, totalMatches int, cat hudCategory, selIdx int, loading bool) {
	if now.IsZero() {
		now = time.Now()
	}
	h.mu.Lock()
	query := h.query
	if useOverride {
		query = queryOverride
	}
	cat = h.category
	selIdx = h.selectedIdx
	loading = h.loading
	meetings := append([]api.MeetingRecord(nil), h.meetings...)
	decisions := append([]api.NoosphereDecisionRecord(nil), h.decisions...)
	h.mu.Unlock()

	filtered := h.buildFilteredItems(now, query, cat, meetings, decisions)
	totalMatches = len(filtered)
	items = filtered
	if len(items) > maxHUDDisplayItems {
		items = items[:maxHUDDisplayItems]
	}
	if len(items) == 0 {
		selIdx = 0
	} else {
		if selIdx < 0 {
			selIdx = 0
		}
		if selIdx >= len(items) {
			selIdx = len(items) - 1
		}
	}
	return items, totalMatches, cat, selIdx, loading
}

func (h *hudState) moveSelection(now time.Time, delta int) {
	items, _, _, selIdx, _ := h.snapshotForRender(now, "", false)
	next := selIdx + delta
	if len(items) == 0 {
		next = 0
	} else {
		if next < 0 {
			next = len(items) - 1
		} else if next >= len(items) {
			next = 0
		}
	}
	h.mu.Lock()
	h.selectedIdx = next
	h.mu.Unlock()
	h.localRev().Bump()
}

func (h *hudState) runItem(item hudItem, nativePanel bool) {
	h.Close()
	if nativePanel && h.wb != nil && !item.KeepHidden {
		h.wb.FocusMainWindow()
	}
	if item.Run != nil {
		item.Run()
	}
}

func (h *hudState) executeSelected(now time.Time, nativePanel bool) {
	items, _, _, selIdx, _ := h.snapshotForRender(now, "", false)
	if len(items) > 0 && selIdx >= 0 && selIdx < len(items) {
		h.runItem(items[selIdx], nativePanel)
	}
}

// ViewOverlay renders the Braun ET66 Spotlight Quick Command HUD inside the main window.
func (h *hudState) ViewOverlay() {
	c := ui.Current()
	if h == nil || c == nil {
		return
	}
	rev := h.localRev()
	rev.BindUIContext(c)

	openMemo := ui.NewMemo(func() bool {
		rev.Track()
		return h.IsOpen()
	})

	ui.Show(openMemo, func() {
		ui.Overlay(func() {
			ui.Column().Key("quick-hud-backdrop").
				Style(
					style.Width(style.Fill),
					style.Height(style.Fill),
					style.Align(style.Center),
					style.Justify(style.Start),
					style.Padding(84, 24, 36, 24),
					style.Background(theme.ColorOverlayBackdrop),
				).
				Children(func() {
					panel := h.renderCard(false)
					panel.OnPressOutside(func() {
						h.Close()
					})
				})
		})
	})
}

// ViewWindow renders the standalone native desktop Spotlight HUD panel window.
func (h *hudState) ViewWindow() {
	c := ui.Current()
	if h == nil || c == nil {
		return
	}
	h.localRev().BindUIContext(c)
	if h.wb != nil && h.wb.store != nil {
		h.wb.store.BindUIContext(c)
		theme.BindWindowTheme(c, h.wb.store.DarkSig())
	}
	c.Root().Style(style.Background(style.Transparent))
	h.renderCard(true)
}

func (h *hudState) renderCard(nativePanel bool) ui.Element {
	c := ui.Current()
	rev := h.localRev()
	sizeReader := c.Size()
	var darkSig *ui.Signal[bool]
	if h.wb != nil && h.wb.store != nil {
		darkSig = h.wb.store.DarkSig()
	}

	h.mu.RLock()
	initialQuery := h.query
	h.mu.RUnlock()
	querySig := ui.NewSignal(initialQuery).OwnedWrite()

	// Sync external programmatic query resets (openFresh / SetQuery) into querySig.
	ui.Watch(func() int {
		rev.Track()
		h.mu.RLock()
		ep := h.inputEpoch
		h.mu.RUnlock()
		return ep
	}, func(_, _ int) {
		h.mu.RLock()
		q := h.query
		h.mu.RUnlock()
		if querySig.Peek() != q {
			querySig.Set(q)
		}
	})

	// Mirror interactive typing from querySig back into hudState so keyboard nav stays in sync.
	ui.Watch(querySig.Get, func(q, _ string) {
		h.mu.Lock()
		changedSel := false
		h.query = q
		if q != h.lastQuery {
			h.lastQuery = q
			if h.selectedIdx != 0 {
				h.selectedIdx = 0
				changedSel = true
			}
		}
		h.mu.Unlock()
		if changedSel {
			rev.Bump()
		}
	})

	loadingMemo := ui.NewMemo(func() bool {
		rev.Track()
		h.mu.RLock()
		l := h.loading
		h.mu.RUnlock()
		return l
	})

	cardAttrs := []style.Attr{
		style.Radius(14),
		style.Background(theme.ColorCardBg),
		style.BorderWidth(1),
		style.BorderColor(theme.ColorBorderStrong),
		style.Overflow(style.Clip),
	}
	if nativePanel {
		cardAttrs = append(cardAttrs, style.Width(style.Fill), style.Height(style.Fill))
	} else {
		cardAttrs = append(cardAttrs, style.Dynamic(func() style.Attr {
			sz := sizeReader.Get()
			cardW := float32(hudPanelWidth)
			cardH := float32(hudPanelHeight)
			if sz.Width > 0 {
				if sz.Width-48 < cardW {
					cardW = max(float32(360), sz.Width-48)
				}
				if sz.Height > 0 && sz.Height-120 < cardH {
					cardH = max(float32(340), sz.Height-120)
				}
			}
			shadowCol := style.RGBA(12, 14, 18, 0.34)
			if darkSig != nil && darkSig.Get() {
				shadowCol = style.RGBA(0, 0, 0, 0.68)
			}
			return style.Of(
				style.Width(cardW),
				style.Height(cardH),
				style.Shadow(style.BoxShadow{X: 0, Y: 24, Blur: 56, Spread: -10, Color: shadowCol}),
			)
		}))
	}

	card := ui.Column().Key("quick-hud-card").
		Style(cardAttrs...).
		Role(ui.RoleDialog).
		Label("星序 · 快捷指挥").
		OverlayShortcut(0, ui.KeyEscape, func() { h.Close() }).
		OverlayShortcut(0, ui.KeyBack, func() { h.Close() }).
		OverlayShortcut(0, ui.KeyDown, func() { h.moveSelection(c.Now(), 1) }).
		OverlayShortcut(0, ui.KeyUp, func() { h.moveSelection(c.Now(), -1) }).
		OverlayShortcut(0, ui.KeyEnter, func() { h.executeSelected(c.Now(), nativePanel) })

	trackDataSignals := func() {
		rev.Track()
		_ = querySig.Get()
		if h.wb != nil {
			h.wb.localRev().Track()
			h.wb.shortcutLocalRev().Track()
			if h.wb.store != nil {
				_ = h.wb.store.SessionsSig().Get()
				_ = h.wb.store.ApprovalsSig().Get()
				_ = h.wb.store.PluginsSig().Get()
				_ = h.wb.store.CollabSig().Get()
				_ = h.wb.store.NoosphereSig().Get()
				_ = h.wb.store.DarkSig().Get()
			}
		}
	}

	card.Children(func() {
		// 1. Top Search Header (stable mounted so typing never loses focus)
		header := ui.Row().Key("quick-hud-header").
			Style(
				style.Width(style.Fill),
				style.Height(54),
				style.Padding(0, 14),
				style.Gap(10),
				style.Align(style.Center),
				style.Background(theme.ColorSidebarBg),
				style.BorderColor(theme.ColorBorder),
				style.NoShrink(true),
				style.BorderWidth(0, 0, 1, 0),
			)
		if nativePanel {
			header.DragWindow()
		}
		header.Children(func() {
			ui.Box().
				Style(
					style.Width(28),
					style.Height(28),
					style.Radius(7),
					style.Background(theme.ColorOrangeSoft),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.NoShrink(true),
				).
				Children(func() {
					if ic := theme.Icon("search"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(14), style.TextColor(theme.ColorOrange))
					}
				})

			ui.Box().
				Style(style.Padding(2, 7), style.Radius(5), style.Background(theme.ColorOrangeSoft), style.NoShrink(true)).
				Children(func() {
					ui.Text("快捷指挥").
						Style(style.FontSize(11), style.FontWeight(700), style.TextColor(theme.ColorOrange), style.SingleLine(true))
				})

			ui.TextInputBase(querySig).
				Search().
				Placeholder("搜索会话、项目、Bot、插件或命令…").
				OnTextKey(func(k ui.TextKey) bool {
					if k.Mods != 0 {
						return false
					}
					switch k.Key {
					case ui.KeyDown:
						h.moveSelection(c.Now(), 1)
						return true
					case ui.KeyUp:
						h.moveSelection(c.Now(), -1)
						return true
					case ui.KeyEnter:
						h.executeSelected(c.Now(), nativePanel)
						return true
					case ui.KeyEscape:
						h.Close()
						return true
					}
					return false
				}).
				Key("quick-hud-input").
				Style(
					style.Grow(1),
					style.MinWidth(0),
					style.FontSize(14.5),
					style.TextColor(theme.ColorInk),
					style.PlaceholderColor(theme.ColorSubtle),
				).
				AutoFocus().
				Label("快捷指挥搜索")

			ui.Show(loadingMemo, func() {
				theme.LiveSpinner(theme.Adaptive(), 14)
			})

			// Dynamic keycap badge reflecting live quickHud shortcut
			ui.Dynamic(func() {
				if h.wb != nil {
					h.wb.shortcutLocalRev().Track()
				}
				badge := "ALT+SPACE"
				if h.wb != nil {
					if b := strings.ToUpper(strings.TrimSpace(h.wb.ShortcutBinding("quickHud"))); b != "" {
						badge = b
					}
				}
				hudKeycapBadge(badge)
			})

			// Close button
			ui.ButtonBase().Key("quick-hud-close").
				Style(
					style.Width(26),
					style.Height(26),
					style.Radius(7),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Background(theme.ColorCardBg),
					style.BorderWidth(1),
					style.BorderColor(theme.ColorBorder),
					style.Hover(style.Background(theme.ColorCardHover)),
					style.Cursor(style.CursorPointer),
				).
				Label("关闭快捷指挥").
				Tooltip("关闭 (Esc)").
				OnClick(func() {
					h.Close()
				}).
				Children(func() {
					if ic := theme.Icon("x"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(12), style.TextColor(theme.ColorMuted))
					}
				})
		})

		// 2. Category Filter Strip
		ui.Row().Key("quick-hud-cats").
			Style(
				style.Width(style.Fill),
				style.Padding(8, 14),
				style.Gap(6),
				style.Align(style.Center),
				style.Background(theme.ColorCanvasBg),
				style.BorderColor(theme.ColorBorder),
				style.NoShrink(true),
				style.BorderWidth(0, 0, 1, 0),
			).
			Children(func() {
				cats := []struct {
					id    hudCategory
					label string
				}{
					{hudCatAll, "全部"},
					{hudCatAction, "快捷动作"},
					{hudCatRoute, "工作台"},
					{hudCatPlugin, "插件"},
					{hudCatSession, "会话与项目"},
					{hudCatInbox, "会议与待决"},
				}
				ui.Dynamic(func() {
					trackDataSignals()
					items, totalMatches, cat, _, _ := h.snapshotForRender(c.Now(), querySig.Get(), true)
					for _, ct := range cats {
						ct := ct
						active := cat == ct.id
						chipAttrs := []style.Attr{
							style.Height(24),
							style.Padding(0, 9),
							style.Radius(6),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.BorderWidth(1),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						}
						fg := theme.ColorMuted
						weight := style.Weight(500)
						if active {
							chipAttrs = append(chipAttrs, style.Background(theme.ColorOrangeSoft), style.BorderColor(theme.ColorOrange))
							fg = theme.ColorOrange
							weight = 650
						} else {
							chipAttrs = append(chipAttrs,
								style.Background(theme.ColorCardBg),
								style.BorderColor(theme.ColorBorder),
								style.Hover(style.Background(theme.ColorCardHover)),
							)
						}
						ui.ButtonBase().Key("hud-cat-" + string(ct.id)).
							Style(chipAttrs...).
							Label(ct.label).
							OnClick(func() {
								h.mu.Lock()
								h.category = ct.id
								h.selectedIdx = 0
								h.mu.Unlock()
								rev.Bump()
							}).
							Children(func() {
								ui.Text(ct.label).Style(style.FontSize(11), style.FontWeight(weight), style.TextColor(fg), style.SingleLine(true))
							})
					}
					ui.Spacer()
					if totalMatches > len(items) {
						ui.Textf("%d / %d 项", len(items), totalMatches).
							Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(theme.ColorSubtle), style.SingleLine(true))
					} else {
						ui.Textf("%d 项", totalMatches).
							Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(theme.ColorSubtle), style.SingleLine(true))
					}
				})
			})

		// 3. Scrollable Results List (flex-fills cleanly between filter strip and pinned footer)
		ui.ScrollView().Key("quick-hud-results-scroll").
			Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip), style.Background(theme.ColorCardBg)).
			Children(func() {
				ui.Column().Key("quick-hud-results-col").
					Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(3)).
					Children(func() {
						ui.Dynamic(func() {
							trackDataSignals()
							items, _, _, selIdx, _ := h.snapshotForRender(c.Now(), querySig.Get(), true)
							if len(items) == 0 {
								ui.Column().
									Style(style.Width(style.Fill), style.Padding(36, 16), style.Gap(6), style.Align(style.Center)).
									Children(func() {
										if ic := theme.Icon("search"); ic != nil {
											ui.Icon(ic).Style(style.FontSize(22), style.TextColor(theme.ColorSubtle))
										}
										ui.Text("未找到匹配的命令、插件、项目或会话").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(theme.ColorMuted))
										ui.Text("试试输入「识海」「Bot」「会议」「Draw.io」或「设置」").Style(style.FontSize(11.5), style.TextColor(theme.ColorSubtle))
									})
								return
							}

							for i := 0; i < len(items); i++ {
								idx := i
								item := items[i]
								selected := idx == selIdx

								rowAttrs := []style.Attr{
									style.Width(style.Fill),
									style.MinHeight(44),
									style.Padding(7, 11),
									style.Gap(10),
									style.Radius(9),
									style.Align(style.Center),
									style.BorderWidth(1),
									style.Cursor(style.CursorPointer),
								}
								if selected {
									rowAttrs = append(rowAttrs, style.Background(theme.ColorSelectedBg), style.BorderColor(theme.ColorBorderStrong))
								} else {
									rowAttrs = append(rowAttrs,
										style.Background(style.Transparent),
										style.BorderColor(style.Transparent),
										style.Hover(style.Background(theme.ColorCardHover)),
									)
								}

								row := ui.ButtonBase().Key("hud-item-" + item.ID).
									Style(rowAttrs...).
									Label(item.Title).
									OnClick(func() {
										h.runItem(item, nativePanel)
									})

								row.Children(func() {
									// Active Braun orange left indicator bar
									if selected {
										ui.Box().
											Style(style.Width(3), style.Height(22), style.Radius(2), style.Background(theme.ColorOrange), style.NoShrink(true))
									} else {
										ui.Box().Style(style.Width(3), style.Height(22), style.NoShrink(true))
									}

									// Item icon badge
									icBg := theme.ColorWellBg
									icFg := theme.ColorMuted
									if selected || item.Accent {
										icBg = theme.ColorOrangeSoft
										icFg = theme.ColorOrange
									}
									ui.Box().
										Style(style.Width(28), style.Height(28), style.Radius(7), style.Background(icBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
										Children(func() {
											if ic := theme.Icon(item.Icon); ic != nil {
												ui.Icon(ic).Style(style.FontSize(14), style.TextColor(icFg))
											}
										})

									// Title + Subtitle
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
										ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
											titleWeight := style.Weight(550)
											if selected {
												titleWeight = 650
											}
											ui.Text(item.Title).
												Style(style.FontSize(12.5), style.FontWeight(titleWeight), style.TextColor(theme.ColorInk), style.SingleLine(true), style.Ellipsis("…"))
											if item.Badge != "" {
												bBg := theme.ColorWellBg
												bFg := theme.ColorMuted
												if item.Accent {
													bBg = theme.ColorOrangeSoft
													bFg = theme.ColorOrange
												}
												ui.Box().
													Style(style.Padding(1, 6), style.Radius(4), style.Background(bBg), style.NoShrink(true)).
													Children(func() {
														ui.Text(item.Badge).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(bFg), style.SingleLine(true))
													})
											}
										})
										if item.Subtitle != "" {
											ui.Text(item.Subtitle).
												Style(style.FontSize(11), style.TextColor(theme.ColorMuted), style.SingleLine(true), style.Ellipsis("…"))
										}
									})

									// Right metadata: category tag + shortcut keycap
									ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
										ui.Box().
											Style(style.Padding(2, 6), style.Radius(5), style.Background(theme.ColorWellBg)).
											Children(func() {
												ui.Text(item.CatLabel).Style(style.FontSize(10), style.TextColor(theme.ColorMuted), style.SingleLine(true))
											})
										if item.Shortcut != "" {
											hudKeycapBadge(item.Shortcut)
										}
									})
								})
							}
						})
					})
			})

		// 4. Braun Footer Hint Strip
		ui.Row().Key("quick-hud-footer").
			Style(
				style.Width(style.Fill),
				style.Height(34),
				style.Padding(0, 14),
				style.Gap(14),
				style.Align(style.Center),
				style.Background(theme.ColorSidebarBg),
				style.BorderColor(theme.ColorBorder),
				style.NoShrink(true),
				style.BorderWidth(1, 0, 0, 0),
			).
			Children(func() {
				hudFooterHint("↑↓", "选择")
				hudFooterHint("↵", "执行")
				hudFooterHint("ESC", "关闭")
				ui.Spacer()
				ui.Text("快捷指挥 · 星序 Braun Spotlight · 全域直达").
					Style(style.Font("monospace"), style.FontSize(10), style.TextColor(theme.ColorSubtle), style.SingleLine(true))
			})
	})

	return card
}

func hudKeycapBadge(key string) {
	ui.Box().
		Style(
			style.Padding(2, 6),
			style.Radius(5),
			style.Background(theme.ColorCardBg),
			style.BorderWidth(1),
			style.BorderColor(theme.ColorBorderStrong),
			style.NoShrink(true),
		).
		Children(func() {
			ui.Text(key).
				Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(650), style.TextColor(theme.ColorMuted), style.SingleLine(true))
		})
}

func hudFooterHint(key, label string) {
	ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		hudKeycapBadge(key)
		ui.Text(label).Style(style.FontSize(10.5), style.TextColor(theme.ColorMuted), style.SingleLine(true))
	})
}

func (h *hudState) buildFilteredItems(
	now time.Time,
	rawQuery string,
	cat hudCategory,
	meetings []api.MeetingRecord,
	decisions []api.NoosphereDecisionRecord,
) []hudItem {
	all := h.buildAllItems(now, meetings, decisions)
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	tokens := strings.Fields(q)

	out := make([]hudItem, 0, len(all))
	for _, it := range all {
		if cat != hudCatAll && it.Category != cat {
			continue
		}
		if len(tokens) > 0 {
			hay := strings.ToLower(it.Title + " " + it.Subtitle + " " + it.CatLabel + " " + it.Badge + " " + it.Keywords + " " + it.ID)
			matched := true
			for _, tok := range tokens {
				if !strings.Contains(hay, tok) {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func (h *hudState) buildAllItems(
	now time.Time,
	meetings []api.MeetingRecord,
	decisions []api.NoosphereDecisionRecord,
) []hudItem {
	wb := h.wb
	if wb == nil {
		return nil
	}

	var (
		dark             bool
		storeCatalog     []api.PluginSummary
		enabledPlugins   map[string]bool
		approvals        []api.Approval
		bots             []api.BotSummary
		projects         []api.Project
		allSessions      []api.Session
		officeKeys       map[string]bool
		officeWorkspaces map[string]bool
		pendingNoo       int
	)
	wb.store.Read(func(st *state.State) {
		dark = st.Dark
		storeCatalog = append([]api.PluginSummary(nil), st.PluginCatalog...)
		enabledPlugins = make(map[string]bool, len(st.EnabledPlugins))
		for k, v := range st.EnabledPlugins {
			enabledPlugins[k] = v
		}
		for _, ap := range st.Approvals {
			if ap.State == "" || ap.State == "pending" {
				approvals = append(approvals, ap)
			}
		}
		bots = append([]api.BotSummary(nil), st.Bots...)
		projects = append([]api.Project(nil), st.Projects...)
		// Full unpolluted session pool: never affected by sidebar search query, scope, or time filter.
		allSessions = make([]api.Session, 0, len(st.Sessions))
		for _, s := range st.Sessions {
			if s.Archived || state.IsHiddenRailSession(s) {
				continue
			}
			allSessions = append(allSessions, s)
		}
		officeKeys = make(map[string]bool, len(st.OfficeProjectKeys))
		for k, v := range st.OfficeProjectKeys {
			if v {
				officeKeys[k] = true
			}
		}
		officeWorkspaces = make(map[string]bool, len(st.OfficeProjectWorkspaces))
		for k, v := range st.OfficeProjectWorkspaces {
			if v {
				officeWorkspaces[k] = true
			}
		}
		pendingNoo = st.Noosphere.Glance.PendingCount
	})
	sort.Slice(approvals, func(i, j int) bool { return approvals[i].ID < approvals[j].ID })
	sort.Slice(allSessions, func(i, j int) bool {
		ti := firstNonEmptyStr(allSessions[i].UpdatedAt, allSessions[i].CreatedAt)
		tj := firstNonEmptyStr(allSessions[j].UpdatedAt, allSessions[j].CreatedAt)
		if ti != tj {
			return ti > tj
		}
		return allSessions[i].Key() < allSessions[j].Key()
	})
	sort.Slice(projects, func(i, j int) bool {
		ni := strings.ToLower(firstNonEmptyStr(projects[i].ProjectName, projects[i].Workspace, projects[i].ID))
		nj := strings.ToLower(firstNonEmptyStr(projects[j].ProjectName, projects[j].Workspace, projects[j].ID))
		if ni != nj {
			return ni < nj
		}
		return projects[i].ID < projects[j].ID
	})

	plugins := mergeHUDPlugins(storeCatalog, enabledPlugins)
	noosphereAllowed := isHUDPluginAllowed(enabledPlugins, "workspace-noosphere")
	meetingsAllowed := isHUDPluginAllowed(enabledPlugins, "workspace-meetings")

	items := make([]hudItem, 0, 80+len(allSessions)+len(projects))

	// 1. Quick Actions
	themeSub := "切换至 Braun ET66 深色模式"
	if dark {
		themeSub = "切换至 Braun ET66 浅色模式"
	}
	items = append(items,
		hudItem{
			ID: "act-new-session", Category: hudCatAction, CatLabel: "动作", Icon: "plus",
			Title: "新建会话", Subtitle: "在当前项目创建全新 Agent 对话会话",
			Shortcut: wb.ShortcutBinding("newSession"), Keywords: "new session chat create 新建 对话", Accent: true,
			Run: func() {
				wb.Navigate(state.RouteChat, "")
				wb.CreateNewSession("")
			},
		},
	)
	if meetingsAllowed {
		items = append(items, hudItem{
			ID: "act-quick-record", Category: hudCatAction, CatLabel: "动作", Icon: "mic",
			Title: "开始会议录音", Subtitle: "一键启停原生双轨录音并弹出悬浮胶囊",
			Shortcut: wb.ShortcutBinding("startMeetingRecording"), Keywords: "record meeting audio mic 录音 会议 胶囊", Accent: true,
			Run: func() {
				wb.TriggerQuickRecordWithCapsule()
			},
		})
	}
	if wb.HasClassicWails() {
		items = append(items, hudItem{
			ID: "act-launch-wails", Category: hudCatAction, CatLabel: "动作", Icon: "globe",
			Title: "打开经典版（Wails WebView）", Subtitle: "启动保留的旧版 Wails 桌面客户端（Astrorder-Wails.exe）",
			Badge: "Wails", Keywords: "wails legacy classic webview 经典 旧版 备用 桌面", KeepHidden: true,
			Run: func() {
				if err := wb.LaunchClassicWails(); err != nil {
					wb.FocusMainWindow()
				}
			},
		})
	}
	if noosphereAllowed {
		items = append(items, hudItem{
			ID: "act-constellation", Category: hudCatAction, CatLabel: "动作", Icon: "orbit",
			Title: "打开识海脉络", Subtitle: "GPU 3D 分层认知拓扑画布与关系检视器",
			Badge: "3D", Keywords: "noosphere constellation graph topology 识海 脉络 拓扑",
			Run: func() {
				wb.Navigate(state.RouteNoosphere, state.NoosphereTabConstellation)
			},
		})
	}
	items = append(items,
		hudItem{
			ID: "act-theme", Category: hudCatAction, CatLabel: "动作", Icon: "theme-moon",
			Title: "切换深浅主题", Subtitle: themeSub,
			Shortcut: wb.ShortcutBinding("toggleTheme"), Keywords: "theme dark light appearance 主题 深色 浅色",
			Run: func() { wb.ToggleTheme() },
		},
		hudItem{
			ID: "act-settings", Category: hudCatAction, CatLabel: "动作", Icon: "settings",
			Title: "打开设置", Subtitle: "13 面板原生设置中心（模型、密钥库、脱敏、插件、诊断）",
			Shortcut: wb.ShortcutBinding("settings"), Keywords: "settings preferences config 设置 配置",
			Run: func() { wb.OpenSettings(state.SettingsTabGeneral) },
		},
	)
	if meetingsAllowed {
		items = append(items, hudItem{
			ID: "act-capsule", Category: hudCatAction, CatLabel: "动作", Icon: "mic",
			Title: "切换录音悬浮胶囊", Subtitle: "显示或隐藏桌面透明悬浮录音胶囊",
			Keywords: "capsule floating recorder 胶囊 悬浮",
			Run:      func() { wb.ToggleRecordingCapsule() },
		})
	}
	items = append(items,
		hudItem{
			ID: "act-perf-hud", Category: hudCatAction, CatLabel: "动作", Icon: "activity",
			Title: "切换性能监控 HUD", Subtitle: "显示或隐藏 Braun LCD 帧率与内存监控条",
			Shortcut: wb.ShortcutBinding("togglePerfHud"), Keywords: "perf hud fps memory 性能 监控",
			Run: func() { wb.TogglePerfHUD() },
		},
	)

	// 2. Pending Self Decisions & Agent Approvals (surfaced prominently!)
	for _, ap := range approvals {
		ap := ap
		title := strings.TrimSpace(ap.Title)
		if title == "" {
			title = "待审批操作 · " + ap.ID
		}
		items = append(items, hudItem{
			ID: "approval-" + ap.ID, Category: hudCatInbox, CatLabel: "待审批", Icon: "approval-strict",
			Title: title, Subtitle: strings.TrimSpace(ap.Detail),
			Badge: "审批", Keywords: "approval pending inbox 审批 待办", Accent: true,
			Run: func() {
				if ap.AgentID != "" && ap.SessionID != "" {
					wb.OpenSessionInChat(ap.AgentID, ap.SessionID)
				} else {
					wb.Navigate(state.RouteInbox, "")
				}
			},
		})
	}
	if noosphereAllowed {
		for _, dec := range decisions {
			dec := dec
			items = append(items, hudItem{
				ID: "decision-" + dec.ID, Category: hudCatInbox, CatLabel: "待决决策", Icon: "brain",
				Title: dec.Title, Subtitle: firstNonEmptyStr(dec.StanceSummary, dec.Verdict, "前往识海推演决策账本进行校准"),
				Badge: "待决", Keywords: "decision self council noosphere 决策 识海 推演 分身", Accent: true,
				Run: func() {
					wb.Navigate(state.RouteNoosphere, state.NoosphereTabCouncil)
				},
			})
		}
	}

	// 3. All Top-Level Routes & Key Workspaces (gated by enabled plugins & AppProfile)
	nooBadge := ""
	if pendingNoo > 0 {
		nooBadge = fmt.Sprintf("%d 待决", pendingNoo)
	}
	pluginCountBadge := ""
	if len(plugins) > 0 {
		pluginCountBadge = fmt.Sprintf("%d", len(plugins))
	}
	routes := []struct {
		id, icon, title, sub, badge, shortcut, kw, pluginID string
		route                                               state.Route
		subTab                                              string
	}{
		{"rt-chat", "chat", "会话工作台", "多 Agent 实时对话、项目会话树与右侧 Sidecar", "", "Ctrl+1", "chat sessions 会话 对话", "", state.RouteChat, ""},
		{"rt-noosphere", "noosphere", "识海 · 总览", "个人认知中枢、待确认记忆、日程雷达与未闭环事项", nooBadge, "Ctrl+2", "noosphere pulse overview 识海 总览 脉冲", "workspace-noosphere", state.RouteNoosphere, state.NoosphereTabPulse},
		{"rt-noosphere-flow", "brain", "识海 · 分身", "数字分身状态、自我收件箱、梦境整理与战情简报", "", "", "noosphere flow self twin mindstream 识海 分身 自我 收件箱", "workspace-noosphere", state.RouteNoosphere, state.NoosphereTabFlow},
		{"rt-noosphere-council", "sparkle", "识海 · 推演", "智囊多视角推演、拟笔代写与决策账本复盘", "", "", "noosphere council ghostwrite decision 识海 推演 智囊 代写 决策", "workspace-noosphere", state.RouteNoosphere, state.NoosphereTabCouncil},
		{"rt-noosphere-constellation", "orbit", "识海 · 脉络", "GPU 3D 分层认知星图与实体关系检视器", "3D", "", "noosphere constellation orrery graph 识海 脉络 星图 拓扑", "workspace-noosphere", state.RouteNoosphere, state.NoosphereTabConstellation},
		{"rt-noosphere-codex", "book", "识海 · 准则", "核心红线准则、长期记忆、知识库与工具挂载", "", "", "noosphere codex principle memory knowledge 识海 准则 记忆 知识", "workspace-noosphere", state.RouteNoosphere, state.NoosphereTabCodex},
		{"rt-inbox", "tasks", "待办与审批收件箱", "个人待办、定时任务与 Agent 审批统一收口", "", "Ctrl+3", "inbox todo schedule 待办 收件箱", "", state.RouteInbox, ""},
		{"rt-meetings", "mic", "会议与实时录音", "原生双轨录音、远程音频伴侣与音频波形播放器", "", "Ctrl+4", "meetings recording audio 会议 录音", "workspace-meetings", state.RouteMeetings, ""},
		{"rt-collab", "bot", "协作与群聊（Bot / IM 桥接）", "专职机器人、多 Agent 群聊舞台、微信/钉钉/Telegram 桥接", "", "Ctrl+5", "collab bots groups im bridge 协作 群聊 机器人", "", state.RouteCollab, state.CollabTabBots},
		{"rt-ops", "activity", "运维与开发者插件套件", "统一监控、账号配额、堡垒机 SSH、Colab GPU、GitLab CI、DBX", "", "Ctrl+6", "ops monitor accounts bastion colab gitlab dbx 运维 监控", "workspace-monitor", state.RouteOps, state.OpsTabMonitor},
		{"rt-plugins", "layers", "插件与扩展中心", "官方插件与动态第三方 ESM 扩展管理与直达", pluginCountBadge, "Ctrl+7", "plugins extensions marketplace 插件 扩展", "", state.RoutePlugins, ""},
		{"rt-settings-models", "cube", "设置 · 模型与服务", "AI 供应商、默认/嵌入模型与本地内核状态", "", "", "settings models providers 模型 供应商", "", state.RouteSettings, state.SettingsTabModels},
		{"rt-settings-secrets", "approval-strict", "设置 · 密钥库 Vault", "零暴露凭据管理、轮换与访问审计", "", "", "settings secrets vault 密钥 凭据", "", state.RouteSettings, state.SettingsTabSecrets},
		{"rt-settings-diagnostics", "activity", "设置 · 性能与诊断", "原生 P50/P95 帧率与内存遥测仪表盘", "", "", "settings diagnostics perf 诊断 性能", "", state.RouteSettings, state.SettingsTabDiagnostics},
		{"rt-ops-bastion", "terminal", "堡垒机 SSH（右侧边栏）", "在会话右侧边栏打开 SSH 终端桥接、高危命令审批与审计日志", "", "", "bastion ssh terminal 堡垒机 终端", "bastion-ssh", state.RouteOps, state.OpsTabBastion},
		{"rt-ops-colab", "lightning", "Colab GPU 算力台", "按需 WebView 打开 Google Colab GPU 算力队列、抢卡与实时日志", "Web", "", "colab gpu compute 算力 训练", "colab-compute", state.RouteOps, state.OpsTabColab},
		{"rt-ops-gitlab", "git-branch", "GitLab CI（右侧边栏）", "在会话右侧边栏查看 GitLab 流水线、作业与失败日志", "", "", "gitlab ci pipeline 流水线", "gitlab-ci-viewer", state.RouteOps, state.OpsTabGitLab},
		{"rt-ops-sentinel", "eye", "网页哨兵", "按需 WebView 打开 OA 待审 Diff、网页变更与价格趋势追踪", "Web", "", "web sentinel oa diff 网页哨兵 哨兵", "web-sentinel", state.RouteOps, state.OpsTabWebSentinel},
		{"rt-ops-accounts", "sliders", "Agent 多账号与配额池", "Antigravity / Codex / Grok 账号切换与配额监控", "", "", "accounts quota agy 账号 配额", "workspace-agent-accounts", state.RouteOps, state.OpsTabAccounts},
		{"rt-ops-dbx", "file-code", "DBX 数据库查询（右侧边栏）", "在会话右侧边栏浏览数据库连接、执行 SQL 与检视结果集", "", "", "dbx sql database 数据库", "dbx-viewer", state.RouteOps, state.OpsTabDBX},
		{"rt-collab-im", "wifi", "IM 消息通道桥接", "按需 WebView 打开微信 iLink 扫码绑定、钉钉与 Telegram 路由管理", "Web", "", "im bridge wechat dingtalk telegram 微信 钉钉 通道", "im-bridge", state.RouteCollab, state.CollabTabIMBridge},
		{"rt-collab-studio", "sparkles", "工位大厅", "按需 WebView 打开全景 2.5D Live2D 工位实景与协作舞台", "Web", "", "studio floor desk stage collab robot avatar 工位 大厅 小剧场", "workspace-studio", state.RouteCollab, state.CollabTabStage},
	}
	isOfficeProfile := wb.AppProfile() == "office"
	for _, rt := range routes {
		rt := rt
		if isOfficeProfile && isDevOnlyHUDRoute(rt.id) {
			continue
		}
		if !isHUDPluginAllowed(enabledPlugins, rt.pluginID) {
			continue
		}
		items = append(items, hudItem{
			ID: rt.id, Category: hudCatRoute, CatLabel: "工作台", Icon: rt.icon,
			Title: rt.title, Subtitle: rt.sub, Badge: rt.badge, Shortcut: rt.shortcut, Keywords: rt.kw,
			Run: func() {
				if rt.route == state.RouteSettings {
					wb.OpenSettings(rt.subTab)
				} else {
					wb.Navigate(rt.route, rt.subTab)
				}
			},
		})
	}
	if noosphereAllowed && isHUDPluginAllowed(enabledPlugins, "workspace-noosphere-avatar") {
		if _, ok := plugins_host.LookupWebViewPluginPage("workspace-noosphere-avatar"); ok {
			items = append(items, hudItem{
				ID: "rt-noosphere-avatar", Category: hudCatRoute, CatLabel: "工作台", Icon: "mic",
				Title: "识海化身 · 全息语音球", Subtitle: "全屏打开全息语音球、双全工语音与常驻管家（支持自主收起）",
				Badge: "全屏", Keywords: "noosphere avatar voice sphere 识海 化身 语音球 管家",
				Run: func() {
					wb.OpenNoosphereAvatar("")
				},
			})
		}
	}

	// 4. Specialist Bots (hydrated from st.Bots)
	for _, bot := range bots {
		bot := bot
		title := firstNonEmptyStr(bot.Name, bot.Slug, bot.ID)
		if title == "" {
			continue
		}
		icon := bot.Icon
		if theme.Icon(icon) == nil {
			icon = "bot"
		}
		badge := "Bot"
		if bot.OfficeMode {
			badge = "办公 Bot"
		}
		items = append(items, hudItem{
			ID: "bot-" + firstNonEmptyStr(bot.ID, bot.Slug, title), Category: hudCatRoute, CatLabel: "Bot", Icon: icon,
			Title: title, Subtitle: firstNonEmptyStr(bot.Description, bot.Workspace, "打开专职机器人工作台与任务派单"),
			Badge: badge, Keywords: bot.ID + " " + bot.Slug + " " + bot.Workspace + " bot 机器人 专职",
			Run: func() {
				wb.OpenBot(bot.ID)
			},
		})
	}

	// 5. Official Plugins + Dynamic Extensions (filter out explicitly disabled entries)
	for _, pl := range plugins {
		pl := pl
		if !isHUDPluginAllowed(enabledPlugins, pl.ID) {
			continue
		}
		badge := "已启用"
		if !pl.Enabled {
			badge = "未启用"
		}
		icon := pl.Icon
		if theme.Icon(icon) == nil {
			icon = "layers"
		}
		items = append(items, hudItem{
			ID: "plugin-" + pl.ID, Category: hudCatPlugin, CatLabel: "插件", Icon: icon,
			Title: firstNonEmptyStr(pl.Name, pl.ID), Subtitle: pl.Description,
			Badge: badge, Keywords: pl.ID + " " + pl.Category + " " + pl.Source + " plugin 插件",
			Run: func() {
				wb.OpenPluginBySummary(pl)
			},
		})
	}

	// 6. All Live Sessions (untruncated before query filtering so older sessions stay searchable!)
	for _, s := range allSessions {
		s := s
		title := firstNonEmptyStr(s.Title, s.ID)
		sub := strings.TrimSpace(s.ProjectName)
		if s.Workspace != "" {
			if sub != "" {
				sub += " · " + s.Workspace
			} else {
				sub = s.Workspace
			}
		}
		badge := ""
		if s.Status == "running" {
			badge = "运行中"
		} else if s.Status == "waiting_approval" {
			badge = "待审批"
		}
		items = append(items, hudItem{
			ID: "sess-" + s.Key(), Category: hudCatSession, CatLabel: "会话", Icon: "chat",
			Title: title, Subtitle: sub, Badge: badge,
			Keywords: s.AgentID + " " + s.ProjectName + " " + s.WorktreeBranch + " session 会话",
			Accent:   s.Status == "running" || s.Status == "waiting_approval",
			Run: func() {
				wb.OpenSessionInChat(s.AgentID, s.ID)
			},
		})
	}

	// 7. All Projects (untruncated before query filtering, with Office badge when applicable)
	seenProj := make(map[string]bool, len(projects))
	for _, pr := range projects {
		pr := pr
		key := firstNonEmptyStr(pr.ID, pr.ProjectID, pr.Workspace)
		if key == "" || seenProj[key] {
			continue
		}
		seenProj[key] = true

		title := firstNonEmptyStr(pr.ProjectName, pr.Workspace, pr.ProjectID, pr.ID)
		badge := ""
		normWS := normalizeOfficeWorkspacePath(pr.Workspace)
		if officeKeys[pr.ID] || officeKeys[pr.ProjectID] || (normWS != "" && officeWorkspaces[normWS]) {
			badge = "办公"
		}
		items = append(items, hudItem{
			ID: "proj-" + key, Category: hudCatSession, CatLabel: "项目", Icon: "folder",
			Title: title, Subtitle: strings.TrimSpace(pr.Workspace), Badge: badge,
			Keywords: pr.ProjectID + " " + pr.ProjectName + " " + pr.Workspace + " " + pr.ConnectionID + " project 项目 工作空间",
			Run: func() {
				for _, s := range allSessions {
					if (pr.ProjectID != "" && s.ProjectID == pr.ProjectID) ||
						(normWS != "" && normalizeOfficeWorkspacePath(s.Workspace) == normWS) {
						wb.OpenSessionInChat(s.AgentID, s.ID)
						return
					}
				}
				wb.Navigate(state.RouteChat, "")
				wb.CreateNewSession(firstNonEmptyStr(pr.ProjectID, pr.ID))
			},
		})
	}

	// 8. Meetings (untruncated before query filtering; clicking selects the specific meeting ID!)
	if meetingsAllowed {
		for _, m := range meetings {
			m := m
			sub := strings.TrimSpace(m.Summary)
			if sub == "" {
				sub = strings.TrimSpace(m.MeetingDate)
			}
			items = append(items, hudItem{
				ID: "meeting-" + m.ID, Category: hudCatInbox, CatLabel: "会议", Icon: "mic",
				Title: firstNonEmptyStr(m.Title, "会议记录"), Subtitle: sub, Badge: m.MeetingDate,
				Keywords: m.ID + " meeting 会议 纪要",
				Run: func() {
					wb.OpenMeeting(m.ID)
				},
			})
		}
	}

	return items
}

func isHUDPluginAllowed(enabled map[string]bool, pluginID string) bool {
	if pluginID == "" || len(enabled) == 0 {
		return true
	}
	if v, explicit := enabled[pluginID]; explicit {
		return v
	}
	return true
}

func mergeHUDPlugins(storeCatalog []api.PluginSummary, enabled map[string]bool) []api.PluginSummary {
	official := settings.OfficialPluginCatalog()
	byID := make(map[string]api.PluginSummary, len(official)+len(storeCatalog))
	order := make([]string, 0, len(official)+len(storeCatalog))
	for _, p := range official {
		if fl, ok := enabled[p.ID]; ok {
			p.Enabled = fl
		}
		byID[p.ID] = p
		order = append(order, p.ID)
	}
	for _, p := range storeCatalog {
		if p.ID == "" {
			continue
		}
		if fl, ok := enabled[p.ID]; ok {
			p.Enabled = fl
		}
		if existing, ok := byID[p.ID]; ok {
			if p.Name != "" {
				existing.Name = p.Name
			}
			if p.Description != "" {
				existing.Description = p.Description
			}
			existing.Enabled = p.Enabled
			if p.Contributes != nil {
				existing.Contributes = p.Contributes
			}
			byID[p.ID] = existing
		} else {
			byID[p.ID] = p
			order = append(order, p.ID)
		}
	}
	out := make([]api.PluginSummary, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out
}

// resolvePluginToRouteOrViewer resolves any PluginSummary to either a native M2 route
// or a lazy WebHost ViewerSpec.
func resolvePluginToRouteOrViewer(p api.PluginSummary) (route state.Route, subTab string, viewer *plugins_host.ViewerSpec) {
	if spec, ok := plugins_host.LookupWebViewPluginPage(p.ID); ok {
		return "", "", &spec
	}
	switch p.ID {
	case "workspace-noosphere":
		return state.RouteNoosphere, state.NoosphereTabPulse, nil
	case "workspace-meetings":
		return state.RouteMeetings, "", nil
	case "workspace-groups":
		return state.RouteCollab, state.CollabTabGroups, nil
	case "wechat-mp-secret":
		return state.RouteCollab, state.CollabTabWeChatMP, nil
	case "workspace-monitor":
		return state.RouteOps, state.OpsTabMonitor, nil
	case "workspace-agent-accounts":
		return state.RouteOps, state.OpsTabAccounts, nil
	case "workspace-analytics-gateway":
		return state.RouteOps, state.OpsTabAnalytics, nil
	case "workspace-digest":
		return state.RouteOps, state.OpsTabDigest, nil
	case "workspace-learning-radar":
		return state.RouteOps, state.OpsTabLearning, nil
	case "workspace-backups":
		return state.RouteOps, state.OpsTabBackups, nil
	case "bastion-ssh":
		return state.RouteOps, state.OpsTabBastion, nil
	case "gitlab-ci-viewer":
		return state.RouteOps, state.OpsTabGitLab, nil
	case "dbx-viewer":
		return state.RouteOps, state.OpsTabDBX, nil
	}

	for _, ov := range plugins_host.OfficialHeavyViewers() {
		if ov.PluginID == p.ID {
			cp := ov
			return "", "", &cp
		}
	}

	pageID := p.ID
	title := firstNonEmptyStr(p.Name, p.ID)
	targetURL := ""
	if p.Contributes != nil && len(p.Contributes.Pages) > 0 {
		pg := p.Contributes.Pages[0]
		if strings.TrimSpace(pg.ID) != "" {
			pageID = strings.TrimSpace(pg.ID)
		}
		if strings.TrimSpace(pg.Title) != "" {
			title = strings.TrimSpace(pg.Title)
		}
		if strings.HasPrefix(strings.TrimSpace(pg.Path), "/ext-page/") {
			targetURL = strings.TrimSpace(pg.Path)
		}
	}
	spec := plugins_host.ViewerSpecForPluginPage(p.ID, pageID, title, p.Description)
	if targetURL != "" {
		spec.TargetURL = targetURL
	}
	return "", "", &spec
}

func isDevOnlyHUDRoute(id string) bool {
	switch id {
	case "rt-ops", "rt-ops-bastion", "rt-ops-colab", "rt-ops-gitlab", "rt-ops-accounts", "rt-ops-dbx":
		return true
	default:
		return false
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
