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

	"github.com/egoist/mygo/style"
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

	open      bool
	epoch     int
	syncEpoch uint64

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
	isOffice := s.IsOfficeProfile()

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
	s.newSess.syncEpoch++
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
	return state.IsPluginEnabledInMap(enabledPlugins, workflowGitWorktreePluginID)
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
			s.newSess.syncEpoch++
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

func (s *Sidebar) resolveNewSessionAgents(snap *sidebarSnapshot, hasProject bool, projectConnID, agentID string) ([]api.Agent, string) {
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
	return choices, effectiveAgentID
}

func (s *Sidebar) renderNewSessionDialog() {
	isOpen := func() bool {
		return s.NewSessionDialogOpen()
	}
	canDismiss := func() bool {
		s.newSess.mu.Lock()
		defer s.newSess.mu.Unlock()
		return !s.newSess.submitting
	}
	onDismiss := func() {
		s.newSess.mu.Lock()
		if !s.newSess.submitting {
			s.newSess.open = false
		}
		s.newSess.mu.Unlock()
	}

	renderBraunDialog(s.modalRev(), isOpen, canDismiss, onDismiss, func(backdrop, panel ui.Element) {
		c := ui.Current()

		titleSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.newSess.mu.Lock()
			defer s.newSess.mu.Unlock()
			return s.newSess.title, s.newSess.syncEpoch
		})
		workspaceSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.newSess.mu.Lock()
			defer s.newSess.mu.Unlock()
			return s.newSess.workspace, s.newSess.syncEpoch
		})
		wtBranchSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.newSess.mu.Lock()
			defer s.newSess.mu.Unlock()
			return s.newSess.wtBranch, s.newSess.syncEpoch
		})
		wtPathSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.newSess.mu.Lock()
			defer s.newSess.mu.Unlock()
			return s.newSess.wtPath, s.newSess.syncEpoch
		})

		backdrop.Style(style.Background(func() style.Color {
			return s.modalPalette().OverlayBackdrop
		}))
		panel.Key("new-session-dialog").Style(
			style.Width(500),
			style.MaxHeight(680),
			style.Padding(18),
			style.Gap(12),
			style.Radius(12),
			style.BorderWidth(1),
			style.Background(func() style.Color { return s.modalPalette().CardBg }),
			style.BorderColor(func() style.Color { return s.modalPalette().BorderStrong }),
			style.Shadow(func() []style.BoxShadow {
				return []style.BoxShadow{modalPanelShadow(s.modalPalette().Dark)}
			}),
		)

		// Header
		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()

			s.newSess.mu.Lock()
			isOffice := s.newSess.isOffice
			submitting := s.newSess.submitting
			s.newSess.mu.Unlock()

			dialogTitle := "新建会话"
			if isOffice {
				dialogTitle = "新建对话"
			}
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					if ic := theme.Icon("plus"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(16), style.TextColor(p.Orange))
					}
					ui.Text(dialogTitle).Style(style.FontSize(15), style.FontWeight(680), style.TextColor(p.Ink))
				})
				closeBtn := ui.ButtonBase().Key("new-sess-close").
					Style(
						style.Width(26),
						style.Height(26),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover)),
					).
					Label("关闭新建会话弹窗").
					Disabled(submitting)
				closeBtn.Children(func() {
					if ic := theme.Icon("x"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Muted))
					}
				})
				closeBtn.OnClick(func() {
					s.newSess.mu.Lock()
					if !s.newSess.submitting {
						s.newSess.open = false
					}
					s.newSess.mu.Unlock()
					s.bumpModal()
				})
			})
		})

		// Body (ScrollView kept stable outside ui.Dynamic)
		ui.ScrollView().Key("new-sess-scroll").
			Style(style.Width(style.Fill), style.MaxHeight(520)).
			Children(func() {
				ui.Dynamic(func() {
					s.modalRev().Track()
					p := s.modalPalette()
					snap := s.modalSnapshot(c)

					s.newSess.mu.Lock()
					epoch := s.newSess.epoch
					hasProject := s.newSess.hasProject
					projectKey := s.newSess.projectKey
					projectName := s.newSess.projectName
					projectConnID := s.newSess.projectConnID
					lockedWorkspace := s.newSess.lockedWorkspace
					isOffice := s.newSess.isOffice
					agentID := s.newSess.agentID
					workspace := s.newSess.workspace
					submitting := s.newSess.submitting
					submitError := s.newSess.submitError

					wtMode := s.newSess.wtMode
					wtCreateBranch := s.newSess.wtCreateBranch
					wtBranch := s.newSess.wtBranch
					wtBaseRef := s.newSess.wtBaseRef
					wtLayout := s.newSess.wtLayout
					wtExistingPath := s.newSess.wtExistingPath
					wtLoading := s.newSess.wtLoading
					wtInfo := s.newSess.wtInfo
					wtCopySnap := make(map[string]bool, len(s.newSess.wtCopyFiles))
					for k, v := range s.newSess.wtCopyFiles {
						wtCopySnap[k] = v
					}
					s.newSess.mu.Unlock()

					choices, effectiveAgentID := s.resolveNewSessionAgents(&snap, hasProject, projectConnID, agentID)
					wtEnabled := worktreePluginEnabled(snap.EnabledPlugins, isOffice)

					ui.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(0, 2, 2, 0)).Children(func() {
						// Project indicator or picker
						if hasProject && projectName != "" {
							projLbl := "项目：" + projectName
							if isOffice {
								projLbl = "工作空间：" + projectName
							}
							ui.Row().Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(8), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
									if ic := theme.Icon("folder"); ic != nil {
										ui.Icon(ic).Style(style.FontSize(13.5), style.TextColor(p.Orange), style.NoShrink(true))
									}
									ui.Text(projLbl).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
								})
								envTag := "本机"
								if strings.TrimSpace(projectConnID) != "" && projectConnID != "local" {
									envTag = projectConnID
									if strings.HasPrefix(strings.ToLower(envTag), "wsl") {
										envTag = "WSL"
									}
								}
								ui.Box().Style(style.Padding(2, 6), style.Radius(5), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.NoShrink(true)).Children(func() {
									ui.Text(envTag).Style(style.FontSize(10.5), style.FontWeight(560), style.TextColor(p.Muted), style.SingleLine(true))
								})
							})
						} else if len(snap.Projects) > 0 {
							ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
								ui.Text("所属项目（选填）").Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Ink))

								selProjSig := ui.NewSignal(projectKey).OwnedWrite()
								projMounted := false
								ui.Watch(selProjSig.Get, func(next, _ string) {
									if !projMounted {
										projMounted = true
										return
									}
									if next == projectKey {
										return
									}
									if next == "" {
										s.newSess.mu.Lock()
										s.newSess.hasProject = false
										s.newSess.projectKey = ""
										s.newSess.projectID = ""
										s.newSess.projectName = ""
										s.newSess.projectAgentID = ""
										s.newSess.projectConnID = ""
										s.newSess.lockedWorkspace = false
										s.newSess.mu.Unlock()
										s.bumpModal()
									} else {
										s.OpenNewSessionDialog(next)
										s.bumpModal()
									}
								})

								sel := ui.SelectBase(selProjSig)
								curProjLabel := "自定义工作区（不绑定项目）"
								for _, pr := range snap.Projects {
									if pr.Key == projectKey {
										curProjLabel = pr.Label
										break
									}
								}
								sel.Trigger.Key("new-sess-proj-sel").
									Style(
										style.Width(style.Fill),
										style.Height(34),
										style.Padding(0, 10),
										style.Gap(6),
										style.Radius(8),
										style.Background(p.WellBg),
										style.BorderWidth(1),
										style.BorderColor(p.Border),
										style.Align(style.Center),
										style.Justify(style.SpaceBetween),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
									).
									Label("选择所属项目").
									Children(func() {
										ui.Text(curProjLabel).Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
										if ic := theme.Icon("chevron-down"); ic != nil {
											ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Muted), style.NoShrink(true))
										}
									})
								sel.Popup(func(pop ui.Element) {
									pop.Style(
										style.Margin(4, 0, 0, 0),
										style.MinWidth(280),
										style.Padding(4),
										style.Radius(10),
										style.Background(p.CardBg),
										style.BorderWidth(1),
										style.BorderColor(p.BorderStrong),
									)
									noneItem := sel.Item("").Style(
										style.Padding(7, 10),
										style.Radius(6),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(p.CardHover)),
										style.Focused(style.Background(p.CardHover)),
									)
									noneItem.Children(func() {
										ui.Text("自定义工作区（不绑定项目）").Style(style.FontSize(12), style.TextColor(p.Muted))
									})
									for _, pr := range snap.Projects {
										chosen := pr.Key == projectKey
										itemBg := style.Transparent
										if chosen {
											itemBg = p.SelectedBg
										}
										it := sel.Item(pr.Key).Style(
											style.Padding(7, 10),
											style.Radius(6),
											style.Gap(6),
											style.Align(style.Center),
											style.Cursor(style.CursorPointer),
											style.Background(itemBg),
											style.Hover(style.Background(p.CardHover)),
											style.Focused(style.Background(p.CardHover)),
										)
										it.Children(func() {
											lbl := pr.Label
											if pr.RemoteLabel != "" {
												lbl += " · " + pr.RemoteLabel
											}
											ui.Text(lbl).Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1))
										})
									}
								})
							})
						}

						// 1. Agent selector
						ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
							agentFieldLabel := "选择 Agent"
							if isOffice {
								agentFieldLabel = "选择 AI 助手"
							}
							ui.Text(agentFieldLabel).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Ink))

							if len(choices) == 0 {
								ui.Row().Style(style.Width(style.Fill), style.Padding(9, 10), style.Gap(8), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Red), style.Align(style.Center)).Children(func() {
									if ic := theme.Icon("alert-triangle"); ic != nil {
										ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Red), style.NoShrink(true))
									}
									ui.Text("当前项目运行环境下没有就绪的可用 Agent，请检查连接或设置。").Style(style.FontSize(11.5), style.TextColor(p.Red))
								})
							} else {
								agSig := ui.NewSignal(effectiveAgentID).OwnedWrite()
								agMounted := false
								ui.Watch(agSig.Get, func(next, _ string) {
									if !agMounted {
										agMounted = true
										return
									}
									if next == effectiveAgentID {
										return
									}
									s.newSess.mu.Lock()
									s.newSess.agentID = next
									wsCur := s.newSess.workspace
									s.newSess.mu.Unlock()
									s.bumpModal()
									if wtEnabled && strings.TrimSpace(wsCur) != "" {
										nextConn := projectConnID
										if ag, ok := snap.Agents[next]; ok {
											nextConn = strings.TrimSpace(ag.ConnectionID)
										}
										s.probeNewSessionWorktrees(wsCur, nextConn)
									}
								})

								sel := ui.SelectBase(agSig)
								curAg := choices[0]
								for _, ag := range choices {
									if ag.ID == effectiveAgentID {
										curAg = ag
										break
									}
								}
								sel.Trigger.Key("new-sess-agent-sel").
									Style(
										style.Width(style.Fill),
										style.Height(36),
										style.Padding(0, 10),
										style.Gap(7),
										style.Radius(8),
										style.Background(p.WellBg),
										style.BorderWidth(1),
										style.BorderColor(p.Border),
										style.Align(style.Center),
										style.Justify(style.SpaceBetween),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
									).
									Label(agentFieldLabel).
									Children(func() {
										ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
											if bmp := theme.AgentBrandBitmap(curAg.Kind, p.Dark); bmp != nil {
												ui.Image(bmp).Fit(ui.Contain).Style(style.Width(16), style.Height(16), style.NoShrink(true))
											}
											ui.Text(formatNewSessionAgentLabel(curAg)).Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
										})
										if ic := theme.Icon("chevron-down"); ic != nil {
											ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Muted), style.NoShrink(true))
										}
									})
								sel.Popup(func(pop ui.Element) {
									pop.Style(
										style.Margin(4, 0, 0, 0),
										style.MinWidth(320),
										style.Padding(4),
										style.Radius(10),
										style.Background(p.CardBg),
										style.BorderWidth(1),
										style.BorderColor(p.BorderStrong),
									)
									for _, ag := range choices {
										chosen := ag.ID == effectiveAgentID
										itemBg := style.Transparent
										if chosen {
											itemBg = p.SelectedBg
										}
										it := sel.Item(ag.ID).Style(
											style.Padding(7, 10),
											style.Radius(6),
											style.Gap(7),
											style.Align(style.Center),
											style.Cursor(style.CursorPointer),
											style.Background(itemBg),
											style.Hover(style.Background(p.CardHover)),
											style.Focused(style.Background(p.CardHover)),
										)
										it.Children(func() {
											if bmp := theme.AgentBrandBitmap(ag.Kind, p.Dark); bmp != nil {
												ui.Image(bmp).Fit(ui.Contain).Style(style.Width(16), style.Height(16), style.NoShrink(true))
											}
											txtColor := p.Ink
											txtWeight := style.Weight(400)
											if chosen {
												txtColor = p.Orange
												txtWeight = 600
											}
											ui.Text(formatNewSessionAgentLabel(ag)).Style(
												style.FontSize(12.5),
												style.FontWeight(txtWeight),
												style.TextColor(txtColor),
												style.SingleLine(true),
												style.Grow(1),
											)
											if chosen {
												if ic := theme.Icon("check"); ic != nil {
													ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Orange), style.NoShrink(true))
												}
											}
										})
									}
								})
							}
						})

						// 2. Optional session title
						ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
							titleLbl := "会话名称（选填）"
							titlePh := "留空由 Agent 自动命名"
							if isOffice {
								titleLbl = "对话主题（选填）"
								titlePh = "留空自动命名"
							}
							ui.Text(titleLbl).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Ink))
							ui.TextInput(titleSig).
								Placeholder(titlePh).
								OnChange(func() {
									val := titleSig.Peek()
									s.newSess.mu.Lock()
									s.newSess.title = val
									s.newSess.mu.Unlock()
								}).
								Key(fmt.Sprintf("new-sess-title-%d", epoch)).
								Style(style.Width(style.Fill)).
								Label(titleLbl)
						})

						// 3. Workspace (locked when opened from a project with workspace, editable otherwise)
						if !isOffice || workspace != "" {
							ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
								wsLbl := "工作区"
								if isOffice {
									wsLbl = "工作目录"
								}
								ui.Text(wsLbl).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Ink))
								if lockedWorkspace {
									ui.Box().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
										ui.Text(workspace).Style(style.FontSize(12), style.Font("monospace"), style.TextColor(p.Muted), style.SingleLine(true))
									})
								} else {
									ui.TextInput(workspaceSig).
										Placeholder("/path/to/workspace").
										OnChange(func() {
											val := workspaceSig.Peek()
											var nextWtPath string
											var updateWtPath bool
											s.newSess.mu.Lock()
											s.newSess.workspace = val
											if !s.newSess.wtPathCustomized {
												nextWtPath = computeWorktreePath(val, s.newSess.wtBranch, s.newSess.wtLayout, "", "")
												s.newSess.wtPath = nextWtPath
												updateWtPath = true
											}
											s.newSess.mu.Unlock()
											if updateWtPath && wtPathSig.Peek() != nextWtPath {
												wtPathSig.Set(nextWtPath)
											}
										}).
										OnSubmit(func() {
											wsVal := workspaceSig.Peek()
											if wtEnabled && strings.TrimSpace(wsVal) != "" {
												effConn := projectConnID
												if ag, ok := snap.Agents[effectiveAgentID]; ok {
													effConn = strings.TrimSpace(ag.ConnectionID)
												}
												s.probeNewSessionWorktrees(wsVal, effConn)
											}
										}).
										Key(fmt.Sprintf("new-sess-ws-%d", epoch)).
										Style(style.Width(style.Fill)).
										Label(wsLbl)
								}
							})
						}

						// 4. Git Worktree Configuration Section (1:1 WorktreeConfigSection.tsx)
						if wtEnabled && strings.TrimSpace(workspace) != "" {
							s.renderNewSessionWorktreeSection(
								p, epoch, workspace, submitting, wtLoading, wtInfo,
								wtMode, wtCreateBranch, wtBranch, wtBaseRef, wtLayout,
								wtExistingPath, wtCopySnap,
								titleSig, wtBranchSig, wtPathSig,
							)
						}

						if submitError != "" {
							ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(6), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Red), style.Align(style.Center)).Children(func() {
								ui.Text(submitError).Style(style.FontSize(11.5), style.TextColor(p.Red))
							})
						}
					})
				})
			})

		// Footer
		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()
			snap := s.modalSnapshot(c)

			s.newSess.mu.Lock()
			hasProject := s.newSess.hasProject
			projectConnID := s.newSess.projectConnID
			isOffice := s.newSess.isOffice
			agentID := s.newSess.agentID
			submitting := s.newSess.submitting
			wtMode := s.newSess.wtMode
			wtExistingPath := s.newSess.wtExistingPath
			wtInfo := s.newSess.wtInfo
			s.newSess.mu.Unlock()

			_, effectiveAgentID := s.resolveNewSessionAgents(&snap, hasProject, projectConnID, agentID)
			wtEnabled := worktreePluginEnabled(snap.EnabledPlugins, isOffice)

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Margin(2, 0, 0, 0)).Children(func() {
				cancelBtn := ui.ButtonBase().Key("new-sess-cancel").
					Style(
						style.Height(32),
						style.Padding(0, 14),
						style.Radius(8),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.Border),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover)),
					).
					Label("取消新建会话").
					Disabled(submitting)
				cancelBtn.Children(func() {
					ui.Text("取消").Style(style.FontSize(12.5), style.TextColor(p.Ink))
				})
				cancelBtn.OnClick(func() {
					s.newSess.mu.Lock()
					if !s.newSess.submitting {
						s.newSess.open = false
					}
					s.newSess.mu.Unlock()
					s.bumpModal()
				})

				isBranchOccupied := func(branch string) bool {
					if wtInfo == nil {
						return false
					}
					cur := strings.TrimSpace(branch)
					if cur == "" {
						return false
					}
					for _, br := range wtInfo.Branches {
						if br.Name == cur && strings.TrimSpace(br.OccupiedByPath) != "" {
							return true
						}
					}
					return false
				}
				canSubmitTrack := func() bool {
					if submitting || effectiveAgentID == "" {
						return false
					}
					if wtEnabled && wtInfo != nil && wtInfo.IsGitRepo {
						if wtMode == "create" {
							br := strings.TrimSpace(wtBranchSig.Get())
							if br == "" || isBranchOccupied(br) {
								return false
							}
						}
						if wtMode == "existing" && strings.TrimSpace(wtExistingPath) == "" {
							return false
						}
					}
					return true
				}
				canSubmitPeek := func() bool {
					if submitting || effectiveAgentID == "" {
						return false
					}
					if wtEnabled && wtInfo != nil && wtInfo.IsGitRepo {
						if wtMode == "create" {
							br := strings.TrimSpace(wtBranchSig.Peek())
							if br == "" || isBranchOccupied(br) {
								return false
							}
						}
						if wtMode == "existing" && strings.TrimSpace(wtExistingPath) == "" {
							return false
						}
					}
					return true
				}

				submitLabel := "创建会话"
				if isOffice {
					submitLabel = "开始对话"
				} else if wtEnabled && wtInfo != nil && wtInfo.IsGitRepo && wtMode == "create" {
					submitLabel = "创建 Worktree 并新建会话"
				}
				if submitting {
					submitLabel = "创建中…"
				}
				okBtn := ui.ButtonBase().Key("new-sess-submit").
					Style(
						style.Height(32),
						style.Padding(0, 16),
						style.Radius(8),
						style.Background(p.Orange),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Disabled(style.Opacity(0.5)),
					).
					Label(submitLabel).
					Disabled(func() bool { return !canSubmitTrack() })
				okBtn.Children(func() {
					ui.Text(submitLabel).Style(style.FontSize(12.5), style.FontWeight(620), style.TextColor(p.SubmitInk))
				})
				okBtn.OnClick(func() {
					if canSubmitPeek() {
						s.submitNewSession(effectiveAgentID, wtEnabled)
					}
				})
			})
		})
	})
}

func (s *Sidebar) renderNewSessionWorktreeSection(
	p theme.Palette,
	epoch int,
	workspace string,
	submitting, wtLoading bool,
	wtInfo *api.GitWorktreesResponse,
	wtMode string,
	wtCreateBranch bool,
	wtBranch, wtBaseRef, wtLayout string,
	wtExistingPath string,
	wtCopySnap map[string]bool,
	titleSig, wtBranchSig, wtPathSig *ui.Signal[string],
) {
	if wtLoading && wtInfo == nil {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Padding(2, 0)).Children(func() {
			if ic := theme.Icon("git-branch"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted))
			}
			ui.Text("正在检测 Git Worktree 支持…").Style(style.FontSize(11.5), style.TextColor(p.Muted))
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

	updateBranchProgrammatic := func(br string, createBr bool) {
		s.newSess.mu.Lock()
		s.newSess.wtBranch = br
		s.newSess.wtCreateBranch = createBr
		if !s.newSess.wtPathCustomized {
			s.newSess.wtPath = computeWorktreePath(effRoot, br, s.newSess.wtLayout, wtInfo.DefaultSiblingBase, wtInfo.DefaultInsideBase)
		}
		s.newSess.syncEpoch++
		s.newSess.mu.Unlock()
		s.bumpModal()
	}

	updateBranchFromInput := func(br string) {
		var nextPath string
		var updatePath bool
		s.newSess.mu.Lock()
		s.newSess.wtBranch = br
		s.newSess.wtCreateBranch = true
		if !s.newSess.wtPathCustomized {
			nextPath = computeWorktreePath(effRoot, br, s.newSess.wtLayout, wtInfo.DefaultSiblingBase, wtInfo.DefaultInsideBase)
			s.newSess.wtPath = nextPath
			updatePath = true
		}
		s.newSess.mu.Unlock()
		if updatePath && wtPathSig.Peek() != nextPath {
			wtPathSig.Set(nextPath)
		}
	}

	updateLayout := func(lay string) {
		s.newSess.mu.Lock()
		s.newSess.wtLayout = lay
		if !s.newSess.wtPathCustomized {
			s.newSess.wtPath = computeWorktreePath(effRoot, s.newSess.wtBranch, lay, wtInfo.DefaultSiblingBase, wtInfo.DefaultInsideBase)
			s.newSess.syncEpoch++
		}
		s.newSess.mu.Unlock()
		s.bumpModal()
	}

	ui.Column().
		Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(9), style.Radius(10), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).
		Children(func() {
			// Header
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					if ic := theme.Icon("git-branch"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Orange))
					}
					ui.Text("Git Worktree 工作区").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink))
				})
				if wtInfo.CurrentBranch != "" {
					ui.Box().Style(style.Padding(2, 6), style.Radius(5), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Text("当前分支："+wtInfo.CurrentBranch).Style(style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true))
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
			ui.Row().Style(style.Width(style.Fill), style.Padding(2), style.Gap(2), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
				for _, m := range modes {
					opt := m
					active := wtMode == opt.Val
					btnAttrs := []style.Attr{
						style.Grow(1),
						style.Height(26),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
					}
					if active {
						btnAttrs = append(btnAttrs, style.Background(p.SelectedBg), style.BorderWidth(1), style.BorderColor(p.Orange))
					} else {
						btnAttrs = append(btnAttrs, style.Hover(style.Background(p.CardHover)))
					}
					btn := ui.ButtonBase().Key("wt-mode-" + opt.Val).
						Style(btnAttrs...).
						Label(opt.Label).
						Checked(active).
						Disabled(submitting)
					btn.Children(func() {
						fg := p.Muted
						txtWeight := style.Weight(400)
						if active {
							fg = p.Orange
							txtWeight = 620
						}
						ui.Text(opt.Label).Style(style.FontSize(11.5), style.FontWeight(txtWeight), style.TextColor(fg), style.SingleLine(true))
					})
					btn.OnClick(func() {
						s.newSess.mu.Lock()
						s.newSess.wtMode = opt.Val
						if opt.Val == "existing" && s.newSess.wtExistingPath == "" && len(linked) > 0 {
							s.newSess.wtExistingPath = linked[0].Path
						}
						s.newSess.mu.Unlock()
						s.bumpModal()
					})
				}
			})

			if wtMode == "create" {
				// New branch vs existing local branch toggle + optional title slug button
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(6)).Children(func() {
					ui.Row().Style(style.Padding(2), style.Gap(2), style.Radius(7), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						renderBrMode := func(createMode bool, lbl string) {
							active := wtCreateBranch == createMode
							bAttrs := []style.Attr{
								style.Height(22),
								style.Padding(0, 8),
								style.Radius(5),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
							}
							if active {
								bAttrs = append(bAttrs, style.Background(p.SelectedBg), style.BorderWidth(1), style.BorderColor(p.Orange))
							} else {
								bAttrs = append(bAttrs, style.Hover(style.Background(p.CardHover)))
							}
							b := ui.ButtonBase().Key("wt-brmode-" + lbl).
								Style(bAttrs...).
								Label(lbl).
								Disabled(submitting)
							b.Children(func() {
								fg := p.Muted
								if active {
									fg = p.Orange
								}
								ui.Text(lbl).Style(style.FontSize(11), style.FontWeight(580), style.TextColor(fg))
							})
							b.OnClick(func() {
								if wtCreateBranch == createMode {
									return
								}
								if !createMode {
									firstFree := ""
									for _, br := range wtInfo.Branches {
										if br.OccupiedByPath == "" {
											firstFree = br.Name
											break
										}
									}
									updateBranchProgrammatic(firstFree, false)
								} else {
									nextBr := strings.TrimSpace(wtBranchSig.Peek())
									if nextBr == "" {
										nextBr = defaultGeneratedWorktreeBranch("feat")
									}
									updateBranchProgrammatic(nextBr, true)
								}
							})
						}
						renderBrMode(true, "新建分支")
						renderBrMode(false, "检出已有分支")
					})

					if wtCreateBranch {
						ui.Show(func() bool { return slugifyBranchFromTitle(titleSig.Get()) != "" }, func() {
							slugBtn := ui.ButtonBase().Key("wt-title-slug").
								Style(
									style.Height(22),
									style.Padding(0, 7),
									style.Gap(4),
									style.Radius(5),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(p.CardHover)),
								).
								Label("按标题命名").
								Disabled(submitting)
							slugBtn.Children(func() {
								if ic := theme.Icon("sparkles"); ic != nil {
									ui.Icon(ic).Style(style.FontSize(11), style.TextColor(p.Orange))
								}
								ui.Text("按标题命名").Style(style.FontSize(11), style.TextColor(p.Orange))
							})
							slugBtn.OnClick(func() {
								slug := slugifyBranchFromTitle(titleSig.Peek())
								if slug == "" {
									return
								}
								pref := wtBranchPrefixRe.FindString(wtBranchSig.Peek())
								if pref == "" {
									pref = "feat/"
								}
								updateBranchProgrammatic(pref+slug, true)
							})
						})
					}
				})

				if wtCreateBranch {
					// New branch name input + prefix pills
					ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
						ui.Text("新分支名称").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink))
						ui.TextInput(wtBranchSig).
							Placeholder("例如 feat/login-flow").
							OnChange(func() {
								updateBranchFromInput(wtBranchSig.Peek())
							}).
							Key(fmt.Sprintf("wt-branch-%d", epoch)).
							Style(style.Width(style.Fill)).
							Label("新分支名称")

						occupiedWarning := func() string {
							cur := strings.TrimSpace(wtBranchSig.Get())
							for _, br := range wtInfo.Branches {
								if br.Name == cur && br.OccupiedByPath != "" {
									return "分支已被 " + br.OccupiedByPath + " 占用"
								}
							}
							return ""
						}
						ui.Show(func() bool { return occupiedWarning() != "" }, func() {
							ui.Text(occupiedWarning).Style(style.FontSize(11), style.TextColor(p.Red))
						})

						// Prefix pills
						activePillAttr := style.Of(style.Background(p.Orange), style.BorderWidth(0))
						inactivePillAttr := style.Of(style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border))
						ui.Row().Style(style.Gap(5), style.Wrap(true)).Children(func() {
							for _, pref := range []string{"feat/", "fix/", "refactor/", "exp/"} {
								pr := pref
								chip := ui.ButtonBase().Key("wt-pref-"+pr).
									Style(
										style.Height(21),
										style.Padding(0, 7),
										style.Radius(5),
										style.Align(style.Center),
										style.Cursor(style.CursorPointer),
										style.Dynamic(func() style.Attr {
											if strings.HasPrefix(wtBranchSig.Get(), pr) {
												return activePillAttr
											}
											return inactivePillAttr
										}),
									).
									Label("前缀 " + pr).
									Disabled(submitting)
								chip.Children(func() {
									ui.Text(pr).Style(
										style.FontSize(10.5),
										style.Font("monospace"),
										style.TextColor(func() style.Color {
											if strings.HasPrefix(wtBranchSig.Get(), pr) {
												return p.SubmitInk
											}
											return p.Muted
										}),
									)
								})
								chip.OnClick(func() {
									stripped := wtBranchPrefixRe.ReplaceAllString(wtBranchSig.Peek(), "")
									if strings.TrimSpace(stripped) == "" {
										stripped = "task"
									}
									updateBranchProgrammatic(pr+stripped, true)
								})
							}
						})
					})

					// Base branch selector
					if len(wtInfo.Branches) > 0 {
						ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
							ui.Text("基于分支（基线）").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink))

							baseSig := ui.NewSignal(wtBaseRef).OwnedWrite()
							baseMounted := false
							ui.Watch(baseSig.Get, func(next, _ string) {
								if !baseMounted {
									baseMounted = true
									return
								}
								if next != wtBaseRef {
									s.newSess.mu.Lock()
									s.newSess.wtBaseRef = next
									s.newSess.syncEpoch++
									s.newSess.mu.Unlock()
									s.bumpModal()
								}
							})

							sel := ui.SelectBase(baseSig)
							curLbl := wtBaseRef
							if curLbl == "" {
								curLbl = "默认当前 HEAD"
							}
							sel.Trigger.Key("wt-base-sel").
								Style(
									style.Width(style.Fill),
									style.Height(30),
									style.Padding(0, 9),
									style.Radius(7),
									style.Background(p.CardBg),
									style.BorderWidth(1),
									style.BorderColor(p.Border),
									style.Align(style.Center),
									style.Justify(style.SpaceBetween),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
								).
								Label("基于分支").
								Children(func() {
									ui.Text(curLbl).Style(style.FontSize(12), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
									if ic := theme.Icon("chevron-down"); ic != nil {
										ui.Icon(ic).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.NoShrink(true))
									}
								})
							sel.Popup(func(pop ui.Element) {
								pop.Style(
									style.Margin(4, 0, 0, 0),
									style.MinWidth(240),
									style.Padding(4),
									style.Radius(9),
									style.Background(p.CardBg),
									style.BorderWidth(1),
									style.BorderColor(p.BorderStrong),
								)
								for _, br := range wtInfo.Branches {
									lbl := br.Name
									if br.Name == wtInfo.DefaultBranch {
										lbl += "（默认分支）"
									} else if br.IsCurrent {
										lbl += "（当前）"
									}
									chosen := br.Name == wtBaseRef
									itemBg := style.Transparent
									if chosen {
										itemBg = p.SelectedBg
									}
									it := sel.Item(br.Name).Style(
										style.Padding(6, 9),
										style.Radius(6),
										style.Cursor(style.CursorPointer),
										style.Background(itemBg),
										style.Hover(style.Background(p.CardHover)),
										style.Focused(style.Background(p.CardHover)),
									)
									it.Children(func() {
										ui.Text(lbl).Style(style.FontSize(12), style.TextColor(p.Ink), style.SingleLine(true))
									})
								}
							})
						})
					}
				} else {
					// Checkout existing local branch
					ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
						ui.Text("选择要检出的本地分支").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink))

						brSig := ui.NewSignal(wtBranch).OwnedWrite()
						brMounted := false
						ui.Watch(brSig.Get, func(next, _ string) {
							if !brMounted {
								brMounted = true
								return
							}
							if next != wtBranch {
								updateBranchProgrammatic(next, false)
							}
						})

						sel := ui.SelectBase(brSig)
						curLbl := wtBranch
						if curLbl == "" {
							curLbl = "选择未被占用的本地分支"
						}
						sel.Trigger.Key("wt-existing-br-sel").
							Style(
								style.Width(style.Fill),
								style.Height(30),
								style.Padding(0, 9),
								style.Radius(7),
								style.Background(p.CardBg),
								style.BorderWidth(1),
								style.BorderColor(p.Border),
								style.Align(style.Center),
								style.Justify(style.SpaceBetween),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
							).
							Label("选择本地分支").
							Children(func() {
								ui.Text(curLbl).Style(style.FontSize(12), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
								if ic := theme.Icon("chevron-down"); ic != nil {
									ui.Icon(ic).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.NoShrink(true))
								}
							})
						sel.Popup(func(pop ui.Element) {
							pop.Style(
								style.Margin(4, 0, 0, 0),
								style.MinWidth(240),
								style.Padding(4),
								style.Radius(9),
								style.Background(p.CardBg),
								style.BorderWidth(1),
								style.BorderColor(p.BorderStrong),
							)
							for _, br := range wtInfo.Branches {
								if br.OccupiedByPath != "" {
									continue
								}
								chosen := br.Name == wtBranch
								itemBg := style.Transparent
								if chosen {
									itemBg = p.SelectedBg
								}
								it := sel.Item(br.Name).Style(
									style.Padding(6, 9),
									style.Radius(6),
									style.Cursor(style.CursorPointer),
									style.Background(itemBg),
									style.Hover(style.Background(p.CardHover)),
									style.Focused(style.Background(p.CardHover)),
								)
								it.Children(func() {
									ui.Text(br.Name).Style(style.FontSize(12), style.TextColor(p.Ink), style.SingleLine(true))
								})
							}
						})
					})
				}

				// Directory layout strategy
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8)).Children(func() {
					ui.Text("目录策略").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink))
					ui.Row().Style(style.Padding(2), style.Gap(2), style.Radius(7), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						renderLay := func(lay, lbl string) {
							active := wtLayout == lay
							bAttrs := []style.Attr{
								style.Height(22),
								style.Padding(0, 8),
								style.Radius(5),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
							}
							if active {
								bAttrs = append(bAttrs, style.Background(p.SelectedBg), style.BorderWidth(1), style.BorderColor(p.Orange))
							} else {
								bAttrs = append(bAttrs, style.Hover(style.Background(p.CardHover)))
							}
							b := ui.ButtonBase().Key("wt-lay-" + lay).
								Style(bAttrs...).
								Label(lbl).
								Disabled(submitting)
							b.Children(func() {
								fg := p.Muted
								if active {
									fg = p.Orange
								}
								ui.Text(lbl).Style(style.FontSize(11), style.TextColor(fg))
							})
							b.OnClick(func() {
								if wtLayout != lay {
									updateLayout(lay)
								}
							})
						}
						renderLay("inside", "仓内 .worktrees/")
						renderLay("sibling", "同级 -worktrees/")
					})
				})

				// Worktree target path
				ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
					ui.Text("Worktree 目录").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink))
					desc := "将自动写入本地 .git/info/exclude，不会污染 git status"
					if wtLayout == "sibling" {
						desc = "独立存放在主仓库同级目录，与主工作区代码完全隔离"
					}
					ui.Text(desc).Style(style.FontSize(10.5), style.TextColor(p.Muted))
					ui.TextInput(wtPathSig).
						Placeholder("自动生成或手动指定路径").
						OnChange(func() {
							val := wtPathSig.Peek()
							s.newSess.mu.Lock()
							s.newSess.wtPath = val
							s.newSess.wtPathCustomized = true
							s.newSess.mu.Unlock()
						}).
						Key(fmt.Sprintf("wt-path-%d", epoch)).
						Style(style.Width(style.Fill)).
						Label("Worktree 目录")
				})

				// Copyable ignored files checkboxes
				if len(wtInfo.CopyableFiles) > 0 {
					selectedCount := 0
					for _, cf := range wtInfo.CopyableFiles {
						if wtCopySnap[cf.Path] {
							selectedCount++
						}
					}
					ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
							ui.Text("同步本地忽略配置").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink))
							ui.Textf("已选 %d/%d", selectedCount, len(wtInfo.CopyableFiles)).Style(style.FontSize(10.5), style.TextColor(p.Muted))
						})
						for _, cf := range wtInfo.CopyableFiles {
							filePath := cf.Path
							checked := wtCopySnap[filePath]
							lbl := fmt.Sprintf("%s (%s)", filePath, formatCopyFileSize(cf.Size))
							cbSig := ui.NewSignal(checked).OwnedWrite()
							ui.Checkbox(cbSig, lbl).
								Key("wt-copy-" + filePath).
								Disabled(submitting).
								OnChange(func() {
									next := cbSig.Peek()
									s.newSess.mu.Lock()
									if s.newSess.wtCopyFiles == nil {
										s.newSess.wtCopyFiles = make(map[string]bool)
									}
									s.newSess.wtCopyFiles[filePath] = next
									s.newSess.mu.Unlock()
									s.bumpModal()
								})
						}
					})
				}
			}

			if wtMode == "existing" {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					for _, wt := range linked {
						entry := wt
						selected := workspaceKeyExact(entry.Path) == workspaceKeyExact(wtExistingPath)
						cardAttrs := []style.Attr{
							style.Width(style.Fill),
							style.Padding(8, 10),
							style.Radius(8),
							style.Cursor(style.CursorPointer),
						}
						if selected {
							cardAttrs = append(cardAttrs,
								style.Background(p.SelectedBg),
								style.BorderWidth(1.5),
								style.BorderColor(p.Orange),
							)
						} else {
							cardAttrs = append(cardAttrs,
								style.Background(p.CardBg),
								style.BorderWidth(1),
								style.BorderColor(p.Border),
								style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
							)
						}
						card := ui.ButtonBase().Key("wt-exist-" + entry.Path).
							Style(cardAttrs...).
							Label("复用 Worktree " + entry.Branch).
							Disabled(submitting)
						card.Children(func() {
							ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
								ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(6)).Children(func() {
									ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
										if ic := theme.Icon("folder"); ic != nil {
											fg := p.Muted
											if selected {
												fg = p.Orange
											}
											ui.Icon(ic).Style(style.FontSize(13), style.TextColor(fg), style.NoShrink(true))
										}
										br := entry.Branch
										if br == "" {
											br = "(detached)"
										}
										ui.Text(br).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
									})
									ui.Row().Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
										if entry.StatusLoaded {
											stText := "干净"
											stColor := p.Muted
											if entry.Dirty {
												stText = fmt.Sprintf("%d 处修改", entry.ChangedFiles)
												stColor = p.Orange
											}
											ui.Text(stText).Style(style.FontSize(10.5), style.TextColor(stColor))
										}
										if selected {
											if ic := theme.Icon("check"); ic != nil {
												ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Orange))
											}
										}
									})
								})
								ui.Text(entry.Path).Style(style.FontSize(10.5), style.Font("monospace"), style.TextColor(p.Muted), style.SingleLine(true))
							})
						})
						card.OnClick(func() {
							s.newSess.mu.Lock()
							s.newSess.wtExistingPath = entry.Path
							s.newSess.mu.Unlock()
							s.bumpModal()
						})
					}
				})
			}
		})
}
