package sidebar

import (
	"context"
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

type serverOption struct {
	Value  string
	Label  string
	Detail string
}

type addProjectModalState struct {
	mu sync.Mutex

	open  bool
	epoch int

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
	if s.officeMode {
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
			s.store.Update(func(st *state.State) {
				if st.OfficeProjectKeys == nil {
					st.OfficeProjectKeys = make(map[string]bool)
				}
				if st.OfficeProjectWorkspaces == nil {
					st.OfficeProjectWorkspaces = make(map[string]bool)
				}
				if proj.ProjectID != "" {
					src := proj.SourceID
					if src == "" {
						src = "local"
					}
					st.OfficeProjectKeys["project:"+src+"\x00"+proj.ProjectID] = true
				}
				if wsKey := workspaceKeyExact(selectedPath); wsKey != "" {
					st.OfficeProjectWorkspaces[wsKey] = true
				}
			})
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

func (s *Sidebar) renderAddProjectModal(c *ui.Context, p theme.Palette, snap *sidebarSnapshot) {
	s.addProj.mu.Lock()
	if !s.addProj.open {
		s.addProj.mu.Unlock()
		return
	}
	open := s.addProj.open
	epoch := s.addProj.epoch
	spaceKind := s.addProj.spaceKind
	connID := s.addProj.connectionID
	servers := append([]serverOption(nil), s.addProj.servers...)
	loadingServers := s.addProj.loadingServers
	currentPath := s.addProj.currentPath
	pathInput := s.addProj.pathInput
	parentPath := s.addProj.parentPath
	drives := append([]string(nil), s.addProj.drives...)
	dirItems := append([]api.FileTreeEntry(nil), s.addProj.dirItems...)
	selectedPath := s.addProj.selectedPath
	loadingTree := s.addProj.loadingTree
	treeError := s.addProj.treeError
	creatingDir := s.addProj.creatingDir
	newDirName := s.addProj.newDirName
	submittingDir := s.addProj.submittingDir
	projectName := s.addProj.projectName
	selectedAgentID := s.addProj.selectedAgentID
	submitting := s.addProj.submitting
	submitError := s.addProj.submitError
	s.addProj.mu.Unlock()

	isOffice := spaceKind == "office"
	effectiveConnForAgents := connID
	if isOffice {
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

	ui.DialogBase(c.Key("add-project-dialog"), &open, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		shadow := ui.RGBA(18, 19, 24, 0.24)
		if p.Dark {
			shadow = ui.RGBA(0, 0, 0, 0.62)
		}
		panel.Width(560).
			MaxHeight(680).
			Padding(18).
			Gap(12).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 18, 42, -8, shadow)

		// Header
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				icName := "folder-open"
				title := "新增项目"
				if isOffice {
					icName = "briefcase"
					title = "新建办公空间"
				}
				if ic := theme.Icon(icName); ic != nil {
					ui.Icon(c, ic).FontSize(17).TextColor(p.Orange)
				}
				ui.Text(c, title).FontSize(15).FontWeight(680).TextColor(p.Ink)
			})
			closeBtn := ui.ButtonBase(c.Key("add-proj-close")).
				Size(26, 26).
				Radius(6).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("关闭新增项目弹窗")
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

		// Scrollable form body
		ui.Scroll(c.Key("add-proj-scroll")).
			FillWidth().
			MaxHeight(520).
			Children(func() {
				ui.Column(c).FillWidth().Gap(12).Padding(0, 2, 2, 0).Children(func() {
					// 0. Space kind toggle cards (办公空间 vs 开发项目)
					ui.Row(c).FillWidth().Gap(10).Children(func() {
						renderSpaceKindCard := func(kind, iconName, heading, desc string) {
							active := spaceKind == kind
							card := ui.ButtonBase(c.Key("add-proj-kind-"+kind)).
								Grow(1).
								MinWidth(0).
								Padding(10, 12).
								Gap(8).
								Radius(10).
								AlignItems(ui.Start).
								Cursor(ui.CursorPointer).
								Label(heading).
								Checked(active)
							if active {
								card.Background(p.SelectedBg).Border(1.5, p.Orange)
							} else if card.Hovered() {
								card.Background(p.CardHover).Border(1, p.BorderStrong)
							} else {
								card.Background(p.WellBg).Border(1, p.Border)
							}
							card.Children(func() {
								if ic := theme.Icon(iconName); ic != nil {
									fg := p.Muted
									if active {
										fg = p.Orange
									}
									ui.Icon(c, ic).FontSize(16).TextColor(fg).MarginTop(1).Shrink(0)
								}
								ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, heading).FontSize(12.5).FontWeight(640).TextColor(p.Ink).SingleLine()
									ui.Text(c, desc).FontSize(11).TextColor(p.Muted).LineHeight(1.35)
								})
							})
							if card.Clicked() && !submitting && spaceKind != kind {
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
							}
						}
						renderSpaceKindCard("office", "briefcase", "办公空间", "聚焦文档、资料与日程整理，自动隐藏研发工具")
						renderSpaceKindCard("dev", "code", "开发项目", "完整研发工作台：文件树、Git、终端与远端服务器")
					})

					// 1. Server selector (developer mode only)
					if !isOffice {
						ui.Column(c).FillWidth().Gap(5).Children(func() {
							lblRow := "1. 选择运行服务器"
							if loadingServers {
								lblRow = "1. 选择运行服务器（加载中…）"
							}
							ui.Text(c, lblRow).FontSize(12).FontWeight(620).TextColor(p.Ink)

							selVal := connID
							sel := ui.SelectBase(c.Key("add-proj-server-sel"), &selVal)
							curLbl := "本机 (Local)"
							for _, opt := range servers {
								if opt.Value == selVal {
									curLbl = opt.Label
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
								Label("选择运行服务器").
								Children(func() {
									ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
										if ic := theme.Icon("server"); ic != nil {
											ui.Icon(c, ic).FontSize(13).TextColor(p.Muted).Shrink(0)
										}
										ui.Text(c, curLbl).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
									})
									if ic := theme.Icon("chevron-down"); ic != nil {
										ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
									}
								})
							if sel.Trigger.Hovered() {
								sel.Trigger.Background(p.CardHover).Border(1, p.BorderStrong)
							}
							sel.Popup(func(pop ui.Element) {
								pop.MarginTop(4).MinWidth(260).Padding(4).Radius(10).Background(p.CardBg).Border(1, p.BorderStrong)
								for _, opt := range servers {
									chosen := opt.Value == selVal
									it := sel.Item(opt.Value).Padding(7, 10).Radius(6).Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
									if it.Highlighted() {
										it.Background(p.CardHover)
									} else if chosen {
										it.Background(p.SelectedBg)
									}
									it.Children(func() {
										txt := ui.Text(c, opt.Label).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1)
										if chosen {
											txt.FontWeight(600).TextColor(p.Orange)
											if ic := theme.Icon("check"); ic != nil {
												ui.Icon(c, ic).FontSize(12).TextColor(p.Orange).Shrink(0)
											}
										}
									})
								}
							})
							if sel.Trigger.Changed() && selVal != connID {
								s.resetAndReloadAddProjectConn(selVal)
							}
						})
					}

					// 2. Folder browser
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						stepTitle := "2. 选择项目文件夹"
						if isOffice {
							stepTitle = "1. 选择工作文件夹"
						}
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Text(c, stepTitle).FontSize(12).FontWeight(620).TextColor(p.Ink)

							mkdirToggle := ui.ButtonBase(c.Key("add-proj-mkdir-toggle")).
								Height(24).
								Padding(0, 8).
								Gap(4).
								Radius(6).
								Background(p.WellBg).
								Border(1, p.Border).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("新建文件夹").
								Disabled(currentPath == "" || loadingTree || submitting)
							if mkdirToggle.Hovered() {
								mkdirToggle.Background(p.CardHover).Border(1, p.BorderStrong)
							}
							mkdirToggle.Children(func() {
								if ic := theme.Icon("plus"); ic != nil {
									ui.Icon(c, ic).FontSize(11.5).TextColor(p.Orange)
								}
								ui.Text(c, "新建文件夹").FontSize(11).FontWeight(560).TextColor(p.Ink)
							})
							if mkdirToggle.Clicked() {
								s.addProj.mu.Lock()
								s.addProj.creatingDir = !s.addProj.creatingDir
								s.addProj.newDirName = ""
								s.addProj.mu.Unlock()
							}
						})

						// Inline mkdir row
						if creatingDir {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Padding(6, 8).Radius(8).Background(p.WellBg).Border(1, p.Border).Children(func() {
								dirDraft := newDirName
								in := ui.TextInput(c.Key(fmt.Sprintf("add-proj-mkdir-in-%d", epoch)), &dirDraft).
									Grow(1).
									MinWidth(0).
									Placeholder("输入新文件夹名称…").
									Label("新文件夹名称")
								if in.Changed() {
									s.addProj.mu.Lock()
									s.addProj.newDirName = dirDraft
									s.addProj.mu.Unlock()
								}
								if in.Submitted() {
									s.createAddProjectSubdir()
								}

								okDir := ui.ButtonBase(c.Key("add-proj-mkdir-ok")).
									Height(28).
									Padding(0, 10).
									Radius(6).
									Background(p.Orange).
									AlignItems(ui.Center).
									Cursor(ui.CursorPointer).
									Label("确认新建文件夹").
									Disabled(strings.TrimSpace(dirDraft) == "" || submittingDir)
								okDir.Children(func() {
									lbl := "创建"
									if submittingDir {
										lbl = "创建中…"
									}
									ui.Text(c, lbl).FontSize(11.5).FontWeight(600).TextColor(p.SubmitInk)
								})
								if okDir.Clicked() {
									s.createAddProjectSubdir()
								}

								cancelDir := ui.ButtonBase(c.Key("add-proj-mkdir-cancel")).
									Height(28).
									Padding(0, 8).
									Radius(6).
									Background(p.CardBg).
									Border(1, p.Border).
									AlignItems(ui.Center).
									Cursor(ui.CursorPointer).
									Label("取消新建文件夹")
								cancelDir.Children(func() {
									ui.Text(c, "取消").FontSize(11.5).TextColor(p.Muted)
								})
								if cancelDir.Clicked() {
									s.addProj.mu.Lock()
									s.addProj.creatingDir = false
									s.addProj.newDirName = ""
									s.addProj.mu.Unlock()
								}
							})
						}

						// Path navigation bar
						ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
							upBtn := ui.ButtonBase(c.Key("add-proj-up")).
								Height(32).
								Padding(0, 8).
								Radius(7).
								Background(p.WellBg).
								Border(1, p.Border).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("返回上一级").
								Tooltip("返回上一级目录").
								Disabled(parentPath == "" || loadingTree)
							if upBtn.Hovered() && parentPath != "" {
								upBtn.Background(p.CardHover).Border(1, p.BorderStrong)
							}
							upBtn.Children(func() {
								ui.Text(c, "↑ 上级").FontSize(11.5).TextColor(p.Ink).SingleLine()
							})
							if upBtn.Clicked() && parentPath != "" {
								s.selectAddProjectFolder(parentPath)
								s.loadAddProjectDirectory(connID, parentPath)
							}

							pathDraft := pathInput
							pathIn := ui.TextInput(c.Key(fmt.Sprintf("add-proj-path-%d", epoch)), &pathDraft).
								Grow(1).
								MinWidth(0).
								Placeholder("输入或浏览服务器绝对路径…").
								Label("项目路径")
							if pathIn.Changed() {
								s.addProj.mu.Lock()
								s.addProj.pathInput = pathDraft
								s.addProj.selectedPath = strings.TrimSpace(pathDraft)
								if !s.addProj.projectNameCustomized {
									if base := folderBasename(pathDraft); base != "" {
										s.addProj.projectName = base
									}
								}
								s.addProj.mu.Unlock()
							}
							if pathIn.Submitted() {
								s.loadAddProjectDirectory(connID, pathDraft)
							}

							goBtn := ui.ButtonBase(c.Key("add-proj-go")).
								Height(32).
								Padding(0, 10).
								Radius(7).
								Background(p.WellBg).
								Border(1, p.Border).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("前往目录").
								Disabled(loadingTree)
							if goBtn.Hovered() {
								goBtn.Background(p.CardHover).Border(1, p.BorderStrong)
							}
							goBtn.Children(func() {
								ui.Text(c, "前往").FontSize(11.5).FontWeight(560).TextColor(p.Ink)
							})
							if goBtn.Clicked() {
								s.loadAddProjectDirectory(connID, pathDraft)
							}

							refBtn := ui.ButtonBase(c.Key("add-proj-refresh")).
								Size(32, 32).
								Radius(7).
								Background(p.WellBg).
								Border(1, p.Border).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Cursor(ui.CursorPointer).
								Label("刷新目录").
								Tooltip("刷新当前目录").
								Disabled(loadingTree)
							if refBtn.Hovered() {
								refBtn.Background(p.CardHover).Border(1, p.BorderStrong)
							}
							refBtn.Children(func() {
								if ic := theme.Icon("refresh"); ic != nil {
									ui.Icon(c, ic).FontSize(13).TextColor(p.Muted)
								}
							})
							if refBtn.Clicked() {
								s.loadAddProjectDirectory(connID, currentPath)
							}
						})

						// Windows drive chips
						if len(drives) > 0 {
							ui.Row(c).FillWidth().Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
								ui.Text(c, "磁盘:").FontSize(11).TextColor(p.Muted)
								for _, drv := range drives {
									d := drv
									activeDrv := strings.HasPrefix(strings.ToLower(currentPath), strings.ToLower(strings.TrimRight(d, `\/`)))
									chip := ui.ButtonBase(c.Key("add-proj-drv-"+d)).
										Height(22).
										Padding(0, 7).
										Radius(5).
										AlignItems(ui.Center).
										Cursor(ui.CursorPointer).
										Label("磁盘 " + d)
									if activeDrv {
										chip.Background(p.SelectedBg).Border(1, p.Orange)
									} else {
										chip.Background(p.WellBg).Border(1, p.Border)
									}
									chip.Children(func() {
										fg := p.Ink
										if activeDrv {
											fg = p.Orange
										}
										ui.Text(c, d).FontSize(11).Font("monospace").TextColor(fg)
									})
									if chip.Clicked() {
										s.loadAddProjectDirectory(connID, d)
									}
								}
							})
						}

						// Directory list container
						ui.Box(c).
							FillWidth().
							Height(168).
							Radius(8).
							Background(p.WellBg).
							Border(1, p.Border).
							Padding(4).
							Children(func() {
								if loadingTree {
									ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
										ui.Text(c, "正在加载目录列表…").FontSize(12).TextColor(p.Muted)
									})
								} else if treeError != "" {
									ui.Column(c).Fill().Padding(10).AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {
										ui.Text(c, treeError).FontSize(11.5).TextColor(p.Red)
									})
								} else if len(dirItems) == 0 {
									ui.Column(c).Fill().Padding(10).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
										msg := "当前目录下没有子文件夹，可直接使用当前目录"
										if currentPath == "" {
											msg = "输入路径并点击「前往」浏览目录"
										}
										ui.Text(c, msg).FontSize(11.5).TextColor(p.Muted)
									})
								} else {
									ui.Scroll(c.Key("add-proj-dir-scroll")).Fill().Children(func() {
										ui.Column(c).FillWidth().Gap(2).Children(func() {
											for _, item := range dirItems {
												it := item
												isSel := workspaceKeyExact(selectedPath) == workspaceKeyExact(it.Path)
												row := ui.Row(c.Key("add-proj-dir-"+it.Path)).
													FillWidth().
													Height(30).
													Padding(0, 6).
													Gap(6).
													Radius(6).
													AlignItems(ui.Center)
												if isSel {
													row.Background(p.SelectedBg).Border(1, p.Orange)
												} else if row.Hovered() {
													row.Background(p.CardHover)
												}
												row.Children(func() {
													pickBtn := ui.ButtonBase(c.Key("add-proj-pick-"+it.Path)).
														Grow(1).
														MinWidth(0).
														FillHeight().
														Gap(6).
														AlignItems(ui.Center).
														Cursor(ui.CursorPointer).
														Label("选择目录 " + it.Name)
													pickBtn.Children(func() {
														if ic := theme.Icon("folder"); ic != nil {
															fg := p.Muted
															if isSel {
																fg = p.Orange
															}
															ui.Icon(c, ic).FontSize(13.5).TextColor(fg).Shrink(0)
														}
														txt := ui.Text(c, it.Name).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
														if isSel {
															txt.FontWeight(620)
														}
													})
													if pickBtn.Clicked() {
														s.selectAddProjectFolder(it.Path)
													}

													enterBtn := ui.ButtonBase(c.Key("add-proj-enter-"+it.Path)).
														Height(22).
														Padding(0, 7).
														Radius(5).
														Background(p.CardBg).
														Border(1, p.Border).
														AlignItems(ui.Center).
														Cursor(ui.CursorPointer).
														Label("进入 " + it.Name).
														Shrink(0)
													if enterBtn.Hovered() {
														enterBtn.Background(p.CardHover).Border(1, p.BorderStrong)
													}
													enterBtn.Children(func() {
														ui.Text(c, "进入").FontSize(11).TextColor(p.Muted)
													})
													if enterBtn.Clicked() {
														s.selectAddProjectFolder(it.Path)
														s.loadAddProjectDirectory(connID, it.Path)
													}
												})
											}
										})
									})
								}
							})

						// Selected path confirmation strip
						if selectedPath != "" {
							ui.Row(c).FillWidth().Padding(6, 9).Gap(6).Radius(7).Background(p.WellBg).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "已选目录:").FontSize(11).FontWeight(600).TextColor(p.Muted).Shrink(0)
								ui.Text(c, selectedPath).FontSize(11.5).Font("monospace").TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
							})
						}
					})

					// 3. Project display name
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						stepLabel := "3. 项目展示名称"
						placeholder := "例如：astrorder"
						if isOffice {
							stepLabel = "2. 工作空间名称"
							placeholder = "例如：我的工作文档"
						}
						ui.Text(c, stepLabel).FontSize(12).FontWeight(620).TextColor(p.Ink)
						nameDraft := projectName
						nameIn := ui.TextInput(c.Key(fmt.Sprintf("add-proj-name-%d", epoch)), &nameDraft).
							FillWidth().
							Placeholder(placeholder).
							Label(stepLabel)
						if nameIn.Changed() {
							s.addProj.mu.Lock()
							s.addProj.projectName = nameDraft
							s.addProj.projectNameCustomized = strings.TrimSpace(nameDraft) != ""
							s.addProj.mu.Unlock()
						}
					})

					// 4. Initial Agent selector
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						stepLabel := "4. 初始智能体"
						if isOffice {
							stepLabel = "3. 默认 AI 助手"
						}
						ui.Text(c, stepLabel).FontSize(12).FontWeight(620).TextColor(p.Ink)

						if len(agentChoices) == 0 {
							ui.Row(c).FillWidth().Padding(9, 10).Gap(8).Radius(8).Background(p.WellBg).Border(1, p.Red).AlignItems(ui.Center).Children(func() {
								if ic := theme.Icon("alert-triangle"); ic != nil {
									ui.Icon(c, ic).FontSize(14).TextColor(p.Red).Shrink(0)
								}
								ui.Text(c, "当前环境下暂无就绪的可用智能体，请先在设置中启用或连接智能体。").FontSize(11.5).TextColor(p.Red)
							})
						} else {
							agVal := effectiveAgentID
							sel := ui.SelectBase(c.Key("add-proj-agent-sel"), &agVal)
							curAg := agentChoices[0]
							for _, ag := range agentChoices {
								if ag.ID == agVal {
									curAg = ag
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
								Label(stepLabel).
								Children(func() {
									ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
										if bmp := theme.AgentBrandBitmap(curAg.Kind, p.Dark); bmp != nil {
											ui.Image(c, bmp).Size(15, 15).Fit(ui.Contain).Shrink(0)
										}
										ui.Text(c, formatAddProjectAgentLabel(curAg)).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
									})
									if ic := theme.Icon("chevron-down"); ic != nil {
										ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
									}
								})
							if sel.Trigger.Hovered() {
								sel.Trigger.Background(p.CardHover).Border(1, p.BorderStrong)
							}
							sel.Popup(func(pop ui.Element) {
								pop.MarginTop(4).MinWidth(280).Padding(4).Radius(10).Background(p.CardBg).Border(1, p.BorderStrong)
								for _, ag := range agentChoices {
									chosen := ag.ID == agVal
									it := sel.Item(ag.ID).Padding(7, 10).Radius(6).Gap(7).AlignItems(ui.Center).Cursor(ui.CursorPointer)
									if it.Highlighted() {
										it.Background(p.CardHover)
									} else if chosen {
										it.Background(p.SelectedBg)
									}
									it.Children(func() {
										if bmp := theme.AgentBrandBitmap(ag.Kind, p.Dark); bmp != nil {
											ui.Image(c, bmp).Size(15, 15).Fit(ui.Contain).Shrink(0)
										}
										txt := ui.Text(c, formatAddProjectAgentLabel(ag)).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1)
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
								s.addProj.mu.Lock()
								s.addProj.selectedAgentID = agVal
								s.addProj.mu.Unlock()
							}
						}
					})
				})
			})

		if submitError != "" {
			ui.Row(c).FillWidth().Padding(8, 10).Gap(6).Radius(8).Background(p.WellBg).Border(1, p.Red).AlignItems(ui.Center).Children(func() {
				ui.Text(c, submitError).FontSize(11.5).TextColor(p.Red)
			})
		}

		// Footer actions
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).MarginTop(2).Children(func() {
			cancelBtn := ui.ButtonBase(c.Key("add-proj-cancel")).
				Height(32).
				Padding(0, 14).
				Radius(8).
				Background(p.CardBg).
				Border(1, p.Border).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("取消新增项目").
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

			canSubmit := !submitting && (strings.TrimSpace(selectedPath) != "" || strings.TrimSpace(pathInput) != "") && effectiveAgentID != ""
			submitLabel := "确定创建项目"
			if isOffice {
				submitLabel = "创建办公空间"
			}
			if submitting {
				submitLabel = "创建中…"
			}
			okBtn := ui.ButtonBase(c.Key("add-proj-submit")).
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
				s.submitAddProject(effectiveAgentID)
			}
		})
	})

	if !open && !submitting {
		s.addProj.mu.Lock()
		s.addProj.open = false
		s.addProj.mu.Unlock()
	}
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
	s.addProj.mu.Unlock()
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
	s.addProj.mu.Unlock()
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
