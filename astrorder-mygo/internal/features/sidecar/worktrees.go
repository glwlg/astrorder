package sidecar

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Panel) fetchGitWorktrees(snap panelSnapshot) {
	if !p.canFetch() {
		return
	}
	reqID := p.worktreeSeq.Add(1)
	p.mu.Lock()
	p.worktreesLoading = true
	p.worktreesErr = ""
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		res, err := p.client.ListGitWorktreesWithStatus(ctx, snap.workspace, snap.sessionID, snap.connectionID, true)
		if p.worktreeSeq.Load() != reqID {
			return
		}
		p.mu.Lock()
		p.worktreesLoading = false
		if err != nil {
			p.worktreesErr = err.Error()
		} else {
			p.worktreesData = res
			p.worktreesLoadedFor = snap.sessionKey + "|" + snap.workspace
			p.worktreesErr = ""
		}
		p.mu.Unlock()
		p.localRev().Notify()
	}()
}

func (p *Panel) openCreateWorktreeModal(snap panelSnapshot) {
	p.fileModalKind = "wt-create"
	p.fileModalSnap = snap
	p.fileModalInputSig().Set("")
	p.wtBaseRefInputSig().Set("")
	p.wtLayout = "sibling"
	p.fileModalEpoch++
	p.fileModalOpenSig().Set(true)
	p.localRev().Bump()
}

func (p *Panel) openRemoveWorktreeModal(snap panelSnapshot, wt api.GitWorktreeEntry) {
	p.fileModalKind = "wt-remove"
	p.fileModalSnap = snap
	p.wtModalTarget = wt
	p.wtRemoveForce = false
	p.wtRemoveDeleteBranch = false
	p.fileModalEpoch++
	p.fileModalOpenSig().Set(true)
	p.localRev().Bump()
}

func (p *Panel) executeCreateWorktree(snap panelSnapshot, branch, baseRef, layout string) {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		p.store.PushToast("请输入新 Worktree 分支名", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	if !p.canFetch() {
		p.store.PushToast("离线模式下无法创建 Worktree", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	p.mu.Lock()
	p.worktreesMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		res, err := p.client.CreateGitWorktree(ctx, api.CreateWorktreeRequest{
			Workspace:    snap.workspace,
			SessionID:    snap.sessionID,
			ConnectionID: snap.connectionID,
			Branch:       branch,
			BaseRef:      strings.TrimSpace(baseRef),
			CreateBranch: true,
			Layout:       layout,
		})
		p.mu.Lock()
		p.worktreesMutating = false
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("创建 Worktree 失败: "+err.Error(), state.ToastError, 3800*time.Millisecond)
		} else {
			p.store.PushToast("已创建 Worktree: "+res.Branch, state.ToastSuccess, 2800*time.Millisecond)
			p.fetchGitWorktrees(snap)
			p.fetchGitStatus(snap, true)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) executeRemoveWorktree(snap panelSnapshot, targetPath string, force, deleteBranch bool) {
	if !p.canFetch() {
		p.store.PushToast("离线模式下无法移除 Worktree", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	p.mu.Lock()
	p.worktreesMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		_, err := p.callRemoveWorktree(ctx, snap.workspace, snap.sessionID, snap.connectionID, targetPath, force, deleteBranch)
		p.mu.Lock()
		p.worktreesMutating = false
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("移除 Worktree 失败: "+err.Error(), state.ToastError, 3800*time.Millisecond)
		} else {
			p.store.PushToast("已移除 Worktree: "+pathBase(targetPath), state.ToastSuccess, 2600*time.Millisecond)
			p.fetchGitWorktrees(snap)
			p.fetchGitStatus(snap, true)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) executePruneWorktrees(snap panelSnapshot) {
	if !p.canFetch() {
		return
	}
	p.mu.Lock()
	p.worktreesMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		_, err := p.callPruneWorktrees(ctx, snap.workspace, snap.sessionID, snap.connectionID)
		p.mu.Lock()
		p.worktreesMutating = false
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("Prune 失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.PushToast("已清理无效 Worktree 记录", state.ToastSuccess, 2500*time.Millisecond)
			p.fetchGitWorktrees(snap)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) executeSyncMainWorktree(snap panelSnapshot) {
	if !p.canFetch() {
		return
	}
	p.mu.Lock()
	p.worktreesMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		res, err := p.callSyncMainWorktree(ctx, snap.workspace, snap.sessionID, snap.connectionID)
		p.mu.Lock()
		p.worktreesMutating = false
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("同步主分支失败: "+err.Error(), state.ToastError, 3800*time.Millisecond)
		} else if res.Conflict {
			msg := "同步主分支存在冲突"
			if len(res.ConflictFiles) > 0 {
				msg += ": " + strings.Join(res.ConflictFiles, ", ")
			}
			p.store.PushToast(msg, state.ToastWarning, 4500*time.Millisecond)
		} else {
			p.store.PushToast("主分支同步完成", state.ToastSuccess, 2500*time.Millisecond)
			p.fetchGitWorktrees(snap)
			p.fetchGitStatus(snap, true)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) executeSwitchSessionWorktree(snap panelSnapshot, wtPath string) {
	if !p.canFetch() || strings.TrimSpace(snap.sessionID) == "" {
		p.store.PushToast("当前无活跃会话，无法切换工作区", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	p.mu.Lock()
	p.worktreesMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		updated, err := p.client.SwitchWorktree(ctx, snap.sessionID, snap.agentID, wtPath)
		p.mu.Lock()
		p.worktreesMutating = false
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("切换工作区失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.Update(func(st *state.State) {
				if sess, ok := st.Sessions[snap.sessionKey]; ok {
					if updated.Workspace != "" {
						sess.Workspace = updated.Workspace
					} else {
						sess.Workspace = wtPath
					}
					st.Sessions[snap.sessionKey] = sess
				}
			})
			p.store.PushToast("已切换会话工作区至 "+pathBase(wtPath), state.ToastSuccess, 2600*time.Millisecond)
			nextSnap := p.snapshot()
			p.fetchGitWorktrees(nextSnap)
			p.fetchGitStatus(nextSnap, true)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) renderWorktreesPane(c *ui.Context) {
	ui.Watch(func() string {
		sessKey, _, sessWS, _ := p.trackedSessionMeta()
		p.localRev().Track()
		return sessKey + "|" + sessWS
	}, func(scope, _ string) {
		if !p.canFetch() {
			return
		}
		p.mu.Lock()
		loaded := p.worktreesLoadedFor == scope
		loading := p.worktreesLoading
		p.mu.Unlock()
		if !loaded && !loading {
			p.fetchGitWorktrees(p.snapshot())
		}
	})

	ui.Dynamic(func() {
		_ = p.store.SidecarSig().Get()
		_ = p.store.ActiveSessionSig().Get()
		pal := theme.For(p.store.DarkSig().Get())
		p.localRev().Track()

		snap := p.snapshot()
		p.mu.Lock()
		loading := p.worktreesLoading
		mutating := p.worktreesMutating
		wtErr := p.worktreesErr
		data := p.worktreesData
		p.mu.Unlock()

		ui.Column().
			Key("sidecar-worktrees-pane").
			Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
			Children(func() {
				// Action bar
				ui.Row().
					Key("sidecar-worktrees-toolbar").
					Style(style.Height(36), style.Width(style.Fill), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						createBtn := compactKeycap(pal, "plus", "新建 Worktree", "基于当前仓库创建独立分支 Worktree", true)
						createBtn.OnClick(func() {
							if !mutating {
								p.openCreateWorktreeModal(snap)
							}
						})

						if data.IsWorktree {
							syncBtn := compactKeycap(pal, "git-branch", "同步主分支", "将主工作区最新提交同步到当前 Worktree", false)
							syncBtn.OnClick(func() {
								if !mutating {
									p.executeSyncMainWorktree(snap)
								}
							})
						}

						pruneBtn := compactKeycap(pal, "trash", "清理 Prune", "清理已删除目录遗留的 Git Worktree 记录", false)
						pruneBtn.OnClick(func() {
							if !mutating {
								p.executePruneWorktrees(snap)
							}
						})

						ui.Box().Style(style.Grow(1))

						if loading || mutating {
							theme.LiveSpinner(pal, 14)
						}
						refBtn := iconKeycapSized(pal, "refresh", "刷新 Worktree", "重新探测所有 Git Worktree 状态", false, 24)
						refBtn.OnClick(func() {
							p.fetchGitWorktrees(snap)
						})
					})

				if wtErr != "" {
					ui.Row().
						Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(6), style.Align(style.Center), style.Background(pal.RedSoft), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							ui.Text("加载 Worktree 失败: "+wtErr).Style(style.FontSize(11.5), style.TextColor(pal.Red), style.Grow(1))
						})
				}

				if loading && len(data.Worktrees) == 0 {
					ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
						theme.LiveSpinner(pal, 20)
						ui.Text("正在加载 Git Worktree 列表...").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
					})
					return
				}

				if len(data.Worktrees) == 0 {
					ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24, 16), style.Gap(8)).Children(func() {
						if svg := theme.Icon("git-branch"); svg != nil {
							ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Subtle))
						}
						ui.Text("当前工作区暂无可用 Git Worktree").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
						ui.Text("点击上方「新建 Worktree」即可在并行分支中独立开发").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
					})
					return
				}

				ui.ScrollView().Key("sidecar-worktrees-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8)).Children(func() {
						for _, item := range data.Worktrees {
							wt := item
							p.renderWorktreeCard(pal, snap, wt, mutating, c)
						}
					})
				})
			})
	})
}

func (p *Panel) renderWorktreeCard(pal theme.Palette, snap panelSnapshot, wt api.GitWorktreeEntry, busy bool, c *ui.Context) {
	isCurrent := wt.IsCurrent || sameNormalizedPath(wt.Path, snap.workspace)
	borderCol := pal.Border
	if isCurrent {
		borderCol = pal.Orange.Alpha(0.65)
	}
	branchLabel := strings.TrimSpace(wt.Branch)
	if branchLabel == "" {
		if wt.Detached && wt.Head != "" {
			short := wt.Head
			if len(short) > 8 {
				short = short[:8]
			}
			branchLabel = "detached@" + short
		} else {
			branchLabel = pathBase(wt.Path)
		}
	}

	ui.Column().
		Key("wt-card-"+wt.Path).
		Style(
			style.Width(style.Fill), style.Padding(10, 12), style.Gap(6), style.Radius(9),
			style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(borderCol),
		).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				if svg := theme.Icon("git-branch"); svg != nil {
					col := pal.Muted
					if isCurrent {
						col = pal.Orange
					}
					ui.Icon(svg).Style(style.FontSize(13.5), style.TextColor(col), style.NoShrink(true))
				}
				ui.Text(branchLabel).
					Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))

				if isCurrent {
					wtBadge(pal, "当前", pal.Orange, pal.OrangeSoft)
				}
				if wt.IsMain {
					wtBadge(pal, "主工作区", pal.Blue, pal.BlueSoft)
				}
				if wt.IsClone {
					wtBadge(pal, "Clone", pal.Violet, pal.VioletSoft)
				}
				if wt.Dirty {
					lbl := "有变更"
					if wt.ChangedFiles > 0 {
						lbl = fmt.Sprintf("%d 变更", wt.ChangedFiles)
					}
					wtBadge(pal, lbl, pal.Amber, pal.AmberSoft)
				}
				if wt.Prunable {
					wtBadge(pal, "已失效", pal.Red, pal.RedSoft)
				}

				ui.Box().Style(style.Grow(1))

				if wt.Ahead > 0 || wt.Behind > 0 {
					ui.Textf("↑%d ↓%d", wt.Ahead, wt.Behind).
						Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.NoWrap(true))
				}
			})

			ui.Text(wt.Path).
				Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true)).
				TruncateMiddle()

			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				if !isCurrent && !wt.Prunable {
					swBtn := compactKeycap(pal, "arrow-right", "切换到此工作区", "将当前会话绑定到此 Worktree 目录", true)
					swBtn.OnClick(func() {
						if !busy {
							p.executeSwitchSessionWorktree(snap, wt.Path)
						}
					})
				}
				cpBtn := compactKeycap(pal, "copy", "复制路径", "复制 Worktree 目录路径", false)
				cpBtn.OnClick(func() {
					writeClipboard(c, wt.Path)
					p.store.PushToast("已复制路径: "+pathBase(wt.Path), state.ToastSuccess, 2*time.Second)
				})
				if !wt.IsMain && !isCurrent {
					rmBtn := compactKeycap(pal, "trash", "移除", "移除该 Worktree", false)
					rmBtn.OnClick(func() {
						if !busy {
							p.openRemoveWorktreeModal(snap, wt)
						}
					})
				}
			})
		})
}

func wtBadge(pal theme.Palette, text string, fg, bg style.Color) {
	_ = pal
	ui.Box().
		Style(style.Padding(1, 5), style.Radius(4), style.Background(bg), style.NoShrink(true)).
		Children(func() {
			ui.Text(text).Style(style.FontSize(10), style.FontWeight(650), style.TextColor(fg), style.NoWrap(true))
		})
}

func (p *Panel) renderModalCreateWorktreeBody(pal theme.Palette, snap panelSnapshot) {
	ui.Text("新建 Git Worktree").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
	ui.Text("在独立目录中创建并检出新分支，适合并行任务而不污染当前工作区。").
		Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(pal.Muted))

	submit := func() {
		branch := strings.TrimSpace(p.fileModalInputSig().Peek())
		baseRef := strings.TrimSpace(p.wtBaseRefInputSig().Peek())
		if branch == "" {
			p.store.PushToast("请输入分支名称", state.ToastWarning, 2200*time.Millisecond)
			return
		}
		layout := p.wtLayout
		if layout == "" {
			layout = "sibling"
		}
		p.fileModalOpenSig().Set(false)
		p.executeCreateWorktree(snap, branch, baseRef, layout)
	}

	ui.TextInput(p.fileModalInputSig()).
		Placeholder("新分支名，如 feat/sidecar-git").
		OnSubmit(func() { submit() }).
		Key(p.fileModalEpoch).
		Style(style.Width(style.Fill)).
		AutoFocus().
		Label("Worktree 新分支名")

	ui.TextInput(p.wtBaseRefInputSig()).
		Placeholder("基准分支（留空默认当前 HEAD）").
		OnSubmit(func() { submit() }).
		Key(p.fileModalEpoch + 10000).
		Style(style.Width(style.Fill)).
		Label("基准分支")

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		cancelBtn := modalSecondaryBtn(pal, "取消", "取消创建 Worktree")
		cancelBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
		})
		okBtn := modalPrimaryBtn(pal, "创建 Worktree", "确认创建 Worktree", false)
		okBtn.OnClick(func() {
			submit()
		})
	})
}

func (p *Panel) renderModalRemoveWorktreeBody(pal theme.Palette, snap panelSnapshot) {
	wt := p.wtModalTarget
	ui.Text("移除 Worktree 确认").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
	ui.Textf("确定要移除 Worktree「%s」(%s) 吗？", wt.Branch, wt.Path).
		Style(style.FontSize(12), style.LineHeight(1.5), style.TextColor(pal.Muted))

	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		forceBtn := compactKeycap(pal, "", "强制移除 (--force)", "存在未提交修改时强制移除", p.wtRemoveForce)
		forceBtn.OnClick(func() {
			p.wtRemoveForce = !p.wtRemoveForce
			p.localRev().Bump()
		})
		delBrBtn := compactKeycap(pal, "", "同时删除分支", "移除后尝试删除对应本地分支", p.wtRemoveDeleteBranch)
		delBrBtn.OnClick(func() {
			p.wtRemoveDeleteBranch = !p.wtRemoveDeleteBranch
			p.localRev().Bump()
		})
	})

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		cancelBtn := modalSecondaryBtn(pal, "取消", "取消移除 Worktree")
		cancelBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
		})
		rmBtn := modalPrimaryBtn(pal, "确认移除", "确认移除 Worktree", true)
		rmBtn.OnClick(func() {
			force := p.wtRemoveForce
			delBr := p.wtRemoveDeleteBranch
			p.fileModalOpenSig().Set(false)
			p.executeRemoveWorktree(snap, wt.Path, force, delBr)
		})
	})
}
