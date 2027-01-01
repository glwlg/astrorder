package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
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
		v.invalidate()
	}()
}

// renderComposer draws the 1:1 Braun ET66 Composer centered inside theme.ReadingWidth(availW):
//   - Row 1: Orchestration bar (git branch/worktree, GitLab CI status pill, 技能, N 会话, right-aligned Git diff summary)
//   - Row 2: Attachments strip (only when attachments > 0)
//   - Row 3: Multi-line TextAreaBase ("随心输入，可粘贴图片", Enter sends / Shift+Enter newline, Ctrl+V media paste, native drag-and-drop)
//   - Row 4: Bottom toolbar (Left: +, shield approval, DraftShelfControl; Right: LCD usage pill, Grouped Model, Dedicated Effort, Mic, Braun 发送/停止/排队)
func (v *View) renderComposer(c *ui.Context, p theme.Palette, snap *viewSnapshot, readingW, padLeft, padRight float32) {
	// Keep persistent TextArea buffer synchronized with external Store mutations.
	if snap.Composer.Input != v.lastSyncedStoreInput {
		v.inputBuf = snap.Composer.Input
		v.lastSyncedStoreInput = snap.Composer.Input
	}

	// Effective composer width (prefers actual committed card width when available).
	effW := readingW
	if cb := v.composerHandle.Bounds(c); cb.W > 0 {
		effW = cb.W
	}
	v.ensureComposerFormattedStrings(snap, effW)

	activeSessionDrag := v.store.ActiveSessionDrag()
	outer := ui.Row(c.Key("chat-composer-outer")).
		WidthPercent(100).
		Justify(ui.Center).
		Background(p.CanvasBg).
		Padding(4, padRight, 16, padLeft).
		Shrink(0)
	if activeSessionDrag == nil {
		outer.Cache()
	}

	outer.Children(func() {
		ui.Column(c.Key("chat-composer-stack")).
			WidthPercent(100).
			MaxWidth(theme.MaxReadingWidth).
			Gap(8).
			Children(func() {
				// Queued / failed messages strip right above composer (1:1 with ChatComposer.tsx pending outbox)
				if len(snap.Commands) > 0 {
					v.renderQueuedCommandsStrip(c, p, snap)
				}

				cardPadX := float32(12)
				if effW > 0 && effW < 720 {
					cardPadX = 10
				}
				chassisBg := ui.Hex("#F1F0EB")
				chassisShadow := ui.RGBA(15, 23, 42, 0.07)
				if p.Dark {
					chassisBg = ui.Hex("#1A1C21")
					chassisShadow = ui.RGBA(0, 0, 0, 0.35)
				}
				card := ui.Column(c.Key("chat-composer-card")).
					Bind(&v.composerHandle).
					WidthPercent(100).
					Radius(16).
					Background(chassisBg).
					Border(1, p.BorderStrong).
					Padding(9, cardPadX, 10, cardPadX).
					Gap(7).
					Shadow(0, 6, 20, -4, chassisShadow).
					Label("聊天输入框")

				// Native drag-and-drop: files (desktop/WASM) AND dragged Sidebar sessions!
				dragOver := v.handleElementFileDrop(c, card)
				draggedSess, sessionDragOver := v.handleElementSessionDrop(c, card)

				if dragOver || sessionDragOver {
					card.Border(2, p.Orange).BorderStyle(ui.BorderDashed)
				} else if activeSessionDrag != nil {
					card.Border(1.5, p.Orange.Alpha(0.75)).BorderStyle(ui.BorderDashed)
				} else if v.composerInputHandle.Focused(c) {
					card.Border(1, p.BorderStrong)
				}

				card.Children(func() {
					// Row 1: Orchestration bar
					v.renderComposerRow1(c, p, snap, effW)

					// Optional inline Goal Mode objective strip when GoalMode is active
					if snap.Composer.GoalMode {
						v.renderGoalObjectiveStrip(c, p, snap)
					}

					// Row 2: Attachments strip (strictly hidden when empty)
					if len(snap.Composer.Attachments) > 0 {
						v.renderComposerAttachments(c, p, snap)
					}

					// Row 2.5: Quoted session reference chips (1:1 ChatComposer.tsx composer-session-refs)
					if len(snap.Composer.SessionRefs) > 0 {
						v.renderComposerSessionRefs(c, p, snap)
					}

					// Row 3: Multi-line input
					v.renderComposerInput(c, p, snap)

					// Row 4: Bottom toolbar
					v.renderComposerRow4(c, p, snap, effW)

					// Subtle dashed dropzone overlay while dragging files or sessions over composer
					if sessionDragOver {
						v.renderComposerSessionDropOverlay(c, p, draggedSess)
					} else if activeSessionDrag != nil {
						title := strings.TrimSpace(activeSessionDrag.Title)
						if title == "" {
							title = "未命名会话"
						}
						ui.Row(c.Key("chat-composer-session-drag-hint")).
							Absolute().
							Top(6).
							Right(12).
							Padding(3, 9).
							Gap(5).
							Radius(99).
							Background(p.OrangeSoft).
							Border(1, p.Orange).
							AlignItems(ui.Center).
							Children(func() {
								svgIcon(c, "chat", 11.5, p.Orange)
								ui.Text(c, "拖入此处引用会话："+title).
									FontSize(11).
									FontWeight(650).
									TextColor(p.Orange).
									SingleLine().
									MaxWidth(240).
									Ellipsis("…")
							})
					} else if dragOver {
						v.renderComposerDropOverlay(c, p)
					}
				})
			})
	})
}

func (v *View) renderQueuedCommandsStrip(c *ui.Context, p theme.Palette, snap *viewSnapshot) {
	isBusy := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"
	ui.Column(c.Key("chat-composer-queue")).WidthPercent(100).Gap(6).Children(func() {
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

			row := ui.Row(c.Key("queued-cmd-"+cmd.ID)).
				WidthPercent(100).
				Padding(7, 11).
				Gap(8).
				AlignItems(ui.Center).
				Radius(10).
				Background(p.CardBg).
				Border(1, borderCol)
			if isFailed && rawErr != "" {
				row.Tooltip(rawErr)
			}
			row.Children(func() {
				ui.Box(c).Padding(2, 7).Radius(99).Background(tagBg).Shrink(0).Children(func() {
					ui.Text(c, tagLabel).FontSize(11).FontWeight(700).TextColor(tagFg).SingleLine()
				})

				if friendlyErr != "" {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, preview).
							FontSize(12.5).
							TextColor(p.Ink).
							SingleLine().
							Ellipsis("…")
						ui.Text(c, "原因："+friendlyErr).
							FontSize(11).
							TextColor(p.Red).
							SingleLine().
							Ellipsis("…")
					})
				} else {
					ui.Text(c, preview).
						FontSize(12.5).
						TextColor(p.Ink).
						SingleLine().
						Ellipsis("…").
						Grow(1).
						MinWidth(0)
				}

					if len(cmd.Attachments) > 0 {
						ui.Box(c).Padding(2, 6).Radius(99).Background(p.WellBg).Shrink(0).Children(func() {
							ui.Text(c, fmt.Sprintf("%d 个附件", len(cmd.Attachments))).FontSize(10.5).TextColor(p.Muted).SingleLine()
						})
					}

					sendLabel := "立即发送"
					if isFailed {
						sendLabel = "重试"
					} else if isBusy {
						sendLabel = "立即引导"
					}
					sendNow := ui.Row(c).
						Height(25).
						Padding(0, 9).
						Radius(7).
						Background(p.BlueSoft).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label(sendLabel)
					sendNow.Children(func() {
						ui.Text(c, sendLabel).FontSize(11.5).FontWeight(650).TextColor(p.Blue).SingleLine()
					})
					if sendNow.Clicked() {
						v.sendQueuedCommand(snap, cmd)
					}

					editBtn := ui.Row(c).
						Height(25).
						Padding(0, 8).
						Radius(7).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("编辑排队消息")
					if editBtn.Hovered() {
						editBtn.Background(p.CardHover)
					}
					editBtn.Children(func() {
						ui.Text(c, "编辑").FontSize(11.5).FontWeight(600).TextColor(p.Muted).SingleLine()
					})
					if editBtn.Clicked() {
						v.editQueuedCommand(snap, cmd)
					}

					delBtn := ui.Row(c).
						Height(25).
						Padding(0, 8).
						Radius(7).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("删除排队消息")
					if delBtn.Hovered() {
						delBtn.Background(p.RedSoft)
					}
					delBtn.Children(func() {
						ui.Text(c, "删除").FontSize(11.5).FontWeight(600).TextColor(p.Red).SingleLine()
					})
					if delBtn.Clicked() {
						v.deleteQueuedCommand(snap, cmd)
					}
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

func (v *View) renderComposerRow1(c *ui.Context, p theme.Palette, snap *viewSnapshot, effW float32) {
	compact := effW > 0 && effW < 720
	narrowCard := effW > 0 && effW < 480
	rowGap := float32(6)
	padX := float32(9)
	innerGap := float32(5)
	branchMaxW := float32(150)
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

	ui.Row(c.Key("chat-composer-row1")).
		WidthPercent(100).
		Gap(rowGap).
		AlignItems(ui.Center).
		Padding(0, 2, 1, 2).
		Clip().
		Children(func() {
			// 1. Git branch / worktree selector
			branch := strings.TrimSpace(snap.Composer.WorktreeBranch)
			if branch == "" {
				branch = strings.TrimSpace(snap.GitStatus.EffectiveBranch())
			}
			if branch == "" {
				branch = strings.TrimSpace(snap.Session.WorktreeBranch)
			}
			if branch == "" {
				branch = "master"
			}
			wtOpen := snap.Composer.ActivePopover == "worktree"
			wtBtn := slimKeycap(c, p, wtOpen, 26, padX, innerGap, func() {
				skeuoOrSVGIcon(c, "git-branch", "git-branch", 15, p.Muted)
				ui.Text(c, branch).Font("monospace").FontSize(11.5).FontWeight(600).TextColor(p.Ink).SingleLine().MaxWidth(branchMaxW).Ellipsis("…")
				svgIcon(c, "chevron-down", 11.5, p.Subtle)
			}).Bind(&v.worktreeBtnHandle).Label("切换分支或工作树")
			if wtBtn.Clicked() {
				v.togglePopover("worktree")
				if snap.HasSession && snap.Session.Workspace != "" {
					go v.fetchWorktreesAsync(snap.Session)
				}
			}

			// 2. GitLab CI pipeline status pill (1:1 WebView GitStatusBar ComposerStatusBarSlots;
			//    hidden when gitlab-ci-viewer plugin is disabled or workspace has no matched GitLab remote).
			if snap.GitLabEnabled {
				if gl := v.gitlabUIEntry; gl != nil && gl.Matched {
					v.renderComposerGitLabPill(c, p, gl, compact, padX, innerGap)
				}
			}

			// 3. "技能" button -> Picker.OpenSkillPicker (directly beside branch/CI pills!)
			skillActive := snap.PickerOpen && snap.PickerMode == state.PickerSkill
			skillCol := p.Ink
			if skillActive {
				skillCol = p.Orange
			}
			skillBtn := slimKeycap(c, p, skillActive, 26, padX, innerGap, func() {
				skeuoOrSVGIcon(c, "lightning", "lightning", 15, p.Orange)
				if !narrowCard {
					ui.Text(c, "技能").FontSize(11.5).FontWeight(600).TextColor(skillCol).SingleLine()
				}
			}).Label("技能").Tooltip("技能")
			if skillBtn.Clicked() {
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
			}

			// 4. "N 会话 ▾" sibling sessions quick switcher
			sibOpen := snap.Composer.ActivePopover == "siblings"
			sibBtn := slimKeycap(c, p, sibOpen, 26, padX, innerGap, func() {
				svgIcon(c, "layers", 13, p.Muted)
				ui.Text(c, v.composerFmtSibText).FontSize(11.5).FontWeight(600).TextColor(p.Ink).SingleLine()
				svgIcon(c, "chevron-down", 11.5, p.Subtle)
			}).Bind(&v.siblingsBtnHandle).Label("切换同项目会话")
			if sibBtn.Clicked() {
				v.togglePopover("siblings")
			}

			ui.Spacer(c)

			// 5. Right-aligned clean Git diff summary ("668 个文件变更 +16609 -2270") -> opens Sidecar Changes tab (1:1 Screenshot 2!)
			changed := snap.GitStatus.ChangedFiles
			if changed == 0 && len(snap.GitStatus.Files) > 0 {
				changed = len(snap.GitStatus.Files)
			}
			if snap.GitDiffEnabled && (!narrowCard || changed > 0) {
				diffBtn := ui.Row(c).
					Height(26).
					Padding(0, 6).
					Gap(6).
					AlignItems(ui.Center).
					Radius(7).
					Cursor(ui.CursorPointer).
					Tooltip("点击在侧边栏查看工作区修改文件与 Diff").
					Shrink(0)
				if diffBtn.Hovered() {
					diffBtn.Background(p.CardHover)
				}
				diffBtn.Children(func() {
					veryNarrow := effW > 0 && effW < 600
					if changed > 0 {
						ui.Text(c, v.composerFmtChgText).FontSize(11.5).FontWeight(500).TextColor(p.Muted).SingleLine()
						if !veryNarrow && (snap.GitStatus.Insertions > 0 || snap.GitStatus.Deletions > 0) {
							ui.Text(c, v.composerFmtInsText).Font("monospace").FontSize(11.5).FontWeight(600).TextColor(p.Emerald).SingleLine()
							ui.Text(c, v.composerFmtDelText).Font("monospace").FontSize(11.5).FontWeight(600).TextColor(p.Red).SingleLine()
						}
					} else {
						ui.Text(c, "0 个文件变更").FontSize(11.5).TextColor(p.Muted).SingleLine()
					}
				})
				if diffBtn.Clicked() {
					v.openSidecar(state.SidecarChanges)
				}
			}
		})
}

func (v *View) renderComposerGitLabPill(c *ui.Context, p theme.Palette, gl *gitlabComposerCacheEntry, compact bool, padX, innerGap float32) {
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
		dotCol = ui.Hex("#5C7CFA")
	}

	pill := ui.Row(c.Key("composer-gitlab-pill")).
		Height(26).
		Padding(0, padX).
		Gap(innerGap).
		AlignItems(ui.Center).
		Radius(8).
		Background(p.CardBg).
		Border(1, borderCol).
		Cursor(ui.CursorPointer).
		Tooltip(gl.Tooltip).
		Label("查看 GitLab CI 流水线").
		Shrink(0)
	if pill.Hovered() {
		pill.Background(p.CardHover)
	}
	pill.Children(func() {
		ui.Icon(c, gitlabIconSVG).Size(13, 13).TextColor(ui.Hex("#E24329")).Shrink(0)
		if gl.HasLatest {
			theme.StatusDot(c, dotCol, 7)
			if !compact && gl.PillIDText != "" {
				ui.Text(c, gl.PillIDText).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine()
			}
			ui.Text(c, gl.StatusText).FontSize(11.5).FontWeight(600).TextColor(txtCol).SingleLine()
		} else {
			ui.Text(c, "GitLab CI").FontSize(11.5).FontWeight(600).TextColor(p.Ink).SingleLine()
		}
	})
	if pill.Clicked() {
		v.openSidecar(sidecarTabGitLab)
	}
	if pill.RightClicked() && gl.QuoteText != "" {
		quoted := gl.QuoteText
		v.store.Update(func(st *state.State) {
			if strings.TrimSpace(st.Composer.Input) == "" {
				st.Composer.Input = quoted
			} else {
				st.Composer.Input = strings.TrimRight(st.Composer.Input, "\n") + "\n\n" + quoted
			}
		})
		v.composerInputHandle.Focus(c)
		v.store.PushToast("已引用 GitLab CI 状态到输入框", state.ToastInfo, 2*time.Second)
	}
}

func (v *View) renderGoalObjectiveStrip(c *ui.Context, p theme.Palette, snap *viewSnapshot) {
	ui.Row(c.Key("chat-composer-goal")).
		WidthPercent(100).
		Padding(5, 9).
		Gap(8).
		AlignItems(ui.Center).
		Radius(8).
		Background(p.OrangeSoft).
		Border(1, p.Orange).
		Children(func() {
			skeuoOrSVGIcon(c, "target", "target", 15, p.Orange)
			in := ui.TextInput(c, &v.goalObjectiveBuf).
				Placeholder("输入长期自主推进目标，按 Enter 启用…").
				Grow(1).
				Height(26).
				FontSize(12)
			applyBtn := theme.Keycap(c, p, true, 26, func() {
				ui.Text(c, "设定目标").FontSize(11.5).FontWeight(650).TextColor(p.Orange).SingleLine()
			})
			if applyBtn.Clicked() || in.Submitted() {
				obj := strings.TrimSpace(v.goalObjectiveBuf)
				if obj != "" {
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
								v.invalidate()
							}
						}(snap.Session.ID, snap.Session.AgentID, obj)
					}
				}
			}
		})
}

func (v *View) renderComposerAttachments(c *ui.Context, p theme.Palette, snap *viewSnapshot) {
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

	ui.Row(c.Key("chat-composer-attachments")).WidthPercent(100).Wrap().Gap(7).Padding(2, 0).Children(func() {
		for _, ca := range snap.Composer.Attachments {
			ca := ca
			isImg := ca.Attachment.IsImage()
			card := ui.Row(c.Key("att-card-"+ca.Key)).
				Height(44).
				Padding(4, 8, 4, 5).
				Gap(7).
				AlignItems(ui.Center).
				Radius(9).
				Background(p.CardActive).
				Border(1, p.Border)

			card.Children(func() {
				// Thumbnail or file icon (clicking image opens Lightbox!)
				preview := ui.Box(c).Size(34, 34).Radius(6).Background(p.WellBg).Center().Clip()
				if isImg {
					preview.Cursor(ui.CursorPointer)
				}
				preview.Children(func() {
					if isImg {
						if bmp := v.getOrFetchBitmap(ca.Key, ca.Attachment.URL, ca.RawBytes); bmp != nil {
							ui.Image(c, bmp).Size(34, 34)
						} else {
							svgIcon(c, "image", 16, p.Orange)
						}
					} else {
						svgIcon(c, "file", 16, p.Muted)
					}
				})
				if isImg && preview.Clicked() {
					v.openLightbox(gallery, imgIdxByKey[ca.Key])
				}

				ui.Column(c).Gap(1).MaxWidth(150).Children(func() {
					ui.Text(c, ca.Attachment.Name).
						FontSize(12).
						FontWeight(600).
						TextColor(p.Ink).
						SingleLine().
						Ellipsis("…")
					sz := ca.Attachment.Size
					if sz == 0 {
						sz = int64(len(ca.RawBytes))
					}
					ui.Text(c, formatByteSize(sz)).
						Font("monospace").
						FontSize(10.5).
						TextColor(p.Subtle).
						SingleLine()
				})

				rm := ui.Box(c).Size(20, 20).Radius(99).Center().Cursor(ui.CursorPointer).Label("移除附件 " + ca.Attachment.Name)
				if rm.Hovered() {
					rm.Background(p.RedSoft)
				}
				rm.Children(func() {
					svgIcon(c, "x", 12, p.Muted)
				})
				if rm.Clicked() {
					v.store.Update(func(st *state.State) {
						next := make([]state.ComposerAttachment, 0, len(st.Composer.Attachments))
						for _, cur := range st.Composer.Attachments {
							if cur.Key != ca.Key {
								next = append(next, cur)
							}
						}
						st.Composer.Attachments = next
					})
				}
			})
		}
	})
}

func (v *View) renderComposerSessionRefs(c *ui.Context, p theme.Palette, snap *viewSnapshot) {
	ui.Row(c.Key("chat-composer-session-refs")).
		WidthPercent(100).
		Wrap().
		Gap(6).
		Padding(2, 0).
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
				chip := ui.Row(c.Key("sess-ref-"+ref.Key)).
					Height(26).
					Padding(0, 6, 0, 8).
					Gap(5).
					AlignItems(ui.Center).
					Radius(99).
					Background(p.OrangeSoft).
					Border(1, p.Orange.Alpha(0.35)).
					Tooltip("引用会话：" + title + " (" + ref.Key + ")")
				chip.Children(func() {
					if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
						ui.Image(c, bmp).Size(13, 13).Fit(ui.Contain).Shrink(0)
					} else {
						svgIcon(c, "chat", 12, p.Orange)
					}
					ui.Text(c, title).
						FontSize(11.5).
						FontWeight(600).
						TextColor(p.Ink).
						SingleLine().
						MaxWidth(200).
						Ellipsis("…")
					rm := ui.Box(c.Key("sess-ref-rm-"+ref.Key)).
						Size(16, 16).
						Radius(99).
						Center().
						Cursor(ui.CursorPointer).
						Label("移除引用 " + title).
						Tooltip("移除引用")
					if rm.Hovered() {
						rm.Background(p.RedSoft)
					}
					rm.Children(func() {
						svgIcon(c, "x", 10, p.Muted)
					})
					if rm.Clicked() {
						v.store.RemoveComposerSessionRef(ref.Key)
					}
				})
			}
		})
}

func (v *View) renderComposerInput(c *ui.Context, p theme.Palette, snap *viewSnapshot) {
	wellBg := p.CardBg
	wellBorder := p.Border
	if p.Dark {
		wellBg = ui.Hex("#141519")
	}
	if v.composerInputHandle.Focused(c) {
		wellBorder = p.BorderStrong
	}

	ui.Box(c.Key("chat-composer-input-well")).
		WidthPercent(100).
		Radius(10).
		Background(wellBg).
		Border(1, wellBorder).
		Padding(3, 10).
		Children(func() {
			ta := ui.TextAreaBase(c.Key("chat-composer-textarea"), &v.inputBuf).
				Bind(&v.composerInputHandle).
				WidthPercent(100).
				MinHeight(theme.ComposerMinInputHeight).
				MaxHeight(theme.ComposerMaxInputHeight).
				Padding(4, 2).
				FontSize(14).
				LineHeight(1.55).
				TextColor(p.Ink).
				Placeholder("随心输入，可粘贴图片").
				PlaceholderColor(p.Subtle).
				FocusRing(false)

			if v.pendingComposerFocus.Swap(false) {
				v.composerInputHandle.Focus(c)
			}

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
								v.inputBuf = next
								v.lastSyncedStoreInput = next
							}
							v.invalidate()
							return true
						}
					}
				}

				// 2. Escape closes popovers
				if k.Key == ui.KeyEscape && k.Mods == 0 {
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
						v.composerInputHandle.Focus(c)
						return true
					}
					return false
				}

				// 4. Plain Enter submits; Shift+Enter inserts newline.
				if k.Key == ui.KeyEnter && k.Mods == 0 {
					cur := k.Text()
					v.inputBuf = cur
					v.lastSyncedStoreInput = cur
					v.store.Update(func(st *state.State) {
						st.Composer.Input = cur
					})
					curSnap := v.snapshot()
					if strings.TrimSpace(cur) != "" || len(curSnap.Composer.Attachments) > 0 || len(curSnap.Composer.SessionRefs) > 0 {
						running := curSnap.Session.Status == "running" || curSnap.Session.Status == "waiting_approval"
						v.submitComposer(running)
						k.SetText("")
					}
					return true
				}
				return false
			})

			// Also intercept context-menu or OS paste when clipboard has non-text media.
			ta.OnPaste(func(pastedText string) bool {
				if pastedText == "" {
					if v.tryPasteMediaFromClipboard() {
						v.composerInputHandle.Focus(c)
						return true
					}
				}
				return false
			})
		})

	// Sync user typing back into Store & live-update `/` and `@` picker.
	if v.inputBuf != v.lastSyncedStoreInput {
		next := v.inputBuf
		v.lastSyncedStoreInput = next
		sources := v.pickerSources()
		var mentionOpen bool
		var mentionQuery string
		v.store.Update(func(st *state.State) {
			st.Composer.Input = next
			if st.Picker != nil {
				st.Picker.UpdateFromInput(next, sources)
				if st.Picker.Mode == state.PickerMention {
					mentionOpen = true
					mentionQuery = st.Picker.Query
				}
			}
		})
		if mentionOpen {
			v.ensureMentionSourcesAsync(snap, mentionQuery)
		}
	}
}

func (v *View) renderComposerRow4(c *ui.Context, p theme.Palette, snap *viewSnapshot, effW float32) {
	pid := snap.DraftScope
	if pid == "" {
		pid = projectIDFor(snap.Session, snap.Project)
	}
	hasContent := strings.TrimSpace(snap.Composer.Input) != "" || len(snap.Composer.Attachments) > 0 || len(snap.Composer.SessionRefs) > 0
	isRunning := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"
	compact := effW > 0 && effW < 740
	ultraCompact := effW > 0 && effW < 560
	narrowCard := effW > 0 && effW < 470

	rowGap := float32(6)
	btnPadX := float32(9)
	btnGap := float32(5)
	if narrowCard {
		rowGap = 3
		btnPadX = 5
		btnGap = 3
	} else if compact {
		rowGap = 4
		btnPadX = 6
		btnGap = 4
	}

	ui.Row(c.Key("chat-composer-row4")).
		WidthPercent(100).
		Gap(rowGap).
		AlignItems(ui.Center).
		PaddingTop(4).
		Clip().
		Children(func() {
			// --- LEFT CLUSTER (1:1 Screenshot 2 & ChatComposer.tsx: [+] [草稿箱] [审批盾牌] [并行审查]) ---

			// 1. "+" file attach button (mygo.Dialog.Open)
			attachBtn := composerSubtleIconBtn(c, p, false, 30, func() {
				svgIcon(c, "plus", 16, p.Muted)
			}).Tooltip("添加文件或图片").Label("添加附件")
			if attachBtn.Clicked() {
				go func() {
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
						Title:    "选择附件",
						Multiple: true,
					})
					if err == nil && len(paths) > 0 {
						v.AttachFiles(paths)
					}
				}()
			}

			// 2. Skeuo DraftShelfControl ("草稿箱" + optional count badge; matching Screenshot 2's clean icon row!)
			//    Left-click with non-empty input -> IMMEDIATELY stashes, clears input/attachments, syncs backend, floating toast!
			//    Left-click with empty input     -> toggles Draft Shelf popover above composer!
			//    Right-click anytime             -> toggles Draft Shelf popover above composer!
			draftCount := len(snap.Drafts)
			draftIcon := "draft-shelf"
			draftIconCol := p.Muted
			if draftCount > 0 {
				draftIcon = "draft-shelf-filled"
				draftIconCol = p.Orange
			}
			draftTip := "打开项目草稿箱"
			if hasContent {
				draftTip = "左键一键暂存当前内容，右键打开草稿箱"
			}
			draftBtn := composerSubtleIconBtn(c, p, snap.DraftOpen, 30, func() {
				skeuoOrSVGIcon(c, draftIcon, draftIcon, 19, draftIconCol)
				if draftCount > 0 {
					ui.Box(c).
						Padding(0.5, 4.5).
						Radius(99).
						Background(p.OrangeSoft).
						Children(func() {
							ui.Text(c, v.composerFmtDraftText).
								Font("monospace").
								FontSize(10).
								FontWeight(700).
								TextColor(p.Orange).
								SingleLine()
						})
				}
			}).Bind(&v.draftBtnHandle).Tooltip(draftTip).Label("草稿箱")

			if draftBtn.Clicked() {
				var res state.DraftActionResult
				v.store.Update(func(st *state.State) {
					res = st.Drafts.ClickStashOrToggleWithSession(
						pid,
						snap.Session.Title,
						st.Composer.Input,
						st.Composer.Attachments,
					)
					if res.Action == "stashed" {
						st.Composer.Input = res.NextText
						st.Composer.Attachments = res.NextAttachments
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
					v.inputBuf = res.NextText
					v.lastSyncedStoreInput = res.NextText
					if res.ToastMessage != "" {
						v.store.PushToast(res.ToastMessage, state.ToastSuccess, 3*time.Second)
					}
					v.syncDraftShelfAsync(pid)
				} else if res.PopoverOpen {
					go v.fetchDraftShelfAsync(pid)
				}
			}

			if draftBtn.RightClicked() {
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
			}

			// 3. Skeuo Shield / Approval mode toggle (icon-only matching Screenshot 2!)
			apMode := snap.Composer.ApprovalMode
			if apMode == "" {
				apMode = "auto"
			}
			apIcon, apLabel, apCol := "approval-auto", "自动", p.Emerald
			switch apMode {
			case "manual":
				apIcon, apLabel, apCol = "approval-strict", "手动", p.Amber
			case "full_access":
				apIcon, apLabel, apCol = "approval-full", "全权限", p.Orange
			}
			apOpen := snap.Composer.ActivePopover == "approval"
			apBtn := composerSubtleIconBtn(c, p, apOpen, 30, func() {
				skeuoOrSVGIcon(c, apIcon, apIcon, 19, apCol)
			}).Bind(&v.approvalBtnHandle).Tooltip("审批策略：" + apLabel).Label("审批模式")
			if apBtn.Clicked() {
				v.togglePopover("approval")
			}

			// 4. Skeuo Multi-Agent Review / Tools button (yields below 470px so primary send/model controls stay crisp)
			if !narrowCard {
				reviewBtn := composerSubtleIconBtn(c, p, false, 30, func() {
					skeuoOrSVGIcon(c, "multi-review", "search", 19, p.Muted)
				}).Tooltip("多代理并行白盒审查 (/multi-review)").Label("并行审查")
				if reviewBtn.Clicked() {
					sources := v.pickerSources()
					v.store.Update(func(st *state.State) {
						st.Composer.ActivePopover = ""
						st.Composer.Input = "/review "
						if st.Picker != nil {
							st.Picker.UpdateFromInput("/review ", sources)
						}
					})
					v.inputBuf = "/review "
					v.lastSyncedStoreInput = "/review "
					v.composerInputHandle.Focus(c)
				}
			}

			ui.Spacer(c)

			// --- RIGHT CLUSTER (1:1 Screenshot 2: Light frosted telemetry pills, [model v] [effort v], Mic, Royal Blue 发送) ---

			// 5. Light frosted telemetry capsules ([🧠 328.8k / 1049k] + [⚡ 93.2 tok/s]; yields below 470px)
			if !narrowCard {
				v.renderTelemetryCapsules(c, p, snap, compact, ultraCompact)
			}

			// 6. Grouped Model Selector ("Gemini Neon ▾")
			v.renderModelTrigger(c, p, snap, compact, narrowCard)

			// 7. Dedicated Reasoning Effort Control ("低 / 中 / 高 / 超高"; hidden when unsupported)
			v.renderEffortTrigger(c, p, snap, compact, narrowCard)

			// 8. Voice / Mic button (gated by voice-input plugin; yields below 430px to guarantee Send/Stop button never clips)
			if snap.VoiceInputEnabled && (effW == 0 || effW >= 430) {
				micCol := p.Muted
				if v.voiceRecording {
					micCol = p.Orange
				}
				micBtn := composerSubtleIconBtn(c, p, v.voiceRecording, 30, func() {
					svgIcon(c, "mic", 16, micCol)
				}).Tooltip("语音输入").Label("语音输入")
				if micBtn.Clicked() {
					v.voiceRecording = !v.voiceRecording
					if v.voiceRecording {
						v.store.PushToast("语音听写已开启", state.ToastInfo, 2500*time.Millisecond)
					} else {
						v.store.PushToast("语音听写已停止", state.ToastInfo, 2*time.Second)
					}
				}
			}

			// 9. Royal Blue 发送 / Braun Orange 停止 / Blue 排队 action button
			v.renderSubmitAction(c, p, snap, hasContent, isRunning, compact)
			_ = btnPadX
			_ = btnGap
		})
}

func composerSubtleIconBtn(c *ui.Context, p theme.Palette, active bool, size float32, fn func()) ui.Element {
	el := ui.Row(c).
		MinWidth(size).
		Height(size).
		Padding(0, 5).
		Gap(3).
		Justify(ui.Center).
		AlignItems(ui.Center).
		Radius(8).
		Cursor(ui.CursorPointer).
		Shrink(0)
	if active {
		el.Background(p.CardBg).Border(1, p.BorderStrong)
	} else if el.Hovered() {
		el.Background(p.CardBg).Border(1, p.Border)
	} else {
		el.Border(1, ui.Transparent)
	}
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
func (v *View) renderTelemetryCapsules(c *ui.Context, p theme.Palette, snap *viewSnapshot, compact, ultraCompact bool) {
	used := snap.Usage.LastInputTokens
	if used == 0 {
		used = snap.Usage.TotalTokens
	}
	win := snap.Usage.ContextWindow
	readout := v.composerFmtUsageText

	pillBg := ui.Hex("#E7E9EE")
	pillBorder := ui.Hex("#D4D8E1")
	pillInk := ui.Hex("#3B404B")
	if p.Dark {
		pillBg = ui.Hex("#1E2129")
		pillBorder = ui.Hex("#303542")
		pillInk = ui.Hex("#D8DCE6")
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
	ui.Row(c).
		Key("composer-context-capsule").
		Height(26).
		Padding(0, padX).
		Gap(gap).
		AlignItems(ui.Center).
		Radius(7).
		Background(pillBg).
		Border(1, pillBorder).
		Tooltip("当前上下文 Token 用量").
		Shrink(0).
		Children(func() {
			if !ultraCompact {
				skeuoOrSVGIcon(c, "brain", "brain", 14, p.Blue)
			}
			ui.Text(c, readout).
				Font("monospace").
				FontSize(fontSize).
				FontWeight(550).
				TextColor(pillInk).
				SingleLine()
		})

	// 2. Generation speed capsule ([⚡ 93.2 tok/s]) when speed is reported and space permits
	if v.composerFmtSpeedText != "" {
		speedBg := ui.Hex("#E7E9EE")
		speedBorder := ui.Hex("#D4D8E1")
		speedInk := ui.Hex("#3B404B")
		if p.Dark {
			speedBg = ui.Hex("#1E2129")
			speedBorder = ui.Hex("#303542")
			speedInk = ui.Hex("#D8DCE6")
		}
		ui.Row(c).
			Key("composer-speed-capsule").
			Height(26).
			Padding(0, padX).
			Gap(5).
			AlignItems(ui.Center).
			Radius(7).
			Background(speedBg).
			Border(1, speedBorder).
			Tooltip("最近一轮生成速度（含思考 Token）").
			Shrink(0).
			Children(func() {
				skeuoOrSVGIcon(c, "lightning", "lightning", 14, p.Orange)
				ui.Text(c, v.composerFmtSpeedText).
					Font("monospace").
					FontSize(11).
					FontWeight(550).
					TextColor(speedInk).
					SingleLine()
			})
	}
}

func (v *View) renderModelTrigger(c *ui.Context, p theme.Palette, snap *viewSnapshot, compact, narrowCard bool) {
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

	padX := float32(9)
	gap := float32(5)
	maxW := float32(170)
	fontSize := float32(12)
	if narrowCard {
		padX = 5
		gap = 3
		maxW = 78
		fontSize = 11
	} else if compact {
		padX = 6
		gap = 4
		maxW = 106
		fontSize = 11.5
	}

	open := snap.Composer.ActivePopover == "model"
	btn := slimKeycap(c, p, open, 30, padX, gap, func() {
		ui.Text(c, label).FontSize(fontSize).FontWeight(600).TextColor(p.Ink).SingleLine().MaxWidth(maxW).Ellipsis("…")
		if quotaStatus != "" {
			qCol := p.Emerald
			switch quotaStatus {
			case "tight":
				qCol = p.Amber
			case "exhausted":
				qCol = p.Red
			}
			theme.StatusDot(c, qCol, 6)
		}
		svgIcon(c, "chevron-down", 11.5, p.Subtle)
	}).Bind(&v.modelBtnHandle).Label("选择模型")

	if btn.Clicked() {
		v.modelSearchBuf = ""
		v.togglePopover("model")
	}
}

func (v *View) renderEffortTrigger(c *ui.Context, p theme.Palette, snap *viewSnapshot, compact, narrowCard bool) {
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
	open := snap.Composer.ActivePopover == "effort"

	padX := float32(9)
	gap := float32(5)
	fontSize := float32(12)
	if narrowCard {
		padX = 5
		gap = 3
		fontSize = 11
	} else if compact {
		padX = 6
		gap = 4
		fontSize = 11.5
	}

	btn := slimKeycap(c, p, open, 30, padX, gap, func() {
		// Mini Braun segmented intensity meter bars
		barCount := len(efforts)
		stepX := 5
		barW := float32(3.2)
		if compact {
			stepX = 4
			barW = 2.6
		}
		ui.Box(c).Size(float32(barCount*stepX-1), 12).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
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
			ui.Text(c, activeOpt.Label).FontSize(fontSize).FontWeight(650).TextColor(p.Ink).SingleLine()
		}
		if !compact {
			svgIcon(c, "chevron-down", 11.5, p.Subtle)
		}
	}).Bind(&v.effortBtnHandle).Tooltip("推理强度：" + activeOpt.Label + "（点击调整）").Label("推理强度")

	if btn.Clicked() {
		v.effortTarget = activeIdx
		v.effortSliderVal = float64(activeIdx)
		v.effortInitialized = true
		v.togglePopover("effort")
	}
}

func (v *View) renderSubmitAction(c *ui.Context, p theme.Palette, snap *viewSnapshot, hasContent, isRunning, compact bool) {
	padX := float32(16)
	gap := float32(5)
	fontSize := float32(12.5)
	if compact {
		padX = 11
		gap = 4
		fontSize = 11.5
	}
	bluePrimary := ui.Hex("#2563EB")
	blueHover := ui.Hex("#1D4ED8")

	// Running + empty input -> Braun Orange Stop button
	if isRunning && !hasContent {
		stopBtn := ui.Row(c).
			Height(30).
			Padding(0, padX).
			Gap(gap).
			AlignItems(ui.Center).
			Radius(15).
			Background(p.Orange).
			Cursor(ui.CursorPointer).
			Shrink(0).
			Label("停止")
		stopBtn.Children(func() {
			svgIcon(c, "stop", 13.5, p.SubmitInk)
			ui.Text(c, "停止").FontSize(fontSize).FontWeight(700).TextColor(p.SubmitInk).SingleLine()
		})
		if stopBtn.Clicked() {
			v.stopActiveSession(snap)
		}
		return
	}

	// Running + non-empty input -> compact orange Stop + royal blue Queue ("排队")
	if isRunning && hasContent {
		stopIcon := ui.Row(c).
			Size(30, 30).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Radius(15).
			Background(p.Orange).
			Cursor(ui.CursorPointer).
			Shrink(0).
			Tooltip("停止当前生成").
			Label("停止")
		stopIcon.Children(func() {
			svgIcon(c, "stop", 13.5, p.SubmitInk)
		})
		if stopIcon.Clicked() {
			v.stopActiveSession(snap)
		}

		queueBtn := ui.Row(c).
			Height(30).
			Padding(0, padX).
			Gap(gap).
			AlignItems(ui.Center).
			Radius(15).
			Background(bluePrimary).
			Cursor(ui.CursorPointer).
			Shrink(0).
			Label("排队")
		if queueBtn.Hovered() {
			queueBtn.Background(blueHover)
		}
		queueBtn.Children(func() {
			svgIcon(c, "queue", 13.5, p.SubmitInk)
			ui.Text(c, "排队").FontSize(fontSize).FontWeight(700).TextColor(p.SubmitInk).SingleLine()
		})
		if queueBtn.Clicked() {
			v.submitComposer(true)
		}
		return
	}

	// Idle -> Royal Blue "发送" button (#2563EB when enabled, subtle gray when empty — 1:1 Screenshot 2!)
	enabled := hasContent && !snap.Composer.Sending
	bg := ui.Hex("#E1E3E8")
	fg := p.Subtle
	if p.Dark {
		bg = ui.Hex("#272A33")
	}
	if enabled {
		bg = bluePrimary
		fg = ui.Hex("#FFFFFF")
	}
	sendBtn := ui.Row(c).
		Key("composer-send-btn").
		Height(30).
		Padding(0, padX).
		Gap(gap).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Radius(15).
		Background(bg).
		Shrink(0).
		Disabled(!enabled).
		Label("发送")
	if enabled {
		sendBtn.Cursor(ui.CursorPointer).Shadow(0, 2, 6, 0, ui.RGBA(37, 99, 235, 0.28))
		if sendBtn.Hovered() {
			sendBtn.Background(blueHover)
		}
	}
	sendBtn.Children(func() {
		ui.Text(c, "发送").FontSize(fontSize).FontWeight(650).TextColor(fg).SingleLine()
	})
	if sendBtn.Clicked() && enabled {
		v.submitComposer(false)
	}
}
