package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// gitlabIconSVG matches plugins/official/gitlab-ci-viewer/src/icons.tsx GitlabIcon (Tabler brand-gitlab).
var gitlabIconSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 14l-9 7l-9 -7l3 -11l3 7h6l3 -7z"/></svg>`))

const (
	gitlabActivePollTTL = 10 * time.Second
	gitlabIdleTTL       = 30 * time.Second
	gitlabUnmatchedTTL  = 5 * time.Minute
	gitlabErrorBackoff  = 30 * time.Second
)

type gitlabComposerCacheEntry struct {
	ScopeKey   string
	Branch     string
	FetchedAt  time.Time
	InFlight   bool
	HasData    bool
	LastErr    bool
	Matched    bool
	HasLatest  bool
	Latest     api.GitLabPipelineSummary
	RepoLabel  string
	PillIDText string
	StatusText string
	StatusTone string // "success" | "running" | "pending" | "failed" | "manual" | "muted"
	Active     bool
	Tooltip    string
	QuoteText  string
}

func isActiveGitLabPipelineStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "pending", "created", "preparing", "waiting_for_resource", "scheduled":
		return true
	default:
		return false
	}
}

func classifyGitLabPipelineStatus(status string) (label, tone string, active bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success":
		return "通过", "success", false
	case "running":
		return "运行中", "running", true
	case "pending", "created", "preparing", "waiting_for_resource", "scheduled":
		return "排队中", "pending", true
	case "failed":
		return "失败", "failed", false
	case "canceled", "canceling":
		return "已取消", "muted", false
	case "manual":
		return "待手动", "manual", false
	case "skipped":
		return "已跳过", "muted", false
	default:
		s := strings.TrimSpace(status)
		if s == "" {
			s = "未知"
		}
		return s, "muted", false
	}
}

func formatGitLabDurationBrief(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	rounded := int(math.Round(seconds))
	if rounded < 60 {
		return fmt.Sprintf("%ds", rounded)
	}
	mins := rounded / 60
	rem := rounded % 60
	if mins < 60 {
		if rem > 0 {
			return fmt.Sprintf("%dm %ds", mins, rem)
		}
		return fmt.Sprintf("%dm", mins)
	}
	hrs := mins / 60
	remMins := mins % 60
	if remMins > 0 {
		return fmt.Sprintf("%dh %dm", hrs, remMins)
	}
	return fmt.Sprintf("%dh", hrs)
}

func buildGitLabComposerCacheEntry(scopeKey, branch string, resp api.GitLabPipelinesResponse, fetchedAt time.Time) *gitlabComposerCacheEntry {
	e := &gitlabComposerCacheEntry{
		ScopeKey:  scopeKey,
		Branch:    branch,
		FetchedAt: fetchedAt,
		HasData:   true,
		Matched:   resp.Matched,
	}
	if !resp.Matched {
		return e
	}
	repoLabel := "GitLab"
	if resp.Instance != nil && strings.TrimSpace(resp.Instance.Name) != "" {
		repoLabel = strings.TrimSpace(resp.Instance.Name)
	}
	e.RepoLabel = repoLabel

	var latest *api.GitLabPipelineSummary
	if resp.LatestPipeline != nil && resp.LatestPipeline.ID > 0 {
		latest = resp.LatestPipeline
	} else if len(resp.Pipelines) > 0 && resp.Pipelines[0].ID > 0 {
		latest = &resp.Pipelines[0]
	}
	if latest == nil {
		e.StatusText = "GitLab CI"
		e.StatusTone = "muted"
		e.Tooltip = repoLabel + " — 左键打开 GitLab CI 面板，右键引用状态到输入框"
		if branch != "" {
			e.QuoteText = fmt.Sprintf("[GitLab CI 状态] %s · 暂无流水线记录（分支 `%s`）\n", repoLabel, branch)
		} else {
			e.QuoteText = fmt.Sprintf("[GitLab CI 状态] %s · 暂无流水线记录\n", repoLabel)
		}
		return e
	}

	e.HasLatest = true
	e.Latest = *latest
	e.PillIDText = fmt.Sprintf("#%d", latest.ID)
	e.StatusText, e.StatusTone, e.Active = classifyGitLabPipelineStatus(latest.Status)

	// Build 1:1 tooltip once per fetch (zero allocs during scroll frames).
	var tip strings.Builder
	tip.WriteString(repoLabel)
	tip.WriteString(" · ")
	tip.WriteString(e.PillIDText)
	if latest.Ref != "" || latest.ShortSHA != "" {
		tip.WriteString(" (")
		tip.WriteString(latest.Ref)
		if latest.ShortSHA != "" {
			if latest.Ref != "" {
				tip.WriteString(" @ ")
			}
			tip.WriteString(latest.ShortSHA)
		}
		if latest.MatchesHead {
			tip.WriteString(" · 当前 HEAD")
		} else if latest.MatchesBranch {
			tip.WriteString(" · 分支最新")
		}
		tip.WriteByte(')')
	}
	if title := strings.TrimSpace(latest.CommitTitle); title != "" {
		tip.WriteString(" · ")
		tip.WriteString(truncateRunesEllipsis(title, 64))
	}
	tip.WriteString(" — 左键打开 GitLab CI 面板，右键引用状态到输入框")
	e.Tooltip = tip.String()

	// Build 1:1 right-click composer quote text once per fetch.
	parts := []string{
		"[GitLab CI 状态] " + repoLabel,
		"Pipeline " + e.PillIDText,
		fmt.Sprintf("%s (%s)", e.StatusText, latest.Status),
	}
	if latest.Ref != "" && latest.ShortSHA != "" {
		parts = append(parts, fmt.Sprintf("分支 `%s` @ `%s`", latest.Ref, latest.ShortSHA))
	} else if latest.Ref != "" {
		parts = append(parts, fmt.Sprintf("分支 `%s`", latest.Ref))
	}
	if dur := formatGitLabDurationBrief(latest.Duration); dur != "" {
		parts = append(parts, "耗时 "+dur)
	}
	if author := strings.TrimSpace(latest.AuthorName); author != "" {
		parts = append(parts, "提交人 "+author)
	}
	if latest.MatchesHead {
		parts = append(parts, "当前 HEAD")
	}
	var qb strings.Builder
	qb.WriteString(strings.Join(parts, " · "))
	if title := strings.TrimSpace(latest.CommitTitle); title != "" {
		qb.WriteString("\n提交：")
		qb.WriteString(title)
	}
	if webURL := strings.TrimSpace(latest.WebURL); webURL != "" {
		qb.WriteString("\n链接：")
		qb.WriteString(webURL)
	}
	qb.WriteByte('\n')
	e.QuoteText = qb.String()
	return e
}

func effectiveActualGitBranch(snap *viewSnapshot) string {
	if b := strings.TrimSpace(snap.Composer.WorktreeBranch); b != "" {
		return b
	}
	if b := strings.TrimSpace(snap.GitStatus.EffectiveBranch()); b != "" {
		return b
	}
	return strings.TrimSpace(snap.Session.WorktreeBranch)
}

func (e *gitlabComposerCacheEntry) ttl() time.Duration {
	if e == nil {
		return 0
	}
	if e.LastErr {
		return gitlabErrorBackoff
	}
	if !e.Matched {
		return gitlabUnmatchedTTL
	}
	if e.Active {
		return gitlabActivePollTTL
	}
	return gitlabIdleTTL
}

// syncComposerGitLabStatus keeps the composer's GitLab CI status pill hydrated
// per (connection, workspace) with a zero-alloc, lock-free fast path during scroll.
func (v *View) syncComposerGitLabStatus(snap *viewSnapshot, now time.Time, scrolling bool) time.Duration {
	scope := snap.GitLabScopeKey
	branch := effectiveActualGitBranch(snap)
	curVer := v.gitlabVer.Load()

	// Fast path (0 allocs, 0 locks): same scope, same branch, same cache version, and before next refresh deadline.
	if v.gitlabUIScope == scope &&
		v.gitlabUIBranch == branch &&
		v.gitlabUIVer == curVer &&
		!v.gitlabNextCheckAt.IsZero() &&
		now.Before(v.gitlabNextCheckAt) {
		if e := v.gitlabUIEntry; e != nil && e.Matched && e.Active && !scrolling {
			return v.gitlabNextCheckAt.Sub(now)
		}
		return 0
	}

	v.gitlabMu.RLock()
	entry := v.gitlabCache[scope]
	v.gitlabMu.RUnlock()

	v.gitlabUIScope = scope
	v.gitlabUIBranch = branch
	v.gitlabUIVer = curVer
	v.gitlabUIEntry = entry

	if v.client == nil {
		v.gitlabNextCheckAt = now.Add(gitlabUnmatchedTTL)
		return 0
	}

	needFetch := false
	var nextWake time.Duration
	switch {
	case entry == nil:
		needFetch = true
	case entry.InFlight:
		v.gitlabNextCheckAt = now.Add(5 * time.Second)
	case branch != "" && entry.Branch != "" && entry.Branch != branch:
		needFetch = true
	default:
		ttl := entry.ttl()
		deadline := entry.FetchedAt.Add(ttl)
		if !now.Before(deadline) {
			needFetch = true
		} else {
			v.gitlabNextCheckAt = deadline
			if entry.Matched && entry.Active {
				nextWake = deadline.Sub(now)
			}
		}
	}

	if needFetch && !scrolling {
		v.fetchComposerGitLabStatusAsync(scope, snap.Session.Workspace, snap.Session.ConnectionID, snap.Session.ID, branch, now)
		v.gitlabNextCheckAt = now.Add(5 * time.Second)
	}
	return nextWake
}

func (v *View) fetchComposerGitLabStatusAsync(scopeKey, workspace, connID, sessionID, branch string, startedAt time.Time) {
	if v.client == nil || strings.TrimSpace(workspace) == "" {
		return
	}
	v.gitlabMu.Lock()
	if v.gitlabCache == nil {
		v.gitlabCache = make(map[string]*gitlabComposerCacheEntry)
	}
	existing := v.gitlabCache[scopeKey]
	if existing != nil && existing.InFlight {
		v.gitlabMu.Unlock()
		return
	}
	if existing == nil {
		v.gitlabCache[scopeKey] = &gitlabComposerCacheEntry{
			ScopeKey:  scopeKey,
			Branch:    branch,
			FetchedAt: startedAt,
			InFlight:  true,
		}
	} else {
		cp := *existing
		cp.InFlight = true
		v.gitlabCache[scopeKey] = &cp
	}
	v.gitlabMu.Unlock()

	realStart := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := v.client.ListGitLabPipelines(ctx, api.GitLabQueryParams{
			Workspace:    workspace,
			ConnectionID: connID,
			SessionID:    sessionID,
			Limit:        5,
		})
		finishedAt := startedAt.Add(time.Since(realStart))
		var next *gitlabComposerCacheEntry
		if err != nil {
			next = &gitlabComposerCacheEntry{
				ScopeKey:  scopeKey,
				Branch:    branch,
				FetchedAt: finishedAt,
				LastErr:   true,
			}
		} else {
			next = buildGitLabComposerCacheEntry(scopeKey, branch, resp, finishedAt)
		}
		v.gitlabMu.Lock()
		if v.gitlabCache == nil {
			v.gitlabCache = make(map[string]*gitlabComposerCacheEntry)
		}
		v.gitlabCache[scopeKey] = next
		v.gitlabMu.Unlock()
		v.gitlabVer.Add(1)
		v.composerRev.Notify()
	}()
}

// currentComposerGitLabEntry returns the latest cached GitLab CI status entry for snap,
// falling back to a brief RLock read if a background fetch completed before view.go's
// gitlabSyncKey watch copied it into v.gitlabUIEntry.
func (v *View) currentComposerGitLabEntry(snap *viewSnapshot) *gitlabComposerCacheEntry {
	if v == nil || snap == nil || !snap.HasSession || !snap.GitLabEnabled || snap.GitLabScopeKey == "" {
		return nil
	}
	if v.gitlabUIEntry != nil && v.gitlabUIScope == snap.GitLabScopeKey && v.gitlabUIVer == v.gitlabVer.Load() {
		return v.gitlabUIEntry
	}
	v.gitlabMu.RLock()
	entry := v.gitlabCache[snap.GitLabScopeKey]
	v.gitlabMu.RUnlock()
	return entry
}

func (v *View) composerEffectiveWidth(c *ui.Context, snap *viewSnapshot) float32 {
	lay := v.layoutMetrics(c, snap)
	effW := lay.ReadingW
	if v.composerEl.Valid() {
		if sz := v.composerEl.Size().Get(); sz.Width > 0 {
			effW = sz.Width
		} else if cb := v.composerEl.Bounds(); cb.W > 0 {
			effW = cb.W
		}
	}
	return effW
}

// renderComposerHost mounts the 1:1 Braun ET66 Composer centered inside theme.ReadingWidth(availW):
//   - Outer wrapper & composer card (.Ref(&v.composerEl)) mount ONCE; TextAreaBase(v.inputSig) mounts ONCE
//     so typing, attachments, GoalMode, queued commands, or popover toggles never unmount the editor or break IME.
//   - Row 1: Orchestration bar (git branch/worktree, GitLab CI status pill, 技能, N 会话, right-aligned Git diff summary)
//   - Goal Mode objective strip (ui.Show + persistent ui.TextInput(v.goalObjectiveSig))
//   - Row 2 / Row 2.5: Attachments & quoted session reference chips (fine-grained ui.Dynamic)
//   - Row 3: Multi-line TextAreaBase ("随心输入，可粘贴图片", Enter sends / Shift+Enter newline, Ctrl+V media paste)
//   - Row 4: Bottom toolbar (Left: +, DraftShelfControl, shield approval, multi-review; Right: telemetry, Model, Effort, Mic, 发送/停止/排队)
func (v *View) renderComposerHost(c *ui.Context) {
	outer := ui.Row().Key("chat-composer-outer").
		Style(
			style.Width(style.Percent(100)),
			style.Justify(style.Center),
			style.Background(theme.ColorCanvasBg),
			style.NoShrink(true),
			style.Dynamic(func() style.Attr {
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				_ = v.store.DarkSig().Get()
				_ = v.store.ActiveSessionSig().Get()
				_ = v.store.NoosphereSig().Get()
				snap := v.snapshotPtr()
				lay := v.layoutMetrics(c, snap)
				padLeft := lay.Gutter/2 + lay.OptPadLeft
				padRight := lay.Gutter/2 + lay.OptPadRight
				return style.Padding(4, padRight, 16, padLeft)
			}),
		)

	outer.Children(func() {
		ui.Column().Key("chat-composer-stack").
			Style(style.Width(style.Percent(100)), style.MaxWidth(theme.MaxReadingWidth), style.Gap(8)).
			Children(func() {
				// [CHAT-P1-17 + P1-22] Pre-composer gates & notices: Archived banner, Agent Connection Notice,
				// Readonly SessionComposerGate, and Gateway/Quota/Auth Smart Diagnostic Card.
				ui.Dynamic(func() {
					_ = v.store.ActiveSessionSig().Get()
					_ = v.store.SessionsSig().Get()
					_ = v.store.ComposerSig().Get()
					_ = v.store.MessagesSig().Get()
					_ = v.store.PluginsSig().Get()
					dark := v.store.DarkSig().Get()
					v.composerRev.Track()
					v.localRev.Track()
					snap := v.snapshotPtr()
					v.renderComposerGatesAndNotices(theme.For(dark), snap)
				})

				// Queued / failed messages strip right above composer (1:1 with ChatComposer.tsx pending outbox)
				ui.Dynamic(func() {
					_ = v.store.MessagesSig().Get()
					_ = v.store.TasksSig().Get()
					_ = v.store.ActiveSessionSig().Get()
					dark := v.store.DarkSig().Get()
					v.localRev.Track()
					snap := v.snapshotPtr()
					if len(snap.Commands) == 0 {
						return
					}
					v.renderQueuedCommandsStrip(theme.For(dark), snap)
				})

				chassisBg := style.LightDark(style.Hex("#F1F0EB"), style.Hex("#1A1C21"))
				chassisShadow := style.LightDark(style.RGBA(15, 23, 42, 0.07), style.RGBA(0, 0, 0, 0.35))

				card := ui.Column().Key("chat-composer-card").
					Ref(&v.composerEl).
					Label("聊天输入框")

				// Native drag-and-drop: files (desktop/WASM) AND dragged Sidebar sessions!
				v.wireElementFileDrop(card, v.composerDragOverSig)
				v.wireElementSessionDrop(card, v.sessionDragOverSig, v.sessionDragPayloadSig)

				card.Children(func() {
					// Row 1: Orchestration bar
					v.renderComposerRow1Host(c)

					// Optional inline Goal Mode objective strip when GoalMode is active
					ui.Show(func() bool {
						_ = v.store.ComposerSig().Get()
						return v.snapshotPtr().Composer.GoalMode
					}, func() {
						v.renderGoalObjectiveStrip()
					})

					// [CHAT-P1-21] Data-driven active Goal Manager pill (Pause / Resume / Edit / Cancel)
					ui.Dynamic(func() {
						_ = v.store.TasksSig().Get()
						_ = v.store.ActiveSessionSig().Get()
						_ = v.store.ComposerSig().Get()
						dark := v.store.DarkSig().Get()
						v.composerRev.Track()
						v.localRev.Track()
						v.renderActiveGoalManagerPill(theme.For(dark), v.snapshotPtr())
					})

					// Row 2: Attachments strip (strictly hidden when empty)
					ui.Dynamic(func() {
						_ = v.store.ComposerSig().Get()
						dark := v.store.DarkSig().Get()
						v.localRev.Track()
						snap := v.snapshotPtr()
						if len(snap.Composer.Attachments) == 0 {
							return
						}
						v.renderComposerAttachments(theme.For(dark), snap)
					})

					// Row 2.5: Quoted session reference chips (1:1 ChatComposer.tsx composer-session-refs)
					ui.Dynamic(func() {
						_ = v.store.ComposerSig().Get()
						dark := v.store.DarkSig().Get()
						v.localRev.Track()
						snap := v.snapshotPtr()
						if len(snap.Composer.SessionRefs) == 0 {
							return
						}
						v.renderComposerSessionRefs(theme.For(dark), snap)
					})

					// Row 3: Multi-line input (mounted ONCE; never rebuilt on ComposerSig mutations!)
					v.renderComposerInput()

					// Row 4: Bottom toolbar
					v.renderComposerRow4Host(c)

					// Subtle dashed dropzone overlay while dragging files or sessions over composer
					ui.Show(func() bool {
						sOver := v.sessionDragOverSig.Get()
						fOver := v.composerDragOverSig.Get()
						_ = v.composerRev.Get()
						_ = v.store.SidebarSig().Get()
						return sOver || fOver || v.store.ActiveSessionDrag() != nil
					}, func() {
						ui.Dynamic(func() {
							p := theme.For(v.store.DarkSig().Get())
							sessionOver := v.sessionDragOverSig.Get()
							draggedSess := v.sessionDragPayloadSig.Get()
							fileOver := v.composerDragOverSig.Get()
							_ = v.composerRev.Get()
							_ = v.store.SidebarSig().Get()
							activeSessionDrag := v.store.ActiveSessionDrag()

							if sessionOver {
								v.renderComposerSessionDropOverlay(p, draggedSess)
								return
							}
							if activeSessionDrag != nil {
								title := strings.TrimSpace(activeSessionDrag.Title)
								if title == "" {
									title = "未命名会话"
								}
								ui.Row().Key("chat-composer-session-drag-hint").
									Style(
										style.Position(style.Absolute),
										style.Top(6),
										style.Right(12),
										style.Padding(3, 9),
										style.Gap(5),
										style.Radius(99),
										style.Background(p.OrangeSoft),
										style.BorderWidth(1),
										style.BorderColor(p.Orange),
										style.Align(style.Center),
									).
									Children(func() {
										svgIcon("chat", 11.5, p.Orange)
										ui.Text("拖入此处引用会话："+title).
											Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true), style.MaxWidth(240), style.Ellipsis("…"))
									})
								return
							}
							if fileOver {
								v.renderComposerDropOverlay(p)
							}
						})
					})
				})

				// Attach card style after children so v.composerInputEl is already valid when
				// style.Dynamic subscribes to v.isComposerInputFocused().
				card.Style(
					style.Width(style.Percent(100)),
					style.Radius(16),
					style.Background(chassisBg),
					style.Gap(7),
					style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: -4, Color: chassisShadow}),
					style.Dynamic(func() style.Attr {
						dark := v.store.DarkSig().Get()
						_ = v.store.SidecarSig().Get()
						_ = v.store.SidebarSig().Get()
						_ = v.composerRev.Get()
						dragOver := v.composerDragOverSig.Get()
						sessDragOver := v.sessionDragOverSig.Get()
						focused := v.isComposerInputFocused()
						snap := v.snapshotPtr()
						lay := v.layoutMetrics(c, snap)
						p := theme.For(dark)

						cardPadX := float32(12)
						if lay.ReadingW > 0 && lay.ReadingW < 720 {
							cardPadX = 10
						}
						borderW := float32(1)
						borderCol := p.BorderStrong
						borderStyle := style.Solid
						switch {
						case dragOver || sessDragOver:
							borderW = 2
							borderCol = p.Orange
							borderStyle = style.Dashed
						case v.store.ActiveSessionDrag() != nil:
							borderW = 1.5
							borderCol = p.Orange.Alpha(0.75)
							borderStyle = style.Dashed
						case focused:
							borderW = 1
							borderCol = p.BorderStrong
						}
						return style.Of(
							style.Padding(9, cardPadX, 10, cardPadX),
							style.BorderWidth(borderW),
							style.BorderColor(borderCol),
							style.BorderStyle(borderStyle),
						)
					}),
				)
			})
	})
}

func (v *View) renderQueuedCommandsStrip(p theme.Palette, snap *viewSnapshot) {
	isBusy := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"
	ui.Column().Key("chat-composer-queue").Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
		for _, cmd := range snap.Commands {
			cmd := cmd
			isFailed := cmd.State == "failed"
			borderCol := p.Border
			tagBg := p.AmberSoft
			tagFg := p.Amber
			tagLabel := "排队中"
			if isFailed {
				borderCol = p.Red
				tagBg = p.RedSoft
				tagFg = p.Red
				tagLabel = "发送失败"
			}
			preview := strings.TrimSpace(cmd.Text)
			if preview == "" {
				preview = "附件消息"
			}

			rawErr := strings.TrimSpace(cmd.Error)
			friendlyErr := ""
			if isFailed && rawErr != "" {
				friendlyErr = friendlyCommandError(rawErr)
			}

			row := ui.Row().Key("queued-cmd-"+cmd.ID).
				Style(style.Width(style.Percent(100)), style.Padding(7, 11), style.Gap(8), style.Align(style.Center), style.Radius(10), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(borderCol))
			if isFailed && rawErr != "" {
				row.Tooltip(rawErr)
			}
			row.Children(func() {
				ui.Box().Style(style.Padding(2, 7), style.Radius(99), style.Background(tagBg), style.NoShrink(true)).Children(func() {
					ui.Text(tagLabel).Style(style.FontSize(11), style.FontWeight(700), style.TextColor(tagFg), style.SingleLine(true))
				})

				if friendlyErr != "" {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(preview).
							Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
						ui.Text("原因："+friendlyErr).
							Style(style.FontSize(11), style.TextColor(p.Red), style.SingleLine(true), style.Ellipsis("…"))
					})
				} else {
					ui.Text(preview).
						Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				}

				if len(cmd.Attachments) > 0 {
					ui.Box().Style(style.Padding(2, 6), style.Radius(99), style.Background(p.WellBg), style.NoShrink(true)).Children(func() {
						ui.Textf("%d 个附件", len(cmd.Attachments)).Style(style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true))
					})
				}

				sendLabel := "立即发送"
				if isFailed {
					sendLabel = "重试"
				} else if isBusy {
					sendLabel = "立即引导"
				}
				sendNow := ui.Row().
					Style(style.Height(25), style.Padding(0, 9), style.Radius(7), style.Background(p.BlueSoft), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
					Label(sendLabel)
				sendNow.Children(func() {
					ui.Text(sendLabel).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Blue), style.SingleLine(true))
				})
				sendNow.OnClick(func() {
					v.sendQueuedCommand(snap, cmd)
				})

				editBtn := ui.Row().
					Style(
						style.Height(25),
						style.Padding(0, 8),
						style.Radius(7),
						style.Align(style.Center),
						style.Hover(style.Background(p.CardHover)),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Label("编辑排队消息")
				editBtn.Children(func() {
					ui.Text("编辑").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
				})
				editBtn.OnClick(func() {
					v.editQueuedCommand(snap, cmd)
				})

				delBtn := ui.Row().
					Style(
						style.Height(25),
						style.Padding(0, 8),
						style.Radius(7),
						style.Align(style.Center),
						style.Hover(style.Background(p.RedSoft)),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Label("删除排队消息")
				delBtn.Children(func() {
					ui.Text("删除").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Red), style.SingleLine(true))
				})
				delBtn.OnClick(func() {
					v.deleteQueuedCommand(snap, cmd)
				})
			})
		}
	})
}

func friendlyCommandError(raw string) string {
	msg := strings.TrimSpace(raw)
	if msg == "" {
		return ""
	}
	// Unwrap HTTP JSON envelopes like `HTTP 500: {"detail":"..."}` or `{"error":"..."}`.
	if idx := strings.IndexByte(msg, '{'); idx >= 0 {
		var envelope struct {
			Detail  string `json:"detail"`
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(msg[idx:]), &envelope) == nil {
			for _, candidate := range []string{envelope.Detail, envelope.Error, envelope.Message} {
				if trimmed := strings.TrimSpace(candidate); trimmed != "" {
					msg = trimmed
					break
				}
			}
		}
	}
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "previous input is unconfirmed"):
		return "上一条消息状态未确认，请先刷新会话或稍后重试"
	case strings.Contains(lower, "turn is already running") || strings.Contains(lower, "already in progress") || strings.Contains(lower, "requires an idle session"):
		return "当前会话正在执行中，请等待完成或改为排队/引导发送"
	case strings.Contains(lower, "not owned by this runtime") || strings.Contains(lower, "session not found") || strings.Contains(lower, "not attached"):
		return "会话连接已断开，请刷新或重新打开会话后重试"
	case strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout"):
		return "发送超时，请检查会话状态后重试"
	case strings.Contains(lower, "outside allowed") || strings.Contains(lower, "stage attachment") || strings.Contains(lower, "attachment"):
		return "附件暂存失败：" + msg
	default:
		return msg
	}
}

func composerRow1Spacing(effW float32) (compact, narrowCard bool, rowGap, padX, innerGap, branchMaxW float32) {
	compact = effW > 0 && effW < 720
	narrowCard = effW > 0 && effW < 480
	rowGap = 6
	padX = 9
	innerGap = 5
	branchMaxW = 150
	if narrowCard {
		rowGap = 3
		padX = 5
		innerGap = 3
		branchMaxW = 68
	} else if compact {
		rowGap = 4
		padX = 6
		innerGap = 4
		branchMaxW = 86
	}
	return
}

func (v *View) renderComposerRow1Host(c *ui.Context) {
	ui.Row().Key("chat-composer-row1").
		Style(
			style.Width(style.Percent(100)),
			style.Align(style.Center),
			style.Padding(0, 2, 1, 2),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				effW := v.composerEffectiveWidth(c, v.snapshotPtr())
				_, _, rowGap, _, _, _ := composerRow1Spacing(effW)
				return style.Gap(rowGap)
			}),
		).
		Children(func() {
			// 1. Git branch / worktree selector (only shown when a real branch or worktree exists;
			//    never hardcodes fake "master" fallback for non-Git or unloaded workspaces, CHAT-P2-03!)
			ui.Show(func() bool {
				_ = v.store.ActiveSessionSig().Get()
				_ = v.store.SidecarSig().Get()
				_ = v.store.ComposerSig().Get()
				snap := v.snapshotPtr()
				return effectiveActualGitBranch(snap) != "" || len(snap.Worktrees) > 0
			}, func() {
				wtBtn := ui.Row().
					Ref(&v.worktreeBtnEl).
					Label("切换分支或工作树").
					Style(
						style.Height(26),
						style.Align(style.Center),
						style.Radius(8),
						style.BorderWidth(1),
						style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorBorderStrong)),
						style.Pressed(style.Background(theme.ColorCardActive)),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Dynamic(func() style.Attr {
							_ = v.store.ComposerSig().Get()
							_ = v.store.SidecarSig().Get()
							_ = v.store.SidebarSig().Get()
							p := theme.For(v.store.DarkSig().Get())
							snap := v.snapshotPtr()
							effW := v.composerEffectiveWidth(c, snap)
							_, _, _, padX, innerGap, _ := composerRow1Spacing(effW)
							bg := p.CardBg
							border := p.Border
							if snap.Composer.ActivePopover == "worktree" {
								bg = p.CardActive
								border = p.BorderStrong
							}
							return style.Of(
								style.Padding(0, padX),
								style.Gap(innerGap),
								style.Background(bg),
								style.BorderColor(border),
							)
						}),
					)
				wtBtn.Children(func() {
					ui.Dynamic(func() {
						_ = v.store.ActiveSessionSig().Get()
						_ = v.store.SidecarSig().Get()
						_ = v.store.ComposerSig().Get()
						p := theme.For(v.store.DarkSig().Get())
						v.composerRev.Track()
						snap := v.snapshotPtr()
						effW := v.composerEffectiveWidth(c, snap)
						_, _, _, _, _, branchMaxW := composerRow1Spacing(effW)

						branch := effectiveActualGitBranch(snap)
						if branch == "" {
							branch = "HEAD (分离)"
						}
						skeuoOrSVGIcon("git-branch", "git-branch", 15, p.Muted)
						ui.Text(branch).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.MaxWidth(branchMaxW), style.Ellipsis("…"))
						svgIcon("chevron-down", 11.5, p.Subtle)
					})
				})
				wtBtn.OnClick(func() {
					snap := v.snapshotPtr()
					v.togglePopover("worktree")
					if snap.HasSession && snap.Session.Workspace != "" {
						go v.fetchWorktreesAsync(snap.Session)
					}
				})
			})

			// 2. GitLab CI pipeline status pill (1:1 WebView GitStatusBar ComposerStatusBarSlots;
			//    hidden when gitlab-ci-viewer plugin is disabled or workspace has no matched GitLab remote).
			ui.Dynamic(func() {
				_ = v.store.ActiveSessionSig().Get()
				_ = v.store.SidecarSig().Get()
				_ = v.store.PluginsSig().Get()
				_ = v.store.MessagesSig().Get()
				_ = v.store.ComposerSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.composerRev.Track()
				snap := v.snapshotPtr()
				if !snap.GitLabEnabled {
					return
				}
				gl := v.currentComposerGitLabEntry(snap)
				if gl == nil || !gl.Matched {
					return
				}
				effW := v.composerEffectiveWidth(c, snap)
				compact, _, _, padX, innerGap, _ := composerRow1Spacing(effW)
				v.renderComposerGitLabPill(p, gl, compact, padX, innerGap)
			})

			// 3. "技能" button -> Picker.OpenSkillPicker (directly beside branch/CI pills!)
			skillBtn := ui.Row().
				Label("技能").
				Tooltip("技能").
				Style(
					style.Height(26),
					style.Align(style.Center),
					style.Radius(8),
					style.BorderWidth(1),
					style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorBorderStrong)),
					style.Pressed(style.Background(theme.ColorCardActive)),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.Dynamic(func() style.Attr {
						_ = v.store.ComposerSig().Get()
						_ = v.store.SidecarSig().Get()
						_ = v.store.SidebarSig().Get()
						p := theme.For(v.store.DarkSig().Get())
						snap := v.snapshotPtr()
						effW := v.composerEffectiveWidth(c, snap)
						_, _, _, padX, innerGap, _ := composerRow1Spacing(effW)
						bg := p.CardBg
						border := p.Border
						if snap.PickerOpen && snap.PickerMode == state.PickerSkill {
							bg = p.CardActive
							border = p.BorderStrong
						}
						return style.Of(
							style.Padding(0, padX),
							style.Gap(innerGap),
							style.Background(bg),
							style.BorderColor(border),
						)
					}),
				)
			skillBtn.Children(func() {
				ui.Dynamic(func() {
					_ = v.store.ComposerSig().Get()
					p := theme.For(v.store.DarkSig().Get())
					v.composerRev.Track()
					snap := v.snapshotPtr()
					effW := v.composerEffectiveWidth(c, snap)
					_, narrowCard, _, _, _, _ := composerRow1Spacing(effW)

					skillActive := snap.PickerOpen && snap.PickerMode == state.PickerSkill
					skillCol := p.Ink
					if skillActive {
						skillCol = p.Orange
					}
					skeuoOrSVGIcon("lightning", "lightning", 15, p.Orange)
					if !narrowCard {
						ui.Text("技能").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(skillCol), style.SingleLine(true))
					}
				})
			})
			skillBtn.OnClick(func() {
				sources := v.pickerSources()
				v.store.Update(func(st *state.State) {
					st.Composer.ActivePopover = ""
					if st.Drafts != nil {
						st.Drafts.ClosePopover()
					}
					if st.Picker.Open && st.Picker.Mode == state.PickerSkill {
						st.Picker.Close()
					} else {
						st.Picker.OpenSkillPicker(sources, "")
					}
				})
			})

			// 4. "N 会话 ▾" sibling sessions quick switcher (mounted once so v.siblingsBtnEl stays stable!)
			sibBtn := ui.Row().
				Ref(&v.siblingsBtnEl).
				Label("切换同项目会话").
				Style(
					style.Height(26),
					style.Align(style.Center),
					style.Radius(8),
					style.BorderWidth(1),
					style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorBorderStrong)),
					style.Pressed(style.Background(theme.ColorCardActive)),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.Dynamic(func() style.Attr {
						_ = v.store.ComposerSig().Get()
						_ = v.store.SidecarSig().Get()
						_ = v.store.SidebarSig().Get()
						p := theme.For(v.store.DarkSig().Get())
						snap := v.snapshotPtr()
						effW := v.composerEffectiveWidth(c, snap)
						_, _, _, padX, innerGap, _ := composerRow1Spacing(effW)
						bg := p.CardBg
						border := p.Border
						if snap.Composer.ActivePopover == "siblings" {
							bg = p.CardActive
							border = p.BorderStrong
						}
						return style.Of(
							style.Padding(0, padX),
							style.Gap(innerGap),
							style.Background(bg),
							style.BorderColor(border),
						)
					}),
				)
			sibBtn.Children(func() {
				ui.Dynamic(func() {
					_ = v.store.ActiveSessionSig().Get()
					_ = v.store.SessionsSig().Get()
					p := theme.For(v.store.DarkSig().Get())
					v.composerRev.Track()
					snap := v.snapshotPtr()
					effW := v.composerEffectiveWidth(c, snap)
					v.ensureComposerFormattedStrings(snap, effW)

					svgIcon("layers", 13, p.Muted)
					ui.Text(v.composerFmtSibText).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
					svgIcon("chevron-down", 11.5, p.Subtle)
				})
			})
			sibBtn.OnClick(func() {
				v.togglePopover("siblings")
			})

			ui.Spacer()

			// 5. Right-aligned clean Git diff summary ("668 个文件变更 +16609 -2270") -> opens Sidecar Changes tab
			ui.Dynamic(func() {
				_ = v.store.ActiveSessionSig().Get()
				_ = v.store.SidecarSig().Get()
				_ = v.store.PluginsSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.composerRev.Track()
				snap := v.snapshotPtr()
				effW := v.composerEffectiveWidth(c, snap)
				_, narrowCard, _, _, _, _ := composerRow1Spacing(effW)
				v.ensureComposerFormattedStrings(snap, effW)

				changed := snap.GitStatus.ChangedFiles
				if changed == 0 && len(snap.GitStatus.Files) > 0 {
					changed = len(snap.GitStatus.Files)
				}
				if !snap.GitDiffEnabled || (narrowCard && changed == 0) {
					return
				}
				diffBtn := ui.Row().
					Style(
						style.Height(26),
						style.Padding(0, 6),
						style.Gap(6),
						style.Align(style.Center),
						style.Radius(7),
						style.Hover(style.Background(p.CardHover)),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Tooltip("点击在侧边栏查看工作区修改文件与 Diff")

				diffBtn.Children(func() {
					veryNarrow := effW > 0 && effW < 600
					if changed > 0 {
						ui.Text(v.composerFmtChgText).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(p.Muted), style.SingleLine(true))
						if !veryNarrow && (snap.GitStatus.Insertions > 0 || snap.GitStatus.Deletions > 0) {
							ui.Text(v.composerFmtInsText).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Emerald), style.SingleLine(true))
							ui.Text(v.composerFmtDelText).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Red), style.SingleLine(true))
						}
					} else {
						ui.Text("0 个文件变更").Style(style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true))
					}
				})
				diffBtn.OnClick(func() {
					v.openSidecar(state.SidecarChanges)
				})
			})
		})
}

func (v *View) renderComposerGitLabPill(p theme.Palette, gl *gitlabComposerCacheEntry, compact bool, padX, innerGap float32) {
	borderCol := p.Border
	dotCol := p.Subtle
	txtCol := p.Ink
	switch gl.StatusTone {
	case "success":
		dotCol = p.Emerald
	case "running":
		dotCol = p.Blue
		borderCol = p.Blue.Alpha(0.45)
	case "pending":
		dotCol = p.Amber
		borderCol = p.Amber.Alpha(0.45)
	case "failed":
		dotCol = p.Red
		borderCol = p.Red.Alpha(0.45)
		txtCol = p.Red
	case "manual":
		dotCol = style.Hex("#5C7CFA")
	}

	pill := ui.Row().Key("composer-gitlab-pill").
		Style(
			style.Height(26),
			style.Padding(0, padX),
			style.Gap(innerGap),
			style.Align(style.Center),
			style.Radius(8),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(borderCol),
			style.Hover(style.Background(p.CardHover)),
			style.Cursor(style.CursorPointer),
			style.NoShrink(true),
		).
		Tooltip(gl.Tooltip).
		Label("查看 GitLab CI 流水线")

	pill.Children(func() {
		ui.Icon(gitlabIconSVG).Style(style.Width(13), style.Height(13), style.TextColor(style.Hex("#E24329")), style.NoShrink(true))
		if gl.HasLatest {
			theme.StatusDot(dotCol, 7)
			if !compact && gl.PillIDText != "" {
				ui.Text(gl.PillIDText).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
			}
			ui.Text(gl.StatusText).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(txtCol), style.SingleLine(true))
		} else {
			ui.Text("GitLab CI").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
		}
	})
	pill.OnClick(func() {
		v.openSidecar(sidecarTabGitLab)
	})
	quoteText := gl.QuoteText
	pill.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind != ui.PointerPress || ev.Button != 1 || quoteText == "" {
			return
		}
		var next string
		v.store.Update(func(st *state.State) {
			if strings.TrimSpace(st.Composer.Input) == "" {
				st.Composer.Input = quoteText
			} else {
				st.Composer.Input = strings.TrimRight(st.Composer.Input, "\n") + "\n\n" + quoteText
			}
			next = st.Composer.Input
		})
		v.setComposerInputText(next)
		v.focusComposerInput()
		v.store.PushToast("已引用 GitLab CI 状态到输入框", state.ToastInfo, 2*time.Second)
	})
}

func (v *View) renderGoalObjectiveStrip() {
	ap := theme.Adaptive()
	applyGoal := func() {
		obj := strings.TrimSpace(v.goalObjectiveSig.Peek())
		if obj == "" {
			return
		}
		snap := v.snapshotPtr()
		v.store.Update(func(st *state.State) {
			st.Composer.GoalObjective = obj
		})
		v.store.PushToast("已设定目标模式："+obj, state.ToastSuccess, 3*time.Second)
		if v.client != nil && snap.HasSession {
			go func(sid, aid, o string) {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if err := v.client.SetSessionGoal(ctx, sid, aid, o); err != nil {
					v.store.PushToast("目标同步失败："+err.Error(), state.ToastWarning, 3*time.Second)
					v.composerRev.Notify()
				}
			}(snap.Session.ID, snap.Session.AgentID, obj)
		}
	}

	ui.Row().Key("chat-composer-goal").
		Style(style.Width(style.Percent(100)), style.Padding(5, 9), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(ap.OrangeSoft), style.BorderWidth(1), style.BorderColor(ap.Orange)).
		Children(func() {
			skeuoOrSVGIcon("target", "target", 15, ap.Orange)
			ui.TextInput(v.goalObjectiveSig).
				Placeholder("输入长期自主推进目标，按 Enter 启用…").
				OnSubmit(applyGoal).
				Style(style.Grow(1), style.Height(26), style.FontSize(12))
			applyBtn := theme.Keycap(ap, true, 26, func() {
				ui.Text("设定目标").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(ap.Orange), style.SingleLine(true))
			})
			applyBtn.OnClick(applyGoal)
		})
}

func (v *View) renderComposerAttachments(p theme.Palette, snap *viewSnapshot) {
	var gallery []state.LightboxImage
	imgIdxByKey := make(map[string]int)
	for _, ca := range snap.Composer.Attachments {
		if ca.Attachment.IsImage() {
			imgIdxByKey[ca.Key] = len(gallery)
			resolved := ca.Attachment.URL
			if v.client != nil && resolved != "" {
				resolved = v.client.ResolveURL(resolved)
			}
			gallery = append(gallery, state.LightboxImage{
				URL:     resolved,
				Name:    ca.Attachment.Name,
				Caption: ca.Attachment.Name,
				Bytes:   ca.RawBytes,
			})
		}
	}

	ui.Row().Key("chat-composer-attachments").Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(7), style.Padding(2, 0)).Children(func() {
		for _, ca := range snap.Composer.Attachments {
			ca := ca
			isImg := ca.Attachment.IsImage()
			card := ui.Row().Key("att-card-"+ca.Key).
				Style(style.Height(44), style.Padding(4, 8, 4, 5), style.Gap(7), style.Align(style.Center), style.Radius(9), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border))

			card.Children(func() {
				// Thumbnail or file icon (clicking image opens Lightbox!)
				previewAttrs := []style.Attr{
					style.Width(34),
					style.Height(34),
					style.Radius(6),
					style.Background(p.WellBg),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Overflow(style.Clip),
				}
				if isImg {
					previewAttrs = append(previewAttrs, style.Cursor(style.CursorPointer))
				}
				preview := ui.Box().Style(previewAttrs...)
				preview.Children(func() {
					if isImg {
						if bmp := v.getOrFetchBitmap(ca.Key, ca.Attachment.URL, ca.RawBytes); bmp != nil {
							ui.Image(bmp).Style(style.Width(34), style.Height(34))
						} else {
							svgIcon("image", 16, p.Orange)
						}
					} else {
						svgIcon("file", 16, p.Muted)
					}
				})
				if isImg {
					imgIdx := imgIdxByKey[ca.Key]
					preview.OnClick(func() {
						v.openLightbox(gallery, imgIdx)
					})
				}

				ui.Column().Style(style.Gap(1), style.MaxWidth(150)).Children(func() {
					ui.Text(ca.Attachment.Name).
						Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
					sz := ca.Attachment.Size
					if sz == 0 {
						sz = int64(len(ca.RawBytes))
					}
					ui.Text(formatByteSize(sz)).
						Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
				})

				rm := ui.Box().
					Style(
						style.Width(20),
						style.Height(20),
						style.Radius(99),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Hover(style.Background(p.RedSoft)),
						style.Cursor(style.CursorPointer),
					).
					Label("移除附件 " + ca.Attachment.Name)
				rm.Children(func() {
					svgIcon("x", 12, p.Muted)
				})
				rm.OnClick(func() {
					v.store.Update(func(st *state.State) {
						next := make([]state.ComposerAttachment, 0, len(st.Composer.Attachments))
						for _, cur := range st.Composer.Attachments {
							if cur.Key != ca.Key {
								next = append(next, cur)
							}
						}
						st.Composer.Attachments = next
					})
				})
			})
		}
	})
}

func (v *View) renderComposerSessionRefs(p theme.Palette, snap *viewSnapshot) {
	ui.Row().Key("chat-composer-session-refs").
		Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Padding(2, 0)).
		Label("引用的会话").
		Children(func() {
			for _, ref := range snap.Composer.SessionRefs {
				ref := ref
				title := strings.TrimSpace(ref.Title)
				if title == "" {
					title = "未命名会话"
				}
				agentKind := ref.AgentID
				if ag, ok := snap.Agents[ref.AgentID]; ok && ag.Kind != "" {
					agentKind = ag.Kind
				}
				chip := ui.Row().Key("sess-ref-"+ref.Key).
					Style(style.Height(26), style.Padding(0, 6, 0, 8), style.Gap(5), style.Align(style.Center), style.Radius(99), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.35))).
					Tooltip("引用会话：" + title + " (" + ref.Key + ")")
				chip.Children(func() {
					if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(13), style.Height(13), style.NoShrink(true))
					} else {
						svgIcon("chat", 12, p.Orange)
					}
					ui.Text(title).
						Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.MaxWidth(200), style.Ellipsis("…"))
					rm := ui.Box().Key("sess-ref-rm-"+ref.Key).
						Style(
							style.Width(16),
							style.Height(16),
							style.Radius(99),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Hover(style.Background(p.RedSoft)),
							style.Cursor(style.CursorPointer),
						).
						Label("移除引用 " + title).
						Tooltip("移除引用")
					rm.Children(func() {
						svgIcon("x", 10, p.Muted)
					})
					rm.OnClick(func() {
						v.store.RemoveComposerSessionRef(ref.Key)
					})
				})
			}
		})
}

func (v *View) renderComposerInput() {
	well := ui.Box().Key("chat-composer-input-well")
	well.Children(func() {
		ta := ui.TextAreaBase(v.inputSig).
			Placeholder("随心输入，可粘贴图片")

		// Intercept Enter (send), Shift+Enter (newline), Picker arrows/Enter/Tab/Esc, and Ctrl/Cmd+V image paste.
		ta.OnTextKey(func(k ui.TextKey) bool {
			// 1. Slash / Mention / Skill picker keyboard nav
			var pickerOpen bool
			v.store.Read(func(st *state.State) {
				pickerOpen = st.Picker != nil && st.Picker.Open && len(st.Picker.Items) > 0
			})
			if pickerOpen {
				var keyName string
				switch k.Key {
				case ui.KeyUp:
					keyName = "up"
				case ui.KeyDown:
					keyName = "down"
				case ui.KeyEnter:
					keyName = "enter"
				case ui.KeyTab:
					keyName = "tab"
				case ui.KeyEscape:
					keyName = "esc"
				}
				if keyName != "" {
					var next string
					var handled bool
					v.store.Update(func(st *state.State) {
						next, handled, _ = st.Picker.HandleKey(keyName, k.Text())
						if handled && next != st.Composer.Input {
							st.Composer.Input = next
						}
					})
					if handled {
						if next != k.Text() {
							k.SetText(next)
							v.setComposerInputText(next)
						}
						v.overlaysRev.Bump()
						return true
					}
				}
			}

			// 2. Cmd/Ctrl+F opens in-session TranscriptFindBar even while focused in composer (CHAT-P1-18).
			if k.Key == ui.KeyF && (k.Mods == ui.Cmd || k.Mods == ui.Ctrl) {
				v.openTranscriptFind()
				return true
			}

			// 2b. Escape closes find bar or popovers
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				if v.findOpen {
					v.closeTranscriptFind()
					return true
				}
				var anyOpen bool
				v.store.Read(func(st *state.State) {
					anyOpen = st.Composer.ActivePopover != "" || (st.Drafts != nil && st.Drafts.IsPopoverOpen())
				})
				if anyOpen {
					v.closeAllPopovers()
					return true
				}
			}

			// 3. Cmd/Ctrl+V clipboard media paste (if clipboard holds image/files)
			if k.Key == ui.KeyV && (k.Mods == ui.Cmd || k.Mods == ui.Ctrl) {
				if v.tryPasteMediaFromClipboard() {
					v.focusComposerInput()
					return true
				}
				return false
			}

			// 4. Plain Enter submits; Shift+Enter inserts newline.
			if k.Key == ui.KeyEnter && k.Mods == 0 {
				cur := k.Text()
				v.setComposerInputText(cur)
				v.store.Update(func(st *state.State) {
					st.Composer.Input = cur
				})
				curSnap := v.snapshot()
				if strings.TrimSpace(cur) != "" || len(curSnap.Composer.Attachments) > 0 || len(curSnap.Composer.SessionRefs) > 0 {
					running := curSnap.Session.Status == "running" || curSnap.Session.Status == "waiting_approval"
					if v.submitComposer(running) {
						k.SetText("")
					}
				}
				return true
			}
			return false
		})

		// Also intercept context-menu or OS paste when clipboard has non-text media.
		ta.OnPaste(func(pastedText string) bool {
			if pastedText == "" {
				if v.tryPasteMediaFromClipboard() {
					v.focusComposerInput()
					return true
				}
			}
			return false
		})

		ta.Key("chat-composer-textarea").
			Style(
				style.Width(style.Percent(100)),
				style.MinHeight(theme.ComposerMinInputHeight),
				style.MaxHeight(theme.ComposerMaxInputHeight),
				style.Padding(4, 2),
				style.FontSize(14),
				style.LineHeight(1.55),
				style.TextColor(theme.ColorInk),
				style.PlaceholderColor(theme.ColorSubtle),
			).
			FocusRing(false)

		v.composerInputEl = ta

		// Consume pending focus requests (e.g. after file drop or quick-confirm) reactively.
		ui.Effect(func() {
			v.composerRev.Track()
			if v.pendingComposerFocus.Swap(false) {
				v.focusComposerInput()
			}
		})
	})

	wellBg := style.LightDark(theme.Light().CardBg, style.Hex("#141519"))
	well.Style(
		style.Width(style.Percent(100)),
		style.Radius(10),
		style.Background(wellBg),
		style.BorderWidth(1),
		style.Padding(3, 10),
		style.Dynamic(func() style.Attr {
			p := theme.For(v.store.DarkSig().Get())
			if v.isComposerInputFocused() {
				return style.BorderColor(p.BorderStrong)
			}
			return style.BorderColor(p.Border)
		}),
	)
}

func composerRow4Spacing(effW float32) (compact, ultraCompact, narrowCard bool, rowGap float32) {
	compact = effW > 0 && effW < 740
	ultraCompact = effW > 0 && effW < 560
	narrowCard = effW > 0 && effW < 470
	rowGap = 6
	if narrowCard {
		rowGap = 3
	} else if compact {
		rowGap = 4
	}
	return
}

func (v *View) renderComposerRow4Host(c *ui.Context) {
	ui.Row().Key("chat-composer-row4").
		Style(
			style.Width(style.Percent(100)),
			style.Align(style.Center),
			style.Padding(4, 0, 0, 0),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				effW := v.composerEffectiveWidth(c, v.snapshotPtr())
				_, _, _, rowGap := composerRow4Spacing(effW)
				return style.Gap(rowGap)
			}),
		).
		Children(func() {
			// --- LEFT CLUSTER (1:1 Screenshot 2 & ChatComposer.tsx: [+] [草稿箱] [审批盾牌] [并行审查]) ---

			// 1. "+" file attach button (mygo.Dialog.Open, respects Agent attachments capability, CHAT-P1-17)
			attachBtn := composerSubtleIconBtn(theme.Adaptive(), false, 30, func() {
				svgIcon("plus", 16, theme.ColorMuted)
			}).Tooltip("添加文件或图片").Label("添加附件")
			attachBtn.OnClick(func() {
				curSnap := v.snapshotPtr()
				if !sessionCanAttachFiles(curSnap) {
					v.store.PushToast("当前会话或智能体不支持添加附件", state.ToastWarning, 3*time.Second)
					return
				}
				go func() {
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
						Title:    "选择附件",
						Multiple: true,
					})
					if len(paths) > 0 {
						v.AttachFiles(paths)
					}
					if err != nil {
						v.store.PushToast("选择附件失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
						v.composerRev.Notify()
					}
				}()
			})

			// 2. Skeuo DraftShelfControl ("草稿箱" + optional count badge; mounted once so v.draftBtnEl stays stable!)
			//    Left-click with non-empty input -> IMMEDIATELY stashes, clears input/attachments, syncs backend, floating toast!
			//    Left-click with empty input     -> toggles Draft Shelf popover above composer!
			//    Right-click anytime             -> toggles Draft Shelf popover above composer!
			draftBtn := ui.Row().
				Ref(&v.draftBtnEl).
				Label("草稿箱").
				Tooltip(func() string {
					_ = v.store.ComposerSig().Get()
					snap := v.snapshotPtr()
					if strings.TrimSpace(snap.Composer.Input) != "" || len(snap.Composer.Attachments) > 0 || len(snap.Composer.SessionRefs) > 0 {
						return "左键一键暂存当前内容，右键打开草稿箱"
					}
					return "打开项目草稿箱"
				}).
				Style(
					style.MinWidth(30),
					style.Height(30),
					style.Padding(0, 5),
					style.Gap(3),
					style.Justify(style.Center),
					style.Align(style.Center),
					style.Radius(8),
					style.BorderWidth(1),
					style.Hover(style.Background(theme.ColorCardBg), style.BorderColor(theme.ColorBorder)),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.Dynamic(func() style.Attr {
						_ = v.store.DraftsSig().Get()
						_ = v.store.ComposerSig().Get()
						p := theme.For(v.store.DarkSig().Get())
						snap := v.snapshotPtr()
						if snap.DraftOpen || snap.Composer.ActivePopover == "draft" {
							return style.Of(style.Background(p.CardBg), style.BorderColor(p.BorderStrong))
						}
						return style.Of(style.Background(style.Transparent), style.BorderColor(style.Transparent))
					}),
				)
			draftBtn.Children(func() {
				ui.Dynamic(func() {
					_ = v.store.DraftsSig().Get()
					_ = v.store.ComposerSig().Get()
					_ = v.store.ActiveSessionSig().Get()
					p := theme.For(v.store.DarkSig().Get())
					v.composerRev.Track()
					snap := v.snapshotPtr()
					effW := v.composerEffectiveWidth(c, snap)
					v.ensureComposerFormattedStrings(snap, effW)

					draftCount := len(snap.Drafts)
					draftIcon := "draft-shelf"
					draftIconCol := p.Muted
					if draftCount > 0 {
						draftIcon = "draft-shelf-filled"
						draftIconCol = p.Orange
					}
					skeuoOrSVGIcon(draftIcon, draftIcon, 19, draftIconCol)
					if draftCount > 0 {
						ui.Box().
							Style(style.Padding(0.5, 4.5), style.Radius(99), style.Background(p.OrangeSoft)).
							Children(func() {
								ui.Text(v.composerFmtDraftText).
									Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(p.Orange), style.SingleLine(true))
							})
					}
				})
			})
			draftBtn.OnClick(func() {
				snap := v.snapshotPtr()
				pid := snap.DraftScope
				if pid == "" {
					pid = projectIDFor(snap.Session, snap.Project)
				}
				var res state.DraftActionResult
				v.store.Update(func(st *state.State) {
					res = st.Drafts.ClickStashOrToggleWithRefs(
						pid,
						snap.Session.Title,
						st.Composer.Input,
						st.Composer.Attachments,
						st.Composer.SessionRefs,
					)
					if res.Action == "stashed" {
						st.Composer.Input = res.NextText
						st.Composer.Attachments = res.NextAttachments
						st.Composer.SessionRefs = res.NextSessionRefs
						if st.Composer.ActivePopover == "draft" {
							st.Composer.ActivePopover = ""
						}
						if st.Picker != nil {
							st.Picker.Close()
						}
					} else if res.Action == "toggled_popover" {
						if res.PopoverOpen {
							st.Composer.ActivePopover = "draft"
							if st.Picker != nil {
								st.Picker.Close()
							}
						} else if st.Composer.ActivePopover == "draft" {
							st.Composer.ActivePopover = ""
						}
					}
				})
				if res.Action == "stashed" {
					v.setComposerInputText(res.NextText)
					if res.ToastMessage != "" {
						v.store.PushToast(res.ToastMessage, state.ToastSuccess, 3*time.Second)
					}
					v.syncDraftShelfAsync(pid)
				} else if res.PopoverOpen {
					go v.fetchDraftShelfAsync(pid)
				}
			})
			draftBtn.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind != ui.PointerPress || ev.Button != 1 {
					return
				}
				snap := v.snapshotPtr()
				pid := snap.DraftScope
				if pid == "" {
					pid = projectIDFor(snap.Session, snap.Project)
				}
				var opened bool
				v.store.Update(func(st *state.State) {
					if st.Drafts.IsPopoverOpen() {
						st.Drafts.ClosePopover()
						if st.Composer.ActivePopover == "draft" {
							st.Composer.ActivePopover = ""
						}
						opened = false
					} else {
						st.Drafts.OpenPopover()
						st.Composer.ActivePopover = "draft"
						if st.Picker != nil {
							st.Picker.Close()
						}
						opened = true
					}
				})
				if opened {
					go v.fetchDraftShelfAsync(pid)
				}
			})

			// 3. Skeuo Shield / Approval mode toggle (mounted once so v.approvalBtnEl stays stable!)
			apBtn := ui.Row().
				Ref(&v.approvalBtnEl).
				Label("审批模式").
				Tooltip(func() string {
					_ = v.store.ComposerSig().Get()
					switch v.snapshotPtr().Composer.ApprovalMode {
					case "manual":
						return "审批策略：手动"
					case "full_access":
						return "审批策略：全权限"
					default:
						return "审批策略：自动"
					}
				}).
				Style(
					style.MinWidth(30),
					style.Height(30),
					style.Padding(0, 5),
					style.Gap(3),
					style.Justify(style.Center),
					style.Align(style.Center),
					style.Radius(8),
					style.BorderWidth(1),
					style.Hover(style.Background(theme.ColorCardBg), style.BorderColor(theme.ColorBorder)),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.Dynamic(func() style.Attr {
						_ = v.store.ComposerSig().Get()
						p := theme.For(v.store.DarkSig().Get())
						if v.snapshotPtr().Composer.ActivePopover == "approval" {
							return style.Of(style.Background(p.CardBg), style.BorderColor(p.BorderStrong))
						}
						return style.Of(style.Background(style.Transparent), style.BorderColor(style.Transparent))
					}),
				)
			apBtn.Children(func() {
				ui.Dynamic(func() {
					_ = v.store.ComposerSig().Get()
					p := theme.For(v.store.DarkSig().Get())
					apMode := v.snapshotPtr().Composer.ApprovalMode
					apIcon, apCol := "approval-auto", p.Emerald
					switch apMode {
					case "manual":
						apIcon, apCol = "approval-strict", p.Amber
					case "full_access":
						apIcon, apCol = "approval-full", p.Orange
					}
					skeuoOrSVGIcon(apIcon, apIcon, 19, apCol)
				})
			})
			apBtn.OnClick(func() {
				v.togglePopover("approval")
			})

			// 4. Skeuo Multi-Agent Parallel Review button -> opens full MultiAgentReviewModal WITHOUT overwriting user draft! (CHAT-P1-04)
			ui.Show(func() bool {
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				effW := v.composerEffectiveWidth(c, v.snapshotPtr())
				_, _, narrowCard, _ := composerRow4Spacing(effW)
				return !narrowCard
			}, func() {
				reviewBtn := composerSubtleIconBtn(theme.Adaptive(), false, 30, func() {
					skeuoOrSVGIcon("multi-review", "search", 19, theme.ColorMuted)
				}).Tooltip("多代理并行白盒审查 (/multi-review)").Label("并行审查")
				reviewBtn.OnClick(func() {
					v.openMultiReviewModal()
				})
			})

			ui.Spacer()

			// --- RIGHT CLUSTER (1:1 Screenshot 2: Light frosted telemetry pills, [model v] [effort v], Mic, Royal Blue 发送) ---

			// 5. Light frosted telemetry capsules ([🧠 328.8k / 1049k] + [⚡ 93.2 tok/s]; yields below 470px)
			ui.Dynamic(func() {
				_ = v.store.MessagesSig().Get()
				_ = v.store.ActiveSessionSig().Get()
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.composerRev.Track()
				snap := v.snapshotPtr()
				effW := v.composerEffectiveWidth(c, snap)
				compact, ultraCompact, narrowCard, _ := composerRow4Spacing(effW)
				if narrowCard {
					return
				}
				v.ensureComposerFormattedStrings(snap, effW)
				v.renderTelemetryCapsules(p, snap, compact, ultraCompact)
			})

			// 6. Grouped Model Selector ("Gemini Neon ▾"; mounted once so v.modelBtnEl stays stable!)
			v.renderModelTriggerHost(c)

			// 7. Dedicated Reasoning Effort Control ("低 / 中 / 高 / 超高"; hidden when unsupported)
			v.renderEffortTriggerHost(c)

			// 8. Real Voice Dictation Mic button (wired to audiocapture + WS /api/v1/audio/local-stream + HTTP fallback, CHAT-P0-01)
			ui.Dynamic(func() {
				_ = v.store.PluginsSig().Get()
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.composerRev.Track()
				snap := v.snapshotPtr()
				effW := v.composerEffectiveWidth(c, snap)
				if !snap.VoiceInputEnabled || (effW > 0 && effW < 430) {
					return
				}
				vStatus, vLevel := v.voiceSnapshot()
				active := vStatus != voiceStateIdle
				micCol := p.Muted
				tip := "语音听写（点击开始录音）"
				switch vStatus {
				case voiceStateConnecting:
					micCol = p.Amber
					tip = "正在开启麦克风与语音听写…（点击取消）"
				case voiceStateRecording:
					micCol = p.Red
					tip = "正在实时听写… 点击停止并填入输入框"
				case voiceStateTranscribing:
					micCol = p.Blue
					tip = "正在完成语音转写…（点击取消）"
				}
				micBtn := composerSubtleIconBtn(p, active, 30, func() {
					switch vStatus {
					case voiceStateConnecting, voiceStateTranscribing:
						theme.LiveSpinner(p, 13)
					default:
						svgIcon("mic", 16, micCol)
					}
					if vStatus == voiceStateRecording {
						// Live 3-bar microphone volume equalizer driven by captured PCM RMS level.
						lvl := vLevel
						ui.Box().Style(style.Width(13), style.Height(14), style.NoShrink(true)).Draw(func(painter *ui.Painter, r ui.Rect) {
							scales := [3]float32{0.65, 1.0, 0.78}
							for i, sc := range scales {
								h := 3 + lvl*10*sc
								if h < 3 {
									h = 3
								}
								if h > r.H {
									h = r.H
								}
								bx := r.X + float32(i)*4.5
								by := r.Y + (r.H-h)/2
								painter.Fill(ui.Rect{X: bx, Y: by, W: 3, H: h}, p.Red, 1.5)
							}
						})
					}
				}).Tooltip(tip).Label("语音输入")
				micBtn.OnClick(func() {
					v.toggleVoiceDictation()
				})
			})

			// 9. Royal Blue 发送 / Braun Orange 停止 / Blue 排队 action button
			ui.Dynamic(func() {
				_ = v.store.ComposerSig().Get()
				_ = v.store.ActiveSessionSig().Get()
				_ = v.store.MessagesSig().Get()
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.composerRev.Track()
				snap := v.snapshotPtr()
				effW := v.composerEffectiveWidth(c, snap)
				compact, _, _, _ := composerRow4Spacing(effW)
				hasContent := strings.TrimSpace(snap.Composer.Input) != "" || len(snap.Composer.Attachments) > 0 || len(snap.Composer.SessionRefs) > 0
				isRunning := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"
				v.renderSubmitAction(p, snap, hasContent, isRunning, compact)
			})
		})
}

func composerSubtleIconBtn(p theme.Palette, active bool, size float32, fn func()) ui.Element {
	bg := style.Transparent
	border := style.Transparent
	hoverBg := p.CardBg
	hoverBorder := p.Border
	if active {
		bg = p.CardBg
		border = p.BorderStrong
		hoverBg = p.CardBg
		hoverBorder = p.BorderStrong
	}
	el := ui.Row().
		Style(
			style.MinWidth(size),
			style.Height(size),
			style.Padding(0, 5),
			style.Gap(3),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Radius(8),
			style.Background(bg),
			style.BorderWidth(1),
			style.BorderColor(border),
			style.Hover(style.Background(hoverBg), style.BorderColor(hoverBorder)),
			style.Cursor(style.CursorPointer),
			style.NoShrink(true),
		)
	el.Children(fn)
	return el
}

func (v *View) ensureComposerFormattedStrings(snap *viewSnapshot, effW float32) {
	compact := effW > 0 && effW < 740
	ultraCompact := effW > 0 && effW < 560
	veryNarrow := effW > 0 && effW < 600
	if v.composerFmtValid &&
		v.composerFmtVer == snap.Version &&
		v.composerFmtCompact == compact &&
		v.composerFmtUltra == ultraCompact &&
		v.composerFmtVeryNarrow == veryNarrow {
		return
	}
	v.composerFmtValid = true
	v.composerFmtVer = snap.Version
	v.composerFmtCompact = compact
	v.composerFmtUltra = ultraCompact
	v.composerFmtVeryNarrow = veryNarrow

	sibCount := snap.SiblingCount
	if sibCount == 0 && snap.HasSession {
		sibCount = 1
	}
	v.composerFmtSibText = fmt.Sprintf("%d 会话", sibCount)

	changed := snap.GitStatus.ChangedFiles
	if changed == 0 && len(snap.GitStatus.Files) > 0 {
		changed = len(snap.GitStatus.Files)
	}
	if changed > 0 {
		if veryNarrow {
			v.composerFmtChgText = fmt.Sprintf("%d 变更", changed)
		} else {
			v.composerFmtChgText = fmt.Sprintf("%d 个文件变更", changed)
			v.composerFmtInsText = fmt.Sprintf("+%d", snap.GitStatus.Insertions)
			v.composerFmtDelText = fmt.Sprintf("-%d", snap.GitStatus.Deletions)
		}
	} else {
		v.composerFmtChgText = "0 个文件变更"
		v.composerFmtInsText = ""
		v.composerFmtDelText = ""
	}

	if len(snap.Drafts) > 0 {
		v.composerFmtDraftText = fmt.Sprintf("%d", len(snap.Drafts))
	} else {
		v.composerFmtDraftText = ""
	}

	used := snap.Usage.LastInputTokens
	if used == 0 {
		used = snap.Usage.TotalTokens
	}
	win := snap.Usage.ContextWindow
	readout := "-- / --"
	if compact {
		readout = "--"
	}
	if win > 0 {
		pct := snap.Usage.UsedPercentage
		if pct == 0 && win > 0 {
			pct = float64(used) * 100 / float64(win)
		}
		switch {
		case ultraCompact:
			readout = fmt.Sprintf("%.0f%%", pct)
		case compact:
			readout = fmt.Sprintf("%s/%s", formatTokensCompact(used), formatTokensCompact(win))
		default:
			readout = fmt.Sprintf("%.1fk / %.0fk", float64(used)/1000.0, math.Round(float64(win)/1000.0))
		}
	} else if used > 0 {
		if compact {
			readout = formatTokensCompact(used)
		} else {
			readout = fmt.Sprintf("%.1fk", float64(used)/1000.0)
		}
	}
	v.composerFmtUsageText = readout

	if !compact && snap.Usage.Speed != nil && *snap.Usage.Speed > 0 {
		v.composerFmtSpeedText = fmt.Sprintf("%.1f tok/s", *snap.Usage.Speed)
	} else {
		v.composerFmtSpeedText = ""
	}
}

// renderTelemetryCapsules renders the light frosted context-window & generation-speed capsules
// matching Screenshot 2 1:1 ([🧠 328.8k / 1049k] + [⚡ 93.2 tok/s]).
func (v *View) renderTelemetryCapsules(p theme.Palette, snap *viewSnapshot, compact, ultraCompact bool) {
	used := snap.Usage.LastInputTokens
	if used == 0 {
		used = snap.Usage.TotalTokens
	}
	win := snap.Usage.ContextWindow
	readout := v.composerFmtUsageText

	pillBg := style.Hex("#E7E9EE")
	pillBorder := style.Hex("#D4D8E1")
	pillInk := style.Hex("#3B404B")
	if p.Dark {
		pillBg = style.Hex("#1E2129")
		pillBorder = style.Hex("#303542")
		pillInk = style.Hex("#D8DCE6")
	}

	if win > 0 {
		pct := snap.Usage.UsedPercentage
		if pct == 0 && win > 0 {
			pct = float64(used) * 100 / float64(win)
		}
		switch {
		case pct >= 90:
			pillBorder = p.Red.Alpha(0.55)
			pillInk = p.Red
		case pct >= 78:
			pillBorder = p.Amber.Alpha(0.55)
		}
	}

	padX := float32(8)
	gap := float32(5)
	fontSize := float32(11)
	if compact {
		padX = 6
		gap = 4
		fontSize = 10.5
	}

	// 1. Context token readout capsule ([🧠 328.8k / 1049k])
	ui.Row().
		Key("composer-context-capsule").
		Style(style.Height(26), style.Padding(0, padX), style.Gap(gap), style.Align(style.Center), style.Radius(7), style.Background(pillBg), style.BorderWidth(1), style.BorderColor(pillBorder), style.NoShrink(true)).Tooltip("当前上下文 Token 用量").
		Children(func() {
			if !ultraCompact {
				skeuoOrSVGIcon("brain", "brain", 14, p.Blue)
			}
			ui.Text(readout).
				Style(style.Font("monospace"), style.FontSize(fontSize), style.FontWeight(550), style.TextColor(pillInk), style.SingleLine(true))
		})

	// 2. Generation speed capsule ([⚡ 93.2 tok/s]) when speed is reported and space permits
	if v.composerFmtSpeedText != "" {
		speedBg := style.Hex("#E7E9EE")
		speedBorder := style.Hex("#D4D8E1")
		speedInk := style.Hex("#3B404B")
		if p.Dark {
			speedBg = style.Hex("#1E2129")
			speedBorder = style.Hex("#303542")
			speedInk = style.Hex("#D8DCE6")
		}
		ui.Row().
			Key("composer-speed-capsule").
			Style(style.Height(26), style.Padding(0, padX), style.Gap(5), style.Align(style.Center), style.Radius(7), style.Background(speedBg), style.BorderWidth(1), style.BorderColor(speedBorder), style.NoShrink(true)).Tooltip("最近一轮生成速度（含思考 Token）").
			Children(func() {
				skeuoOrSVGIcon("lightning", "lightning", 14, p.Orange)
				ui.Text(v.composerFmtSpeedText).
					Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(550), style.TextColor(speedInk), style.SingleLine(true))
			})
	}
}

func (v *View) renderModelTriggerHost(c *ui.Context) {
	btn := ui.Row().
		Ref(&v.modelBtnEl).
		Label("选择模型").
		Style(
			style.Height(30),
			style.Align(style.Center),
			style.Radius(8),
			style.BorderWidth(1),
			style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorBorderStrong)),
			style.Pressed(style.Background(theme.ColorCardActive)),
			style.Cursor(style.CursorPointer),
			style.NoShrink(true),
			style.Dynamic(func() style.Attr {
				_ = v.store.ComposerSig().Get()
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				snap := v.snapshotPtr()
				effW := v.composerEffectiveWidth(c, snap)
				compact, _, narrowCard, _ := composerRow4Spacing(effW)
				padX := float32(9)
				gap := float32(5)
				if narrowCard {
					padX = 5
					gap = 3
				} else if compact {
					padX = 6
					gap = 4
				}
				bg := p.CardBg
				border := p.Border
				if snap.Composer.ActivePopover == "model" {
					bg = p.CardActive
					border = p.BorderStrong
				}
				return style.Of(
					style.Padding(0, padX),
					style.Gap(gap),
					style.Background(bg),
					style.BorderColor(border),
				)
			}),
		)

	btn.Children(func() {
		ui.Dynamic(func() {
			_ = v.store.ComposerSig().Get()
			_ = v.store.ActiveSessionSig().Get()
			_ = v.store.SidecarSig().Get()
			_ = v.store.SidebarSig().Get()
			p := theme.For(v.store.DarkSig().Get())
			v.composerRev.Track()
			snap := v.snapshotPtr()
			effW := v.composerEffectiveWidth(c, snap)
			compact, _, narrowCard, _ := composerRow4Spacing(effW)

			activeGroup := state.FindModelGroup(snap.Composer.ModelGroups, snap.Composer.SelectedProvider, snap.Composer.SelectedModel)
			label := "选择模型"
			var quotaStatus string
			if activeGroup != nil {
				label = activeGroup.BaseName
				quotaStatus = activeGroup.QuotaStatus
			} else if strings.TrimSpace(snap.Composer.SelectedModel) != "" {
				base := snap.Composer.SelectedModel
				if idx := strings.Index(base, "/"); idx >= 0 {
					base = base[idx+1:]
				}
				if state.IsAntigravityProvider(snap.Composer.SelectedProvider) {
					base, _ = state.ParseAntigravityModelID(base)
				}
				label = base
			}

			maxW := float32(170)
			fontSize := float32(12)
			if narrowCard {
				maxW = 78
				fontSize = 11
			} else if compact {
				maxW = 106
				fontSize = 11.5
			}

			ui.Text(label).Style(style.FontSize(fontSize), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.MaxWidth(maxW), style.Ellipsis("…"))
			if quotaStatus != "" {
				qCol := p.Emerald
				switch quotaStatus {
				case "tight":
					qCol = p.Amber
				case "exhausted":
					qCol = p.Red
				}
				theme.StatusDot(qCol, 6)
			}
			svgIcon("chevron-down", 11.5, p.Subtle)
		})
	})

	btn.OnClick(func() {
		v.modelSearchSig.Set("")
		var willOpen bool
		v.store.Read(func(st *state.State) {
			willOpen = st.Composer.ActivePopover != "model"
		})
		v.togglePopover("model")
		if willOpen {
			snap := v.snapshot()
			if len(snap.Composer.ModelChoices) > 0 {
				go v.refreshModelQuotasAsync(snap.Composer.ModelChoices, false)
			} else if snap.HasSession {
				go v.refreshSessionModelsAsync(snap.Session, false)
			}
		}
	})
}

func (v *View) renderEffortTriggerHost(c *ui.Context) {
	ui.Show(func() bool {
		_ = v.store.ComposerSig().Get()
		_ = v.store.ActiveSessionSig().Get()
		v.composerRev.Track()
		return len(v.activeEffortOptionsPtr(v.snapshotPtr())) > 1
	}, func() {
		btn := ui.Row().
			Ref(&v.effortBtnEl).
			Label("推理强度").
			Tooltip(func() string {
				_ = v.store.ComposerSig().Get()
				_ = v.store.ActiveSessionSig().Get()
				snap := v.snapshotPtr()
				efforts := v.activeEffortOptionsPtr(snap)
				if len(efforts) == 0 {
					return "推理强度"
				}
				eff := v.effectiveEffortPtr(snap)
				activeOpt := efforts[0]
				for _, opt := range efforts {
					if opt.Value == eff {
						activeOpt = opt
						break
					}
				}
				return "推理强度：" + activeOpt.Label + "（点击调整）"
			}).
			Style(
				style.Height(30),
				style.Align(style.Center),
				style.Radius(8),
				style.BorderWidth(1),
				style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorBorderStrong)),
				style.Pressed(style.Background(theme.ColorCardActive)),
				style.Cursor(style.CursorPointer),
				style.NoShrink(true),
				style.Dynamic(func() style.Attr {
					_ = v.store.ComposerSig().Get()
					_ = v.store.SidecarSig().Get()
					_ = v.store.SidebarSig().Get()
					p := theme.For(v.store.DarkSig().Get())
					snap := v.snapshotPtr()
					effW := v.composerEffectiveWidth(c, snap)
					compact, _, narrowCard, _ := composerRow4Spacing(effW)
					padX := float32(9)
					gap := float32(5)
					if narrowCard {
						padX = 5
						gap = 3
					} else if compact {
						padX = 6
						gap = 4
					}
					bg := p.CardBg
					border := p.Border
					if snap.Composer.ActivePopover == "effort" {
						bg = p.CardActive
						border = p.BorderStrong
					}
					return style.Of(
						style.Padding(0, padX),
						style.Gap(gap),
						style.Background(bg),
						style.BorderColor(border),
					)
				}),
			)

		btn.Children(func() {
			ui.Dynamic(func() {
				_ = v.store.ComposerSig().Get()
				_ = v.store.ActiveSessionSig().Get()
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.composerRev.Track()
				snap := v.snapshotPtr()
				efforts := v.activeEffortOptionsPtr(snap)
				if len(efforts) <= 1 {
					return
				}
				eff := v.effectiveEffortPtr(snap)
				activeIdx := 0
				for i, opt := range efforts {
					if opt.Value == eff {
						activeIdx = i
						break
					}
				}
				activeOpt := efforts[activeIdx]
				effCol := theme.EffortColor(activeOpt.Value)
				effW := v.composerEffectiveWidth(c, snap)
				compact, _, narrowCard, _ := composerRow4Spacing(effW)
				fontSize := float32(12)
				if narrowCard {
					fontSize = 11
				} else if compact {
					fontSize = 11.5
				}

				// Mini Braun segmented intensity meter bars
				barCount := len(efforts)
				stepX := 5
				barW := float32(3.2)
				if compact {
					stepX = 4
					barW = 2.6
				}
				ui.Box().Style(style.Width(float32(barCount*stepX-1)), style.Height(12), style.NoShrink(true)).Draw(func(painter *ui.Painter, r ui.Rect) {
					for i := 0; i < barCount; i++ {
						bh := float32(4 + (i*8)/max(1, barCount-1))
						bx := r.X + float32(i*stepX)
						by := r.Y + r.H - bh
						col := p.WellBg
						if i <= activeIdx {
							col = effCol
						}
						painter.Fill(ui.Rect{X: bx, Y: by, W: barW, H: bh}, col, 1.3)
					}
				})
				if !narrowCard {
					ui.Text(activeOpt.Label).Style(style.FontSize(fontSize), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				}
				if !compact {
					svgIcon("chevron-down", 11.5, p.Subtle)
				}
			})
		})

		btn.OnClick(func() {
			snap := v.snapshotPtr()
			efforts := v.activeEffortOptionsPtr(snap)
			eff := v.effectiveEffortPtr(snap)
			activeIdx := 0
			for i, opt := range efforts {
				if opt.Value == eff {
					activeIdx = i
					break
				}
			}
			v.effortTarget = activeIdx
			v.effortSliderSig.Set(float64(activeIdx))
			v.effortInitialized = true
			v.togglePopover("effort")
		})
	})
}

func (v *View) renderSubmitAction(p theme.Palette, snap *viewSnapshot, hasContent, isRunning, compact bool) {
	padX := float32(16)
	gap := float32(5)
	fontSize := float32(12.5)
	if compact {
		padX = 11
		gap = 4
		fontSize = 11.5
	}
	bluePrimary := style.Hex("#2563EB")
	blueHover := style.Hex("#1D4ED8")

	// Running + empty input -> Braun Orange Stop button (respects stop capability, CHAT-P1-17)
	if isRunning && !hasContent {
		canStop := sessionCanStopTurn(snap)
		stopBg := p.Orange
		if !canStop {
			stopBg = p.Orange.Alpha(0.45)
		}
		stopBtn := ui.Row().
			Style(style.Height(30), style.Padding(0, padX), style.Gap(gap), style.Align(style.Center), style.Radius(15), style.Background(stopBg), style.Cursor(style.CursorPointer), style.NoShrink(true)).
			Disabled(!canStop).
			Label("停止")
		stopBtn.Children(func() {
			svgIcon("stop", 13.5, p.SubmitInk)
			ui.Text("停止").Style(style.FontSize(fontSize), style.FontWeight(700), style.TextColor(p.SubmitInk), style.SingleLine(true))
		})
		if canStop {
			stopBtn.OnClick(func() {
				v.stopActiveSession(snap)
			})
		}
		return
	}

	// Running + non-empty input -> compact orange Stop + royal blue Queue ("排队")
	if isRunning && hasContent {
		canStop := sessionCanStopTurn(snap)
		stopIcon := ui.Row().
			Style(style.Width(30), style.Height(30), style.Justify(style.Center), style.Align(style.Center), style.Radius(15), style.Background(p.Orange), style.Cursor(style.CursorPointer), style.NoShrink(true)).
			Disabled(!canStop).
			Tooltip("停止当前生成").
			Label("停止")
		stopIcon.Children(func() {
			svgIcon("stop", 13.5, p.SubmitInk)
		})
		if canStop {
			stopIcon.OnClick(func() {
				v.stopActiveSession(snap)
			})
		}

		blockReason := v.composerSendBlockReason(snap)
		canQueue := blockReason == ""
		qBg := bluePrimary
		if !canQueue {
			qBg = style.Hex("#94A3B8")
		}
		queueBtn := ui.Row().
			Style(
				style.Height(30),
				style.Padding(0, padX),
				style.Gap(gap),
				style.Align(style.Center),
				style.Radius(15),
				style.Background(qBg),
				style.Hover(style.Background(blueHover)),
				style.Cursor(style.CursorPointer),
				style.NoShrink(true),
			).
			Disabled(!canQueue).
			Label("排队")
		queueBtn.Children(func() {
			svgIcon("queue", 13.5, p.SubmitInk)
			ui.Text("排队").Style(style.FontSize(fontSize), style.FontWeight(700), style.TextColor(p.SubmitInk), style.SingleLine(true))
		})
		if canQueue {
			queueBtn.OnClick(func() {
				v.submitComposer(true)
			})
		}
		return
	}

	// Idle -> Royal Blue "发送" button (#2563EB when enabled, locked/disabled when readonly/archived/disconnected)
	blockReason := v.composerSendBlockReason(snap)
	enabled := hasContent && !snap.Composer.Sending && blockReason == ""
	bg := style.Hex("#E1E3E8")
	fg := p.Subtle
	if p.Dark {
		bg = style.Hex("#272A33")
	}
	if enabled {
		bg = bluePrimary
		fg = style.Hex("#FFFFFF")
	}
	sendAttrs := []style.Attr{
		style.Height(30),
		style.Padding(0, padX),
		style.Gap(gap),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Radius(15),
		style.Background(bg),
		style.NoShrink(true),
	}
	if enabled {
		sendAttrs = append(sendAttrs,
			style.Cursor(style.CursorPointer),
			style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 6, Spread: 0, Color: style.RGBA(37, 99, 235, 0.28)}),
			style.Hover(style.Background(blueHover)),
		)
	}
	sendBtn := ui.Row().
		Key("composer-send-btn").
		Style(sendAttrs...).
		Disabled(!enabled).
		Label("发送")
	sendBtn.Children(func() {
		ui.Text("发送").Style(style.FontSize(fontSize), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
	})
	sendBtn.OnClick(func() {
		if enabled {
			v.submitComposer(false)
		}
	})
}
