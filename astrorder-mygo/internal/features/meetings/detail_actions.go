package meetings

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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

func (p *Page) filterActionItems(items []api.MeetingActionItem, query string) ([]api.MeetingActionItem, int) {
	q := strings.ToLower(strings.TrimSpace(query))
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
	return filtered, openCount
}

func (p *Page) renderActionsTab(pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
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

	openCount := 0
	for _, it := range items {
		if !strings.EqualFold(strings.TrimSpace(it.Status), "done") {
			openCount++
		}
	}

	// Header & Filter Controls Card
	ui.Column().Key("meetings-actions-toolbar").
		Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(10), s.Radius(10), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Textf("待办事项 (%d 未完成 / 共 %d)", openCount, len(items)).
					Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
				if snap.LoadingActions {
					theme.LiveSpinner(pal, 13)
				}
				ui.Spacer()

				if selected != nil {
					curBtn := segmentedChip(pal, "actions-scope-cur", "当前会议", !useAll)
					curBtn.OnClick(func() {
						p.actionsScopeAll = false
						p.bump()
					})
				}
				allBtn := segmentedChip(pal, "actions-scope-all", "全部会议", useAll)
				allBtn.OnClick(func() {
					p.actionsScopeAll = true
					p.bump()
					p.refreshActionItemsAsync()
				})

				refBtn := smallGhostButton(pal, "actions-refresh-btn", "refresh", "刷新待办")
				refBtn.OnClick(func() {
					p.refreshActionItemsAsync()
					p.refreshMeetingsAsync()
				})

				if selected != nil {
					addBtn := primaryAccentButton(pal, "actions-add-toggle", "plus", "添加待办", false).Style(s.Height(28))
					addBtn.OnClick(func() {
						p.addingAction = !p.addingAction
						p.bump()
					})
				}
			})

			// Status + Priority + Inbox Sync + Search Filter Row
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				stFilters := []struct {
					id, label string
				}{
					{"all", "全部状态"},
					{"open", "未完成"},
					{"done", "已完成"},
				}
				for _, sf := range stFilters {
					sf := sf
					chip := segmentedChip(pal, "actions-st-"+sf.id, sf.label, p.actionsStatusFilter == sf.id)
					chip.OnClick(func() {
						p.actionsStatusFilter = sf.id
						p.bump()
					})
				}

				highChip := segmentedChip(pal, "actions-prio-high", "高优先", p.actionsPriorityFilt == "high")
				highChip.OnClick(func() {
					if p.actionsPriorityFilt == "high" {
						p.actionsPriorityFilt = ""
					} else {
						p.actionsPriorityFilt = "high"
					}
					p.bump()
				})

				mineChip := segmentedChip(pal, "actions-tracked-only", "仅个人待办", p.actionsTrackedOnly)
				mineChip.OnClick(func() {
					p.actionsTrackedOnly = !p.actionsTrackedOnly
					p.bump()
				})

				ui.Row().Key("actions-search-box").
					Style(s.Grow(1), s.MinWidth(160), s.Height(26), s.Padding(0, 8), s.Gap(5), s.Align(s.Center), s.Radius(6), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border)).
					Children(func() {
						if svg := theme.Icon("search"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(12), s.TextColor(pal.Subtle), s.NoShrink(true))
						}
						ui.TextInput(p.actionsSearchSig).
							Placeholder("筛选待办、负责人或会议…").Key("actions-search-input").
							Style(s.FontSize(11.5), s.TextColor(pal.Ink), s.PlaceholderColor(pal.Subtle), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent), s.Grow(1), s.MinWidth(0))
					})
			})

			// Inline New Action Item Form
			if p.addingAction && selected != nil {
				p.renderNewActionForm(pal, *selected, "actions")
			}
		})

	// Action Items List Card
	ui.Column().Key("meetings-actions-list").
		Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8), s.Radius(10), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
		Children(func() {
			ui.Dynamic(func() {
				filtered, _ := p.filterActionItems(items, p.actionsSearchSig.Get())
				if len(filtered) == 0 {
					ui.Column().Style(s.Width(s.Fill), s.Padding(22, 10), s.Align(s.Center)).Children(func() {
						ui.Text("暂无待办事项。生成会议纪要或点击「添加待办」后会自动在此追踪。").
							Style(s.FontSize(12.5), s.TextColor(pal.Muted))
					})
					return
				}

				for idx, item := range filtered {
					item := item
					p.renderActionItemRow(pal, snap, idx, item, useAll)
				}
			})
		})
}

func (p *Page) renderNewActionForm(pal theme.Palette, selected api.MeetingRecord, keyPrefix string) {
	submitNewAction := func() {
		txt := strings.TrimSpace(p.newActionTextSig.Peek())
		if txt == "" {
			return
		}
		next := p.mergedRecordForSave(selected)
		prio := p.newActionPriority
		if prio == "" {
			prio = "medium"
		}
		track := p.newActionTrackInboxSig.Peek()
		ownership := "mine"
		if !track {
			ownership = "others"
		}
		next.ActionItems = append(append([]api.MeetingActionItem(nil), next.ActionItems...), api.MeetingActionItem{
			ID:           fmt.Sprintf("act-%d", time.Now().UnixNano()),
			MeetingID:    selected.ID,
			MeetingTitle: selected.Title,
			Text:         txt,
			Owner:        strings.TrimSpace(p.newActionOwnerSig.Peek()),
			DueDate:      strings.TrimSpace(p.newActionDueSig.Peek()),
			Priority:     prio,
			Status:       "open",
			Ownership:    ownership,
			TrackInInbox: &track,
		})
		p.newActionTextSig.Set("")
		p.newActionOwnerSig.Set("")
		p.newActionDueSig.Set("")
		p.newActionPriority = "medium"
		p.newActionTrackInboxSig.Set(true)
		p.addingAction = false
		p.bump()
		p.saveCurrentMeetingAsync(next)
	}

	ui.Column().Key(keyPrefix+"-new-form").
		Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Radius(8), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.TextInput(p.newActionTextSig).
					Placeholder("输入待办事项内容…").
					OnSubmit(submitNewAction).
					Key(keyPrefix+"-new-text").
					Style(s.FontSize(12.5), s.Height(30), s.Grow(2), s.MinWidth(200))
				ui.TextInput(p.newActionOwnerSig).
					Placeholder("负责人").Key(keyPrefix+"-new-owner").
					Style(s.FontSize(12), s.Height(30), s.Width(100))
				ui.TextInput(p.newActionDueSig).
					Placeholder("截止 YYYY-MM-DD").Key(keyPrefix+"-new-due").
					Style(s.Font("monospace"), s.FontSize(12), s.Height(30), s.Width(130))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text("优先级：").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
				for _, pr := range []string{"high", "medium", "low"} {
					pr := pr
					chip := segmentedChip(pal, keyPrefix+"-new-prio-"+pr, formatPriorityLabel(pr), p.newActionPriority == pr)
					chip.OnClick(func() {
						p.newActionPriority = pr
						p.bump()
					})
				}
				ui.Checkbox(p.newActionTrackInboxSig, "同步到个人待办").Key(keyPrefix + "-new-track")
				ui.Spacer()
				cancelBtn := smallGhostButton(pal, keyPrefix+"-new-cancel", "", "取消")
				cancelBtn.OnClick(func() {
					p.addingAction = false
					p.bump()
				})
				saveBtn := primaryAccentButtonReactive(pal, keyPrefix+"-new-submit", "check", "确认添加", func() bool {
					return strings.TrimSpace(p.newActionTextSig.Get()) == ""
				}).Style(s.Height(28))
				saveBtn.OnClick(submitNewAction)
			})
		})
}

func (p *Page) renderActionItemRow(pal theme.Palette, snap pageSnapshot, idx int, item api.MeetingActionItem, showMeetingTitle bool) {
	isDone := strings.EqualFold(strings.TrimSpace(item.Status), "done")
	isTracked := isActionTrackedInInbox(item)
	editing := p.editingActionID != "" && p.editingActionID == item.ID
	rowKey := item.ID
	if rowKey == "" {
		rowKey = fmt.Sprintf("item-%d", idx)
	}

	if editing {
		saveEdit := func() {
			txt := strings.TrimSpace(p.editActionTextSig.Peek())
			if txt == "" {
				return
			}
			owner := strings.TrimSpace(p.editActionOwnerSig.Peek())
			due := strings.TrimSpace(p.editActionDueSig.Peek())
			prio := p.editActionPriority
			p.editingActionID = ""
			p.bump()
			p.patchActionItemAsync(api.MeetingActionItemPatchRequest{
				MeetingID: item.MeetingID,
				ItemID:    item.ID,
				Text:      &txt,
				Owner:     &owner,
				DueDate:   &due,
				Priority:  &prio,
			})
		}
		ui.Column().Key("action-edit-card-"+rowKey).
			Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Radius(8), s.Background(pal.OrangeSoft), s.BorderWidth(1), s.BorderColor(pal.Orange)).
			Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
					ui.TextInput(p.editActionTextSig).
						Placeholder("行动项描述…").
						OnSubmit(saveEdit).
						Key("action-edit-text-"+rowKey).
						Style(s.FontSize(12.5), s.Height(30), s.Grow(2), s.MinWidth(200))
					ui.TextInput(p.editActionOwnerSig).
						Placeholder("负责人").Key("action-edit-owner-"+rowKey).
						Style(s.FontSize(12), s.Height(30), s.Width(100))
					ui.TextInput(p.editActionDueSig).
						Placeholder("YYYY-MM-DD").Key("action-edit-due-"+rowKey).
						Style(s.Font("monospace"), s.FontSize(12), s.Height(30), s.Width(120))
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("优先级：").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
					for _, pr := range []string{"high", "medium", "low"} {
						pr := pr
						chip := segmentedChip(pal, "action-edit-prio-"+rowKey+"-"+pr, formatPriorityLabel(pr), p.editActionPriority == pr)
						chip.OnClick(func() {
							p.editActionPriority = pr
							p.bump()
						})
					}
					ui.Spacer()
					cancelBtn := smallGhostButton(pal, "action-edit-cancel-"+rowKey, "", "取消")
					cancelBtn.OnClick(func() {
						p.editingActionID = ""
						p.bump()
					})
					saveBtn := primaryAccentButtonReactive(pal, "action-edit-save-"+rowKey, "check", "保存待办", func() bool {
						return strings.TrimSpace(p.editActionTextSig.Get()) == ""
					}).Style(s.Height(28))
					saveBtn.OnClick(saveEdit)
				})
			})
		return
	}

	bg := pal.CardActive
	if isDone {
		bg = pal.WellBg
	}

	ui.Row().Key("action-row-"+rowKey).
		Style(s.Width(s.Fill), s.Padding(9, 12), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(bg), s.BorderWidth(1), s.BorderColor(pal.Border)).
		Children(func() {
			// Tactile Braun Checkbox Toggle
			checkBg := pal.CardBg
			checkBorder := pal.BorderStrong
			if isDone {
				checkBg = pal.Emerald
				checkBorder = pal.Emerald
			}
			chk := ui.Box().Key("action-toggle-"+rowKey).
				Style(s.Width(20), s.Height(20), s.Radius(5), s.Background(checkBg), s.BorderWidth(1.5), s.BorderColor(checkBorder), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).Label("切换待办 " + item.Text)
			chk.Children(func() {
				if isDone {
					if svg := theme.Icon("check"); svg != nil {
						ui.Icon(svg).Style(s.FontSize(12), s.TextColor(s.Hex("#FFFFFF")))
					}
				}
			})
			chk.OnClick(func() {
				p.toggleActionItemAsync(item, !isDone)
			})

			// Text & Metadata
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				txtCol := pal.Ink
				if isDone {
					txtCol = pal.Muted
				}
				ui.Text(item.Text).Style(s.FontSize(13), s.LineHeight(1.4), s.TextColor(txtCol), s.Strikethrough(isDone))
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					// Sync-to-Todo Inbox Toggle Pill (1:1 MeetingsPage.tsx:1908-1919)
					trackBg := pal.WellBg
					trackFg := pal.Muted
					if isTracked {
						trackBg = pal.EmeraldSoft
						trackFg = pal.Emerald
					}
					trackPill := ui.Row().Key("action-track-"+rowKey).
						Style(s.Height(20), s.Padding(0, 7), s.Align(s.Center), s.Radius(10), s.Background(trackBg), s.Cursor(s.CursorPointer), s.NoShrink(true)).Label("同步待办 " + item.Text).
						Tooltip("点击切换是否同步至个人待办收件箱")
					trackPill.Children(func() {
						ui.Text(actionTrackLabel(item)).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(trackFg), s.NoWrap(true))
					})
					trackPill.OnClick(func() {
						p.toggleActionTrackInInboxAsync(item)
					})

					if item.Priority == "high" {
						badgePill(pal, "高优先", pal.RedSoft, pal.Red)
					} else if item.Priority == "low" {
						badgePill(pal, "低优先", pal.WellBg, pal.Subtle)
					}
					if strings.TrimSpace(item.Owner) != "" {
						badgePill(pal, "负责人: "+item.Owner, pal.BlueSoft, pal.Blue)
					}
					if strings.TrimSpace(item.DueDate) != "" {
						badgePill(pal, "截止 "+item.DueDate, pal.AmberSoft, pal.Amber)
					}
					if showMeetingTitle && strings.TrimSpace(item.MeetingTitle) != "" {
						srcLink := ui.Row().Key("action-src-mtg-" + rowKey).
							Style(s.Cursor(s.CursorPointer)).
							Label("打开会议 " + item.MeetingTitle)
						srcLink.Children(func() {
							ui.Text("来自《"+item.MeetingTitle+"》").Style(s.FontSize(11), s.TextColor(pal.Blue), s.SingleLine(true), s.Ellipsis("…"))
						})
						srcLink.OnClick(func() {
							if item.MeetingID != "" {
								if rec := p.findMeeting(snap.Meetings, item.MeetingID); rec != nil {
									p.selectMeeting(*rec)
									p.SetTab(TabMinutes)
								}
							}
						})
					}
				})
			})

			// Dispatch to AI Chat, Inline Edit & Delete buttons
			sendBtn := smallGhostButton(pal, "action-send-chat-"+rowKey, "send", "派发对话").
				Style(s.Height(26), s.Padding(0, 8)).
				Tooltip("发送到 AI 对话协助跟进")
			sendBtn.OnClick(func() {
				p.openDispatchToChatModal("行动项："+item.Text, buildActionDispatchPayload(item.MeetingTitle, item))
			})

			editBtn := smallGhostButton(pal, "action-edit-btn-"+rowKey, "edit", "编辑").Style(s.Height(26), s.Padding(0, 8))
			editBtn.OnClick(func() {
				p.editingActionID = item.ID
				p.editActionTextSig.Set(item.Text)
				p.editActionOwnerSig.Set(item.Owner)
				p.editActionDueSig.Set(item.DueDate)
				p.editActionPriority = item.Priority
				if p.editActionPriority == "" {
					p.editActionPriority = "medium"
				}
				p.bump()
			})

			delBtn := smallGhostButton(pal, "action-del-btn-"+rowKey, "trash", "删除").Style(s.Height(26), s.Padding(0, 8))
			delBtn.OnClick(func() {
				p.deleteActionItemAsync(item.MeetingID, item.ID)
			})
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
	var nextMeetings []api.MeetingRecord
	for i := range p.meetings {
		if updated.MeetingID != "" && p.meetings[i].ID != updated.MeetingID {
			continue
		}
		for j := range p.meetings[i].ActionItems {
			if p.meetings[i].ActionItems[j].ID == updated.ID {
				if nextMeetings == nil {
					nextMeetings = make([]api.MeetingRecord, len(p.meetings))
					copy(nextMeetings, p.meetings)
				}
				nextItems := append([]api.MeetingActionItem(nil), nextMeetings[i].ActionItems...)
				nextItems[j] = updated
				nextMeetings[i].ActionItems = nextItems
				break
			}
		}
	}
	if nextMeetings != nil {
		p.meetings = nextMeetings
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

	var nextMeetings []api.MeetingRecord
	for i := range p.meetings {
		if meetingID != "" && p.meetings[i].ID != meetingID {
			continue
		}
		found := false
		for _, it := range p.meetings[i].ActionItems {
			if it.ID == itemID {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		if nextMeetings == nil {
			nextMeetings = make([]api.MeetingRecord, len(p.meetings))
			copy(nextMeetings, p.meetings)
		}
		next := make([]api.MeetingActionItem, 0, len(nextMeetings[i].ActionItems))
		for _, it := range nextMeetings[i].ActionItems {
			if it.ID != itemID {
				next = append(next, it)
			}
		}
		nextMeetings[i].ActionItems = next
	}
	if nextMeetings != nil {
		p.meetings = nextMeetings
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
