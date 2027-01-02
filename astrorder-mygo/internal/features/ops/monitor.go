package ops

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const matrixDefaultAutoLimit = 6

type monitorState struct {
	subTab string // "matrix" (default) | "swarm"

	// Multi-Session Matrix state
	layoutCols      int    // 2 (default) | 3 | 1 (focus)
	viewMode        string // "grid" (default) | "list"
	focusedKey      string
	manualManaged   bool
	manualKeys      []string
	excludedKeys    map[string]bool
	pickerOpen      bool
	pickerSearch    string
	pickerSearchSig *ui.Signal[string]
	cardInputs      map[string]string
	sendingKey      string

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

func (p *Page) refreshMonitor() {
	p.mu.Lock()
	subTab := nonEmpty(p.monitor.subTab, "matrix")
	// Clear msgFetched so visible matrix cards pull fresh messages on explicit refresh.
	if subTab == "matrix" {
		p.monitor.msgFetched = make(map[string]bool)
	}
	keyFilter := strings.TrimSpace(p.monitor.keyFilterBuf)
	p.mu.Unlock()

	p.loadMonitor(keyFilter)
}

func (p *Page) loadMonitor(telemetryKey string) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.monitor.loading = true
	p.monitor.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}(telemetryKey)
}

func (p *Page) fetchMatrixSessionMessages(sess api.Session) {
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
		p.notify()
	}(sess, key)
}

func (p *Page) resolveMonitorSOS(id, note string) {
	if p.client == nil || strings.TrimSpace(id) == "" {
		return
	}
	p.mu.Lock()
	p.monitor.resolvingID = id
	p.monitor.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}(id, note)
}

func (p *Page) sendMatrixCommand(sess api.Session, action, text string) {
	if p.client == nil || sess.ID == "" {
		return
	}
	sKey := sess.Key()
	p.mu.Lock()
	p.monitor.sendingKey = sKey
	p.monitor.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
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

func (p *Page) renderMonitor(pal theme.Palette) {
	p.mu.RLock()
	subTab := nonEmpty(p.monitor.subTab, "matrix")
	sosCount := p.badgeSOS
	p.mu.RUnlock()

	// Top Swiss Editorial Underline Switcher inside 矩阵: 多会话矩阵 (default) | Swarm 遥测与告警
	ui.Row().
		Key("mon-subtabs").
		Style(style.Width(style.Percent(100)), style.Padding(0, 4, 0, 4), style.Gap(18), style.BorderColor(pal.Border), style.Align(style.Center), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if !p.inUnifiedView && !p.compactMode {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(0, 8, 8, 0), style.NoShrink(true)).Children(func() {
					opsSkeuoIcon("monitor", "activity", 22, pal.Orange)
					ui.Text("矩阵监控").Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
				})
				ui.Box().Style(style.Width(1), style.Height(18), style.Margin(0, 0, 8, 0), style.Background(pal.Border), style.NoShrink(true))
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
				el := ui.Column().
					Key("mon-tab-"+tab.id).
					Style(style.Gap(6), style.Padding(2, 4, 0, 4), style.Cursor(style.CursorPointer), style.NoShrink(true)).Label(tab.label)

				el.Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						opsIcon(tab.icon, 13, condColor(active, pal.Orange, fg))
						txtAttrs := []style.Attr{
							style.FontSize(13),
							style.FontWeight(style.Weight(condWeight(active, 700, 500))),
							style.TextColor(fg),
							style.SingleLine(true),
						}
						if !active {
							txtAttrs = append(txtAttrs, style.Hover(style.TextColor(pal.Ink)))
						}
						ui.Text(tab.label).Style(txtAttrs...)
						if tab.badge > 0 {
							opsPill(pal, fmt.Sprintf("%d", tab.badge), pal.RedSoft, pal.Red)
						}
					})
					barCol := style.Color{}
					if active {
						barCol = pal.Orange
					}
					ui.Box().Style(style.Width(style.Percent(100)), style.Height(2.5), style.Radius(2), style.Background(barCol))
				})
				el.OnClick(func() {
					if active {
						return
					}
					p.mu.Lock()
					p.monitor.subTab = tab.id
					p.mu.Unlock()
					if tab.id == "swarm" {
						p.mu.RLock()
						ready := p.monitor.loaded || p.monitor.loading
						p.mu.RUnlock()
						if !ready {
							p.loadMonitor("")
						}
					}
					p.bump()
				})
			}
		})

	if subTab == "swarm" {
		p.renderMonitorSwarm(pal)
		return
	}
	p.renderMonitorMatrix(pal)
}

type matrixStoreSnap struct {
	sessions     map[string]api.Session
	agents       map[string]api.Agent
	pins         map[string]bool
	messages     map[string][]api.Message
	pendingByKey map[string]int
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

func (p *Page) renderMonitorMatrix(pal theme.Palette) {
	c := ui.Current()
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

	opsErrorBanner(pal, errMsg, func() { p.refreshMonitor() })
	opsStatusBanner(pal, statusMsg)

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
	opsCard(pal, "mon-matrix-toolbar", func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
			// Left: title & live status summary strip
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text("矩阵").Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
				opsPill(pal, fmt.Sprintf("%d 个会话", len(visible)), pal.WellBg, pal.Ink)
				if runningCnt > 0 {
					ui.Row().Style(style.Padding(2, 8), style.Gap(5), style.Radius(99), style.Background(pal.BlueSoft), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						theme.StatusDot(pal.Blue, 6)
						ui.Textf("%d 进行中", runningCnt).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Blue), style.SingleLine(true))
					})
				}
				if waitingCnt > 0 {
					ui.Row().Style(style.Padding(2, 8), style.Gap(5), style.Radius(99), style.Background(pal.AmberSoft), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						theme.StatusDot(pal.Amber, 6)
						ui.Textf("%d 待批准", waitingCnt).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(pal.Amber), style.SingleLine(true))
					})
				}
			})

			ui.Box().Style(style.Grow(1))

			// Right: + 加入会话, 清理过时, 网格/列表 toggle, 2列/3列/单列聚焦, 刷新
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				addBtn := opsButton(pal, "mon-matrix-add-btn", "", "+ 加入会话", p.monitor.pickerOpen, false)
				addBtn.OnClick(func() {
					p.monitor.pickerOpen = !p.monitor.pickerOpen
					if !p.monitor.pickerOpen {
						p.monitor.pickerSearch = ""
						if p.monitor.pickerSearchSig != nil {
							p.monitor.pickerSearchSig.Set("")
						}
					}
					p.bump()
				})

				if idleCnt > 0 {
					pruneBtn := opsButton(pal, "mon-matrix-prune", "trash", "清理过时", false, false)
					pruneBtn.OnClick(func() {
						p.pruneStaleMatrixSessions(visible)
						p.bump()
					})
				}

				// View mode toggle: 网格 | 列表
				opsSegmentedWell(pal, "mon-viewmode-well", func() {
					for _, vm := range []struct{ id, label string }{
						{"grid", "网格"},
						{"list", "列表"},
					} {
						vm := vm
						seg := opsSegItem(pal, "mon-vm-"+vm.id, vm.label, viewMode == vm.id)
						seg.OnClick(func() {
							if viewMode == vm.id {
								return
							}
							p.mu.Lock()
							p.monitor.viewMode = vm.id
							p.mu.Unlock()
							p.bump()
						})
					}
				})

				if viewMode == "grid" {
					opsSegmentedWell(pal, "mon-layout-well", func() {
						for _, lo := range []struct {
							c     int
							label string
						}{
							{2, "2 列"},
							{3, "3 列"},
							{1, "单列聚焦"},
						} {
							lo := lo
							seg := opsSegItem(pal, fmt.Sprintf("mon-layout-%d", lo.c), lo.label, cols == lo.c)
							seg.OnClick(func() {
								p.mu.Lock()
								p.monitor.layoutCols = lo.c
								if lo.c != 1 {
									p.monitor.focusedKey = ""
								}
								p.mu.Unlock()
								p.bump()
							})
						}
					})
				}

				refBtn := opsButton(pal, "mon-matrix-refresh", "refresh", "刷新", false, len(fetchingMap) > 0)
				refBtn.OnClick(func() {
					p.refreshMonitor()
				})
			})
		})
	})

	// Inline "+ 加入会话" Picker Drawer
	if p.monitor.pickerOpen {
		opsCard(pal, "mon-matrix-picker", func() {
			opsSectionHeader(pal, "plus", "加入会话到监控矩阵", fmt.Sprintf("可选 %d 个未展示会话", len(candidates)), func() {
				closeBtn := opsButton(pal, "mon-picker-close", "x", "关闭", false, false)
				closeBtn.OnClick(func() {
					p.monitor.pickerOpen = false
					p.monitor.pickerSearch = ""
					if p.monitor.pickerSearchSig != nil {
						p.monitor.pickerSearchSig.Set("")
					}
					p.bump()
				})
			})

			if p.monitor.pickerSearchSig == nil {
				p.monitor.pickerSearchSig = ui.NewSignal(p.monitor.pickerSearch).OwnedWrite()
			} else if p.monitor.pickerSearchSig.Peek() != p.monitor.pickerSearch {
				p.monitor.pickerSearchSig.Set(p.monitor.pickerSearch)
			}
			searchSig := p.monitor.pickerSearchSig
			opsTextInputSig(pal, "mon-picker-search", searchSig, &p.monitor.pickerSearch, "搜索会话标题、工作区或 Agent…", nil, nil).Style(style.Width(style.Percent(100)))

			ui.Dynamic(func() {
				q := strings.ToLower(strings.TrimSpace(searchSig.Get()))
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
					opsEmptyState(pal, "check-circle", "没有可加入的会话", "所有可用会话均已在矩阵中，或未命中当前搜索条件")
				} else {
					limit := len(filtered)
					if limit > 12 {
						limit = 12
					}
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
						for i := 0; i < limit; i++ {
							s := filtered[i]
							sKey := s.Key()
							ag := snap.agents[s.AgentID]
							title := displayMatrixSessionTitle(s)
							ui.Row().
								Key("mon-pick-row-"+sKey).
								Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(8), style.Align(style.Center)).
								Children(func() {
									if bmp := theme.AgentBrandBitmap(ag.Kind, pal.Dark); bmp != nil {
										ui.Image(bmp).Style(style.Width(16), style.Height(16), style.Radius(4), style.NoShrink(true))
									}
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
										ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
										if s.Workspace != "" {
											ui.Text(shortWorkspacePath(s.Workspace)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
										}
									})
									opsPill(pal, nonEmpty(ag.Name, s.AgentID), pal.WellBg, pal.Muted)
									addRowBtn := opsButton(pal, "mon-pick-add-"+sKey, "plus", "加入", true, false)
									addRowBtn.OnClick(func() {
										p.addMatrixSession(sKey, visible)
										p.monitor.pickerOpen = false
										p.monitor.pickerSearch = ""
										if p.monitor.pickerSearchSig != nil {
											p.monitor.pickerSearchSig.Set("")
										}
										p.bump()
									})
								})
						}
					})
				}
			})
		})
	}

	// Empty Matrix State
	if len(visible) == 0 {
		opsCard(pal, "mon-matrix-empty-card", func() {
			opsEmptyState(pal, "layout-dashboard", "矩阵暂无会话", "运行中或置顶的会话会自动加入，也可以点击「+ 加入会话」手动添加。")
		})
		return
	}

	// Compact List View Mode (matching MonitorListRow in MonitorPage.tsx)
	if viewMode == "list" {
		opsCard(pal, "mon-matrix-list", func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				for _, sess := range visible {
					sess := sess
					sKey := sess.Key()
					msgs := snap.messages[sKey]
					if len(msgs) == 0 {
						msgs = localMsgs[sKey]
					}
					if len(msgs) == 0 && p.client != nil && !fetchingMap[sKey] && !fetchedMap[sKey] {
						p.fetchMatrixSessionMessages(sess)
					}
					ag := snap.agents[sess.AgentID]
					status := effectiveMatrixStatus(sess)
					dotCol, statusLabel, statusBg := matrixStatusStyle(pal, status)
					lastText := "暂无消息"
					if latest := latestMatrixMessages(msgs, 1); len(latest) > 0 {
						lastText = compactMatrixMessageSnippet(latest[0])
					}
					ui.Row().
						Key("mon-list-row-"+sKey).
						Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(9, 12), style.Gap(10), style.Align(style.Center)).
						Children(func() {
							theme.StatusDot(dotCol, 8)
							if bmp := theme.AgentBrandBitmap(ag.Kind, pal.Dark); bmp != nil {
								ui.Image(bmp).Style(style.Width(18), style.Height(18), style.Radius(4), style.NoShrink(true))
							}
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									ui.Text(displayMatrixSessionTitle(sess)).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
									opsPill(pal, statusLabel, statusBg, dotCol)
									if snap.pendingByKey[sKey] > 0 {
										opsPill(pal, fmt.Sprintf("%d 待审批", snap.pendingByKey[sKey]), pal.AmberSoft, pal.Amber)
									}
									if sess.SelectedModel != "" {
										opsPill(pal, sess.SelectedModel, pal.WellBg, pal.Muted)
									}
								})
								ui.Text(lastText).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							})
							ui.Text(formatCompactTime(sess.UpdatedAt)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.NoShrink(true))
							openBtn := opsButton(pal, "mon-list-open-"+sKey, "chat", "打开会话", false, false)
							openBtn.OnClick(func() {
								if p.cb.OnOpenSession != nil {
									p.cb.OnOpenSession(sess.AgentID, sess.ID)
								}
							})
							rmBtn := opsButton(pal, "mon-list-rm-"+sKey, "x", "移出", false, false)
							rmBtn.OnClick(func() {
								p.removeMatrixSession(sKey, visible)
								p.bump()
							})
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
	if p.isCompact() {
		effectiveCols = 1
	} else if c != nil {
		if w := c.Size().Peek().Width; w > 0 && w < 640 {
			effectiveCols = 1
		} else if w > 0 && w < 880 && effectiveCols > 2 {
			effectiveCols = 2
		}
	}

	ui.Column().Key("mon-matrix-grid").Style(style.Width(style.Percent(100)), style.Gap(12)).Children(func() {
		for rowStart := 0; rowStart < len(displaySlots); rowStart += effectiveCols {
			rowEnd := rowStart + effectiveCols
			if rowEnd > len(displaySlots) {
				rowEnd = len(displaySlots)
			}
			rowSessions := displaySlots[rowStart:rowEnd]
			ui.Row().
				Key(fmt.Sprintf("mon-matrix-row-%d", rowStart)).
				Style(style.Width(style.Percent(100)), style.Gap(12), style.Align(style.Stretch)).
				Children(func() {
					for _, sess := range rowSessions {
						sess := sess
						sKey := sess.Key()
						msgs := snap.messages[sKey]
						if len(msgs) == 0 {
							msgs = localMsgs[sKey]
						}
						if len(msgs) == 0 && p.client != nil && !fetchingMap[sKey] && !fetchedMap[sKey] {
							p.fetchMatrixSessionMessages(sess)
						}
						p.renderMonitorSessionCard(
							pal,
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
						ui.Box().Style(style.Grow(1), style.MinWidth(0))
					}
				})
		}
	})
}

func (p *Page) renderMonitorSessionCard(
	pal theme.Palette,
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

	ui.Column().
		Key("mon-card-"+sKey).
		Style(style.Grow(1), style.MinWidth(0), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(borderCol), style.Padding(12, 14), style.Gap(10)).
		Children(func() {
			// 1. Card Header: Brand icon + Session Title + Status Pill + Pending Approval Badge + Remove button
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
				if bmp := theme.AgentBrandBitmap(ag.Kind, pal.Dark); bmp != nil {
					ui.Image(bmp).Style(style.Width(18), style.Height(18), style.Radius(4), style.NoShrink(true))
				} else {
					opsIcon("bot", 15, pal.Muted)
				}

				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
					ui.Row().Style(style.Gap(5), style.Align(style.Center), style.Wrap(true)).Children(func() {
						if agentName != "" {
							opsPill(pal, agentName, pal.WellBg, pal.Muted)
						}
						opsPill(pal, connLabel, pal.WellBg, pal.Subtle)
						if sess.SelectedModel != "" {
							opsPill(pal, sess.SelectedModel, pal.BlueSoft, pal.Blue)
						}
					})
				})

				// Live Status Pill
				ui.Row().
					Style(style.Padding(2, 8), style.Gap(5), style.Radius(99), style.Background(statusBg), style.Align(style.Center), style.NoShrink(true)).
					Children(func() {
						theme.StatusDot(dotCol, 7)
						ui.Text(statusLabel).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(dotCol), style.SingleLine(true))
					})

				// Pending Approvals Badge
				if pendingApprovals > 0 {
					opsPill(pal, fmt.Sprintf("%d 待审批", pendingApprovals), pal.AmberSoft, pal.Amber)
				}

				// Focus Toggle button (matching MonitorPage.tsx per-card maximize/restore)
				focLabel := "聚焦"
				if focused {
					focLabel = "还原"
				}
				focBtn := ui.Row().
					Key("mon-card-focus-"+sKey).
					Style(
						style.Height(24),
						style.Padding(0, 7),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Hover(style.Background(pal.CardHover)),
					).Label(focLabel)
				focBtn.Children(func() {
					ui.Text(focLabel).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(condColor(focused, pal.Orange, pal.Muted)), style.SingleLine(true))
				})
				focBtn.OnClick(func() {
					p.mu.Lock()
					if focused {
						p.monitor.layoutCols = 2
						p.monitor.focusedKey = ""
					} else {
						p.monitor.layoutCols = 1
						p.monitor.focusedKey = sKey
					}
					p.mu.Unlock()
					p.bump()
				})

				// Remove (×) button
				rmBtn := ui.Row().
					Key("mon-card-rm-"+sKey).
					Style(
						style.Width(24),
						style.Height(24),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Hover(style.Background(pal.RedSoft)),
					).Label("移出")
				rmBtn.Children(func() {
					ui.Text("×").Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(pal.Muted), style.Hover(style.TextColor(pal.Red)), style.SingleLine(true))
				})
				rmBtn.OnClick(func() {
					p.removeMatrixSession(sKey, currentVisible)
					p.bump()
				})
			})

			// 2. Workspace Path Line
			if strings.TrimSpace(sess.Workspace) != "" {
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
					opsIcon("folder", 12, pal.Subtle)
					wsText := shortWorkspacePath(sess.Workspace)
					if focused {
						wsText = sess.Workspace
					}
					ui.Text(wsText).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				})
			}

			// 3. Latest 3 Messages Preview Deck
			ui.Column().
				Key("mon-card-msgs-"+sKey).
				Style(style.Width(style.Percent(100)), style.MinHeight(condFloat(focused, 168, 128)), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(9, 10), style.Gap(7)).
				Children(func() {
					if msgLoading && len(previewMsgs) == 0 {
						ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
							theme.LiveSpinner(pal, 13)
							ui.Text("正在同步会话记录…").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
						})
					} else if len(previewMsgs) == 0 {
						ui.Text("暂无可显示的会话记录").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
					} else {
						for idx, m := range previewMsgs {
							m := m
							roleLabel, roleBg, roleFg := matrixMsgRoleBadge(pal, m)
							snippet := compactMatrixMessageSnippet(m)
							ui.Row().
								Key(fmt.Sprintf("mon-msg-%s-%d-%s", sKey, idx, m.ID)).
								Style(style.Width(style.Percent(100)), style.Gap(7), style.Align(style.Start), style.Padding(5, 7), style.Radius(6), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
								Children(func() {
									opsPill(pal, roleLabel, roleBg, roleFg)
									ui.Text(snippet).
										Style(style.FontSize(11.5), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
								})
						}
					}
				})

			// 4. Mini Quick-Command Composer + Footer Actions (matching MonitorPage.tsx)
			p.mu.Lock()
			if p.monitor.cardInputs == nil {
				p.monitor.cardInputs = make(map[string]string)
			}
			inputVal := p.monitor.cardInputs[sKey]
			p.mu.Unlock()
			cardSig := ui.NewSignal(inputVal).OwnedWrite()

			submitQuickCmd := func() {
				if sending {
					return
				}
				p.mu.RLock()
				cur := p.monitor.cardInputs[sKey]
				p.mu.RUnlock()
				txt := strings.TrimSpace(cur)
				if txt == "" {
					txt = strings.TrimSpace(cardSig.Peek())
				}
				if txt == "" {
					return
				}
				p.mu.Lock()
				if p.monitor.cardInputs == nil {
					p.monitor.cardInputs = make(map[string]string)
				}
				p.monitor.cardInputs[sKey] = ""
				p.mu.Unlock()
				cardSig.Set("")
				p.sendMatrixCommand(sess, "send", txt)
			}

			ui.Row().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
				opsTextInputSig(
					pal,
					"mon-card-input-"+sKey,
					cardSig,
					nil,
					"向此会话发送快捷指令 (Enter)…",
					func(next string) {
						p.mu.Lock()
						if p.monitor.cardInputs == nil {
							p.monitor.cardInputs = make(map[string]string)
						}
						p.monitor.cardInputs[sKey] = next
						p.mu.Unlock()
					},
					func(string) {
						submitQuickCmd()
					},
				).Style(style.Grow(1), style.MinWidth(0))
				if status == "running" {
					stopBtn := opsDangerButton(pal, "mon-card-stop-"+sKey, "stop", "停止", sending)
					stopBtn.OnClick(func() {
						p.sendMatrixCommand(sess, "stop", "")
					})
				}
				ui.Dynamic(func() {
					hasText := strings.TrimSpace(cardSig.Get()) != ""
					sendBtn := opsButton(pal, "mon-card-send-"+sKey, "send", "发送", hasText, sending || !hasText)
					sendBtn.OnClick(submitQuickCmd)
				})
			})

			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(formatCompactTime(sess.UpdatedAt)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.Grow(1), style.SingleLine(true))
				openBtn := opsButton(pal, "mon-card-open-"+sKey, "chat", "打开会话", false, false)
				openBtn.OnClick(func() {
					if p.cb.OnOpenSession != nil {
						p.cb.OnOpenSession(sess.AgentID, sess.ID)
					}
				})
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

func matrixStatusStyle(pal theme.Palette, status string) (dot style.Color, label string, bg style.Color) {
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

func matrixMsgRoleBadge(pal theme.Palette, m api.Message) (label string, bg, fg style.Color) {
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

func (p *Page) renderMonitorSwarm(pal theme.Palette) {
	p.mu.RLock()
	loading := p.monitor.loading
	errMsg := p.monitor.err
	statusMsg := p.monitor.statusMsg
	tel := p.monitor.telemetry
	sosItems := append([]api.SwarmSOSItem(nil), p.monitor.sosItems...)
	watches := append([]api.WorkspaceWatchRule(nil), p.monitor.watches...)
	resolvingID := p.monitor.resolvingID
	p.mu.RUnlock()

	opsErrorBanner(pal, errMsg, func() {
		p.loadMonitor(strings.TrimSpace(p.monitor.keyFilterBuf))
	})
	opsStatusBanner(pal, statusMsg)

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
	ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10)).Children(func() {
		opsStatTile(pal, "mon-kpi-workers", "Swarm 遥测指标", activeWorkers, "实时集群运行状态", pal.Blue)
		opsStatTile(pal, "mon-kpi-sos", "待处理 SOS 告警", fmt.Sprintf("%d", openSOS), fmt.Sprintf("总计 %d 条记录", len(sosItems)), sosAccent)
		opsStatTile(pal, "mon-kpi-watches", "启用 Watch 规则", fmt.Sprintf("%d / %d", enabledWatches, len(watches)), "工作区文件与事件哨兵", pal.Orange)
		stateLabel := "在线"
		if loading {
			stateLabel = "同步中…"
		} else if errMsg != "" {
			stateLabel = "告警"
		}
		opsStatTile(pal, "mon-kpi-health", "监控引擎", stateLabel, "workspace-monitor", pal.Emerald)
	})

	// 1. Swarm Telemetry Card
	opsCard(pal, "mon-telemetry-card", func() {
		opsSectionHeader(pal, "activity", "Swarm 集群遥测", "调用 swarm.telemetry.get 获取实时运行快照", func() {
			toggleLabel := "原始 JSON"
			if p.monitor.showRawJSON {
				toggleLabel = "隐藏 JSON"
			}
			rawBtn := opsChipButton(pal, "mon-raw-toggle", toggleLabel, p.monitor.showRawJSON)
			rawBtn.OnClick(func() {
				p.monitor.showRawJSON = !p.monitor.showRawJSON
				p.bump()
			})
		})

		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
			submitTelemetry := func() {
				if loading {
					return
				}
				p.loadMonitor(strings.TrimSpace(p.monitor.keyFilterBuf))
			}
			opsTextInputOpts(pal, "mon-tel-key", &p.monitor.keyFilterBuf, "可选遥测 Key（留空查询全部）", nil, func(string) {
				submitTelemetry()
			}).Style(style.Grow(1))
			qBtn := opsButton(pal, "mon-tel-query", "search", "查询遥测", true, loading)
			qBtn.OnClick(submitTelemetry)
		})

		if len(tel) == 0 {
			opsEmptyState(pal, "activity", "暂无 Swarm 遥测数据", "点击「查询遥测」或等待后台 Swarm 上报指标")
		} else {
			metrics := flattenTelemetryMetrics(tel)
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8)).Children(func() {
				for _, kv := range metrics {
					kv := kv
					ui.Column().
						Key("mon-metric-"+kv.k).
						Style(style.MinWidth(155), style.Grow(1), style.Radius(8), style.Background(pal.WellBg), style.Padding(8, 10), style.Gap(2)).
						Children(func() {
							ui.Text(kv.k).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							ui.Text(kv.v).Style(style.Font("monospace"), style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
						})
				}
			})
			if p.monitor.showRawJSON {
				opsMonoBlock(pal, "mon-tel-json", prettyJSON(tel), 200, false)
			}
		}
	})

	// 2. SOS Alerts Card
	opsCard(pal, "mon-sos-card", func() {
		opsSectionHeader(pal, "alert-triangle", "SOS 升级告警列表", "需人工介入确认的异常升级事件", func() {
			opsPill(pal, fmt.Sprintf("%d 待处理", openSOS), pal.RedSoft, pal.Red)
		})

		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text("处理备注:").Style(style.FontSize(12), style.TextColor(pal.Muted), style.NoShrink(true))
			opsTextInput(pal, "mon-sos-note", &p.monitor.resolveNote, "输入确认/处置说明（可选）").Style(style.Grow(1))
		})

		if len(sosItems) == 0 {
			opsEmptyState(pal, "check-circle", "当前无 SOS 紧急告警", "所有 Swarm 协作节点运行平稳")
		} else {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
				for _, item := range sosItems {
					item := item
					resolved := strings.EqualFold(item.Status, "resolved") || strings.EqualFold(item.Status, "closed")
					borderCol := pal.Border
					if !resolved && (strings.EqualFold(item.Severity, "high") || strings.EqualFold(item.Severity, "critical")) {
						borderCol = pal.Red
					}
					title := nonEmpty(strings.TrimSpace(item.Reason), strings.TrimSpace(item.Title), "SOS #"+item.ID)
					detail := nonEmpty(strings.TrimSpace(item.Context), strings.TrimSpace(item.Message))
					workerKey := nonEmpty(strings.TrimSpace(item.WorkerKey), strings.TrimSpace(item.Key))
					targetKey := strings.TrimSpace(item.TargetKey)
					sessionKey := nonEmpty(strings.TrimSpace(item.WorkerKey), strings.TrimSpace(item.SessionKey), targetKey)

					ui.Column().
						Key("mon-sos-"+item.ID).
						Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(borderCol), style.Padding(10, 12), style.Gap(6)).
						Children(func() {
							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
								if item.Severity != "" {
									opsStatusBadge(pal, item.Severity)
								}
								statusText := item.Status
								if statusText == "" {
									statusText = "active"
								}
								opsStatusBadge(pal, statusText)
								ui.Text(title).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								ui.Text(formatCompactTime(item.CreatedAt)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.NoShrink(true))
							})

							if detail != "" {
								ui.Text(detail).Style(style.FontSize(12), style.TextColor(pal.Muted))
							}

							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
								if workerKey != "" {
									opsPill(pal, "节点: "+workerKey, pal.WellBg, pal.Muted)
								}
								if targetKey != "" && targetKey != workerKey {
									opsPill(pal, "上报至: "+targetKey, pal.BlueSoft, pal.Blue)
								} else if sessionKey != "" && sessionKey != workerKey {
									opsPill(pal, sessionKey, pal.BlueSoft, pal.Blue)
								}
								ui.Box().Style(style.Grow(1))
								if sessionKey != "" && p.cb.OnOpenSession != nil {
									jumpBtn := opsButton(pal, "mon-sos-jump-"+item.ID, "chat", "打开会话", false, false)
									jumpBtn.OnClick(func() {
										p.openSessionKey(sessionKey)
									})
								}
								if !resolved {
									busy := resolvingID == item.ID
									resBtn := opsButton(pal, "mon-sos-resolve-"+item.ID, "check", "确认处理", true, busy)
									resBtn.OnClick(func() {
										note := strings.TrimSpace(p.monitor.resolveNote)
										if note == "" {
											note = "resolved from MyGo Ops"
										}
										p.resolveMonitorSOS(item.ID, note)
									})
								}
							})
						})
				}
			})
		}
	})

	// 3. Workspace Watch Rules Card
	opsCard(pal, "mon-watches-card", func() {
		opsSectionHeader(pal, "eye", "工作区 Watch 监控规则", "文件变更监听与自动触发策略 (/api/v1/workspace-watches)", nil)

		if len(watches) == 0 {
			opsEmptyState(pal, "eye", "暂无 Watch 监控规则", "当前尚未配置工作区监听规则")
		} else {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				for _, w := range watches {
					w := w
					name := strings.TrimSpace(w.Name)
					if name == "" {
						name = w.ID
					}
					ui.Row().
						Key("mon-watch-"+w.ID).
						Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(9, 12), style.Gap(10), style.Align(style.Center)).
						Children(func() {
							dotCol := pal.Subtle
							stateLabel := "disabled"
							if w.Enabled {
								dotCol = pal.Emerald
								stateLabel = "enabled"
							}
							theme.StatusDot(dotCol, 8)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
									ui.Text(name).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.SingleLine(true))
									opsStatusBadge(pal, stateLabel)
									if w.Action != "" {
										opsPill(pal, w.Action, pal.BlueSoft, pal.Blue)
									}
									if w.ConnectionID != "" {
										opsPill(pal, w.ConnectionID, pal.WellBg, pal.Muted)
									}
								})
								ui.Text(w.Workspace).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
								if len(w.Patterns) > 0 {
									ui.Row().Style(style.Wrap(true), style.Gap(4)).Children(func() {
										for i, pat := range w.Patterns {
											opsPill(pal, pat, pal.WellBg, pal.Ink)
											if i >= 5 {
												break
											}
										}
									})
								}
							})
							if w.SessionKey != "" && p.cb.OnOpenSession != nil {
								btn := opsButton(pal, "mon-watch-sess-"+w.ID, "chat", "关联会话", false, false)
								btn.OnClick(func() {
									p.openSessionKey(w.SessionKey)
								})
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
