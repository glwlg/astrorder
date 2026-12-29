package sidebar

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// --- Shared Modal Helpers ---

func renderModalCheckboxRow(c *ui.Context, p theme.Palette, key string, checked, disabled, danger bool, label string, onToggle func(bool)) {
	boxBg := p.CardBg
	boxBorder := p.BorderStrong
	if checked {
		if danger {
			boxBg = p.Red
			boxBorder = p.Red
		} else {
			boxBg = p.Orange
			boxBorder = p.Orange
		}
	}
	fg := p.Ink
	if danger {
		fg = p.Red
	}
	if disabled {
		fg = p.Subtle
	}
	row := ui.ButtonBase(c.Key(key)).
		FillWidth().
		Padding(4, 6).
		Gap(8).
		Radius(6).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Checked(checked).
		Disabled(disabled).
		Label(label)
	if !disabled {
		row.Cursor(ui.CursorPointer)
		if row.Hovered() {
			row.Background(p.CardHover)
		}
	}
	row.Children(func() {
		ui.Box(c).
			Size(15, 15).
			Radius(4).
			Background(boxBg).
			Border(1.2, boxBorder).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Shrink(0).
			Children(func() {
				if checked {
					if ic := theme.Icon("check"); ic != nil {
						ui.Icon(c, ic).FontSize(10.5).TextColor(ui.Hex("#FFFFFF"))
					}
				}
			})
		ui.Text(c, label).FontSize(12).TextColor(fg).Grow(1).MinWidth(0)
	})
	if row.Clicked() && !disabled && onToggle != nil {
		onToggle(!checked)
	}
}

func randomOperationID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixMilli(), hex.EncodeToString(b[:]))
}

func (s *Sidebar) selectCreatedSession(created api.Session) {
	if created.ID == "" || created.AgentID == "" {
		return
	}
	s.store.UpsertSession(created)
	s.store.SetActiveSession(created.AgentID, created.ID)
	if s.cb.OnSelectSession != nil {
		s.cb.OnSelectSession(created.AgentID, created.ID)
	}
}

// --- Direct Fork & Context Branch Actions ---

func (s *Sidebar) forkSessionChatBranch(sess api.Session) {
	if s.client == nil || sess.ID == "" || sess.AgentID == "" {
		return
	}
	s.forkBusyMu.Lock()
	if s.forkBusy {
		s.forkBusyMu.Unlock()
		return
	}
	s.forkBusy = true
	s.forkBusyMu.Unlock()

	go func() {
		defer func() {
			s.forkBusyMu.Lock()
			s.forkBusy = false
			s.forkBusyMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		created, err := s.client.ForkSession(ctx, sess.ID, api.ForkSessionRequest{
			AgentID:        sess.AgentID,
			CreateWorktree: false,
		})
		if err != nil {
			s.store.PushToast("创建聊天分支失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		s.selectCreatedSession(created)
		s.store.PushToast("已创建聊天分支", state.ToastSuccess, 2500*time.Millisecond)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) contextBranchSession(sess api.Session) {
	if s.client == nil || sess.ID == "" || sess.AgentID == "" {
		return
	}
	s.forkBusyMu.Lock()
	if s.forkBusy {
		s.forkBusyMu.Unlock()
		return
	}
	s.forkBusy = true
	s.forkBusyMu.Unlock()

	go func() {
		defer func() {
			s.forkBusyMu.Lock()
			s.forkBusy = false
			s.forkBusyMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		created, err := s.client.BranchSessionWithContext(ctx, sess.ID, api.ContextBranchRequest{
			AgentID: sess.AgentID,
		})
		if err != nil {
			s.store.PushToast("创建续写会话失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		s.selectCreatedSession(created)
		s.store.PushToast("已创建续写新对话", state.ToastSuccess, 2500*time.Millisecond)
		s.requestModalRepaint()
	}()
}

// =========================================================================
// 1. ForkWorktreeDialog (1:1 frontend/src/components/ForkWorktreeDialog.tsx)
// =========================================================================

type forkWtModalState struct {
	mu sync.Mutex

	open             bool
	epoch            int
	session          api.Session
	useContextBranch bool

	branchName     string
	title          string
	baseRef        string
	layout         string // "inside" | "sibling"
	worktreePath   string
	pathCustomized bool
	copyFiles      map[string]bool

	loadingRepo bool
	repoInfo    *api.GitWorktreesResponse
	probeSeq    uint64

	submitting  bool
	submitError string
}

// OpenForkWorktreeDialog opens the native Braun ForkWorktreeDialog for sess.
func (s *Sidebar) OpenForkWorktreeDialog(sess api.Session) {
	var ag api.Agent
	var hasAg bool
	s.store.Read(func(st *state.State) {
		ag, hasAg = st.Agents[sess.AgentID]
	})
	useCtxBranch := hasAg && canonicalAgentKind(ag.Kind) != "codex"
	branch := defaultGeneratedWorktreeBranch("branch")
	wtPath := ""
	if strings.TrimSpace(sess.Workspace) != "" {
		wtPath = computeWorktreePath(sess.Workspace, branch, "inside", "", "")
	}

	s.forkWt.mu.Lock()
	s.forkWt.open = true
	s.forkWt.epoch++
	s.forkWt.session = sess
	s.forkWt.useContextBranch = useCtxBranch
	s.forkWt.branchName = branch
	s.forkWt.title = ""
	s.forkWt.baseRef = ""
	s.forkWt.layout = "inside"
	s.forkWt.worktreePath = wtPath
	s.forkWt.pathCustomized = false
	s.forkWt.copyFiles = make(map[string]bool)
	s.forkWt.repoInfo = nil
	s.forkWt.loadingRepo = s.client != nil && strings.TrimSpace(sess.Workspace) != ""
	s.forkWt.submitting = false
	s.forkWt.submitError = ""
	s.forkWt.probeSeq++
	seq := s.forkWt.probeSeq
	s.forkWt.mu.Unlock()

	s.requestModalRepaint()

	if s.client != nil && strings.TrimSpace(sess.Workspace) != "" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			info, err := s.client.ListGitWorktreesWithStatus(ctx, sess.Workspace, sess.ID, sess.ConnectionID, false)
			s.forkWt.mu.Lock()
			if seq != s.forkWt.probeSeq {
				s.forkWt.mu.Unlock()
				return
			}
			s.forkWt.loadingRepo = false
			if err == nil && info.IsGitRepo {
				cp := info
				s.forkWt.repoInfo = &cp
				if s.forkWt.baseRef == "" {
					if cp.CurrentBranch != "" {
						s.forkWt.baseRef = cp.CurrentBranch
					} else {
						s.forkWt.baseRef = cp.DefaultBranch
					}
				}
				effRoot := cp.MainWorkspace
				if effRoot == "" {
					effRoot = sess.Workspace
				}
				if !s.forkWt.pathCustomized {
					s.forkWt.worktreePath = computeWorktreePath(effRoot, s.forkWt.branchName, s.forkWt.layout, cp.DefaultSiblingBase, cp.DefaultInsideBase)
				}
				for _, f := range cp.CopyableFiles {
					s.forkWt.copyFiles[f.Path] = true
				}
			}
			s.forkWt.mu.Unlock()
			s.requestModalRepaint()
		}()
	}
}

// ForkWorktreeDialogOpen reports whether the ForkWorktreeDialog modal is open.
func (s *Sidebar) ForkWorktreeDialogOpen() bool {
	s.forkWt.mu.Lock()
	defer s.forkWt.mu.Unlock()
	return s.forkWt.open
}

func (s *Sidebar) submitForkWorktree() {
	s.forkWt.mu.Lock()
	if s.forkWt.submitting || strings.TrimSpace(s.forkWt.branchName) == "" {
		s.forkWt.mu.Unlock()
		return
	}
	sess := s.forkWt.session
	useCtx := s.forkWt.useContextBranch
	branch := strings.TrimSpace(s.forkWt.branchName)
	title := strings.TrimSpace(s.forkWt.title)
	wtPath := strings.TrimSpace(s.forkWt.worktreePath)
	baseRef := strings.TrimSpace(s.forkWt.baseRef)
	layout := s.forkWt.layout
	var copyList []string
	for fp, on := range s.forkWt.copyFiles {
		if on {
			copyList = append(copyList, fp)
		}
	}
	sort.Strings(copyList)
	s.forkWt.submitting = true
	s.forkWt.submitError = ""
	s.forkWt.mu.Unlock()
	s.requestModalRepaint()

	if s.client == nil {
		s.forkWt.mu.Lock()
		s.forkWt.submitting = false
		s.forkWt.submitError = "未连接到后端服务"
		s.forkWt.mu.Unlock()
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var created api.Session
		var err error
		if useCtx {
			created, err = s.client.BranchSessionWithContext(ctx, sess.ID, api.ContextBranchRequest{
				AgentID:           sess.AgentID,
				Title:             title,
				CreateWorktree:    true,
				WorktreeBranch:    branch,
				WorktreePath:      wtPath,
				WorktreeBaseRef:   baseRef,
				WorktreeLayout:    layout,
				WorktreeCopyFiles: copyList,
			})
		} else {
			created, err = s.client.ForkSession(ctx, sess.ID, api.ForkSessionRequest{
				AgentID:           sess.AgentID,
				Title:             title,
				CreateWorktree:    true,
				WorktreeBranch:    branch,
				WorktreePath:      wtPath,
				WorktreeBaseRef:   baseRef,
				WorktreeLayout:    layout,
				WorktreeCopyFiles: copyList,
			})
		}
		if err != nil {
			s.forkWt.mu.Lock()
			s.forkWt.submitting = false
			s.forkWt.submitError = err.Error()
			s.forkWt.mu.Unlock()
			s.store.PushToast("创建工作树分支失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		s.forkWt.mu.Lock()
		s.forkWt.submitting = false
		s.forkWt.open = false
		s.forkWt.mu.Unlock()
		s.selectCreatedSession(created)
		msg := "已在新工作树中创建聊天分支"
		if useCtx {
			msg = "已在新工作树中创建交接会话"
		}
		s.store.PushToast(msg, state.ToastSuccess, 3*time.Second)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderForkWorktreeModal(c *ui.Context, p theme.Palette) {
	s.forkWt.mu.Lock()
	open := s.forkWt.open
	epoch := s.forkWt.epoch
	sess := s.forkWt.session
	useCtx := s.forkWt.useContextBranch
	branch := s.forkWt.branchName
	titleVal := s.forkWt.title
	baseRef := s.forkWt.baseRef
	layout := s.forkWt.layout
	wtPath := s.forkWt.worktreePath
	pathCustom := s.forkWt.pathCustomized
	repoInfo := s.forkWt.repoInfo
	copyFiles := make(map[string]bool, len(s.forkWt.copyFiles))
	for k, v := range s.forkWt.copyFiles {
		copyFiles[k] = v
	}
	submitting := s.forkWt.submitting
	submitErr := s.forkWt.submitError
	s.forkWt.mu.Unlock()

	if !open {
		return
	}
	openFlag := true
	ui.DialogBase(c.Key("fork-wt-dialog"), &openFlag, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		shadow := ui.RGBA(18, 19, 24, 0.24)
		if p.Dark {
			shadow = ui.RGBA(0, 0, 0, 0.62)
		}
		modalTitle := "在新工作树中创建聊天分支"
		if useCtx {
			modalTitle = "在新工作树中新建交接会话"
		}
		panel.Width(456).
			Padding(18).
			Gap(11).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 20, 44, -8, shadow).
			Label(modalTitle)

		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, modalTitle).FontSize(14.5).FontWeight(650).TextColor(p.Ink)
			closeBtn := ui.ButtonBase(c.Key("fork-wt-close")).
				Size(26, 26).Radius(6).AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label("关闭分叉弹窗")
			if closeBtn.Hovered() {
				closeBtn.Background(p.CardHover)
			}
			closeBtn.Children(func() {
				if ic := theme.Icon("x"); ic != nil {
					ui.Icon(c, ic).FontSize(14).TextColor(p.Muted)
				}
			})
			if closeBtn.Clicked() && !submitting {
				openFlag = false
			}
		})

		if sess.Workspace != "" {
			ui.Text(c, "源工作区："+sess.Workspace).FontSize(11).Font("monospace").TextColor(p.Muted)
		}
		if useCtx {
			ui.Text(c, "将在独立 Git Worktree 中创建新会话，并携带当前会话的本地上下文摘要，不影响原会话与主目录。").
				FontSize(11.5).TextColor(p.Muted)
		}

		effRoot := sess.Workspace
		var siblingBase, insideBase string
		if repoInfo != nil {
			if repoInfo.MainWorkspace != "" {
				effRoot = repoInfo.MainWorkspace
			}
			siblingBase = repoInfo.DefaultSiblingBase
			insideBase = repoInfo.DefaultInsideBase
		}

		// Branch name input
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "分支名称").FontSize(12).FontWeight(600).TextColor(p.Ink)
			brBuf := branch
			brIn := ui.TextInput(c.Key(fmt.Sprintf("fork-wt-br-%d", epoch)), &brBuf).
				FillWidth().
				Placeholder("如 feature/my-branch").
				Label("分叉分支名称").
				Disabled(submitting)
			if brIn.Changed() {
				s.forkWt.mu.Lock()
				s.forkWt.branchName = brBuf
				if !pathCustom && effRoot != "" {
					s.forkWt.worktreePath = computeWorktreePath(effRoot, strings.TrimSpace(brBuf), layout, siblingBase, insideBase)
				}
				s.forkWt.mu.Unlock()
			}
		})

		// Optional title
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "会话标题（可选）").FontSize(12).FontWeight(600).TextColor(p.Ink)
			tBuf := titleVal
			tIn := ui.TextInput(c.Key(fmt.Sprintf("fork-wt-title-%d", epoch)), &tBuf).
				FillWidth().
				Placeholder("留空则自动命名为「原会话 (分叉)」").
				Label("分叉会话标题").
				Disabled(submitting)
			if tIn.Changed() {
				s.forkWt.mu.Lock()
				s.forkWt.title = tBuf
				s.forkWt.mu.Unlock()
			}
		})

		// Base branch select (when repo branches available)
		if repoInfo != nil && len(repoInfo.Branches) > 0 {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "基于分支（基线）").FontSize(12).FontWeight(600).TextColor(p.Ink)
				baseVal := baseRef
				sel := ui.SelectBase(c.Key("fork-wt-base-sel"), &baseVal)
				curLbl := baseVal
				if curLbl == "" {
					curLbl = "默认当前 HEAD"
				}
				sel.Trigger.FillWidth().Height(30).Padding(0, 10).Radius(7).
					Background(p.WellBg).Border(1, p.Border).AlignItems(ui.Center).Justify(ui.SpaceBetween).
					Cursor(ui.CursorPointer).Label("选择基线分支").Disabled(submitting).
					Children(func() {
						ui.Text(c, curLbl).FontSize(12).Font("monospace").TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
						if ic := theme.Icon("chevron-down"); ic != nil {
							ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
						}
					})
				sel.Popup(func(pop ui.Element) {
					pop.MarginTop(4).Padding(4).Radius(8).Background(p.CardBg).Border(1, p.BorderStrong).MaxHeight(200)
					for _, b := range repoInfo.Branches {
						lbl := b.Name
						if b.IsCurrent {
							lbl += "（当前）"
						}
						it := sel.Item(b.Name).Padding(6, 9).Radius(6).Cursor(ui.CursorPointer)
						if it.Highlighted() {
							it.Background(p.CardHover)
						}
						it.Children(func() {
							ui.Text(c, lbl).FontSize(12).Font("monospace").TextColor(p.Ink).SingleLine()
						})
					}
				})
				if sel.Trigger.Changed() {
					s.forkWt.mu.Lock()
					s.forkWt.baseRef = baseVal
					s.forkWt.mu.Unlock()
				}
			})
		}

		// Directory layout segmented toggle
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "目录策略").FontSize(12).FontWeight(600).TextColor(p.Ink)
			ui.Row(c).Gap(4).Padding(2).Radius(8).Background(p.WellBg).Border(1, p.Border).Children(func() {
				layouts := []struct{ id, label string }{
					{"inside", "仓内 .worktrees/"},
					{"sibling", "同级 -worktrees/"},
				}
				for _, opt := range layouts {
					active := layout == opt.id
					btn := ui.ButtonBase(c.Key("fork-wt-layout-"+opt.id)).
						Height(24).Padding(0, 9).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).
						Label(opt.label).Disabled(submitting)
					if active {
						btn.Background(p.CardBg).Border(1, p.BorderStrong)
					}
					btn.Children(func() {
						fg := p.Muted
						if active {
							fg = p.Ink
						}
						ui.Text(c, opt.label).FontSize(11).TextColor(fg).SingleLine()
					})
					if btn.Clicked() {
						s.forkWt.mu.Lock()
						s.forkWt.layout = opt.id
						if !s.forkWt.pathCustomized && effRoot != "" {
							s.forkWt.worktreePath = computeWorktreePath(effRoot, strings.TrimSpace(s.forkWt.branchName), opt.id, siblingBase, insideBase)
						}
						s.forkWt.mu.Unlock()
					}
				}
			})
		})

		// Worktree path input
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "工作树目录").FontSize(12).FontWeight(600).TextColor(p.Ink)
			pBuf := wtPath
			pIn := ui.TextInput(c.Key(fmt.Sprintf("fork-wt-path-%d", epoch)), &pBuf).
				FillWidth().
				Placeholder("自动生成或手动指定目录").
				Label("工作树目录路径").
				Disabled(submitting)
			if pIn.Changed() {
				s.forkWt.mu.Lock()
				s.forkWt.pathCustomized = true
				s.forkWt.worktreePath = pBuf
				s.forkWt.mu.Unlock()
			}
		})

		// Copyable ignored files checkboxes
		if repoInfo != nil && len(repoInfo.CopyableFiles) > 0 {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "同步本地忽略配置").FontSize(12).FontWeight(600).TextColor(p.Ink)
				for _, f := range repoInfo.CopyableFiles {
					fp := f.Path
					checked := copyFiles[fp]
					renderModalCheckboxRow(c, p, "fork-wt-cf-"+fp, checked, submitting, false, fp, func(next bool) {
						s.forkWt.mu.Lock()
						if next {
							s.forkWt.copyFiles[fp] = true
						} else {
							delete(s.forkWt.copyFiles, fp)
						}
						s.forkWt.mu.Unlock()
					})
				}
			})
		}

		if submitErr != "" {
			ui.Text(c, submitErr).FontSize(11.5).TextColor(p.Red)
		}

		// Footer buttons
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).MarginTop(4).Children(func() {
			cancelBtn := ui.ButtonBase(c.Key("fork-wt-cancel")).
				Height(30).Padding(0, 12).Radius(7).Background(p.CardBg).Border(1, p.Border).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("取消分叉").Disabled(submitting)
			if cancelBtn.Hovered() {
				cancelBtn.Background(p.CardHover)
			}
			cancelBtn.Children(func() {
				ui.Text(c, "取消").FontSize(12).TextColor(p.Ink)
			})
			if cancelBtn.Clicked() {
				openFlag = false
			}

			canSubmit := !submitting && strings.TrimSpace(branch) != ""
			okLabel := "创建分支"
			if submitting {
				okLabel = "创建中…"
			}
			okBtn := ui.ButtonBase(c.Key("fork-wt-submit")).
				Height(30).Padding(0, 14).Radius(7).Background(p.Orange).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("确认创建分叉").Disabled(!canSubmit)
			if !canSubmit {
				okBtn.Opacity(0.5)
			}
			okBtn.Children(func() {
				ui.Text(c, okLabel).FontSize(12).FontWeight(600).TextColor(p.SubmitInk)
			})
			if okBtn.Clicked() && canSubmit {
				s.submitForkWorktree()
			}
		})
	})

	if !openFlag && !submitting {
		s.forkWt.mu.Lock()
		s.forkWt.open = false
		s.forkWt.mu.Unlock()
	}
}

// =========================================================================
// 2. HandoffDialog (1:1 frontend/src/components/HandoffDialog.tsx)
// =========================================================================

type handoffModalState struct {
	mu sync.Mutex

	open    bool
	epoch   int
	source  api.Session
	targets []api.Agent

	agentID        string
	models         []api.ModelChoice
	groupedModels  []state.ModelGroup
	modelKey       string
	effort         string
	loadingModels  bool
	modelError     string
	modelSeq       uint64

	archiveSource    bool
	sourceSchedules  []api.SessionSchedule
	schedulesLoaded  bool
	migrateSchedules bool
	schedSeq         uint64

	submitting  bool
	operationID string
	submitError string
}

// OpenHandoffDialog opens the native Braun HandoffDialog ("转交会话" / "交接会话").
func (s *Sidebar) OpenHandoffDialog(sess api.Session) {
	agents := make(map[string]api.Agent)
	enabledPlugins := make(map[string]bool)
	var allSessions []api.Session
	s.store.Read(func(st *state.State) {
		for k, v := range st.Agents {
			agents[k] = v
		}
		for k, v := range st.EnabledPlugins {
			enabledPlugins[k] = v
		}
		for _, item := range st.Sessions {
			allSessions = append(allSessions, item)
		}
	})

	targets := sessionHandoffTargets(sess, agents, enabledPlugins)
	initialAgentID := ""
	for _, ag := range targets {
		if ag.ID == sess.AgentID {
			initialAgentID = ag.ID
			break
		}
	}
	if initialAgentID == "" && len(targets) > 0 {
		initialAgentID = targets[0].ID
	}

	s.handoff.mu.Lock()
	s.handoff.open = true
	s.handoff.epoch++
	s.handoff.source = sess
	s.handoff.targets = targets
	s.handoff.agentID = initialAgentID
	s.handoff.models = nil
	s.handoff.groupedModels = nil
	s.handoff.modelKey = ""
	s.handoff.effort = ""
	s.handoff.loadingModels = false
	s.handoff.modelError = ""
	s.handoff.archiveSource = true
	s.handoff.sourceSchedules = nil
	s.handoff.schedulesLoaded = s.client == nil
	s.handoff.migrateSchedules = true
	s.handoff.submitting = false
	s.handoff.operationID = ""
	s.handoff.submitError = ""
	s.handoff.schedSeq++
	schedSeq := s.handoff.schedSeq
	s.handoff.mu.Unlock()

	s.requestModalRepaint()

	if s.client != nil {
		// Probe source schedules
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			items, err := s.client.ListSessionSchedules(ctx, sess.ID, sess.AgentID)
			s.handoff.mu.Lock()
			if schedSeq == s.handoff.schedSeq {
				s.handoff.schedulesLoaded = true
				if err == nil {
					s.handoff.sourceSchedules = items
				}
			}
			s.handoff.mu.Unlock()
			s.requestModalRepaint()
		}()

		if initialAgentID != "" {
			s.loadHandoffModels(initialAgentID, allSessions)
		}
	}
}

// HandoffDialogOpen reports whether the HandoffDialog modal is currently open.
func (s *Sidebar) HandoffDialogOpen() bool {
	s.handoff.mu.Lock()
	defer s.handoff.mu.Unlock()
	return s.handoff.open
}

func (s *Sidebar) loadHandoffModels(targetAgentID string, sessions []api.Session) {
	if s.client == nil || strings.TrimSpace(targetAgentID) == "" {
		return
	}
	s.handoff.mu.Lock()
	var targetAg api.Agent
	for _, ag := range s.handoff.targets {
		if ag.ID == targetAgentID {
			targetAg = ag
			break
		}
	}
	src := s.handoff.source
	isAgy := canonicalAgentKind(targetAg.Kind) == "antigravity"
	canProbe := isAgy || canonicalAgentKind(targetAg.Kind) == "codex"
	probeSessID := ""
	for _, sess := range sessions {
		if sess.AgentID == targetAgentID && !sess.Archived {
			probeSessID = sess.ID
			break
		}
	}
	if probeSessID == "" {
		for _, sess := range sessions {
			if sess.AgentID == targetAgentID {
				probeSessID = sess.ID
				break
			}
		}
	}
	if probeSessID == "" && canProbe {
		probeSessID = "__probe__"
	}
	if probeSessID == "" {
		s.handoff.models = nil
		s.handoff.groupedModels = nil
		s.handoff.loadingModels = false
		s.handoff.modelError = "目标 Agent 尚无会话，无法读取可用模型。"
		s.handoff.mu.Unlock()
		s.requestModalRepaint()
		return
	}
	s.handoff.modelSeq++
	seq := s.handoff.modelSeq
	s.handoff.loadingModels = true
	s.handoff.modelError = ""
	s.handoff.models = nil
	s.handoff.groupedModels = nil
	s.handoff.modelKey = ""
	s.handoff.effort = ""
	s.handoff.mu.Unlock()
	s.requestModalRepaint()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		items, err := s.client.ListSessionModels(ctx, probeSessID, targetAgentID)
		s.handoff.mu.Lock()
		if seq != s.handoff.modelSeq {
			s.handoff.mu.Unlock()
			return
		}
		s.handoff.loadingModels = false
		if err != nil {
			s.handoff.modelError = "读取可用模型失败：" + err.Error()
			s.handoff.mu.Unlock()
			s.requestModalRepaint()
			return
		}
		s.handoff.models = items
		groups := state.GroupModelsWithOptions(items, nil, state.GroupModelsOptions{
			TreatAllAsAntigravity: isAgy,
		})
		s.handoff.groupedModels = groups

		// Auto-preselect matching source model & effort (or first available group for quick handoff).
		var matched *state.ModelGroup
		srcModel := strings.TrimSpace(src.SelectedModel)
		if targetAgentID == src.AgentID && srcModel != "" {
			for i := range groups {
				g := &groups[i]
				if g.Key == srcModel || g.BaseModel == srcModel || g.DefaultVariant.Model == srcModel {
					matched = g
					break
				}
				for _, v := range g.Variants {
					if v.ModelID == srcModel || v.Choice.Model == srcModel {
						matched = g
						break
					}
				}
				if matched != nil {
					break
				}
			}
		}
		if matched == nil && len(groups) > 0 {
			matched = &groups[0]
		}
		if matched != nil {
			s.handoff.modelKey = matched.Key
			if isAgy {
				if matched.IsGrouped && len(matched.Variants) > 1 {
					_, parsedEff := state.ParseAntigravityModelID(srcModel)
					chosenEff := matched.Variants[0].Effort
					for _, v := range matched.Variants {
						if v.Choice.Model == srcModel || (parsedEff != "" && v.Effort == parsedEff) {
							chosenEff = v.Effort
							break
						}
					}
					if chosenEff == "" {
						_, _, defEff := state.ResolveModelID(*matched, "")
						chosenEff = defEff
					}
					s.handoff.effort = chosenEff
				} else {
					s.handoff.effort = ""
				}
			} else {
				eff := state.NormalizeEffort(src.SelectedReasoningEffort)
				if eff == "" {
					eff = "medium"
				}
				s.handoff.effort = eff
			}
		}
		s.handoff.mu.Unlock()
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) submitHandoff() {
	s.handoff.mu.Lock()
	if s.handoff.submitting {
		s.handoff.mu.Unlock()
		return
	}
	src := s.handoff.source
	targetID := s.handoff.agentID
	var targetAg api.Agent
	foundTarget := false
	for _, ag := range s.handoff.targets {
		if ag.ID == targetID {
			targetAg = ag
			foundTarget = true
			break
		}
	}
	var selGroup *state.ModelGroup
	for i := range s.handoff.groupedModels {
		if s.handoff.groupedModels[i].Key == s.handoff.modelKey {
			cp := s.handoff.groupedModels[i]
			selGroup = &cp
			break
		}
	}
	isAgy := canonicalAgentKind(targetAg.Kind) == "antigravity"
	showEffort := !isAgy || (selGroup != nil && selGroup.IsGrouped && len(selGroup.Variants) > 1)
	effort := s.handoff.effort
	archiveSrc := s.handoff.archiveSource
	migrateSched := s.handoff.migrateSchedules && len(s.handoff.sourceSchedules) > 0
	if !foundTarget || selGroup == nil || (showEffort && effort == "") {
		s.handoff.mu.Unlock()
		return
	}
	provider, modelID, _ := state.ResolveModelID(*selGroup, effort)
	wireEffort := effort
	if isAgy {
		wireEffort = ""
	}
	opID := randomOperationID("handoff")
	s.handoff.submitting = true
	s.handoff.operationID = opID
	s.handoff.submitError = ""
	s.handoff.mu.Unlock()
	s.requestModalRepaint()

	if s.client == nil {
		s.handoff.mu.Lock()
		s.handoff.submitting = false
		s.handoff.submitError = "未连接到后端服务"
		s.handoff.mu.Unlock()
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		created, err := s.client.HandoffSessionWithOptions(ctx, src.ID, api.HandoffSessionRequest{
			OperationID:      opID,
			SourceAgentID:    src.AgentID,
			TargetAgentID:    targetAg.ID,
			Provider:         provider,
			Model:            modelID,
			Effort:           wireEffort,
			ArchiveSource:    archiveSrc,
			MigrateSchedules: migrateSched,
		})
		if err != nil {
			s.handoff.mu.Lock()
			s.handoff.submitting = false
			s.handoff.operationID = ""
			s.handoff.submitError = err.Error()
			s.handoff.mu.Unlock()
			s.store.PushToast("会话转交失败："+err.Error(), state.ToastError, 4*time.Second)
			s.requestModalRepaint()
			return
		}
		if archiveSrc {
			s.store.Update(func(st *state.State) {
				key := src.Key()
				if cur, ok := st.Sessions[key]; ok {
					cur.Archived = true
					cur.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
					st.Sessions[key] = cur
				}
			})
		}
		s.handoff.mu.Lock()
		s.handoff.submitting = false
		s.handoff.operationID = ""
		s.handoff.open = false
		s.handoff.mu.Unlock()

		s.selectCreatedSession(created.Session)
		msg := fmt.Sprintf("已转交给 %s", formatNewSessionAgentLabel(targetAg))
		if created.MigratedSchedulesCount > 0 {
			msg = fmt.Sprintf("已转交给 %s（同步交接 %d 个定时任务）", formatNewSessionAgentLabel(targetAg), created.MigratedSchedulesCount)
		}
		s.store.PushToast(msg, state.ToastSuccess, 3500*time.Millisecond)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) cancelInFlightHandoff() {
	s.handoff.mu.Lock()
	opID := s.handoff.operationID
	s.handoff.mu.Unlock()
	if opID == "" || s.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, _ = s.client.CancelHandoff(ctx, opID)
	}()
}

func (s *Sidebar) renderHandoffModal(c *ui.Context, p theme.Palette, snap *sidebarSnapshot) {
	s.handoff.mu.Lock()
	open := s.handoff.open
	src := s.handoff.source
	targets := append([]api.Agent(nil), s.handoff.targets...)
	agentID := s.handoff.agentID
	groupedModels := append([]state.ModelGroup(nil), s.handoff.groupedModels...)
	modelKey := s.handoff.modelKey
	effort := s.handoff.effort
	loadingModels := s.handoff.loadingModels
	modelErr := s.handoff.modelError
	archiveSrc := s.handoff.archiveSource
	srcScheds := append([]api.SessionSchedule(nil), s.handoff.sourceSchedules...)
	schedLoaded := s.handoff.schedulesLoaded
	migrateSched := s.handoff.migrateSchedules
	submitting := s.handoff.submitting
	submitErr := s.handoff.submitError
	s.handoff.mu.Unlock()

	if !open {
		return
	}

	var selTarget *api.Agent
	for i := range targets {
		if targets[i].ID == agentID {
			selTarget = &targets[i]
			break
		}
	}
	isAgy := selTarget != nil && canonicalAgentKind(selTarget.Kind) == "antigravity"
	var selGroup *state.ModelGroup
	for i := range groupedModels {
		if groupedModels[i].Key == modelKey {
			selGroup = &groupedModels[i]
			break
		}
	}
	agyNeedsEffort := isAgy && selGroup != nil && selGroup.IsGrouped && len(selGroup.Variants) > 1
	showEffort := !isAgy || agyNeedsEffort
	effortOpts := state.CanonicalEfforts
	if agyNeedsEffort {
		effortOpts = make([]state.EffortOption, 0, len(selGroup.Variants))
		for _, v := range selGroup.Variants {
			effortOpts = append(effortOpts, state.EffortOption{Value: v.Effort, Label: v.Label})
		}
	}

	openFlag := true
	ui.DialogBase(c.Key("handoff-dialog"), &openFlag, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		shadow := ui.RGBA(18, 19, 24, 0.24)
		if p.Dark {
			shadow = ui.RGBA(0, 0, 0, 0.62)
		}
		panel.Width(440).
			Padding(18).
			Gap(12).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 20, 44, -8, shadow).
			Label("交接会话")

		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "交接会话").FontSize(14.5).FontWeight(650).TextColor(p.Ink)
			closeBtn := ui.ButtonBase(c.Key("handoff-close")).
				Size(26, 26).Radius(6).AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label("关闭交接弹窗")
			if closeBtn.Hovered() {
				closeBtn.Background(p.CardHover)
			}
			closeBtn.Children(func() {
				if ic := theme.Icon("x"); ic != nil {
					ui.Icon(c, ic).FontSize(14).TextColor(p.Muted)
				}
			})
			if closeBtn.Clicked() && !submitting {
				openFlag = false
			}
		})

		ui.Text(c, "源会话："+displaySessionTitle(src)).FontSize(11.5).TextColor(p.Muted).SingleLine().Ellipsis("…")

		// 1. Target Agent picker
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			ui.Text(c, "目标 Agent").FontSize(12).FontWeight(600).TextColor(p.Ink)
			if len(targets) == 0 {
				ui.Text(c, "同一环境暂无可用的目标 Agent").FontSize(12).TextColor(p.Red)
			} else {
				agVal := agentID
				sel := ui.SelectBase(c.Key("handoff-agent-sel"), &agVal)
				curLbl := "请选择 Agent"
				if selTarget != nil {
					curLbl = formatNewSessionAgentLabel(*selTarget)
					if selTarget.ID == src.AgentID {
						curLbl += "（当前 · 新开会话）"
					}
				}
				sel.Trigger.FillWidth().Height(32).Padding(0, 10).Gap(7).Radius(8).
					Background(p.WellBg).Border(1, p.Border).AlignItems(ui.Center).Justify(ui.SpaceBetween).
					Cursor(ui.CursorPointer).Label("目标 Agent").Disabled(submitting).
					Children(func() {
						if selTarget != nil {
							if bmp := theme.AgentBrandBitmap(selTarget.Kind, p.Dark); bmp != nil {
								ui.Image(c, bmp).Size(15, 15).Fit(ui.Contain).Shrink(0)
							}
						}
						ui.Text(c, curLbl).FontSize(12).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						if ic := theme.Icon("chevron-down"); ic != nil {
							ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
						}
					})
				sel.Popup(func(pop ui.Element) {
					pop.MarginTop(4).Padding(4).Radius(9).Background(p.CardBg).Border(1, p.BorderStrong).MaxHeight(220)
					for _, ag := range targets {
						lbl := formatNewSessionAgentLabel(ag)
						if ag.ID == src.AgentID {
							lbl += "（当前 · 新开会话）"
						}
						it := sel.Item(ag.ID).Padding(6, 9).Radius(6).Gap(7).AlignItems(ui.Center).Cursor(ui.CursorPointer)
						if it.Highlighted() {
							it.Background(p.CardHover)
						}
						it.Children(func() {
							if bmp := theme.AgentBrandBitmap(ag.Kind, p.Dark); bmp != nil {
								ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Shrink(0)
							}
							ui.Text(c, lbl).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1)
						})
					}
				})
				if sel.Trigger.Changed() && agVal != agentID {
					s.handoff.mu.Lock()
					s.handoff.agentID = agVal
					s.handoff.mu.Unlock()
					var allSessions []api.Session
					s.store.Read(func(st *state.State) {
						for _, item := range st.Sessions {
							allSessions = append(allSessions, item)
						}
					})
					s.loadHandoffModels(agVal, allSessions)
				}
			}
		})

		// 2. Model picker
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			ui.Text(c, "模型").FontSize(12).FontWeight(600).TextColor(p.Ink)
			mVal := modelKey
			sel := ui.SelectBase(c.Key("handoff-model-sel"), &mVal)
			curLbl := "请选择模型"
			if loadingModels {
				curLbl = "正在读取模型…"
			} else if selGroup != nil {
				curLbl = selGroup.BaseName
			}
			disabled := submitting || agentID == "" || loadingModels || len(groupedModels) == 0
			sel.Trigger.FillWidth().Height(32).Padding(0, 10).Gap(6).Radius(8).
				Background(p.WellBg).Border(1, p.Border).AlignItems(ui.Center).Justify(ui.SpaceBetween).
				Cursor(ui.CursorPointer).Label("交接模型").Disabled(disabled).
				Children(func() {
					ui.Text(c, curLbl).FontSize(12).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
					if ic := theme.Icon("chevron-down"); ic != nil {
						ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
					}
				})
			sel.Popup(func(pop ui.Element) {
				pop.MarginTop(4).Padding(4).Radius(9).Background(p.CardBg).Border(1, p.BorderStrong).MaxHeight(220)
				for _, g := range groupedModels {
					it := sel.Item(g.Key).Padding(6, 9).Radius(6).Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
					if it.Highlighted() {
						it.Background(p.CardHover)
					}
					it.Children(func() {
						ui.Text(c, g.BaseName).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1)
						if g.Provider != "" {
							ui.Text(c, g.Provider).FontSize(10.5).TextColor(p.Subtle).SingleLine()
						}
					})
				}
			})
			if sel.Trigger.Changed() {
				s.handoff.mu.Lock()
				s.handoff.modelKey = mVal
				if isAgy {
					var nextGrp *state.ModelGroup
					for i := range s.handoff.groupedModels {
						if s.handoff.groupedModels[i].Key == mVal {
							nextGrp = &s.handoff.groupedModels[i]
							break
						}
					}
					if nextGrp != nil && nextGrp.IsGrouped && len(nextGrp.Variants) > 1 {
						_, _, resolvedEff := state.ResolveModelID(*nextGrp, s.handoff.effort)
						if resolvedEff == "" {
							resolvedEff = nextGrp.Variants[0].Effort
						}
						s.handoff.effort = resolvedEff
					} else {
						s.handoff.effort = ""
					}
				}
				s.handoff.mu.Unlock()
			}
			if modelErr != "" {
				ui.Text(c, modelErr).FontSize(11.5).TextColor(p.Red)
			}
		})

		// 3. Reasoning effort segmented pills
		if showEffort && len(effortOpts) > 0 {
			ui.Column(c).FillWidth().Gap(5).Children(func() {
				ui.Text(c, "思考程度").FontSize(12).FontWeight(600).TextColor(p.Ink)
				ui.Row(c).FillWidth().Gap(5).Children(func() {
					for _, opt := range effortOpts {
						active := effort == opt.Value
						btn := ui.ButtonBase(c.Key("handoff-eff-"+opt.Value)).
							Grow(1).Height(28).Radius(7).AlignItems(ui.Center).Justify(ui.Center).
							Cursor(ui.CursorPointer).Label("思考程度：" + opt.Label).Disabled(submitting)
						if active {
							btn.Background(p.OrangeSoft).Border(1.5, p.Orange)
						} else if btn.Hovered() {
							btn.Background(p.CardHover).Border(1, p.BorderStrong)
						} else {
							btn.Background(p.WellBg).Border(1, p.Border)
						}
						btn.Children(func() {
							fg := p.Muted
							if active {
								fg = p.Orange
							}
							ui.Text(c, opt.Label).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine()
						})
						if btn.Clicked() {
							val := opt.Value
							s.handoff.mu.Lock()
							s.handoff.effort = val
							s.handoff.mu.Unlock()
						}
					}
				})
			})
		}

		// 4. Schedule migration & archive source checkboxes
		schedLabel := "正在检查原会话的定时任务…"
		if schedLoaded {
			if len(srcScheds) > 0 {
				var names []string
				for i := 0; i < len(srcScheds) && i < 2; i++ {
					names = append(names, srcScheds[i].Name)
				}
				suffix := strings.Join(names, "、")
				if len(srcScheds) > 2 {
					suffix += " 等"
				}
				schedLabel = fmt.Sprintf("同时将原会话的 %d 个定时任务交接给新会话（%s）", len(srcScheds), suffix)
			} else {
				schedLabel = "同时交接原会话的定时任务（当前会话暂无定时任务）"
			}
		}
		renderModalCheckboxRow(
			c, p, "handoff-migrate-sched",
			len(srcScheds) > 0 && migrateSched,
			submitting || (schedLoaded && len(srcScheds) == 0),
			false,
			schedLabel,
			func(next bool) {
				s.handoff.mu.Lock()
				s.handoff.migrateSchedules = next
				s.handoff.mu.Unlock()
			},
		)

		renderModalCheckboxRow(
			c, p, "handoff-archive-src",
			archiveSrc,
			submitting,
			false,
			"交接完成后自动归档原会话并释放内存（保留历史与 Token 统计）",
			func(next bool) {
				s.handoff.mu.Lock()
				s.handoff.archiveSource = next
				s.handoff.mu.Unlock()
			},
		)

		if archiveSrc && len(srcScheds) > 0 && !migrateSched {
			ui.Text(c, "提示：未勾选定时任务交接时，原会话归档后其定时任务会自动暂停且不再执行。").
				FontSize(11).TextColor(p.Muted)
		}
		if submitErr != "" {
			ui.Text(c, submitErr).FontSize(11.5).TextColor(p.Red)
		}

		// Footer
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).MarginTop(4).Children(func() {
			if submitting {
				abortBtn := ui.ButtonBase(c.Key("handoff-abort")).
					Height(30).Padding(0, 12).Radius(7).Background(p.RedSoft).Border(1, p.Red.Alpha(0.4)).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("取消交接")
				abortBtn.Children(func() {
					ui.Text(c, "取消交接").FontSize(12).FontWeight(600).TextColor(p.Red)
				})
				if abortBtn.Clicked() {
					s.cancelInFlightHandoff()
				}
			} else {
				cancelBtn := ui.ButtonBase(c.Key("handoff-cancel")).
					Height(30).Padding(0, 12).Radius(7).Background(p.CardBg).Border(1, p.Border).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("取消")
				if cancelBtn.Hovered() {
					cancelBtn.Background(p.CardHover)
				}
				cancelBtn.Children(func() {
					ui.Text(c, "取消").FontSize(12).TextColor(p.Ink)
				})
				if cancelBtn.Clicked() {
					openFlag = false
				}
			}

			canSubmit := !submitting && agentID != "" && modelKey != "" && (!showEffort || effort != "")
			btnText := "交接"
			if submitting {
				btnText = "交接中…"
			}
			okBtn := ui.ButtonBase(c.Key("handoff-submit")).
				Height(30).Padding(0, 14).Radius(7).Background(p.Orange).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("确认交接").Disabled(!canSubmit)
			if !canSubmit {
				okBtn.Opacity(0.5)
			}
			okBtn.Children(func() {
				ui.Text(c, btnText).FontSize(12).FontWeight(600).TextColor(p.SubmitInk)
			})
			if okBtn.Clicked() && canSubmit {
				s.submitHandoff()
			}
		})
	})

	if !openFlag && !submitting {
		s.handoff.mu.Lock()
		s.handoff.open = false
		s.handoff.mu.Unlock()
	}
	_ = snap
}

// =========================================================================
// 3. MoveSessionModal (1:1 SessionRail.tsx:645-736 & 2201-2283)
// =========================================================================

type moveCandidateProject struct {
	Workspace  string
	Label      string
	ProjectKey string
}

type moveSessModalState struct {
	mu sync.Mutex

	open          bool
	epoch         int
	target        api.Session
	candidates    []moveCandidateProject
	workspace     string
	useCustomPath bool
	submitting    bool
	submitError   string
}

func (s *Sidebar) OpenMoveSessionModal(sess api.Session) {
	now := time.Now()
	snap := captureSidebarSnapshot(s.store, now)

	targetConn := strings.TrimSpace(sess.ConnectionID)
	if targetConn == "" {
		if ag, ok := snap.Agents[sess.AgentID]; ok {
			targetConn = strings.TrimSpace(ag.ConnectionID)
		}
	}
	targetNormConn := normalizeAgentEnv(targetConn)
	curNormWS := normalizeWorkspacePath(sess.Workspace)

	seen := make(map[string]bool)
	var candidates []moveCandidateProject
	addCand := func(ws, label, conn, projKey string) {
		ws = strings.TrimSpace(ws)
		if ws == "" {
			return
		}
		if normalizeAgentEnv(conn) != targetNormConn {
			return
		}
		norm := normalizeWorkspacePath(ws)
		if norm == "" || norm == curNormWS || seen[norm] {
			return
		}
		seen[norm] = true
		disp := strings.TrimSpace(label)
		if disp == "" {
			disp = workspaceBasename(ws)
		}
		fullLbl := disp
		if disp != ws {
			fullLbl = fmt.Sprintf("%s (%s)", disp, ws)
		}
		candidates = append(candidates, moveCandidateProject{
			Workspace:  ws,
			Label:      fullLbl,
			ProjectKey: projKey,
		})
	}

	s.store.Read(func(st *state.State) {
		for _, pr := range st.Projects {
			if pr.ProjectID == "__no_project__" {
				continue
			}
			conn := pr.ConnectionID
			if conn == "" && pr.AgentID != "" {
				conn = snap.Agents[pr.AgentID].ConnectionID
			}
			addCand(pr.Workspace, pr.ProjectName, conn, "")
		}
	})
	for i := range snap.Projects {
		g := &snap.Projects[i]
		conn := effectiveProjectConnectionID(g, snap.Agents)
		addCand(g.Workspace, g.Label, conn, g.Key)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return strings.ToLower(candidates[i].Label) < strings.ToLower(candidates[j].Label)
	})

	s.moveSess.mu.Lock()
	s.moveSess.open = true
	s.moveSess.epoch++
	s.moveSess.target = sess
	s.moveSess.candidates = candidates
	s.moveSess.workspace = ""
	s.moveSess.useCustomPath = len(candidates) == 0
	s.moveSess.submitting = false
	s.moveSess.submitError = ""
	s.moveSess.mu.Unlock()
	s.requestModalRepaint()
}

func (s *Sidebar) MoveSessionModalOpen() bool {
	s.moveSess.mu.Lock()
	defer s.moveSess.mu.Unlock()
	return s.moveSess.open
}

func (s *Sidebar) submitMoveSession() {
	s.moveSess.mu.Lock()
	if s.moveSess.submitting {
		s.moveSess.mu.Unlock()
		return
	}
	target := s.moveSess.target
	nextWS := strings.TrimSpace(s.moveSess.workspace)
	if nextWS == "" || normalizeWorkspacePath(nextWS) == normalizeWorkspacePath(target.Workspace) {
		s.moveSess.mu.Unlock()
		return
	}
	var matchedProjKey string
	for _, item := range s.moveSess.candidates {
		if normalizeWorkspacePath(item.Workspace) == normalizeWorkspacePath(nextWS) {
			matchedProjKey = item.ProjectKey
			break
		}
	}
	s.moveSess.submitting = true
	s.moveSess.submitError = ""
	s.moveSess.mu.Unlock()
	s.requestModalRepaint()

	if s.client == nil {
		s.moveSess.mu.Lock()
		s.moveSess.submitting = false
		s.moveSess.submitError = "未连接到后端服务"
		s.moveSess.mu.Unlock()
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		updated, err := s.client.UpdateSession(ctx, target.ID, api.UpdateSessionRequest{
			AgentID:   target.AgentID,
			Workspace: &nextWS,
		})
		if err != nil {
			s.moveSess.mu.Lock()
			s.moveSess.submitting = false
			s.moveSess.submitError = err.Error()
			s.moveSess.mu.Unlock()
			s.store.PushToast("移动会话项目失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		if updated.ID == "" {
			updated = target
			updated.Workspace = nextWS
		}
		s.store.UpsertSession(updated)
		if matchedProjKey != "" {
			s.store.SetProjectCollapsed(matchedProjKey, false)
		}
		s.moveSess.mu.Lock()
		s.moveSess.submitting = false
		s.moveSess.open = false
		s.moveSess.mu.Unlock()
		targetName := updated.ProjectName
		if targetName == "" {
			targetName = workspaceBasename(nextWS)
		}
		s.store.PushToast(fmt.Sprintf("已将「%s」移动到 %s", displaySessionTitle(updated), targetName), state.ToastSuccess, 3*time.Second)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderMoveSessionModal(c *ui.Context, p theme.Palette) {
	s.moveSess.mu.Lock()
	open := s.moveSess.open
	epoch := s.moveSess.epoch
	target := s.moveSess.target
	candidates := append([]moveCandidateProject(nil), s.moveSess.candidates...)
	ws := s.moveSess.workspace
	customPath := s.moveSess.useCustomPath
	submitting := s.moveSess.submitting
	submitErr := s.moveSess.submitError
	s.moveSess.mu.Unlock()

	if !open {
		return
	}
	openFlag := true
	ui.DialogBase(c.Key("move-sess-dialog"), &openFlag, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		panel.Width(430).Padding(18).Gap(11).Radius(12).Background(p.CardBg).Border(1, p.BorderStrong).Label("移动会话到其他项目")

		ui.Text(c, "移动会话到其他项目").FontSize(14.5).FontWeight(650).TextColor(p.Ink)
		ui.Text(c, "会话："+displaySessionTitle(target)).FontSize(11.5).TextColor(p.Muted).SingleLine().Ellipsis("…")
		if target.Workspace != "" {
			ui.Text(c, "当前项目："+target.Workspace).FontSize(11).Font("monospace").TextColor(p.Subtle)
		}

		if len(candidates) > 0 && !customPath {
			wsVal := ws
			sel := ui.SelectBase(c.Key("move-sess-sel"), &wsVal)
			curLbl := "选择要移入的目标项目"
			for _, item := range candidates {
				if item.Workspace == wsVal {
					curLbl = item.Label
					break
				}
			}
			sel.Trigger.FillWidth().Height(32).Padding(0, 10).Radius(8).Background(p.WellBg).Border(1, p.Border).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).Label("选择目标项目").Disabled(submitting).
				Children(func() {
					ui.Text(c, curLbl).FontSize(12).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
					if ic := theme.Icon("chevron-down"); ic != nil {
						ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
					}
				})
			sel.Popup(func(pop ui.Element) {
				pop.MarginTop(4).Padding(4).Radius(9).Background(p.CardBg).Border(1, p.BorderStrong).MaxHeight(220)
				for _, item := range candidates {
					it := sel.Item(item.Workspace).Padding(6, 9).Radius(6).Cursor(ui.CursorPointer)
					if it.Highlighted() {
						it.Background(p.CardHover)
					}
					it.Children(func() {
						ui.Text(c, item.Label).FontSize(12).TextColor(p.Ink).SingleLine().Ellipsis("…")
					})
				}
			})
			if sel.Trigger.Changed() {
				s.moveSess.mu.Lock()
				s.moveSess.workspace = wsVal
				s.moveSess.mu.Unlock()
			}
		} else {
			pBuf := ws
			in := ui.TextInput(c.Key(fmt.Sprintf("move-sess-ws-%d", epoch)), &pBuf).
				FillWidth().AutoFocus().Placeholder("输入目标项目绝对路径").Label("目标项目路径").Disabled(submitting)
			if in.Changed() {
				s.moveSess.mu.Lock()
				s.moveSess.workspace = pBuf
				s.moveSess.mu.Unlock()
			}
			if in.Submitted() {
				s.submitMoveSession()
			}
		}

		if len(candidates) > 0 {
			toggleLbl := "手动输入其他目录路径"
			if customPath {
				toggleLbl = "从已有项目中选择"
			}
			tBtn := ui.ButtonBase(c.Key("move-sess-toggle-custom")).
				Height(24).Padding(0, 8).Radius(6).Cursor(ui.CursorPointer).Label(toggleLbl).Disabled(submitting)
			if tBtn.Hovered() {
				tBtn.Background(p.CardHover)
			}
			tBtn.Children(func() {
				ui.Text(c, toggleLbl).FontSize(11.5).TextColor(p.Orange)
			})
			if tBtn.Clicked() {
				s.moveSess.mu.Lock()
				s.moveSess.useCustomPath = !s.moveSess.useCustomPath
				s.moveSess.workspace = ""
				s.moveSess.mu.Unlock()
			}
		}

		ui.Text(c, "将同步更新原生工作区归属并释放旧会话连接；下次发送消息时将在目标项目目录下继续执行。").
			FontSize(11).TextColor(p.Muted)

		if submitErr != "" {
			ui.Text(c, submitErr).FontSize(11.5).TextColor(p.Red)
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).MarginTop(4).Children(func() {
			cancelBtn := ui.ButtonBase(c.Key("move-sess-cancel")).
				Height(30).Padding(0, 12).Radius(7).Background(p.CardBg).Border(1, p.Border).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("取消移动").Disabled(submitting)
			if cancelBtn.Hovered() {
				cancelBtn.Background(p.CardHover)
			}
			cancelBtn.Children(func() {
				ui.Text(c, "取消").FontSize(12).TextColor(p.Ink)
			})
			if cancelBtn.Clicked() {
				openFlag = false
			}

			canSubmit := !submitting && strings.TrimSpace(ws) != "" && normalizeWorkspacePath(ws) != normalizeWorkspacePath(target.Workspace)
			okBtn := ui.ButtonBase(c.Key("move-sess-submit")).
				Height(30).Padding(0, 14).Radius(7).Background(p.Orange).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("确认移动").Disabled(!canSubmit)
			if !canSubmit {
				okBtn.Opacity(0.5)
			}
			okBtn.Children(func() {
				ui.Text(c, "确认移动").FontSize(12).FontWeight(600).TextColor(p.SubmitInk)
			})
			if okBtn.Clicked() && canSubmit {
				s.submitMoveSession()
			}
		})
	})

	if !openFlag && !submitting {
		s.moveSess.mu.Lock()
		s.moveSess.open = false
		s.moveSess.mu.Unlock()
	}
}

// =========================================================================
// 4. DeleteSessionWorktreeModal (1:1 SessionRail.tsx:803-903 & 2348-2394)
// =========================================================================

type delSessModalState struct {
	mu sync.Mutex

	open          bool
	session       api.Session
	isLinkedWT    bool
	otherSessions int
	probing       bool
	dirty         bool
	changedFiles  int
	probeSeq      uint64

	removeWorktree bool
	deleteBranch   bool
	forceWorktree  bool
	submitting     bool
	submitError    string
}

// OpenDeleteSessionModal opens the confirmation modal for deleting a session
// (especially linked Git Worktree sessions with dirty probe & cleanup checkboxes).
func (s *Sidebar) OpenDeleteSessionModal(sess api.Session) {
	linked := isLinkedWorktreeSession(sess)
	otherCount := 0
	if linked {
		normWS := normalizeWorkspacePath(sess.Workspace)
		s.store.Read(func(st *state.State) {
			for _, other := range st.Sessions {
				if other.AgentID == sess.AgentID && other.ID == sess.ID {
					continue
				}
				if normalizeAgentEnv(other.ConnectionID) == normalizeAgentEnv(sess.ConnectionID) &&
					normalizeWorkspacePath(other.Workspace) == normWS {
					otherCount++
				}
			}
		})
	}
	shouldProbe := linked && otherCount == 0 && s.client != nil

	s.delSess.mu.Lock()
	s.delSess.open = true
	s.delSess.session = sess
	s.delSess.isLinkedWT = linked
	s.delSess.otherSessions = otherCount
	s.delSess.probing = shouldProbe
	s.delSess.dirty = false
	s.delSess.changedFiles = 0
	s.delSess.removeWorktree = false
	s.delSess.deleteBranch = true
	s.delSess.forceWorktree = false
	s.delSess.submitting = false
	s.delSess.submitError = ""
	s.delSess.probeSeq++
	seq := s.delSess.probeSeq
	s.delSess.mu.Unlock()
	s.requestModalRepaint()

	if shouldProbe {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			rootWS := sess.WorktreeRootWorkspace
			if rootWS == "" {
				rootWS = sess.Workspace
			}
			info, err := s.client.ListGitWorktreesWithStatus(ctx, rootWS, "", sess.ConnectionID, true)
			s.delSess.mu.Lock()
			if seq != s.delSess.probeSeq {
				s.delSess.mu.Unlock()
				return
			}
			s.delSess.probing = false
			if err == nil {
				normTarget := normalizeWorkspacePath(sess.Workspace)
				for _, wt := range info.Worktrees {
					if normalizeWorkspacePath(wt.Path) == normTarget {
						s.delSess.dirty = wt.Dirty
						s.delSess.changedFiles = wt.ChangedFiles
						break
					}
				}
			}
			s.delSess.mu.Unlock()
			s.requestModalRepaint()
		}()
	}
}

func (s *Sidebar) DeleteSessionModalOpen() bool {
	s.delSess.mu.Lock()
	defer s.delSess.mu.Unlock()
	return s.delSess.open
}

func (s *Sidebar) commitDeleteSessionModal() {
	s.delSess.mu.Lock()
	if s.delSess.submitting {
		s.delSess.mu.Unlock()
		return
	}
	sess := s.delSess.session
	wantWT := s.delSess.isLinkedWT && s.delSess.otherSessions == 0 && s.delSess.removeWorktree
	opts := api.DeleteSessionOptions{}
	if wantWT {
		opts = api.DeleteSessionOptions{
			RemoveWorktree:       true,
			DeleteWorktreeBranch: s.delSess.deleteBranch,
			ForceRemoveWorktree:  s.delSess.forceWorktree,
		}
	}
	s.delSess.submitting = true
	s.delSess.submitError = ""
	s.delSess.mu.Unlock()
	s.requestModalRepaint()

	key := sess.Key()
	if s.client == nil {
		s.store.Update(func(st *state.State) {
			delete(st.Sessions, key)
			delete(st.SessionPins, key)
			delete(st.UnreadSessions, key)
			if st.ActiveSessionKey == key {
				st.ActiveSessionKey = ""
			}
		})
		s.delSess.mu.Lock()
		s.delSess.submitting = false
		s.delSess.open = false
		s.delSess.mu.Unlock()
		s.store.PushToast("会话已删除", state.ToastInfo, 2500*time.Millisecond)
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := s.client.DeleteSessionDetailed(ctx, sess.ID, sess.AgentID, opts)
		if err != nil {
			s.delSess.mu.Lock()
			s.delSess.submitting = false
			s.delSess.submitError = err.Error()
			s.delSess.mu.Unlock()
			s.store.PushToast("删除会话失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		s.store.Update(func(st *state.State) {
			delete(st.Sessions, key)
			delete(st.SessionPins, key)
			delete(st.UnreadSessions, key)
			if st.ActiveSessionKey == key {
				st.ActiveSessionKey = ""
			}
		})
		s.delSess.mu.Lock()
		s.delSess.submitting = false
		s.delSess.open = false
		s.delSess.mu.Unlock()

		if wantWT {
			switch {
			case res.WorktreeRemoved && res.WorktreeBranchDeleted:
				s.store.PushToast("已删除会话并清理对应 Worktree 与本地分支", state.ToastSuccess, 3500*time.Millisecond)
			case res.WorktreeRemoved && res.WorktreeError != "":
				s.store.PushToast("已清理 Worktree 目录（"+res.WorktreeError+"）", state.ToastWarning, 3500*time.Millisecond)
			case res.WorktreeRemoved:
				s.store.PushToast("已删除会话并清理对应 Worktree 目录", state.ToastSuccess, 3500*time.Millisecond)
			case res.WorktreeError != "":
				s.store.PushToast("会话已删除，但 Worktree 未移除："+res.WorktreeError, state.ToastWarning, 4*time.Second)
			default:
				s.store.PushToast("会话已删除", state.ToastInfo, 2500*time.Millisecond)
			}
		} else {
			s.store.PushToast("会话已删除", state.ToastInfo, 2500*time.Millisecond)
		}
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderDeleteSessionModal(c *ui.Context, p theme.Palette) {
	s.delSess.mu.Lock()
	open := s.delSess.open
	sess := s.delSess.session
	linked := s.delSess.isLinkedWT
	otherCount := s.delSess.otherSessions
	probing := s.delSess.probing
	dirty := s.delSess.dirty
	changedFiles := s.delSess.changedFiles
	removeWT := s.delSess.removeWorktree
	delBranch := s.delSess.deleteBranch
	forceWT := s.delSess.forceWorktree
	submitting := s.delSess.submitting
	submitErr := s.delSess.submitError
	s.delSess.mu.Unlock()

	if !open {
		return
	}
	openFlag := true
	ui.DialogBase(c.Key("del-sess-dialog"), &openFlag, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		panel.Width(410).Padding(18).Gap(11).Radius(12).Background(p.CardBg).Border(1, p.BorderStrong).Label("删除会话确认")

		ui.Text(c, "删除会话？").FontSize(14.5).FontWeight(650).TextColor(p.Ink)
		ui.Text(c, fmt.Sprintf("确定删除会话「%s」吗？", displaySessionTitle(sess))).FontSize(12.5).TextColor(p.Muted)

		if linked {
			if otherCount > 0 {
				ui.Text(c, fmt.Sprintf("该独立 Worktree 仍有其他 %d 个会话在使用，将自动保留目录。", otherCount)).
					FontSize(11.5).TextColor(p.Muted)
			} else {
				wtLbl := "同时清理 Worktree 目录"
				if br := strings.TrimSpace(sess.WorktreeBranch); br != "" {
					wtLbl += " (" + br + ")"
				}
				renderModalCheckboxRow(c, p, "del-sess-rm-wt", removeWT, submitting, false, wtLbl, func(next bool) {
					s.delSess.mu.Lock()
					s.delSess.removeWorktree = next
					s.delSess.mu.Unlock()
				})
				if removeWT && strings.TrimSpace(sess.WorktreeBranch) != "" {
					ui.Box(c).FillWidth().Padding(0, 0, 0, 16).Children(func() {
						renderModalCheckboxRow(c, p, "del-sess-rm-br", delBranch, submitting, false,
							"同时删除本地分支 "+strings.TrimSpace(sess.WorktreeBranch), func(next bool) {
								s.delSess.mu.Lock()
								s.delSess.deleteBranch = next
								s.delSess.mu.Unlock()
							})
					})
				}
				if probing {
					ui.Text(c, "正在检测 Worktree 未提交更改…").FontSize(11).TextColor(p.Subtle)
				} else if dirty {
					ui.Text(c, fmt.Sprintf("检测到该 Worktree 有 %d 处未提交修改。", changedFiles)).
						FontSize(11.5).TextColor(p.Amber)
					if removeWT {
						ui.Box(c).FillWidth().Padding(0, 0, 0, 16).Children(func() {
							renderModalCheckboxRow(c, p, "del-sess-force-wt", forceWT, submitting, true,
								"强制删除未提交修改（将丢弃未提交更改）", func(next bool) {
									s.delSess.mu.Lock()
									s.delSess.forceWorktree = next
									s.delSess.mu.Unlock()
								})
						})
					}
				}
			}
		}

		if submitErr != "" {
			ui.Text(c, submitErr).FontSize(11.5).TextColor(p.Red)
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).MarginTop(4).Children(func() {
			cancelBtn := ui.ButtonBase(c.Key("del-sess-cancel")).
				Height(30).Padding(0, 12).Radius(7).Background(p.CardBg).Border(1, p.Border).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("取消删除会话").Disabled(submitting)
			if cancelBtn.Hovered() {
				cancelBtn.Background(p.CardHover)
			}
			cancelBtn.Children(func() {
				ui.Text(c, "取消").FontSize(12).TextColor(p.Ink)
			})
			if cancelBtn.Clicked() {
				openFlag = false
			}

			okBtn := ui.ButtonBase(c.Key("del-sess-confirm")).
				Height(30).Padding(0, 14).Radius(7).Background(p.Red).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("确认删除会话").Disabled(submitting)
			okBtn.Children(func() {
				lbl := "删除"
				if submitting {
					lbl = "删除中…"
				}
				ui.Text(c, lbl).FontSize(12).FontWeight(600).TextColor(ui.Hex("#FFFFFF"))
			})
			if okBtn.Clicked() && !submitting {
				s.commitDeleteSessionModal()
			}
		})
	})

	if !openFlag && !submitting {
		s.delSess.mu.Lock()
		s.delSess.open = false
		s.delSess.mu.Unlock()
	}
}

// =========================================================================
// 5. DeleteProjectModal (1:1 SessionRail.tsx:924-992)
// =========================================================================

type delProjModalState struct {
	mu sync.Mutex

	open           bool
	project        projectGroup
	deleteSessions bool
	submitting     bool
	submitError    string
}

func (s *Sidebar) OpenDeleteProjectModal(proj *projectGroup) {
	if proj == nil {
		return
	}
	if strings.HasPrefix(proj.Key, "unmarked:") && proj.TotalSessions == 0 && len(proj.Sessions) == 0 {
		return
	}
	cp := *proj
	cp.Sessions = append([]api.Session(nil), proj.Sessions...)

	s.delProj.mu.Lock()
	s.delProj.open = true
	s.delProj.project = cp
	s.delProj.deleteSessions = true
	s.delProj.submitting = false
	s.delProj.submitError = ""
	s.delProj.mu.Unlock()
	s.requestModalRepaint()
}

func (s *Sidebar) DeleteProjectModalOpen() bool {
	s.delProj.mu.Lock()
	defer s.delProj.mu.Unlock()
	return s.delProj.open
}

func (s *Sidebar) commitDeleteProject() {
	s.delProj.mu.Lock()
	if s.delProj.submitting {
		s.delProj.mu.Unlock()
		return
	}
	proj := s.delProj.project
	delSessions := s.delProj.deleteSessions
	s.delProj.submitting = true
	s.delProj.submitError = ""
	s.delProj.mu.Unlock()
	s.requestModalRepaint()

	var projectID, sourceID string
	if strings.HasPrefix(proj.Key, "project:") {
		parts := strings.SplitN(strings.TrimPrefix(proj.Key, "project:"), "\x00", 2)
		if len(parts) == 2 {
			sourceID = parts[0]
			projectID = parts[1]
		}
	}
	if projectID == "" {
		projectID = proj.ProjectID
	}
	if sourceID == "" {
		sourceID = proj.SourceID
	}

	sessKeys := make([]api.SessionKeyRef, 0, len(proj.Sessions))
	for _, sess := range proj.Sessions {
		sessKeys = append(sessKeys, api.SessionKeyRef{AgentID: sess.AgentID, ID: sess.ID})
	}

	applyLocalDelete := func(deleted []api.SessionKeyRef) {
		var nextSelect *api.Session
		s.store.Update(func(st *state.State) {
			activeWasDeleted := false
			if delSessions {
				targets := deleted
				if len(targets) == 0 {
					targets = sessKeys
				}
				for _, ref := range targets {
					k := api.ScopeKey(ref.AgentID, ref.ID)
					delete(st.Sessions, k)
					delete(st.SessionPins, k)
					delete(st.UnreadSessions, k)
					if st.ActiveSessionKey == k {
						activeWasDeleted = true
						st.ActiveSessionKey = ""
					}
				}
			}
			// Remove matching projects from catalog
			kept := make([]api.Project, 0, len(st.Projects))
			for _, pItem := range st.Projects {
				match := pItem.ID == proj.Key ||
					(proj.CatalogID != "" && pItem.ID == proj.CatalogID) ||
					(projectID != "" && pItem.ProjectID == projectID) ||
					(proj.Workspace != "" && normalizeWorkspacePath(pItem.Workspace) == normalizeWorkspacePath(proj.Workspace))
				if !match {
					kept = append(kept, pItem)
				}
			}
			st.Projects = kept
			delete(st.PinnedProjects, proj.Key)
			delete(st.ProjectAppearances, proj.Key)
			if len(st.ProjectOrder) > 0 {
				ord := make([]string, 0, len(st.ProjectOrder))
				for _, k := range st.ProjectOrder {
					if k != proj.Key && k != proj.CatalogID {
						ord = append(ord, k)
					}
				}
				st.ProjectOrder = ord
			}
			if activeWasDeleted {
				for _, rem := range st.Sessions {
					if !state.IsHiddenRailSession(rem) {
						cp := rem
						nextSelect = &cp
						break
					}
				}
			}
		})
		if nextSelect != nil {
			s.store.SetActiveSession(nextSelect.AgentID, nextSelect.ID)
			if s.cb.OnSelectSession != nil {
				s.cb.OnSelectSession(nextSelect.AgentID, nextSelect.ID)
			}
		}
	}

	if s.client == nil {
		applyLocalDelete(sessKeys)
		s.delProj.mu.Lock()
		s.delProj.submitting = false
		s.delProj.open = false
		s.delProj.mu.Unlock()
		s.store.PushToast("已删除项目「"+proj.Label+"」", state.ToastInfo, 2500*time.Millisecond)
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		delFlag := delSessions
		projKey := proj.CatalogID
		if projKey == "" {
			projKey = proj.Key
		}
		res, err := s.client.DeleteProjectFull(ctx, api.DeleteProjectFullRequest{
			ProjectKey:     projKey,
			ProjectID:      projectID,
			SourceID:       sourceID,
			Workspace:      proj.Workspace,
			SessionKeys:    sessKeys,
			DeleteSessions: &delFlag,
		})
		if err != nil {
			s.delProj.mu.Lock()
			s.delProj.submitting = false
			s.delProj.submitError = err.Error()
			s.delProj.mu.Unlock()
			s.store.PushToast("删除项目失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		applyLocalDelete(res.DeletedSessions)
		s.delProj.mu.Lock()
		s.delProj.submitting = false
		s.delProj.open = false
		s.delProj.mu.Unlock()
		s.store.PushToast("已删除项目「"+proj.Label+"」", state.ToastSuccess, 3*time.Second)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderDeleteProjectModal(c *ui.Context, p theme.Palette) {
	s.delProj.mu.Lock()
	open := s.delProj.open
	proj := s.delProj.project
	delSessions := s.delProj.deleteSessions
	submitting := s.delProj.submitting
	submitErr := s.delProj.submitError
	s.delProj.mu.Unlock()

	if !open {
		return
	}
	sessCount := proj.TotalSessions
	if len(proj.Sessions) > sessCount {
		sessCount = len(proj.Sessions)
	}
	openFlag := true
	ui.DialogBase(c.Key("del-proj-dialog"), &openFlag, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		panel.Width(400).Padding(18).Gap(11).Radius(12).Background(p.CardBg).Border(1, p.BorderStrong).Label("删除项目确认")

		title := "删除项目？"
		if strings.HasPrefix(proj.Key, "unmarked:") {
			title = "清空未标记会话？"
		}
		ui.Text(c, title).FontSize(14.5).FontWeight(650).TextColor(p.Ink)
		ui.Text(c, fmt.Sprintf("确定删除项目「%s」吗？", proj.Label)).FontSize(12.5).TextColor(p.Muted)
		if proj.Workspace != "" {
			ui.Text(c, proj.Workspace).FontSize(11).Font("monospace").TextColor(p.Subtle)
		}

		if sessCount > 0 {
			renderModalCheckboxRow(
				c, p, "del-proj-with-sessions",
				delSessions, submitting, true,
				fmt.Sprintf("同时删除项目下所有会话（%d 个）", sessCount),
				func(next bool) {
					s.delProj.mu.Lock()
					s.delProj.deleteSessions = next
					s.delProj.mu.Unlock()
				},
			)
		}

		if submitErr != "" {
			ui.Text(c, submitErr).FontSize(11.5).TextColor(p.Red)
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).MarginTop(4).Children(func() {
			cancelBtn := ui.ButtonBase(c.Key("del-proj-cancel")).
				Height(30).Padding(0, 12).Radius(7).Background(p.CardBg).Border(1, p.Border).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("取消删除项目").Disabled(submitting)
			if cancelBtn.Hovered() {
				cancelBtn.Background(p.CardHover)
			}
			cancelBtn.Children(func() {
				ui.Text(c, "取消").FontSize(12).TextColor(p.Ink)
			})
			if cancelBtn.Clicked() {
				openFlag = false
			}

			okBtn := ui.ButtonBase(c.Key("del-proj-confirm")).
				Height(30).Padding(0, 14).Radius(7).Background(p.Red).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("确认删除项目").Disabled(submitting)
			okBtn.Children(func() {
				lbl := "删除"
				if submitting {
					lbl = "删除中…"
				}
				ui.Text(c, lbl).FontSize(12).FontWeight(600).TextColor(ui.Hex("#FFFFFF"))
			})
			if okBtn.Clicked() && !submitting {
				s.commitDeleteProject()
			}
		})
	})

	if !openFlag && !submitting {
		s.delProj.mu.Lock()
		s.delProj.open = false
		s.delProj.mu.Unlock()
	}
}

// =========================================================================
// 6. BatchConfirmModal (Batch Archive & Batch Delete, 1:1 SessionRail.tsx)
// =========================================================================

type batchConfirmModalState struct {
	mu sync.Mutex

	open        bool
	kind        string // "archive" | "delete"
	sessions    []api.Session
	skippedBusy int
	submitting  bool
	submitError string
}

func (s *Sidebar) OpenBatchArchiveModal(targets []api.Session, skippedBusy int) {
	if len(targets) == 0 {
		return
	}
	s.batchConfirm.mu.Lock()
	s.batchConfirm.open = true
	s.batchConfirm.kind = "archive"
	s.batchConfirm.sessions = append([]api.Session(nil), targets...)
	s.batchConfirm.skippedBusy = skippedBusy
	s.batchConfirm.submitting = false
	s.batchConfirm.submitError = ""
	s.batchConfirm.mu.Unlock()
	s.requestModalRepaint()
}

func (s *Sidebar) OpenBatchDeleteModal(targets []api.Session) {
	if len(targets) == 0 {
		return
	}
	s.batchConfirm.mu.Lock()
	s.batchConfirm.open = true
	s.batchConfirm.kind = "delete"
	s.batchConfirm.sessions = append([]api.Session(nil), targets...)
	s.batchConfirm.skippedBusy = 0
	s.batchConfirm.submitting = false
	s.batchConfirm.submitError = ""
	s.batchConfirm.mu.Unlock()
	s.requestModalRepaint()
}

func (s *Sidebar) BatchConfirmModalOpen() bool {
	s.batchConfirm.mu.Lock()
	defer s.batchConfirm.mu.Unlock()
	return s.batchConfirm.open
}

func (s *Sidebar) commitBatchAction() {
	s.batchConfirm.mu.Lock()
	if s.batchConfirm.submitting {
		s.batchConfirm.mu.Unlock()
		return
	}
	kind := s.batchConfirm.kind
	targets := append([]api.Session(nil), s.batchConfirm.sessions...)
	s.batchConfirm.submitting = true
	s.batchConfirm.submitError = ""
	s.batchConfirm.mu.Unlock()
	s.requestModalRepaint()

	if kind == "archive" {
		if s.client == nil {
			s.store.Update(func(st *state.State) {
				nowISO := time.Now().UTC().Format(time.RFC3339)
				for _, sess := range targets {
					k := sess.Key()
					if cur, ok := st.Sessions[k]; ok {
						cur.Archived = true
						cur.ArchivedAt = nowISO
						st.Sessions[k] = cur
					}
					delete(st.UnreadSessions, k)
				}
			})
			s.exitBatchMode()
			s.batchConfirm.mu.Lock()
			s.batchConfirm.submitting = false
			s.batchConfirm.open = false
			s.batchConfirm.mu.Unlock()
			s.store.PushToast(fmt.Sprintf("已归档 %d 个会话", len(targets)), state.ToastSuccess, 3*time.Second)
			s.requestModalRepaint()
			return
		}
		go func() {
			var archived []api.Session
			var firstErr string
			for _, sess := range targets {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				res, err := s.client.ArchiveSession(ctx, sess.ID, sess.AgentID, true)
				cancel()
				if err != nil {
					if firstErr == "" {
						firstErr = err.Error()
					}
					continue
				}
				if res.ID == "" {
					res = sess
				}
				res.Archived = true
				archived = append(archived, res)
			}
			if len(archived) > 0 {
				s.store.Update(func(st *state.State) {
					for _, sess := range archived {
						k := sess.Key()
						st.Sessions[k] = sess
						delete(st.UnreadSessions, k)
					}
				})
			}
			s.batchConfirm.mu.Lock()
			s.batchConfirm.submitting = false
			s.batchConfirm.open = false
			s.batchConfirm.mu.Unlock()
			if firstErr == "" {
				s.exitBatchMode()
				s.store.PushToast(fmt.Sprintf("已归档 %d 个会话并释放内存，Token 统计保留", len(archived)), state.ToastSuccess, 3*time.Second)
			} else if len(archived) > 0 {
				s.store.PushToast(fmt.Sprintf("已归档 %d 个会话，部分失败：%s", len(archived), firstErr), state.ToastWarning, 3500*time.Millisecond)
			} else {
				s.store.PushToast("批量归档失败："+firstErr, state.ToastError, 3500*time.Millisecond)
			}
			s.requestModalRepaint()
		}()
		return
	}

	// Batch Delete
	refs := make([]api.SessionKeyRef, 0, len(targets))
	for _, sess := range targets {
		refs = append(refs, api.SessionKeyRef{AgentID: sess.AgentID, ID: sess.ID})
	}
	applyBatchDelete := func(deleted []api.SessionKeyRef) {
		var nextSelect *api.Session
		s.store.Update(func(st *state.State) {
			activeDeleted := false
			for _, ref := range deleted {
				k := api.ScopeKey(ref.AgentID, ref.ID)
				delete(st.Sessions, k)
				delete(st.SessionPins, k)
				delete(st.UnreadSessions, k)
				if st.ActiveSessionKey == k {
					activeDeleted = true
					st.ActiveSessionKey = ""
				}
			}
			if activeDeleted {
				for _, rem := range st.Sessions {
					if !state.IsHiddenRailSession(rem) {
						cp := rem
						nextSelect = &cp
						break
					}
				}
			}
		})
		if nextSelect != nil {
			s.store.SetActiveSession(nextSelect.AgentID, nextSelect.ID)
			if s.cb.OnSelectSession != nil {
				s.cb.OnSelectSession(nextSelect.AgentID, nextSelect.ID)
			}
		}
	}
	if s.client == nil {
		applyBatchDelete(refs)
		s.exitBatchMode()
		s.batchConfirm.mu.Lock()
		s.batchConfirm.submitting = false
		s.batchConfirm.open = false
		s.batchConfirm.mu.Unlock()
		s.store.PushToast(fmt.Sprintf("已删除 %d 个会话", len(refs)), state.ToastInfo, 3*time.Second)
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := s.client.BatchDeleteSessions(ctx, refs)
		if err != nil {
			s.batchConfirm.mu.Lock()
			s.batchConfirm.submitting = false
			s.batchConfirm.submitError = err.Error()
			s.batchConfirm.mu.Unlock()
			s.store.PushToast("批量删除失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		deleted := res.Deleted
		if len(deleted) == 0 && len(res.Failed) == 0 {
			deleted = refs
		}
		applyBatchDelete(deleted)
		s.exitBatchMode()
		s.batchConfirm.mu.Lock()
		s.batchConfirm.submitting = false
		s.batchConfirm.open = false
		s.batchConfirm.mu.Unlock()
		s.store.PushToast(fmt.Sprintf("已成功删除 %d 个会话", len(deleted)), state.ToastSuccess, 3*time.Second)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderBatchConfirmModal(c *ui.Context, p theme.Palette) {
	s.batchConfirm.mu.Lock()
	open := s.batchConfirm.open
	kind := s.batchConfirm.kind
	count := len(s.batchConfirm.sessions)
	skipped := s.batchConfirm.skippedBusy
	submitting := s.batchConfirm.submitting
	submitErr := s.batchConfirm.submitError
	s.batchConfirm.mu.Unlock()

	if !open {
		return
	}
	openFlag := true
	ui.DialogBase(c.Key("batch-confirm-dialog"), &openFlag, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		panel.Width(390).Padding(18).Gap(11).Radius(12).Background(p.CardBg).Border(1, p.BorderStrong).Label("批量操作确认")

		if kind == "archive" {
			ui.Text(c, "批量归档会话？").FontSize(14.5).FontWeight(650).TextColor(p.Ink)
			msg := fmt.Sprintf("确定归档选中的 %d 个会话吗？归档后将释放运行内存，历史记录与 Token 统计保留。", count)
			if skipped > 0 {
				msg = fmt.Sprintf("确定归档选中的 %d 个空闲会话吗？（将跳过 %d 个运行中或等待审批的会话）", count, skipped)
			}
			ui.Text(c, msg).FontSize(12.5).TextColor(p.Muted)
		} else {
			ui.Text(c, "批量删除会话？").FontSize(14.5).FontWeight(650).TextColor(p.Ink)
			ui.Text(c, fmt.Sprintf("确定删除选中的 %d 个会话吗？此操作将永久移除这些会话且无法撤销。", count)).
				FontSize(12.5).TextColor(p.Muted)
		}

		if submitErr != "" {
			ui.Text(c, submitErr).FontSize(11.5).TextColor(p.Red)
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).MarginTop(4).Children(func() {
			cancelBtn := ui.ButtonBase(c.Key("batch-confirm-cancel")).
				Height(30).Padding(0, 12).Radius(7).Background(p.CardBg).Border(1, p.Border).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("取消批量操作").Disabled(submitting)
			if cancelBtn.Hovered() {
				cancelBtn.Background(p.CardHover)
			}
			cancelBtn.Children(func() {
				ui.Text(c, "取消").FontSize(12).TextColor(p.Ink)
			})
			if cancelBtn.Clicked() {
				openFlag = false
			}

			okBg := p.Red
			okLabel := "确认删除"
			if kind == "archive" {
				okBg = p.Blue
				okLabel = "确认归档"
			}
			okBtn := ui.ButtonBase(c.Key("batch-confirm-ok")).
				Height(30).Padding(0, 14).Radius(7).Background(okBg).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(okLabel).Disabled(submitting)
			okBtn.Children(func() {
				ui.Text(c, okLabel).FontSize(12).FontWeight(600).TextColor(ui.Hex("#FFFFFF"))
			})
			if okBtn.Clicked() && !submitting {
				s.commitBatchAction()
			}
		})
	})

	if !openFlag && !submitting {
		s.batchConfirm.mu.Lock()
		s.batchConfirm.open = false
		s.batchConfirm.mu.Unlock()
	}
}
