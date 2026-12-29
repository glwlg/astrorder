package meetings

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func isActionTrackedInInbox(item api.MeetingActionItem) bool {
	if item.TrackInInbox != nil && !*item.TrackInInbox {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(item.Ownership), "others")
}

func actionTrackLabel(item api.MeetingActionItem) string {
	if !isActionTrackedInInbox(item) {
		return "+ 加入待办"
	}
	if strings.EqualFold(strings.TrimSpace(item.Ownership), "owed_to_me") {
		return "需我盯办"
	}
	return "我的待办"
}

func buildActionDispatchPayload(meetingTitle string, item api.MeetingActionItem) string {
	title := strings.TrimSpace(meetingTitle)
	if title == "" {
		title = strings.TrimSpace(item.MeetingTitle)
	}
	if title == "" {
		title = "会议纪要"
	}
	var b strings.Builder
	b.WriteString("请协助跟进会议《")
	b.WriteString(title)
	b.WriteString("》的行动项：")
	b.WriteString(strings.TrimSpace(item.Text))
	if strings.TrimSpace(item.Owner) != "" {
		b.WriteString("（负责人：")
		b.WriteString(strings.TrimSpace(item.Owner))
		b.WriteString("）")
	}
	if strings.TrimSpace(item.DueDate) != "" {
		b.WriteString("（截止：")
		b.WriteString(strings.TrimSpace(item.DueDate))
		b.WriteString("）")
	}
	return b.String()
}

func (p *Page) renderActionsTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	// Determine source list: current meeting action items vs all meetings action items from ListMeetingActionItems.
	useAll := p.actionsScopeAll || selected == nil
	var items []api.MeetingActionItem
	if useAll {
		items = append(items, snap.GlobalActions...)
		// Fallback to flattening loaded meetings if global list hasn't returned yet
		if len(items) == 0 && len(snap.Meetings) > 0 {
			for _, m := range snap.Meetings {
				for _, it := range m.ActionItems {
					if it.MeetingID == "" {
						it.MeetingID = m.ID
					}
					if it.MeetingTitle == "" {
						it.MeetingTitle = m.Title
					}
					items = append(items, it)
				}
			}
		}
	} else {
		for _, it := range selected.ActionItems {
			if it.MeetingID == "" {
				it.MeetingID = selected.ID
			}
			if it.MeetingTitle == "" {
				it.MeetingTitle = selected.Title
			}
			items = append(items, it)
		}
	}

	// Filter by status, priority, tracked-in-inbox, and search query
	q := strings.ToLower(strings.TrimSpace(p.actionsSearch))
	filtered := make([]api.MeetingActionItem, 0, len(items))
	openCount := 0
	for _, it := range items {
		isDone := strings.EqualFold(strings.TrimSpace(it.Status), "done")
		if !isDone {
			openCount++
		}
		if p.actionsStatusFilter == "open" && isDone {
			continue
		}
		if p.actionsStatusFilter == "done" && !isDone {
			continue
		}
		if p.actionsPriorityFilt != "" && !strings.EqualFold(strings.TrimSpace(it.Priority), p.actionsPriorityFilt) {
			continue
		}
		if p.actionsTrackedOnly && !isActionTrackedInInbox(it) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(it.Text + " " + it.Owner + " " + it.MeetingTitle + " " + it.DueDate)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, it)
	}

	// Header & Filter Controls Card
	ui.Column(c.Key("meetings-actions-toolbar")).
		FillWidth().
		Padding(12, 14).
		Gap(10).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, fmt.Sprintf("待办事项 (%d 未完成 / 共 %d)", openCount, len(items))).
					FontSize(13).
					Bold().
					TextColor(pal.Ink)
				if snap.LoadingActions {
					theme.LiveSpinner(c, pal, 13)
				}
				ui.Spacer(c)

				if selected != nil {
					curBtn := segmentedChip(c, pal, "actions-scope-cur", "当前会议", !useAll)
					if curBtn.Clicked() {
						p.actionsScopeAll = false
					}
				}
				allBtn := segmentedChip(c, pal, "actions-scope-all", "全部会议", useAll)
				if allBtn.Clicked() {
					p.actionsScopeAll = true
					p.refreshActionItemsAsync()
				}

				refBtn := smallGhostButton(c, pal, "actions-refresh-btn", "refresh", "刷新待办")
				if refBtn.Clicked() {
					p.refreshActionItemsAsync()
					p.refreshMeetingsAsync()
				}

				if selected != nil {
					addBtn := primaryAccentButton(c, pal, "actions-add-toggle", "plus", "添加待办", false).Height(28)
					if addBtn.Clicked() {
						p.addingAction = !p.addingAction
					}
				}
			})

			// Status + Priority + Inbox Sync + Search Filter Row
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				stFilters := []struct {
					id, label string
				}{
					{"all", "全部状态"},
					{"open", "未完成"},
					{"done", "已完成"},
				}
				for _, sf := range stFilters {
					sf := sf
					chip := segmentedChip(c, pal, "actions-st-"+sf.id, sf.label, p.actionsStatusFilter == sf.id)
					if chip.Clicked() {
						p.actionsStatusFilter = sf.id
					}
				}

				highChip := segmentedChip(c, pal, "actions-prio-high", "高优先", p.actionsPriorityFilt == "high")
				if highChip.Clicked() {
					if p.actionsPriorityFilt == "high" {
						p.actionsPriorityFilt = ""
					} else {
						p.actionsPriorityFilt = "high"
					}
				}

				mineChip := segmentedChip(c, pal, "actions-tracked-only", "仅个人待办", p.actionsTrackedOnly)
				if mineChip.Clicked() {
					p.actionsTrackedOnly = !p.actionsTrackedOnly
				}

				ui.Row(c.Key("actions-search-box")).
					Grow(1).
					MinWidth(160).
					Height(26).
					Padding(0, 8).
					Gap(5).
					AlignItems(ui.Center).
					Radius(6).
					Background(pal.CardActive).
					Border(1, pal.Border).
					Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(c, svg).FontSize(12).TextColor(pal.Subtle).Shrink(0)
						}
						ui.TextInput(c.Key("actions-search-input"), &p.actionsSearch).
							Placeholder("筛选待办、负责人或会议…").
							FontSize(11.5).
							TextColor(pal.Ink).
							PlaceholderColor(pal.Subtle).
							Background(ui.Transparent).
							Border(0, ui.Transparent).
							Grow(1).
							MinWidth(0)
					})
			})

			// Inline New Action Item Form
			if p.addingAction && selected != nil {
				p.renderNewActionForm(c, pal, *selected, "actions")
			}
		})

	// Action Items List Card
	ui.Column(c.Key("meetings-actions-list")).
		FillWidth().
		Padding(12, 14).
		Gap(8).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			if len(filtered) == 0 {
				ui.Column(c).FillWidth().Padding(22, 10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "暂无待办事项。生成会议纪要或点击「添加待办」后会自动在此追踪。").
						FontSize(12.5).
						TextColor(pal.Muted)
				})
				return
			}

			for idx, item := range filtered {
				item := item
				p.renderActionItemRow(c, pal, snap, idx, item, useAll)
			}
		})
}

func (p *Page) renderNewActionForm(c *ui.Context, pal theme.Palette, selected api.MeetingRecord, keyPrefix string) {
	ui.Column(c.Key(keyPrefix+"-new-form")).
		FillWidth().
		Padding(10, 12).
		Gap(8).
		Radius(8).
		Background(pal.WellBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
				ui.TextInput(c.Key(keyPrefix+"-new-text"), &p.newActionText).
					Placeholder("输入待办事项内容…").
					FontSize(12.5).
					Height(30).
					Grow(2).
					MinWidth(200)
				ui.TextInput(c.Key(keyPrefix+"-new-owner"), &p.newActionOwner).
					Placeholder("负责人").
					FontSize(12).
					Height(30).
					Width(100)
				ui.TextInput(c.Key(keyPrefix+"-new-due"), &p.newActionDue).
					Placeholder("截止 YYYY-MM-DD").
					Font("monospace").
					FontSize(12).
					Height(30).
					Width(130)
			})
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "优先级：").FontSize(11.5).TextColor(pal.Muted)
				for _, pr := range []string{"high", "medium", "low"} {
					pr := pr
					chip := segmentedChip(c, pal, keyPrefix+"-new-prio-"+pr, formatPriorityLabel(pr), p.newActionPriority == pr)
					if chip.Clicked() {
						p.newActionPriority = pr
					}
				}
				ui.Checkbox(c.Key(keyPrefix+"-new-track"), &p.newActionTrackInbox, "同步到个人待办")
				ui.Spacer(c)
				cancelBtn := smallGhostButton(c, pal, keyPrefix+"-new-cancel", "", "取消")
				if cancelBtn.Clicked() {
					p.addingAction = false
				}
				saveBtn := primaryAccentButton(c, pal, keyPrefix+"-new-submit", "check", "确认添加", strings.TrimSpace(p.newActionText) == "").Height(28)
				if strings.TrimSpace(p.newActionText) != "" && saveBtn.Clicked() {
					next := p.mergedRecordForSave(selected)
					prio := p.newActionPriority
					if prio == "" {
						prio = "medium"
					}
					track := p.newActionTrackInbox
					ownership := "mine"
					if !track {
						ownership = "others"
					}
					next.ActionItems = append(append([]api.MeetingActionItem(nil), next.ActionItems...), api.MeetingActionItem{
						ID:           fmt.Sprintf("act-%d", time.Now().UnixNano()),
						MeetingID:    selected.ID,
						MeetingTitle: selected.Title,
						Text:         strings.TrimSpace(p.newActionText),
						Owner:        strings.TrimSpace(p.newActionOwner),
						DueDate:      strings.TrimSpace(p.newActionDue),
						Priority:     prio,
						Status:       "open",
						Ownership:    ownership,
						TrackInInbox: &track,
					})
					p.newActionText = ""
					p.newActionOwner = ""
					p.newActionDue = ""
					p.newActionPriority = "medium"
					p.newActionTrackInbox = true
					p.addingAction = false
					p.saveCurrentMeetingAsync(next)
				}
			})
		})
}

func (p *Page) renderActionItemRow(c *ui.Context, pal theme.Palette, snap pageSnapshot, idx int, item api.MeetingActionItem, showMeetingTitle bool) {
	isDone := strings.EqualFold(strings.TrimSpace(item.Status), "done")
	isTracked := isActionTrackedInInbox(item)
	editing := p.editingActionID != "" && p.editingActionID == item.ID
	rowKey := item.ID
	if rowKey == "" {
		rowKey = fmt.Sprintf("item-%d", idx)
	}

	if editing {
		ui.Column(c.Key("action-edit-card-"+rowKey)).
			FillWidth().
			Padding(10, 12).
			Gap(8).
			Radius(8).
			Background(pal.OrangeSoft).
			Border(1, pal.Orange).
			Children(func() {
				ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
					ui.TextInput(c.Key("action-edit-text-"+rowKey), &p.editActionText).
						Placeholder("行动项描述…").
						FontSize(12.5).
						Height(30).
						Grow(2).
						MinWidth(200)
					ui.TextInput(c.Key("action-edit-owner-"+rowKey), &p.editActionOwner).
						Placeholder("负责人").
						FontSize(12).
						Height(30).
						Width(100)
					ui.TextInput(c.Key("action-edit-due-"+rowKey), &p.editActionDue).
						Placeholder("YYYY-MM-DD").
						Font("monospace").
						FontSize(12).
						Height(30).
						Width(120)
				})
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "优先级：").FontSize(11.5).TextColor(pal.Muted)
					for _, pr := range []string{"high", "medium", "low"} {
						pr := pr
						chip := segmentedChip(c, pal, "action-edit-prio-"+rowKey+"-"+pr, formatPriorityLabel(pr), p.editActionPriority == pr)
						if chip.Clicked() {
							p.editActionPriority = pr
						}
					}
					ui.Spacer(c)
					cancelBtn := smallGhostButton(c, pal, "action-edit-cancel-"+rowKey, "", "取消")
					if cancelBtn.Clicked() {
						p.editingActionID = ""
					}
					saveBtn := primaryAccentButton(c, pal, "action-edit-save-"+rowKey, "check", "保存待办", strings.TrimSpace(p.editActionText) == "").Height(28)
					if strings.TrimSpace(p.editActionText) != "" && saveBtn.Clicked() {
						txt := strings.TrimSpace(p.editActionText)
						owner := strings.TrimSpace(p.editActionOwner)
						due := strings.TrimSpace(p.editActionDue)
						prio := p.editActionPriority
						p.editingActionID = ""
						p.patchActionItemAsync(api.MeetingActionItemPatchRequest{
							MeetingID: item.MeetingID,
							ItemID:    item.ID,
							Text:      &txt,
							Owner:     &owner,
							DueDate:   &due,
							Priority:  &prio,
						})
					}
				})
			})
		return
	}

	bg := pal.CardActive
	if isDone {
		bg = pal.WellBg
	}

	ui.Row(c.Key("action-row-"+rowKey)).
		FillWidth().
		Padding(9, 12).
		Gap(8).
		AlignItems(ui.Center).
		Radius(8).
		Background(bg).
		Border(1, pal.Border).
		Children(func() {
			// Tactile Braun Checkbox Toggle
			checkBg := pal.CardBg
			checkBorder := pal.BorderStrong
			if isDone {
				checkBg = pal.Emerald
				checkBorder = pal.Emerald
			}
			chk := ui.Box(c.Key("action-toggle-"+rowKey)).
				Size(20, 20).
				Radius(5).
				Background(checkBg).
				Border(1.5, checkBorder).
				Center().
				Cursor(ui.CursorPointer).
				Label("切换待办 " + item.Text).
				Shrink(0)
			chk.Children(func() {
				if isDone {
					if svg := theme.Icon("check"); svg != nil {
						ui.Icon(c, svg).FontSize(12).TextColor(ui.Hex("#FFFFFF"))
					}
				}
			})
			if chk.Clicked() {
				p.toggleActionItemAsync(item, !isDone)
			}

			// Text & Metadata
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				txtEl := ui.Text(c, item.Text).FontSize(13).LineHeight(1.4)
				if isDone {
					txtEl.TextColor(pal.Muted).Strikethrough()
				} else {
					txtEl.TextColor(pal.Ink)
				}
				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					// Sync-to-Todo Inbox Toggle Pill (1:1 MeetingsPage.tsx:1908-1919)
					trackBg := pal.WellBg
					trackFg := pal.Muted
					if isTracked {
						trackBg = pal.EmeraldSoft
						trackFg = pal.Emerald
					}
					trackPill := ui.Row(c.Key("action-track-"+rowKey)).
						Height(20).
						Padding(0, 7).
						AlignItems(ui.Center).
						Radius(10).
						Background(trackBg).
						Cursor(ui.CursorPointer).
						Label("同步待办 " + item.Text).
						Tooltip("点击切换是否同步至个人待办收件箱").
						Shrink(0)
					trackPill.Children(func() {
						ui.Text(c, actionTrackLabel(item)).FontSize(10.5).Bold().TextColor(trackFg).NoWrap()
					})
					if trackPill.Clicked() {
						p.toggleActionTrackInInboxAsync(item)
					}

					if item.Priority == "high" {
						badgePill(c, pal, "高优先", pal.RedSoft, pal.Red)
					} else if item.Priority == "low" {
						badgePill(c, pal, "低优先", pal.WellBg, pal.Subtle)
					}
					if strings.TrimSpace(item.Owner) != "" {
						badgePill(c, pal, "负责人: "+item.Owner, pal.BlueSoft, pal.Blue)
					}
					if strings.TrimSpace(item.DueDate) != "" {
						badgePill(c, pal, "截止 "+item.DueDate, pal.AmberSoft, pal.Amber)
					}
					if showMeetingTitle && strings.TrimSpace(item.MeetingTitle) != "" {
						srcLink := ui.Row(c.Key("action-src-mtg-"+rowKey)).
							Cursor(ui.CursorPointer).
							Label("打开会议 " + item.MeetingTitle)
						srcLink.Children(func() {
							ui.Text(c, "来自《"+item.MeetingTitle+"》").FontSize(11).TextColor(pal.Blue).SingleLine().Ellipsis("…")
						})
						if srcLink.Clicked() && item.MeetingID != "" {
							if rec := p.findMeeting(snap.Meetings, item.MeetingID); rec != nil {
								p.selectMeeting(*rec)
								p.SetTab(TabMinutes)
							}
						}
					}
				})
			})

			// Dispatch to AI Chat, Inline Edit & Delete buttons
			sendBtn := smallGhostButton(c, pal, "action-send-chat-"+rowKey, "send", "派发对话").
				Height(26).
				Padding(0, 8).
				Tooltip("发送到 AI 对话协助跟进")
			if sendBtn.Clicked() {
				p.openDispatchToChatModal("行动项："+item.Text, buildActionDispatchPayload(item.MeetingTitle, item))
			}

			editBtn := smallGhostButton(c, pal, "action-edit-btn-"+rowKey, "edit", "编辑").Height(26).Padding(0, 8)
			if editBtn.Clicked() {
				p.editingActionID = item.ID
				p.editActionText = item.Text
				p.editActionOwner = item.Owner
				p.editActionDue = item.DueDate
				p.editActionPriority = item.Priority
				if p.editActionPriority == "" {
					p.editActionPriority = "medium"
				}
			}

			delBtn := smallGhostButton(c, pal, "action-del-btn-"+rowKey, "trash", "删除").Height(26).Padding(0, 8)
			if delBtn.Clicked() {
				p.deleteActionItemAsync(item.MeetingID, item.ID)
			}
		})
}

func (p *Page) toggleActionTrackInInboxAsync(item api.MeetingActionItem) {
	nextTrack := !isActionTrackedInInbox(item)
	nextOwner := "mine"
	if !nextTrack {
		nextOwner = "others"
	}
	if p.client == nil {
		item.TrackInInbox = &nextTrack
		item.Ownership = nextOwner
		p.mu.Lock()
		p.updateActionItemLocalLocked(item)
		p.mu.Unlock()
		p.invalidate()
		return
	}
	p.patchActionItemAsync(api.MeetingActionItemPatchRequest{
		MeetingID:    item.MeetingID,
		ItemID:       item.ID,
		TrackInInbox: &nextTrack,
		Ownership:    &nextOwner,
	})
}

func (p *Page) toggleActionItemAsync(item api.MeetingActionItem, done bool) {
	if p.client == nil {
		st := "open"
		if done {
			st = "done"
		}
		item.Status = st
		p.mu.Lock()
		p.updateActionItemLocalLocked(item)
		p.mu.Unlock()
		p.invalidate()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, err := p.client.ToggleMeetingActionItem(ctx, item.MeetingID, item.ID, done)
		if err != nil {
			p.mu.Lock()
			p.lastError = "更新待办状态失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("更新待办状态失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		if updated.ID == "" {
			updated = item
			if done {
				updated.Status = "done"
			} else {
				updated.Status = "open"
			}
		}
		p.mu.Lock()
		p.updateActionItemLocalLocked(updated)
		p.mu.Unlock()
		p.invalidate()
	}()
}

func (p *Page) patchActionItemAsync(req api.MeetingActionItemPatchRequest) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, err := p.client.PatchMeetingActionItem(ctx, req)
		if err != nil {
			p.mu.Lock()
			p.lastError = "编辑待办失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("编辑待办失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		p.mu.Lock()
		p.updateActionItemLocalLocked(updated)
		p.mu.Unlock()
		p.pushToast("已保存待办修改", state.ToastSuccess)
		p.invalidate()
	}()
}

func (p *Page) deleteActionItemAsync(meetingID, itemID string) {
	if p.client == nil {
		p.mu.Lock()
		p.removeActionItemLocalLocked(meetingID, itemID)
		p.mu.Unlock()
		p.invalidate()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.client.DeleteMeetingActionItem(ctx, meetingID, itemID); err != nil {
			p.mu.Lock()
			p.lastError = "删除待办失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("删除待办失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		p.mu.Lock()
		p.removeActionItemLocalLocked(meetingID, itemID)
		p.mu.Unlock()
		p.pushToast("已删除待办事项", state.ToastInfo)
		p.invalidate()
	}()
}

func (p *Page) updateActionItemLocalLocked(updated api.MeetingActionItem) {
	if len(p.globalActionItems) > 0 {
		nextGlobal := append([]api.MeetingActionItem(nil), p.globalActionItems...)
		for i := range nextGlobal {
			if nextGlobal[i].ID == updated.ID {
				nextGlobal[i] = updated
				break
			}
		}
		p.globalActionItems = nextGlobal
	}
	for i := range p.meetings {
		if updated.MeetingID != "" && p.meetings[i].ID != updated.MeetingID {
			continue
		}
		for j := range p.meetings[i].ActionItems {
			if p.meetings[i].ActionItems[j].ID == updated.ID {
				nextItems := append([]api.MeetingActionItem(nil), p.meetings[i].ActionItems...)
				nextItems[j] = updated
				p.meetings[i].ActionItems = nextItems
				break
			}
		}
	}
	p.recountOpenActionsLocked()
}

func (p *Page) removeActionItemLocalLocked(meetingID, itemID string) {
	nextGlobal := make([]api.MeetingActionItem, 0, len(p.globalActionItems))
	for _, it := range p.globalActionItems {
		if it.ID != itemID {
			nextGlobal = append(nextGlobal, it)
		}
	}
	p.globalActionItems = nextGlobal

	for i := range p.meetings {
		if meetingID != "" && p.meetings[i].ID != meetingID {
			continue
		}
		next := make([]api.MeetingActionItem, 0, len(p.meetings[i].ActionItems))
		for _, it := range p.meetings[i].ActionItems {
			if it.ID != itemID {
				next = append(next, it)
			}
		}
		p.meetings[i].ActionItems = next
	}
	p.recountOpenActionsLocked()
}

func (p *Page) recountOpenActionsLocked() {
	cnt := 0
	for _, it := range p.globalActionItems {
		if !strings.EqualFold(strings.TrimSpace(it.Status), "done") {
			cnt++
		}
	}
	p.globalOpenActions = cnt
}
