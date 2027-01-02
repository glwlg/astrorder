package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// [CHAT-P1-19] SessionCheckpointsPanel: Per-turn code checkpoints timeline, manual snapshot capture,
// turn / working-tree diff inspection, single-file & full-workspace safe restore with two-step
// confirmation, and deletion (1:1 SessionCheckpointsPanel.tsx).

func checkpointKindLabel(kind string) string {
	switch strings.TrimSpace(kind) {
	case "auto_after":
		return "轮次快照"
	case "auto_before":
		return "轮前基线"
	case "manual":
		return "手动快照"
	case "pre_restore":
		return "回滚前备份"
	default:
		return "检查点"
	}
}

func formatCheckpointRelativeTime(iso string) string {
	t, ok := parseISO(iso)
	if !ok {
		return strings.TrimSpace(iso)
	}
	diff := time.Since(t)
	if diff < 0 {
		diff = 0
	}
	switch {
	case diff < 45*time.Second:
		return "刚刚"
	case diff < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(diff.Minutes()))
	case diff < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(diff.Hours()))
	default:
		return t.Local().Format("01-02 15:04")
	}
}

func (v *View) sessionCheckpointsFor(sessionKey string) (items []api.SessionCheckpoint, loading bool, errText string) {
	v.cpMu.RLock()
	defer v.cpMu.RUnlock()
	if list := v.cpBySession[sessionKey]; len(list) > 0 {
		items = append([]api.SessionCheckpoint(nil), list...)
	}
	loading = v.cpLoading[sessionKey]
	errText = v.cpErr[sessionKey]
	return
}

// checkpointForMessage finds the turn checkpoint matching a message's CommandID (if any),
// powering the per-turn "#N · X 文件 +A -D" badge in the assistant message footer.
func (v *View) checkpointForMessage(sessionKey string, msg *api.Message) *api.SessionCheckpoint {
	if msg == nil || strings.TrimSpace(msg.CommandID) == "" {
		return nil
	}
	v.cpMu.RLock()
	defer v.cpMu.RUnlock()
	for i := range v.cpBySession[sessionKey] {
		cp := v.cpBySession[sessionKey][i]
		if cp.CommandID != "" && cp.CommandID == msg.CommandID && cp.Kind != "auto_before" {
			cpCopy := cp
			return &cpCopy
		}
	}
	return nil
}

func (v *View) ensureSessionCheckpointsLoaded(snap *viewSnapshot, force bool) {
	if v == nil || v.client == nil || snap == nil || !snap.HasSession || !snap.CodeCheckpointsEnabled {
		return
	}
	if strings.TrimSpace(snap.Session.Workspace) == "" {
		return
	}
	key := snap.SessionKey
	v.cpMu.Lock()
	if v.cpLoading == nil {
		v.cpLoading = make(map[string]bool)
	}
	if v.cpFetched == nil {
		v.cpFetched = make(map[string]bool)
	}
	if v.cpLoading[key] || (!force && v.cpFetched[key]) {
		v.cpMu.Unlock()
		return
	}
	v.cpLoading[key] = true
	v.cpFetched[key] = true
	if v.cpErr != nil {
		delete(v.cpErr, key)
	}
	v.cpMu.Unlock()
	v.overlaysRev.Notify()
	v.localRev.Notify()

	go func(s api.Session, sKey string) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		items, err := v.client.ListSessionCheckpoints(ctx, s.ID, s.AgentID)
		v.cpMu.Lock()
		v.cpLoading[sKey] = false
		if err != nil {
			if v.cpErr == nil {
				v.cpErr = make(map[string]string)
			}
			v.cpErr[sKey] = err.Error()
		} else {
			if v.cpBySession == nil {
				v.cpBySession = make(map[string][]api.SessionCheckpoint)
			}
			v.cpBySession[sKey] = items
			delete(v.cpErr, sKey)
		}
		v.cpMu.Unlock()
		v.overlaysRev.Notify()
		v.localRev.Notify()
		v.streamRev.Notify()
	}(snap.Session, key)
}

func (v *View) openCheckpointsPanel(snap viewSnapshot, focusCheckpointID string) {
	v.changesPanelOpen = false
	v.detailsDrawerOpen = false
	v.cpPanelOpen = true
	if focusCheckpointID != "" {
		v.cpMu.Lock()
		v.cpActiveID = focusCheckpointID
		v.cpCompareMode = "working"
		for _, cp := range v.cpBySession[snap.SessionKey] {
			if cp.ID == focusCheckpointID && cp.Kind != "auto_before" && cp.PrevTreeSHA != "" {
				v.cpCompareMode = "turn"
				break
			}
		}
		v.cpSelectedFile = ""
		v.cpRestoreConfirmID = ""
		v.cpRestoreFilePath = ""
		v.cpDeleteConfirmID = ""
		v.cpMu.Unlock()
		v.loadActiveCheckpointDiff(snap)
	}
	v.ensureSessionCheckpointsLoaded(&snap, true)
	v.overlaysRev.Bump()
	v.localRev.Bump()
}

func (v *View) closeCheckpointsPanel() {
	if !v.cpPanelOpen {
		return
	}
	v.cpPanelOpen = false
	v.cpMu.Lock()
	v.cpRestoreConfirmID = ""
	v.cpRestoreFilePath = ""
	v.cpDeleteConfirmID = ""
	v.cpMu.Unlock()
	v.overlaysRev.Bump()
	v.localRev.Bump()
}

func (v *View) toggleCheckpointsPanel(snap viewSnapshot) {
	if v.cpPanelOpen {
		v.closeCheckpointsPanel()
		return
	}
	v.openCheckpointsPanel(snap, "")
}

func (v *View) createManualCheckpointAsync(snap viewSnapshot) {
	if v.client == nil || !snap.HasSession {
		v.store.PushToast("离线模式下无法创建代码检查点", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	v.cpMu.Lock()
	if v.cpCapturing {
		v.cpMu.Unlock()
		return
	}
	v.cpCapturing = true
	v.cpMu.Unlock()
	v.overlaysRev.Bump()

	label := strings.TrimSpace(v.cpLabelSig.Peek())
	uiCtx := currentUIContextSafe()
	go func(s api.Session, lbl string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := v.client.CreateSessionCheckpoint(ctx, s.ID, api.CreateSessionCheckpointRequest{
			AgentID: s.AgentID,
			Label:   lbl,
			Kind:    "manual",
		})
		v.cpMu.Lock()
		v.cpCapturing = false
		if err == nil && res.Checkpoint.ID != "" {
			if v.cpBySession == nil {
				v.cpBySession = make(map[string][]api.SessionCheckpoint)
			}
			// Prepend newly created checkpoint immediately, then refresh full list.
			existing := v.cpBySession[s.Key()]
			next := make([]api.SessionCheckpoint, 0, len(existing)+1)
			next = append(next, res.Checkpoint)
			for _, it := range existing {
				if it.ID != res.Checkpoint.ID {
					next = append(next, it)
				}
			}
			v.cpBySession[s.Key()] = next
		}
		v.cpMu.Unlock()

		if err != nil {
			v.store.PushToast("保存检查点失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.overlaysRev.Notify()
			return
		}
		if uiCtx != nil {
			uiCtx.Post(func() {
				v.cpLabelSig.Set("")
			})
		}
		v.store.PushToast(fmt.Sprintf("已保存检查点 #%d", res.Checkpoint.TurnNumber), state.ToastSuccess, 2800*time.Millisecond)
		v.ensureSessionCheckpointsLoaded(&snap, true)
		v.overlaysRev.Notify()
		v.localRev.Notify()
	}(snap.Session, label)
}

func (v *View) checkpointDiffRange(sessionKey string) (cp *api.SessionCheckpoint, fromTree, toTree, filePath, cacheKey string) {
	v.cpMu.RLock()
	defer v.cpMu.RUnlock()
	if v.cpActiveID == "" {
		return nil, "", "", "", ""
	}
	for i := range v.cpBySession[sessionKey] {
		if v.cpBySession[sessionKey][i].ID == v.cpActiveID {
			cpCopy := v.cpBySession[sessionKey][i]
			cp = &cpCopy
			break
		}
	}
	if cp == nil {
		return nil, "", "", "", ""
	}
	if v.cpCompareMode == "turn" && cp.Kind != "auto_before" && cp.PrevTreeSHA != "" {
		fromTree = cp.PrevTreeSHA
		toTree = cp.TreeSHA
	} else {
		fromTree = cp.TreeSHA
		toTree = "working"
	}
	filePath = v.cpSelectedFile
	cacheKey = sessionKey + "|" + fromTree + "|" + toTree + "|" + filePath
	return cp, fromTree, toTree, filePath, cacheKey
}

func (v *View) loadActiveCheckpointDiff(snap viewSnapshot) {
	if v.client == nil || !snap.HasSession {
		return
	}
	cp, fromTree, toTree, filePath, cacheKey := v.checkpointDiffRange(snap.SessionKey)
	if cp == nil || fromTree == "" {
		return
	}
	v.cpMu.Lock()
	if v.cpDiffCache == nil {
		v.cpDiffCache = make(map[string]api.SessionCheckpointDiff)
	}
	if _, ok := v.cpDiffCache[cacheKey]; ok {
		v.cpDiffLoading = false
		v.cpDiffErr = ""
		v.cpMu.Unlock()
		v.overlaysRev.Bump()
		return
	}
	v.cpDiffLoading = true
	v.cpDiffErr = ""
	v.cpMu.Unlock()
	v.overlaysRev.Bump()

	go func(s api.Session, from, to, fp, ck string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		diff, err := v.client.DiffSessionCheckpoint(ctx, s.ID, s.AgentID, from, to, fp)
		v.cpMu.Lock()
		v.cpDiffLoading = false
		if err != nil {
			v.cpDiffErr = err.Error()
		} else {
			if v.cpDiffCache == nil {
				v.cpDiffCache = make(map[string]api.SessionCheckpointDiff)
			}
			v.cpDiffCache[ck] = diff
			v.cpDiffErr = ""
		}
		v.cpMu.Unlock()
		v.overlaysRev.Notify()
	}(snap.Session, fromTree, toTree, filePath, cacheKey)
}

func (v *View) restoreCheckpointAsync(snap viewSnapshot, cp api.SessionCheckpoint, filePath string) {
	if v.client == nil || !snap.HasSession {
		v.store.PushToast("离线模式下无法回滚检查点", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	v.cpMu.Lock()
	if v.cpRestoringID != "" {
		v.cpMu.Unlock()
		return
	}
	v.cpRestoringID = cp.ID
	v.cpMu.Unlock()
	v.overlaysRev.Bump()

	go func(s api.Session, target api.SessionCheckpoint, fp string) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := v.client.RestoreSessionCheckpoint(ctx, s.ID, target.ID, s.AgentID, fp)
		v.cpMu.Lock()
		v.cpRestoringID = ""
		if err == nil {
			v.cpRestoreConfirmID = ""
			v.cpRestoreFilePath = ""
			// Clear diff cache because workspace working tree has changed.
			v.cpDiffCache = make(map[string]api.SessionCheckpointDiff)
		}
		v.cpMu.Unlock()
		if err != nil {
			v.store.PushToast("回滚检查点失败："+err.Error(), state.ToastError, 4000*time.Millisecond)
			v.overlaysRev.Notify()
			return
		}
		desc := fmt.Sprintf("#%d", target.TurnNumber)
		if fp != "" {
			desc = fmt.Sprintf("单文件 %s 至 #%d", fp, target.TurnNumber)
		}
		if res.Backup != nil {
			v.store.PushToast(fmt.Sprintf("已安全回滚 %s（当前工作区已自动备份为 #%d）", desc, res.Backup.TurnNumber), state.ToastSuccess, 4000*time.Millisecond)
		} else {
			v.store.PushToast("已安全回滚 "+desc, state.ToastSuccess, 3200*time.Millisecond)
		}
		v.ensureSessionCheckpointsLoaded(&snap, true)
		if s.Workspace != "" {
			go v.fetchWorktreesAsync(s)
		}
		v.overlaysRev.Notify()
	}(snap.Session, cp, filePath)
}

func (v *View) deleteCheckpointAsync(snap viewSnapshot, cp api.SessionCheckpoint) {
	if v.client == nil || !snap.HasSession {
		return
	}
	v.cpMu.Lock()
	if v.cpDeletingID != "" {
		v.cpMu.Unlock()
		return
	}
	v.cpDeletingID = cp.ID
	v.cpMu.Unlock()
	v.overlaysRev.Bump()

	go func(s api.Session, target api.SessionCheckpoint) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := v.client.DeleteSessionCheckpoint(ctx, s.ID, target.ID, s.AgentID)
		v.cpMu.Lock()
		v.cpDeletingID = ""
		if err == nil {
			v.cpDeleteConfirmID = ""
			if v.cpActiveID == target.ID {
				v.cpActiveID = ""
				v.cpSelectedFile = ""
			}
			list := v.cpBySession[s.Key()]
			next := make([]api.SessionCheckpoint, 0, len(list))
			for _, it := range list {
				if it.ID != target.ID {
					next = append(next, it)
				}
			}
			v.cpBySession[s.Key()] = next
		}
		v.cpMu.Unlock()
		if err != nil {
			v.store.PushToast("删除检查点失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.overlaysRev.Notify()
			return
		}
		v.store.PushToast(fmt.Sprintf("已删除检查点 #%d", target.TurnNumber), state.ToastInfo, 2500*time.Millisecond)
		v.overlaysRev.Notify()
		v.localRev.Notify()
		v.streamRev.Notify()
	}(snap.Session, cp)
}

func (v *View) renderCheckpointsPanel(p theme.Palette, snap viewSnapshot, availW, availH float32) {
	panelW := float32(480)
	if availW > 0 && panelW > availW-24 {
		panelW = max(320, availW-24)
	}
	panelH := float32(620)
	if availH > 0 {
		maxH := availH - theme.ChatHeaderHeight - 28
		if maxH > 260 && maxH < panelH {
			panelH = maxH
		}
	}

	items, loading, errText := v.sessionCheckpointsFor(snap.SessionKey)
	v.cpMu.RLock()
	capturing := v.cpCapturing
	activeID := v.cpActiveID
	compareMode := v.cpCompareMode
	selectedFile := v.cpSelectedFile
	diffLoading := v.cpDiffLoading
	diffErr := v.cpDiffErr
	restoreConfirmID := v.cpRestoreConfirmID
	restoreFilePath := v.cpRestoreFilePath
	restoringID := v.cpRestoringID
	deleteConfirmID := v.cpDeleteConfirmID
	deletingID := v.cpDeletingID
	v.cpMu.RUnlock()

	_, _, _, _, diffCacheKey := v.checkpointDiffRange(snap.SessionKey)
	var activeDiff *api.SessionCheckpointDiff
	if diffCacheKey != "" {
		v.cpMu.RLock()
		if d, ok := v.cpDiffCache[diffCacheKey]; ok {
			dCopy := d
			activeDiff = &dCopy
		}
		v.cpMu.RUnlock()
	}

	panel := ui.Column().Key("session-checkpoints-panel").
		Style(
			style.Position(style.Absolute),
			style.Top(theme.ChatHeaderHeight+8),
			style.Right(14),
			style.Width(panelW),
			style.MaxHeight(panelH),
			style.Radius(14),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
			style.Shadow(style.BoxShadow{X: 0, Y: 16, Blur: 36, Spread: -6, Color: style.RGBA(0, 0, 0, 0.28)}),
			style.Overflow(style.Clip),
		).
		Role(ui.RoleDialog).
		Label("代码检查点与安全回滚")

	panel.Children(func() {
		// Header
		ui.Row().
			Style(style.Width(style.Percent(100)), style.Padding(11, 14), style.Gap(8), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0), style.NoShrink(true)).
			Children(func() {
				svgIcon("clock", 15, p.Orange)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
					ui.Text("代码检查点与安全回滚").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(p.Ink))
					ui.Textf("共 %d 个快照 · 零污染 Git 树备份", len(items)).Style(style.FontSize(11), style.TextColor(p.Muted))
				})
				refreshBtn := ui.Box().Key("cp-refresh-btn").
					Style(style.Width(26), style.Height(26), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
					Disabled(loading).
					Tooltip("刷新检查点列表").
					Label("刷新检查点")
				refreshBtn.Children(func() {
					if loading {
						theme.LiveSpinner(p, 12)
					} else {
						svgIcon("refresh", 13, p.Muted)
					}
				})
				if !loading {
					refreshBtn.OnClick(func() {
						v.ensureSessionCheckpointsLoaded(&snap, true)
					})
				}

				closeBtn := ui.Box().Key("cp-close-btn").
					Style(style.Width(26), style.Height(26), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
					Label("关闭代码检查点")
				closeBtn.Children(func() { svgIcon("x", 13.5, p.Muted) })
				closeBtn.OnClick(v.closeCheckpointsPanel)
			})

		if !snap.CodeCheckpointsEnabled {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(20, 16), style.Gap(10), style.Align(style.Center)).Children(func() {
				svgIcon("clock", 24, p.Subtle)
				ui.Text("「代码检查点」插件已停用。如需自动记录轮次快照与安全回滚，请在插件设置中启用。").
					Style(style.FontSize(12), style.TextColor(p.Muted))
				goBtn := ui.Row().Key("cp-open-plugin-settings").
					Style(style.Height(28), style.Padding(0, 12), style.Align(style.Center), style.Radius(7), style.Background(p.Orange), style.Cursor(style.CursorPointer)).
					Label("前往插件管理")
				goBtn.Children(func() { ui.Text("前往插件管理").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.SubmitInk)) })
				goBtn.OnClick(func() {
					v.closeCheckpointsPanel()
					v.store.OpenSettings(state.SettingsTabPlugins)
					v.invalidate()
				})
			})
			return
		}

		if strings.TrimSpace(snap.Session.Workspace) == "" {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(20, 16), style.Gap(8), style.Align(style.Center)).Children(func() {
				svgIcon("folder", 22, p.Subtle)
				ui.Text("当前会话未关联工作区目录，无法创建或对比代码检查点。").Style(style.FontSize(12), style.TextColor(p.Muted))
			})
			return
		}

		// Manual snapshot capture bar
		ui.Row().
			Style(style.Width(style.Percent(100)), style.Padding(10, 14), style.Gap(7), style.Align(style.Center), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0), style.NoShrink(true)).
			Children(func() {
				ui.TextInput(v.cpLabelSig).
					Placeholder("可选备注，例如：重构登录逻辑前").
					OnSubmit(func() { v.createManualCheckpointAsync(snap) }).
					Key("cp-label-input").
					Disabled(capturing).
					Style(style.Grow(1), style.MinWidth(120), style.Height(30), style.FontSize(12))

				capLbl := "创建快照"
				if capturing {
					capLbl = "保存中…"
				}
				capBtn := ui.Row().Key("cp-create-btn").
					Style(style.Height(30), style.Padding(0, 11), style.Gap(5), style.Align(style.Center), style.Radius(7), style.Background(p.Orange), style.Cursor(style.CursorPointer), style.NoShrink(true)).
					Disabled(capturing).
					Label("创建快照")
				capBtn.Children(func() {
					if capturing {
						theme.LiveSpinner(p, 11)
					} else {
						svgIcon("plus", 12, p.SubmitInk)
					}
					ui.Text(capLbl).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
				})
				if !capturing {
					capBtn.OnClick(func() {
						v.createManualCheckpointAsync(snap)
					})
				}
			})

		// Body: checkpoint list + optional active diff view
		ui.ScrollView().Style(style.Width(style.Percent(100)), style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(10, 14), style.Gap(8)).Children(func() {
				if loading && len(items) == 0 {
					ui.Row().Style(style.Width(style.Percent(100)), style.Padding(16, 0), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 14)
						ui.Text("正在读取检查点记录…").Style(style.FontSize(12), style.TextColor(p.Muted))
					})
					return
				}
				if errText != "" && len(items) == 0 {
					ui.Row().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.5))).Children(func() {
						svgIcon("x-circle", 14, p.Red)
						ui.Text(errText).Style(style.FontSize(12), style.TextColor(p.Red), style.Grow(1), style.MinWidth(0))
						retryBtn := ui.Row().Key("cp-retry-load").
							Style(style.Height(24), style.Padding(0, 8), style.Align(style.Center), style.Radius(6), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Cursor(style.CursorPointer)).
							Label("重试")
						retryBtn.Children(func() { ui.Text("重试").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink)) })
						retryBtn.OnClick(func() { v.ensureSessionCheckpointsLoaded(&snap, true) })
					})
					return
				}
				if len(items) == 0 {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(18, 12), style.Gap(6), style.Align(style.Center)).Children(func() {
						svgIcon("clock", 22, p.Subtle)
						ui.Text("尚无代码检查点。每轮对话会自动保存零污染 Git 树快照，也可点击上方「创建快照」手动备份。").
							Style(style.FontSize(12), style.LineHeight(1.5), style.TextColor(p.Muted))
					})
					return
				}

				for _, cp := range items {
					cp := cp
					isSelected := activeID == cp.ID
					isConfirmRestore := restoreConfirmID == cp.ID && restoreFilePath == ""
					isConfirmDelete := deleteConfirmID == cp.ID
					isBaseline := cp.Kind == "auto_before"
					hasTurnDiff := !isBaseline && cp.PrevTreeSHA != ""

					cardBd := p.Border
					cardBg := p.WellBg
					if isSelected {
						cardBd = p.Orange
						cardBg = p.CardActive
					}
					ui.Column().Key("cp-card-"+cp.ID).
						Style(style.Width(style.Percent(100)), style.Padding(10, 11), style.Gap(6), style.Radius(10), style.Background(cardBg), style.BorderWidth(1), style.BorderColor(cardBd)).
						Children(func() {
							// Card top row
							ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
								ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(p.OrangeSoft), style.NoShrink(true)).Children(func() {
									ui.Textf("#%d", cp.TurnNumber).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(p.Orange), style.SingleLine(true))
								})
								ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.NoShrink(true)).Children(func() {
									ui.Text(checkpointKindLabel(cp.Kind)).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
								})
								if cp.Branch != "" {
									ui.Text(cp.Branch).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"))
								}
								ui.Spacer()
								if cp.CreatedAt != "" {
									ui.Text(formatCheckpointRelativeTime(cp.CreatedAt)).Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
								}
							})

							// Label
							lbl := strings.TrimSpace(cp.Label)
							if lbl == "" {
								lbl = "工作区检查点"
							}
							ui.Text(lbl).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink))

							// File delta stats
							ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
								switch {
								case isBaseline:
									ui.Text("本轮开始前工作区基线（可供安全回滚）").Style(style.FontSize(11), style.TextColor(p.Subtle))
								case cp.FilesChanged > 0:
									ui.Textf("%d 个文件变化", cp.FilesChanged).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
									if cp.Insertions > 0 {
										ui.Textf("+%d", cp.Insertions).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(650), style.TextColor(p.Emerald), style.SingleLine(true))
									}
									if cp.Deletions > 0 {
										ui.Textf("-%d", cp.Deletions).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
									}
								default:
									ui.Text("与上一快照无文件差异").Style(style.FontSize(11), style.TextColor(p.Subtle))
								}
							})

							// Actions row
							ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(func() {
								mkBtn := func(key, text string, active, danger, disabled bool, onClick func()) {
									bg := p.CardBg
									bd := p.Border
									fg := p.Ink
									if active {
										bg = p.BlueSoft
										bd = p.Blue
										fg = p.Blue
									} else if danger {
										bg = p.RedSoft
										bd = p.Red.Alpha(0.5)
										fg = p.Red
									}
									b := ui.Row().Key(key).
										Style(style.Height(24), style.Padding(0, 8), style.Align(style.Center), style.Radius(6), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Cursor(style.CursorPointer), style.NoShrink(true)).
										Disabled(disabled).
										Label(text)
									b.Children(func() { ui.Text(text).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true)) })
									if !disabled {
										b.OnClick(onClick)
									}
								}

								if hasTurnDiff {
									mkBtn("cp-diff-turn-"+cp.ID, "本轮变更", isSelected && compareMode == "turn", false, false, func() {
										v.cpMu.Lock()
										if v.cpActiveID == cp.ID && v.cpCompareMode == "turn" {
											v.cpActiveID = ""
											v.cpSelectedFile = ""
										} else {
											v.cpActiveID = cp.ID
											v.cpCompareMode = "turn"
											v.cpSelectedFile = ""
										}
										v.cpMu.Unlock()
										v.loadActiveCheckpointDiff(snap)
										v.overlaysRev.Bump()
									})
								}
								mkBtn("cp-diff-work-"+cp.ID, "查看 Diff", isSelected && compareMode == "working", false, false, func() {
									v.cpMu.Lock()
									if v.cpActiveID == cp.ID && v.cpCompareMode == "working" {
										v.cpActiveID = ""
										v.cpSelectedFile = ""
									} else {
										v.cpActiveID = cp.ID
										v.cpCompareMode = "working"
										v.cpSelectedFile = ""
									}
									v.cpMu.Unlock()
									v.loadActiveCheckpointDiff(snap)
									v.overlaysRev.Bump()
								})
								mkBtn("cp-restore-ask-"+cp.ID, "回滚到此", isConfirmRestore, false, restoringID != "", func() {
									v.cpMu.Lock()
									v.cpDeleteConfirmID = ""
									v.cpRestoreFilePath = ""
									if v.cpRestoreConfirmID == cp.ID {
										v.cpRestoreConfirmID = ""
									} else {
										v.cpRestoreConfirmID = cp.ID
									}
									v.cpMu.Unlock()
									v.overlaysRev.Bump()
								})

								ui.Spacer()
								if isConfirmDelete {
									mkBtn("cp-del-cancel-"+cp.ID, "取消", false, false, deletingID == cp.ID, func() {
										v.cpMu.Lock()
										v.cpDeleteConfirmID = ""
										v.cpMu.Unlock()
										v.overlaysRev.Bump()
									})
									delLbl := "确认删除"
									if deletingID == cp.ID {
										delLbl = "删除中…"
									}
									mkBtn("cp-del-confirm-"+cp.ID, delLbl, false, true, deletingID == cp.ID, func() {
										v.deleteCheckpointAsync(snap, cp)
									})
								} else {
									delBtn := ui.Box().Key("cp-del-ask-"+cp.ID).
										Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.RedSoft)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
										Disabled(deletingID != "").
										Tooltip("删除此检查点").
										Label(fmt.Sprintf("删除检查点 #%d", cp.TurnNumber))
									delBtn.Children(func() { svgIcon("trash", 12, p.Subtle) })
									if deletingID == "" {
										delBtn.OnClick(func() {
											v.cpMu.Lock()
											v.cpRestoreConfirmID = ""
											v.cpDeleteConfirmID = cp.ID
											v.cpMu.Unlock()
											v.overlaysRev.Bump()
										})
									}
								}
							})

							// Two-step restore confirmation box
							if isConfirmRestore {
								ui.Column().Key("cp-restore-confirm-"+cp.ID).
									Style(style.Width(style.Percent(100)), style.Padding(9, 10), style.Gap(6), style.Radius(8), style.Background(p.AmberSoft), style.BorderWidth(1), style.BorderColor(p.Amber.Alpha(0.6))).
									Children(func() {
										ui.Textf("确认将工作区回滚至 #%d？", cp.TurnNumber).Style(style.FontSize(12), style.FontWeight(700), style.TextColor(p.Ink))
										ui.Text("系统会先自动把当前工作区保存为「回滚前备份」检查点，可随时撤销；.gitignore 忽略的文件会完整保留。").
											Style(style.FontSize(11), style.LineHeight(1.45), style.TextColor(p.Muted))
										ui.Row().Style(style.Justify(style.End), style.Gap(6)).Children(func() {
											cBtn := ui.Row().Key("cp-restore-cancel-"+cp.ID).
												Style(style.Height(25), style.Padding(0, 9), style.Align(style.Center), style.Radius(6), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Cursor(style.CursorPointer)).
												Label("取消回滚")
											cBtn.Children(func() { ui.Text("取消").Style(style.FontSize(11), style.TextColor(p.Muted)) })
											cBtn.OnClick(func() {
												v.cpMu.Lock()
												v.cpRestoreConfirmID = ""
												v.cpMu.Unlock()
												v.overlaysRev.Bump()
											})

											okLbl := "确认安全回滚"
											if restoringID == cp.ID {
												okLbl = "回滚中…"
											}
											okBtn := ui.Row().Key("cp-restore-do-"+cp.ID).
												Style(style.Height(25), style.Padding(0, 10), style.Align(style.Center), style.Radius(6), style.Background(p.Orange), style.Cursor(style.CursorPointer)).
												Disabled(restoringID == cp.ID).
												Label("确认安全回滚")
											okBtn.Children(func() { ui.Text(okLbl).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.SubmitInk)) })
											if restoringID != cp.ID {
												okBtn.OnClick(func() {
													v.restoreCheckpointAsync(snap, cp, "")
												})
											}
										})
									})
							}

							// Inline Diff Drawer when selected
							if isSelected {
								v.renderCheckpointDiffSection(p, snap, cp, activeDiff, diffLoading, diffErr, selectedFile, restoreConfirmID, restoreFilePath, restoringID)
							}
						})
				}
			})
		})
	})
}

func (v *View) renderCheckpointDiffSection(
	p theme.Palette,
	snap viewSnapshot,
	cp api.SessionCheckpoint,
	diff *api.SessionCheckpointDiff,
	loading bool,
	errText string,
	selectedFile string,
	restoreConfirmID string,
	restoreFilePath string,
	restoringID string,
) {
	ui.Column().Key("cp-diff-box-"+cp.ID).
		Style(style.Width(style.Percent(100)), style.Padding(8, 9), style.Gap(6), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong)).
		Children(func() {
			if loading {
				ui.Row().Style(style.Padding(8, 0), style.Gap(6), style.Align(style.Center)).Children(func() {
					theme.LiveSpinner(p, 12)
					ui.Text("正在计算检查点差异…").Style(style.FontSize(11.5), style.TextColor(p.Muted))
				})
				return
			}
			if errText != "" {
				ui.Text("读取 Diff 失败："+errText).Style(style.FontSize(11.5), style.TextColor(p.Red))
				return
			}
			if diff == nil {
				return
			}
			if len(diff.Files) == 0 && strings.TrimSpace(diff.Diff) == "" {
				ui.Text("所选范围无代码差异。").Style(style.FontSize(11.5), style.TextColor(p.Muted))
				return
			}

			// File list with click-to-filter and single-file restore
			if len(diff.Files) > 0 {
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(3)).Children(func() {
					for _, f := range diff.Files {
						f := f
						isCurFile := selectedFile == f.Path
						isConfirmFile := restoreConfirmID == cp.ID && restoreFilePath == f.Path
						rowBg := style.Transparent
						if isCurFile {
							rowBg = p.BlueSoft
						}
						ui.Row().Key("cp-diff-file-"+cp.ID+"-"+f.Path).
							Style(style.Width(style.Percent(100)), style.Padding(3, 6), style.Gap(6), style.Align(style.Center), style.Radius(5), style.Background(rowBg)).
							Children(func() {
								fBtn := ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(5), style.Align(style.Center), style.Cursor(style.CursorPointer)).Label(f.Path)
								fBtn.Children(func() {
									ui.Text(f.Path).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
									if f.Insertions > 0 {
										ui.Textf("+%d", f.Insertions).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Emerald), style.SingleLine(true))
									}
									if f.Deletions > 0 {
										ui.Textf("-%d", f.Deletions).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Red), style.SingleLine(true))
									}
								})
								fBtn.OnClick(func() {
									v.cpMu.Lock()
									if v.cpSelectedFile == f.Path {
										v.cpSelectedFile = ""
									} else {
										v.cpSelectedFile = f.Path
									}
									v.cpMu.Unlock()
									v.loadActiveCheckpointDiff(snap)
									v.overlaysRev.Bump()
								})

								if isConfirmFile {
									okF := ui.Row().Key("cp-restore-file-ok-"+f.Path).
										Style(style.Height(20), style.Padding(0, 6), style.Align(style.Center), style.Radius(4), style.Background(p.Orange), style.Cursor(style.CursorPointer), style.NoShrink(true)).
										Label("确认恢复文件")
									okF.Children(func() { ui.Text("确认恢复").Style(style.FontSize(10), style.FontWeight(700), style.TextColor(p.SubmitInk)) })
									okF.OnClick(func() {
										v.restoreCheckpointAsync(snap, cp, f.Path)
									})
								} else {
									rfBtn := ui.Row().Key("cp-restore-file-ask-"+f.Path).
										Style(style.Height(20), style.Padding(0, 6), style.Align(style.Center), style.Radius(4), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
										Disabled(restoringID != "").
										Label("恢复单文件 " + f.Path)
									rfBtn.Children(func() { ui.Text("恢复文件").Style(style.FontSize(10), style.FontWeight(600), style.TextColor(p.Orange)) })
									if restoringID == "" {
										rfBtn.OnClick(func() {
											v.cpMu.Lock()
											v.cpRestoreConfirmID = cp.ID
											v.cpRestoreFilePath = f.Path
											v.cpMu.Unlock()
											v.overlaysRev.Bump()
										})
									}
								}
							})
					}
				})
			}

			// Color-coded unified diff lines
			if strings.TrimSpace(diff.Diff) != "" {
				lines := strings.Split(diff.Diff, "\n")
				maxLines := 180
				truncatedLocal := false
				if len(lines) > maxLines {
					lines = lines[:maxLines]
					truncatedLocal = true
				}
				ui.ScrollView().Style(style.Width(style.Percent(100)), style.MaxHeight(220), style.Radius(6), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).Children(func() {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(6, 8), style.Gap(1)).Children(func() {
						for i, line := range lines {
							col := p.Muted
							bg := style.Transparent
							switch {
							case strings.HasPrefix(line, "diff --git "), strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "+++ "):
								col = p.Ink
							case strings.HasPrefix(line, "@@"):
								col = p.Blue
							case strings.HasPrefix(line, "+"):
								col = p.Emerald
								bg = p.EmeraldSoft.Alpha(0.45)
							case strings.HasPrefix(line, "-"):
								col = p.Red
								bg = p.RedSoft.Alpha(0.45)
							}
							if line == "" {
								line = " "
							}
							ui.Box().Key(fmt.Sprintf("cp-dl-%d", i)).Style(style.Width(style.Percent(100)), style.Background(bg)).Children(func() {
								ui.Text(line).Style(style.Font("monospace"), style.FontSize(10.5), style.LineHeight(1.42), style.TextColor(col))
							})
						}
						if truncatedLocal || diff.Truncated {
							ui.Text("… 差异内容较长，点击上方单个文件可过滤查看精确变更 …").Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.Padding(4, 0, 0, 0))
						}
					})
				})
			}
		})
}
