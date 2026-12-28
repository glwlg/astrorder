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

func (p *Page) renderSidebar(c *ui.Context, pal theme.Palette, snap pageSnapshot, width float32) {
	recordingActive := isRecordingState(snap.Recording.State)

	ui.Column(c.Key("meetings-sidebar")).
		Width(width).
		FillHeight().
		Background(pal.SidebarBg).
		BorderWidth(0, 1, 0, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Primary Braun Orange Record CTA / Active Recording Status Bar
			ui.Column(c.Key("meetings-sidebar-cta")).
				FillWidth().
				Padding(12, 12, 10, 12).
				Gap(8).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					if recordingActive {
						isPaused := strings.EqualFold(snap.Recording.State, "paused")
						dotCol := pal.Red
						stLabel := "正在录音"
						if isPaused {
							dotCol = pal.Amber
							stLabel = "录音已暂停"
						}
						ui.Column(c.Key("meetings-sidebar-live-card")).
							FillWidth().
							Padding(10, 10).
							Gap(6).
							Radius(9).
							Background(pal.LCDBg).
							Border(1, dotCol).
							Children(func() {
								ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
									theme.StatusDot(c, dotCol, 8)
									ui.Text(c, stLabel).FontSize(12).Bold().TextColor(pal.LCDInk).NoWrap()
									ui.Spacer(c)
									ui.Text(c, formatClock(snap.Recording.ElapsedSeconds)).
										Font("monospace").
										FontSize(13).
										Bold().
										TextColor(pal.Orange).
										NoWrap()
								})
								if snap.Recording.CompanionName != "" {
									ui.Text(c, "远程声源 · "+snap.Recording.CompanionName).
										FontSize(11).
										TextColor(pal.LCDMuted).
										SingleLine().
										Ellipsis("…")
								}
								ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
									if isPaused {
										resBtn := primaryAccentButton(c, pal, "sidebar-resume-rec", "mic", "继续", snap.RecordingBusy).Grow(1)
										if !snap.RecordingBusy && resBtn.Clicked() {
											p.resumeRecordingAsync()
										}
									} else {
										pauseBtn := smallGhostButton(c, pal, "sidebar-pause-rec", "clock", "暂停").Grow(1)
										if !snap.RecordingBusy && pauseBtn.Clicked() {
											p.pauseRecordingAsync()
										}
									}
									stopBtn := dangerButton(c, pal, "sidebar-stop-rec", "stop", "停止录音", snap.RecordingBusy).Grow(1)
									if !snap.RecordingBusy && stopBtn.Clicked() {
										p.stopRecordingAsync()
									}
								})
							})
					} else {
						recBtn := ui.Row(c.Key("meetings-sidebar-start-rec")).
							FillWidth().
							Height(38).
							Padding(0, 12).
							Gap(7).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Radius(9).
							Background(pal.Orange).
							Label("开始录音").
							Disabled(snap.RecordingBusy).
							Cursor(ui.CursorPointer)
						recBtn.Children(func() {
							if svg := theme.Icon("mic"); svg != nil {
								ui.Icon(c, svg).FontSize(15).TextColor(ui.Hex("#FFFFFF"))
							}
							ui.Text(c, "开始录音").FontSize(13.5).Bold().TextColor(ui.Hex("#FFFFFF")).NoWrap()
						})
						if !snap.RecordingBusy && recBtn.Clicked() {
							p.startRecordingAsync()
						}
					}

					// Secondary row: New blank meeting + Refresh list
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						newBtn := smallGhostButton(c, pal, "meetings-new-blank-btn", "plus", "新建会议").Grow(1)
						if newBtn.Clicked() {
							p.startBlankNewMeeting()
						}
						refBtn := smallGhostButton(c, pal, "meetings-refresh-btn", "refresh", "刷新")
						if refBtn.Clicked() {
							p.refreshMeetingsAsync()
							p.refreshRecordingStatusAsync()
							p.refreshCompanionsAsync()
						}
					})
				})

			// Search + Status Filter Pills
			ui.Column(c.Key("meetings-sidebar-filters")).
				FillWidth().
				Padding(10, 12, 8, 12).
				Gap(8).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					// Search well
					ui.Row(c.Key("meetings-search-well")).
						FillWidth().
						Height(32).
						Padding(0, 8).
						Gap(6).
						AlignItems(ui.Center).
						Radius(7).
						Background(pal.CardBg).
						Border(1, pal.Border).
						Children(func() {
							if svg := theme.Icon("search"); svg != nil {
								ui.Icon(c, svg).FontSize(13).TextColor(pal.Subtle).Shrink(0)
							}
							ui.TextInput(c.Key("meetings-search-input"), &p.searchQuery).
								Placeholder("搜索会议、摘要或转写…").
								FontSize(12).
								TextColor(pal.Ink).
								PlaceholderColor(pal.Subtle).
								Background(ui.Transparent).
								Border(0, ui.Transparent).
								Grow(1).
								MinWidth(0)
							if p.searchQuery != "" {
								clr := ui.Box(c.Key("meetings-search-clear")).
									Size(18, 18).
									Radius(9).
									Center().
									Cursor(ui.CursorPointer).
									Label("清除搜索")
								clr.Children(func() {
									if svg := theme.Icon("x"); svg != nil {
										ui.Icon(c, svg).FontSize(11).TextColor(pal.Muted)
									}
								})
								if clr.Clicked() {
									p.searchQuery = ""
								}
							}
						})

					// Status Filter Pills: 全部 / 录音中 / 待整理 / 已完成
					filters := []struct {
						id    string
						label string
					}{
						{FilterAll, "全部"},
						{FilterRecording, "录音中"},
						{FilterPending, "待整理"},
						{FilterCompleted, "已完成"},
					}
					ui.Row(c.Key("meetings-status-filters")).FillWidth().Gap(4).Wrap().Children(func() {
						for _, f := range filters {
							f := f
							btn := segmentedChip(c, pal, "meetings-filter-"+f.id, f.label, p.statusFilter == f.id)
							if btn.Clicked() {
								p.statusFilter = f.id
							}
						}
					})
				})

			// Meetings List Header
			filtered := p.filteredMeetings(snap.Meetings, snap.Recording)
			ui.Row(c.Key("meetings-list-count-row")).
				FillWidth().
				Padding(9, 12, 5, 12).
				Gap(6).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					if bmp := theme.UIIconBitmap("history"); bmp != nil {
						ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Shrink(0)
					}
					ui.Text(c, fmt.Sprintf("历史会议 (%d)", len(filtered))).
						FontSize(11.5).
						Bold().
						TextColor(pal.Muted).
						NoWrap()
					ui.Spacer(c)
					if snap.LoadingMeetings {
						theme.LiveSpinner(c, pal, 12)
					}
				})

			// Scrollable Meetings List
			ui.Scroll(c.Key("meetings-list-scroll")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c.Key("meetings-list-items")).
						FillWidth().
						Padding(4, 8, 12, 8).
						Gap(6).
						Children(func() {
							if len(filtered) == 0 {
								ui.Column(c.Key("meetings-list-empty")).
									FillWidth().
									Padding(20, 10).
									Gap(6).
									AlignItems(ui.Center).
									Children(func() {
										emptyMsg := "暂无会议记录"
										if strings.TrimSpace(p.searchQuery) != "" || p.statusFilter != FilterAll {
											emptyMsg = "无匹配筛选条件的会议"
										}
										ui.Text(c, emptyMsg).FontSize(12).TextColor(pal.Subtle)
									})
								return
							}

							for _, rec := range filtered {
								rec := rec
								p.renderMeetingListRow(c, pal, rec, snap.Recording)
							}
						})
				})
		})
}

func (p *Page) filteredMeetings(list []api.MeetingRecord, recStatus api.NativeRecordingStatus) []api.MeetingRecord {
	q := strings.ToLower(strings.TrimSpace(p.searchQuery))
	out := make([]api.MeetingRecord, 0, len(list))
	for _, rec := range list {
		st := meetingStatus(rec, recStatus)
		if p.statusFilter != FilterAll && p.statusFilter != "" && st != p.statusFilter {
			continue
		}
		if q != "" {
			hay := strings.ToLower(rec.Title + " " + rec.Summary + " " + rec.Transcript + " " + strings.Join(rec.Participants, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, rec)
	}
	return out
}

func (p *Page) renderMeetingListRow(c *ui.Context, pal theme.Palette, rec api.MeetingRecord, recStatus api.NativeRecordingStatus) {
	selected := p.selectedMeetingID == rec.ID
	confirming := p.confirmDeleteID == rec.ID
	st := meetingStatus(rec, recStatus)
	speakers := uniqueSpeakerCount(rec)
	openActs := openActionCount(rec)
	durText := formatShortDuration(rec.DurationSeconds)

	bg := pal.CardBg
	border := pal.Border
	if selected {
		bg = pal.SelectedBg
		border = pal.Orange
	}

	dotCol := pal.Amber
	switch st {
	case FilterRecording:
		dotCol = pal.Red
	case FilterCompleted:
		dotCol = pal.Emerald
	}

	card := ui.Column(c.Key("meeting-card-"+rec.ID)).
		FillWidth().
		Padding(9, 10).
		Gap(5).
		Radius(8).
		Background(bg).
		Border(1, border)
	if !selected && card.Hovered() {
		card.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}

	card.Children(func() {
		// Top line: status dot + clickable title + delete icon
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			theme.StatusDot(c, dotCol, 7)

			title := strings.TrimSpace(rec.Title)
			if title == "" {
				title = "未命名会议"
			}
			titleHit := ui.Row(c.Key("meeting-select-"+rec.ID)).
				Grow(1).
				MinWidth(0).
				AlignItems(ui.Center).
				Label(title).
				Cursor(ui.CursorPointer)
			titleHit.Children(func() {
				ui.Text(c, title).
					FontSize(12.5).
					Bold().
					TextColor(pal.Ink).
					SingleLine().
					Ellipsis("…")
			})
			if titleHit.Clicked() {
				p.selectMeeting(rec)
			}

			delBtn := ui.Box(c.Key("meeting-del-trigger-"+rec.ID)).
				Size(22, 22).
				Radius(5).
				Center().
				Cursor(ui.CursorPointer).
				Label("删除会议 " + title).
				Tooltip("删除会议")
			if delBtn.Hovered() {
				delBtn.Background(pal.RedSoft)
			}
			delBtn.Children(func() {
				if svg := theme.Icon("trash"); svg != nil {
					ui.Icon(c, svg).FontSize(12).TextColor(pal.Muted)
				}
			})
			if delBtn.Clicked() {
				if confirming {
					p.confirmDeleteID = ""
				} else {
					p.confirmDeleteID = rec.ID
				}
			}
		})

		// Metadata line: date · duration · speakers · action items badge
		metaHit := ui.Row(c.Key("meeting-meta-"+rec.ID)).
			FillWidth().
			Gap(6).
			AlignItems(ui.Center).
			Wrap().
			Cursor(ui.CursorPointer)
		metaHit.Children(func() {
			var parts []string
			if d := shortDateLabel(rec.MeetingDate); d != "" {
				parts = append(parts, d)
			}
			if durText != "" {
				parts = append(parts, durText)
			}
			if speakers > 0 {
				parts = append(parts, fmt.Sprintf("%d位发言人", speakers))
			}
			if len(parts) > 0 {
				ui.Text(c, strings.Join(parts, " · ")).FontSize(11).TextColor(pal.Muted).NoWrap()
			}
			ui.Spacer(c)
			if openActs > 0 {
				badgePill(c, pal, fmt.Sprintf("%d 待办", openActs), pal.OrangeSoft, pal.Orange)
			}
		})
		if metaHit.Clicked() {
			p.selectMeeting(rec)
		}

		// Inline 2-step delete confirmation
		if confirming {
			ui.Row(c.Key("meeting-del-confirm-row-"+rec.ID)).
				FillWidth().
				Padding(5, 6).
				Gap(6).
				AlignItems(ui.Center).
				Radius(6).
				Background(pal.RedSoft).
				Children(func() {
					ui.Text(c, "确认删除该会议？").FontSize(11).Bold().TextColor(pal.Red).Grow(1).MinWidth(0)
					okBtn := dangerButton(c, pal, "meeting-del-ok-"+rec.ID, "trash", "确认删除", false).Height(24).Padding(0, 8)
					if okBtn.Clicked() {
						p.confirmDeleteID = ""
						p.deleteMeetingAsync(rec.ID)
					}
					cancelBtn := smallGhostButton(c, pal, "meeting-del-cancel-"+rec.ID, "", "取消").Height(24).Padding(0, 8)
					if cancelBtn.Clicked() {
						p.confirmDeleteID = ""
					}
				})
		}
	})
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
