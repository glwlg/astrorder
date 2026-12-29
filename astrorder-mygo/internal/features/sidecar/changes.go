package sidecar

import (
	"fmt"
	"strings"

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

func (p *Panel) renderChangesTab(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services) {
	gs := snap.sidecar.GitStatus
	p.renderGitSummaryBar(c, pal, gs, snap.sidecar.SelectedDiffPath != "")

	hasSelection := snap.sidecar.SelectedDiffPath != ""

	// Changed files list (collapsible top pane when a diff is selected).
	if !hasSelection || !p.changesCollapsed {
		listWrap := ui.Column(c).Key("sidecar-changes-list-pane").FillWidth().MinHeight(0)
		if hasSelection {
			listWrap.Height(185).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border)
		} else {
			listWrap.Grow(1)
		}
		listWrap.Children(func() {
			p.renderChangedFilesList(c, pal, snap, gs, svc)
		})
	}

	// Native ui/editor Diff Viewer when a file is selected.
	if hasSelection {
		p.renderDiffPanel(c, pal, snap)
	}
}

func (p *Panel) renderGitSummaryBar(c *ui.Context, pal theme.Palette, gs api.GitStatus, hasSelection bool) {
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

	ui.Row(c).
		Key("sidecar-git-summary").
		Height(36).
		FillWidth().
		Padding(0, 10).
		Gap(8).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Background(pal.SidebarBg).
		Shrink(0).
		Children(func() {
			// Branch badge.
			ui.Row(c).
				Height(24).
				Padding(0, 8).
				Gap(5).
				AlignItems(ui.Center).
				Radius(6).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Shrink(1).
				Children(func() {
					if svg := theme.Icon("git-branch"); svg != nil {
						ui.Icon(c, svg).FontSize(12).TextColor(pal.Orange)
					}
					ui.Text(c, branch).
						Font("monospace").
						FontSize(11.5).
						FontWeight(600).
						TextColor(pal.Ink).
						NoWrap().
						Ellipsis("…")
				})

			if gs.Ahead > 0 || gs.Behind > 0 {
				ui.Text(c, fmt.Sprintf("↑%d ↓%d", gs.Ahead, gs.Behind)).
					Font("monospace").
					FontSize(11).
					TextColor(pal.Muted).
					NoWrap()
			}

			if ins > 0 || del > 0 {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
					ui.Text(c, fmt.Sprintf("+%d", ins)).Font("monospace").FontSize(11.5).FontWeight(600).TextColor(pal.Emerald).NoWrap()
					ui.Text(c, fmt.Sprintf("-%d", del)).Font("monospace").FontSize(11.5).FontWeight(600).TextColor(pal.Red).NoWrap()
				})
			}

			ui.Box(c).Grow(1)

			if hasSelection {
				lbl := "收起列表"
				if p.changesCollapsed {
					lbl = "变更列表"
				}
				toggle := compactKeycap(c, pal, "file-diff", lbl, "展开或收起变更文件列表", p.changesCollapsed)
				if toggle.Clicked() {
					p.changesCollapsed = !p.changesCollapsed
				}
			}
		})
}

func (p *Panel) renderChangedFilesList(c *ui.Context, pal theme.Palette, snap panelSnapshot, gs api.GitStatus, svc ui.Services) {
	if len(gs.Files) == 0 {
		ui.Column(c).Grow(1).FillWidth().Center().Padding(20, 16).Gap(8).Children(func() {
			if snap.sidecar.Loading {
				theme.LiveSpinner(c, pal, 20)
				ui.Text(c, "正在检查 Git 变更...").FontSize(12.5).TextColor(pal.Muted)
				return
			}
			if svg := theme.Icon("check-circle"); svg != nil {
				ui.Icon(c, svg).FontSize(22).TextColor(pal.Emerald)
			}
			ui.Text(c, "工作区干净，暂无未提交变更").FontSize(12.5).TextColor(pal.Muted)
		})
		return
	}

	ui.Scroll(c).Key("sidecar-changes-scroll").Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 6).Gap(2).Children(func() {
			for _, f := range gs.Files {
				p.renderChangedFileRow(c, pal, snap, f, svc)
			}
		})
	})
}

func (p *Panel) renderChangedFileRow(c *ui.Context, pal theme.Palette, snap panelSnapshot, f api.GitFile, svc ui.Services) {
	selected := snap.sidecar.SelectedDiffPath == f.Path
	code, badgeFg, badgeBg := gitStatusBadge(f.Status, pal)

	row := ui.Row(c).
		Key("gchange-"+f.Path).
		FillWidth().
		Height(30).
		Padding(0, 8).
		Gap(7).
		AlignItems(ui.Center).
		Radius(6).
		Cursor(ui.CursorPointer).
		Label(f.Path)

	if selected {
		row.Background(pal.SelectedBg)
	} else if row.Hovered() {
		row.Background(pal.CardHover)
	}

	row.Children(func() {
		if selected {
			ui.Box(c).Size(2.5, 16).Radius(2).Background(pal.Orange).Shrink(0)
		}

		// Colored M / A / D / ? status badge.
		ui.Box(c).
			Size(20, 20).
			Center().
			Radius(5).
			Background(badgeBg).
			Shrink(0).
			Children(func() {
				ui.Text(c, code).
					Font("monospace").
					FontSize(11).
					FontWeight(700).
					TextColor(badgeFg).
					NoWrap()
			})

		// Basename + dimmed parent dir.
		ui.Row(c).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, pathBase(f.Path)).
				FontSize(12.5).
				FontWeight(580).
				TextColor(pal.Ink).
				NoWrap().
				Ellipsis("…").
				Shrink(1)
			if dir := pathDir(f.Path); dir != "" {
				ui.Text(c, dir).
					FontSize(11).
					TextColor(pal.Subtle).
					NoWrap().
					TruncateStart().
					Grow(1)
			}
		})

		if f.Staged {
			ui.Box(c).
				Padding(1, 5).
				Radius(4).
				Background(pal.EmeraldSoft).
				Shrink(0).
				Children(func() {
					ui.Text(c, "已暂存").FontSize(10).FontWeight(600).TextColor(pal.Emerald).NoWrap()
				})
		}

		// +add -del line stats.
		if f.Insertions > 0 || f.Deletions > 0 {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				if f.Insertions > 0 {
					ui.Text(c, fmt.Sprintf("+%d", f.Insertions)).
						Font("monospace").
						FontSize(11).
						FontWeight(600).
						TextColor(pal.Emerald).
						NoWrap()
				}
				if f.Deletions > 0 {
					ui.Text(c, fmt.Sprintf("-%d", f.Deletions)).
						Font("monospace").
						FontSize(11).
						FontWeight(600).
						TextColor(pal.Red).
						NoWrap()
				}
			})
		}
	})

	if row.Clicked() {
		p.selectDiffFile(snap, f.Path, svc)
	}
}

func (p *Panel) selectDiffFile(snap panelSnapshot, filePath string, svc ui.Services) {
	p.store.Update(func(st *state.State) {
		st.Sidecar.SelectedDiffPath = filePath
		st.Sidecar.Error = ""
	})
	if p.canFetch() {
		p.fetchGitDiff(snap, filePath, svc)
	}
}

func (p *Panel) renderDiffPanel(c *ui.Context, pal theme.Palette, snap panelSnapshot) {
	diffPath := snap.sidecar.SelectedDiffPath
	rawDiff := snap.sidecar.SelectedDiff

	p.syncDiffState(c, pal, diffPath, rawDiff)

	p.mu.Lock()
	diffLoading := p.diffLoading
	p.mu.Unlock()

	var added, deleted int
	if p.diffKind == diffKindPatch && p.diffState != nil {
		added, deleted = p.diffState.Stats()
	}

	ui.Column(c).
		Key("sidecar-diff-viewer").
		Grow(1).
		FillWidth().
		MinHeight(0).
		Background(pal.CardBg).
		Children(func() {
			// Diff viewer toolbar with Unified / Split toggle & stats.
			ui.Row(c).
				Key("sidecar-diff-toolbar").
				Height(36).
				FillWidth().
				Padding(0, 10).
				Gap(6).
				AlignItems(ui.Center).
				Background(pal.SidebarBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					ui.Text(c, diffPath).
						Font("monospace").
						FontSize(12).
						FontWeight(600).
						TextColor(pal.Ink).
						NoWrap().
						TruncateMiddle().
						Grow(1)

					if added > 0 || deleted > 0 {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
							ui.Text(c, fmt.Sprintf("+%d", added)).Font("monospace").FontSize(11).FontWeight(600).TextColor(pal.Emerald).NoWrap()
							ui.Text(c, fmt.Sprintf("-%d", deleted)).Font("monospace").FontSize(11).FontWeight(600).TextColor(pal.Red).NoWrap()
						})
					}

					// Unified / Split layout mode toggle.
					ui.Row(c).
						Padding(2, 2).
						Gap(2).
						Radius(7).
						Background(pal.WellBg).
						Border(1, pal.Border).
						Shrink(0).
						Children(func() {
							unifiedBtn := diffModeButton(c, pal, "统一", "统一视图 (Unified)", p.diffLayout == editor.DiffUnified)
							if unifiedBtn.Clicked() {
								p.diffLayout = editor.DiffUnified
							}
							splitBtn := diffModeButton(c, pal, "分栏", "分栏视图 (Split)", p.diffLayout == editor.DiffSplit)
							if splitBtn.Clicked() {
								p.diffLayout = editor.DiffSplit
							}
						})

					wrapBtn := compactKeycap(c, pal, "", "换行", "切换差异行自动换行", p.diffWrap)
					if wrapBtn.Clicked() {
						p.diffWrap = !p.diffWrap
					}
				})

			// Diff content body.
			switch {
			case diffLoading && rawDiff == "":
				ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Children(func() {
					theme.LiveSpinner(c, pal, 20)
					ui.Text(c, "正在加载差异内容...").FontSize(12.5).TextColor(pal.Muted)
				})
			case p.diffKind == diffKindBinary:
				ui.Column(c).Grow(1).FillWidth().Center().Padding(24, 16).Gap(8).Children(func() {
					if svg := theme.Icon("file-diff"); svg != nil {
						ui.Icon(c, svg).FontSize(24).TextColor(pal.Amber)
					}
					ui.Text(c, "二进制文件变更").FontSize(13.5).FontWeight(620).TextColor(pal.Ink)
					ui.Text(c, "该文件为二进制内容，无法展示文本行级差异。").FontSize(12).TextColor(pal.Muted)
					if isImageFile(diffPath) {
						viewImgBtn := compactKeycap(c, pal, "image", "在图片查看器中预览", "在原生图片查看器标签页中预览此图片", true)
						if viewImgBtn.Clicked() {
							p.OpenFile(resolveFullPath(snap.workspace, diffPath))
						}
					}
				})
			case p.diffKind == diffKindMetadataOnly:
				ui.Column(c).Grow(1).FillWidth().Center().Padding(24, 16).Gap(8).Children(func() {
					if svg := theme.Icon("info"); svg != nil {
						ui.Icon(c, svg).FontSize(22).TextColor(pal.Blue)
					}
					ui.Text(c, "仅文件元数据变更").FontSize(13).FontWeight(600).TextColor(pal.Ink)
					if p.diffMetaNote != "" {
						ui.Text(c, p.diffMetaNote).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
					}
				})
			case p.diffKind == diffKindEmpty:
				ui.Column(c).Grow(1).FillWidth().Center().Padding(24, 16).Gap(8).Children(func() {
					if svg := theme.Icon("file-diff"); svg != nil {
						ui.Icon(c, svg).FontSize(22).TextColor(pal.Subtle)
					}
					ui.Text(c, "暂无文本差异").FontSize(13).TextColor(pal.Muted)
				})
			case p.diffKind == diffKindRawFallback && p.diffRawFallback != nil:
				p.diffRawFallback.SoftWrap = p.diffWrap
				p.diffRawFallback.Theme = p.editorTheme(c, pal)
				editor.View(c, p.diffRawFallback).Grow(1).FillWidth()
			case p.diffKind == diffKindPatch && p.diffState != nil:
				p.diffState.Layout = p.diffLayout
				p.diffState.Wrap = p.diffWrap
				p.diffState.Theme = p.editorTheme(c, pal)
				editor.DiffView(c, p.diffState).Grow(1).FillWidth()
			}
		})
}

func diffModeButton(c *ui.Context, pal theme.Palette, label, tooltip string, active bool) ui.Element {
	btn := ui.Box(c).
		Key("diff-mode-"+label).
		Height(20).
		Padding(0, 7).
		Center().
		Radius(5).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(label).
		Tooltip(tooltip)
	col := pal.Muted
	weight := 500
	if active {
		btn.Background(pal.CardBg).Border(1, pal.BorderStrong)
		col = pal.Orange
		weight = 650
	} else if btn.Hovered() {
		btn.Background(pal.CardHover)
		col = pal.Ink
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(weight).TextColor(col).NoWrap()
	})
	return btn
}

func (p *Panel) syncDiffState(c *ui.Context, pal theme.Palette, diffPath, rawDiff string) {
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
	if trimmed == "" {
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
			Font:            ui.Font{Family: "monospace", Size: 12.5},
			LineHeight:      1.48,
			Theme:           p.editorTheme(c, pal),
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
		Font:          ui.Font{Family: "monospace", Size: 12.5},
		LineHeight:    1.48,
		Theme:         p.editorTheme(c, pal),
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

func gitStatusBadge(status string, pal theme.Palette) (code string, fg, bg ui.Color) {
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
	default:
		return "M", pal.Amber, pal.AmberSoft
	}
}

// --- Async API loaders for Changes tab ---

func (p *Panel) fetchGitStatus(snap panelSnapshot, refresh bool, svc ui.Services) {
	reqID := p.gitStatusSeq.Add(1)
	p.setLoading(true, "")
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		gs, err := p.client.GetGitStatus(ctx, snap.workspace, snap.sessionID, snap.connectionID, refresh)
		if p.gitStatusSeq.Load() != reqID {
			return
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
		svc.Invalidate()
		if autoSelect != "" {
			p.fetchGitDiff(snap, autoSelect, svc)
		}
	}()
}

func (p *Panel) fetchGitDiff(snap panelSnapshot, filePath string, svc ui.Services) {
	reqID := p.gitDiffSeq.Add(1)
	p.mu.Lock()
	p.diffLoading = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		raw, err := p.client.GetGitDiff(ctx, snap.workspace, filePath, snap.sessionID, snap.connectionID, "")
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
		svc.Invalidate()
	}()
}
