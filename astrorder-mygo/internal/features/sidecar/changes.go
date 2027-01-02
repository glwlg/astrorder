package sidecar

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type diffViewKind uint8

const (
	diffKindEmpty diffViewKind = iota
	diffKindPatch
	diffKindBinary
	diffKindMetadataOnly
	diffKindRawFallback
)

func (p *Panel) effectiveChangesSubTab() string {
	if p.changesSubTab == "worktrees" {
		return "worktrees"
	}
	return "changes"
}

func (p *Panel) effectiveDiffScope() string {
	switch p.diffScope {
	case "staged", "unstaged":
		return p.diffScope
	default:
		return "all"
	}
}

func (p *Panel) renderChangesTab(c *ui.Context) {
	// Git summary bar (branch switcher, ahead/behind, +ins/-del, Changes | Worktree toggle, stage/unstage all, collapse).
	ui.Dynamic(func() {
		sc := p.trackedSidecar()
		_ = p.store.ActiveSessionSig().Get()
		pal := theme.For(p.store.DarkSig().Get())
		p.localRev().Track()
		p.renderGitSummaryBar(pal, p.snapshot(), sc.GitStatus, sc.SelectedDiffPath != "")
	})

	subTabMemo := ui.NewMemo(func() string {
		p.localRev().Track()
		return p.effectiveChangesSubTab()
	})

	ui.DynamicOn(subTabMemo.Get, func(subTab string) {
		if subTab == "worktrees" {
			p.renderWorktreesPane(c)
			return
		}

		// Changed files list (collapsible top pane when a diff is selected).
		showListMemo := ui.NewMemo(func() bool {
			sc := p.trackedSidecar()
			p.localRev().Track()
			return sc.SelectedDiffPath == "" || !p.changesCollapsed
		})
		ui.Show(showListMemo, func() {
			ui.Dynamic(func() {
				_ = p.store.SidecarSig().Get()
				_ = p.store.ActiveSessionSig().Get()
				pal := theme.For(p.store.DarkSig().Get())
				p.localRev().Track()

				snap := p.snapshot()
				gs := snap.sidecar.GitStatus
				hasSelection := snap.sidecar.SelectedDiffPath != ""

				attrs := []style.Attr{style.Width(style.Fill), style.MinHeight(0)}
				if hasSelection {
					attrs = append(attrs, style.Height(195), style.Shrink(0), style.BorderWidth(0, 0, 1, 0), style.BorderColor(pal.Border))
				} else {
					attrs = append(attrs, style.Grow(1))
				}
				ui.Column().
					Key("sidecar-changes-list-pane").
					Style(attrs...).
					Children(func() {
						p.renderChangedFilesList(pal, snap, gs)
					})
			})
		})

		// Native ui/editor Diff Viewer when a file is selected.
		hasSelectionMemo := ui.NewMemo(func() bool {
			return p.trackedSidecar().SelectedDiffPath != ""
		})
		ui.Show(hasSelectionMemo, func() {
			p.renderDiffPanel()
		})
	})
}

func (p *Panel) renderGitSummaryBar(pal theme.Palette, snap panelSnapshot, gs api.GitStatus, hasSelection bool) {
	branch := gs.EffectiveBranch()
	if branch == "" {
		branch = "工作区变更"
	}
	ins := gs.Insertions
	del := gs.Deletions
	if ins == 0 && del == 0 {
		for _, f := range gs.Files {
			ins += f.Insertions
			del += f.Deletions
		}
	}
	subTab := p.effectiveChangesSubTab()
	p.mu.Lock()
	gitBusy := p.gitMutating
	p.mu.Unlock()

	ui.Row().
		Key("sidecar-git-summary").
		Style(style.Height(36), style.Width(style.Fill), style.Padding(0, 8), style.Gap(6), style.Align(style.Center), style.BorderColor(pal.Border), style.Background(pal.SidebarBg), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Interactive branch switcher badge.
			branchBtn := ui.Row().
				Key("sidecar-git-branch-switcher").
				Style(style.Height(24), style.Padding(0, 7), style.Gap(4), style.Align(style.Center), style.Radius(6), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Hover(style.Background(pal.CardHover)), style.Cursor(style.CursorPointer), style.Shrink(1)).
				Label("切换分支 " + branch).
				Tooltip("点击切换 Git 分支")
			branchBtn.Children(func() {
				if svg := theme.Icon("git-branch"); svg != nil {
					ui.Icon(svg).Style(style.FontSize(12), style.TextColor(pal.Orange), style.NoShrink(true))
				}
				ui.Text(branch).
					Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink), style.NoWrap(true), style.Ellipsis("…"))
				if len(gs.Branches) > 1 {
					if svg := theme.Icon("chevron-down"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(10.5), style.TextColor(pal.Subtle), style.NoShrink(true))
					}
				}
			})
			if len(gs.Branches) > 0 && p.canFetch() {
				branchBtn.PopoverMenuButton(func(m *ui.Menu) {
					for _, br := range gs.Branches {
						brName := strings.TrimSpace(br)
						if brName == "" {
							continue
						}
						m.Item(brName).Checked(brName == branch).OnClick(func() {
							if brName != branch {
								p.switchGitBranch(snap, brName)
							}
						})
					}
				}, sidecarPopoverMenuButtonOptions(pal))
			}

			if gs.Ahead > 0 || gs.Behind > 0 {
				ui.Textf("↑%d ↓%d", gs.Ahead, gs.Behind).
					Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.NoWrap(true))
			}

			if ins > 0 || del > 0 {
				ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Textf("+%d", ins).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Emerald), style.NoWrap(true))
					ui.Textf("-%d", del).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Red), style.NoWrap(true))
				})
			}

			ui.Box().Style(style.Grow(1))

			// Sub-tab switcher: 变更 | Worktree
			ui.Row().
				Key("sidecar-git-subtabs").
				Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).
				Children(func() {
					chBtn := diffModeButton(pal, "变更", "查看暂存/未暂存文件变更与 Diff", subTab == "changes")
					chBtn.OnClick(func() {
						p.changesSubTab = "changes"
						p.localRev().Bump()
					})
					wtBtn := diffModeButton(pal, "Worktree", "管理 Git Worktree 并行工作区", subTab == "worktrees")
					wtBtn.OnClick(func() {
						p.changesSubTab = "worktrees"
						p.localRev().Bump()
						if p.canFetch() {
							p.fetchGitWorktrees(snap)
						}
					})
				})

			// Batch stage / unstage when on Changes sub-tab with files
			if subTab == "changes" && len(gs.Files) > 0 && p.canFetch() {
				if gs.UnstagedCount > 0 || gs.UntrackedCount > 0 {
					stAll := compactKeycap(pal, "plus", "全部暂存", "暂存工作区全部变更 (git add -A)", false)
					stAll.OnClick(func() {
						if !gitBusy {
							p.executeGitStage(snap, nil, true)
						}
					})
				}
				if gs.StagedCount > 0 {
					unAll := compactKeycap(pal, "minus", "全部取消", "取消全部已暂存变更 (git reset HEAD)", false)
					unAll.OnClick(func() {
						if !gitBusy {
							p.executeGitUnstage(snap, nil, true)
						}
					})
				}
			}

			if subTab == "changes" && hasSelection {
				lbl := "收起列表"
				if p.changesCollapsed {
					lbl = "变更列表"
				}
				toggle := compactKeycap(pal, "file-diff", lbl, "展开或收起变更文件列表", p.changesCollapsed)
				toggle.OnClick(func() {
					p.changesCollapsed = !p.changesCollapsed
					p.localRev().Bump()
				})
			}
		})
}

func (p *Panel) renderChangedFilesList(pal theme.Palette, snap panelSnapshot, gs api.GitStatus) {
	if len(gs.Files) == 0 {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(20, 16), style.Gap(8)).Children(func() {
			if snap.sidecar.Loading {
				theme.LiveSpinner(pal, 20)
				ui.Text("正在检查 Git 变更...").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
				return
			}
			if svg := theme.Icon("check-circle"); svg != nil {
				ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Emerald))
			}
			ui.Text("工作区干净，暂无未提交变更").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
		})
		return
	}

	p.mu.Lock()
	metaMap := make(map[string]gitFileMeta, len(p.gitFileMetaMap))
	for k, v := range p.gitFileMetaMap {
		metaMap[k] = v
	}
	gitBusy := p.gitMutating
	p.mu.Unlock()

	ui.ScrollView().Key("sidecar-changes-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(4, 6), style.Gap(2)).Children(func() {
			for _, f := range gs.Files {
				p.renderChangedFileRow(pal, snap, f, metaMap[f.Path], gitBusy)
			}
		})
	})
}

func (p *Panel) renderChangedFileRow(pal theme.Palette, snap panelSnapshot, f api.GitFile, meta gitFileMeta, gitBusy bool) {
	selected := snap.sidecar.SelectedDiffPath == f.Path
	code, badgeFg, badgeBg := gitStatusBadge(f.Status, pal)
	isUntracked := code == "?"
	hasUnstaged := meta.Unstaged || !f.Staged || isUntracked

	rowAttrs := []style.Attr{
		style.Width(style.Fill), style.Height(30), style.Padding(0, 8), style.Gap(6),
		style.Align(style.Center), style.Radius(6), style.Cursor(style.CursorPointer),
	}
	if selected {
		rowAttrs = append(rowAttrs, style.Background(pal.SelectedBg))
	} else {
		rowAttrs = append(rowAttrs, style.Hover(style.Background(pal.CardHover)))
	}

	rowMenu := func(m *ui.Menu) {
		applySidecarMenuStyle(m, pal)
		m.Item("在代码编辑器中打开").OnClick(func() {
			p.OpenFile(resolveFullPath(snap.workspace, f.Path))
		})
		m.Separator()
		if hasUnstaged && p.canFetch() {
			m.Item("暂存此文件 (Stage)").OnClick(func() {
				if !gitBusy {
					p.executeGitStage(snap, []string{f.Path}, false)
				}
			})
		}
		if f.Staged && p.canFetch() {
			m.Item("取消暂存 (Unstage)").OnClick(func() {
				if !gitBusy {
					p.executeGitUnstage(snap, []string{f.Path}, false)
				}
			})
		}
		if hasUnstaged && p.canFetch() {
			m.Separator()
			m.Item("丢弃工作区变更 (Discard)").Danger().OnClick(func() {
				if !gitBusy {
					p.openGitDiscardModal(snap, f.Path, isUntracked)
				}
			})
		}
	}

	row := ui.Row().
		Key("gchange-" + f.Path).
		Style(rowAttrs...).
		Label(f.Path).
		PopoverMenu(rowMenu)

	row.Children(func() {
		if selected {
			ui.Box().Style(style.Width(2.5), style.Height(16), style.Radius(2), style.Background(pal.Orange), style.NoShrink(true))
		}

		// Colored M / A / D / R / ? status badge.
		ui.Box().
			Style(style.Width(20), style.Height(20), style.Align(style.Center), style.Justify(style.Center), style.Radius(5), style.Background(badgeBg), style.NoShrink(true)).
			Children(func() {
				ui.Text(code).
					Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(badgeFg), style.NoWrap(true))
			})

		// Basename + dimmed parent dir (or rename old -> new hint).
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(5), style.Align(style.Center)).Children(func() {
			ui.Text(pathBase(f.Path)).
				Style(style.FontSize(12.5), style.FontWeight(580), style.TextColor(pal.Ink), style.NoWrap(true), style.Ellipsis("…"), style.Shrink(1))
			sub := pathDir(f.Path)
			if meta.OldPath != "" && meta.OldPath != f.Path {
				sub = "← " + meta.OldPath
			}
			if sub != "" {
				ui.Text(sub).
					Style(style.FontSize(11), style.TextColor(pal.Subtle), style.NoWrap(true), style.Grow(1)).TruncateStart()
			}
		})

		if f.Staged {
			lbl := "已暂存"
			if meta.Unstaged {
				lbl = "部分暂存"
			}
			ui.Box().
				Style(style.Padding(1, 5), style.Radius(4), style.Background(pal.EmeraldSoft), style.NoShrink(true)).
				Children(func() {
					ui.Text(lbl).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(pal.Emerald), style.NoWrap(true))
				})
		}

		// +add -del line stats.
		if f.Insertions > 0 || f.Deletions > 0 {
			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if f.Insertions > 0 {
					ui.Textf("+%d", f.Insertions).
						Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Emerald), style.NoWrap(true))
				}
				if f.Deletions > 0 {
					ui.Textf("-%d", f.Deletions).
						Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Red), style.NoWrap(true))
				}
			})
		}

		// Inline compact Stage / Unstage / Discard buttons when backend is connected.
		if p.canFetch() {
			if hasUnstaged {
				stBtn := iconKeycapSized(pal, "plus", "暂存·"+pathBase(f.Path), "暂存此文件 (git add)", false, 20)
				stBtn.OnClick(func() {
					if !gitBusy {
						p.executeGitStage(snap, []string{f.Path}, false)
					}
				})
			}
			if f.Staged {
				unBtn := iconKeycapSized(pal, "minus", "取消暂存·"+pathBase(f.Path), "取消暂存 (git reset HEAD)", false, 20)
				unBtn.OnClick(func() {
					if !gitBusy {
						p.executeGitUnstage(snap, []string{f.Path}, false)
					}
				})
			}
			if hasUnstaged {
				disBtn := iconKeycapSized(pal, "trash", "丢弃·"+pathBase(f.Path), "丢弃该文件工作区变更", false, 20)
				disBtn.OnClick(func() {
					if !gitBusy {
						p.openGitDiscardModal(snap, f.Path, isUntracked)
					}
				})
			}
		}
	})

	row.OnClick(func() {
		p.selectDiffFile(snap, f.Path)
	})
}

func (p *Panel) selectDiffFile(snap panelSnapshot, filePath string) {
	p.store.Update(func(st *state.State) {
		st.Sidecar.SelectedDiffPath = filePath
		st.Sidecar.Error = ""
	})
	if p.canFetch() {
		p.fetchGitDiff(snap, filePath)
	}
}

type diffSyncKey struct {
	path   string
	raw    string
	layout editor.DiffLayout
	wrap   bool
	dark   bool
}

type diffBodyKey struct {
	loading   bool
	kind      diffViewKind
	diffState *editor.DiffState
	rawState  *editor.State
	path      string
	metaNote  string
}

func (p *Panel) renderDiffPanel() {
	// Keep DiffState / fallback editor State synchronized and Refresh()ed in-place
	// across layout, wrap, and theme changes so DiffView stays mounted without flicker.
	ui.Watch(func() diffSyncKey {
		sc := p.trackedSidecar()
		dark := p.store.DarkSig().Get()
		p.localRev().Track()
		return diffSyncKey{
			path:   sc.SelectedDiffPath,
			raw:    sc.SelectedDiff,
			layout: p.diffLayout,
			wrap:   p.diffWrap,
			dark:   dark,
		}
	}, func(cur, _ diffSyncKey) {
		pal := theme.For(cur.dark)
		p.syncDiffState(pal, cur.path, cur.raw)
		if p.diffKind == diffKindPatch && p.diffState != nil {
			p.diffState.Layout = cur.layout
			p.diffState.Wrap = cur.wrap
			p.diffState.Theme = p.editorTheme(pal)
			p.diffState.Refresh()
		} else if p.diffKind == diffKindRawFallback && p.diffRawFallback != nil {
			p.diffRawFallback.SoftWrap = cur.wrap
			p.diffRawFallback.Theme = p.editorTheme(pal)
			p.diffRawFallback.Refresh()
		}
	})

	cardBgFn := func() style.Color {
		return theme.For(p.store.DarkSig().Get()).CardBg
	}

	ui.Column().
		Key("sidecar-diff-viewer").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Background(cardBgFn)).
		Children(func() {
			// Diff viewer toolbar with Scope (All/Staged/Unstaged), Open Editor, Unified/Split & Wrap toggles.
			ui.Dynamic(func() {
				sc := p.trackedSidecar()
				_ = p.store.ActiveSessionSig().Get()
				pal := theme.For(p.store.DarkSig().Get())
				p.localRev().Track()

				snap := p.snapshot()
				diffPath := sc.SelectedDiffPath
				diffScope := p.effectiveDiffScope()
				var added, deleted int
				if p.diffKind == diffKindPatch && p.diffState != nil {
					added, deleted = p.diffState.Stats()
				}

				ui.Row().
					Key("sidecar-diff-toolbar").
					Style(style.Height(36), style.Width(style.Fill), style.Padding(0, 8), style.Gap(5), style.Align(style.Center), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Text(diffPath).
							Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.NoWrap(true), style.Grow(1)).TruncateMiddle()

						if added > 0 || deleted > 0 {
							ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								ui.Textf("+%d", added).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Emerald), style.NoWrap(true))
								ui.Textf("-%d", deleted).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Red), style.NoWrap(true))
							})
						}

						// Open file directly in code editor
						if diffPath != "" {
							openEdBtn := iconKeycapSized(pal, "code", "在编辑器中打开", "在代码编辑器中打开 "+diffPath, false, 24)
							openEdBtn.OnClick(func() {
								p.OpenFile(resolveFullPath(snap.workspace, diffPath))
							})
						}

						// Scope switcher: 全部 | 已暂存 | 未暂存
						if p.canFetch() {
							ui.Row().
								Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).
								Children(func() {
									for _, scOpt := range []struct {
										val, label, tip string
									}{
										{"all", "全部", "展示相对 HEAD 的全部净变更（含已暂存与未暂存）"},
										{"staged", "已暂存", "仅展示已暂存差异 (git diff --cached)"},
										{"unstaged", "未暂存", "仅展示工作区未暂存差异 (git diff)"},
									} {
										v := scOpt.val
										btn := diffModeButton(pal, scOpt.label, scOpt.tip, diffScope == v)
										btn.OnClick(func() {
											if p.diffScope != v {
												p.diffScope = v
												p.localRev().Bump()
												if diffPath != "" {
													p.fetchGitDiff(snap, diffPath)
												}
											}
										})
									}
								})
						}

						// Unified / Split layout mode toggle.
						ui.Row().
							Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).
							Children(func() {
								unifiedBtn := diffModeButton(pal, "统一", "统一视图 (Unified)", p.diffLayout == editor.DiffUnified)
								unifiedBtn.OnClick(func() {
									p.diffLayout = editor.DiffUnified
									p.localRev().Bump()
								})
								splitBtn := diffModeButton(pal, "分栏", "分栏视图 (Split)", p.diffLayout == editor.DiffSplit)
								splitBtn.OnClick(func() {
									p.diffLayout = editor.DiffSplit
									p.localRev().Bump()
								})
							})

						wrapBtn := compactKeycap(pal, "", "换行", "切换差异行自动换行", p.diffWrap)
						wrapBtn.OnClick(func() {
							p.diffWrap = !p.diffWrap
							p.localRev().Bump()
						})
					})
			})

			// Diff content body: keeps editor.DiffView / editor.View mounted across layout/wrap/theme toggles.
			bodyKeyMemo := ui.NewMemo(func() diffBodyKey {
				sc := p.trackedSidecar()
				p.localRev().Track()
				p.mu.Lock()
				diffLoading := p.diffLoading
				p.mu.Unlock()
				return diffBodyKey{
					loading:   diffLoading && sc.SelectedDiff == "",
					kind:      p.diffKind,
					diffState: p.diffState,
					rawState:  p.diffRawFallback,
					path:      sc.SelectedDiffPath,
					metaNote:  p.diffMetaNote,
				}
			})

			ui.DynamicOn(bodyKeyMemo.Get, func(bk diffBodyKey) {
				switch {
				case bk.loading:
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
							theme.LiveSpinner(pal, 20)
							ui.Text("正在加载差异内容...").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
						})
					})
				case bk.kind == diffKindBinary:
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						snap := p.snapshot()
						ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24, 16), style.Gap(8)).Children(func() {
							if svg := theme.Icon("file-diff"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(24), style.TextColor(pal.Amber))
							}
							ui.Text("二进制文件变更").Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(pal.Ink))
							ui.Text("该文件为二进制内容，无法展示文本行级差异。").Style(style.FontSize(12), style.TextColor(pal.Muted))
							if isImageFile(bk.path) {
								viewImgBtn := compactKeycap(pal, "image", "在图片查看器中预览", "在原生图片查看器标签页中预览此图片", true)
								viewImgBtn.OnClick(func() {
									p.OpenFile(resolveFullPath(snap.workspace, bk.path))
								})
							}
						})
					})
				case bk.kind == diffKindMetadataOnly:
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24, 16), style.Gap(8)).Children(func() {
							if svg := theme.Icon("info"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Blue))
							}
							ui.Text("仅文件元数据变更").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.Ink))
							if bk.metaNote != "" {
								ui.Text(bk.metaNote).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted))
							}
						})
					})
				case bk.kind == diffKindEmpty:
					ui.Dynamic(func() {
						pal := theme.For(p.store.DarkSig().Get())
						ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24, 16), style.Gap(8)).Children(func() {
							if svg := theme.Icon("file-diff"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Subtle))
							}
							ui.Text("暂无文本差异").Style(style.FontSize(13), style.TextColor(pal.Muted))
						})
					})
				case bk.kind == diffKindRawFallback && bk.rawState != nil:
					editor.View(bk.rawState).Style(style.Grow(1), style.Width(style.Fill))
				case bk.kind == diffKindPatch && bk.diffState != nil:
					editor.DiffView(bk.diffState).Style(style.Grow(1), style.Width(style.Fill))
				}
			})
		})
}

func diffModeButton(pal theme.Palette, label, tooltip string, active bool) ui.Element {
	col := pal.Muted
	weight := 500
	attrs := []style.Attr{
		style.Height(20), style.Padding(0, 7),
		style.Align(style.Center), style.Justify(style.Center),
		style.Radius(5), style.Cursor(style.CursorPointer),
	}
	if active {
		attrs = append(attrs, style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
		col = pal.Orange
		weight = 650
	} else {
		attrs = append(attrs, style.Hover(style.Background(pal.CardHover)))
	}
	btn := ui.Box().
		Key("diff-mode-" + label).
		Style(attrs...).
		Role(ui.RoleButton).
		Label(label).
		Tooltip(tooltip)
	btn.Children(func() {
		ui.Text(label).Style(style.FontSize(11), style.FontWeight(style.Weight(weight)), style.TextColor(col), style.NoWrap(true))
	})
	return btn
}

func (p *Panel) syncDiffState(pal theme.Palette, diffPath, rawDiff string) {
	if p.diffPath == diffPath && p.diffRaw == rawDiff && (p.diffState != nil || p.diffRawFallback != nil || p.diffKind != diffKindPatch) {
		return
	}
	p.diffPath = diffPath
	p.diffRaw = rawDiff
	p.diffMetaNote = ""
	p.diffHunkCount = 0
	p.diffState = nil
	p.diffRawFallback = nil

	trimmed := strings.TrimSpace(rawDiff)
	if trimmed == "" || trimmed == "No changes detected." {
		p.diffKind = diffKindEmpty
		return
	}
	if strings.Contains(rawDiff, "GIT binary patch") || strings.Contains(rawDiff, "Binary files ") {
		p.diffKind = diffKindBinary
		return
	}

	patches, err := editor.ParsePatch(rawDiff)
	if err != nil || len(patches) == 0 {
		// Fallback read-only viewer for non-standard raw diff text.
		buf := editor.NewBuffer(rawDiff)
		if lang := editor.LanguageFor("changes.diff"); lang != nil {
			buf.SetLanguage(lang)
		}
		p.diffRawFallback = &editor.State{
			Buffer:          buf,
			ReadOnly:        true,
			LineNumbers:     editor.LineNumbersOn,
			SoftWrap:        p.diffWrap,
			NoScrollPastEnd: true,
			Font:            editor.Font{Family: "monospace", Size: 12.5},
			LineHeight:      1.48,
			Theme:           p.editorTheme(pal),
			Label:           "原始差异视图",
		}
		p.diffKind = diffKindRawFallback
		return
	}

	chosen := selectMatchingPatch(patches, diffPath)
	if chosen.Binary {
		p.diffKind = diffKindBinary
		return
	}
	if len(chosen.Hunks) == 0 {
		var notes []string
		if chosen.OldName != "" && chosen.NewName != "" && chosen.OldName != chosen.NewName {
			notes = append(notes, fmt.Sprintf("%s → %s", chosen.OldName, chosen.NewName))
		}
		if chosen.OldMode != "" || chosen.NewMode != "" {
			notes = append(notes, fmt.Sprintf("mode %s → %s", chosen.OldMode, chosen.NewMode))
		}
		p.diffMetaNote = strings.Join(notes, " · ")
		p.diffKind = diffKindMetadataOnly
		return
	}

	if chosen.NewName == "" && chosen.OldName == "" {
		chosen.NewName = diffPath
	}

	ds := &editor.DiffState{
		Layout:        p.diffLayout,
		Inline:        editor.DiffInlineWordAlt,
		Indicators:    editor.DiffClassic,
		Wrap:          p.diffWrap,
		Font:          editor.Font{Family: "monospace", Size: 12.5},
		LineHeight:    1.48,
		Theme:         p.editorTheme(pal),
		Editable:      false,
		ScrollPastEnd: false,
	}
	ds.SetPatch(chosen)
	p.diffState = ds
	p.diffHunkCount = len(chosen.Hunks)
	p.diffKind = diffKindPatch
}

func selectMatchingPatch(patches []editor.FilePatch, targetPath string) editor.FilePatch {
	if len(patches) == 1 {
		return patches[0]
	}
	normTarget := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(targetPath), `\`, "/"), "./")
	for _, fp := range patches {
		if strings.ReplaceAll(fp.NewName, `\`, "/") == normTarget || strings.ReplaceAll(fp.OldName, `\`, "/") == normTarget {
			return fp
		}
	}
	for _, fp := range patches {
		if len(fp.Hunks) > 0 || fp.Binary {
			return fp
		}
	}
	return patches[0]
}

func gitStatusBadge(status string, pal theme.Palette) (code string, fg, bg style.Color) {
	s := strings.ToUpper(strings.TrimSpace(status))
	switch {
	case s == "A" || s == "ADDED":
		return "A", pal.Emerald, pal.EmeraldSoft
	case s == "D" || s == "DELETED":
		return "D", pal.Red, pal.RedSoft
	case s == "?" || s == "??" || s == "U" || s == "UNTRACKED":
		return "?", pal.Blue, pal.BlueSoft
	case strings.HasPrefix(s, "R") || s == "RENAMED":
		return "R", pal.Violet, pal.VioletSoft
	case strings.HasPrefix(s, "C") || s == "COPIED":
		return "C", pal.Blue, pal.BlueSoft
	default:
		return "M", pal.Amber, pal.AmberSoft
	}
}

// --- Async API loaders & write actions for Changes tab ---

func (p *Panel) switchGitBranch(snap panelSnapshot, branch string) {
	if !p.canFetch() {
		return
	}
	p.mu.Lock()
	p.gitMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		err := p.client.SwitchGitBranch(ctx, snap.workspace, snap.sessionID, snap.connectionID, branch, false)
		p.mu.Lock()
		p.gitMutating = false
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("切换分支失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.PushToast("已切换到分支 "+branch, state.ToastSuccess, 2400*time.Millisecond)
			p.fetchGitStatus(snap, true)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) executeGitStage(snap panelSnapshot, paths []string, all bool) {
	if !p.canFetch() {
		return
	}
	p.mu.Lock()
	p.gitMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		payload := map[string]any{
			"workspace":     snap.workspace,
			"session_id":    snap.sessionID,
			"connection_id": snap.connectionID,
			"all":           all,
		}
		if len(paths) > 0 {
			payload["paths"] = paths
		}
		err := p.postGitAction(ctx, "/api/v1/git/stage", payload)
		p.mu.Lock()
		p.gitMutating = false
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("暂存失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			if all {
				p.store.PushToast("已暂存全部变更", state.ToastSuccess, 2000*time.Millisecond)
			} else if len(paths) == 1 {
				p.store.PushToast("已暂存 "+pathBase(paths[0]), state.ToastSuccess, 2000*time.Millisecond)
			}
			p.fetchGitStatus(snap, true)
			if snap.sidecar.SelectedDiffPath != "" {
				p.fetchGitDiff(snap, snap.sidecar.SelectedDiffPath)
			}
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) executeGitUnstage(snap panelSnapshot, paths []string, all bool) {
	if !p.canFetch() {
		return
	}
	p.mu.Lock()
	p.gitMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		payload := map[string]any{
			"workspace":     snap.workspace,
			"session_id":    snap.sessionID,
			"connection_id": snap.connectionID,
			"all":           all,
		}
		if len(paths) > 0 {
			payload["paths"] = paths
		}
		err := p.postGitAction(ctx, "/api/v1/git/unstage", payload)
		p.mu.Lock()
		p.gitMutating = false
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("取消暂存失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			if all {
				p.store.PushToast("已取消全部暂存", state.ToastSuccess, 2000*time.Millisecond)
			} else if len(paths) == 1 {
				p.store.PushToast("已取消暂存 "+pathBase(paths[0]), state.ToastSuccess, 2000*time.Millisecond)
			}
			p.fetchGitStatus(snap, true)
			if snap.sidecar.SelectedDiffPath != "" {
				p.fetchGitDiff(snap, snap.sidecar.SelectedDiffPath)
			}
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) openGitDiscardModal(snap panelSnapshot, filePath string, untracked bool) {
	p.fileModalKind = "git-discard"
	p.fileModalSnap = snap
	p.gitDiscardPath = filePath
	p.gitDiscardUntracked = untracked
	p.fileModalEpoch++
	p.fileModalOpenSig().Set(true)
	p.localRev().Bump()
}

func (p *Panel) executeGitDiscard(snap panelSnapshot, filePath string, untracked bool) {
	if !p.canFetch() || strings.TrimSpace(filePath) == "" {
		return
	}
	p.mu.Lock()
	p.gitMutating = true
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		err := p.postGitAction(ctx, "/api/v1/git/discard", map[string]any{
			"workspace":     snap.workspace,
			"session_id":    snap.sessionID,
			"connection_id": snap.connectionID,
			"path":          filePath,
			"untracked":     untracked,
		})
		p.mu.Lock()
		p.gitMutating = false
		p.loadedFilesFor = ""
		p.mu.Unlock()
		if err != nil {
			p.store.PushToast("丢弃变更失败: "+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			p.store.PushToast("已丢弃变更: "+pathBase(filePath), state.ToastSuccess, 2400*time.Millisecond)
			p.fetchGitStatus(snap, true)
		}
		p.localRev().Notify()
	}()
}

func (p *Panel) renderModalGitDiscardBody(pal theme.Palette, snap panelSnapshot) {
	targetPath := p.gitDiscardPath
	untracked := p.gitDiscardUntracked
	ui.Text("丢弃变更确认").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
	msg := fmt.Sprintf("确定要丢弃「%s」的工作区修改吗？未暂存的改动将无法恢复。", targetPath)
	if untracked {
		msg = fmt.Sprintf("确定要永久删除未跟踪文件「%s」吗？此操作无法撤销。", targetPath)
	}
	ui.Text(msg).Style(style.FontSize(12.5), style.LineHeight(1.5), style.TextColor(pal.Muted))

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		cancelBtn := modalSecondaryBtn(pal, "取消", "取消丢弃变更")
		cancelBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
		})
		okBtn := modalPrimaryBtn(pal, "确认丢弃", "确认丢弃变更", true)
		okBtn.OnClick(func() {
			p.fileModalOpenSig().Set(false)
			p.executeGitDiscard(snap, targetPath, untracked)
		})
	})
}

func (p *Panel) fetchGitStatus(snap panelSnapshot, refresh bool) {
	reqID := p.gitStatusSeq.Add(1)
	p.setLoading(true, "")
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		gs, metaMap, err := p.fetchGitStatusDetailed(ctx, snap.workspace, snap.sessionID, snap.connectionID, refresh)
		if p.gitStatusSeq.Load() != reqID {
			return
		}
		if err == nil && metaMap != nil {
			p.mu.Lock()
			p.gitFileMetaMap = metaMap
			p.mu.Unlock()
		}
		var autoSelect string
		p.store.Update(func(st *state.State) {
			if st.ActiveSessionKey != snap.sessionKey {
				return
			}
			st.Sidecar.Loading = false
			if err != nil {
				st.Sidecar.Error = "加载 Git 状态失败: " + err.Error()
				return
			}
			st.Sidecar.GitStatus = gs
			st.Sidecar.Error = ""
			if len(gs.Files) == 0 {
				st.Sidecar.SelectedDiffPath = ""
				st.Sidecar.SelectedDiff = ""
				return
			}
			// Keep current selection if still in changed files; otherwise select first file.
			found := false
			for _, f := range gs.Files {
				if f.Path == st.Sidecar.SelectedDiffPath {
					found = true
					break
				}
			}
			if !found {
				st.Sidecar.SelectedDiffPath = gs.Files[0].Path
				st.Sidecar.SelectedDiff = ""
				autoSelect = gs.Files[0].Path
			}
		})
		p.localRev().Notify()
		if autoSelect != "" {
			p.fetchGitDiff(snap, autoSelect)
		}
	}()
}

func (p *Panel) fetchGitDiff(snap panelSnapshot, filePath string) {
	reqID := p.gitDiffSeq.Add(1)
	scope := p.effectiveDiffScope()
	p.mu.Lock()
	p.diffLoading = true
	p.mu.Unlock()
	p.localRev().Notify()
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		raw, err := p.fetchGitDiffScoped(ctx, snap.workspace, filePath, snap.sessionID, snap.connectionID, "", scope)
		if p.gitDiffSeq.Load() != reqID {
			return
		}
		p.mu.Lock()
		p.diffLoading = false
		p.mu.Unlock()
		p.store.Update(func(st *state.State) {
			if st.ActiveSessionKey != snap.sessionKey {
				return
			}
			if err != nil {
				st.Sidecar.Error = "加载文件差异失败: " + err.Error()
				return
			}
			if st.Sidecar.SelectedDiffPath == filePath {
				st.Sidecar.SelectedDiff = raw
				st.Sidecar.Error = ""
			}
		})
		p.localRev().Notify()
	}()
}
