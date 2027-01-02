package mobile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// fetchMobileDraftShelfAsync loads the canonical project draft shelf from SQLite
// (shared across PC Desktop, Web, and Mobile iOS) and transparently migrates any
// pre-unification legacy project:<id> drafts when the canonical shelf is empty.
func (m *MobileApp) fetchMobileDraftShelfAsync(sess api.Session, proj api.Project, ag api.Agent, scope string) {
	cl := m.Client()
	if cl == nil || m.store == nil || strings.TrimSpace(scope) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	m.fetchMobileDraftShelf(ctx, cl, sess, proj, ag, scope, 0)
}

func (m *MobileApp) fetchMobileDraftShelf(ctx context.Context, cl *api.Client, sess api.Session, proj api.Project, ag api.Agent, scope string, expectedSeq uint64) {
	if cl == nil || m.store == nil || strings.TrimSpace(scope) == "" {
		return
	}
	shelf, err := cl.GetDraftShelf(ctx, scope)
	if err != nil {
		return
	}
	if expectedSeq != 0 && m.sessionLoadSeq.Load() != expectedSeq {
		return
	}
	if shelf.Revision == 0 && len(shelf.Entries) == 0 {
		for _, legacyScope := range state.LegacyProjectDraftScopes(sess, proj, scope) {
			leg, lErr := cl.GetDraftShelf(ctx, legacyScope)
			if lErr == nil && len(leg.Entries) > 0 {
				if migrated, mErr := cl.SaveDraftShelf(ctx, scope, 0, leg.Entries); mErr == nil {
					shelf = migrated
					_, _ = cl.SaveDraftShelf(ctx, legacyScope, leg.Revision, []api.DraftShelfEntry{})
				} else {
					shelf.Entries = leg.Entries
				}
				break
			}
		}
	}
	if expectedSeq != 0 && m.sessionLoadSeq.Load() != expectedSeq {
		return
	}
	m.store.Update(func(st *state.State) {
		if st.Drafts != nil {
			st.Drafts.Load(scope, shelf.Revision, shelf.Entries)
		}
	})
	m.Invalidate()
}

// syncMobileDraftShelfOpAsync persists mobile draft-shelf changes to PUT /api/v1/draft-shelf
// with automatic HTTP 409 conflict reconciliation so concurrent PC & Mobile edits never get lost.
func (m *MobileApp) syncMobileDraftShelfOpAsync(scope, op, removedID string) {
	cl := m.Client()
	if cl == nil || m.store == nil || strings.TrimSpace(scope) == "" {
		return
	}
	canonical := state.ScopeForProject(scope)
	var rev int64
	var entries []api.DraftShelfEntry
	m.store.Read(func(st *state.State) {
		if st.Drafts != nil {
			rev = st.Drafts.Revision(canonical)
			entries = st.Drafts.ToWireEntries(canonical)
		}
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := cl.SaveDraftShelf(ctx, canonical, rev, entries)
		if err != nil {
			var apiErr *api.APIError
			if errors.As(err, &apiErr) && apiErr.Status == 409 {
				remote, gErr := cl.GetDraftShelf(ctx, canonical)
				if gErr != nil {
					return
				}
				var retryEntries []api.DraftShelfEntry
				switch op {
				case "clear":
					retryEntries = []api.DraftShelfEntry{}
				case "delete":
					for _, e := range remote.Entries {
						if e.ID != removedID {
							retryEntries = append(retryEntries, e)
						}
					}
					retryEntries = state.MergeDraftShelfEntries(retryEntries, entries)
					if removedID != "" {
						filtered := make([]api.DraftShelfEntry, 0, len(retryEntries))
						for _, e := range retryEntries {
							if e.ID != removedID {
								filtered = append(filtered, e)
							}
						}
						retryEntries = filtered
					}
				default:
					retryEntries = state.MergeDraftShelfEntries(remote.Entries, entries)
				}
				if retryEntries == nil {
					retryEntries = []api.DraftShelfEntry{}
				}
				saved, err = cl.SaveDraftShelf(ctx, canonical, remote.Revision, retryEntries)
				if err != nil {
					m.store.Update(func(st *state.State) {
						if st.Drafts != nil {
							st.Drafts.Load(canonical, remote.Revision, remote.Entries)
						}
					})
					m.pushToast("草稿箱同步冲突，已刷新为最新内容", state.ToastWarning)
					m.Invalidate()
					return
				}
				m.store.Update(func(st *state.State) {
					if st.Drafts != nil {
						st.Drafts.Load(canonical, saved.Revision, saved.Entries)
					}
				})
				m.Invalidate()
				return
			}
			m.pushToast("草稿同步失败："+err.Error(), state.ToastWarning)
			m.Invalidate()
			return
		}
		m.store.Update(func(st *state.State) {
			if st.Drafts != nil {
				st.Drafts.SetRevision(canonical, saved.Revision)
			}
		})
	}()
}

// renderDraftShelfSheetBody renders the interactive iOS-style bottom sheet for the
// project-scoped Draft Shelf synced with PC Desktop & Web.
func (m *MobileApp) renderDraftShelfSheetBody(p theme.Palette, snap *mobileSnap) {
	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		if m.composerInputSig != nil {
			_ = m.composerInputSig.Get()
		}
		curP := p
		curSnap := snap
		if m.store != nil {
			_ = m.store.DraftsSig().Get()
			_ = m.store.ComposerSig().Get()
			_ = m.store.ActiveSessionSig().Get()
			_ = m.store.DarkSig().Get()
			curP = m.currentPalette()
			captured, _ := m.peekSnapshot()
			curSnap = &captured
		}
		if curSnap == nil {
			return
		}

		scope := curSnap.DraftScope
		if scope == "" {
			scope = state.ScopeForProject(curSnap.ProjectID)
		}
		title := "草稿箱"
		if strings.TrimSpace(curSnap.DraftLabel) != "" {
			title = "项目草稿箱 · " + strings.TrimSpace(curSnap.DraftLabel)
		}
		hasComposerContent := strings.TrimSpace(m.composerText()) != "" || len(curSnap.Composer.Attachments) > 0

		// Header row
		ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(8)).Children(func() {
			mobSkeuoIcon("inbox", "archive", 18, curP.Orange)
			ui.Text(title).Style(s.FontSize(15), s.FontWeight(700), s.TextColor(curP.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			if len(curSnap.Drafts) > 0 {
				mobBadge(fmt.Sprintf("%d 条", len(curSnap.Drafts)), curP.Orange, curP.OrangeSoft)
			}
			if len(curSnap.Drafts) > 0 {
				clearBtn := ui.Box().Key("mob-draft-clear-all").
					Style(
						s.Padding(4, 9),
						s.Radius(8),
						s.Background(curP.RedSoft),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(curP.Red.Alpha(0.22))),
						s.Pressed(s.Background(curP.Red.Alpha(0.22))),
					).
					Label("清空草稿箱")
				clearBtn.Children(func() {
					ui.Text("清空").Style(s.FontSize(12), s.FontWeight(650), s.TextColor(curP.Red), s.SingleLine(true))
				})
				clearBtn.OnClick(func() {
					m.store.Update(func(st *state.State) {
						if st.Drafts != nil {
							st.Drafts.ClearProject(scope)
						}
					})
					m.triggerHaptic()
					m.pushToast("已清空项目草稿箱", state.ToastInfo)
					m.syncMobileDraftShelfOpAsync(scope, "clear", "")
					m.notifySheet()
					m.Invalidate()
				})
			}
		})

		ui.Text("同项目 PC、Web 与手机实时同步；恢复时若输入框非空，将自动互换暂存。").
			Style(s.FontSize(11.5), s.TextColor(curP.Subtle))

		if hasComposerContent {
			stashNow := ui.Row().Key("mob-draft-stash-now").
				Style(
					s.Width(s.Percent(100)),
					s.Padding(9, 12),
					s.Gap(8),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Radius(10),
					s.Background(curP.OrangeSoft),
					s.BorderWidth(1),
					s.BorderColor(curP.Orange),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(curP.Orange.Alpha(0.22))),
					s.Pressed(s.Background(curP.Orange.Alpha(0.22))),
				).
				Label("暂存当前输入框内容")
			stashNow.Children(func() {
				mobSVGIcon("plus", 14, curP.Orange)
				ui.Text("暂存当前输入框内容").Style(s.FontSize(13), s.FontWeight(650), s.TextColor(curP.Orange), s.SingleLine(true))
			})
			stashNow.OnClick(func() {
				curInput := m.composerText()
				var res state.DraftActionResult
				m.store.Update(func(st *state.State) {
					if st.Drafts != nil {
						res = st.Drafts.ClickStashOrToggleWithSession(scope, curSnap.Session.Title, curInput, st.Composer.Attachments)
						if res.Action == "stashed" {
							st.Composer.Input = res.NextText
							st.Composer.Attachments = res.NextAttachments
						}
					}
				})
				if res.Action == "stashed" {
					m.setComposerText("")
					m.lastSyncedStoreInput = ""
					m.triggerHaptic()
					m.pushToast("已暂存并同步到项目草稿箱", state.ToastSuccess)
					m.syncMobileDraftShelfOpAsync(scope, "stash", "")
					m.notifySheet()
					m.Invalidate()
				}
			})
		}

		ui.ScrollView().Style(s.Width(s.Percent(100)), s.MaxHeight(340)).Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
				if len(curSnap.Drafts) == 0 {
					ui.Column().Style(s.Width(s.Percent(100)), s.Padding(24, 12), s.Align(s.Center), s.Gap(6)).Children(func() {
						mobSkeuoIcon("inbox", "archive", 26, curP.Subtle)
						ui.Text("项目草稿箱为空").Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(curP.Muted))
						ui.Text("输入框有内容时，点击草稿箱图标即可一键暂存并同步到 PC").Style(s.FontSize(11.5), s.TextColor(curP.Subtle))
					})
					return
				}

				for _, d := range curSnap.Drafts {
					d := d
					preview := strings.TrimSpace(d.Text)
					if preview == "" && len(d.Attachments) > 0 {
						names := make([]string, 0, len(d.Attachments))
						for _, a := range d.Attachments {
							names = append(names, mobNonEmpty(a.Attachment.Name, "附件"))
						}
						preview = "[附件] " + strings.Join(names, "、")
					}
					if preview == "" {
						preview = "（空草稿）"
					}

					ui.Column().Key("mob-draft-item-"+d.ID).
						Style(s.Width(s.Percent(100)), s.Padding(10, 12), s.Gap(7), s.Radius(11), s.Background(curP.CardActive), s.BorderWidth(1), s.BorderColor(curP.Border)).
						Children(func() {
							ui.Text(preview).
								Style(s.FontSize(13.5), s.LineHeight(1.42), s.TextColor(curP.Ink), s.MaxLines(3), s.Ellipsis("…"))

							ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(6)).Children(func() {
								meta := mobFormatDraftTime(d.SavedAt)
								if len(d.Attachments) > 0 {
									meta += fmt.Sprintf(" · %d 个附件", len(d.Attachments))
								}
								if d.SourceSessionTitle != "" {
									meta += " · " + d.SourceSessionTitle
								}
								ui.Text(meta).Style(s.FontSize(11), s.TextColor(curP.Subtle), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))

								restoreBtn := ui.Box().Key("mob-draft-restore-"+d.ID).
									Style(
										s.Padding(5, 11),
										s.Radius(8),
										s.Background(curP.OrangeSoft),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(curP.Orange.Alpha(0.22))),
										s.Pressed(s.Background(curP.Orange.Alpha(0.22))),
									).
									Label("恢复草稿")
								restoreBtn.Children(func() {
									ui.Text("恢复").Style(s.FontSize(12), s.FontWeight(650), s.TextColor(curP.Orange), s.SingleLine(true))
								})
								restoreBtn.OnClick(func() {
									curInput := m.composerText()
									var restored state.DraftActionResult
									var ok bool
									m.store.Update(func(st *state.State) {
										if st.Drafts != nil {
											restored, ok = st.Drafts.RestoreDraftWithSession(scope, d.ID, curSnap.Session.Title, curInput, st.Composer.Attachments)
											if ok {
												st.Composer.Input = restored.NextText
												st.Composer.Attachments = restored.NextAttachments
											}
										}
									})
									if ok {
										m.setComposerText(restored.NextText)
										m.lastSyncedStoreInput = restored.NextText
										m.activeSessionSheet = ""
										m.triggerHaptic()
										m.pushToast(mobNonEmpty(restored.ToastMessage, "已恢复草稿"), state.ToastSuccess)
										m.syncMobileDraftShelfOpAsync(scope, "delete", d.ID)
										m.notifySheet()
										m.Invalidate()
									}
								})

								delBtn := ui.Box().Key("mob-draft-del-"+d.ID).
									Style(
										s.Width(28),
										s.Height(28),
										s.Radius(8),
										s.Background(curP.CardBg),
										s.BorderWidth(1),
										s.BorderColor(curP.Border),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(curP.CardHover)),
										s.Pressed(s.Background(curP.CardHover)),
									).
									Label("删除草稿")
								delBtn.Children(func() {
									mobSVGIcon("trash", 13, curP.Muted)
								})
								delBtn.OnClick(func() {
									m.store.Update(func(st *state.State) {
										if st.Drafts != nil {
											st.Drafts.DeleteDraft(scope, d.ID)
										}
									})
									m.triggerHaptic()
									m.pushToast("已删除草稿", state.ToastInfo)
									m.syncMobileDraftShelfOpAsync(scope, "delete", d.ID)
									m.notifySheet()
									m.Invalidate()
								})
							})
						})
				}
			})
		})
	})
}

func mobFormatDraftTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	local := t.Local()
	now := time.Now()
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return local.Format("15:04")
	}
	return local.Format("01-02 15:04")
}

// renderMobileQueuedCommandsStrip renders live queued messages right above the
// floating composer pill (1:1 parity with desktop chat composer queue strip),
// synced bidirectionally with PC & Web via /api/v1/commands + command.upsert SSE.
func (m *MobileApp) renderMobileQueuedCommandsStrip(p theme.Palette, snap *mobileSnap) {
	ui.Dynamic(func() {
		m.chatUIRev.Track()
		m.uiRev.Track()
		curP := p
		curSnap := snap
		if m.store != nil {
			_ = m.store.MessagesSig().Get()
			_ = m.store.TasksSig().Get()
			_ = m.store.ActiveSessionSig().Get()
			_ = m.store.SessionsSig().Get()
			_ = m.store.DarkSig().Get()
			curP = m.currentPalette()
			captured, _ := m.peekSnapshot()
			curSnap = &captured
		}
		if curSnap == nil || len(curSnap.QueuedCommands) == 0 {
			return
		}

		ui.Column().Key("mob-queued-strip").
			Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Gap(6), s.Radius(14), s.Background(curP.CardBg), s.BorderWidth(1), s.BorderColor(curP.BorderStrong)).
			Children(func() {
				ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(curP.Orange), s.NoShrink(true))
					ui.Textf("待发送队列 · %d 条", len(curSnap.QueuedCommands)).
						Style(s.FontSize(11.5), s.FontWeight(700), s.TextColor(curP.Ink), s.SingleLine(true))
					ui.Spacer()
					ui.Text("空闲后自动发送").Style(s.FontSize(10.5), s.TextColor(curP.Subtle), s.SingleLine(true))
				})

				for _, cmd := range curSnap.QueuedCommands {
					cmd := cmd
					preview := strings.TrimSpace(cmd.Text)
					if preview == "" && len(cmd.Attachments) > 0 {
						preview = fmt.Sprintf("[附件 %d 个]", len(cmd.Attachments))
					}
					if preview == "" {
						preview = "（空消息）"
					}

					ui.Column().Key("mob-q-item-"+cmd.ID).
						Style(s.Width(s.Percent(100)), s.Padding(7, 9), s.Gap(6), s.Radius(10), s.Background(curP.CardActive), s.BorderWidth(1), s.BorderColor(curP.Border)).
						Children(func() {
							ui.Text(preview).
								Style(s.FontSize(12.5), s.LineHeight(1.38), s.TextColor(curP.Ink), s.MaxLines(2), s.Ellipsis("…"))

							ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Justify(s.End), s.Gap(6)).Children(func() {
								steerBtn := ui.Box().Key("mob-q-send-"+cmd.ID).
									Style(
										s.Padding(4, 9),
										s.Radius(7),
										s.Background(curP.OrangeSoft),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(curP.Orange.Alpha(0.22))),
										s.Pressed(s.Background(curP.Orange.Alpha(0.22))),
									).
									Label("立即引导")
								steerBtn.Children(func() {
									ui.Text("立即引导").Style(s.FontSize(11.5), s.FontWeight(650), s.TextColor(curP.Orange), s.SingleLine(true))
								})
								steerBtn.OnClick(func() {
									m.sendMobileQueuedCommand(curSnap, cmd)
								})

								editBtn := ui.Box().Key("mob-q-edit-"+cmd.ID).
									Style(
										s.Padding(4, 9),
										s.Radius(7),
										s.Background(curP.CardBg),
										s.BorderWidth(1),
										s.BorderColor(curP.Border),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(curP.CardHover)),
										s.Pressed(s.Background(curP.CardHover)),
									).
									Label("编辑排队消息")
								editBtn.Children(func() {
									ui.Text("编辑").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(curP.Ink), s.SingleLine(true))
								})
								editBtn.OnClick(func() {
									m.editMobileQueuedCommand(curSnap, cmd)
								})

								delBtn := ui.Box().Key("mob-q-del-"+cmd.ID).
									Style(
										s.Padding(4, 8),
										s.Radius(7),
										s.Background(curP.CardBg),
										s.BorderWidth(1),
										s.BorderColor(curP.Border),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(curP.CardHover)),
										s.Pressed(s.Background(curP.CardHover)),
									).
									Label("删除排队消息")
								delBtn.Children(func() {
									ui.Text("删除").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(curP.Muted), s.SingleLine(true))
								})
								delBtn.OnClick(func() {
									m.deleteMobileQueuedCommand(curSnap, cmd)
								})
							})
						})
				}
			})
	})
}

func (m *MobileApp) sendMobileQueuedCommand(snap *mobileSnap, cmd api.Command) {
	if snap == nil || !snap.HasSession || m.store == nil {
		return
	}
	aid := snap.Session.AgentID
	sid := snap.Session.ID
	m.triggerHaptic()
	m.store.RemoveCommand(aid, sid, cmd.ID)
	m.pushToast("已立即引导发送", state.ToastSuccess)
	m.Invalidate()

	cl := m.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		sent, err := cl.SendQueuedCommand(ctx, cmd.ID, sid, aid)
		if err != nil {
			// Fallback: cancel queued command and send directly.
			_ = cl.CancelCommand(ctx, cmd.ID, sid, aid)
			var attIDs []string
			for _, a := range cmd.Attachments {
				if a.ID != "" {
					attIDs = append(attIDs, a.ID)
				}
			}
			sent, err = cl.SendMessage(ctx, api.SendMessageRequest{
				SessionID:     sid,
				AgentID:       aid,
				Text:          cmd.Text,
				AttachmentIDs: attIDs,
				Enqueue:       false,
			})
		}
		if err != nil {
			m.store.UpsertCommand(cmd)
			m.pushToast("立即引导失败："+err.Error(), state.ToastError)
			m.Invalidate()
			return
		}
		if sent.ID != "" {
			m.store.UpsertCommand(sent)
		}
		m.Invalidate()
	}()
}

func (m *MobileApp) editMobileQueuedCommand(snap *mobileSnap, cmd api.Command) {
	if snap == nil || !snap.HasSession || m.store == nil {
		return
	}
	aid := snap.Session.AgentID
	sid := snap.Session.ID
	m.triggerHaptic()
	m.store.RemoveCommand(aid, sid, cmd.ID)

	nextInput := strings.TrimSpace(cmd.Text)
	if cur := strings.TrimSpace(m.composerText()); cur != "" && nextInput != "" {
		nextInput = cur + "\n" + nextInput
	} else if cur != "" {
		nextInput = cur
	}
	m.setComposerText(nextInput)
	m.lastSyncedStoreInput = nextInput
	m.store.Update(func(st *state.State) {
		st.Composer.Input = nextInput
	})
	m.pushToast("已移回输入框编辑", state.ToastInfo)
	m.Invalidate()

	cl := m.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.CancelCommand(ctx, cmd.ID, sid, aid); err != nil {
			// Ignore if already claimed/cancelled on server.
			_ = err
		}
	}()
}

func (m *MobileApp) deleteMobileQueuedCommand(snap *mobileSnap, cmd api.Command) {
	if snap == nil || !snap.HasSession || m.store == nil {
		return
	}
	aid := snap.Session.AgentID
	sid := snap.Session.ID
	m.triggerHaptic()
	m.store.RemoveCommand(aid, sid, cmd.ID)
	m.pushToast("已移出待发送队列", state.ToastInfo)
	m.Invalidate()

	cl := m.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.CancelCommand(ctx, cmd.ID, sid, aid); err != nil {
			m.store.UpsertCommand(cmd)
			m.pushToast("取消排队失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}
