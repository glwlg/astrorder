package ops

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const matrixDefaultAutoLimit = 6

type monitorState struct {
	subTab string // "matrix" (default) | "swarm"

	// Multi-Session Matrix state
	layoutCols    int    // 2 (default) | 3 | 1 (focus)
	viewMode      string // "grid" (default) | "list"
	focusedKey    string
	manualManaged bool
	manualKeys    []string
	excludedKeys  map[string]bool
	pickerOpen    bool
	pickerSearch  string
	cardInputs    map[string]string
	sendingKey    string

	// Lazy per-session message loading for Matrix cards
	msgFetching map[string]bool
	msgFetched  map[string]bool
	localMsgs   map[string][]api.Message

	// Swarm Telemetry, SOS & Workspace Watches state
	loaded       bool
	loading      bool
	err          string
	statusMsg    string
	telemetry    map[string]any
	sosItems     []api.SwarmSOSItem
	watches      []api.WorkspaceWatchRule
	resolvingID  string
	showRawJSON  bool
	keyFilterBuf string
	resolveNote  string
}

func (p *Page) refreshMonitor(svc ui.Services) {
	p.mu.Lock()
	subTab := nonEmpty(p.monitor.subTab, "matrix")
	// Clear msgFetched so visible matrix cards pull fresh messages on explicit refresh.
	if subTab == "matrix" {
		p.monitor.msgFetched = make(map[string]bool)
	}
	keyFilter := strings.TrimSpace(p.monitor.keyFilterBuf)
	p.mu.Unlock()

	p.loadMonitor(keyFilter, svc)
}

func (p *Page) loadMonitor(telemetryKey string, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.monitor.loading = true
	p.monitor.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func(key string) {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		tel, err := p.client.GetSwarmTelemetry(ctx, key)
		if err != nil {
			errs = append(errs, "遥测: "+err.Error())
		}
		sos, err := p.client.ListSwarmSOS(ctx)
		if err != nil {
			errs = append(errs, "SOS: "+err.Error())
		}
		watches, err := p.client.ListWorkspaceWatches(ctx)
		if err != nil {
			errs = append(errs, "Watch: "+err.Error())
		}

		openSOS := 0
		for _, item := range sos {
			if !strings.EqualFold(item.Status, "resolved") && !strings.EqualFold(item.Status, "closed") {
				openSOS++
			}
		}

		p.mu.Lock()
		p.monitor.loading = false
		p.monitor.loaded = true
		if tel != nil {
			p.monitor.telemetry = tel
		}
		if sos != nil {
			p.monitor.sosItems = sos
			p.badgeSOS = openSOS
		}
		if watches != nil {
			p.monitor.watches = watches
		}
		if len(errs) > 0 {
			p.monitor.err = strings.Join(errs, " | ")
		} else {
			p.monitor.err = ""
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}(telemetryKey)
}

func (p *Page) fetchMatrixSessionMessages(sess api.Session, svc ui.Services) {
	if p.client == nil || sess.ID == "" {
		return
	}
	key := sess.Key()
	p.mu.Lock()
	if p.monitor.msgFetching == nil {
		p.monitor.msgFetching = make(map[string]bool)
	}
	if p.monitor.msgFetched == nil {
		p.monitor.msgFetched = make(map[string]bool)
	}
	if p.monitor.msgFetching[key] || p.monitor.msgFetched[key] {
		p.mu.Unlock()
		return
	}
	p.monitor.msgFetching[key] = true
	p.mu.Unlock()

	go func(s api.Session, sKey string) {
		ctx, cancel := opsCtx()
		defer cancel()

		msgs, nextCur, err := p.client.ListMessages(ctx, s.ID, s.AgentID, "", 12)
		if err == nil && p.store != nil {
			p.store.SetMessages(s.AgentID, s.ID, msgs, nextCur)
		}

		p.mu.Lock()
		delete(p.monitor.msgFetching, sKey)
		p.monitor.msgFetched[sKey] = true
		if err == nil {
			if p.monitor.localMsgs == nil {
				p.monitor.localMsgs = make(map[string][]api.Message)
			}
			p.monitor.localMsgs[sKey] = append([]api.Message(nil), msgs...)
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}(sess, key)
}

func (p *Page) resolveMonitorSOS(id, note string, svc ui.Services) {
	if p.client == nil || strings.TrimSpace(id) == "" {
		return
	}
	p.mu.Lock()
	p.monitor.resolvingID = id
	p.monitor.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func(sosID, resNote string) {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.ResolveSwarmSOS(ctx, sosID, resNote)
		p.mu.Lock()
		p.monitor.resolvingID = ""
		if err != nil {
			p.monitor.err = "处理 SOS 告警失败: " + err.Error()
		} else {
			p.monitor.statusMsg = "已确认处理 SOS 告警 " + sosID
			next := make([]api.SwarmSOSItem, 0, len(p.monitor.sosItems))
			openCount := 0
			for _, it := range p.monitor.sosItems {
				if it.ID == sosID {
					it.Status = "resolved"
				}
				if !strings.EqualFold(it.Status, "resolved") && !strings.EqualFold(it.Status, "closed") {
					openCount++
				}
				next = append(next, it)
			}
			p.monitor.sosItems = next
			p.badgeSOS = openCount
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已处理 SOS 告警", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}(id, note)
}

func (p *Page) sendMatrixCommand(sess api.Session, action, text string, svc ui.Services) {
	if p.client == nil || sess.ID == "" {
		return
	}
	sKey := sess.Key()
	p.mu.Lock()
	p.monitor.sendingKey = sKey
	p.monitor.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		_, err := p.client.CreateCommand(ctx, api.CommandPayload{
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Action:    action,
			Text:      text,
		})
		p.mu.Lock()
		p.monitor.sendingKey = ""
		if err != nil {
			p.monitor.err = "发送会话指令失败: " + err.Error()
		} else if action == "stop" {
			p.monitor.statusMsg = "已向会话发送中断信号"
		} else {
			p.monitor.statusMsg = "已向会话 " + displayMatrixSessionTitle(sess) + " 发送快捷指令"
			if p.monitor.localMsgs == nil {
				p.monitor.localMsgs = make(map[string][]api.Message)
			}
			p.monitor.localMsgs[sKey] = append(p.monitor.localMsgs[sKey], api.Message{
				ID:        fmt.Sprintf("local-%d", p.reqSeq.Add(1)),
				SessionID: sess.ID,
				AgentID:   sess.AgentID,
				Role:      "user",
				Kind:      "message",
				Text:      text,
			})
		}
		p.mu.Unlock()
		if err == nil {
			if action == "stop" {
				p.pushToast("已发送停止信号", state.ToastInfo)
			} else {
				p.pushToast("快捷指令已发出", state.ToastSuccess)
			}
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) pruneStaleMatrixSessions(currentVisible []api.Session) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := make([]string, 0, len(currentVisible))
	pruned := 0
	if p.monitor.excludedKeys == nil {
		p.monitor.excludedKeys = make(map[string]bool)
	}
	for _, s := range currentVisible {
		if isMatrixActiveSession(s) {
			kept = append(kept, s.Key())
		} else {
			p.monitor.excludedKeys[s.Key()] = true
			pruned++
		}
	}
	if pruned > 0 {
		p.monitor.manualManaged = true
		p.monitor.manualKeys = kept
		p.monitor.statusMsg = fmt.Sprintf("已清理 %d 个空闲会话卡片", pruned)
	}
	return pruned
}

func (p *Page) renderMonitor(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	subTab := nonEmpty(p.monitor.subTab, "matrix")
	sosCount := p.badgeSOS
	p.mu.RUnlock()

	// Top Swiss Editorial Underline Switcher inside 矩阵: 多会话矩阵 (default) | Swarm 遥测与告警
	ui.Row(c).
		Key("mon-subtabs").
		WidthPercent(100).
		Padding(0, 4, 0, 4).
		Gap(18).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		AlignItems(ui.Center).
		Children(func() {
			if !p.inUnifiedView && !p.compactMode {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(0, 8, 8, 0).Shrink(0).Children(func() {
					opsSkeuoIcon(c, "monitor", "activity", 22, pal.Orange)
					ui.Text(c, "矩阵监控").FontSize(14).Bold().TextColor(pal.Ink).SingleLine()
				})
				ui.Box(c).Width(1).Height(18).Margin(0, 0, 8, 0).Background(pal.Border).Shrink(0)
			}
			for _, tab := range []struct {
				id    string
				label string
				icon  string
				badge int
			}{
				{"matrix", "多会话矩阵", "layout-dashboard", 0},
				{"swarm", "Swarm 遥测与告警", "activity", sosCount},
			} {
				tab := tab
				active := subTab == tab.id
				fg := pal.Muted
				if active {
					fg = pal.Ink
				}
				el := ui.Column(c).
					Key("mon-tab-"+tab.id).
					Gap(6).
					Padding(2, 4, 0, 4).
					Label(tab.label).
					Cursor(ui.CursorPointer).
					Shrink(0)
				if !active && el.Hovered() {
					fg = pal.Ink
				}
				el.Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						opsIcon(c, tab.icon, 13, condColor(active, pal.Orange, fg))
						ui.Text(c, tab.label).
							FontSize(13).
							FontWeight(condWeight(active, 700, 500)).
							TextColor(fg).
							SingleLine()
						if tab.badge > 0 {
							opsPill(c, pal, fmt.Sprintf("%d", tab.badge), pal.RedSoft, pal.Red)
						}
					})
					barCol := ui.Color{}
					if active {
						barCol = pal.Orange
					}
					ui.Box(c).WidthPercent(100).Height(2.5).Radius(2).Background(barCol)
				})
				if el.Clicked() && !active {
					p.mu.Lock()
					p.monitor.subTab = tab.id
					p.mu.Unlock()
					if tab.id == "swarm" {
						p.mu.RLock()
						ready := p.monitor.loaded || p.monitor.loading
						p.mu.RUnlock()
						if !ready {
							p.loadMonitor("", svc)
						}
					}
					svc.Invalidate()
				}
			}
		})

	if subTab == "swarm" {
		p.renderMonitorSwarm(c, pal, svc)
		return
	}
	p.renderMonitorMatrix(c, pal, svc)
}

type matrixStoreSnap struct {
	sessions        map[string]api.Session
	agents          map[string]api.Agent
	pins            map[string]bool
	messages        map[string][]api.Message
	pendingByKey    map[string]int
}

func (p *Page) snapshotMatrixStore() matrixStoreSnap {
	snap := matrixStoreSnap{
		sessions:     make(map[string]api.Session),
		agents:       make(map[string]api.Agent),
		pins:         make(map[string]bool),
		messages:     make(map[string][]api.Message),
		pendingByKey: make(map[string]int),
	}
	if p.store == nil {
		return snap
	}
	p.store.Read(func(st *state.State) {
		for k, s := range st.Sessions {
			snap.sessions[k] = s
		}
		for k, a := range st.Agents {
			snap.agents[k] = a
		}
		for k, pinned := range st.SessionPins {
			if pinned {
				snap.pins[k] = true
			}
		}
		for k, list := range st.Messages {
			if len(list) > 0 {
				snap.messages[k] = append([]api.Message(nil), list...)
			}
		}
		for _, ap := range st.Approvals {
			if ap.State == "" || strings.EqualFold(ap.State, "pending") {
				sKey := api.ScopeKey(ap.AgentID, ap.SessionID)
				snap.pendingByKey[sKey]++
			}
		}
	})
	return snap
}

func isMatrixActiveSession(s api.Session) bool {
	return s.Status == "running" || s.Status == "waiting_approval" || s.Live
}

func effectiveMatrixStatus(s api.Session) string {
	if s.Status == "idle" && s.Live {
		return "running"
	}
	if s.Status == "" {
		return "idle"
	}
	return s.Status
}

func (p *Page) resolveMatrixSlots(snap matrixStoreSnap) (visible []api.Session, candidates []api.Session) {
	p.mu.RLock()
	manualManaged := p.monitor.manualManaged
	manualKeys := append([]string(nil), p.monitor.manualKeys...)
	excluded := make(map[string]bool, len(p.monitor.excludedKeys))
	for k, v := range p.monitor.excludedKeys {
		if v {
			excluded[k] = true
		}
	}
	p.mu.RUnlock()

	seen := make(map[string]bool)

	// 1. Gather all non-hidden eligible sessions sorted by: active > pinned > UpdatedAt desc.
	eligible := make([]api.Session, 0, len(snap.sessions))
	for _, s := range snap.sessions {
		if state.IsHiddenRailSession(s) {
			continue
		}
		eligible = append(eligible, s)
	}
	sort.Slice(eligible, func(i, j int) bool {
		ai, aj := isMatrixActiveSession(eligible[i]), isMatrixActiveSession(eligible[j])
		if ai != aj {
			return ai
		}
		pi, pj := snap.pins[eligible[i].Key()], snap.pins[eligible[j].Key()]
		if pi != pj {
			return pi
		}
		if eligible[i].UpdatedAt != eligible[j].UpdatedAt {
			return eligible[i].UpdatedAt > eligible[j].UpdatedAt
		}
		return eligible[i].ID < eligible[j].ID
	})

	if manualManaged {
		// Honor the exact user-managed slot list without auto-refilling removed slots.
		for _, k := range manualKeys {
			if seen[k] {
				continue
			}
			if s, ok := snap.sessions[k]; ok {
				visible = append(visible, s)
				seen[k] = true
			}
		}
	} else {
		// Auto-populate up to matrixDefaultAutoLimit (6) active/pinned/recent non-ephemeral sessions.
		for _, s := range eligible {
			if len(visible) >= matrixDefaultAutoLimit {
				break
			}
			k := s.Key()
			if seen[k] || excluded[k] {
				continue
			}
			visible = append(visible, s)
			seen[k] = true
		}
	}

	// Remaining eligible sessions form the "+ 加入会话" picker candidates.
	for _, s := range eligible {
		if !seen[s.Key()] {
			candidates = append(candidates, s)
		}
	}
	return visible, candidates
}

func (p *Page) addMatrixSession(key string, currentVisible []api.Session) {
	p.mu.Lock()
	if !p.monitor.manualManaged {
		p.monitor.manualManaged = true
		p.monitor.manualKeys = make([]string, 0, len(currentVisible)+1)
		for _, s := range currentVisible {
			p.monitor.manualKeys = append(p.monitor.manualKeys, s.Key())
		}
	}
	if p.monitor.excludedKeys != nil {
		delete(p.monitor.excludedKeys, key)
	}
	exists := false
	for _, k := range p.monitor.manualKeys {
		if k == key {
			exists = true
			break
		}
	}
	if !exists {
		p.monitor.manualKeys = append(p.monitor.manualKeys, key)
	}
	p.mu.Unlock()
}

func (p *Page) removeMatrixSession(key string, currentVisible []api.Session) {
	p.mu.Lock()
	if !p.monitor.manualManaged {
		p.monitor.manualManaged = true
		p.monitor.manualKeys = make([]string, 0, len(currentVisible))
		for _, s := range currentVisible {
			p.monitor.manualKeys = append(p.monitor.manualKeys, s.Key())
		}
	}
	if p.monitor.excludedKeys == nil {
		p.monitor.excludedKeys = make(map[string]bool)
	}
	p.monitor.excludedKeys[key] = true
	nextManual := make([]string, 0, len(p.monitor.manualKeys))
	for _, k := range p.monitor.manualKeys {
		if k != key {
			nextManual = append(nextManual, k)
		}
	}
	p.monitor.manualKeys = nextManual
	p.mu.Unlock()
}

func (p *Page) renderMonitorMatrix(c *ui.Context, pal theme.Palette, svc ui.Services) {
	snap := p.snapshotMatrixStore()
	visible, candidates := p.resolveMatrixSlots(snap)

	p.mu.RLock()
	cols := p.monitor.layoutCols
	if cols != 1 && cols != 2 && cols != 3 {
		cols = 2
	}
	viewMode := nonEmpty(p.monitor.viewMode, "grid")
	focusedKey := p.monitor.focusedKey
	sendingKey := p.monitor.sendingKey
	errMsg := p.monitor.err
	statusMsg := p.monitor.statusMsg
	fetchingMap := make(map[string]bool, len(p.monitor.msgFetching))
	for k, v := range p.monitor.msgFetching {
		fetchingMap[k] = v
	}
	fetchedMap := make(map[string]bool, len(p.monitor.msgFetched))
	for k, v := range p.monitor.msgFetched {
		fetchedMap[k] = v
	}
	localMsgs := make(map[string][]api.Message, len(p.monitor.localMsgs))
	for k, list := range p.monitor.localMsgs {
		localMsgs[k] = list
	}
	p.mu.RUnlock()

	opsErrorBanner(c, pal, errMsg, func() { p.refreshMonitor(svc) })
	opsStatusBanner(c, pal, statusMsg)

	// Count live statuses across visible slots
	runningCnt, waitingCnt, idleCnt := 0, 0, 0
	for _, s := range visible {
		st := effectiveMatrixStatus(s)
		if st == "running" {
			runningCnt++
		} else if st == "waiting_approval" {
			waitingCnt++
		} else {
			idleCnt++
		}
	}

	// Top Action Bar matching MonitorPage.tsx
	opsCard(c, pal, "mon-matrix-toolbar", func() {
		ui.Row(c).WidthPercent(100).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			// Left: title & live status summary strip
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "矩阵").FontSize(15).Bold().TextColor(pal.Ink).SingleLine()
				opsPill(c, pal, fmt.Sprintf("%d 个会话", len(visible)), pal.WellBg, pal.Ink)
				if runningCnt > 0 {
					ui.Row(c).Padding(2, 8).Gap(5).Radius(99).Background(pal.BlueSoft).AlignItems(ui.Center).Shrink(0).Children(func() {
						theme.StatusDot(c, pal.Blue, 6)
						ui.Text(c, fmt.Sprintf("%d 进行中", runningCnt)).FontSize(11).Bold().TextColor(pal.Blue).SingleLine()
					})
				}
				if waitingCnt > 0 {
					ui.Row(c).Padding(2, 8).Gap(5).Radius(99).Background(pal.AmberSoft).AlignItems(ui.Center).Shrink(0).Children(func() {
						theme.StatusDot(c, pal.Amber, 6)
						ui.Text(c, fmt.Sprintf("%d 待批准", waitingCnt)).FontSize(11).Bold().TextColor(pal.Amber).SingleLine()
					})
				}
			})

			ui.Box(c).Grow(1)

			// Right: + 加入会话, 清理过时, 网格/列表 toggle, 2列/3列/单列聚焦, 刷新
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				addBtn := opsButton(c, pal, "mon-matrix-add-btn", "", "+ 加入会话", p.monitor.pickerOpen, false)
				if addBtn.Clicked() {
					p.monitor.pickerOpen = !p.monitor.pickerOpen
					if !p.monitor.pickerOpen {
						p.monitor.pickerSearch = ""
					}
					svc.Invalidate()
				}

				if idleCnt > 0 {
					pruneBtn := opsButton(c, pal, "mon-matrix-prune", "trash", "清理过时", false, false)
					if pruneBtn.Clicked() {
						p.pruneStaleMatrixSessions(visible)
						svc.Invalidate()
					}
				}

				// View mode toggle: 网格 | 列表
				opsSegmentedWell(c, pal, "mon-viewmode-well", func() {
					for _, vm := range []struct{ id, label string }{
						{"grid", "网格"},
						{"list", "列表"},
					} {
						vm := vm
						seg := opsSegItem(c, pal, "mon-vm-"+vm.id, vm.label, viewMode == vm.id)
						if seg.Clicked() && viewMode != vm.id {
							p.mu.Lock()
							p.monitor.viewMode = vm.id
							p.mu.Unlock()
							svc.Invalidate()
						}
					}
				})

				if viewMode == "grid" {
					opsSegmentedWell(c, pal, "mon-layout-well", func() {
						for _, lo := range []struct {
							c     int
							label string
						}{
							{2, "2 列"},
							{3, "3 列"},
							{1, "单列聚焦"},
						} {
							lo := lo
							seg := opsSegItem(c, pal, fmt.Sprintf("mon-layout-%d", lo.c), lo.label, cols == lo.c)
							if seg.Clicked() {
								p.mu.Lock()
								p.monitor.layoutCols = lo.c
								if lo.c != 1 {
									p.monitor.focusedKey = ""
								}
								p.mu.Unlock()
								svc.Invalidate()
							}
						}
					})
				}

				refBtn := opsButton(c, pal, "mon-matrix-refresh", "refresh", "刷新", false, len(fetchingMap) > 0)
				if refBtn.Clicked() {
					p.refreshMonitor(svc)
				}
			})
		})
	})

	// Inline "+ 加入会话" Picker Drawer
	if p.monitor.pickerOpen {
		opsCard(c, pal, "mon-matrix-picker", func() {
			opsSectionHeader(c, pal, "plus", "加入会话到监控矩阵", fmt.Sprintf("可选 %d 个未展示会话", len(candidates)), func() {
				closeBtn := opsButton(c, pal, "mon-picker-close", "x", "关闭", false, false)
				if closeBtn.Clicked() {
					p.monitor.pickerOpen = false
					p.monitor.pickerSearch = ""
				}
			})

			opsTextInput(c, pal, "mon-picker-search", &p.monitor.pickerSearch, "搜索会话标题、工作区或 Agent…").WidthPercent(100)

			q := strings.ToLower(strings.TrimSpace(p.monitor.pickerSearch))
			filtered := make([]api.Session, 0, len(candidates))
			for _, s := range candidates {
				if q != "" {
					agName := snap.agents[s.AgentID].Name
					hay := strings.ToLower(s.Title + " " + s.Workspace + " " + agName + " " + s.AgentID + " " + s.ID)
					if !strings.Contains(hay, q) {
						continue
					}
				}
				filtered = append(filtered, s)
			}

			if len(filtered) == 0 {
				opsEmptyState(c, pal, "check-circle", "没有可加入的会话", "所有可用会话均已在矩阵中，或未命中当前搜索条件")
			} else {
				limit := len(filtered)
				if limit > 12 {
					limit = 12
				}
				ui.Column(c).WidthPercent(100).Gap(5).Children(func() {
					for i := 0; i < limit; i++ {
						s := filtered[i]
						sKey := s.Key()
						ag := snap.agents[s.AgentID]
						title := displayMatrixSessionTitle(s)
						ui.Row(c).
							Key("mon-pick-row-"+sKey).
							WidthPercent(100).
							Padding(8, 10).
							Radius(8).
							Background(pal.CardActive).
							Border(1, pal.Border).
							Gap(8).
							AlignItems(ui.Center).
							Children(func() {
								if bmp := theme.AgentBrandBitmap(ag.Kind, pal.Dark); bmp != nil {
									ui.Image(c, bmp).Size(16, 16).Radius(4).Shrink(0)
								}
								ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, title).FontSize(12.5).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
									if s.Workspace != "" {
										ui.Text(c, shortWorkspacePath(s.Workspace)).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
									}
								})
								opsPill(c, pal, nonEmpty(ag.Name, s.AgentID), pal.WellBg, pal.Muted)
								addRowBtn := opsButton(c, pal, "mon-pick-add-"+sKey, "plus", "加入", true, false)
								if addRowBtn.Clicked() {
									p.addMatrixSession(sKey, visible)
									p.monitor.pickerOpen = false
									p.monitor.pickerSearch = ""
									svc.Invalidate()
								}
							})
					}
				})
			}
		})
	}

	// Empty Matrix State
	if len(visible) == 0 {
		opsCard(c, pal, "mon-matrix-empty-card", func() {
			opsEmptyState(c, pal, "layout-dashboard", "矩阵暂无会话", "运行中或置顶的会话会自动加入，也可以点击「+ 加入会话」手动添加。")
		})
		return
	}

	// Compact List View Mode (matching MonitorListRow in MonitorPage.tsx)
	if viewMode == "list" {
		opsCard(c, pal, "mon-matrix-list", func() {
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				for _, sess := range visible {
					sess := sess
					sKey := sess.Key()
					msgs := snap.messages[sKey]
					if len(msgs) == 0 {
						msgs = localMsgs[sKey]
					}
					if len(msgs) == 0 && p.client != nil && !fetchingMap[sKey] && !fetchedMap[sKey] {
						p.fetchMatrixSessionMessages(sess, svc)
					}
					ag := snap.agents[sess.AgentID]
					status := effectiveMatrixStatus(sess)
					dotCol, statusLabel, statusBg := matrixStatusStyle(pal, status)
					lastText := "暂无消息"
					if latest := latestMatrixMessages(msgs, 1); len(latest) > 0 {
						lastText = compactMatrixMessageSnippet(latest[0])
					}
					ui.Row(c).
						Key("mon-list-row-"+sKey).
						WidthPercent(100).
						Radius(8).
						Background(pal.CardActive).
						Border(1, pal.Border).
						Padding(9, 12).
						Gap(10).
						AlignItems(ui.Center).
						Children(func() {
							theme.StatusDot(c, dotCol, 8)
							if bmp := theme.AgentBrandBitmap(ag.Kind, pal.Dark); bmp != nil {
								ui.Image(c, bmp).Size(18, 18).Radius(4).Shrink(0)
							}
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
									ui.Text(c, displayMatrixSessionTitle(sess)).FontSize(13).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
									opsPill(c, pal, statusLabel, statusBg, dotCol)
									if snap.pendingByKey[sKey] > 0 {
										opsPill(c, pal, fmt.Sprintf("%d 待审批", snap.pendingByKey[sKey]), pal.AmberSoft, pal.Amber)
									}
									if sess.SelectedModel != "" {
										opsPill(c, pal, sess.SelectedModel, pal.WellBg, pal.Muted)
									}
								})
								ui.Text(c, lastText).FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
							})
							ui.Text(c, formatCompactTime(sess.UpdatedAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).Shrink(0)
							openBtn := opsButton(c, pal, "mon-list-open-"+sKey, "chat", "打开会话", false, false)
							if openBtn.Clicked() && p.cb.OnOpenSession != nil {
								p.cb.OnOpenSession(sess.AgentID, sess.ID)
							}
							rmBtn := opsButton(c, pal, "mon-list-rm-"+sKey, "x", "移出", false, false)
							if rmBtn.Clicked() {
								p.removeMatrixSession(sKey, visible)
								svc.Invalidate()
							}
						})
				}
			})
		})
		return
	}

	// If a specific card is focused, reorder it to top when in single-column focus mode
	displaySlots := visible
	if cols == 1 && focusedKey != "" {
		for _, s := range visible {
			if s.Key() == focusedKey {
				displaySlots = []api.Session{s}
				break
			}
		}
	}

	// Responsive Multi-Column Grid (clamp cols on narrow viewports)
	effectiveCols := cols
	if p.isCompact(c) {
		effectiveCols = 1
	} else if c != nil {
		if w, _ := c.Size(); w > 0 && w < 880 && effectiveCols > 2 {
			effectiveCols = 2
		} else if w > 0 && w < 640 {
			effectiveCols = 1
		}
	}

	ui.Column(c).Key("mon-matrix-grid").WidthPercent(100).Gap(12).Children(func() {
		for rowStart := 0; rowStart < len(displaySlots); rowStart += effectiveCols {
			rowEnd := rowStart + effectiveCols
			if rowEnd > len(displaySlots) {
				rowEnd = len(displaySlots)
			}
			rowSessions := displaySlots[rowStart:rowEnd]
			ui.Row(c).
				Key(fmt.Sprintf("mon-matrix-row-%d", rowStart)).
				WidthPercent(100).
				Gap(12).
				AlignItems(ui.Stretch).
				Children(func() {
					for _, sess := range rowSessions {
						sess := sess
						sKey := sess.Key()
						msgs := snap.messages[sKey]
						if len(msgs) == 0 {
							msgs = localMsgs[sKey]
						}
						if len(msgs) == 0 && p.client != nil && !fetchingMap[sKey] && !fetchedMap[sKey] {
							p.fetchMatrixSessionMessages(sess, svc)
						}
						p.renderMonitorSessionCard(
							c, pal, svc,
							sess,
							snap.agents[sess.AgentID],
							msgs,
							snap.pendingByKey[sKey],
							fetchingMap[sKey],
							effectiveCols == 1,
							sendingKey == sKey,
							visible,
						)
					}
					// Pad incomplete final row so cards maintain exact column width.
					for pad := len(rowSessions); pad < effectiveCols; pad++ {
						ui.Box(c).Grow(1).MinWidth(0)
					}
				})
		}
	})
}

func (p *Page) renderMonitorSessionCard(
	c *ui.Context,
	pal theme.Palette,
	svc ui.Services,
	sess api.Session,
	ag api.Agent,
	msgs []api.Message,
	pendingApprovals int,
	msgLoading bool,
	focused bool,
	sending bool,
	currentVisible []api.Session,
) {
	sKey := sess.Key()
	status := effectiveMatrixStatus(sess)
	dotCol, statusLabel, statusBg := matrixStatusStyle(pal, status)
	borderCol := pal.Border
	if status == "running" {
		borderCol = pal.Blue
	} else if status == "waiting_approval" || pendingApprovals > 0 {
		borderCol = pal.Amber
	} else if status == "error" {
		borderCol = pal.Red
	}

	title := displayMatrixSessionTitle(sess)
	agentName := nonEmpty(ag.Name, sess.AgentID)
	connLabel := nonEmpty(sess.ConnectionID, "local")
	if connLabel == "local" {
		connLabel = "本机"
	}

	previewMsgs := latestMatrixMessages(msgs, 3)

	ui.Column(c).
		Key("mon-card-"+sKey).
		Grow(1).
		MinWidth(0).
		Radius(10).
		Background(pal.CardBg).
		Border(1, borderCol).
		Padding(12, 14).
		Gap(10).
		Children(func() {
			// 1. Card Header: Brand icon + Session Title + Status Pill + Pending Approval Badge + Remove button
			ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
				if bmp := theme.AgentBrandBitmap(ag.Kind, pal.Dark); bmp != nil {
					ui.Image(c, bmp).Size(18, 18).Radius(4).Shrink(0)
				} else {
					opsIcon(c, "bot", 15, pal.Muted)
				}

				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, title).FontSize(13.5).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
					ui.Row(c).Gap(5).AlignItems(ui.Center).Wrap().Children(func() {
						if agentName != "" {
							opsPill(c, pal, agentName, pal.WellBg, pal.Muted)
						}
						opsPill(c, pal, connLabel, pal.WellBg, pal.Subtle)
						if sess.SelectedModel != "" {
							opsPill(c, pal, sess.SelectedModel, pal.BlueSoft, pal.Blue)
						}
					})
				})

				// Live Status Pill
				ui.Row(c).
					Padding(2, 8).
					Gap(5).
					Radius(99).
					Background(statusBg).
					AlignItems(ui.Center).
					Shrink(0).
					Children(func() {
						theme.StatusDot(c, dotCol, 7)
						ui.Text(c, statusLabel).FontSize(11).Bold().TextColor(dotCol).SingleLine()
					})

				// Pending Approvals Badge
				if pendingApprovals > 0 {
					opsPill(c, pal, fmt.Sprintf("%d 待审批", pendingApprovals), pal.AmberSoft, pal.Amber)
				}

				// Focus Toggle button (matching MonitorPage.tsx per-card maximize/restore)
				focLabel := "聚焦"
				if focused {
					focLabel = "还原"
				}
				focBtn := ui.Row(c).
					Key("mon-card-focus-"+sKey).
					Height(24).
					Padding(0, 7).
					Radius(6).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Label(focLabel).
					Cursor(ui.CursorPointer).
					Shrink(0)
				if focBtn.Hovered() {
					focBtn.Background(pal.CardHover)
				}
				focBtn.Children(func() {
					ui.Text(c, focLabel).FontSize(10.5).FontWeight(600).TextColor(condColor(focused, pal.Orange, pal.Muted)).SingleLine()
				})
				if focBtn.Clicked() {
					p.mu.Lock()
					if focused {
						p.monitor.layoutCols = 2
						p.monitor.focusedKey = ""
					} else {
						p.monitor.layoutCols = 1
						p.monitor.focusedKey = sKey
					}
					p.mu.Unlock()
					svc.Invalidate()
				}

				// Remove (×) button
				rmBtn := ui.Row(c).
					Key("mon-card-rm-"+sKey).
					Size(24, 24).
					Radius(6).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Label("移出").
					Cursor(ui.CursorPointer).
					Shrink(0)
				if rmBtn.Hovered() {
					rmBtn.Background(pal.RedSoft)
				}
				rmBtn.Children(func() {
					ui.Text(c, "×").FontSize(14).Bold().TextColor(condColor(rmBtn.Hovered(), pal.Red, pal.Muted)).SingleLine()
				})
				if rmBtn.Clicked() {
					p.removeMatrixSession(sKey, currentVisible)
					svc.Invalidate()
				}
			})

			// 2. Workspace Path Line
			if strings.TrimSpace(sess.Workspace) != "" {
				ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
					opsIcon(c, "folder", 12, pal.Subtle)
					wsText := shortWorkspacePath(sess.Workspace)
					if focused {
						wsText = sess.Workspace
					}
					ui.Text(c, wsText).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				})
			}

			// 3. Latest 3 Messages Preview Deck
			ui.Column(c).
				Key("mon-card-msgs-"+sKey).
				WidthPercent(100).
				MinHeight(condFloat(focused, 168, 128)).
				Radius(8).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Padding(9, 10).
				Gap(7).
				Children(func() {
					if msgLoading && len(previewMsgs) == 0 {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							theme.LiveSpinner(c, pal, 13)
							ui.Text(c, "正在同步会话记录…").FontSize(11.5).TextColor(pal.Muted)
						})
					} else if len(previewMsgs) == 0 {
						ui.Text(c, "暂无可显示的会话记录").FontSize(11.5).TextColor(pal.Subtle)
					} else {
						for idx, m := range previewMsgs {
							m := m
							roleLabel, roleBg, roleFg := matrixMsgRoleBadge(pal, m)
							snippet := compactMatrixMessageSnippet(m)
							ui.Row(c).
								Key(fmt.Sprintf("mon-msg-%s-%d-%s", sKey, idx, m.ID)).
								WidthPercent(100).
								Gap(7).
								AlignItems(ui.Start).
								Padding(5, 7).
								Radius(6).
								Background(pal.CardBg).
								Border(1, pal.Border).
								Children(func() {
									opsPill(c, pal, roleLabel, roleBg, roleFg)
									ui.Text(c, snippet).
										FontSize(11.5).
										TextColor(pal.Ink).
										Wrap().
										Grow(1).
										MinWidth(0)
								})
						}
					}
				})

			// 4. Mini Quick-Command Composer + Footer Actions (matching MonitorPage.tsx)
			if p.monitor.cardInputs == nil {
				p.monitor.cardInputs = make(map[string]string)
			}
			inputVal := p.monitor.cardInputs[sKey]
			ui.Row(c).WidthPercent(100).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
				in := opsTextInput(c, pal, "mon-card-input-"+sKey, &inputVal, "向此会话发送快捷指令 (Enter)…").Grow(1).MinWidth(0)
				p.monitor.cardInputs[sKey] = inputVal
				if status == "running" {
					stopBtn := opsDangerButton(c, pal, "mon-card-stop-"+sKey, "stop", "停止", sending)
					if stopBtn.Clicked() {
						p.sendMatrixCommand(sess, "stop", "", svc)
					}
				}
				sendBtn := opsButton(c, pal, "mon-card-send-"+sKey, "send", "发送", strings.TrimSpace(inputVal) != "", sending || strings.TrimSpace(inputVal) == "")
				if (sendBtn.Clicked() || in.Submitted()) && strings.TrimSpace(inputVal) != "" {
					p.sendMatrixCommand(sess, "send", strings.TrimSpace(inputVal), svc)
					p.monitor.cardInputs[sKey] = ""
				}
			})

			ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, formatCompactTime(sess.UpdatedAt)).Font("monospace").FontSize(11).TextColor(pal.Subtle).Grow(1).SingleLine()
				openBtn := opsButton(c, pal, "mon-card-open-"+sKey, "chat", "打开会话", false, false)
				if openBtn.Clicked() && p.cb.OnOpenSession != nil {
					p.cb.OnOpenSession(sess.AgentID, sess.ID)
				}
			})
		})
}

func displayMatrixSessionTitle(s api.Session) string {
	if t := strings.TrimSpace(s.Title); t != "" {
		return t
	}
	if p := strings.TrimSpace(s.ProjectName); p != "" {
		return p
	}
	return s.ID
}

func shortWorkspacePath(ws string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(ws), "\\", "/")
	parts := strings.Split(norm, "/")
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			clean = append(clean, p)
		}
	}
	if len(clean) <= 2 {
		return ws
	}
	return clean[len(clean)-2] + "/" + clean[len(clean)-1]
}

func matrixStatusStyle(pal theme.Palette, status string) (dot ui.Color, label string, bg ui.Color) {
	switch status {
	case "running":
		return pal.Blue, "运行中", pal.BlueSoft
	case "waiting_approval":
		return pal.Amber, "待批准", pal.AmberSoft
	case "error":
		return pal.Red, "异常", pal.RedSoft
	default:
		return pal.Emerald, "就绪", pal.EmeraldSoft
	}
}

func latestMatrixMessages(msgs []api.Message, limit int) []api.Message {
	if len(msgs) == 0 || limit <= 0 {
		return nil
	}
	filtered := make([]api.Message, 0, len(msgs))
	for _, m := range msgs {
		if strings.TrimSpace(compactMatrixMessageSnippet(m)) != "" {
			filtered = append(filtered, m)
		}
	}
	if len(filtered) > limit {
		return filtered[len(filtered)-limit:]
	}
	return filtered
}

func matrixMsgRoleBadge(pal theme.Palette, m api.Message) (label string, bg, fg ui.Color) {
	if m.Kind == "tool" || m.Role == "tool" {
		return "工具", pal.VioletSoft, pal.Violet
	}
	if m.Kind == "thinking" {
		return "思考", pal.AmberSoft, pal.Amber
	}
	if m.Role == "user" {
		return "你", pal.OrangeSoft, pal.Orange
	}
	return "AI", pal.BlueSoft, pal.Blue
}

func compactMatrixMessageSnippet(m api.Message) string {
	txt := strings.TrimSpace(m.EffectiveText())
	if txt == "" && m.Kind == "thinking" {
		txt = strings.TrimSpace(m.Thinking)
		if txt == "" {
			txt = strings.TrimSpace(m.Reasoning)
		}
	}
	if txt == "" && m.Tool != nil {
		if name := mapString(m.Tool, "name", "tool", "command"); name != "" {
			txt = "调用工具: " + name
		}
	}
	if txt == "" && len(m.Attachments) > 0 {
		txt = fmt.Sprintf("[附件 %d 项]", len(m.Attachments))
	}
	txt = strings.Join(strings.Fields(txt), " ")
	runes := []rune(txt)
	if len(runes) > 120 {
		return string(runes[:119]) + "…"
	}
	return txt
}

func condFloat(cond bool, a, b float32) float32 {
	if cond {
		return a
	}
	return b
}

// --- Swarm 遥测与告警 (existing Swarm Telemetry / SOS / Workspace Watch cards preserved intact) ---

func (p *Page) renderMonitorSwarm(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	loading := p.monitor.loading
	errMsg := p.monitor.err
	statusMsg := p.monitor.statusMsg
	tel := p.monitor.telemetry
	sosItems := append([]api.SwarmSOSItem(nil), p.monitor.sosItems...)
	watches := append([]api.WorkspaceWatchRule(nil), p.monitor.watches...)
	resolvingID := p.monitor.resolvingID
	p.mu.RUnlock()

	opsErrorBanner(c, pal, errMsg, func() {
		p.loadMonitor(strings.TrimSpace(p.monitor.keyFilterBuf), svc)
	})
	opsStatusBanner(c, pal, statusMsg)

	// Derive summary KPIs
	activeWorkers := "-"
	if v, ok := mapInt64(tel, "active_workers", "workers", "running_workers"); ok {
		activeWorkers = fmt.Sprintf("%d", v)
	} else if len(tel) > 0 {
		activeWorkers = fmt.Sprintf("%d 项", len(tel))
	}

	openSOS := 0
	for _, it := range sosItems {
		if !strings.EqualFold(it.Status, "resolved") && !strings.EqualFold(it.Status, "closed") {
			openSOS++
		}
	}
	enabledWatches := 0
	for _, w := range watches {
		if w.Enabled {
			enabledWatches++
		}
	}

	sosAccent := pal.Emerald
	if openSOS > 0 {
		sosAccent = pal.Red
	}

	// KPI Strip
	ui.Row(c).WidthPercent(100).Wrap().Gap(10).Children(func() {
		opsStatTile(c, pal, "mon-kpi-workers", "Swarm 遥测指标", activeWorkers, "实时集群运行状态", pal.Blue)
		opsStatTile(c, pal, "mon-kpi-sos", "待处理 SOS 告警", fmt.Sprintf("%d", openSOS), fmt.Sprintf("总计 %d 条记录", len(sosItems)), sosAccent)
		opsStatTile(c, pal, "mon-kpi-watches", "启用 Watch 规则", fmt.Sprintf("%d / %d", enabledWatches, len(watches)), "工作区文件与事件哨兵", pal.Orange)
		stateLabel := "在线"
		if loading {
			stateLabel = "同步中…"
		} else if errMsg != "" {
			stateLabel = "告警"
		}
		opsStatTile(c, pal, "mon-kpi-health", "监控引擎", stateLabel, "workspace-monitor", pal.Emerald)
	})

	// 1. Swarm Telemetry Card
	opsCard(c, pal, "mon-telemetry-card", func() {
		opsSectionHeader(c, pal, "activity", "Swarm 集群遥测", "调用 swarm.telemetry.get 获取实时运行快照", func() {
			toggleLabel := "原始 JSON"
			if p.monitor.showRawJSON {
				toggleLabel = "隐藏 JSON"
			}
			rawBtn := opsChipButton(c, pal, "mon-raw-toggle", toggleLabel, p.monitor.showRawJSON)
			if rawBtn.Clicked() {
				p.monitor.showRawJSON = !p.monitor.showRawJSON
			}
		})

		ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
			in := opsTextInput(c, pal, "mon-tel-key", &p.monitor.keyFilterBuf, "可选遥测 Key（留空查询全部）").Grow(1)
			qBtn := opsButton(c, pal, "mon-tel-query", "search", "查询遥测", true, loading)
			if qBtn.Clicked() || in.Submitted() {
				p.loadMonitor(strings.TrimSpace(p.monitor.keyFilterBuf), svc)
			}
		})

		if len(tel) == 0 {
			opsEmptyState(c, pal, "activity", "暂无 Swarm 遥测数据", "点击「查询遥测」或等待后台 Swarm 上报指标")
		} else {
			metrics := flattenTelemetryMetrics(tel)
			ui.Row(c).WidthPercent(100).Wrap().Gap(8).Children(func() {
				for _, kv := range metrics {
					kv := kv
					ui.Column(c).
						Key("mon-metric-"+kv.k).
						MinWidth(155).
						Grow(1).
						Radius(8).
						Background(pal.WellBg).
						Padding(8, 10).
						Gap(2).
						Children(func() {
							ui.Text(c, kv.k).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
							ui.Text(c, kv.v).Font("monospace").FontSize(13.5).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
						})
				}
			})
			if p.monitor.showRawJSON {
				opsMonoBlock(c, pal, "mon-tel-json", prettyJSON(tel), 200, false)
			}
		}
	})

	// 2. SOS Alerts Card
	opsCard(c, pal, "mon-sos-card", func() {
		opsSectionHeader(c, pal, "alert-triangle", "SOS 升级告警列表", "需人工介入确认的异常升级事件", func() {
			opsPill(c, pal, fmt.Sprintf("%d 待处理", openSOS), pal.RedSoft, pal.Red)
		})

		ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "处理备注:").FontSize(12).TextColor(pal.Muted).Shrink(0)
			opsTextInput(c, pal, "mon-sos-note", &p.monitor.resolveNote, "输入确认/处置说明（可选）").Grow(1)
		})

		if len(sosItems) == 0 {
			opsEmptyState(c, pal, "check-circle", "当前无 SOS 紧急告警", "所有 Swarm 协作节点运行平稳")
		} else {
			ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
				for _, item := range sosItems {
					item := item
					resolved := strings.EqualFold(item.Status, "resolved") || strings.EqualFold(item.Status, "closed")
					borderCol := pal.Border
					if !resolved && (strings.EqualFold(item.Severity, "high") || strings.EqualFold(item.Severity, "critical")) {
						borderCol = pal.Red
					}
					title := strings.TrimSpace(item.Title)
					if title == "" {
						title = "SOS #" + item.ID
					}

					ui.Column(c).
						Key("mon-sos-"+item.ID).
						WidthPercent(100).
						Radius(8).
						Background(pal.CardActive).
						Border(1, borderCol).
						Padding(10, 12).
						Gap(6).
						Children(func() {
							ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
								opsStatusBadge(c, pal, item.Severity)
								statusText := item.Status
								if statusText == "" {
									statusText = "open"
								}
								opsStatusBadge(c, pal, statusText)
								ui.Text(c, title).FontSize(13).Bold().TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								ui.Text(c, formatCompactTime(item.CreatedAt)).Font("monospace").FontSize(11).TextColor(pal.Subtle).Shrink(0)
							})

							if strings.TrimSpace(item.Message) != "" {
								ui.Text(c, item.Message).FontSize(12).TextColor(pal.Muted).Wrap()
							}

							ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
								if item.Key != "" {
									opsPill(c, pal, "key: "+item.Key, pal.WellBg, pal.Muted)
								}
								if item.SessionKey != "" {
									opsPill(c, pal, item.SessionKey, pal.BlueSoft, pal.Blue)
								}
								ui.Box(c).Grow(1)
								if item.SessionKey != "" && p.cb.OnOpenSession != nil {
									jumpBtn := opsButton(c, pal, "mon-sos-jump-"+item.ID, "chat", "打开会话", false, false)
									if jumpBtn.Clicked() {
										p.openSessionKey(item.SessionKey)
									}
								}
								if !resolved {
									busy := resolvingID == item.ID
									resBtn := opsButton(c, pal, "mon-sos-resolve-"+item.ID, "check", "确认处理", true, busy)
									if resBtn.Clicked() {
										note := strings.TrimSpace(p.monitor.resolveNote)
										if note == "" {
											note = "resolved from MyGo Ops"
										}
										p.resolveMonitorSOS(item.ID, note, svc)
									}
								}
							})
						})
				}
			})
		}
	})

	// 3. Workspace Watch Rules Card
	opsCard(c, pal, "mon-watches-card", func() {
		opsSectionHeader(c, pal, "eye", "工作区 Watch 监控规则", "文件变更监听与自动触发策略 (/api/v1/workspace-watches)", nil)

		if len(watches) == 0 {
			opsEmptyState(c, pal, "eye", "暂无 Watch 监控规则", "当前尚未配置工作区监听规则")
		} else {
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				for _, w := range watches {
					w := w
					name := strings.TrimSpace(w.Name)
					if name == "" {
						name = w.ID
					}
					ui.Row(c).
						Key("mon-watch-"+w.ID).
						WidthPercent(100).
						Radius(8).
						Background(pal.CardActive).
						Border(1, pal.Border).
						Padding(9, 12).
						Gap(10).
						AlignItems(ui.Center).
						Children(func() {
							dotCol := pal.Subtle
							stateLabel := "disabled"
							if w.Enabled {
								dotCol = pal.Emerald
								stateLabel = "enabled"
							}
							theme.StatusDot(c, dotCol, 8)
							ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
								ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
									ui.Text(c, name).FontSize(12.5).Bold().TextColor(pal.Ink).SingleLine()
									opsStatusBadge(c, pal, stateLabel)
									if w.Action != "" {
										opsPill(c, pal, w.Action, pal.BlueSoft, pal.Blue)
									}
									if w.ConnectionID != "" {
										opsPill(c, pal, w.ConnectionID, pal.WellBg, pal.Muted)
									}
								})
								ui.Text(c, w.Workspace).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
								if len(w.Patterns) > 0 {
									ui.Row(c).Wrap().Gap(4).Children(func() {
										for i, pat := range w.Patterns {
											opsPill(c, pal, pat, pal.WellBg, pal.Ink)
											if i >= 5 {
												break
											}
										}
									})
								}
							})
							if w.SessionKey != "" && p.cb.OnOpenSession != nil {
								btn := opsButton(c, pal, "mon-watch-sess-"+w.ID, "chat", "关联会话", false, false)
								if btn.Clicked() {
									p.openSessionKey(w.SessionKey)
								}
							}
						})
				}
			})
		}
	})
}

type metricKV struct {
	k string
	v string
}

func flattenTelemetryMetrics(tel map[string]any) []metricKV {
	if len(tel) == 0 {
		return nil
	}
	var out []metricKV
	for _, k := range sortedMapKeys(tel) {
		val := tel[k]
		switch t := val.(type) {
		case map[string]any:
			for _, subK := range sortedMapKeys(t) {
				out = append(out, metricKV{k: k + "." + subK, v: formatScalar(t[subK])})
			}
		case []any:
			out = append(out, metricKV{k: k, v: fmt.Sprintf("%d 项", len(t))})
		default:
			out = append(out, metricKV{k: k, v: formatScalar(val)})
		}
	}
	if len(out) > 16 {
		out = out[:16]
	}
	return out
}

func formatScalar(v any) string {
	switch t := v.(type) {
	case nil:
		return "-"
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%.2f", t)
	default:
		return fmt.Sprintf("%v", v)
	}
}
