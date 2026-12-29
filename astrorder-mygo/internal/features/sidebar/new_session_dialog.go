package sidebar

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const workflowGitWorktreePluginID = "workflow-git-worktree"

var (
	wtInvalidLeafCharsRe = regexp.MustCompile(`[:*?"<>|]+`)
	wtBranchPrefixRe     = regexp.MustCompile(`^(feat|fix|refactor|exp|chore)/`)
	wtSlugStripRe        = regexp.MustCompile(`[^a-z0-9\s/_-]+`)
	wtSlugSpaceRe        = regexp.MustCompile(`\s+`)
	wtSlugDashRe         = regexp.MustCompile(`-+`)
)

type newSessionDialogState struct {
	mu sync.Mutex

	open  bool
	epoch int

	hasProject      bool
	projectKey      string
	projectID       string
	projectName     string
	projectAgentID  string
	projectConnID   string
	lockedWorkspace bool
	isOffice        bool

	agentID     string
	title       string
	workspace   string
	submitting  bool
	submitError string

	// Git Worktree configuration matching WorktreeConfigSection.tsx
	wtMode           string // "none" | "create" | "existing"
	wtCreateBranch   bool
	wtBranch         string
	wtBaseRef        string
	wtLayout         string // "inside" | "sibling"
	wtPath           string
	wtPathCustomized bool
	wtCopyFiles      map[string]bool
	wtExistingPath   string

	wtLoading    bool
	wtProbeError string
	wtProbedKey  string
	wtProbeSeq   uint64
	wtInfo       *api.GitWorktreesResponse
}

// OpenNewSessionDialog opens the native Braun NewSessionDialog ("新建会话"),
// allowing the user to select an Agent in the project's environment, enter an
// optional title, inspect/edit the workspace, and optionally configure a Git Worktree.
// Passing projectTarget == "" defaults to the active session's project (if any),
// or lets the user pick a project inside the dialog.
func (s *Sidebar) OpenNewSessionDialog(projectTarget string) {
	now := time.Now()
	snap := captureSidebarSnapshot(s.store, now)

	var activeSess api.Session
	var hasActive bool
	s.store.Read(func(st *state.State) {
		activeSess, hasActive = st.Sessions[st.ActiveSessionKey]
	})

	proj := resolveProjectGroupForTarget(snap.Projects, projectTarget, activeSess, hasActive)

	targetEnv := ""
	hasProject := proj != nil
	projKey, projID, projName, projAgentID, projConnID, projWorkspace := "", "", "", "", "", ""
	isOffice := s.officeMode

	if proj != nil {
		projKey = proj.Key
		projID = proj.ProjectID
		projName = proj.Label
		projAgentID = proj.AgentID
		projConnID = effectiveProjectConnectionID(proj, snap.Agents)
		targetEnv = normalizeAgentEnv(projConnID)
		projWorkspace = proj.Workspace
		if projWorkspace == "" {
			for _, sess := range proj.Sessions {
				if strings.TrimSpace(sess.Workspace) != "" {
					projWorkspace = strings.TrimSpace(sess.Workspace)
					break
				}
			}
		}
		if proj.IsOffice {
			isOffice = true
		}
	} else if hasActive {
		projWorkspace = strings.TrimSpace(activeSess.Workspace)
		projID = activeSess.ProjectID
		projName = activeSess.ProjectName
		projAgentID = activeSess.AgentID
		if ag, ok := snap.Agents[activeSess.AgentID]; ok {
			projConnID = strings.TrimSpace(ag.ConnectionID)
		}
	}

	choices := newSessionAgentChoices(snap.Agents, snap.EnabledPlugins, hasProject, targetEnv)
	defaultAgentID := pickDefaultNewSessionAgent(choices, s.agentFilter, activeSess, hasActive, projAgentID)
	branch := defaultGeneratedWorktreeBranch("feat")
	wtPath := ""
	if projWorkspace != "" {
		wtPath = computeWorktreePath(projWorkspace, branch, "inside", "", "")
	}

	s.newSess.mu.Lock()
	s.newSess.open = true
	s.newSess.epoch++
	s.newSess.hasProject = hasProject
	s.newSess.projectKey = projKey
	s.newSess.projectID = projID
	s.newSess.projectName = projName
	s.newSess.projectAgentID = projAgentID
	s.newSess.projectConnID = projConnID
	s.newSess.lockedWorkspace = hasProject && strings.TrimSpace(projWorkspace) != ""
	s.newSess.isOffice = isOffice
	s.newSess.agentID = defaultAgentID
	s.newSess.title = ""
	s.newSess.workspace = projWorkspace
	s.newSess.submitting = false
	s.newSess.submitError = ""

	s.newSess.wtMode = "none"
	s.newSess.wtCreateBranch = true
	s.newSess.wtBranch = branch
	s.newSess.wtBaseRef = ""
	s.newSess.wtLayout = "inside"
	s.newSess.wtPath = wtPath
	s.newSess.wtPathCustomized = false
	s.newSess.wtCopyFiles = make(map[string]bool)
	s.newSess.wtExistingPath = ""
	s.newSess.wtLoading = false
	s.newSess.wtProbeError = ""
	s.newSess.wtProbedKey = ""
	s.newSess.wtInfo = nil
	s.newSess.mu.Unlock()

	s.requestModalRepaint()

	if worktreePluginEnabled(snap.EnabledPlugins, isOffice) && strings.TrimSpace(projWorkspace) != "" {
		effConn := projConnID
		if ag, ok := snap.Agents[defaultAgentID]; ok && strings.TrimSpace(ag.ConnectionID) != "" {
			effConn = strings.TrimSpace(ag.ConnectionID)
		}
		s.probeNewSessionWorktrees(projWorkspace, effConn)
	}
}

// OpenNewSessionDialogWithWorktree opens the NewSessionDialog targeted at projectTarget
// pre-switched into Git Worktree creation mode ("create").
func (s *Sidebar) OpenNewSessionDialogWithWorktree(projectTarget string) {
	s.OpenNewSessionDialog(projectTarget)
	s.newSess.mu.Lock()
	if s.newSess.open && !s.newSess.isOffice {
		s.newSess.wtMode = "create"
	}
	s.newSess.mu.Unlock()
	s.requestModalRepaint()
}

// NewSessionDialogOpen reports whether the NewSessionDialog is currently open.
func (s *Sidebar) NewSessionDialogOpen() bool {
	s.newSess.mu.Lock()
	defer s.newSess.mu.Unlock()
	return s.newSess.open
}

func resolveProjectGroupForTarget(projects []projectGroup, target string, activeSess api.Session, hasActive bool) *projectGroup {
	t := strings.TrimSpace(target)
	if t != "" {
		for i := range projects {
			p := &projects[i]
			if p.CatalogID == t || p.ProjectID == t || p.Key == t || p.newSessionTarget() == t {
				return p
			}
		}
		wsKey := workspaceKeyExact(t)
		if wsKey != "" {
			for i := range projects {
				p := &projects[i]
				if workspaceKeyExact(p.Workspace) == wsKey {
					return p
				}
			}
		}
		return nil
	}
	if hasActive {
		for i := range projects {
			p := &projects[i]
			for _, sess := range p.Sessions {
				if sess.AgentID == activeSess.AgentID && sess.ID == activeSess.ID {
					return p
				}
			}
		}
		if activeSess.ProjectID != "" {
			for i := range projects {
				p := &projects[i]
				if p.ProjectID == activeSess.ProjectID {
					return p
				}
			}
		}
	}
	return nil
}

func normalizeAgentEnv(connectionID string) string {
	c := strings.TrimSpace(connectionID)
	if c == "" {
		return "local"
	}
	return c
}

func newSessionAgentChoices(agents map[string]api.Agent, enabledPlugins map[string]bool, filterByEnv bool, targetEnv string) []api.Agent {
	wantEnv := normalizeAgentEnv(targetEnv)
	var out []api.Agent
	for _, ag := range agents {
		if !isAgentReadyForModal(ag) || !isAgentKindEnabledForModal(enabledPlugins, ag.Kind) {
			continue
		}
		if filterByEnv && normalizeAgentEnv(ag.ConnectionID) != wantEnv {
			continue
		}
		out = append(out, ag)
	}
	sort.Slice(out, func(i, j int) bool {
		li := agentKindDisplayName(out[i].Kind) + "|" + out[i].Name + "|" + out[i].ID
		lj := agentKindDisplayName(out[j].Kind) + "|" + out[j].Name + "|" + out[j].ID
		return li < lj
	})
	return out
}

func pickDefaultNewSessionAgent(choices []api.Agent, sidebarAgentFilter string, activeSess api.Session, hasActive bool, projAgentID string) string {
	if len(choices) == 0 {
		return ""
	}
	// 1. Respect active sidebar agent filter if set (matching SessionRail.tsx initialAgentId)
	if f := strings.TrimSpace(sidebarAgentFilter); f != "" && f != "all" {
		for _, ag := range choices {
			if ag.ID == f {
				return ag.ID
			}
		}
		for _, ag := range choices {
			if strings.EqualFold(ag.Kind, f) {
				return ag.ID
			}
		}
	}
	// 2. Prefer active session's agent when it belongs to this same environment
	if hasActive && activeSess.AgentID != "" {
		for _, ag := range choices {
			if ag.ID == activeSess.AgentID {
				return ag.ID
			}
		}
	}
	// 3. Project's default agent
	if projAgentID != "" {
		for _, ag := range choices {
			if ag.ID == projAgentID {
				return ag.ID
			}
		}
	}
	return choices[0].ID
}

func formatNewSessionAgentLabel(ag api.Agent) string {
	kind := agentKindDisplayName(ag.Kind)
	name := strings.TrimSpace(ag.Name)
	if name == "" {
		name = ag.ID
	}
	env := strings.TrimSpace(ag.ConnectionID)
	if env == "" || env == "local" {
		env = "本机"
	}
	return fmt.Sprintf("%s · %s · %s", kind, name, env)
}

func worktreePluginEnabled(enabledPlugins map[string]bool, isOffice bool) bool {
	if isOffice {
		return false
	}
	if len(enabledPlugins) == 0 {
		return true
	}
	if flag, ok := enabledPlugins[workflowGitWorktreePluginID]; ok {
		return flag
	}
	return true
}

func defaultGeneratedWorktreeBranch(prefix string) string {
	if prefix == "" {
		prefix = "feat"
	}
	date := time.Now().Format("20060102")
	var b [2]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s/wt-%s-%s", prefix, date, hex.EncodeToString(b[:]))
}

func slugifyBranchFromTitle(title string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	s = wtSlugStripRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	s = wtSlugSpaceRe.ReplaceAllString(s, "-")
	s = wtSlugDashRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-/")
	if len(s) > 40 {
		s = s[:40]
		s = strings.TrimRight(s, "-/")
	}
	return s
}

func computeWorktreePath(workspace, branchName, layout, siblingBase, insideBase string) string {
	leaf := strings.TrimSpace(branchName)
	if leaf == "" {
		leaf = "branch"
	}
	leaf = strings.ReplaceAll(leaf, `\`, "/")
	leaf = wtInvalidLeafCharsRe.ReplaceAllString(leaf, "-")
	leaf = strings.Trim(leaf, "/")
	if leaf == "" {
		leaf = "branch"
	}

	if layout == "inside" && strings.TrimSpace(insideBase) != "" {
		cleanBase := strings.TrimRight(strings.ReplaceAll(insideBase, `\`, "/"), "/")
		return cleanBase + "/" + leaf
	}
	if layout == "sibling" && strings.TrimSpace(siblingBase) != "" {
		cleanBase := strings.TrimRight(strings.ReplaceAll(siblingBase, `\`, "/"), "/")
		return cleanBase + "/" + leaf
	}
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(workspace), `\`, "/"), "/")
	if norm == "" {
		return ""
	}
	if layout != "sibling" {
		return norm + "/.worktrees/" + leaf
	}
	if idx := strings.LastIndex(norm, "/"); idx >= 0 {
		parent := norm[:idx]
		base := norm[idx+1:]
		if parent != "" {
			return fmt.Sprintf("%s/%s-worktrees/%s", parent, base, leaf)
		}
		return fmt.Sprintf("%s-worktrees/%s", base, leaf)
	}
	return fmt.Sprintf("%s-worktrees/%s", norm, leaf)
}

func formatCopyFileSize(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	if bytes < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024.0)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1024.0*1024.0))
}

func (s *Sidebar) probeNewSessionWorktrees(workspace, connectionID string) {
	if s.client == nil {
		return
	}
	ws := strings.TrimSpace(workspace)
	conn := strings.TrimSpace(connectionID)
	probeKey := normalizeAgentEnv(conn) + "::" + workspaceKeyExact(ws)
	if ws == "" {
		s.newSess.mu.Lock()
		s.newSess.wtInfo = nil
		s.newSess.wtLoading = false
		s.newSess.wtProbeError = ""
		s.newSess.wtProbedKey = ""
		s.newSess.mu.Unlock()
		return
	}

	s.newSess.mu.Lock()
	if s.newSess.wtProbedKey == probeKey && (s.newSess.wtLoading || s.newSess.wtInfo != nil) {
		s.newSess.mu.Unlock()
		return
	}
	s.newSess.wtProbeSeq++
	seq := s.newSess.wtProbeSeq
	s.newSess.wtProbedKey = probeKey
	s.newSess.wtLoading = true
	s.newSess.wtProbeError = ""
	s.newSess.mu.Unlock()
	s.requestModalRepaint()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info, err := s.client.ListGitWorktreesWithStatus(ctx, ws, "", conn, true)

		s.newSess.mu.Lock()
		if seq != s.newSess.wtProbeSeq {
			s.newSess.mu.Unlock()
			return
		}
		s.newSess.wtLoading = false
		if err != nil {
			s.newSess.wtInfo = nil
			s.newSess.wtProbeError = err.Error()
			s.newSess.mu.Unlock()
			s.requestModalRepaint()
			return
		}
		cp := info
		s.newSess.wtInfo = &cp
		if cp.IsGitRepo {
			if cp.RepoConfig != nil && cp.RepoConfig.DefaultLayout == "sibling" {
				s.newSess.wtLayout = "sibling"
			}
			if s.newSess.wtBaseRef == "" {
				if cp.CurrentBranch != "" {
					s.newSess.wtBaseRef = cp.CurrentBranch
				} else {
					s.newSess.wtBaseRef = cp.DefaultBranch
				}
			}
			effRoot := cp.MainWorkspace
			if effRoot == "" {
				effRoot = ws
			}
			if !s.newSess.wtPathCustomized {
				s.newSess.wtPath = computeWorktreePath(effRoot, s.newSess.wtBranch, s.newSess.wtLayout, cp.DefaultSiblingBase, cp.DefaultInsideBase)
			}
			if len(s.newSess.wtCopyFiles) == 0 && len(cp.CopyableFiles) > 0 {
				for _, f := range cp.CopyableFiles {
					s.newSess.wtCopyFiles[f.Path] = true
				}
			}
			if s.newSess.wtExistingPath == "" {
				for _, wt := range cp.Worktrees {
					if !wt.IsMain && !wt.Bare && !wt.Prunable {
						s.newSess.wtExistingPath = wt.Path
						break
					}
				}
			}
		}
		s.newSess.mu.Unlock()
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) buildWorktreePayloadLocked(wtEnabled bool) *api.SessionWorktreePayload {
	if !wtEnabled || s.newSess.wtInfo == nil || !s.newSess.wtInfo.IsGitRepo {
		return nil
	}
	switch s.newSess.wtMode {
	case "existing":
		p := strings.TrimSpace(s.newSess.wtExistingPath)
		if p == "" {
			return nil
		}
		return &api.SessionWorktreePayload{
			Mode: "existing",
			Path: p,
		}
	case "create":
		createBr := s.newSess.wtCreateBranch
		baseRef := ""
		if createBr {
			baseRef = strings.TrimSpace(s.newSess.wtBaseRef)
		}
		var copyList []string
		for _, cf := range s.newSess.wtInfo.CopyableFiles {
			if s.newSess.wtCopyFiles[cf.Path] {
				copyList = append(copyList, cf.Path)
			}
		}
		return &api.SessionWorktreePayload{
			Mode:         "create",
			Branch:       strings.TrimSpace(s.newSess.wtBranch),
			BaseRef:      baseRef,
			CreateBranch: &createBr,
			Path:         strings.TrimSpace(s.newSess.wtPath),
			Layout:       s.newSess.wtLayout,
			CopyFiles:    copyList,
		}
	default:
		return nil
	}
}

func (s *Sidebar) submitNewSession(effectiveAgentID string, wtEnabled bool) {
	if s.client == nil {
		s.store.PushToast("离线模式下无法新建会话", state.ToastWarning, 3*time.Second)
		return
	}

	s.newSess.mu.Lock()
	if s.newSess.submitting || effectiveAgentID == "" {
		s.newSess.mu.Unlock()
		return
	}
	wtPayload := s.buildWorktreePayloadLocked(wtEnabled)
	req := api.CreateSessionRequest{
		AgentID:     effectiveAgentID,
		Workspace:   strings.TrimSpace(s.newSess.workspace),
		Title:       strings.TrimSpace(s.newSess.title),
		ProjectID:   s.newSess.projectID,
		ProjectName: s.newSess.projectName,
		Worktree:    wtPayload,
	}
	// IMPORTANT: Never inherit stale Provider/Model/Effort from another open session's composer!
	s.newSess.submitting = true
	s.newSess.submitError = ""
	s.newSess.mu.Unlock()
	s.requestModalRepaint()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		created, err := s.client.CreateSession(ctx, req)
		if err != nil {
			s.newSess.mu.Lock()
			s.newSess.submitting = false
			s.newSess.submitError = "新建会话失败：" + err.Error()
			s.newSess.mu.Unlock()
			s.store.PushToast("新建会话失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}

		s.store.Update(func(st *state.State) {
			if st.Sessions == nil {
				st.Sessions = make(map[string]api.Session)
			}
			st.Sessions[created.Key()] = created
		})

		s.newSess.mu.Lock()
		s.newSess.submitting = false
		s.newSess.open = false
		s.newSess.mu.Unlock()

		if req.Worktree != nil && req.Worktree.Mode == "create" {
			br := created.WorktreeBranch
			if br == "" {
				br = req.Worktree.Branch
			}
			s.store.PushToast(fmt.Sprintf("已创建 Worktree 分支 %s", br), state.ToastSuccess, 3*time.Second)
		}

		if s.cb.OnSelectSession != nil {
			s.cb.OnSelectSession(created.AgentID, created.ID)
		} else {
			s.store.SetActiveSession(created.AgentID, created.ID)
		}
		if s.cb.OnRefresh != nil {
			s.cb.OnRefresh()
		}
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderNewSessionDialog(c *ui.Context, p theme.Palette, snap *sidebarSnapshot) {
	s.newSess.mu.Lock()
	if !s.newSess.open {
		s.newSess.mu.Unlock()
		return
	}
	open := s.newSess.open
	epoch := s.newSess.epoch
	hasProject := s.newSess.hasProject
	projectKey := s.newSess.projectKey
	projectName := s.newSess.projectName
	projectConnID := s.newSess.projectConnID
	lockedWorkspace := s.newSess.lockedWorkspace
	isOffice := s.newSess.isOffice
	agentID := s.newSess.agentID
	title := s.newSess.title
	workspace := s.newSess.workspace
	submitting := s.newSess.submitting
	submitError := s.newSess.submitError

	wtMode := s.newSess.wtMode
	wtCreateBranch := s.newSess.wtCreateBranch
	wtBranch := s.newSess.wtBranch
	wtBaseRef := s.newSess.wtBaseRef
	wtLayout := s.newSess.wtLayout
	wtPath := s.newSess.wtPath
	wtPathCustomized := s.newSess.wtPathCustomized
	wtExistingPath := s.newSess.wtExistingPath
	wtLoading := s.newSess.wtLoading
	wtInfo := s.newSess.wtInfo
	wtCopySnap := make(map[string]bool, len(s.newSess.wtCopyFiles))
	for k, v := range s.newSess.wtCopyFiles {
		wtCopySnap[k] = v
	}
	s.newSess.mu.Unlock()

	choices := newSessionAgentChoices(snap.Agents, snap.EnabledPlugins, hasProject, projectConnID)
	effectiveAgentID := agentID
	foundAgent := false
	for _, ag := range choices {
		if ag.ID == effectiveAgentID {
			foundAgent = true
			break
		}
	}
	if !foundAgent {
		if len(choices) > 0 {
			effectiveAgentID = choices[0].ID
			s.newSess.mu.Lock()
			s.newSess.agentID = effectiveAgentID
			s.newSess.mu.Unlock()
		} else {
			effectiveAgentID = ""
		}
	}

	wtEnabled := worktreePluginEnabled(snap.EnabledPlugins, isOffice)

	// Validate worktree fields if active
	wtInvalid := false
	if wtEnabled && wtInfo != nil && wtInfo.IsGitRepo {
		if wtMode == "create" && strings.TrimSpace(wtBranch) == "" {
			wtInvalid = true
		}
		if wtMode == "existing" && strings.TrimSpace(wtExistingPath) == "" {
			wtInvalid = true
		}
	}

	ui.DialogBase(c.Key("new-session-dialog"), &open, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		shadow := ui.RGBA(18, 19, 24, 0.24)
		if p.Dark {
			shadow = ui.RGBA(0, 0, 0, 0.62)
		}
		panel.Width(500).
			MaxHeight(680).
			Padding(18).
			Gap(12).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 18, 42, -8, shadow)

		// Header
		dialogTitle := "新建会话"
		if isOffice {
			dialogTitle = "新建对话"
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if ic := theme.Icon("plus"); ic != nil {
					ui.Icon(c, ic).FontSize(16).TextColor(p.Orange)
				}
				ui.Text(c, dialogTitle).FontSize(15).FontWeight(680).TextColor(p.Ink)
			})
			closeBtn := ui.ButtonBase(c.Key("new-sess-close")).
				Size(26, 26).
				Radius(6).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("关闭新建会话弹窗")
			if closeBtn.Hovered() {
				closeBtn.Background(p.CardHover)
			}
			closeBtn.Children(func() {
				if ic := theme.Icon("x"); ic != nil {
					ui.Icon(c, ic).FontSize(14).TextColor(p.Muted)
				}
			})
			if closeBtn.Clicked() && !submitting {
				open = false
			}
		})

		// Body
		ui.Scroll(c.Key("new-sess-scroll")).
			FillWidth().
			MaxHeight(520).
			Children(func() {
				ui.Column(c).FillWidth().Gap(12).Padding(0, 2, 2, 0).Children(func() {
					// Project indicator or picker
					if hasProject && projectName != "" {
						projLbl := "项目：" + projectName
						if isOffice {
							projLbl = "工作空间：" + projectName
						}
						ui.Row(c).FillWidth().Padding(7, 10).Gap(8).Radius(8).Background(p.WellBg).Border(1, p.Border).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
								if ic := theme.Icon("folder"); ic != nil {
									ui.Icon(c, ic).FontSize(13.5).TextColor(p.Orange).Shrink(0)
								}
								ui.Text(c, projLbl).FontSize(12.5).FontWeight(600).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
							})
							envTag := "本机"
							if strings.TrimSpace(projectConnID) != "" && projectConnID != "local" {
								envTag = projectConnID
								if strings.HasPrefix(strings.ToLower(envTag), "wsl") {
									envTag = "WSL"
								}
							}
							ui.Box(c).Padding(2, 6).Radius(5).Background(p.CardBg).Border(1, p.Border).Shrink(0).Children(func() {
								ui.Text(c, envTag).FontSize(10.5).FontWeight(560).TextColor(p.Muted).SingleLine()
							})
						})
					} else if len(snap.Projects) > 0 {
						ui.Column(c).FillWidth().Gap(5).Children(func() {
							ui.Text(c, "所属项目（选填）").FontSize(12).FontWeight(620).TextColor(p.Ink)
							selProjKey := projectKey
							sel := ui.SelectBase(c.Key("new-sess-proj-sel"), &selProjKey)
							curProjLabel := "自定义工作区（不绑定项目）"
							for _, pr := range snap.Projects {
								if pr.Key == selProjKey {
									curProjLabel = pr.Label
									break
								}
							}
							sel.Trigger.
								FillWidth().
								Height(34).
								Padding(0, 10).
								Gap(6).
								Radius(8).
								Background(p.WellBg).
								Border(1, p.Border).
								AlignItems(ui.Center).
								Justify(ui.SpaceBetween).
								Cursor(ui.CursorPointer).
								Label("选择所属项目").
								Children(func() {
									ui.Text(c, curProjLabel).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
									if ic := theme.Icon("chevron-down"); ic != nil {
										ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
									}
								})
							sel.Popup(func(pop ui.Element) {
								pop.MarginTop(4).MinWidth(280).Padding(4).Radius(10).Background(p.CardBg).Border(1, p.BorderStrong)
								noneItem := sel.Item("").Padding(7, 10).Radius(6).Cursor(ui.CursorPointer)
								if noneItem.Highlighted() {
									noneItem.Background(p.CardHover)
								}
								noneItem.Children(func() {
									ui.Text(c, "自定义工作区（不绑定项目）").FontSize(12).TextColor(p.Muted)
								})
								for _, pr := range snap.Projects {
									chosen := pr.Key == selProjKey
									it := sel.Item(pr.Key).Padding(7, 10).Radius(6).Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
									if it.Highlighted() {
										it.Background(p.CardHover)
									} else if chosen {
										it.Background(p.SelectedBg)
									}
									it.Children(func() {
										lbl := pr.Label
										if pr.RemoteLabel != "" {
											lbl += " · " + pr.RemoteLabel
										}
										ui.Text(c, lbl).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1)
									})
								}
							})
							if sel.Trigger.Changed() && selProjKey != projectKey {
								if selProjKey == "" {
									s.newSess.mu.Lock()
									s.newSess.hasProject = false
									s.newSess.projectKey = ""
									s.newSess.projectID = ""
									s.newSess.projectName = ""
									s.newSess.projectAgentID = ""
									s.newSess.projectConnID = ""
									s.newSess.lockedWorkspace = false
									s.newSess.mu.Unlock()
								} else {
									s.OpenNewSessionDialog(selProjKey)
								}
							}
						})
					}

					// 1. Agent selector
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						agentFieldLabel := "选择 Agent"
						if isOffice {
							agentFieldLabel = "选择 AI 助手"
						}
						ui.Text(c, agentFieldLabel).FontSize(12).FontWeight(620).TextColor(p.Ink)

						if len(choices) == 0 {
							ui.Row(c).FillWidth().Padding(9, 10).Gap(8).Radius(8).Background(p.WellBg).Border(1, p.Red).AlignItems(ui.Center).Children(func() {
								if ic := theme.Icon("alert-triangle"); ic != nil {
									ui.Icon(c, ic).FontSize(14).TextColor(p.Red).Shrink(0)
								}
								ui.Text(c, "当前项目运行环境下没有就绪的可用 Agent，请检查连接或设置。").FontSize(11.5).TextColor(p.Red)
							})
						} else {
							agVal := effectiveAgentID
							sel := ui.SelectBase(c.Key("new-sess-agent-sel"), &agVal)
							curAg := choices[0]
							for _, ag := range choices {
								if ag.ID == agVal {
									curAg = ag
									break
								}
							}
							sel.Trigger.
								FillWidth().
								Height(36).
								Padding(0, 10).
								Gap(7).
								Radius(8).
								Background(p.WellBg).
								Border(1, p.Border).
								AlignItems(ui.Center).
								Justify(ui.SpaceBetween).
								Cursor(ui.CursorPointer).
								Label(agentFieldLabel).
								Children(func() {
									ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
										if bmp := theme.AgentBrandBitmap(curAg.Kind, p.Dark); bmp != nil {
											ui.Image(c, bmp).Size(16, 16).Fit(ui.Contain).Shrink(0)
										}
										ui.Text(c, formatNewSessionAgentLabel(curAg)).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
									})
									if ic := theme.Icon("chevron-down"); ic != nil {
										ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
									}
								})
							if sel.Trigger.Hovered() {
								sel.Trigger.Background(p.CardHover).Border(1, p.BorderStrong)
							}
							sel.Popup(func(pop ui.Element) {
								pop.MarginTop(4).MinWidth(320).Padding(4).Radius(10).Background(p.CardBg).Border(1, p.BorderStrong)
								for _, ag := range choices {
									chosen := ag.ID == agVal
									it := sel.Item(ag.ID).Padding(7, 10).Radius(6).Gap(7).AlignItems(ui.Center).Cursor(ui.CursorPointer)
									if it.Highlighted() {
										it.Background(p.CardHover)
									} else if chosen {
										it.Background(p.SelectedBg)
									}
									it.Children(func() {
										if bmp := theme.AgentBrandBitmap(ag.Kind, p.Dark); bmp != nil {
											ui.Image(c, bmp).Size(16, 16).Fit(ui.Contain).Shrink(0)
										}
										txt := ui.Text(c, formatNewSessionAgentLabel(ag)).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1)
										if chosen {
											txt.FontWeight(600).TextColor(p.Orange)
											if ic := theme.Icon("check"); ic != nil {
												ui.Icon(c, ic).FontSize(12).TextColor(p.Orange).Shrink(0)
											}
										}
									})
								}
							})
							if sel.Trigger.Changed() {
								s.newSess.mu.Lock()
								s.newSess.agentID = agVal
								wsCur := s.newSess.workspace
								s.newSess.mu.Unlock()
								if wtEnabled && strings.TrimSpace(wsCur) != "" {
									nextConn := projectConnID
									if ag, ok := snap.Agents[agVal]; ok {
										nextConn = strings.TrimSpace(ag.ConnectionID)
									}
									s.probeNewSessionWorktrees(wsCur, nextConn)
								}
							}
						}
					})

					// 2. Optional session title
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						titleLbl := "会话名称（选填）"
						titlePh := "留空由 Agent 自动命名"
						if isOffice {
							titleLbl = "对话主题（选填）"
							titlePh = "留空自动命名"
						}
						ui.Text(c, titleLbl).FontSize(12).FontWeight(620).TextColor(p.Ink)
						titleDraft := title
						in := ui.TextInput(c.Key(fmt.Sprintf("new-sess-title-%d", epoch)), &titleDraft).
							FillWidth().
							Placeholder(titlePh).
							Label(titleLbl)
						if in.Changed() {
							s.newSess.mu.Lock()
							s.newSess.title = titleDraft
							s.newSess.mu.Unlock()
						}
					})

					// 3. Workspace (locked when opened from a project with workspace, editable otherwise)
					if !isOffice || workspace != "" {
						ui.Column(c).FillWidth().Gap(5).Children(func() {
							wsLbl := "工作区"
							if isOffice {
								wsLbl = "工作目录"
							}
							ui.Text(c, wsLbl).FontSize(12).FontWeight(620).TextColor(p.Ink)
							if lockedWorkspace {
								ui.Box(c).FillWidth().Padding(8, 10).Radius(8).Background(p.WellBg).Border(1, p.Border).Children(func() {
									ui.Text(c, workspace).FontSize(12).Font("monospace").TextColor(p.Muted).SingleLine()
								})
							} else {
								wsDraft := workspace
								wsIn := ui.TextInput(c.Key(fmt.Sprintf("new-sess-ws-%d", epoch)), &wsDraft).
									FillWidth().
									Placeholder("/path/to/workspace").
									Label(wsLbl)
								if wsIn.Changed() {
									s.newSess.mu.Lock()
									s.newSess.workspace = wsDraft
									if !s.newSess.wtPathCustomized {
										s.newSess.wtPath = computeWorktreePath(wsDraft, s.newSess.wtBranch, s.newSess.wtLayout, "", "")
									}
									s.newSess.mu.Unlock()
								}
								if wsIn.Submitted() && wtEnabled && strings.TrimSpace(wsDraft) != "" {
									effConn := projectConnID
									if ag, ok := snap.Agents[effectiveAgentID]; ok {
										effConn = strings.TrimSpace(ag.ConnectionID)
									}
									s.probeNewSessionWorktrees(wsDraft, effConn)
								}
							}
						})
					}

					// 4. Git Worktree Configuration Section (1:1 WorktreeConfigSection.tsx)
					if wtEnabled && strings.TrimSpace(workspace) != "" {
						s.renderNewSessionWorktreeSection(c, p, snap, epoch, workspace, title, submitting, wtLoading, wtInfo, wtMode, wtCreateBranch, wtBranch, wtBaseRef, wtLayout, wtPath, wtPathCustomized, wtExistingPath, wtCopySnap)
					}

					if submitError != "" {
						ui.Row(c).FillWidth().Padding(8, 10).Gap(6).Radius(8).Background(p.WellBg).Border(1, p.Red).AlignItems(ui.Center).Children(func() {
							ui.Text(c, submitError).FontSize(11.5).TextColor(p.Red)
						})
					}
				})
			})

		// Footer
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).MarginTop(2).Children(func() {
			cancelBtn := ui.ButtonBase(c.Key("new-sess-cancel")).
				Height(32).
				Padding(0, 14).
				Radius(8).
				Background(p.CardBg).
				Border(1, p.Border).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("取消新建会话").
				Disabled(submitting)
			if cancelBtn.Hovered() {
				cancelBtn.Background(p.CardHover)
			}
			cancelBtn.Children(func() {
				ui.Text(c, "取消").FontSize(12.5).TextColor(p.Ink)
			})
			if cancelBtn.Clicked() {
				open = false
			}

			canSubmit := !submitting && effectiveAgentID != "" && !wtInvalid
			submitLabel := "创建会话"
			if isOffice {
				submitLabel = "开始对话"
			} else if wtEnabled && wtInfo != nil && wtInfo.IsGitRepo && wtMode == "create" {
				submitLabel = "创建 Worktree 并新建会话"
			}
			if submitting {
				submitLabel = "创建中…"
			}
			okBtn := ui.ButtonBase(c.Key("new-sess-submit")).
				Height(32).
				Padding(0, 16).
				Radius(8).
				Background(p.Orange).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label(submitLabel).
				Disabled(!canSubmit)
			if !canSubmit {
				okBtn.Opacity(0.5)
			}
			okBtn.Children(func() {
				ui.Text(c, submitLabel).FontSize(12.5).FontWeight(620).TextColor(p.SubmitInk)
			})
			if okBtn.Clicked() && canSubmit {
				s.submitNewSession(effectiveAgentID, wtEnabled)
			}
		})
	})

	if !open && !submitting {
		s.newSess.mu.Lock()
		s.newSess.open = false
		s.newSess.mu.Unlock()
	}
}

func (s *Sidebar) renderNewSessionWorktreeSection(
	c *ui.Context,
	p theme.Palette,
	snap *sidebarSnapshot,
	epoch int,
	workspace, title string,
	submitting, wtLoading bool,
	wtInfo *api.GitWorktreesResponse,
	wtMode string,
	wtCreateBranch bool,
	wtBranch, wtBaseRef, wtLayout, wtPath string,
	wtPathCustomized bool,
	wtExistingPath string,
	wtCopySnap map[string]bool,
) {
	if wtLoading && wtInfo == nil {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Padding(2, 0).Children(func() {
			if ic := theme.Icon("git-branch"); ic != nil {
				ui.Icon(c, ic).FontSize(13).TextColor(p.Muted)
			}
			ui.Text(c, "正在检测 Git Worktree 支持…").FontSize(11.5).TextColor(p.Muted)
		})
		return
	}
	if wtInfo == nil || !wtInfo.IsGitRepo {
		return
	}

	var linked []api.GitWorktreeEntry
	for _, wt := range wtInfo.Worktrees {
		if !wt.IsMain && !wt.Bare && !wt.Prunable {
			linked = append(linked, wt)
		}
	}

	effRoot := wtInfo.MainWorkspace
	if effRoot == "" {
		effRoot = workspace
	}

	updateBranch := func(br string, createBr bool) {
		s.newSess.mu.Lock()
		s.newSess.wtBranch = br
		s.newSess.wtCreateBranch = createBr
		if !s.newSess.wtPathCustomized {
			s.newSess.wtPath = computeWorktreePath(effRoot, br, s.newSess.wtLayout, wtInfo.DefaultSiblingBase, wtInfo.DefaultInsideBase)
		}
		s.newSess.mu.Unlock()
	}

	updateLayout := func(lay string) {
		s.newSess.mu.Lock()
		s.newSess.wtLayout = lay
		if !s.newSess.wtPathCustomized {
			s.newSess.wtPath = computeWorktreePath(effRoot, s.newSess.wtBranch, lay, wtInfo.DefaultSiblingBase, wtInfo.DefaultInsideBase)
		}
		s.newSess.mu.Unlock()
	}

	ui.Column(c).
		FillWidth().
		Padding(10, 12).
		Gap(9).
		Radius(10).
		Background(p.WellBg).
		Border(1, p.Border).
		Children(func() {
			// Header
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					if ic := theme.Icon("git-branch"); ic != nil {
						ui.Icon(c, ic).FontSize(14).TextColor(p.Orange)
					}
					ui.Text(c, "Git Worktree 工作区").FontSize(12).FontWeight(650).TextColor(p.Ink)
				})
				if wtInfo.CurrentBranch != "" {
					ui.Box(c).Padding(2, 6).Radius(5).Background(p.CardBg).Border(1, p.Border).Children(func() {
						ui.Text(c, "当前分支："+wtInfo.CurrentBranch).FontSize(10.5).TextColor(p.Muted).SingleLine()
					})
				}
			})

			// Mode segmented control: 当前工作区 / 新建 Worktree / 复用已有 (N)
			type segOpt struct {
				Val   string
				Label string
			}
			modes := []segOpt{
				{Val: "none", Label: "当前工作区"},
				{Val: "create", Label: "新建 Worktree"},
			}
			if len(linked) > 0 {
				modes = append(modes, segOpt{Val: "existing", Label: fmt.Sprintf("复用已有 (%d)", len(linked))})
			}
			ui.Row(c).FillWidth().Padding(2).Gap(2).Radius(8).Background(p.CardBg).Border(1, p.Border).Children(func() {
				for _, m := range modes {
					opt := m
					active := wtMode == opt.Val
					btn := ui.ButtonBase(c.Key("wt-mode-"+opt.Val)).
						Grow(1).
						Height(26).
						Radius(6).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Cursor(ui.CursorPointer).
						Label(opt.Label).
						Checked(active).
						Disabled(submitting)
					if active {
						btn.Background(p.SelectedBg).Border(1, p.Orange)
					} else if btn.Hovered() {
						btn.Background(p.CardHover)
					}
					btn.Children(func() {
						fg := p.Muted
						if active {
							fg = p.Orange
						}
						txt := ui.Text(c, opt.Label).FontSize(11.5).TextColor(fg).SingleLine()
						if active {
							txt.FontWeight(620)
						}
					})
					if btn.Clicked() {
						s.newSess.mu.Lock()
						s.newSess.wtMode = opt.Val
						if opt.Val == "existing" && s.newSess.wtExistingPath == "" && len(linked) > 0 {
							s.newSess.wtExistingPath = linked[0].Path
						}
						s.newSess.mu.Unlock()
					}
				}
			})

			if wtMode == "create" {
				// New branch vs existing local branch toggle + optional title slug button
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
					ui.Row(c).Padding(2).Gap(2).Radius(7).Background(p.CardBg).Border(1, p.Border).Children(func() {
						renderBrMode := func(createMode bool, lbl string) {
							active := wtCreateBranch == createMode
							b := ui.ButtonBase(c.Key("wt-brmode-"+lbl)).
								Height(22).
								Padding(0, 8).
								Radius(5).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label(lbl).
								Disabled(submitting)
							if active {
								b.Background(p.SelectedBg).Border(1, p.Orange)
							}
							b.Children(func() {
								fg := p.Muted
								if active {
									fg = p.Orange
								}
								ui.Text(c, lbl).FontSize(11).FontWeight(580).TextColor(fg)
							})
							if b.Clicked() && wtCreateBranch != createMode {
								if !createMode {
									firstFree := ""
									for _, br := range wtInfo.Branches {
										if br.OccupiedByPath == "" {
											firstFree = br.Name
											break
										}
									}
									updateBranch(firstFree, false)
								} else {
									nextBr := wtBranch
									if nextBr == "" {
										nextBr = defaultGeneratedWorktreeBranch("feat")
									}
									updateBranch(nextBr, true)
								}
							}
						}
						renderBrMode(true, "新建分支")
						renderBrMode(false, "检出已有分支")
					})

					if wtCreateBranch {
						if slug := slugifyBranchFromTitle(title); slug != "" {
							slugBtn := ui.ButtonBase(c.Key("wt-title-slug")).
								Height(22).
								Padding(0, 7).
								Gap(4).
								Radius(5).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("按标题命名").
								Disabled(submitting)
							if slugBtn.Hovered() {
								slugBtn.Background(p.CardHover)
							}
							slugBtn.Children(func() {
								if ic := theme.Icon("sparkles"); ic != nil {
									ui.Icon(c, ic).FontSize(11).TextColor(p.Orange)
								}
								ui.Text(c, "按标题命名").FontSize(11).TextColor(p.Orange)
							})
							if slugBtn.Clicked() {
								pref := wtBranchPrefixRe.FindString(wtBranch)
								if pref == "" {
									pref = "feat/"
								}
								updateBranch(pref+slug, true)
							}
						}
					}
				})

				if wtCreateBranch {
					// New branch name input + prefix pills
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						ui.Text(c, "新分支名称").FontSize(11.5).FontWeight(600).TextColor(p.Ink)
						brDraft := wtBranch
						in := ui.TextInput(c.Key(fmt.Sprintf("wt-branch-%d", epoch)), &brDraft).
							FillWidth().
							Placeholder("例如 feat/login-flow").
							Label("新分支名称")
						if in.Changed() {
							updateBranch(brDraft, true)
						}

						for _, br := range wtInfo.Branches {
							if br.Name == strings.TrimSpace(wtBranch) && br.OccupiedByPath != "" {
								ui.Text(c, "分支已被 "+br.OccupiedByPath+" 占用").FontSize(11).TextColor(p.Red)
								break
							}
						}

						// Prefix pills
						ui.Row(c).Gap(5).Wrap().Children(func() {
							for _, pref := range []string{"feat/", "fix/", "refactor/", "exp/"} {
								pr := pref
								active := strings.HasPrefix(wtBranch, pr)
								chip := ui.ButtonBase(c.Key("wt-pref-"+pr)).
									Height(21).
									Padding(0, 7).
									Radius(5).
									AlignItems(ui.Center).
									Cursor(ui.CursorPointer).
									Label("前缀 " + pr).
									Disabled(submitting)
								if active {
									chip.Background(p.Orange)
								} else {
									chip.Background(p.CardBg).Border(1, p.Border)
								}
								chip.Children(func() {
									fg := p.Muted
									if active {
										fg = p.SubmitInk
									}
									ui.Text(c, pr).FontSize(10.5).Font("monospace").TextColor(fg)
								})
								if chip.Clicked() {
									stripped := wtBranchPrefixRe.ReplaceAllString(wtBranch, "")
									if strings.TrimSpace(stripped) == "" {
										stripped = "task"
									}
									updateBranch(pr+stripped, true)
								}
							}
						})
					})

					// Base branch selector
					if len(wtInfo.Branches) > 0 {
						ui.Column(c).FillWidth().Gap(4).Children(func() {
							ui.Text(c, "基于分支（基线）").FontSize(11.5).FontWeight(600).TextColor(p.Ink)
							baseVal := wtBaseRef
							sel := ui.SelectBase(c.Key("wt-base-sel"), &baseVal)
							curLbl := baseVal
							if curLbl == "" {
								curLbl = "默认当前 HEAD"
							}
							sel.Trigger.
								FillWidth().
								Height(30).
								Padding(0, 9).
								Radius(7).
								Background(p.CardBg).
								Border(1, p.Border).
								AlignItems(ui.Center).
								Justify(ui.SpaceBetween).
								Cursor(ui.CursorPointer).
								Label("基于分支").
								Children(func() {
									ui.Text(c, curLbl).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
									if ic := theme.Icon("chevron-down"); ic != nil {
										ui.Icon(c, ic).FontSize(11.5).TextColor(p.Muted).Shrink(0)
									}
								})
							sel.Popup(func(pop ui.Element) {
								pop.MarginTop(4).MinWidth(240).Padding(4).Radius(9).Background(p.CardBg).Border(1, p.BorderStrong)
								for _, br := range wtInfo.Branches {
									lbl := br.Name
									if br.Name == wtInfo.DefaultBranch {
										lbl += "（默认分支）"
									} else if br.IsCurrent {
										lbl += "（当前）"
									}
									chosen := br.Name == baseVal
									it := sel.Item(br.Name).Padding(6, 9).Radius(6).Cursor(ui.CursorPointer)
									if it.Highlighted() {
										it.Background(p.CardHover)
									} else if chosen {
										it.Background(p.SelectedBg)
									}
									it.Children(func() {
										ui.Text(c, lbl).FontSize(12).TextColor(p.Ink).SingleLine()
									})
								}
							})
							if sel.Trigger.Changed() {
								s.newSess.mu.Lock()
								s.newSess.wtBaseRef = baseVal
								s.newSess.mu.Unlock()
							}
						})
					}
				} else {
					// Checkout existing local branch
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						ui.Text(c, "选择要检出的本地分支").FontSize(11.5).FontWeight(600).TextColor(p.Ink)
						brVal := wtBranch
						sel := ui.SelectBase(c.Key("wt-existing-br-sel"), &brVal)
						curLbl := brVal
						if curLbl == "" {
							curLbl = "选择未被占用的本地分支"
						}
						sel.Trigger.
							FillWidth().
							Height(30).
							Padding(0, 9).
							Radius(7).
							Background(p.CardBg).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Cursor(ui.CursorPointer).
							Label("选择本地分支").
							Children(func() {
								ui.Text(c, curLbl).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
								if ic := theme.Icon("chevron-down"); ic != nil {
									ui.Icon(c, ic).FontSize(11.5).TextColor(p.Muted).Shrink(0)
								}
							})
						sel.Popup(func(pop ui.Element) {
							pop.MarginTop(4).MinWidth(240).Padding(4).Radius(9).Background(p.CardBg).Border(1, p.BorderStrong)
							for _, br := range wtInfo.Branches {
								if br.OccupiedByPath != "" {
									continue
								}
								chosen := br.Name == brVal
								it := sel.Item(br.Name).Padding(6, 9).Radius(6).Cursor(ui.CursorPointer)
								if it.Highlighted() {
									it.Background(p.CardHover)
								} else if chosen {
									it.Background(p.SelectedBg)
								}
								it.Children(func() {
									ui.Text(c, br.Name).FontSize(12).TextColor(p.Ink).SingleLine()
								})
							}
						})
						if sel.Trigger.Changed() {
							updateBranch(brVal, false)
						}
					})
				}

				// Directory layout strategy
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
					ui.Text(c, "目录策略").FontSize(11.5).FontWeight(600).TextColor(p.Ink)
					ui.Row(c).Padding(2).Gap(2).Radius(7).Background(p.CardBg).Border(1, p.Border).Children(func() {
						renderLay := func(lay, lbl string) {
							active := wtLayout == lay
							b := ui.ButtonBase(c.Key("wt-lay-"+lay)).
								Height(22).
								Padding(0, 8).
								Radius(5).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label(lbl).
								Disabled(submitting)
							if active {
								b.Background(p.SelectedBg).Border(1, p.Orange)
							}
							b.Children(func() {
								fg := p.Muted
								if active {
									fg = p.Orange
								}
								ui.Text(c, lbl).FontSize(11).TextColor(fg)
							})
							if b.Clicked() && wtLayout != lay {
								updateLayout(lay)
							}
						}
						renderLay("inside", "仓内 .worktrees/")
						renderLay("sibling", "同级 -worktrees/")
					})
				})

				// Worktree target path
				ui.Column(c).FillWidth().Gap(3).Children(func() {
					ui.Text(c, "Worktree 目录").FontSize(11.5).FontWeight(600).TextColor(p.Ink)
					desc := "将自动写入本地 .git/info/exclude，不会污染 git status"
					if wtLayout == "sibling" {
						desc = "独立存放在主仓库同级目录，与主工作区代码完全隔离"
					}
					ui.Text(c, desc).FontSize(10.5).TextColor(p.Muted)
					pathDraft := wtPath
					in := ui.TextInput(c.Key(fmt.Sprintf("wt-path-%d-%v", epoch, wtPathCustomized)), &pathDraft).
						FillWidth().
						Placeholder("自动生成或手动指定路径").
						Label("Worktree 目录")
					if in.Changed() {
						s.newSess.mu.Lock()
						s.newSess.wtPath = pathDraft
						s.newSess.wtPathCustomized = true
						s.newSess.mu.Unlock()
					}
				})

				// Copyable ignored files checkboxes
				if len(wtInfo.CopyableFiles) > 0 {
					selectedCount := 0
					for _, cf := range wtInfo.CopyableFiles {
						if wtCopySnap[cf.Path] {
							selectedCount++
						}
					}
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Text(c, "同步本地忽略配置").FontSize(11.5).FontWeight(600).TextColor(p.Ink)
							ui.Text(c, fmt.Sprintf("已选 %d/%d", selectedCount, len(wtInfo.CopyableFiles))).FontSize(10.5).TextColor(p.Muted)
						})
						for _, cf := range wtInfo.CopyableFiles {
							filePath := cf.Path
							checked := wtCopySnap[filePath]
							lbl := fmt.Sprintf("%s (%s)", filePath, formatCopyFileSize(cf.Size))
							cb := ui.Checkbox(c.Key("wt-copy-"+filePath), &checked, lbl).Disabled(submitting)
							if cb.Changed() {
								s.newSess.mu.Lock()
								if s.newSess.wtCopyFiles == nil {
									s.newSess.wtCopyFiles = make(map[string]bool)
								}
								s.newSess.wtCopyFiles[filePath] = checked
								s.newSess.mu.Unlock()
							}
						}
					})
				}
			}

			if wtMode == "existing" {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, wt := range linked {
						entry := wt
						selected := workspaceKeyExact(entry.Path) == workspaceKeyExact(wtExistingPath)
						card := ui.ButtonBase(c.Key("wt-exist-"+entry.Path)).
							FillWidth().
							Padding(8, 10).
							Radius(8).
							Cursor(ui.CursorPointer).
							Label("复用 Worktree " + entry.Branch).
							Disabled(submitting)
						if selected {
							card.Background(p.SelectedBg).Border(1.5, p.Orange)
						} else if card.Hovered() {
							card.Background(p.CardHover).Border(1, p.BorderStrong)
						} else {
							card.Background(p.CardBg).Border(1, p.Border)
						}
						card.Children(func() {
							ui.Column(c).FillWidth().Gap(3).Children(func() {
								ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
									ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
										if ic := theme.Icon("folder"); ic != nil {
											fg := p.Muted
											if selected {
												fg = p.Orange
											}
											ui.Icon(c, ic).FontSize(13).TextColor(fg).Shrink(0)
										}
										br := entry.Branch
										if br == "" {
											br = "(detached)"
										}
										ui.Text(c, br).FontSize(12).FontWeight(620).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
									})
									ui.Row(c).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
										if entry.StatusLoaded {
											stText := "干净"
											stColor := p.Muted
											if entry.Dirty {
												stText = fmt.Sprintf("%d 处修改", entry.ChangedFiles)
												stColor = p.Orange
											}
											ui.Text(c, stText).FontSize(10.5).TextColor(stColor)
										}
										if selected {
											if ic := theme.Icon("check"); ic != nil {
												ui.Icon(c, ic).FontSize(13).TextColor(p.Orange)
											}
										}
									})
								})
								ui.Text(c, entry.Path).FontSize(10.5).Font("monospace").TextColor(p.Muted).SingleLine()
							})
						})
						if card.Clicked() {
							s.newSess.mu.Lock()
							s.newSess.wtExistingPath = entry.Path
							s.newSess.mu.Unlock()
						}
					}
				})
			}
		})
}
