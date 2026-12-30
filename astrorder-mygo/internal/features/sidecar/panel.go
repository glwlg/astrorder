// Package sidecar implements the resizable right-hand Files / Changes / Blackboard /
// Heavy Preview / Terminal inspector panel for the Astrorder MyGo workbench.
package sidecar

import (
	"context"
	"fmt"
	"path"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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
	blackboardSeq    atomic.Uint64
	bastionSeq       atomic.Uint64
	codeSaveShortcut atomic.Bool
	codeFindShortcut atomic.Bool
	codeGotoShortcut atomic.Bool

	// Async loading & shared plugin/terminal state (protected by mu).
	mu               sync.Mutex
	lastSessionKey   string
	lastWorkspace    string
	loadedFilesFor   string
	loadedChangesFor string
	loadedBBFor      string
	fileLoading      bool
	codeSaving       bool
	codeHasSavedRes  bool
	codeSavedPath    string
	codeSavedContent string
	diffLoading      bool
	searchLoading        bool
	searchQuerySent      string
	searchResults        []api.FileTreeEntry
	searchActive         bool
	contentSearchLoading bool
	contentSearchQuery   string
	contentSearchResults []fileContentMatch
	fileMutating         bool
	dirLoading           map[string]bool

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
	termCmdInput      string

	// Platform-specific native terminal state (terminal_desktop.go / terminal_other.go).
	termState platformTerminalState

	// Files tab & per-file independent viewer tabs UI state (main thread + mu-protected cache).
	fileQuery            string
	lastFileQuery        string
	fileSearchMode       string // "name" | "content"
	hideHiddenFiles      bool
	openFileTreeMenuPath string
	selectedTreePath     string
	allDirsExpanded      bool
	newFileOpen          bool
	newFilePath          string
	fileModalKind        string // "" | "new-file" | "new-dir" | "rename" | "delete"
	fileModalOpen        bool
	fileModalParentDir   string
	fileModalTarget      api.FileTreeEntry
	fileModalInput       string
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
	imageStageHandles    map[string]*ui.Handle

	// Changes tab UI state (main thread).
	changesCollapsed bool
	diffLayout       editor.DiffLayout
	diffWrap         bool
	diffState        *editor.DiffState
	diffRawFallback  *editor.State
	diffPath         string
	diffRaw          string
	diffKind         diffViewKind
	diffMetaNote     string
	diffHunkCount    int

	// Blackboard tab UI state (main thread).
	bbScope string // "session" | "global"
	mdOpts  markdown.Options

	// Cached Braun editor themes.
	editorThemeLight *editor.Theme
	editorThemeDark  *editor.Theme
}

// New constructs a Sidecar Panel bound to store and client.
func New(store *state.Store, client *api.Client) *Panel {
	return &Panel{
		store:              store,
		client:             client,
		openPathFn:         defaultOpenPath,
		pickUploadFilesFn:  defaultPickUploadFiles,
		saveDownloadFileFn: defaultSaveDownloadFile,
		expandedDirs:       make(map[string]bool),
		dirLoading:         make(map[string]bool),
		codeFontSize:       12.5,
		codeLineNumbers:    editor.LineNumbersOn,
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
		imageStageHandles:  make(map[string]*ui.Handle),
		sheetCache:         make(map[string]*sidecarSheetEntry),
		sheetLoadingMap:    make(map[string]bool),
		sheetRequested:     make(map[string]bool),
		sheetForceWebView:  make(map[string]bool),
		sheetStates:        make(map[string]*sheetViewState),
		officePreviewMode:  make(map[string]string),
		diffLayout:         editor.DiffUnified,
		bbScope:            "session",
	}
}

// SetViewportSplitBounds supplies the live Chat+Sidecar split width and dynamic
// maximum Sidecar width computed by Workbench from the real window dimensions so
// users can drag Sidecar flexibly up to ~80% of the workspace while keeping Chat usable.
func (p *Panel) SetViewportSplitBounds(splitW, maxW float32) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.viewportSplitW = splitW
	p.viewportMaxW = maxW
	p.mu.Unlock()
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

// View builds the resizable right Sidecar panel into c.
// Renders nothing (0px layout impact) when store.Sidecar.Open is false,
// immediately releasing any active embedded WebView2 preview.
func (p *Panel) View(c *ui.Context) {
	if p == nil || p.store == nil {
		return
	}
	snap := p.snapshot()
	if !snap.open {
		p.releasePreviewIfActive()
		p.releaseOfficePreviewIfActive()
		return
	}
	if !isWebEmbeddedTab(snap.tab) {
		p.releasePreviewIfActive()
		p.releaseOfficePreviewIfActive()
	}

	pal := theme.For(snap.dark)
	svc := c.Services()
	winW, _ := c.Size()
	splitW, maxW := p.effectiveSplitLimits(winW)
	if snap.width > maxW {
		snap.width = maxW
	}
	if snap.width < theme.SidecarMinWidth {
		snap.width = theme.SidecarMinWidth
	}

	// Synchronize session/workspace changes and trigger initial tab fetches if needed.
	p.maybeAutoLoad(snap, svc)

	ui.Row(c).
		Key("sidecar-root").
		Width(snap.width).
		FillHeight().
		Shrink(0).
		Background(pal.SidebarBg).
		Clip().
		Children(func() {
			// Draggable left splitter handle for resizing the right Sidecar panel.
			p.renderSplitter(c, pal, snap.width, maxW, splitW)

			// Main sidecar vertical chassis.
			ui.Column(c).
				Grow(1).
				FillHeight().
				MinWidth(0).
				Background(pal.SidebarBg).
				Children(func() {
					p.renderHeader(c, pal, snap, svc, maxW, splitW)
					// Sync latest Sidecar tab/open state in case a header tab click or close mutated store this frame.
					p.store.Read(func(st *state.State) {
						snap.open = st.Sidecar.Open
						snap.tab = st.Sidecar.Tab
						snap.sidecar.Error = st.Sidecar.Error
					})
					if !snap.open {
						return
					}
					if snap.sidecar.Error != "" {
						p.renderErrorBanner(c, pal, snap.sidecar.Error)
					}
					switch {
					case snap.tab == state.SidecarWelcome:
						p.renderWelcomeMenu(c, pal, snap)
					case snap.tab == SidecarDBX:
						p.renderDBXTab(c, pal, snap, svc)
					case IsDevPluginTab(snap.tab):
						p.renderDevPluginTab(c, pal, snap)
					case snap.tab == state.SidecarChanges:
						p.renderChangesTab(c, pal, snap, svc)
					case snap.tab == state.SidecarBlackboard:
						p.renderBlackboardTab(c, pal, snap, svc)
					case snap.tab == state.SidecarPreview:
						p.renderPreviewTab(c, pal, snap, svc)
					case snap.tab == state.SidecarTerminal:
						p.renderTerminalTab(c, pal, snap, svc)
					default:
						if fp, isFile := SidecarFilePath(snap.tab); isFile {
							p.renderFileViewerTab(c, pal, snap, fp, svc)
						} else {
							p.renderFilesTab(c, pal, snap, svc)
						}
					}
				})
		})

	// Inline Braun modals (New File, New Folder, Rename, Delete) rendered via ui.DialogBase.
	p.renderFileModals(c, pal, svc)
}

func (p *Panel) renderSplitter(c *ui.Context, pal theme.Palette, curWidth, maxW, splitW float32) {
	splitter := ui.Box(c).
		Key("sidecar-splitter").
		Width(8).
		FillHeight().
		Shrink(0).
		Cursor(ui.CursorResizeColumn).
		Label("调整侧边栏宽度")

	dx, _, dragging := splitter.Dragged()
	if dragging && dx != 0 {
		next := curWidth - dx
		if next < theme.SidecarMinWidth {
			next = theme.SidecarMinWidth
		}
		if next > maxW {
			next = maxW
		}
		p.store.SetSidecarWidth(next)
	}
	if splitter.DoubleClicked() {
		p.toggleSidecarWideSplit(curWidth, maxW, splitW)
	}

	active := dragging || splitter.Hovered()
	splitter.Draw(func(painter *ui.Painter, r ui.Rect) {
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

func (p *Panel) renderHeader(c *ui.Context, pal theme.Palette, snap panelSnapshot, svc ui.Services, maxW, splitW float32) {
	openTabs := effectiveOpenTabs(snap)
	changedCount := len(snap.sidecar.GitStatus.Files)
	if changedCount == 0 && snap.sidecar.GitStatus.ChangedFiles > 0 {
		changedCount = snap.sidecar.GitStatus.ChangedFiles
	}

	ui.Row(c).
		Key("sidecar-header").
		Height(40).
		FillWidth().
		Padding(0, 8).
		Gap(5).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Background(pal.SidebarBg).
		Shrink(0).
		Children(func() {
			// Dynamic open tabs (horizontally scrollable) + pinned "+" button right beside them.
			ui.Row(c).
				Key("sidecar-tabs-left").
				Grow(1).
				MinWidth(0).
				Height(32).
				Gap(4).
				AlignItems(ui.Center).
				Children(func() {
					if len(openTabs) > 0 {
						ui.ScrollHorizontal(c).
							Key("sidecar-tabs-scroll").
							Scrollbars(false).
							Shrink(1).
							MinWidth(0).
							Height(32).
							Children(func() {
								ui.Row(c).
									Height(32).
									Gap(4).
									AlignItems(ui.Center).
									Children(func() {
										for idx, tab := range openTabs {
											meta := p.tabDisplayMeta(tab, snap)
											badge := 0
											accentBadge := false
											if tab == state.SidecarChanges && changedCount > 0 {
												badge = changedCount
												accentBadge = true
											}
											dirty := p.isFileTabDirty(tab)
											p.renderOpenTabPill(c, pal, snap, openTabs, idx, meta, snap.tab == tab, dirty, badge, accentBadge, svc)
										}
									})
							})
					}

					// "+" New panel button — always visible right next to open tabs (far left when 0 tabs).
					onWelcome := snap.tab == state.SidecarWelcome
					plusBg := ui.Color{}
					plusBorder := ui.Transparent
					plusInk := pal.Muted
					if onWelcome && len(openTabs) > 0 {
						plusBg = pal.CardBg
						plusBorder = pal.BorderStrong
						plusInk = pal.Orange
					}
					plusBtn := ui.ButtonBase(c).
						Key("sidecar-new-tab-btn").
						Size(26, 26).
						Radius(6).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Background(plusBg).
						Border(1, plusBorder).
						Cursor(ui.CursorPointer).
						Label("新建面板").
						Tooltip("新建面板 / 工作台启动页").
						Shrink(0)
					if plusBtn.Hovered() && !onWelcome {
						plusBtn.Background(pal.CardHover).Border(1, pal.Border)
						plusInk = pal.Ink
					}
					plusBtn.Children(func() {
						if svg := theme.Icon("plus"); svg != nil {
							ui.Icon(c, svg).FontSize(13.5).TextColor(plusInk)
						} else {
							ui.Text(c, "+").FontSize(15).FontWeight(600).TextColor(plusInk).NoWrap()
						}
					})
					if plusBtn.Clicked() {
						p.ShowWelcome()
					}

					// Open tabs & recently closed files quick switcher dropdown
					if len(openTabs) > 1 || len(p.recentClosedFiles) > 0 {
						listBtn := ui.ButtonBase(c).
							Key("sidecar-tabs-switcher-btn").
							Size(22, 26).
							Radius(6).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("标签页列表").
							Tooltip("切换已打开标签页或重新打开最近关闭的文件").
							Shrink(0)
						listInk := pal.Muted
						if listBtn.Hovered() {
							listBtn.Background(pal.CardHover).Border(1, pal.Border)
							listInk = pal.Ink
						} else {
							listBtn.Border(1, ui.Transparent)
						}
						listBtn.Children(func() {
							if svg := theme.Icon("chevron-down"); svg != nil {
								ui.Icon(c, svg).FontSize(12).TextColor(listInk)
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
								if m.Item(title).Checked(snap.tab == tabItem).Chosen() {
									p.OpenTab(tabItem)
								}
							}
							if len(p.recentClosedFiles) > 0 {
								m.Separator()
								m.Submenu("最近关闭的文件", func(sub *ui.Menu) {
									for _, recent := range append([]string(nil), p.recentClosedFiles...) {
										rp := recent
										if sub.Item(pathBase(rp)).Subtitle(displayRelPath(snap.workspace, rp)).Chosen() {
											p.OpenFile(rp)
										}
									}
									sub.Separator()
									if sub.Item("清空历史记录").Chosen() {
										p.recentClosedFiles = nil
									}
								})
							}
							if len(openTabs) > 0 {
								m.Separator()
								if m.Item("关闭全部标签页").Danger().Chosen() {
									p.CloseAllTabs()
								}
							}
						}, sidecarPopoverMenuButtonOptions(pal))
					}
				})

			// Context-aware preview utility icons integrated directly into the single 40px header
			// (zero extra stacked toolbars for HTML, Excel WebView escalation, DOCX/PPTX/PDF, or inline previews!).
			if snap.tab == state.SidecarPreview {
				p.renderPreviewHeaderActions(c, pal, snap, svc)
			}

			// Loading indicator or Refresh button (when a non-file content tab is active;
			// dedicated file tabs expose their own reload button in the file toolbar).
			if snap.tab != state.SidecarWelcome {
				if snap.sidecar.Loading {
					theme.LiveSpinner(c, pal, 14)
				}
				_, isFileTab := SidecarFilePath(snap.tab)
				if !isFileTab && (!IsDevPluginTab(snap.tab) || snap.tab == SidecarDBX) {
					refreshBtn := iconKeycapSized(c, pal, "refresh", "刷新", "刷新当前标签页", false, 26)
					if refreshBtn.Clicked() {
						p.refreshTab(snap, snap.tab, svc)
					}
				}
			}

			// Wide / Balanced split toggle button when viewport allows expanding Sidecar.
			if maxW >= theme.SidecarDefaultWidth+100 {
				isWide := p.isSidecarWide(snap.width, maxW, splitW)
				wideTip := "展开宽屏视图（双击分割线也可切换）"
				if isWide {
					wideTip = "恢复均衡分栏宽度（双击分割线也可切换）"
				}
				wideBtn := iconKeycapSized(c, pal, "maximize", "切换侧边栏宽屏", wideTip, isWide, 26)
				if wideBtn.Clicked() {
					p.toggleSidecarWideSplit(snap.width, maxW, splitW)
				}
			}

			// Collapse Sidecar button matching SidecarHeader.tsx top-right control.
			collapseBtn := ui.ButtonBase(c).
				Key("sidecar-collapse-btn").
				Size(26, 26).
				Radius(6).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("收起工作台").
				Tooltip("收起工作台侧边栏").
				Shrink(0)
			if collapseBtn.Hovered() {
				collapseBtn.Background(pal.CardHover).Border(1, pal.Border)
			} else {
				collapseBtn.Border(1, ui.Transparent)
			}
			collapseBtn.Children(func() {
				if bmp := theme.UIIconBitmap("sidebar-collapse"); bmp != nil {
					ui.Image(c, bmp).Size(16, 16).Fit(ui.Contain)
				} else if svg := theme.Icon("panel-right-close"); svg != nil {
					ui.Icon(c, svg).FontSize(14).TextColor(pal.Muted)
				}
			})
			if collapseBtn.Clicked() {
				p.releasePreviewIfActive()
				p.releaseOfficePreviewIfActive()
				p.store.Update(func(st *state.State) {
					st.Sidecar.Open = false
				})
			}
		})
}

func (p *Panel) renderOpenTabPill(
	c *ui.Context,
	pal theme.Palette,
	snap panelSnapshot,
	openTabs []state.SidecarTab,
	tabIdx int,
	meta sidecarTabMeta,
	active bool,
	dirty bool,
	badge int,
	accentBadge bool,
	svc ui.Services,
) {
	bg := ui.Color{}
	border := ui.Transparent
	textCol := pal.Muted
	weight := 500
	if active {
		bg = pal.CardBg
		border = pal.BorderStrong
		textCol = pal.Ink
		weight = 620
	}

	tabContextMenu := func(m *ui.Menu) {
		if fp, isFile := SidecarFilePath(meta.Tab); isFile {
			fullPath := resolveFullPath(snap.workspace, fp)
			if m.Item("在文件树中定位").Chosen() {
				p.revealFileInTree(snap, fp)
			}
			if m.Item("引用到对话").Chosen() {
				p.quoteFilePathToComposer(snap, fullPath)
			}
			if m.Item("复制路径").Chosen() {
				svc.WriteClipboard(fullPath)
				p.store.PushToast("已复制路径: "+pathBase(fullPath), state.ToastSuccess, 2*time.Second)
			}
			if m.Item("用系统默认应用打开").Chosen() {
				p.openFileViaSystemAPI(snap, fullPath, "open")
			}
			m.Separator()
		}
		if m.Item("关闭标签页").Chosen() {
			p.CloseTab(meta.Tab)
		}
		if m.Item("关闭其他标签页").Disabled(len(openTabs) <= 1).Chosen() {
			p.CloseOtherTabs(meta.Tab)
		}
		if m.Item("关闭左侧标签页").Disabled(tabIdx <= 0).Chosen() {
			p.CloseTabsBefore(meta.Tab)
		}
		if m.Item("关闭右侧标签页").Disabled(tabIdx < 0 || tabIdx >= len(openTabs)-1).Chosen() {
			p.CloseTabsAfter(meta.Tab)
		}
		m.Separator()
		if m.Item("关闭全部标签页").Danger().Chosen() {
			p.CloseAllTabs()
		}
	}

	pill := ui.Column(c).
		Key("sidecar-open-tab-"+string(meta.Tab)).
		Height(30).
		Radius(7).
		Background(bg).
		Border(1, border).
		Clip().
		Shrink(0).
		PopoverMenu(tabContextMenu, sidecarPopoverMenuOptions(pal))
	if active {
		pill.ScrollIntoView()
	}
	if !active && pill.Hovered() {
		pill.Background(pal.CardHover).Border(1, pal.Border)
		textCol = pal.Ink
	}

	pill.Children(func() {
		if active {
			ui.Box(c).
				FillWidth().
				Height(2).
				Background(pal.Blue).
				Shrink(0)
		}
		ui.Row(c).
			Grow(1).
			Padding(0, 5, 0, 7).
			Gap(4).
			AlignItems(ui.Center).
			Children(func() {
				// Main clickable tab selector
				sel := ui.Row(c).
					Key("sidecar-tab-"+string(meta.Tab)).
					Height(24).
					Gap(5).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Role(ui.RoleTab).
					Label(meta.Title).
					Shrink(0).
					PopoverMenu(tabContextMenu, sidecarPopoverMenuOptions(pal))
				if meta.Tooltip != "" {
					sel.Tooltip(meta.Tooltip)
				}
				sel.Children(func() {
					if bmp := theme.UIIconBitmap(meta.SkeuoIcon); bmp != nil {
						ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Shrink(0)
					} else if svg := theme.Icon(meta.FallbackSVG); svg != nil {
						icCol := pal.Muted
						if active {
							if _, isFile := SidecarFilePath(meta.Tab); isFile {
								icCol = pal.Ink
							} else {
								icCol = pal.Orange
							}
						}
						ui.Icon(c, svg).FontSize(12.5).TextColor(icCol)
					}

					ui.Text(c, meta.Title).
						FontSize(12).
						FontWeight(weight).
						TextColor(textCol).
						NoWrap()

					if dirty {
						ui.Box(c).
							Size(6, 6).
							Radius(3).
							Background(pal.Orange).
							Shrink(0)
					}
					if badge > 0 {
						badgeBg := pal.SelectedBg
						badgeInk := pal.Muted
						if accentBadge {
							badgeBg = pal.OrangeSoft
							badgeInk = pal.Orange
						}
						ui.Box(c).
							Padding(0.5, 4).
							Radius(99).
							Background(badgeBg).
							Children(func() {
								ui.Text(c, fmt.Sprintf("%d", badge)).
									Font("monospace").
									FontSize(10).
									FontWeight(650).
									TextColor(badgeInk).
									NoWrap()
							})
					}
				})
				if sel.Clicked() {
					p.OpenTab(meta.Tab)
				}

				// Close single tab "×" button
				closeBtn := ui.ButtonBase(c).
					Key("sidecar-tab-close-"+string(meta.Tab)).
					Size(16, 16).
					Radius(4).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label("关闭标签·"+meta.Title).
					Tooltip("关闭 "+meta.Title).
					Shrink(0)
				if closeBtn.Hovered() {
					closeBtn.Background(pal.SelectedBg)
				}
				closeBtn.Children(func() {
					if svg := theme.Icon("x"); svg != nil {
						icCol := pal.Subtle
						if closeBtn.Hovered() {
							icCol = pal.Ink
						}
						ui.Icon(c, svg).FontSize(10).TextColor(icCol)
					}
				})
				if closeBtn.Clicked() {
					p.CloseTab(meta.Tab)
				}
			})
	})
}

func (p *Panel) renderErrorBanner(c *ui.Context, pal theme.Palette, errMsg string) {
	ui.Row(c).
		Key("sidecar-error-banner").
		FillWidth().
		Padding(6, 10).
		Gap(6).
		AlignItems(ui.Center).
		Background(pal.RedSoft).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Red.Alpha(0.35)).
		Shrink(0).
		Children(func() {
			if svg := theme.Icon("alert-triangle"); svg != nil {
				ui.Icon(c, svg).FontSize(13).TextColor(pal.Red)
			}
			ui.Text(c, errMsg).FontSize(12).TextColor(pal.Red).Grow(1).Ellipsis("…")
			dismiss := ui.Box(c).
				Padding(2, 4).
				Radius(4).
				Cursor(ui.CursorPointer).
				Label("关闭错误提示").
				Children(func() {
					if svg := theme.Icon("x"); svg != nil {
						ui.Icon(c, svg).FontSize(11).TextColor(pal.Red)
					}
				})
			if dismiss.Clicked() {
				p.store.Update(func(st *state.State) {
					st.Sidecar.Error = ""
				})
			}
		})
}

func iconKeycap(c *ui.Context, pal theme.Palette, iconName, label, tooltip string, active bool) ui.Element {
	return iconKeycapSized(c, pal, iconName, label, tooltip, active, 28)
}

func iconKeycapSized(c *ui.Context, pal theme.Palette, iconName, label, tooltip string, active bool, size float32) ui.Element {
	bg := pal.CardBg
	border := pal.Border
	ink := pal.Muted
	if active {
		bg = pal.CardActive
		border = pal.Orange
		ink = pal.Orange
	}
	btn := ui.Box(c).
		Size(size, size).
		Center().
		Radius(7).
		Background(bg).
		Border(1, border).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(label).
		Shrink(0)
	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	if btn.Hovered() && !active {
		btn.Background(pal.CardHover)
		ink = pal.Ink
	}
	iconSz := float32(13.5)
	if size < 26 {
		iconSz = 12.5
	}
	btn.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(c, svg).FontSize(iconSz).TextColor(ink)
		}
	})
	return btn
}

func compactKeycap(c *ui.Context, pal theme.Palette, iconName, text, tooltip string, active bool) ui.Element {
	bg := pal.CardBg
	border := pal.Border
	ink := pal.Muted
	if active {
		bg = pal.OrangeSoft
		border = pal.Orange
		ink = pal.Orange
	}
	btn := ui.Row(c).
		Height(24).
		Padding(0, 7).
		Gap(4).
		AlignItems(ui.Center).
		Radius(6).
		Background(bg).
		Border(1, border).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(text).
		Shrink(0)
	if tooltip != "" {
		btn.Tooltip(tooltip)
	}
	if btn.Hovered() && !active {
		btn.Background(pal.CardHover)
		ink = pal.Ink
	}
	btn.Children(func() {
		if iconName != "" {
			if svg := theme.Icon(iconName); svg != nil {
				ui.Icon(c, svg).FontSize(12).TextColor(ink)
			}
		}
		if text != "" {
			ui.Text(c, text).FontSize(11.5).FontWeight(550).TextColor(ink).NoWrap()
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

func (p *Panel) maybeAutoLoad(snap panelSnapshot, svc ui.Services) {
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
		p.fileLoadingMap = make(map[string]bool)
		p.fileRequested = make(map[string]bool)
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
	if sessionChanged {
		p.fileQuery = ""
		p.lastFileQuery = ""
		p.fileSearchMode = ""
		p.selectedTreePath = ""
		p.allDirsExpanded = false
		p.newFileOpen = false
		p.newFilePath = ""
		p.fileModalOpen = false
		p.fileModalKind = ""
		p.changesCollapsed = false
	}
	var needFilePath string
	var needImagePath string
	if fp, isFile := SidecarFilePath(snap.tab); isFile {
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

	if needImagePath != "" {
		p.fetchImageFile(snap, needImagePath, svc)
	}
	if needFilePath != "" {
		p.fetchFileContent(snap, needFilePath, svc)
	}
	if needFiles {
		p.fetchFileTree(snap, svc)
		if len(snap.sidecar.GitStatus.Files) == 0 && snap.sidecar.GitStatus.EffectiveBranch() == "" {
			p.fetchGitStatusSilent(snap, svc)
		}
	}
	if needChanges {
		p.fetchGitStatus(snap, false, svc)
	}
	if needBB {
		p.fetchBlackboard(snap.sessionKey, bbNS, svc)
	}
}

func (p *Panel) refreshTab(snap panelSnapshot, tab state.SidecarTab, svc ui.Services) {
	scopeID := snap.sessionKey + "|" + snap.workspace
	if fp, isFile := SidecarFilePath(tab); isFile {
		if isImageFile(fp) {
			p.mu.Lock()
			delete(p.imageCache, fp)
			delete(p.imageRequested, fp)
			p.mu.Unlock()
			p.fetchImageFile(snap, fp, svc)
			return
		}
		if isNativeSheetFile(fp) && !p.isSheetWebViewForced(fp) {
			p.reloadSheetPreview(snap, fp, svc)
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
		p.fetchFileContent(snap, fp, svc)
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
		p.fetchFileTree(snap, svc)
	case state.SidecarChanges:
		if !p.canFetch() {
			return
		}
		p.mu.Lock()
		p.loadedChangesFor = scopeID
		p.mu.Unlock()
		p.fetchGitStatus(snap, true, svc)
		if snap.sidecar.SelectedDiffPath != "" {
			p.fetchGitDiff(snap, snap.sidecar.SelectedDiffPath, svc)
		}
	case state.SidecarBlackboard:
		if !p.canFetch() {
			return
		}
		ns := p.blackboardNamespace(snap)
		p.mu.Lock()
		p.loadedBBFor = scopeID + "|" + ns
		p.mu.Unlock()
		p.fetchBlackboard(snap.sessionKey, ns, svc)
	case state.SidecarPreview:
		selPath := strings.TrimSpace(snap.sidecar.SelectedFilePath)
		if selPath != "" && p.effectiveOfficeMode(selPath) == officeModeEmbed {
			p.mu.Lock()
			oh := p.officeHost
			p.mu.Unlock()
			if oh != nil && oh.Supported() {
				oh.Reload()
			}
			svc.Invalidate()
			return
		}
		if selPath != "" && isNativeSheetFile(selPath) && p.effectiveOfficeMode(selPath) == officeModeSheet {
			p.reloadSheetPreview(snap, selPath, svc)
			return
		}
		if h := p.getPluginHost(); h != nil && h.WebHost() != nil && h.WebHost().Supported() {
			_ = h.WebHost().Reload()
		}
		svc.Invalidate()
	case SidecarDBX:
		if h := p.getPluginHost(); h != nil && h.WebHost() != nil && h.WebHost().Supported() {
			_ = h.WebHost().Reload()
		}
		svc.Invalidate()
	case state.SidecarTerminal:
		p.refreshTerminalTab(snap, svc)
	}
}

// editorTheme returns a cached Braun ET66 *editor.Theme matched to the current palette.
func (p *Panel) editorTheme(_ *ui.Context, pal theme.Palette) *editor.Theme {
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
	// for SSH remote files, stage bytes into local %TEMP% before launching desktop Office.
	if runtime.GOOS == "windows" {
		winPath, isRemote := bridge.ResolveWindowsOpenPath(fullPath, snap.connectionID, "")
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
				if err := defaultOpenPath(staged); err != nil {
					p.store.PushToast("无法打开文件: "+err.Error(), state.ToastWarning, 3500*time.Millisecond)
				}
			}()
			return
		}
		if winPath != "" {
			fullPath = winPath
		}
	}
	if err := defaultOpenPath(fullPath); err != nil {
		p.store.PushToast("无法打开文件: "+err.Error(), state.ToastWarning, 3*time.Second)
	}
}

func defaultOpenPath(fullPath string) (err error) {
	if runtime.GOOS == "js" {
		return fmt.Errorf("浏览器模式不支持直接打开本地路径")
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return bridge.OpenPathSmart(fullPath, "")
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
