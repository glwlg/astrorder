package sidebar

import (
	"context"
	"fmt"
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

type serverOption struct {
	Value  string
	Label  string
	Detail string
}

type addProjectModalState struct {
	mu sync.Mutex

	open      bool
	epoch     int
	syncEpoch uint64

	spaceKind    string // "dev" | "office"
	connectionID string // "local" or remote connection_id

	servers        []serverOption
	loadingServers bool

	currentPath  string
	pathInput    string
	parentPath   string
	drives       []string
	dirItems     []api.FileTreeEntry
	selectedPath string
	loadingTree  bool
	treeError    string
	treeSeq      uint64

	creatingDir   bool
	newDirName    string
	submittingDir bool

	projectName           string
	projectNameCustomized bool

	selectedAgentID string
	submitting      bool
	submitError     string
}

// OpenAddProjectModal opens the native Braun AddProjectModal ("新增项目" / "新建办公空间"),
// matching frontend/src/components/AddProjectModal.tsx.
func (s *Sidebar) OpenAddProjectModal() {
	agents := make(map[string]api.Agent)
	enabledPlugins := make(map[string]bool)
	s.store.Read(func(st *state.State) {
		for k, v := range st.Agents {
			agents[k] = v
		}
		for k, v := range st.EnabledPlugins {
			enabledPlugins[k] = v
		}
	})

	initialSpace := "dev"
	if s.IsOfficeProfile() {
		initialSpace = "office"
	}
	baseServers := buildAddProjectServerOptions(nil, agents)
	initialAgents := readyAgentsForConnection(agents, enabledPlugins, "local")
	initialAgentID := ""
	if len(initialAgents) > 0 {
		initialAgentID = initialAgents[0].ID
	}

	s.addProj.mu.Lock()
	s.addProj.open = true
	s.addProj.epoch++
	s.addProj.syncEpoch++
	s.addProj.spaceKind = initialSpace
	s.addProj.connectionID = "local"
	s.addProj.servers = baseServers
	s.addProj.loadingServers = s.client != nil
	s.addProj.currentPath = ""
	s.addProj.pathInput = ""
	s.addProj.parentPath = ""
	s.addProj.drives = nil
	s.addProj.dirItems = nil
	s.addProj.selectedPath = ""
	s.addProj.loadingTree = false
	s.addProj.treeError = ""
	s.addProj.creatingDir = false
	s.addProj.newDirName = ""
	s.addProj.submittingDir = false
	s.addProj.projectName = ""
	s.addProj.projectNameCustomized = false
	s.addProj.selectedAgentID = initialAgentID
	s.addProj.submitting = false
	s.addProj.submitError = ""
	s.addProj.mu.Unlock()

	s.requestModalRepaint()

	if s.client != nil {
		s.fetchAddProjectServers(agents)
		s.loadAddProjectDirectory("local", "")
	}
}

// AddProjectModalOpen reports whether the AddProjectModal is currently open.
func (s *Sidebar) AddProjectModalOpen() bool {
	s.addProj.mu.Lock()
	defer s.addProj.mu.Unlock()
	return s.addProj.open
}

func buildAddProjectServerOptions(snap *api.ConnectionsSnapshot, agents map[string]api.Agent) []serverOption {
	opts := []serverOption{
		{Value: "local", Label: "本机 (Local)"},
	}
	seen := map[string]bool{"local": true, "": true}

	if snap != nil {
		for _, conn := range snap.SSH {
			id := strings.TrimSpace(conn.ID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			name := strings.TrimSpace(conn.DisplayName)
			if name == "" {
				name = strings.TrimSpace(conn.ProfileName)
			}
			if name == "" {
				name = id
			}
			host := strings.TrimSpace(conn.Host)
			lbl := name
			if host != "" && !strings.Contains(name, host) {
				lbl = fmt.Sprintf("%s (%s)", name, host)
			}
			opts = append(opts, serverOption{Value: id, Label: lbl, Detail: host})
		}
		for _, rawWSL := range snap.WSL {
			id, _ := rawWSL["id"].(string)
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			name, _ := rawWSL["display_name"].(string)
			if strings.TrimSpace(name) == "" {
				name, _ = rawWSL["name"].(string)
			}
			if strings.TrimSpace(name) == "" {
				name = id
			}
			opts = append(opts, serverOption{Value: id, Label: fmt.Sprintf("WSL · %s", strings.TrimSpace(name))})
		}
	}

	// Include any remote connection referenced by discovered agents (e.g. WSL / SSH).
	var extra []serverOption
	for _, ag := range agents {
		cid := strings.TrimSpace(ag.ConnectionID)
		if cid == "" || seen[cid] {
			continue
		}
		seen[cid] = true
		lbl := resolveConnectionLabel(cid, ag, agents)
		if lbl == "" || lbl == cid {
			lbl = fmt.Sprintf("远程 (%s)", cid)
		} else if !strings.Contains(lbl, cid) && strings.HasPrefix(strings.ToLower(cid), "ssh:") {
			lbl = fmt.Sprintf("%s (%s)", lbl, cid)
		}
		extra = append(extra, serverOption{Value: cid, Label: lbl})
	}
	sort.Slice(extra, func(i, j int) bool {
		return extra[i].Label < extra[j].Label
	})
	return append(opts, extra...)
}

func (s *Sidebar) fetchAddProjectServers(agents map[string]api.Agent) {
	if s.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conns, err := s.client.GetConnections(ctx)
		s.addProj.mu.Lock()
		s.addProj.loadingServers = false
		if err == nil {
			s.addProj.servers = buildAddProjectServerOptions(&conns, agents)
		}
		s.addProj.mu.Unlock()
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) loadAddProjectDirectory(connectionID, pathQuery string) {
	if s.client == nil {
		return
	}
	trimmed := strings.TrimSpace(pathQuery)
	s.addProj.mu.Lock()
	s.addProj.treeSeq++
	seq := s.addProj.treeSeq
	s.addProj.loadingTree = true
	s.addProj.treeError = ""
	s.addProj.mu.Unlock()
	s.requestModalRepaint()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		tree, err := s.client.BrowseDirectoryTree(ctx, api.BrowseFileTreeOptions{
			Path:         trimmed,
			ConnectionID: connectionID,
			Depth:        1,
			HideHidden:   true,
			DefaultHome:  trimmed == "",
		})

		s.addProj.mu.Lock()
		if seq != s.addProj.treeSeq {
			s.addProj.mu.Unlock()
			return
		}
		s.addProj.loadingTree = false
		if err != nil {
			s.addProj.treeError = "加载目录树失败：" + err.Error()
			s.addProj.mu.Unlock()
			s.requestModalRepaint()
			return
		}

		dirs := make([]api.FileTreeEntry, 0, len(tree.Items))
		for _, item := range tree.Items {
			if item.IsDir {
				dirs = append(dirs, item)
			}
		}
		sort.Slice(dirs, func(i, j int) bool {
			return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
		})
		s.addProj.dirItems = dirs
		s.addProj.currentPath = tree.Root
		s.addProj.pathInput = tree.Root
		if tree.Parent != nil {
			s.addProj.parentPath = *tree.Parent
		} else {
			s.addProj.parentPath = ""
		}
		s.addProj.drives = append([]string(nil), tree.Drives...)
		s.addProj.selectedPath = tree.Root
		if !s.addProj.projectNameCustomized {
			if base := folderBasename(tree.Root); base != "" {
				s.addProj.projectName = base
			}
		}
		s.addProj.syncEpoch++
		s.addProj.mu.Unlock()
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) createAddProjectSubdir() {
	if s.client == nil {
		return
	}
	s.addProj.mu.Lock()
	name := strings.TrimSpace(s.addProj.newDirName)
	parent := strings.TrimSpace(s.addProj.currentPath)
	connID := s.addProj.connectionID
	if name == "" || parent == "" || s.addProj.submittingDir {
		s.addProj.mu.Unlock()
		return
	}
	s.addProj.submittingDir = true
	s.addProj.mu.Unlock()
	s.requestModalRepaint()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := s.client.CreateDirectory(ctx, parent, name, connID)
		s.addProj.mu.Lock()
		s.addProj.submittingDir = false
		if err != nil {
			s.addProj.treeError = "创建文件夹失败：" + err.Error()
			s.addProj.mu.Unlock()
			s.store.PushToast("创建文件夹失败："+err.Error(), state.ToastError, 3200*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		s.addProj.newDirName = ""
		s.addProj.creatingDir = false
		s.addProj.syncEpoch++
		createdPath := strings.TrimSpace(res.Path)
		s.addProj.mu.Unlock()

		s.store.PushToast(fmt.Sprintf("文件夹「%s」创建成功", name), state.ToastSuccess, 2600*time.Millisecond)
		// Refresh current folder and auto-select the newly created folder
		s.loadAddProjectDirectoryAndSelect(connID, parent, createdPath)
	}()
}

func (s *Sidebar) loadAddProjectDirectoryAndSelect(connectionID, dirPath, selectPath string) {
	if s.client == nil {
		return
	}
	s.addProj.mu.Lock()
	s.addProj.treeSeq++
	seq := s.addProj.treeSeq
	s.addProj.loadingTree = true
	s.addProj.treeError = ""
	s.addProj.mu.Unlock()
	s.requestModalRepaint()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		tree, err := s.client.BrowseDirectoryTree(ctx, api.BrowseFileTreeOptions{
			Path:         strings.TrimSpace(dirPath),
			ConnectionID: connectionID,
			Depth:        1,
			HideHidden:   true,
		})
		s.addProj.mu.Lock()
		if seq != s.addProj.treeSeq {
			s.addProj.mu.Unlock()
			return
		}
		s.addProj.loadingTree = false
		if err != nil {
			s.addProj.treeError = "刷新目录失败：" + err.Error()
			s.addProj.mu.Unlock()
			s.requestModalRepaint()
			return
		}
		dirs := make([]api.FileTreeEntry, 0, len(tree.Items))
		for _, item := range tree.Items {
			if item.IsDir {
				dirs = append(dirs, item)
			}
		}
		sort.Slice(dirs, func(i, j int) bool {
			return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
		})
		s.addProj.dirItems = dirs
		s.addProj.currentPath = tree.Root
		if tree.Parent != nil {
			s.addProj.parentPath = *tree.Parent
		} else {
			s.addProj.parentPath = ""
		}
		s.addProj.drives = append([]string(nil), tree.Drives...)
		targetSel := selectPath
		if targetSel == "" {
			targetSel = tree.Root
		}
		s.addProj.selectedPath = targetSel
		s.addProj.pathInput = targetSel
		if !s.addProj.projectNameCustomized {
			if base := folderBasename(targetSel); base != "" {
				s.addProj.projectName = base
			}
		}
		s.addProj.syncEpoch++
		s.addProj.mu.Unlock()
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) submitAddProject(effectiveAgentID string) {
	if s.client == nil {
		s.store.PushToast("离线模式下无法新增项目", state.ToastWarning, 3*time.Second)
		return
	}

	s.addProj.mu.Lock()
	if s.addProj.submitting {
		s.addProj.mu.Unlock()
		return
	}
	selectedPath := strings.TrimSpace(s.addProj.selectedPath)
	if selectedPath == "" {
		selectedPath = strings.TrimSpace(s.addProj.pathInput)
	}
	isOffice := s.addProj.spaceKind == "office"
	connID := s.addProj.connectionID
	finalName := strings.TrimSpace(s.addProj.projectName)
	if finalName == "" {
		finalName = folderBasename(selectedPath)
	}
	if finalName == "" {
		if isOffice {
			finalName = "未命名空间"
		} else {
			finalName = "未命名项目"
		}
	}
	if selectedPath == "" || effectiveAgentID == "" {
		s.addProj.mu.Unlock()
		return
	}
	s.addProj.submitting = true
	s.addProj.submitError = ""
	s.addProj.mu.Unlock()
	s.requestModalRepaint()

	effectiveConn := ""
	if !isOffice && connID != "" && connID != "local" {
		effectiveConn = connID
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		proj, err := s.client.CreateProject(ctx, api.CreateProjectRequest{
			Workspace:    selectedPath,
			Name:         finalName,
			ConnectionID: effectiveConn,
			AgentID:      effectiveAgentID,
		})
		if err != nil {
			s.addProj.mu.Lock()
			s.addProj.submitting = false
			s.addProj.submitError = "创建项目失败：" + err.Error()
			s.addProj.mu.Unlock()
			s.store.PushToast("创建项目失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}

		if isOffice {
			projKey := ""
			if proj.ProjectID != "" {
				src := proj.SourceID
				if src == "" {
					src = "local"
				}
				projKey = "project:" + src + "\x00" + proj.ProjectID
			}
			keys, workspaces := s.store.SetProjectOfficeMode(projKey, selectedPath, true)
			if trimmedProjWS := strings.TrimSpace(proj.Workspace); trimmedProjWS != "" &&
				workspaceKeyExact(trimmedProjWS) != workspaceKeyExact(selectedPath) {
				keys, workspaces = s.store.SetProjectOfficeMode(projKey, trimmedProjWS, true)
			}
			if _, persistErr := s.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Configs: map[string]map[string]any{
					"office-workspace-mode": {
						"projects": map[string]any{
							"keys":       keys,
							"workspaces": workspaces,
						},
					},
				},
			}); persistErr != nil {
				s.store.PushToast(
					"办公空间已创建，但同步办公空间标记失败："+persistErr.Error()+"（请在右键菜单重试切换为办公模式）",
					state.ToastWarning,
					4500*time.Millisecond,
				)
			}
		}

		sessionTitle := "新会话"
		if isOffice {
			sessionTitle = "新对话"
		}
		sess, err := s.client.CreateSession(ctx, api.CreateSessionRequest{
			AgentID:     effectiveAgentID,
			Workspace:   selectedPath,
			Title:       sessionTitle,
			ProjectID:   proj.ProjectID,
			ProjectName: finalName,
		})
		if err != nil {
			// Project itself succeeded; add it to store, close modal so the user
			// isn't left looking at a stale "新增项目" dialog (or creating duplicates),
			// and report why initial session creation failed.
			s.store.Update(func(st *state.State) {
				upsertProjectInStore(st, proj)
			})
			s.addProj.mu.Lock()
			s.addProj.submitting = false
			s.addProj.open = false
			s.addProj.submitError = ""
			s.addProj.mu.Unlock()
			s.store.PushToast(fmt.Sprintf("项目「%s」已创建，但初始化会话失败：%s", finalName, err.Error()), state.ToastError, 5*time.Second)
			if s.cb.OnRefresh != nil {
				s.cb.OnRefresh()
			}
			s.requestModalRepaint()
			return
		}

		s.store.Update(func(st *state.State) {
			upsertProjectInStore(st, proj)
			if st.Sessions == nil {
				st.Sessions = make(map[string]api.Session)
			}
			st.Sessions[sess.Key()] = sess
		})

		s.addProj.mu.Lock()
		s.addProj.submitting = false
		s.addProj.open = false
		s.addProj.mu.Unlock()

		if isOffice {
			s.store.PushToast(fmt.Sprintf("办公空间「%s」已成功创建", finalName), state.ToastSuccess, 3*time.Second)
		} else {
			s.store.PushToast(fmt.Sprintf("项目「%s」已成功创建", finalName), state.ToastSuccess, 3*time.Second)
		}

		if s.cb.OnSelectSession != nil {
			s.cb.OnSelectSession(sess.AgentID, sess.ID)
		} else {
			s.store.SetActiveSession(sess.AgentID, sess.ID)
		}
		if s.cb.OnRefresh != nil {
			s.cb.OnRefresh()
		}
		s.requestModalRepaint()
	}()
}

func upsertProjectInStore(st *state.State, proj api.Project) {
	if st == nil || (proj.ID == "" && proj.ProjectID == "" && proj.Workspace == "") {
		return
	}
	for i := range st.Projects {
		if (proj.ID != "" && st.Projects[i].ID == proj.ID) ||
			(proj.ProjectID != "" && st.Projects[i].ProjectID == proj.ProjectID && st.Projects[i].ConnectionID == proj.ConnectionID) {
			st.Projects[i] = proj
			return
		}
	}
	st.Projects = append(st.Projects, proj)
}

func folderBasename(p string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	norm = strings.TrimRight(norm, "/")
	if norm == "" {
		return ""
	}
	if idx := strings.LastIndex(norm, "/"); idx >= 0 {
		return norm[idx+1:]
	}
	return norm
}

func isAgentReadyForModal(ag api.Agent) bool {
	st := strings.ToLower(strings.TrimSpace(ag.Status))
	return st == "" || st == "ready"
}

func isAgentKindEnabledForModal(enabledPlugins map[string]bool, kind string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" || len(enabledPlugins) == 0 {
		return true
	}
	if flag, ok := enabledPlugins["agent-"+k]; ok && !flag {
		return false
	}
	return true
}

func readyAgentsForConnection(agents map[string]api.Agent, enabledPlugins map[string]bool, connectionID string) []api.Agent {
	wantLocal := strings.TrimSpace(connectionID) == "" || strings.TrimSpace(connectionID) == "local"
	var out []api.Agent
	for _, ag := range agents {
		if !isAgentReadyForModal(ag) || !isAgentKindEnabledForModal(enabledPlugins, ag.Kind) {
			continue
		}
		cid := strings.TrimSpace(ag.ConnectionID)
		if wantLocal {
			if cid != "" && cid != "local" {
				continue
			}
		} else if cid != connectionID {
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

func (s *Sidebar) resolveAddProjectAgents(snap *sidebarSnapshot, spaceKind, connID, selectedAgentID string) ([]api.Agent, string) {
	effectiveConnForAgents := connID
	if spaceKind == "office" {
		effectiveConnForAgents = "local"
	}
	agentChoices := readyAgentsForConnection(snap.Agents, snap.EnabledPlugins, effectiveConnForAgents)
	effectiveAgentID := selectedAgentID
	agentFound := false
	for _, ag := range agentChoices {
		if ag.ID == effectiveAgentID {
			agentFound = true
			break
		}
	}
	if !agentFound {
		if len(agentChoices) > 0 {
			effectiveAgentID = agentChoices[0].ID
			s.addProj.mu.Lock()
			s.addProj.selectedAgentID = effectiveAgentID
			s.addProj.mu.Unlock()
		} else {
			effectiveAgentID = ""
		}
	}
	return agentChoices, effectiveAgentID
}

func (s *Sidebar) renderAddProjectModal() {
	isOpen := func() bool {
		return s.AddProjectModalOpen()
	}
	canDismiss := func() bool {
		s.addProj.mu.Lock()
		defer s.addProj.mu.Unlock()
		return !s.addProj.submitting
	}
	onDismiss := func() {
		s.addProj.mu.Lock()
		if !s.addProj.submitting {
			s.addProj.open = false
		}
		s.addProj.mu.Unlock()
	}

	renderBraunDialog(s.modalRev(), isOpen, canDismiss, onDismiss, func(backdrop, panel ui.Element) {
		c := ui.Current()

		newDirSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.addProj.mu.Lock()
			defer s.addProj.mu.Unlock()
			return s.addProj.newDirName, s.addProj.syncEpoch
		})
		pathSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.addProj.mu.Lock()
			defer s.addProj.mu.Unlock()
			return s.addProj.pathInput, s.addProj.syncEpoch
		})
		nameSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.addProj.mu.Lock()
			defer s.addProj.mu.Unlock()
			return s.addProj.projectName, s.addProj.syncEpoch
		})

		backdrop.Style(style.Background(func() style.Color {
			return s.modalPalette().OverlayBackdrop
		}))
		panel.Key("add-project-dialog").Style(
			style.Width(560),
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

			s.addProj.mu.Lock()
			spaceKind := s.addProj.spaceKind
			submitting := s.addProj.submitting
			s.addProj.mu.Unlock()

			isOffice := spaceKind == "office"
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					icName := "folder-open"
					title := "新增项目"
					if isOffice {
						icName = "briefcase"
						title = "新建办公空间"
					}
					if ic := theme.Icon(icName); ic != nil {
						ui.Icon(ic).Style(style.FontSize(17), style.TextColor(p.Orange))
					}
					ui.Text(title).Style(style.FontSize(15), style.FontWeight(680), style.TextColor(p.Ink))
				})
				closeBtn := ui.ButtonBase().Key("add-proj-close").
					Style(
						style.Width(26),
						style.Height(26),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover)),
					).
					Label("关闭新增项目弹窗").
					Disabled(submitting)
				closeBtn.Children(func() {
					if ic := theme.Icon("x"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Muted))
					}
				})
				closeBtn.OnClick(func() {
					s.addProj.mu.Lock()
					if !s.addProj.submitting {
						s.addProj.open = false
					}
					s.addProj.mu.Unlock()
					s.bumpModal()
				})
			})
		})

		// Scrollable form body (ScrollView kept stable outside ui.Dynamic)
		ui.ScrollView().Key("add-proj-scroll").
			Style(style.Width(style.Fill), style.MaxHeight(520)).
			Children(func() {
				ui.Dynamic(func() {
					s.modalRev().Track()
					p := s.modalPalette()
					snap := s.modalSnapshot(c)

					s.addProj.mu.Lock()
					epoch := s.addProj.epoch
					spaceKind := s.addProj.spaceKind
					connID := s.addProj.connectionID
					servers := append([]serverOption(nil), s.addProj.servers...)
					loadingServers := s.addProj.loadingServers
					currentPath := s.addProj.currentPath
					parentPath := s.addProj.parentPath
					drives := append([]string(nil), s.addProj.drives...)
					dirItems := append([]api.FileTreeEntry(nil), s.addProj.dirItems...)
					selectedPath := s.addProj.selectedPath
					loadingTree := s.addProj.loadingTree
					treeError := s.addProj.treeError
					creatingDir := s.addProj.creatingDir
					submittingDir := s.addProj.submittingDir
					selectedAgentID := s.addProj.selectedAgentID
					submitting := s.addProj.submitting
					s.addProj.mu.Unlock()

					isOffice := spaceKind == "office"
					agentChoices, effectiveAgentID := s.resolveAddProjectAgents(&snap, spaceKind, connID, selectedAgentID)

					ui.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(0, 2, 2, 0)).Children(func() {
						// 0. Space kind toggle cards (办公空间 vs 开发项目)
						ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
							renderSpaceKindCard := func(kind, iconName, heading, desc string) {
								active := spaceKind == kind
								cardAttrs := []style.Attr{
									style.Grow(1),
									style.MinWidth(0),
									style.Padding(10, 12),
									style.Gap(8),
									style.Radius(10),
									style.Align(style.Start),
									style.Cursor(style.CursorPointer),
								}
								if active {
									cardAttrs = append(cardAttrs,
										style.Background(p.SelectedBg),
										style.BorderWidth(1.5),
										style.BorderColor(p.Orange),
									)
								} else {
									cardAttrs = append(cardAttrs,
										style.Background(p.WellBg),
										style.BorderWidth(1),
										style.BorderColor(p.Border),
										style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
									)
								}
								card := ui.ButtonBase().Key("add-proj-kind-" + kind).
									Style(cardAttrs...).
									Label(heading).
									Checked(active)
								card.Children(func() {
									if ic := theme.Icon(iconName); ic != nil {
										fg := p.Muted
										if active {
											fg = p.Orange
										}
										ui.Icon(ic).Style(style.FontSize(16), style.TextColor(fg), style.Margin(1, 0, 0, 0), style.NoShrink(true))
									}
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
										ui.Text(heading).Style(style.FontSize(12.5), style.FontWeight(640), style.TextColor(p.Ink), style.SingleLine(true))
										ui.Text(desc).Style(style.FontSize(11), style.TextColor(p.Muted), style.LineHeight(1.35))
									})
								})
								card.OnClick(func() {
									if submitting || spaceKind == kind {
										return
									}
									prevConn := connID
									nextConn := connID
									if kind == "office" {
										nextConn = "local"
									}
									s.addProj.mu.Lock()
									s.addProj.spaceKind = kind
									s.addProj.connectionID = nextConn
									s.addProj.mu.Unlock()
									if nextConn != prevConn {
										s.resetAndReloadAddProjectConn(nextConn)
									}
									s.bumpModal()
								})
							}
							renderSpaceKindCard("office", "briefcase", "办公空间", "聚焦文档、资料与日程整理，自动隐藏研发工具")
							renderSpaceKindCard("dev", "code", "开发项目", "完整研发工作台：文件树、Git、终端与远端服务器")
						})

						// 1. Server selector (developer mode only)
						if !isOffice {
							ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
								lblRow := "1. 选择运行服务器"
								if loadingServers {
									lblRow = "1. 选择运行服务器（加载中…）"
								}
								ui.Text(lblRow).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Ink))

								selSig := ui.NewSignal(connID).OwnedWrite()
								selMounted := false
								ui.Watch(selSig.Get, func(next, _ string) {
									if !selMounted {
										selMounted = true
										return
									}
									if next != connID {
										s.resetAndReloadAddProjectConn(next)
										s.bumpModal()
									}
								})

								sel := ui.SelectBase(selSig)
								curLbl := "本机 (Local)"
								for _, opt := range servers {
									if opt.Value == connID {
										curLbl = opt.Label
										break
									}
								}
								sel.Trigger.Key("add-proj-server-sel").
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
									Label("选择运行服务器").
									Children(func() {
										ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
											if ic := theme.Icon("server"); ic != nil {
												ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted), style.NoShrink(true))
											}
											ui.Text(curLbl).Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
										})
										if ic := theme.Icon("chevron-down"); ic != nil {
											ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Muted), style.NoShrink(true))
										}
									})
								sel.Popup(func(pop ui.Element) {
									pop.Style(
										style.Margin(4, 0, 0, 0),
										style.MinWidth(260),
										style.Padding(4),
										style.Radius(10),
										style.Background(p.CardBg),
										style.BorderWidth(1),
										style.BorderColor(p.BorderStrong),
									)
									for _, opt := range servers {
										chosen := opt.Value == connID
										itemBg := style.Transparent
										if chosen {
											itemBg = p.SelectedBg
										}
										it := sel.Item(opt.Value).Style(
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
											txtColor := p.Ink
											txtWeight := style.Weight(400)
											if chosen {
												txtColor = p.Orange
												txtWeight = 600
											}
											ui.Text(opt.Label).Style(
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
							})
						}

						// 2. Folder browser
						ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
							stepTitle := "2. 选择项目文件夹"
							if isOffice {
								stepTitle = "1. 选择工作文件夹"
							}
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
								ui.Text(stepTitle).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Ink))

								mkdirToggle := ui.ButtonBase().Key("add-proj-mkdir-toggle").
									Style(
										style.Height(24),
										style.Padding(0, 8),
										style.Gap(4),
										style.Radius(6),
										style.Background(p.WellBg),
										style.BorderWidth(1),
										style.BorderColor(p.Border),
										style.Align(style.Center),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
									).
									Label("新建文件夹").
									Disabled(currentPath == "" || loadingTree || submitting)
								mkdirToggle.Children(func() {
									if ic := theme.Icon("plus"); ic != nil {
										ui.Icon(ic).Style(style.FontSize(11.5), style.TextColor(p.Orange))
									}
									ui.Text("新建文件夹").Style(style.FontSize(11), style.FontWeight(560), style.TextColor(p.Ink))
								})
								mkdirToggle.OnClick(func() {
									s.addProj.mu.Lock()
									s.addProj.creatingDir = !s.addProj.creatingDir
									s.addProj.newDirName = ""
									s.addProj.syncEpoch++
									s.addProj.mu.Unlock()
									s.bumpModal()
								})
							})

							// Inline mkdir row
							if creatingDir {
								ui.Row().Style(
									style.Width(style.Fill),
									style.Gap(6),
									style.Align(style.Center),
									style.Padding(6, 8),
									style.Radius(8),
									style.Background(p.WellBg),
									style.BorderWidth(1),
									style.BorderColor(p.Border),
								).Children(func() {
									ui.TextInput(newDirSig).
										Placeholder("输入新文件夹名称…").
										OnChange(func() {
											val := newDirSig.Peek()
											s.addProj.mu.Lock()
											s.addProj.newDirName = val
											s.addProj.mu.Unlock()
										}).
										OnSubmit(func() {
											s.createAddProjectSubdir()
										}).
										Key(fmt.Sprintf("add-proj-mkdir-in-%d", epoch)).
										Style(style.Grow(1), style.MinWidth(0)).
										Label("新文件夹名称")

									okDir := ui.ButtonBase().Key("add-proj-mkdir-ok").
										Style(
											style.Height(28),
											style.Padding(0, 10),
											style.Radius(6),
											style.Background(p.Orange),
											style.Align(style.Center),
											style.Cursor(style.CursorPointer),
											style.Disabled(style.Opacity(0.5)),
										).
										Label("确认新建文件夹").
										Disabled(func() bool {
											return submittingDir || strings.TrimSpace(newDirSig.Get()) == ""
										})
									okDir.Children(func() {
										lbl := "创建"
										if submittingDir {
											lbl = "创建中…"
										}
										ui.Text(lbl).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.SubmitInk))
									})
									okDir.OnClick(func() {
										s.createAddProjectSubdir()
									})

									cancelDir := ui.ButtonBase().Key("add-proj-mkdir-cancel").
										Style(
											style.Height(28),
											style.Padding(0, 8),
											style.Radius(6),
											style.Background(p.CardBg),
											style.BorderWidth(1),
											style.BorderColor(p.Border),
											style.Align(style.Center),
											style.Cursor(style.CursorPointer),
											style.Hover(style.Background(p.CardHover)),
										).
										Label("取消新建文件夹")
									cancelDir.Children(func() {
										ui.Text("取消").Style(style.FontSize(11.5), style.TextColor(p.Muted))
									})
									cancelDir.OnClick(func() {
										s.addProj.mu.Lock()
										s.addProj.creatingDir = false
										s.addProj.newDirName = ""
										s.addProj.syncEpoch++
										s.addProj.mu.Unlock()
										s.bumpModal()
									})
								})
							}

							// Path navigation bar
							ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Align(style.Center)).Children(func() {
								upAttrs := []style.Attr{
									style.Height(32),
									style.Padding(0, 8),
									style.Radius(7),
									style.Background(p.WellBg),
									style.BorderWidth(1),
									style.BorderColor(p.Border),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
								}
								if parentPath != "" {
									upAttrs = append(upAttrs, style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)))
								}
								upBtn := ui.ButtonBase().Key("add-proj-up").
									Style(upAttrs...).
									Label("返回上一级").
									Tooltip("返回上一级目录").
									Disabled(parentPath == "" || loadingTree)
								upBtn.Children(func() {
									ui.Text("↑ 上级").Style(style.FontSize(11.5), style.TextColor(p.Ink), style.SingleLine(true))
								})
								upBtn.OnClick(func() {
									if parentPath != "" {
										s.selectAddProjectFolder(parentPath)
										s.loadAddProjectDirectory(connID, parentPath)
									}
								})

								ui.TextInput(pathSig).
									Placeholder("输入或浏览服务器绝对路径…").
									OnChange(func() {
										val := pathSig.Peek()
										var autoName string
										s.addProj.mu.Lock()
										s.addProj.pathInput = val
										s.addProj.selectedPath = strings.TrimSpace(val)
										if !s.addProj.projectNameCustomized {
											if base := folderBasename(val); base != "" {
												s.addProj.projectName = base
												autoName = base
											}
										}
										s.addProj.mu.Unlock()
										if autoName != "" && nameSig.Peek() != autoName {
											nameSig.Set(autoName)
										}
									}).
									OnSubmit(func() {
										s.loadAddProjectDirectory(connID, pathSig.Peek())
									}).
									Key(fmt.Sprintf("add-proj-path-%d", epoch)).
									Style(style.Grow(1), style.MinWidth(0)).
									Label("项目路径")

								goBtn := ui.ButtonBase().Key("add-proj-go").
									Style(
										style.Height(32),
										style.Padding(0, 10),
										style.Radius(7),
										style.Background(p.WellBg),
										style.BorderWidth(1),
										style.BorderColor(p.Border),
										style.Align(style.Center),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
									).
									Label("前往目录").
									Disabled(loadingTree)
								goBtn.Children(func() {
									ui.Text("前往").Style(style.FontSize(11.5), style.FontWeight(560), style.TextColor(p.Ink))
								})
								goBtn.OnClick(func() {
									s.loadAddProjectDirectory(connID, pathSig.Peek())
								})

								refBtn := ui.ButtonBase().Key("add-proj-refresh").
									Style(
										style.Width(32),
										style.Height(32),
										style.Radius(7),
										style.Background(p.WellBg),
										style.BorderWidth(1),
										style.BorderColor(p.Border),
										style.Align(style.Center),
										style.Justify(style.Center),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
									).
									Label("刷新目录").
									Tooltip("刷新当前目录").
									Disabled(loadingTree)
								refBtn.Children(func() {
									if ic := theme.Icon("refresh"); ic != nil {
										ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted))
									}
								})
								refBtn.OnClick(func() {
									s.loadAddProjectDirectory(connID, currentPath)
								})
							})

							// Windows drive chips
							if len(drives) > 0 {
								ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true), style.Align(style.Center)).Children(func() {
									ui.Text("磁盘:").Style(style.FontSize(11), style.TextColor(p.Muted))
									for _, drv := range drives {
										d := drv
										activeDrv := strings.HasPrefix(strings.ToLower(currentPath), strings.ToLower(strings.TrimRight(d, `\/`)))
										chipAttrs := []style.Attr{
											style.Height(22),
											style.Padding(0, 7),
											style.Radius(5),
											style.Align(style.Center),
											style.Cursor(style.CursorPointer),
											style.BorderWidth(1),
										}
										if activeDrv {
											chipAttrs = append(chipAttrs, style.Background(p.SelectedBg), style.BorderColor(p.Orange))
										} else {
											chipAttrs = append(chipAttrs, style.Background(p.WellBg), style.BorderColor(p.Border), style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)))
										}
										chip := ui.ButtonBase().Key("add-proj-drv-" + d).
											Style(chipAttrs...).
											Label("磁盘 " + d)
										chip.Children(func() {
											fg := p.Ink
											if activeDrv {
												fg = p.Orange
											}
											ui.Text(d).Style(style.FontSize(11), style.Font("monospace"), style.TextColor(fg))
										})
										chip.OnClick(func() {
											s.loadAddProjectDirectory(connID, d)
										})
									}
								})
							}

							// Directory list container
							ui.Box().
								Style(style.Width(style.Fill), style.Height(168), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Padding(4)).
								Children(func() {
									if loadingTree {
										ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
											ui.Text("正在加载目录列表…").Style(style.FontSize(12), style.TextColor(p.Muted))
										})
									} else if treeError != "" {
										ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(10), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
											ui.Text(treeError).Style(style.FontSize(11.5), style.TextColor(p.Red))
										})
									} else if len(dirItems) == 0 {
										ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(10), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
											msg := "当前目录下没有子文件夹，可直接使用当前目录"
											if currentPath == "" {
												msg = "输入路径并点击「前往」浏览目录"
											}
											ui.Text(msg).Style(style.FontSize(11.5), style.TextColor(p.Muted))
										})
									} else {
										ui.ScrollView().Key("add-proj-dir-scroll").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
											ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
												for _, item := range dirItems {
													it := item
													isSel := workspaceKeyExact(selectedPath) == workspaceKeyExact(it.Path)
													rowAttrs := []style.Attr{
														style.Width(style.Fill),
														style.Height(30),
														style.Padding(0, 6),
														style.Gap(6),
														style.Radius(6),
														style.Align(style.Center),
													}
													if isSel {
														rowAttrs = append(rowAttrs,
															style.Background(p.SelectedBg),
															style.BorderWidth(1),
															style.BorderColor(p.Orange),
														)
													} else {
														rowAttrs = append(rowAttrs, style.Hover(style.Background(p.CardHover)))
													}
													row := ui.Row().Key("add-proj-dir-" + it.Path).Style(rowAttrs...)
													row.Children(func() {
														pickBtn := ui.ButtonBase().Key("add-proj-pick-"+it.Path).
															Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer)).
															Label("选择目录 " + it.Name)
														pickBtn.Children(func() {
															if ic := theme.Icon("folder"); ic != nil {
																fg := p.Muted
																if isSel {
																	fg = p.Orange
																}
																ui.Icon(ic).Style(style.FontSize(13.5), style.TextColor(fg), style.NoShrink(true))
															}
															txtWeight := style.Weight(400)
															if isSel {
																txtWeight = 620
															}
															ui.Text(it.Name).Style(style.FontSize(12.5), style.FontWeight(txtWeight), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
														})
														pickBtn.OnClick(func() {
															s.selectAddProjectFolder(it.Path)
														})

														enterBtn := ui.ButtonBase().Key("add-proj-enter-"+it.Path).
															Style(
																style.Height(22),
																style.Padding(0, 7),
																style.Radius(5),
																style.Background(p.CardBg),
																style.BorderWidth(1),
																style.BorderColor(p.Border),
																style.Align(style.Center),
																style.Cursor(style.CursorPointer),
																style.NoShrink(true),
																style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
															).
															Label("进入 " + it.Name)
														enterBtn.Children(func() {
															ui.Text("进入").Style(style.FontSize(11), style.TextColor(p.Muted))
														})
														enterBtn.OnClick(func() {
															s.selectAddProjectFolder(it.Path)
															s.loadAddProjectDirectory(connID, it.Path)
														})
													})
												}
											})
										})
									}
								})

							// Selected path confirmation strip
							selectedDisplay := func() string {
								if v := strings.TrimSpace(pathSig.Get()); v != "" {
									return v
								}
								return strings.TrimSpace(selectedPath)
							}
							ui.Show(func() bool { return selectedDisplay() != "" }, func() {
								ui.Row().Style(
									style.Width(style.Fill),
									style.Padding(6, 9),
									style.Gap(6),
									style.Radius(7),
									style.Background(p.WellBg),
									style.BorderWidth(1),
									style.BorderColor(p.Border),
									style.Align(style.Center),
								).Children(func() {
									ui.Text("已选目录:").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Muted), style.NoShrink(true))
									ui.Text(selectedDisplay).Style(style.FontSize(11.5), style.Font("monospace"), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
								})
							})
						})

						// 3. Project display name
						ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
							stepLabel := "3. 项目展示名称"
							placeholder := "例如：astrorder"
							if isOffice {
								stepLabel = "2. 工作空间名称"
								placeholder = "例如：我的工作文档"
							}
							ui.Text(stepLabel).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Ink))
							ui.TextInput(nameSig).
								Placeholder(placeholder).
								OnChange(func() {
									val := nameSig.Peek()
									s.addProj.mu.Lock()
									s.addProj.projectName = val
									s.addProj.projectNameCustomized = strings.TrimSpace(val) != ""
									s.addProj.mu.Unlock()
								}).
								Key(fmt.Sprintf("add-proj-name-%d", epoch)).
								Style(style.Width(style.Fill)).
								Label(stepLabel)
						})

						// 4. Initial Agent selector
						ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
							stepLabel := "4. 初始智能体"
							if isOffice {
								stepLabel = "3. 默认 AI 助手"
							}
							ui.Text(stepLabel).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Ink))

							if len(agentChoices) == 0 {
								ui.Row().Style(style.Width(style.Fill), style.Padding(9, 10), style.Gap(8), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Red), style.Align(style.Center)).Children(func() {
									if ic := theme.Icon("alert-triangle"); ic != nil {
										ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Red), style.NoShrink(true))
									}
									ui.Text("当前环境下暂无就绪的可用智能体，请先在设置中启用或连接智能体。").Style(style.FontSize(11.5), style.TextColor(p.Red))
								})
							} else {
								agSig := ui.NewSignal(effectiveAgentID).OwnedWrite()
								agMounted := false
								ui.Watch(agSig.Get, func(next, _ string) {
									if !agMounted {
										agMounted = true
										return
									}
									if next != effectiveAgentID {
										s.addProj.mu.Lock()
										s.addProj.selectedAgentID = next
										s.addProj.mu.Unlock()
										s.bumpModal()
									}
								})

								sel := ui.SelectBase(agSig)
								curAg := agentChoices[0]
								for _, ag := range agentChoices {
									if ag.ID == effectiveAgentID {
										curAg = ag
										break
									}
								}
								sel.Trigger.Key("add-proj-agent-sel").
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
									Label(stepLabel).
									Children(func() {
										ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
											if bmp := theme.AgentBrandBitmap(curAg.Kind, p.Dark); bmp != nil {
												ui.Image(bmp).Fit(ui.Contain).Style(style.Width(15), style.Height(15), style.NoShrink(true))
											}
											ui.Text(formatAddProjectAgentLabel(curAg)).Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
										})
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
									for _, ag := range agentChoices {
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
												ui.Image(bmp).Fit(ui.Contain).Style(style.Width(15), style.Height(15), style.NoShrink(true))
											}
											txtColor := p.Ink
											txtWeight := style.Weight(400)
											if chosen {
												txtColor = p.Orange
												txtWeight = 600
											}
											ui.Text(formatAddProjectAgentLabel(ag)).Style(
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
					})
				})
			})

		// Submit error + Footer actions
		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()
			snap := s.modalSnapshot(c)

			s.addProj.mu.Lock()
			spaceKind := s.addProj.spaceKind
			connID := s.addProj.connectionID
			selectedPath := s.addProj.selectedPath
			selectedAgentID := s.addProj.selectedAgentID
			submitting := s.addProj.submitting
			submitError := s.addProj.submitError
			s.addProj.mu.Unlock()

			isOffice := spaceKind == "office"
			_, effectiveAgentID := s.resolveAddProjectAgents(&snap, spaceKind, connID, selectedAgentID)

			if submitError != "" {
				ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(6), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Red), style.Align(style.Center)).Children(func() {
					ui.Text(submitError).Style(style.FontSize(11.5), style.TextColor(p.Red))
				})
			}

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Margin(2, 0, 0, 0)).Children(func() {
				cancelBtn := ui.ButtonBase().Key("add-proj-cancel").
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
					Label("取消新增项目").
					Disabled(submitting)
				cancelBtn.Children(func() {
					ui.Text("取消").Style(style.FontSize(12.5), style.TextColor(p.Ink))
				})
				cancelBtn.OnClick(func() {
					s.addProj.mu.Lock()
					if !s.addProj.submitting {
						s.addProj.open = false
					}
					s.addProj.mu.Unlock()
					s.bumpModal()
				})

				canSubmitTrack := func() bool {
					if submitting || effectiveAgentID == "" {
						return false
					}
					return strings.TrimSpace(pathSig.Get()) != "" || strings.TrimSpace(selectedPath) != ""
				}
				canSubmitPeek := func() bool {
					if submitting || effectiveAgentID == "" {
						return false
					}
					return strings.TrimSpace(pathSig.Peek()) != "" || strings.TrimSpace(selectedPath) != ""
				}
				submitLabel := "确定创建项目"
				if isOffice {
					submitLabel = "创建办公空间"
				}
				if submitting {
					submitLabel = "创建中…"
				}
				okBtn := ui.ButtonBase().Key("add-proj-submit").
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
						s.submitAddProject(effectiveAgentID)
					}
				})
			})
		})
	})
}

func (s *Sidebar) resetAndReloadAddProjectConn(nextConn string) {
	s.addProj.mu.Lock()
	s.addProj.connectionID = nextConn
	s.addProj.currentPath = ""
	s.addProj.pathInput = ""
	s.addProj.parentPath = ""
	s.addProj.drives = nil
	s.addProj.dirItems = nil
	s.addProj.selectedPath = ""
	s.addProj.projectName = ""
	s.addProj.projectNameCustomized = false
	s.addProj.creatingDir = false
	s.addProj.newDirName = ""
	s.addProj.treeError = ""
	s.addProj.selectedAgentID = ""
	s.addProj.syncEpoch++
	s.addProj.mu.Unlock()
	s.requestModalRepaint()
	s.loadAddProjectDirectory(nextConn, "")
}

func (s *Sidebar) selectAddProjectFolder(folderPath string) {
	s.addProj.mu.Lock()
	s.addProj.selectedPath = folderPath
	s.addProj.pathInput = folderPath
	if !s.addProj.projectNameCustomized {
		if base := folderBasename(folderPath); base != "" {
			s.addProj.projectName = base
		}
	}
	s.addProj.syncEpoch++
	s.addProj.mu.Unlock()
	s.bumpModal()
}

func formatAddProjectAgentLabel(ag api.Agent) string {
	name := strings.TrimSpace(ag.Name)
	if name == "" {
		name = ag.ID
	}
	kind := agentKindDisplayName(ag.Kind)
	if strings.Contains(strings.ToLower(name), strings.ToLower(kind)) {
		return name
	}
	return fmt.Sprintf("%s (%s)", name, kind)
}
