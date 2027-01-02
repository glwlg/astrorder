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

func (p *Page) renderSidebar(pal theme.Palette, snap pageSnapshot, width float32) {
	ui.Column().Key("meetings-sidebar").
		Style(s.Width(width), s.Height(s.Fill), s.Background(pal.SidebarBg), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 1, 0, 0)).
		Children(func() {
			// Calm Editorial Rail Header: 历史会议 (N) + quiet sort & refresh
			ui.Row().Key("meetings-sidebar-header").
				Style(s.Width(s.Fill), s.Padding(12, 12, 8, 12), s.Gap(5), s.Align(s.Center), s.NoShrink(true)).
				Children(func() {
					ui.Text(func() string {
						q := p.searchQuerySig.Get()
						return fmt.Sprintf("历史会议 (%d)", len(p.filteredMeetings(snap.Meetings, snap.Recording, q)))
					}).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoWrap(true))
					if snap.LoadingMeetings {
						theme.LiveSpinner(pal, 11)
					}
					ui.Spacer()

					sortLabel := "按日期"
					nextSort := SortByDuration
					switch p.sortBy {
					case SortByDuration:
						sortLabel = "按时长"
						nextSort = SortByTitle
					case SortByTitle:
						sortLabel = "按标题"
						nextSort = SortByDate
					}
					sortBtn := ui.Row().Key("meetings-sort-cycle").
						Style(
							s.Height(22), s.Padding(0, 6), s.Align(s.Center), s.Radius(5),
							s.Hover(s.Background(pal.CardHover)),
							s.Cursor(s.CursorPointer), s.NoShrink(true),
						).Label(sortLabel).
						Tooltip("点击切换排序方式：按日期 / 按时长 / 按标题")
					sortBtn.Children(func() {
						col := pal.Subtle
						if p.sortBy != SortByDate {
							col = pal.Orange
						}
						ui.Text(sortLabel).Style(s.FontSize(11), s.TextColor(col), s.NoWrap(true))
					})
					sortBtn.OnClick(func() {
						p.sortBy = nextSort
						p.bump()
					})

					refBtn := ui.Box().Key("meetings-refresh-btn").
						Style(
							s.Width(22), s.Height(22), s.Radius(5),
							s.Align(s.Center), s.Justify(s.Center),
							s.Hover(s.Background(pal.CardHover)),
							s.Cursor(s.CursorPointer), s.NoShrink(true),
						).Label("刷新").
						Tooltip("刷新历史会议列表")
					refBtn.Children(func() {
						if svg := theme.Icon("refresh"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(11.5), s.TextColor(pal.Subtle))
						}
					})
					refBtn.OnClick(func() {
						p.refreshMeetingsAsync()
						p.refreshRecordingStatusAsync()
						p.refreshCompanionsAsync()
					})
				})

			// Clean Search Well + Ultra-Quiet Underline Status Filter
			ui.Column().Key("meetings-sidebar-filters").
				Style(s.Width(s.Fill), s.Padding(0, 10, 8, 10), s.Gap(7), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					ui.Row().Key("meetings-search-well").
						Style(s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.Radius(7), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
						Children(func() {
							if svg := theme.Icon("search"); svg != nil {
								ui.Icon(svg).Style(s.FontSize(12.5), s.TextColor(pal.Subtle), s.NoShrink(true))
							}
							ui.TextInput(p.searchQuerySig).
								Placeholder("搜索历史会议…").Key("meetings-search-input").
								Style(s.FontSize(11.5), s.TextColor(pal.Ink), s.PlaceholderColor(pal.Subtle), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent), s.Grow(1), s.MinWidth(0))
							ui.Show(func() bool { return p.searchQuerySig.Get() != "" }, func() {
								clr := ui.Box().Key("meetings-search-clear").
									Style(s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
									Label("清除搜索")
								clr.Children(func() {
									if svg := theme.Icon("x"); svg != nil {
										ui.Icon(svg).Style(s.FontSize(10.5), s.TextColor(pal.Muted))
									}
								})
								clr.OnClick(func() {
									p.searchQuerySig.Set("")
								})
							})
						})

					// Quiet text-only status filters (zero boxed clutter)
					filters := []struct {
						id    string
						label string
					}{
						{FilterAll, "全部"},
						{FilterRecording, "录音中"},
						{FilterPending, "待整理"},
						{FilterCompleted, "已完成"},
					}
					ui.Row().Key("meetings-status-filters").Style(s.Width(s.Fill), s.Padding(0, 2), s.Gap(10), s.Align(s.Center)).Children(func() {
						for _, f := range filters {
							f := f
							act := p.statusFilter == f.id
							fBtn := ui.Column().Key("meetings-filter-"+f.id).
								Style(s.Gap(2), s.Cursor(s.CursorPointer), s.NoShrink(true)).Label(f.label)
							fBtn.Children(func() {
								fg := pal.Subtle
								weight := s.Regular
								lineCol := s.Transparent
								txtAttrs := []s.Attr{s.FontSize(11), s.NoWrap(true)}
								if act {
									fg = pal.Ink
									weight = s.Bold
									lineCol = pal.Orange
								} else {
									txtAttrs = append(txtAttrs, s.Hover(s.TextColor(pal.Muted)))
								}
								txtAttrs = append(txtAttrs, s.FontWeight(weight), s.TextColor(fg))
								ui.Text(f.label).Style(txtAttrs...)
								ui.Box().Style(s.Width(s.Fill), s.Height(1.5), s.Radius(1), s.Background(lineCol))
							})
							fBtn.OnClick(func() {
								p.statusFilter = f.id
								p.bump()
							})
						}
					})
				})

			// Scrollable Borderless Editorial Meetings List
			ui.ScrollView().Key("meetings-list-scroll").
				Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
				Children(func() {
					ui.Column().Key("meetings-list-items").
						Style(s.Width(s.Fill), s.Padding(6, 8, 16, 8), s.Gap(2)).
						Children(func() {
							ui.Dynamic(func() {
								q := p.searchQuerySig.Get()
								filtered := p.filteredMeetings(snap.Meetings, snap.Recording, q)
								if len(filtered) == 0 {
									ui.Column().Key("meetings-list-empty").
										Style(s.Width(s.Fill), s.Padding(28, 10), s.Gap(6), s.Align(s.Center)).
										Children(func() {
											emptyMsg := "暂无历史会议"
											if strings.TrimSpace(q) != "" || p.statusFilter != FilterAll {
												emptyMsg = "无匹配条件的会议"
											}
											ui.Text(emptyMsg).Style(s.FontSize(12), s.TextColor(pal.Subtle))
										})
									return
								}

								for _, rec := range filtered {
									rec := rec
									p.renderMeetingListRow(pal, snap, rec)
								}
							})
						})
				})
		})
}

func (p *Page) filteredMeetings(list []api.MeetingRecord, recStatus api.NativeRecordingStatus, query string) []api.MeetingRecord {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]api.MeetingRecord, 0, len(list))
	for _, rec := range list {
		st := meetingStatus(rec, recStatus)
		if p.statusFilter != FilterAll && p.statusFilter != "" && st != p.statusFilter {
			continue
		}
		if q != "" {
			var b strings.Builder
			b.WriteString(rec.Title)
			b.WriteByte(' ')
			b.WriteString(rec.Summary)
			b.WriteByte(' ')
			b.WriteString(rec.Transcript)
			b.WriteByte(' ')
			b.WriteString(rec.Workspace)
			b.WriteByte(' ')
			b.WriteString(rec.ProjectKey)
			b.WriteByte(' ')
			b.WriteString(strings.Join(rec.Participants, " "))
			for _, seg := range rec.Segments {
				b.WriteByte(' ')
				b.WriteString(seg.Speaker)
				b.WriteByte(' ')
				b.WriteString(seg.Text)
			}
			if !strings.Contains(strings.ToLower(b.String()), q) {
				continue
			}
		}
		out = append(out, rec)
	}
	sortMeetingRecords(out, p.sortBy)
	return out
}

func (p *Page) renderMeetingListRow(pal theme.Palette, snap pageSnapshot, rec api.MeetingRecord) {
	selected := p.selectedMeetingID == rec.ID
	confirming := p.confirmDeleteID == rec.ID
	renaming := p.renamingMeetingID == rec.ID
	st := meetingStatus(rec, snap.Recording)
	openActs := openActionCount(rec)
	durText := formatShortDuration(rec.DurationSeconds)
	hasAudio := len(audioAttachmentsOf(rec)) > 0

	bg := s.Transparent
	border := s.Transparent
	if selected {
		bg = pal.CardBg
		border = pal.Border
	}

	dotCol := pal.Subtle
	switch st {
	case FilterRecording:
		dotCol = pal.Red
	case FilterCompleted:
		dotCol = pal.Emerald
	case FilterPending:
		dotCol = pal.Amber
	}

	rowHover := ui.NewSignal(false).OwnedWrite()

	cardAttrs := []s.Attr{
		s.Width(s.Fill), s.Padding(8, 9, 8, 6), s.Gap(7),
		s.Align(s.Stretch), s.Radius(8), s.Background(bg),
		s.BorderWidth(1), s.BorderColor(border),
	}
	if !selected {
		cardAttrs = append(cardAttrs, s.Hover(s.Background(pal.CardHover)))
	}
	card := ui.Row().Key("meeting-card-" + rec.ID).
		Style(cardAttrs...).
		OnHover(func(in bool) { rowHover.Set(in) })

	card.Children(func() {
		// Left 3px Braun Orange selection indicator bar (1:1 MeetingsPage.tsx active rail item)
		stripeCol := s.Transparent
		if selected {
			stripeCol = pal.Orange
		}
		ui.Box().Style(s.Width(3), s.Radius(2), s.Background(stripeCol), s.NoShrink(true))

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			if renaming {
				commitRename := func() {
					nextTitle := strings.TrimSpace(p.renameMeetingDraftSig.Peek())
					if nextTitle == "" {
						return
					}
					p.renamingMeetingID = ""
					p.bump()
					p.renameMeetingAsync(rec, nextTitle)
				}
				ui.Column().Key("meeting-rename-row-"+rec.ID).Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
					ui.TextInput(p.renameMeetingDraftSig).
						Placeholder("输入新会议标题…").
						OnSubmit(commitRename).
						Key("meeting-rename-input-"+rec.ID).
						Style(s.FontSize(12), s.Height(26), s.Width(s.Fill))
					ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Justify(s.End)).Children(func() {
						saveRen := primaryAccentButtonReactive(pal, "meeting-rename-ok-"+rec.ID, "check", "保存标题", func() bool {
							return strings.TrimSpace(p.renameMeetingDraftSig.Get()) == ""
						}).Style(s.Height(22), s.Padding(0, 8))
						saveRen.OnClick(commitRename)
						cancelRen := smallGhostButton(pal, "meeting-rename-cancel-"+rec.ID, "", "取消").Style(s.Height(22), s.Padding(0, 7))
						cancelRen.OnClick(func() {
							p.renamingMeetingID = ""
							p.bump()
						})
					})
				})
				return
			}

			title := strings.TrimSpace(rec.Title)
			if title == "" {
				title = "未命名会议"
			}

			// Line 1: Clean title + hover-only edit/delete icons
			ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
				titleHit := ui.Row().Key("meeting-select-"+rec.ID).
					Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(title)
				titleHit.Children(func() {
					weight := s.Regular
					if selected {
						weight = s.Bold
					}
					ui.Text(title).
						Style(s.FontSize(12.5), s.FontWeight(weight), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
				})
				titleHit.OnClick(func() {
					p.flushDirtyEdits(snap)
					p.selectMeeting(rec)
					p.bump()
				})

				ui.Show(func() bool { return confirming || rowHover.Get() }, func() {
					renBtn := ui.Box().Key("meeting-ren-trigger-"+rec.ID).
						Style(
							s.Width(20), s.Height(20), s.Radius(4),
							s.Align(s.Center), s.Justify(s.Center),
							s.Hover(s.Background(pal.WellBg)),
							s.Cursor(s.CursorPointer), s.NoShrink(true),
						).Label("重命名会议 " + title).
						Tooltip("重命名会议")
					renBtn.Children(func() {
						if svg := theme.Icon("edit"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(11), s.TextColor(pal.Muted))
						}
					})
					renBtn.OnClick(func() {
						p.renamingMeetingID = rec.ID
						p.renameMeetingDraftSig.Set(title)
						p.confirmDeleteID = ""
						p.bump()
					})

					delBtn := ui.Box().Key("meeting-del-trigger-"+rec.ID).
						Style(
							s.Width(20), s.Height(20), s.Radius(4),
							s.Align(s.Center), s.Justify(s.Center),
							s.Hover(s.Background(pal.RedSoft)),
							s.Cursor(s.CursorPointer), s.NoShrink(true),
						).Label("删除会议 " + title).
						Tooltip("删除会议")
					delBtn.Children(func() {
						if svg := theme.Icon("trash"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(11), s.TextColor(pal.Muted))
						}
					})
					delBtn.OnClick(func() {
						if confirming {
							p.confirmDeleteID = ""
						} else {
							p.confirmDeleteID = rec.ID
							p.renamingMeetingID = ""
						}
						p.bump()
					})
				})
			})

			// Line 2: Quiet single-line metadata (dot · date · duration · open actions)
			metaHit := ui.Row().Key("meeting-meta-"+rec.ID).
				Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center), s.Cursor(s.CursorPointer))
			metaHit.Children(func() {
				theme.StatusDot(dotCol, 5.5)
				var parts []string
				if d := shortDateLabel(rec.MeetingDate); d != "" {
					parts = append(parts, d)
				}
				if durText != "" {
					parts = append(parts, durText)
				}
				if openActs > 0 {
					parts = append(parts, fmt.Sprintf("%d 待办", openActs))
				}
				if len(parts) > 0 {
					ui.Text(strings.Join(parts, " · ")).
						Style(s.FontSize(11), s.TextColor(pal.Subtle), s.SingleLine(true), s.Ellipsis("…"))
				}
				if hasAudio {
					if svg := theme.Icon("mic"); svg != nil {
						ui.Icon(svg).Style(s.FontSize(10), s.TextColor(pal.Orange))
					}
				}
			})
			metaHit.OnClick(func() {
				p.flushDirtyEdits(snap)
				p.selectMeeting(rec)
				p.bump()
			})

			// Inline 2-step delete confirmation
			if confirming {
				ui.Row().Key("meeting-del-confirm-row-"+rec.ID).
					Style(s.Width(s.Fill), s.Padding(5, 6), s.Gap(6), s.Align(s.Center), s.Radius(6), s.Background(pal.RedSoft)).
					Children(func() {
						ui.Text("确认删除？").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.Red), s.Grow(1), s.MinWidth(0))
						okBtn := dangerButton(pal, "meeting-del-ok-"+rec.ID, "trash", "确认删除", false).Style(s.Height(22), s.Padding(0, 7))
						okBtn.OnClick(func() {
							p.confirmDeleteID = ""
							p.bump()
							p.deleteMeetingAsync(rec.ID)
						})
						cancelBtn := smallGhostButton(pal, "meeting-del-cancel-"+rec.ID, "", "取消").Style(s.Height(22), s.Padding(0, 7))
						cancelBtn.OnClick(func() {
							p.confirmDeleteID = ""
							p.bump()
						})
					})
			}
		})
	})
}

func (p *Page) renameMeetingAsync(rec api.MeetingRecord, newTitle string) {
	updated := cloneMeetingRecord(rec)
	updated.Title = newTitle
	if p.selectedMeetingID == rec.ID {
		p.editTitleSig.Set(newTitle)
	}
	if p.client == nil {
		p.mu.Lock()
		p.upsertMeetingLocked(updated)
		p.mu.Unlock()
		p.pushToast("已重命名会议为「"+newTitle+"」", state.ToastSuccess)
		p.invalidate()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveMeeting(ctx, updated)
		if err != nil {
			p.mu.Lock()
			p.lastError = "重命名会议失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("重命名失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		p.mu.Lock()
		p.upsertMeetingLocked(saved)
		p.pendingSyncSelected = true
		p.mu.Unlock()
		p.pushToast("已重命名会议为「"+saved.Title+"」", state.ToastSuccess)
		p.invalidate()
	}()
}

func (p *Page) deleteMeetingAsync(id string) {
	if strings.TrimSpace(id) == "" {
		return
	}
	if p.selectedMeetingID == id {
		p.startBlankNewMeeting()
	}
	if p.client == nil {
		p.mu.Lock()
		next := make([]api.MeetingRecord, 0, len(p.meetings))
		for _, m := range p.meetings {
			if m.ID != id {
				next = append(next, m)
			}
		}
		p.meetings = next
		p.mu.Unlock()
		p.invalidate()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.client.DeleteMeeting(ctx, id); err != nil {
			p.mu.Lock()
			p.lastError = "删除会议失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("删除会议失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		p.mu.Lock()
		next := make([]api.MeetingRecord, 0, len(p.meetings))
		for _, m := range p.meetings {
			if m.ID != id {
				next = append(next, m)
			}
		}
		p.meetings = next
		p.mu.Unlock()
		p.pushToast("已删除会议记录", state.ToastSuccess)
		p.refreshActionItemsAsync()
		p.invalidate()
	}()
}
