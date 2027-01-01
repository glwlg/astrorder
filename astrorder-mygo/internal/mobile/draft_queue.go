package mobile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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
func (m *MobileApp) renderDraftShelfSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	scope := snap.DraftScope
	if scope == "" {
		scope = state.ScopeForProject(snap.ProjectID)
	}
	title := "草稿箱"
	if strings.TrimSpace(snap.DraftLabel) != "" {
		title = "项目草稿箱 · " + strings.TrimSpace(snap.DraftLabel)
	}
	hasComposerContent := strings.TrimSpace(m.composerInput) != "" || len(snap.Composer.Attachments) > 0

	// Header row
	ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(8).Children(func() {
		mobSkeuoIcon(c, "inbox", "archive", 18, p.Orange)
		ui.Text(c, title).FontSize(15).FontWeight(700).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		if len(snap.Drafts) > 0 {
			mobBadge(c, fmt.Sprintf("%d 条", len(snap.Drafts)), p.Orange, p.OrangeSoft)
		}
		if len(snap.Drafts) > 0 {
			clearBtn := ui.Box(c).Key("mob-draft-clear-all").Padding(4, 9).Radius(8).Background(p.RedSoft).Cursor(ui.CursorPointer).Label("清空草稿箱")
			clearBtn.Children(func() {
				ui.Text(c, "清空").FontSize(12).FontWeight(650).TextColor(p.Red).SingleLine()
			})
			if clearBtn.Clicked() {
				m.store.Update(func(st *state.State) {
					if st.Drafts != nil {
						st.Drafts.ClearProject(scope)
					}
				})
				m.triggerHaptic()
				m.pushToast("已清空项目草稿箱", state.ToastInfo)
				m.syncMobileDraftShelfOpAsync(scope, "clear", "")
				m.Invalidate()
			}
		}
	})

	ui.Text(c, "同项目 PC、Web 与手机实时同步；恢复时若输入框非空，将自动互换暂存。").
		FontSize(11.5).TextColor(p.Subtle).Wrap()

	if hasComposerContent {
		stashNow := ui.Row(c.Key("mob-draft-stash-now")).
			WidthPercent(100).
			Padding(9, 12).
			Gap(8).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Radius(10).
			Background(p.OrangeSoft).
			Border(1, p.Orange).
			Cursor(ui.CursorPointer).
			Label("暂存当前输入框内容")
		stashNow.Children(func() {
			mobSVGIcon(c, "plus", 14, p.Orange)
			ui.Text(c, "暂存当前输入框内容").FontSize(13).FontWeight(650).TextColor(p.Orange).SingleLine()
		})
		if stashNow.Clicked() {
			var res state.DraftActionResult
			m.store.Update(func(st *state.State) {
				if st.Drafts != nil {
					res = st.Drafts.ClickStashOrToggleWithSession(scope, snap.Session.Title, m.composerInput, st.Composer.Attachments)
					if res.Action == "stashed" {
						st.Composer.Input = res.NextText
						st.Composer.Attachments = res.NextAttachments
					}
				}
			})
			if res.Action == "stashed" {
				m.composerInput = ""
				m.lastSyncedStoreInput = ""
				m.triggerHaptic()
				m.pushToast("已暂存并同步到项目草稿箱", state.ToastSuccess)
				m.syncMobileDraftShelfOpAsync(scope, "stash", "")
				m.Invalidate()
			}
		}
	}

	ui.Scroll(c).WidthPercent(100).MaxHeight(340).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			if len(snap.Drafts) == 0 {
				ui.Column(c).WidthPercent(100).Padding(24, 12).AlignItems(ui.Center).Gap(6).Children(func() {
					mobSkeuoIcon(c, "inbox", "archive", 26, p.Subtle)
					ui.Text(c, "项目草稿箱为空").FontSize(13.5).FontWeight(600).TextColor(p.Muted)
					ui.Text(c, "输入框有内容时，点击草稿箱图标即可一键暂存并同步到 PC").FontSize(11.5).TextColor(p.Subtle).Wrap()
				})
				return
			}

			for _, d := range snap.Drafts {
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

				ui.Column(c.Key("mob-draft-item-"+d.ID)).
					WidthPercent(100).
					Padding(10, 12).
					Gap(7).
					Radius(11).
					Background(p.CardActive).
					Border(1, p.Border).
					Children(func() {
						ui.Text(c, preview).
							FontSize(13.5).
							LineHeight(1.42).
							TextColor(p.Ink).
							MaxLines(3).
							Ellipsis("…").
							Wrap()

						ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
							meta := mobFormatDraftTime(d.SavedAt)
							if len(d.Attachments) > 0 {
								meta += fmt.Sprintf(" · %d 个附件", len(d.Attachments))
							}
							if d.SourceSessionTitle != "" {
								meta += " · " + d.SourceSessionTitle
							}
							ui.Text(c, meta).FontSize(11).TextColor(p.Subtle).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)

							restoreBtn := ui.Box(c).Key("mob-draft-restore-"+d.ID).
								Padding(5, 11).
								Radius(8).
								Background(p.OrangeSoft).
								Cursor(ui.CursorPointer).
								Label("恢复草稿")
							restoreBtn.Children(func() {
								ui.Text(c, "恢复").FontSize(12).FontWeight(650).TextColor(p.Orange).SingleLine()
							})
							if restoreBtn.Clicked() {
								var restored state.DraftActionResult
								var ok bool
								m.store.Update(func(st *state.State) {
									if st.Drafts != nil {
										restored, ok = st.Drafts.RestoreDraftWithSession(scope, d.ID, snap.Session.Title, m.composerInput, st.Composer.Attachments)
										if ok {
											st.Composer.Input = restored.NextText
											st.Composer.Attachments = restored.NextAttachments
										}
									}
								})
								if ok {
									m.composerInput = restored.NextText
									m.lastSyncedStoreInput = restored.NextText
									m.activeSessionSheet = ""
									m.triggerHaptic()
									m.pushToast(mobNonEmpty(restored.ToastMessage, "已恢复草稿"), state.ToastSuccess)
									m.syncMobileDraftShelfOpAsync(scope, "delete", d.ID)
									m.Invalidate()
								}
							}

							delBtn := ui.Box(c).Key("mob-draft-del-"+d.ID).
								Size(28, 28).
								Radius(8).
								Background(p.CardBg).
								Border(1, p.Border).
								Center().
								Cursor(ui.CursorPointer).
								Label("删除草稿")
							delBtn.Children(func() {
								mobSVGIcon(c, "trash", 13, p.Muted)
							})
							if delBtn.Clicked() {
								m.store.Update(func(st *state.State) {
									if st.Drafts != nil {
										st.Drafts.DeleteDraft(scope, d.ID)
									}
								})
								m.triggerHaptic()
								m.pushToast("已删除草稿", state.ToastInfo)
								m.syncMobileDraftShelfOpAsync(scope, "delete", d.ID)
								m.Invalidate()
							}
						})
					})
			}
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
func (m *MobileApp) renderMobileQueuedCommandsStrip(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if len(snap.QueuedCommands) == 0 {
		return
	}
	ui.Column(c.Key("mob-queued-strip")).
		WidthPercent(100).
		Padding(8, 10).
		Gap(6).
		Radius(14).
		Background(p.CardBg).
		Border(1, p.BorderStrong).
		Children(func() {
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Background(p.Orange).Shrink(0)
				ui.Text(c, fmt.Sprintf("待发送队列 · %d 条", len(snap.QueuedCommands))).
					FontSize(11.5).FontWeight(700).TextColor(p.Ink).SingleLine()
				ui.Spacer(c)
				ui.Text(c, "空闲后自动发送").FontSize(10.5).TextColor(p.Subtle).SingleLine()
			})

			for _, cmd := range snap.QueuedCommands {
				cmd := cmd
				preview := strings.TrimSpace(cmd.Text)
				if preview == "" && len(cmd.Attachments) > 0 {
					preview = fmt.Sprintf("[附件 %d 个]", len(cmd.Attachments))
				}
				if preview == "" {
					preview = "（空消息）"
				}

				ui.Column(c.Key("mob-q-item-"+cmd.ID)).
					WidthPercent(100).
					Padding(7, 9).
					Gap(6).
					Radius(10).
					Background(p.CardActive).
					Border(1, p.Border).
					Children(func() {
						ui.Text(c, preview).
							FontSize(12.5).
							LineHeight(1.38).
							TextColor(p.Ink).
							MaxLines(2).
							Ellipsis("…").
							Wrap()

						ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Justify(ui.End).Gap(6).Children(func() {
							steerBtn := ui.Box(c).Key("mob-q-send-"+cmd.ID).
								Padding(4, 9).
								Radius(7).
								Background(p.OrangeSoft).
								Cursor(ui.CursorPointer).
								Label("立即引导")
							steerBtn.Children(func() {
								ui.Text(c, "立即引导").FontSize(11.5).FontWeight(650).TextColor(p.Orange).SingleLine()
							})
							if steerBtn.Clicked() {
								m.sendMobileQueuedCommand(snap, cmd)
							}

							editBtn := ui.Box(c).Key("mob-q-edit-"+cmd.ID).
								Padding(4, 9).
								Radius(7).
								Background(p.CardBg).
								Border(1, p.Border).
								Cursor(ui.CursorPointer).
								Label("编辑排队消息")
							editBtn.Children(func() {
								ui.Text(c, "编辑").FontSize(11.5).FontWeight(600).TextColor(p.Ink).SingleLine()
							})
							if editBtn.Clicked() {
								m.editMobileQueuedCommand(snap, cmd)
							}

							delBtn := ui.Box(c).Key("mob-q-del-"+cmd.ID).
								Padding(4, 8).
								Radius(7).
								Background(p.CardBg).
								Border(1, p.Border).
								Cursor(ui.CursorPointer).
								Label("删除排队消息")
							delBtn.Children(func() {
								ui.Text(c, "删除").FontSize(11.5).FontWeight(600).TextColor(p.Muted).SingleLine()
							})
							if delBtn.Clicked() {
								m.deleteMobileQueuedCommand(snap, cmd)
							}
						})
					})
			}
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
	if cur := strings.TrimSpace(m.composerInput); cur != "" && nextInput != "" {
		nextInput = cur + "\n" + nextInput
	} else if cur != "" {
		nextInput = cur
	}
	m.composerInput = nextInput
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
