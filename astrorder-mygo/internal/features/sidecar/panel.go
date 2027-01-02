// Package sidecar implements the resizable right-hand Files / Changes / Blackboard /
// Heavy Preview / Terminal inspector panel for the Astrorder MyGo workbench.
package sidecar

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/ops"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Panel renders and coordinates the right-hand Sidecar workbench panel
// (Files tree + native ui/editor code viewer, Git changes + Split/Unified diff viewer,
// Session/Global Blackboard rendered with ui/markdown, Heavy Web Preview via plugins_host,
// and lazy Workspace/Bastion Terminal).
type Panel struct {
	store  *state.Store
	client *api.Client

	revMu sync.Mutex
	rev   *state.LocalRev

	// Platform action hooks (default to mygo.Shell / api.Client; overridable in unit tests).
	openPathFn         func(string) error
	writeFileFn        func(ctx context.Context, path, content, sessionID, connectionID string) error
	pickUploadFilesFn  func() ([]pickedUploadFile, error)
	saveDownloadFileFn func(title, suggestedName string, data []byte) (bool, string, error)

	// Request sequencing to drop stale async responses across session/file switches.
	filesSeq         atomic.Uint64
	fileReadSeq      atomic.Uint64
	fileSaveSeq      atomic.Uint64
	searchSeq        atomic.Uint64
	contentSearchSeq atomic.Uint64
	gitStatusSeq     atomic.Uint64
	gitDiffSeq       atomic.Uint64
	worktreeSeq      atomic.Uint64
	blackboardSeq    atomic.Uint64
	bastionSeq       atomic.Uint64

	// Async loading & shared plugin/terminal state (protected by mu).
	mu                   sync.Mutex
	lastSessionKey       string
	lastWorkspace        string
	loadedFilesFor       string
	loadedChangesFor     string
	loadedBBFor          string
	fileLoading          bool
	codeSaving           bool
	codeSavingPaths      map[string]bool
	fileSaveSeqByPath    map[string]uint64
	pendingSavedDocs     map[string]savedDocResult
	fileMtimeCache       map[string]int64
	codeHasSavedRes      bool
	codeSavedPath        string
	codeSavedContent     string
	diffLoading          bool
	searchLoading        bool
	searchQuerySent      string
	searchResults        []api.FileTreeEntry
	searchActive         bool
	contentSearchLoading bool
	contentSearchQuery   string
	contentSearchResults []fileContentMatch
	fileMutating         bool
	dirLoading           map[string]bool

	// Git / Worktree management state (protected by mu where mutated from goroutines).
	gitMutating        bool
	gitFileMetaMap     map[string]gitFileMeta
	worktreesLoadedFor string
	worktreesLoading   bool
	worktreesMutating  bool
	worktreesErr       string
	worktreesData      api.GitWorktreesResponse

	// WebAI provider & pending ask handoff state (protected by mu).
	webAIProviderID     string
	webAIPendingAskSeq  uint64
	webAIPendingAskText string

	// Developer plugins host & workbench navigation hook (protected by mu).
	opsPage        *ops.Page
	onNavigate     func(route state.Route, subTab string)
	onOpenLightbox func(imgs []state.LightboxImage, idx int)

	// Heavy Preview & Native Windows Office IPreviewHandler state (protected by mu).
	pluginHost           *plugins_host.Host
	fallbackHost         *plugins_host.Host
	officeHost           *bridge.OfficePreviewHost
	previewSpec          plugins_host.ViewerSpec
	hasPreviewSpec       bool
	previewActive        bool
	officeActive         bool
	officePreviewMode    map[string]string // filePath -> "office" | "sheet" | "webview"
	previewShowHTMLSrc   bool
	lastAutoPreviewPath  string
	inlinePreviewKind    string
	inlinePreviewTitle   string
	inlinePreviewCode    string
	inlinePreviewShowSrc bool
	dbxPendingSQLTitle   string
	dbxPendingSQLText    string
	dbxNeedInject        bool
	dbxInjectGen         uint64
	dbxInjectStatus      string
	dbxInjectErr         string
	dbxInjectTimeout     time.Duration
	dbxInjectInterval    time.Duration

	// Dynamic split viewport limits supplied by Workbench (protected by mu).
	viewportSplitW float32
	viewportMaxW   float32

	// Native spreadsheet viewer state (cache/loading protected by mu; sheetStates on UI thread).
	sheetCache        map[string]*sidecarSheetEntry
	sheetLoadingMap   map[string]bool
	sheetRequested    map[string]bool
	sheetForceWebView map[string]bool
	sheetStates       map[string]*sheetViewState

	// Exact file line-jump targets queued from chat file links (protected by mu).
	lineJumpSeq      atomic.Uint64
	pendingLineJumps map[string]fileLineTarget

	// Shared Bastion / quick command runner state (protected by mu except termCmdInput).
	bastionLoadedFor  string
	bastionLoading    bool
	bastionSessions   []api.BastionSessionSummary
	bastionSelectedID string
	bastionErr        string
	termCmdRunning    bool
	termLogs          []terminalLogEntry
	termCmdInput      *ui.Signal[string]

	// Platform-specific native terminal state (terminal_desktop.go / terminal_other.go).
	termState platformTerminalState

	// Files tab & per-file independent viewer tabs UI state (main thread + mu-protected cache).
	fileQuery            *ui.Signal[string]
	lastFileQuery        string
	fileSearchMode       string // "name" | "content"
	hideHiddenFiles      bool
	openFileTreeMenuPath string
	selectedTreePath     string
	allDirsExpanded      bool
	newFileOpen          *ui.Signal[bool]
	newFilePath          *ui.Signal[string]
	fileModalKind        string // "" | "new-file" | "new-dir" | "rename" | "delete"
	fileModalOpen        *ui.Signal[bool]
	fileModalParentDir   string
	fileModalTarget      api.FileTreeEntry
	fileModalInput       *ui.Signal[string]
	fileModalEpoch       uint64
	fileModalSnap        panelSnapshot
	expandedDirs         map[string]bool
	codeWrap             bool
	codeFontSize         float32
	codeLineNumbers      editor.LineNumbers
	codeForceReload      bool
	codeState            *editor.State
	codePath             string
	codeOrigContent      string
	codeLastStoreContent string
	codeBinary           bool
	recentClosedFiles    []string
	fileDocs             map[string]*openFileDoc
	fileContentCache     map[string]string
	fileLoadingMap       map[string]bool
	fileRequested        map[string]bool
	imageCache           map[string]*sidecarImageEntry
	imageLoadingMap      map[string]bool
	imageRequested       map[string]bool
	imageZoomMap         map[string]float32
	imageFitMap          map[string]bool
	imageRotMap          map[string]int

	// Changes & Worktree tab UI state (main thread).
	changesSubTab        string // "changes" | "worktrees"
	diffScope            string // "all" | "staged" | "unstaged"
	changesCollapsed     bool
	diffLayout           editor.DiffLayout
	diffWrap             bool
	diffState            *editor.DiffState
	diffRawFallback      *editor.State
	diffPath             string
	diffRaw              string
	diffKind             diffViewKind
	diffMetaNote         string
	diffHunkCount        int
	gitDiscardPath       string
	gitDiscardUntracked  bool
	wtBaseRefInput       *ui.Signal[string]
	wtLayout             string
	wtModalTarget        api.GitWorktreeEntry
	wtRemoveForce        bool
	wtRemoveDeleteBranch bool

	// Save conflict & dirty reload confirmation modal state (conflict handoff guarded by mu).
	pendingSaveConflict bool
	saveConflictSnap    panelSnapshot
	saveConflictPath    string
	saveConflictContent string
	reloadConfirmPath   string

	// Blackboard tab UI state (main thread).
	bbScope string // "session" | "global"

	// Cached Braun editor themes.
	editorThemeLight *editor.Theme
	editorThemeDark  *editor.Theme
}

// New constructs a Sidecar Panel bound to store and client.
func New(store *state.Store, client *api.Client) *Panel {
	return &Panel{
		store:              store,
		client:             client,
		rev:                state.NewLocalRev(),
		termCmdInput:       ui.NewSignal("").OwnedWrite(),
		fileQuery:          ui.NewSignal("").OwnedWrite(),
		newFileOpen:        ui.NewSignal(false).OwnedWrite(),
		newFilePath:        ui.NewSignal("").OwnedWrite(),
		fileModalOpen:      ui.NewSignal(false).OwnedWrite(),
		fileModalInput:     ui.NewSignal("").OwnedWrite(),
		wtBaseRefInput:     ui.NewSignal("").OwnedWrite(),
		expandedDirs:       make(map[string]bool),
		dirLoading:         make(map[string]bool),
		codeFontSize:       12.5,
		codeLineNumbers:    editor.LineNumbersOn,
		codeSavingPaths:    make(map[string]bool),
		fileSaveSeqByPath:  make(map[string]uint64),
		pendingSavedDocs:   make(map[string]savedDocResult),
		fileMtimeCache:     make(map[string]int64),
		gitFileMetaMap:     make(map[string]gitFileMeta),
		fileDocs:           make(map[string]*openFileDoc),
		fileContentCache:   make(map[string]string),
		fileLoadingMap:     make(map[string]bool),
		fileRequested:      make(map[string]bool),
		pendingLineJumps:   make(map[string]fileLineTarget),
		imageCache:         make(map[string]*sidecarImageEntry),
		imageLoadingMap:    make(map[string]bool),
		imageRequested:     make(map[string]bool),
		imageZoomMap:       make(map[string]float32),
		imageFitMap:        make(map[string]bool),
		imageRotMap:        make(map[string]int),
		sheetCache:         make(map[string]*sidecarSheetEntry),
		sheetLoadingMap:    make(map[string]bool),
		sheetRequested:     make(map[string]bool),
		sheetForceWebView:  make(map[string]bool),
		sheetStates:        make(map[string]*sheetViewState),
		officePreviewMode:  make(map[string]string),
		diffLayout:         editor.DiffUnified,
		diffScope:          "all",
		changesSubTab:      "changes",
		wtLayout:           "sibling",
		bbScope:            "session",
	}
}

func (p *Panel) localRev() *state.LocalRev {
	p.revMu.Lock()
	defer p.revMu.Unlock()
	if p.rev == nil {
		p.rev = state.NewLocalRev()
	}
	return p.rev
}

func (p *Panel) fileQuerySig() *ui.Signal[string] {
	if p.fileQuery == nil {
		p.fileQuery = ui.NewSignal("").OwnedWrite()
	}
	return p.fileQuery
}

func (p *Panel) newFileOpenSig() *ui.Signal[bool] {
	if p.newFileOpen == nil {
		p.newFileOpen = ui.NewSignal(false).OwnedWrite()
	}
	return p.newFileOpen
}

func (p *Panel) newFilePathSig() *ui.Signal[string] {
	if p.newFilePath == nil {
		p.newFilePath = ui.NewSignal("").OwnedWrite()
	}
	return p.newFilePath
}

func (p *Panel) fileModalOpenSig() *ui.Signal[bool] {
	if p.fileModalOpen == nil {
		p.fileModalOpen = ui.NewSignal(false).OwnedWrite()
	}
	return p.fileModalOpen
}

func (p *Panel) fileModalInputSig() *ui.Signal[string] {
	if p.fileModalInput == nil {
		p.fileModalInput = ui.NewSignal("").OwnedWrite()
	}
	return p.fileModalInput
}

func (p *Panel) termCmdInputSig() *ui.Signal[string] {
	if p.termCmdInput == nil {
		p.termCmdInput = ui.NewSignal("").OwnedWrite()
	}
	return p.termCmdInput
}

func (p *Panel) wtBaseRefInputSig() *ui.Signal[string] {
	if p.wtBaseRefInput == nil {
		p.wtBaseRefInput = ui.NewSignal("").OwnedWrite()
	}
	return p.wtBaseRefInput
}

func writeClipboard(c *ui.Context, text string) {
	if runtime.GOOS == "js" {
		if err := bridge.WriteClipboardText(text); err == nil {
			return
		}
	}
	if c != nil {
		c.WriteClipboard(text)
	}
}

// newMarkdownOptions constructs MyGo 1.0 markdown.Options with Braun theming,
// collapsible frontmatter, FileImages (with remote workspace API fallback),
// and OnLink routing (native #anchor scroll, external URLs, or workspace file open).
func (p *Panel) newMarkdownOptions(pal theme.Palette, snap panelSnapshot, filePath string, c *ui.Context) *markdown.Options {
	opts := &markdown.Options{
		Theme:    theme.MarkdownTheme(pal),
		WrapCode: true,
	}
	opts.EnableFrontmatter()

	baseDir := strings.TrimSpace(snap.workspace)
	if strings.TrimSpace(filePath) != "" {
		full := resolveFullPath(snap.workspace, filePath)
		if dir := filepath.Dir(full); dir != "" && dir != "." {
			baseDir = dir
		}
	}

	var localLoader func(context.Context, string) (ui.ImageSource, error)
	if baseDir != "" {
		localLoader = markdown.FileImages(baseDir)
	}
	opts.LoadImage = func(ctx context.Context, rawURL string) (ui.ImageSource, error) {
		if localLoader != nil {
			if src, err := localLoader(ctx, rawURL); err == nil && src != nil {
				return src, nil
			}
		}
		trimmed := strings.TrimSpace(rawURL)
		if trimmed == "" || strings.Contains(trimmed, "://") || strings.HasPrefix(trimmed, "data:") {
			return nil, fmt.Errorf("unsupported markdown image url: %s", trimmed)
		}
		if !p.canFetch() || baseDir == "" {
			return nil, fmt.Errorf("markdown image unavailable: %s", trimmed)
		}
		cleaned := path.Clean(strings.ReplaceAll(trimmed, `\`, "/"))
		if strings.HasPrefix(cleaned, "../") || cleaned == ".." {
			return nil, fmt.Errorf("markdown image escapes base directory: %s", trimmed)
		}
		target := resolveFullPath(baseDir, cleaned)
		raw, _, err := p.client.ReadFileBytes(ctx, target, snap.sessionID, snap.connectionID, sidecarImageMaxBytes)
		if err != nil {
			return nil, err
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		bmp := ui.NewBitmap(img)
		if bmp == nil {
			return nil, fmt.Errorf("failed to create bitmap for %s", trimmed)
		}
		return bmp, nil
	}

	opts.OnLink = func(u string) bool {
		u = strings.TrimSpace(u)
		if u == "" || strings.HasPrefix(u, "#") {
			return false
		}
		lower := strings.ToLower(u)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			_ = bridge.OpenExternal(u, c)
			return true
		}
		target := u
		if baseDir != "" && !strings.HasPrefix(u, "/") && !(len(u) >= 2 && u[1] == ':') {
			target = resolveFullPath(baseDir, u)
		}
		p.OpenFile(target)
		return true
	}
	return opts
}

// SetViewportSplitBounds supplies the live Chat+Sidecar split width and dynamic
// maximum Sidecar width computed by Workbench from the real window dimensions so
// users can drag Sidecar flexibly up to ~80% of the workspace while keeping Chat usable.
func (p *Panel) SetViewportSplitBounds(splitW, maxW float32) {
	if p == nil {
		return
	}
	p.mu.Lock()
	changed := p.viewportSplitW != splitW || p.viewportMaxW != maxW
	p.viewportSplitW = splitW
	p.viewportMaxW = maxW
	p.mu.Unlock()
	if changed {
		p.localRev().Notify()
	}
}

func (p *Panel) effectiveSplitLimits(winW float32) (splitW, maxW float32) {
	p.mu.Lock()
	vpSplit := p.viewportSplitW
	vpMax := p.viewportMaxW
	p.mu.Unlock()

	if vpMax >= theme.SidecarMinWidth {
		maxW = vpMax
		if maxW > theme.SidecarMaxWidth {
			maxW = theme.SidecarMaxWidth
		}
		return vpSplit, maxW
	}
	if winW > theme.SidecarMinWidth+60 {
		maxW = winW - 60
		if maxW > theme.SidecarMaxWidth {
			maxW = theme.SidecarMaxWidth
		}
		return winW, maxW
	}
	return winW, theme.SidecarMaxWidth
}

func clampedSidecarWidth(w, maxW float32) float32 {
	if w <= 0 {
		w = theme.SidecarDefaultWidth
	}
	if w > maxW {
		w = maxW
	}
	if w < theme.SidecarMinWidth {
		w = theme.SidecarMinWidth
	}
	return w
}

type panelSnapshot struct {
	open         bool
	tab          state.SidecarTab
	openTabs     []state.SidecarTab
	width        float32
	dark         bool
	sessionKey   string
	sessionID    string
	agentID      string
	projectName  string
	workspace    string
	connectionID string
	sidecar      state.SidecarState
}

func (p *Panel) snapshot() panelSnapshot {
	var snap panelSnapshot
	if p.store == nil {
		return snap
	}
	p.store.Read(func(st *state.State) {
		snap.open = st.Sidecar.Open
		snap.tab = st.Sidecar.Tab
		if len(st.Sidecar.OpenTabs) > 0 {
			snap.openTabs = append([]state.SidecarTab(nil), st.Sidecar.OpenTabs...)
		}
		snap.width = st.Sidecar.Width
		snap.dark = st.Dark
		snap.sessionKey = st.ActiveSessionKey
		snap.sidecar = st.Sidecar
		snap.sidecar.FileTree.Items = cloneFileTreeEntries(st.Sidecar.FileTree.Items)
		if len(st.Sidecar.GitStatus.Files) > 0 {
			snap.sidecar.GitStatus.Files = append([]api.GitFile(nil), st.Sidecar.GitStatus.Files...)
		}
		if len(st.Sidecar.Blackboard) > 0 {
			snap.sidecar.Blackboard = append([]api.BlackboardEntry(nil), st.Sidecar.Blackboard...)
		}
		if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
			snap.sessionID = sess.ID
			snap.agentID = sess.AgentID
			snap.projectName = sess.ProjectName
			if snap.projectName == "" {
				snap.projectName = sess.Title
			}
			snap.workspace = sess.Workspace
			snap.connectionID = sess.ConnectionID
		}
	})
	if snap.width <= 0 {
		snap.width = theme.SidecarDefaultWidth
	}
	if snap.width < theme.SidecarMinWidth {
		snap.width = theme.SidecarMinWidth
	}
	if snap.width > theme.SidecarMaxWidth {
		snap.width = theme.SidecarMaxWidth
	}
	return snap
}

func effectiveOpenTabs(snap panelSnapshot) []state.SidecarTab {
	out := make([]state.SidecarTab, 0, len(snap.openTabs)+1)
	seen := make(map[state.SidecarTab]bool, len(snap.openTabs)+1)
	for _, t := range snap.openTabs {
		if t == state.SidecarWelcome || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	if snap.tab != state.SidecarWelcome && !seen[snap.tab] {
		out = append(out, snap.tab)
	}
	return out
}

func (p *Panel) isFileTabDirty(tab state.SidecarTab) bool {
	if fp, ok := SidecarFilePath(tab); ok {
		if doc := p.fileDocs[fp]; doc != nil {
			return doc.isDirty()
		}
		if p.codePath == fp {
			return p.IsCodeDirty()
		}
	}
	return false
}

func (p *Panel) trackedSidecar() state.SidecarState {
	_ = p.store.SidecarSig().Get()
	var sc state.SidecarState
	p.store.Read(func(st *state.State) {
		sc = st.Sidecar
	})
	return sc
}

func (p *Panel) trackedSessionMeta() (key, id, workspace, connectionID string) {
	_ = p.store.ActiveSessionSig().Get()
	p.store.Read(func(st *state.State) {
		key = st.ActiveSessionKey
		if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
			id = sess.ID
			workspace = sess.Workspace
			connectionID = sess.ConnectionID
		}
	})
	return
}

func (p *Panel) isFileTabDirtyReactive(tab state.SidecarTab) bool {
	p.localRev().Track()
	if fp, ok := SidecarFilePath(tab); ok {
		if doc := p.fileDocs[fp]; doc != nil {
			if doc.editorState != nil {
				_ = doc.editorState.Version()
			}
			return doc.isDirty()
		}
		if p.codePath == fp {
			if p.codeState != nil {
				_ = p.codeState.Version()
			}
			return p.IsCodeDirty()
		}
	}
	return false
}

type sidecarAutoLoadKey struct {
	open         bool
	tab          state.SidecarTab
	sessionKey   string
	workspace    string
	bbScope      string
	selFilePath  string
	selDiffPath  string
	emptyFiles   bool
	emptyChanges bool
	emptyBB      bool
}

// View builds the resizable right Sidecar panel into the current UI context.
// Renders nothing (0px layout impact) when store.Sidecar.Open is false,
// immediately releasing any active embedded WebView2 or native Office preview.
func (p *Panel) View() {
	c := ui.Current()
	if p == nil || p.store == nil {
		return
	}
	p.store.BindUIContext(c)
	p.localRev().BindUIContext(c)

	// Synchronize open/tab lifecycle releases and trigger initial tab fetches off-build.
	ui.Watch(func() sidecarAutoLoadKey {
		sc := p.trackedSidecar()
		sessKey, _, sessWS, _ := p.trackedSessionMeta()
		p.localRev().Track()
		return sidecarAutoLoadKey{
			open:         sc.Open,
			tab:          sc.Tab,
			sessionKey:   sessKey,
			workspace:    sessWS,
			bbScope:      p.bbScope,
			selFilePath:  sc.SelectedFilePath,
			selDiffPath:  sc.SelectedDiffPath,
			emptyFiles:   len(sc.FileTree.Items) == 0,
			emptyChanges: len(sc.GitStatus.Files) == 0 && sc.GitStatus.EffectiveBranch() == "",
			emptyBB:      len(sc.Blackboard) == 0,
		}
	}, func(cur, _ sidecarAutoLoadKey) {
		if !cur.open {
			p.releasePreviewIfActive()
			p.releaseOfficePreviewIfActive()
			return
		}
		if !isWebEmbeddedTab(cur.tab) {
			p.releasePreviewIfActive()
			p.releaseOfficePreviewIfActive()
		}
		p.maybeAutoLoad(p.snapshot())
	})

	openMemo := ui.NewMemo(func() bool {
		return p.trackedSidecar().Open
	})
	ui.Show(openMemo, func() {
		p.renderOpenSidecar(c)
	})

	// Inline Braun modals (New File, New Folder, Rename, Delete) rendered via ui.DialogBase.
	p.renderFileModals(c)
}

func (p *Panel) renderOpenSidecar(c *ui.Context) {
	winSize := c.Size()
	widthFn := func() s.Length {
		sc := p.trackedSidecar()
		p.localRev().Track()
		_, maxW := p.effectiveSplitLimits(winSize.Get().Width)
		return s.Px(clampedSidecarWidth(sc.Width, maxW))
	}
	sidebarBgFn := func() s.Color {
		return theme.For(p.store.DarkSig().Get()).SidebarBg
	}

	ui.Row().
		Key("sidecar-root").
		Style(s.Width(widthFn), s.Height(s.Fill), s.NoShrink(true), s.Background(sidebarBgFn), s.Overflow(s.Clip)).
		Children(func() {
			// Draggable left splitter handle for resizing the right Sidecar panel.
			p.renderSplitter(c)

			// Main sidecar vertical chassis.
			ui.Column().
				Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.Background(sidebarBgFn)).
				Children(func() {
					p.renderHeader(c)
					p.renderErrorBannerReactive()

					activeTabMemo := ui.NewMemo(func() state.SidecarTab {
						return p.trackedSidecar().Tab
					})
					ui.DynamicOn(activeTabMemo.Get, func(tab state.SidecarTab) {
						switch {
						case tab == state.SidecarWelcome:
							p.renderWelcomeMenu(c)
						case tab == SidecarDBX:
							p.renderDBXTab(c)
						case IsDevPluginTab(tab):
							p.renderDevPluginTab(tab)
						case tab == state.SidecarChanges:
							p.renderChangesTab(c)
						case tab == state.SidecarBlackboard:
							p.renderBlackboardTab(c)
						case tab == state.SidecarPreview:
							p.renderPreviewTab(c)
						case tab == state.SidecarWebAI:
							p.renderWebAITab(c)
						case tab == state.SidecarTerminal:
							p.renderTerminalTab(c)
						default:
							if fp, isFile := SidecarFilePath(tab); isFile {
								p.renderFileViewerTab(fp, c)
							} else {
								p.renderFilesTab(c)
							}
						}
					})
				})
		})
}

func (p *Panel) renderSplitter(c *ui.Context) {
	winSize := c.Size()
	hovered := ui.NewSignal(false).OwnedWrite()
	dragging := ui.NewSignal(false).OwnedWrite()

	var dragActive bool
	var startWinX float32
	var startWidth float32

	splitter := ui.Box().
		Key("sidecar-splitter").
		Style(s.Width(8), s.Height(s.Fill), s.NoShrink(true), s.Cursor(s.CursorResizeColumn)).
		Label("调整侧边栏宽度")

	splitter.OnHover(func(in bool) {
		hovered.Set(in)
	})

	splitter.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			splitW, maxW := p.effectiveSplitLimits(winSize.Peek().Width)
			curW := clampedSidecarWidth(p.snapshot().width, maxW)
			if ev.Clicks == 2 {
				dragActive = false
				dragging.Set(false)
				p.toggleSidecarWideSplit(curW, maxW, splitW)
				return
			}
			dragActive = true
			startWinX = ev.Window.X
			startWidth = curW
			dragging.Set(true)
		case ui.PointerMove:
			if !dragActive {
				return
			}
			_, maxW := p.effectiveSplitLimits(winSize.Peek().Width)
			next := startWidth - (ev.Window.X - startWinX)
			if next < theme.SidecarMinWidth {
				next = theme.SidecarMinWidth
			}
			if next > maxW {
				next = maxW
			}
			p.store.SetSidecarWidth(next)
		case ui.PointerRelease, ui.PointerCancel:
			if dragActive {
				dragActive = false
				dragging.Set(false)
			}
		}
	})

	ui.Effect(func() {
		_ = hovered.Get()
		_ = dragging.Get()
		_ = p.store.DarkSig().Get()
		splitter.Repaint()
	})

	splitter.Draw(func(painter *ui.Painter, r ui.Rect) {
		pal := theme.For(p.store.DarkSig().Peek())
		active := dragging.Peek() || hovered.Peek()
		lineColor := pal.Border
		lineW := float32(1)
		if active {
			lineColor = pal.Orange
			lineW = 2
		}
		painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: lineW, H: r.H}, lineColor, 0)
		// Subtle Braun tactile grip dots centered vertically on hover/drag.
		if active && r.H > 40 {
			cy := r.Y + r.H/2
			gx := r.X + 3
			for _, dy := range []float32{-8, 0, 8} {
				painter.Fill(ui.Rect{X: gx, Y: cy + dy - 1, W: 2, H: 2}, pal.Orange, 1)
			}
		}
	})
}

func (p *Panel) isSidecarWide(curWidth, maxW, splitW float32) bool {
	if splitW >= 900 {
		return curWidth >= splitW*0.58
	}
	return maxW > theme.SidecarDefaultWidth+120 && curWidth >= maxW-60
}

func (p *Panel) toggleSidecarWideSplit(curWidth, maxW, splitW float32) {
	if p == nil || p.store == nil {
		return
	}
	balanced := theme.SidecarDefaultWidth
	if splitW >= 1000 {
		balanced = splitW * 0.46
		if balanced < theme.SidecarDefaultWidth {
			balanced = theme.SidecarDefaultWidth
		}
		if balanced > 720 {
			balanced = 720
		}
	}
	wide := maxW
	if splitW >= 900 {
		target := splitW * 0.68
		if target > maxW {
			target = maxW
		}
		if target < balanced+140 && maxW > balanced+80 {
			target = maxW
		}
		wide = target
	}
	if p.isSidecarWide(curWidth, maxW, splitW) {
		p.store.SetSidecarWidth(balanced)
	} else {
		p.store.SetSidecarWidth(wide)
	}
}

func (p *Panel) renderHeader(c *ui.Context) {
	winSize := c.Size()
	ui.Dynamic(func() {
		_ = p.store.SidecarSig().Get()
		_ = p.store.ActiveSessionSig().Get()
		dark := p.store.DarkSig().Get()
		p.localRev().Track()
		winW := winSize.Get().Width

		pal := theme.For(dark)
		snap := p.snapshot()
		splitW, maxW := p.effectiveSplitLimits(winW)
		snap.width = clampedSidecarWidth(snap.width, maxW)

		openTabs := effectiveOpenTabs(snap)
		changedCount := len(snap.sidecar.GitStatus.Files)
		if changedCount == 0 && snap.sidecar.GitStatus.ChangedFiles > 0 {
			changedCount = snap.sidecar.GitStatus.ChangedFiles
		}

		ui.Row().
			Key("sidecar-header").
			Style(s.Height(40), s.Width(s.Fill), s.Padding(0, 8), s.Gap(5), s.Align(s.Center), s.BorderColor(pal.Border), s.Background(pal.SidebarBg), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				// Dynamic open tabs (horizontally scrollable) + pinned "+" button right beside them.
				ui.Row().
					Key("sidecar-tabs-left").
					Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.Gap(4), s.Align(s.Center)).
					Children(func() {
						if len(openTabs) > 0 {
							ui.ScrollView().
								Key("sidecar-tabs-scroll").
								Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Shrink(1), s.MinWidth(0), s.Height(32)).
								Scrollbars(false).
								Children(func() {
									ui.Row().
										Style(s.Height(32), s.Gap(4), s.Align(s.Center)).
										Children(func() {
											for idx, tab := range openTabs {
												meta := p.tabDisplayMeta(tab, snap)
												badge := 0
												accentBadge := false
												if tab == state.SidecarChanges && changedCount > 0 {
													badge = changedCount
													accentBadge = true
												}
												p.renderOpenTabPill(pal, snap, openTabs, idx, meta, snap.tab == tab, badge, accentBadge, c)
											}
										})
								})
						}

						// "+" New panel button — always visible right next to open tabs (far left when 0 tabs).
						onWelcome := snap.tab == state.SidecarWelcome
						plusBg := s.Transparent
						plusBorder := s.Transparent
						plusInk := pal.Muted
						if onWelcome && len(openTabs) > 0 {
							plusBg = pal.CardBg
							plusBorder = pal.BorderStrong
							plusInk = pal.Orange
						}
						plusStyle := []s.Attr{
							s.Width(26), s.Height(26), s.Radius(6),
							s.Align(s.Center), s.Justify(s.Center),
							s.Background(plusBg), s.BorderWidth(1), s.BorderColor(plusBorder),
							s.Cursor(s.CursorPointer), s.NoShrink(true),
						}
						if !onWelcome {
							plusStyle = append(plusStyle, s.Hover(s.Background(pal.CardHover), s.BorderColor(pal.Border)))
						}
						plusBtn := ui.ButtonBase().
							Key("sidecar-new-tab-btn").
							Style(plusStyle...).
							Label("新建面板").
							Tooltip("新建面板 / 工作台启动页")

						plusBtn.Children(func() {
							if svg := theme.Icon("plus"); svg != nil {
								ui.Icon(svg).Style(s.FontSize(13.5), s.TextColor(plusInk))
							} else {
								ui.Text("+").Style(s.FontSize(15), s.FontWeight(600), s.TextColor(plusInk), s.NoWrap(true))
							}
						})
						plusBtn.OnClick(func() {
							p.ShowWelcome()
						})

						// Open tabs & recently closed files quick switcher dropdown
						if len(openTabs) > 1 || len(p.recentClosedFiles) > 0 {
							listBtn := ui.ButtonBase().
								Key("sidecar-tabs-switcher-btn").
								Style(
									s.Width(22), s.Height(26), s.Radius(6),
									s.Align(s.Center), s.Justify(s.Center),
									s.BorderWidth(1), s.BorderColor(s.Transparent),
									s.Hover(s.Background(pal.CardHover), s.BorderColor(pal.Border)),
									s.Cursor(s.CursorPointer), s.NoShrink(true),
								).
								Label("标签页列表").
								Tooltip("切换已打开标签页或重新打开最近关闭的文件")

							listBtn.Children(func() {
								if svg := theme.Icon("chevron-down"); svg != nil {
									ui.Icon(svg).Style(s.FontSize(12), s.TextColor(pal.Muted))
								}
							})
							listBtn.PopoverMenuButton(func(m *ui.Menu) {
								for _, t := range openTabs {
									tabItem := t
									tm := p.tabDisplayMeta(tabItem, snap)
									title := tm.Title
									if p.isFileTabDirty(tabItem) {
										title += " ●"
									}
									m.Item(title).Checked(snap.tab == tabItem).OnClick(func() {
										p.OpenTab(tabItem)
									})
								}
								if len(p.recentClosedFiles) > 0 {
									m.Separator()
									m.Submenu("最近关闭的文件", func(sub *ui.Menu) {
										for _, recent := range append([]string(nil), p.recentClosedFiles...) {
											rp := recent
											sub.Item(pathBase(rp)).Subtitle(displayRelPath(snap.workspace, rp)).OnClick(func() {
												p.OpenFile(rp)
											})
										}
										sub.Separator()
										sub.Item("清空历史记录").OnClick(func() {
											p.recentClosedFiles = nil
											p.localRev().Bump()
										})
									})
								}
								if len(openTabs) > 0 {
									m.Separator()
									m.Item("关闭全部标签页").Danger().OnClick(func() {
										p.CloseAllTabs()
									})
								}
							}, sidecarPopoverMenuButtonOptions(pal))
						}
					})

				// Context-aware preview utility icons integrated directly into the single 40px header
				// (zero extra stacked toolbars for HTML, Excel WebView escalation, DOCX/PPTX/PDF, or inline previews!).
				if snap.tab == state.SidecarPreview {
					p.renderPreviewHeaderActions(pal, snap, c)
				}

				// Loading indicator or Refresh button (when a non-file content tab is active;
				// dedicated file tabs expose their own reload button in the file toolbar).
				if snap.tab != state.SidecarWelcome {
					if snap.sidecar.Loading {
						theme.LiveSpinner(pal, 14)
					}
					_, isFileTab := SidecarFilePath(snap.tab)
					if !isFileTab && (!IsDevPluginTab(snap.tab) || snap.tab == SidecarDBX) {
						refreshBtn := iconKeycapSized(pal, "refresh", "刷新", "刷新当前标签页", false, 26)
						refreshBtn.OnClick(func() {
							p.refreshTab(snap, snap.tab)
						})
					}
				}

				// Wide / Balanced split toggle button when viewport allows expanding Sidecar.
				if maxW >= theme.SidecarDefaultWidth+100 {
					isWide := p.isSidecarWide(snap.width, maxW, splitW)
					wideTip := "展开宽屏视图（双击分割线也可切换）"
					if isWide {
						wideTip = "恢复均衡分栏宽度（双击分割线也可切换）"
					}
					wideBtn := iconKeycapSized(pal, "maximize", "切换侧边栏宽屏", wideTip, isWide, 26)
					wideBtn.OnClick(func() {
						p.toggleSidecarWideSplit(snap.width, maxW, splitW)
					})
				}

				// Collapse Sidecar button matching SidecarHeader.tsx top-right control.
				collapseBtn := ui.ButtonBase().
					Key("sidecar-collapse-btn").
					Style(
						s.Width(26), s.Height(26), s.Radius(6),
						s.Align(s.Center), s.Justify(s.Center),
						s.BorderWidth(1), s.BorderColor(s.Transparent),
						s.Hover(s.Background(pal.CardHover), s.BorderColor(pal.Border)),
						s.Cursor(s.CursorPointer), s.NoShrink(true),
					).
					Label("收起工作台").
					Tooltip("收起工作台侧边栏")

				collapseBtn.Children(func() {
					if bmp := theme.UIIconBitmap("sidebar-collapse"); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(s.Width(16), s.Height(16))
					} else if svg := theme.Icon("panel-right-close"); svg != nil {
						ui.Icon(svg).Style(s.FontSize(14), s.TextColor(pal.Muted))
					}
				})
				collapseBtn.OnClick(func() {
					p.releasePreviewIfActive()
					p.releaseOfficePreviewIfActive()
					p.store.Update(func(st *state.State) {
						st.Sidecar.Open = false
					})
				})
			})
	})
}

func (p *Panel) renderOpenTabPill(
	pal theme.Palette,
	snap panelSnapshot,
	openTabs []state.SidecarTab,
	tabIdx int,
	meta sidecarTabMeta,
	active bool,
	badge int,
	accentBadge bool,
	c *ui.Context,
) {
	bg := s.Transparent
	border := s.Transparent
	textCol := pal.Muted
	weight := 500
	if active {
		bg = pal.CardBg
		border = pal.BorderStrong
		textCol = pal.Ink
		weight = 620
	}

	tabContextMenu := func(m *ui.Menu) {
		applySidecarMenuStyle(m, pal)
		if fp, isFile := SidecarFilePath(meta.Tab); isFile {
			fullPath := resolveFullPath(snap.workspace, fp)
			m.Item("在文件树中定位").OnClick(func() {
				p.revealFileInTree(snap, fp)
			})
			m.Item("引用到对话").OnClick(func() {
				p.quoteFilePathToComposer(snap, fullPath)
			})
			m.Item("复制路径").OnClick(func() {
				writeClipboard(c, fullPath)
				p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
			})
			m.Item("用系统默认应用打开").OnClick(func() {
				p.openFileViaSystemAPI(snap, fullPath, "open")
			})
			m.Separator()
		}
		m.Item("关闭标签页").OnClick(func() {
			p.CloseTab(meta.Tab)
		})
		m.Item("关闭其他标签页").Disabled(len(openTabs) <= 1).OnClick(func() {
			p.CloseOtherTabs(meta.Tab)
		})
		m.Item("关闭左侧标签页").Disabled(tabIdx <= 0).OnClick(func() {
			p.CloseTabsBefore(meta.Tab)
		})
		m.Item("关闭右侧标签页").Disabled(tabIdx < 0 || tabIdx >= len(openTabs)-1).OnClick(func() {
			p.CloseTabsAfter(meta.Tab)
		})
		m.Separator()
		m.Item("关闭全部标签页").Danger().OnClick(func() {
			p.CloseAllTabs()
		})
	}

	pillStyle := []s.Attr{
		s.Height(30), s.Radius(7),
		s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
		s.Overflow(s.Clip), s.NoShrink(true),
	}
	if !active {
		pillStyle = append(pillStyle, s.Hover(s.Background(pal.CardHover), s.BorderColor(pal.Border)))
	}

	pill := ui.Column().
		Key("sidecar-open-tab-" + string(meta.Tab)).
		Style(pillStyle...).
		PopoverMenu(tabContextMenu)
	if active {
		pill.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}

	pill.Children(func() {
		if active {
			ui.Box().
				Style(s.Width(s.Fill), s.Height(2), s.Background(pal.Blue), s.NoShrink(true))
		}
		ui.Row().
			Style(s.Grow(1), s.Padding(0, 5, 0, 7), s.Gap(4), s.Align(s.Center)).
			Children(func() {
				// Main clickable tab selector
				sel := ui.Row().
					Key("sidecar-tab-"+string(meta.Tab)).
					Style(s.Height(24), s.Gap(5), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true)).
					Role(ui.RoleTab).
					Label(meta.Title).
					PopoverMenu(tabContextMenu)
				if meta.Tooltip != "" {
					sel.Tooltip(meta.Tooltip)
				}
				sel.Children(func() {
					if bmp := theme.UIIconBitmap(meta.SkeuoIcon); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(s.Width(14), s.Height(14), s.NoShrink(true))
					} else if svg := theme.Icon(meta.FallbackSVG); svg != nil {
						icCol := pal.Muted
						if active {
							if _, isFile := SidecarFilePath(meta.Tab); isFile {
								icCol = pal.Ink
							} else {
								icCol = pal.Orange
							}
						}
						ui.Icon(svg).Style(s.FontSize(12.5), s.TextColor(icCol))
					}

					ui.Text(meta.Title).
						Style(s.FontSize(12), s.FontWeight(s.Weight(weight)), s.TextColor(textCol), s.NoWrap(true))

					if _, isFile := SidecarFilePath(meta.Tab); isFile {
						tabForDirty := meta.Tab
						ui.Show(func() bool {
							return p.isFileTabDirtyReactive(tabForDirty)
						}, func() {
							ui.Box().
								Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(pal.Orange), s.NoShrink(true))
						})
					}
					if badge > 0 {
						badgeBg := pal.SelectedBg
						badgeInk := pal.Muted
						if accentBadge {
							badgeBg = pal.OrangeSoft
							badgeInk = pal.Orange
						}
						ui.Box().
							Style(s.Padding(0.5, 4), s.Radius(99), s.Background(badgeBg)).
							Children(func() {
								ui.Textf("%d", badge).
									Style(s.Font("monospace"), s.FontSize(10), s.FontWeight(650), s.TextColor(badgeInk), s.NoWrap(true))
							})
					}
				})
				sel.OnClick(func() {
					p.OpenTab(meta.Tab)
				})

				// Close single tab "×" button
				closeBtn := ui.ButtonBase().
					Key("sidecar-tab-close-"+string(meta.Tab)).
					Style(
						s.Width(16), s.Height(16), s.Radius(4),
						s.Align(s.Center), s.Justify(s.Center),
						s.Hover(s.Background(pal.SelectedBg)),
						s.Cursor(s.CursorPointer), s.NoShrink(true),
					).
					Label("关闭标签·" + meta.Title).
					Tooltip("关闭 " + meta.Title)

				closeBtn.Children(func() {
					if svg := theme.Icon("x"); svg != nil {
						ui.Icon(svg).Style(s.FontSize(10), s.TextColor(pal.Subtle))
					}
				})
				closeBtn.OnClick(func() {
					p.CloseTab(meta.Tab)
				})
			})
	})
}

func (p *Panel) renderErrorBannerReactive() {
	hasErrMemo := ui.NewMemo(func() bool {
		return p.trackedSidecar().Error != ""
	})
	ui.Show(hasErrMemo, func() {
		ui.Dynamic(func() {
			errMsg := p.trackedSidecar().Error
			if errMsg == "" {
				return
			}
			pal := theme.For(p.store.DarkSig().Get())
			p.renderErrorBanner(pal, errMsg)
		})
	})
}

func (p *Panel) renderErrorBanner(pal theme.Palette, errMsg string) {
	ui.Row().
		Key("sidecar-error-banner").
		Style(s.Width(s.Fill), s.Padding(6, 10), s.Gap(6), s.Align(s.Center), s.Background(pal.RedSoft), s.BorderColor(pal.Red.Alpha(0.35)), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if svg := theme.Icon("alert-triangle"); svg != nil {
				ui.Icon(svg).Style(s.FontSize(13), s.TextColor(pal.Red))
			}
			ui.Text(errMsg).Style(s.FontSize(12), s.TextColor(pal.Red), s.Grow(1), s.Ellipsis("…"))
			dismiss := ui.Box().
				Style(s.Padding(2, 4), s.Radius(4), s.Cursor(s.CursorPointer)).
				Label("关闭错误提示").
				Children(func() {
					if svg := theme.Icon("x"); svg != nil {
						ui.Icon(svg).Style(s.FontSize(11), s.TextColor(pal.Red))
					}
				})
			dismiss.OnClick(func() {
				p.store.Update(func(st *state.State) {
					st.Sidecar.Error = ""
				})
			})
		})
}

func iconKeycap(pal theme.Palette, iconName, label, tooltip string, active bool) ui.Element {
	return iconKeycapSized(pal, iconName, label, tooltip, active, 28)
}

func iconKeycapSized(pal theme.Palette, iconName, label, tooltip string, active bool, size float32) ui.Element {
	bg := pal.CardBg
	border := pal.Border
	ink := pal.Muted
	if active {
		bg = pal.CardActive
		border = pal.Orange
		ink = pal.Orange
	}
	attrs := []s.Attr{
		s.Width(size), s.Height(size),
		s.Align(s.Center), s.Justify(s.Center), s.Radius(7),
		s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
		s.Cursor(s.CursorPointer), s.NoShrink(true),
	}
	if !active {
		attrs = append(attrs, s.Hover(s.Background(pal.CardHover)))
	}
	btn := ui.Box().
		Style(attrs...).
		Role(ui.RoleButton).
		Label(label)

	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	iconSz := float32(13.5)
	if size < 26 {
		iconSz = 12.5
	}
	btn.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(svg).Style(s.FontSize(iconSz), s.TextColor(ink))
		}
	})
	return btn
}

func compactKeycap(pal theme.Palette, iconName, text, tooltip string, active bool) ui.Element {
	bg := pal.CardBg
	border := pal.Border
	ink := pal.Muted
	if active {
		bg = pal.OrangeSoft
		border = pal.Orange
		ink = pal.Orange
	}
	attrs := []s.Attr{
		s.Height(24), s.Padding(0, 7), s.Gap(4),
		s.Align(s.Center), s.Radius(6),
		s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
		s.Cursor(s.CursorPointer), s.NoShrink(true),
	}
	if !active {
		attrs = append(attrs, s.Hover(s.Background(pal.CardHover)))
	}
	btn := ui.Row().
		Style(attrs...).
		Role(ui.RoleButton).
		Label(text)

	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	btn.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(svg).Style(s.FontSize(12), s.TextColor(ink))
			}
		}
		if text != "" {
			ui.Text(text).Style(s.FontSize(11.5), s.FontWeight(550), s.TextColor(ink), s.NoWrap(true))
		}
	})
	return btn
}

func (p *Panel) canFetch() bool {
	if p.client == nil {
		return false
	}
	base, _ := p.client.Endpoint()
	return base != "" || runtime.GOOS == "js"
}

func (p *Panel) maybeAutoLoad(snap panelSnapshot) {
	if !p.canFetch() {
		return
	}
	scopeID := snap.sessionKey + "|" + snap.workspace

	p.mu.Lock()
	switchedFromPrev := p.lastSessionKey != "" || p.lastWorkspace != ""
	sessionChanged := p.lastSessionKey != snap.sessionKey || p.lastWorkspace != snap.workspace
	if sessionChanged {
		p.lastSessionKey = snap.sessionKey
		p.lastWorkspace = snap.workspace
		p.loadedFilesFor = ""
		p.loadedChangesFor = ""
		p.loadedBBFor = ""
		p.bastionLoadedFor = ""
		p.searchActive = false
		p.searchResults = nil
		p.searchQuerySent = ""
		p.contentSearchLoading = false
		p.contentSearchQuery = ""
		p.contentSearchResults = nil
		p.fileMutating = false
		p.fileContentCache = make(map[string]string)
		p.fileMtimeCache = make(map[string]int64)
		p.fileLoadingMap = make(map[string]bool)
		p.fileRequested = make(map[string]bool)
		p.gitFileMetaMap = make(map[string]gitFileMeta)
		p.worktreesLoadedFor = ""
		p.worktreesErr = ""
		p.worktreesData = api.GitWorktreesResponse{}
		p.imageCache = make(map[string]*sidecarImageEntry)
		p.imageLoadingMap = make(map[string]bool)
		p.imageRequested = make(map[string]bool)
		p.imageRotMap = make(map[string]int)
		p.sheetCache = make(map[string]*sidecarSheetEntry)
		p.sheetLoadingMap = make(map[string]bool)
		p.sheetRequested = make(map[string]bool)
		p.sheetForceWebView = make(map[string]bool)
		p.officePreviewMode = make(map[string]string)
		if switchedFromPrev {
			p.previewSpec = plugins_host.ViewerSpec{}
			p.hasPreviewSpec = false
			p.previewShowHTMLSrc = false
			p.lastAutoPreviewPath = ""
			p.inlinePreviewKind = ""
			p.inlinePreviewTitle = ""
			p.inlinePreviewCode = ""
			p.inlinePreviewShowSrc = false
			p.dbxPendingSQLTitle = ""
			p.dbxPendingSQLText = ""
			p.dbxNeedInject = false
			p.dbxInjectGen++
			p.dbxInjectStatus = ""
			p.dbxInjectErr = ""
			p.pendingLineJumps = make(map[string]fileLineTarget)
		}
	}
	var needFilePath string
	var needImagePath string
	var canonicalizeTabFrom, canonicalizeTabTo string
	if fp, isFile := SidecarFilePath(snap.tab); isFile {
		canonFP := canonicalSidecarFilePath(snap.workspace, fp)
		if canonFP != "" && canonFP != fp {
			canonicalizeTabFrom = fp
			canonicalizeTabTo = canonFP
			fp = canonFP
		}
		if isImageFile(fp) {
			if _, hasImg := p.imageCache[fp]; !hasImg && !p.imageRequested[fp] {
				p.imageRequested[fp] = true
				needImagePath = fp
			}
		} else if !isKnownBinaryFile(fp) && !(isNativeSheetFile(fp) && !p.isSheetWebViewForced(fp)) {
			_, hasCached := p.fileContentCache[fp]
			hasStoreSeed := snap.sidecar.SelectedFilePath == fp && snap.sidecar.SelectedFileContent != ""
			if !hasCached && !hasStoreSeed && !p.fileRequested[fp] {
				p.fileRequested[fp] = true
				needFilePath = fp
			}
		}
	}
	needFiles := snap.tab == state.SidecarFiles && p.loadedFilesFor != scopeID && (sessionChanged || len(snap.sidecar.FileTree.Items) == 0)
	needChanges := snap.tab == state.SidecarChanges && p.loadedChangesFor != scopeID && (sessionChanged || snap.sidecar.SelectedDiffPath == "" || (len(snap.sidecar.GitStatus.Files) == 0 && snap.sidecar.GitStatus.EffectiveBranch() == ""))
	bbNS := p.blackboardNamespace(snap)
	bbKey := scopeID + "|" + bbNS
	needBB := snap.tab == state.SidecarBlackboard && p.loadedBBFor != bbKey && (sessionChanged || len(snap.sidecar.Blackboard) == 0)

	if needFiles {
		p.loadedFilesFor = scopeID
	}
	if needChanges {
		p.loadedChangesFor = scopeID
	}
	if needBB {
		p.loadedBBFor = bbKey
	}
	p.mu.Unlock()

	if sessionChanged {
		p.fileQuerySig().Set("")
		p.lastFileQuery = ""
		p.fileSearchMode = ""
		p.selectedTreePath = ""
		p.allDirsExpanded = false
		p.newFileOpenSig().Set(false)
		p.newFilePathSig().Set("")
		p.fileModalOpenSig().Set(false)
		p.fileModalKind = ""
		p.changesCollapsed = false
	}

	if canonicalizeTabFrom != "" && canonicalizeTabTo != "" {
		oldTab := SidecarFileTab(canonicalizeTabFrom)
		newTab := SidecarFileTab(canonicalizeTabTo)
		p.store.Update(func(st *state.State) {
			seenNew := false
			next := make([]state.SidecarTab, 0, len(st.Sidecar.OpenTabs))
			for _, t := range st.Sidecar.OpenTabs {
				if t == oldTab {
					t = newTab
				}
				if t == newTab {
					if seenNew {
						continue
					}
					seenNew = true
				}
				next = append(next, t)
			}
			st.Sidecar.OpenTabs = next
			if st.Sidecar.Tab == oldTab {
				st.Sidecar.Tab = newTab
			}
			if st.Sidecar.SelectedFilePath == canonicalizeTabFrom {
				st.Sidecar.SelectedFilePath = canonicalizeTabTo
			}
		})
	}

	if needImagePath != "" {
		p.fetchImageFile(snap, needImagePath)
	}
	if needFilePath != "" {
		p.fetchFileContent(snap, needFilePath)
	}
	if needFiles {
		p.fetchFileTree(snap)
		if len(snap.sidecar.GitStatus.Files) == 0 && snap.sidecar.GitStatus.EffectiveBranch() == "" {
			p.fetchGitStatusSilent(snap)
		}
	}
	if needChanges {
		p.fetchGitStatus(snap, false)
	}
	if needBB {
		p.fetchBlackboard(snap.sessionKey, bbNS)
	}
}

func (p *Panel) refreshTab(snap panelSnapshot, tab state.SidecarTab) {
	scopeID := snap.sessionKey + "|" + snap.workspace
	if fp, isFile := SidecarFilePath(tab); isFile {
		if isImageFile(fp) {
			p.mu.Lock()
			delete(p.imageCache, fp)
			delete(p.imageRequested, fp)
			p.mu.Unlock()
			p.fetchImageFile(snap, fp)
			return
		}
		if isNativeSheetFile(fp) && !p.isSheetWebViewForced(fp) {
			p.reloadSheetPreview(snap, fp)
			return
		}
		if isKnownBinaryFile(fp) {
			return
		}
		if !p.canFetch() {
			return
		}
		if doc := p.fileDocs[fp]; doc != nil {
			doc.forceReload = true
		}
		p.codeForceReload = true
		p.fetchFileContent(snap, fp)
		return
	}
	switch tab {
	case state.SidecarFiles:
		if !p.canFetch() {
			return
		}
		p.mu.Lock()
		p.loadedFilesFor = scopeID
		p.mu.Unlock()
		p.fetchFileTree(snap)
	case state.SidecarChanges:
		if !p.canFetch() {
			return
		}
		p.mu.Lock()
		p.loadedChangesFor = scopeID
		p.mu.Unlock()
		p.fetchGitStatus(snap, true)
		if snap.sidecar.SelectedDiffPath != "" {
			p.fetchGitDiff(snap, snap.sidecar.SelectedDiffPath)
		}
	case state.SidecarBlackboard:
		if !p.canFetch() {
			return
		}
		ns := p.blackboardNamespace(snap)
		p.mu.Lock()
		p.loadedBBFor = scopeID + "|" + ns
		p.mu.Unlock()
		p.fetchBlackboard(snap.sessionKey, ns)
	case state.SidecarPreview:
		selPath := strings.TrimSpace(snap.sidecar.SelectedFilePath)
		if selPath != "" && p.effectiveOfficeMode(selPath) == officeModeEmbed {
			p.mu.Lock()
			oh := p.officeHost
			p.mu.Unlock()
			if oh != nil && oh.Supported() {
				oh.Reload()
			}
			p.localRev().Notify()
			return
		}
		if selPath != "" && isNativeSheetFile(selPath) && p.effectiveOfficeMode(selPath) == officeModeSheet {
			p.reloadSheetPreview(snap, selPath)
			return
		}
		if h := p.getPluginHost(); h != nil && h.WebHost() != nil && h.WebHost().Supported() {
			_ = h.WebHost().Reload()
		}
		p.localRev().Notify()
	case SidecarDBX, state.SidecarWebAI:
		if h := p.getPluginHost(); h != nil && h.WebHost() != nil && h.WebHost().Supported() {
			_ = h.WebHost().Reload()
		}
		p.localRev().Notify()
	case state.SidecarTerminal:
		p.refreshTerminalTab(snap)
	}
}

// editorTheme returns a cached Braun ET66 *editor.Theme matched to the current palette.
func (p *Panel) editorTheme(pal theme.Palette) *editor.Theme {
	if pal.Dark {
		if p.editorThemeDark == nil {
			ct := editor.DefaultTheme(theme.UITheme(true))
			ct.Background = pal.CodeBg
			ct.Text = pal.Ink
			ct.LineNumber = pal.Subtle
			ct.ActiveLineNumber = pal.Ink
			ct.Cursor = pal.Orange
			ct.Added = pal.Emerald
			ct.Deleted = pal.Red
			ct.Modified = pal.Blue
			p.editorThemeDark = ct
		}
		return p.editorThemeDark
	}
	if p.editorThemeLight == nil {
		ct := editor.DefaultTheme(theme.UITheme(false))
		ct.Background = pal.CardBg
		ct.Text = pal.Ink
		ct.LineNumber = pal.Subtle
		ct.ActiveLineNumber = pal.Ink
		ct.Cursor = pal.Orange
		ct.Added = pal.Emerald
		ct.Deleted = pal.Red
		ct.Modified = pal.Blue
		p.editorThemeLight = ct
	}
	return p.editorThemeLight
}

func (p *Panel) setLoading(loading bool, errMsg string) {
	p.store.Update(func(st *state.State) {
		st.Sidecar.Loading = loading
		if errMsg != "" {
			st.Sidecar.Error = errMsg
		} else if loading {
			st.Sidecar.Error = ""
		}
	})
}

func (p *Panel) openInDefaultApp(fullPath string) {
	p.openInDefaultAppForSnap(panelSnapshot{}, fullPath)
}

func (p *Panel) openInDefaultAppForSnap(snap panelSnapshot, fullPath string) {
	fullPath = strings.TrimSpace(fullPath)
	if fullPath == "" {
		return
	}
	// If custom test hook is installed, invoke it directly for deterministic tests.
	if p.openPathFn != nil {
		if err := p.openPathFn(fullPath); err != nil {
			p.store.PushToast("无法打开文件: "+err.Error(), state.ToastWarning, 3*time.Second)
		}
		return
	}
	// On Windows, translate WSL /mnt/<drive> and Linux POSIX paths into Windows paths;
	// for SSH remote files, stage bytes into local %TEMP% before launching desktop apps.
	if runtime.GOOS == "windows" || bridge.IsSSHConnection(snap.connectionID) {
		isRemote := bridge.IsSSHConnection(snap.connectionID)
		winPath := ""
		if runtime.GOOS == "windows" {
			winPath, isRemote = bridge.ResolveWindowsOpenPath(fullPath, snap.connectionID, "")
		}
		if isRemote {
			if !p.canFetch() {
				p.store.PushToast("远端文件需连接服务后才能在本机应用打开", state.ToastWarning, 3*time.Second)
				return
			}
			p.store.PushToast("正在下载并在本机应用打开 "+pathBase(fullPath)+"…", state.ToastInfo, 2500*time.Millisecond)
			go func() {
				ctx, cancel := fetchCtx()
				defer cancel()
				raw, _, err := p.client.ReadFileBytes(ctx, fullPath, snap.sessionID, snap.connectionID, 64*1024*1024)
				if err != nil {
					p.store.PushToast("下载文件失败: "+err.Error(), state.ToastWarning, 3500*time.Millisecond)
					return
				}
				staged, err := bridge.StageOfficePreviewTempFile(fullPath+"|"+snap.connectionID, fullPath, raw)
				if err != nil {
					p.store.PushToast("暂存本地文件失败: "+err.Error(), state.ToastWarning, 3500*time.Millisecond)
					return
				}
				if err := defaultOpenPathWithConn(staged, ""); err != nil {
					p.store.PushToast("无法打开文件: "+err.Error(), state.ToastWarning, 3500*time.Millisecond)
				}
			}()
			return
		}
		if winPath != "" {
			fullPath = winPath
		}
	}
	if err := defaultOpenPathWithConn(fullPath, snap.connectionID); err != nil {
		p.store.PushToast("无法打开文件: "+err.Error(), state.ToastWarning, 3*time.Second)
	}
}

func defaultOpenPath(fullPath string) (err error) {
	return defaultOpenPathWithConn(fullPath, "")
}

func defaultOpenPathWithConn(fullPath, connectionID string) (err error) {
	if runtime.GOOS == "js" {
		return fmt.Errorf("浏览器模式不支持直接打开本地路径")
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return bridge.OpenPathSmart(fullPath, connectionID)
}

// canonicalSidecarFilePath normalizes workspace-relative and full file paths to one
// canonical key so Chat links and FileTree clicks share the exact same tab and edit buffer.
func canonicalSidecarFilePath(workspace, rawPath string) string {
	clean := strings.TrimSpace(rawPath)
	if clean == "" ||
		strings.HasPrefix(clean, InlinePreviewPrefix) ||
		strings.HasPrefix(clean, DBXSQLHandoffPrefix) ||
		strings.HasPrefix(clean, "/api/v1/attachments/") {
		return clean
	}
	full := resolveFullPath(workspace, clean)
	if strings.HasPrefix(full, "/") {
		return path.Clean(strings.ReplaceAll(full, `\`, "/"))
	}
	return full
}

func resolveFullPath(workspace, relOrFull string) string {
	relOrFull = strings.TrimSpace(relOrFull)
	if relOrFull == "" {
		return ""
	}
	if strings.HasPrefix(relOrFull, "/") || (len(relOrFull) >= 2 && relOrFull[1] == ':') || strings.HasPrefix(relOrFull, `\\`) {
		return relOrFull
	}
	if strings.TrimSpace(workspace) == "" {
		return relOrFull
	}
	if strings.Contains(workspace, `\`) {
		return strings.TrimRight(workspace, `\`) + `\` + strings.ReplaceAll(relOrFull, "/", `\`)
	}
	return path.Join(workspace, strings.ReplaceAll(relOrFull, `\`, "/"))
}

func displayRelPath(workspace, fullPath string) string {
	normWS := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(workspace), `\`, "/"), "/")
	normFull := strings.ReplaceAll(strings.TrimSpace(fullPath), `\`, "/")
	if normWS != "" && strings.HasPrefix(normFull, normWS+"/") {
		return strings.TrimPrefix(normFull, normWS+"/")
	}
	return normFull
}

func pathBase(p string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	norm = strings.TrimRight(norm, "/")
	if norm == "" {
		return ""
	}
	return path.Base(norm)
}

func pathDir(p string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	norm = strings.TrimRight(norm, "/")
	d := path.Dir(norm)
	if d == "." || d == "/" {
		return ""
	}
	return d
}

func fetchCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}
