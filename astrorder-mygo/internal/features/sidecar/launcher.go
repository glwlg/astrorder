package sidecar

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/features/ops"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type fileLineTarget struct {
	line    int
	endLine int
	seq     uint64
}

var (
	globalLineJumpMu  sync.Mutex
	globalLineJumpSeq atomic.Uint64
	globalLineJumps   = make(map[string]fileLineTarget)
)

func normLineJumpKey(p string) string {
	return strings.TrimSpace(strings.ReplaceAll(p, `\`, "/"))
}

// QueuePendingLineJump registers an exact line/range jump target for filePath so that
// the next Sidecar OpenFile(filePath) or file editor render scrolls directly to line..endLine
// while keeping state.SidecarState.SelectedFilePath free of "#L..." anchor suffixes.
func QueuePendingLineJump(filePath string, line, endLine int) {
	key := normLineJumpKey(filePath)
	if key == "" || line <= 0 {
		return
	}
	if endLine < line {
		endLine = line
	}
	seq := globalLineJumpSeq.Add(1)
	globalLineJumpMu.Lock()
	if len(globalLineJumps) > 64 {
		globalLineJumps = make(map[string]fileLineTarget, 8)
	}
	globalLineJumps[key] = fileLineTarget{line: line, endLine: endLine, seq: seq}
	globalLineJumpMu.Unlock()
}

func consumeGlobalPendingLineJump(filePath string) (fileLineTarget, bool) {
	key := normLineJumpKey(filePath)
	if key == "" {
		return fileLineTarget{}, false
	}
	globalLineJumpMu.Lock()
	defer globalLineJumpMu.Unlock()
	if t, ok := globalLineJumps[key]; ok {
		delete(globalLineJumps, key)
		return t, true
	}
	for k, t := range globalLineJumps {
		if strings.HasSuffix(key, "/"+strings.TrimPrefix(k, "./")) || strings.HasSuffix(k, "/"+strings.TrimPrefix(key, "./")) {
			delete(globalLineJumps, k)
			return t, true
		}
	}
	return fileLineTarget{}, false
}

const (
	// sidecarDevPluginMinWidth ensures developer plugin tabs have comfortable
	// breathing room when opened inside the Right Sidecar.
	sidecarDevPluginMinWidth float32 = 520
	// sidecarGitLabMinWidth opens GitLab CI directly in its authentic 2-pane
	// master-detail split when viewport width permits (auto-clamped to maxW).
	sidecarGitLabMinWidth float32 = 760

	// Developer plugin tabs hosted directly inside the Right Sidecar.
	SidecarBastion  state.SidecarTab = "bastion"
	SidecarColab    state.SidecarTab = "colab"
	SidecarGitLab   state.SidecarTab = "gitlab"
	SidecarSentinel state.SidecarTab = "sentinel"
	SidecarDBX      state.SidecarTab = "dbx"

	// SidecarFileTabPrefix prefixes dedicated per-file Sidecar tabs ("file:<path>")
	// matching real Astrorder where File Tree ("文件 (project)") and each opened file
	// ("AGENTS.md", "workbench.go", ...) live as independent full-height tabs.
	SidecarFileTabPrefix = "file:"
)

// SidecarFileTab returns the canonical SidecarTab identifier for an opened file path.
func SidecarFileTab(filePath string) state.SidecarTab {
	return state.SidecarTab(SidecarFileTabPrefix + strings.TrimSpace(filePath))
}

// SidecarFilePath extracts the file path from a dedicated file Sidecar tab.
func SidecarFilePath(tab state.SidecarTab) (string, bool) {
	s := string(tab)
	if !strings.HasPrefix(s, SidecarFileTabPrefix) {
		return "", false
	}
	p := strings.TrimPrefix(s, SidecarFileTabPrefix)
	if p == "" {
		return "", false
	}
	return p, true
}

type sidecarTabMeta struct {
	Tab         state.SidecarTab
	Title       string // concise tab header label
	Tooltip     string // optional full title / path tooltip
	SkeuoIcon   string // name in theme.UIIconBitmap
	FallbackSVG string // fallback in theme.Icon
}

var allSidecarTabMeta = []sidecarTabMeta{
	{Tab: state.SidecarFiles, Title: "文件", SkeuoIcon: "folder", FallbackSVG: "folder"},
	{Tab: state.SidecarChanges, Title: "变更", SkeuoIcon: "git-branch", FallbackSVG: "file-diff"},
	{Tab: state.SidecarBlackboard, Title: "黑板", SkeuoIcon: "blackboard", FallbackSVG: "blackboard"},
	{Tab: state.SidecarPreview, Title: "浏览器 / 预览", SkeuoIcon: "browser", FallbackSVG: "eye"},
	{Tab: state.SidecarWebAI, Title: "AI 网页台", SkeuoIcon: "sparkle", FallbackSVG: "sparkles"},
	{Tab: state.SidecarTerminal, Title: "终端", SkeuoIcon: "terminal", FallbackSVG: "terminal"},
	{Tab: SidecarBastion, Title: "SSH 桥接", SkeuoIcon: "xshell-bridge", FallbackSVG: "terminal"},
	{Tab: SidecarColab, Title: "Colab 算力台", SkeuoIcon: "compute", FallbackSVG: "lightning"},
	{Tab: SidecarGitLab, Title: "GitLab CI", SkeuoIcon: "git-branch", FallbackSVG: "activity"},
	{Tab: SidecarSentinel, Title: "网页哨兵", SkeuoIcon: "web-sentinel", FallbackSVG: "eye"},
	{Tab: SidecarDBX, Title: "数据库", SkeuoIcon: "database", FallbackSVG: "database"},
}

func tabMetaFor(tab state.SidecarTab) sidecarTabMeta {
	if filePath, ok := SidecarFilePath(tab); ok {
		name := pathBase(filePath)
		if name == "" {
			name = filePath
		}
		iconSVG := "code"
		switch {
		case isImageFile(filePath):
			iconSVG = "image"
		case isNativeSheetFile(filePath):
			iconSVG = "layout-dashboard"
		case isKnownBinaryFile(filePath):
			iconSVG = "package"
		case strings.EqualFold(strings.TrimPrefix(pathExt(filePath), "."), "html"),
			strings.EqualFold(strings.TrimPrefix(pathExt(filePath), "."), "htm"):
			iconSVG = "globe"
		}
		return sidecarTabMeta{
			Tab:         tab,
			Title:       truncateTabTitle(name, 22),
			Tooltip:     filePath,
			FallbackSVG: iconSVG,
		}
	}
	for _, m := range allSidecarTabMeta {
		if m.Tab == tab {
			return m
		}
	}
	return sidecarTabMeta{
		Tab:         tab,
		Title:       string(tab),
		FallbackSVG: "layers",
	}
}

func pathExt(p string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	if idx := strings.IndexAny(norm, "?#"); idx >= 0 {
		norm = norm[:idx]
	}
	dot := strings.LastIndexByte(norm, '.')
	slash := strings.LastIndexByte(norm, '/')
	if dot <= slash || dot < 0 {
		return ""
	}
	return norm[dot:]
}

func truncateTabTitle(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if maxRunes > 3 && len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return s
}

func (p *Panel) tabDisplayMeta(tab state.SidecarTab, snap panelSnapshot) sidecarTabMeta {
	meta := tabMetaFor(tab)
	if tab == state.SidecarFiles && strings.TrimSpace(snap.projectName) != "" {
		proj := strings.TrimSpace(snap.projectName)
		runes := []rune(proj)
		if len(runes) > 10 {
			proj = string(runes[:9]) + "…"
		}
		meta.Title = "文件 (" + proj + ")"
		return meta
	}
	if tab == state.SidecarPreview {
		if title, fullTip, iconSVG, ok := p.activePreviewTabMeta(snap); ok {
			meta.Title = truncateTabTitle(title, 22)
			meta.Tooltip = fullTip
			meta.SkeuoIcon = ""
			meta.FallbackSVG = iconSVG
		}
	}
	return meta
}

// IsDevPluginTab reports whether tab is one of the 5 developer plugins hosted
// directly inside the Right Sidecar panel.
func IsDevPluginTab(tab state.SidecarTab) bool {
	switch tab {
	case SidecarBastion, SidecarColab, SidecarGitLab, SidecarSentinel, SidecarDBX:
		return true
	default:
		return false
	}
}

// DevPluginTabFromOpsTab maps any of the 5 developer plugins (bastion, colab, gitlab,
// web-sentinel/sentinel, dbx) to its Right Sidecar tab constant.
func DevPluginTabFromOpsTab(opsTab string) (state.SidecarTab, bool) {
	switch strings.ToLower(strings.TrimSpace(opsTab)) {
	case state.OpsTabBastion, "bastion-ssh":
		return SidecarBastion, true
	case state.OpsTabColab, "colab-compute":
		return SidecarColab, true
	case state.OpsTabGitLab, "gitlab-ci-viewer", "gitlab-ci":
		return SidecarGitLab, true
	case state.OpsTabWebSentinel, "sentinel", "web_sentinel":
		return SidecarSentinel, true
	case state.OpsTabDBX, "dbx-viewer", "dbxexec", "dbx-exec":
		return SidecarDBX, true
	default:
		return "", false
	}
}

// SidecarOnlyPluginTabFromOpsTab maps Sidecar-only developer plugins (bastion, gitlab, dbx)
// that have no standalone Left NavRail page in plugins/official/*/plugin.json.
func SidecarOnlyPluginTabFromOpsTab(opsTab string) (state.SidecarTab, bool) {
	switch strings.ToLower(strings.TrimSpace(opsTab)) {
	case state.OpsTabBastion, "bastion-ssh":
		return SidecarBastion, true
	case state.OpsTabGitLab, "gitlab-ci-viewer", "gitlab-ci":
		return SidecarGitLab, true
	case state.OpsTabDBX, "dbx-viewer", "dbxexec", "dbx-exec":
		return SidecarDBX, true
	default:
		return "", false
	}
}

// SetOpsPage attaches the shared Ops & Developer Plugins page so the Right Sidecar
// can render the 5 developer plugins directly beside Chat and surface live badge counts.
func (p *Panel) SetOpsPage(o *ops.Page) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.opsPage = o
	p.mu.Unlock()
	p.localRev().Notify()
}

func (p *Panel) getOpsPage() *ops.Page {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	o := p.opsPage
	p.mu.Unlock()
	return o
}

// SetOnNavigate attaches a workbench navigation callback for Welcome Menu items
// that open full-workspace routes (such as 知识记忆 / 消息通道).
func (p *Panel) SetOnNavigate(fn func(route state.Route, subTab string)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.onNavigate = fn
	p.mu.Unlock()
}

func (p *Panel) navigate(route state.Route, subTab string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	fn := p.onNavigate
	p.mu.Unlock()
	if fn != nil {
		fn(route, subTab)
		return
	}
	if p.store != nil {
		p.store.Navigate(route, subTab)
	}
}

// OpenTab opens the Right Sidecar directly on tab (adding it to OpenTabs if needed),
// widening automatically for developer plugins or heavy web preview when narrower.
// Passing state.SidecarWelcome ("") opens the centered Welcome Launcher Menu.
func (p *Panel) OpenTab(tab state.SidecarTab) {
	if p == nil || p.store == nil {
		return
	}
	if !isWebEmbeddedTab(tab) {
		p.releasePreviewIfActive()
	}
	p.store.OpenSidecar(tab)
	p.store.Update(func(st *state.State) {
		st.Sidecar.Error = ""
		fp, isFile := SidecarFilePath(tab)
		switch {
		case isWebEmbeddedTab(tab) && st.Sidecar.Width < sidecarPreviewMinWidth:
			st.Sidecar.Width = sidecarPreviewMinWidth
		case tab == SidecarGitLab && st.Sidecar.Width < sidecarGitLabMinWidth:
			st.Sidecar.Width = sidecarGitLabMinWidth
		case isFile && isMarkdownFile(fp) && st.Sidecar.Width < 560:
			st.Sidecar.Width = 560
		case isFile && isImageFile(fp) && st.Sidecar.Width < 520:
			st.Sidecar.Width = 520
		case IsDevPluginTab(tab) && st.Sidecar.Width < sidecarDevPluginMinWidth:
			st.Sidecar.Width = sidecarDevPluginMinWidth
		}
	})
}

// ShowWelcome switches the Right Sidecar to the centered Welcome Launcher Page
// while keeping any previously opened tabs available in the top tab bar.
func (p *Panel) ShowWelcome() {
	if p == nil || p.store == nil {
		return
	}
	p.releasePreviewIfActive()
	p.store.ShowSidecarWelcome()
}

// CloseTab closes a single open Sidecar tab. If it was the last open tab,
// Sidecar returns cleanly to the centered Welcome Launcher Page.
func (p *Panel) CloseTab(tab state.SidecarTab) {
	if p == nil || p.store == nil {
		return
	}
	if isWebEmbeddedTab(tab) {
		p.releasePreviewIfActive()
		p.releaseOfficePreviewIfActive()
	}
	if tab == state.SidecarTerminal {
		p.closePlatformTerminal()
	}
	if fp, ok := SidecarFilePath(tab); ok {
		p.recordRecentClosedFile(fp)
		p.dropOpenFileDoc(fp)
	}
	p.store.CloseSidecarTab(tab)
}

func (p *Panel) recordRecentClosedFile(filePath string) {
	clean := strings.TrimSpace(filePath)
	if clean == "" {
		return
	}
	next := make([]string, 0, min(len(p.recentClosedFiles)+1, 10))
	next = append(next, clean)
	for _, existing := range p.recentClosedFiles {
		if sameNormalizedPath(existing, clean) {
			continue
		}
		next = append(next, existing)
		if len(next) >= 10 {
			break
		}
	}
	p.recentClosedFiles = next
	p.localRev().Notify()
}

// CloseOtherTabs closes every open Sidecar tab except keepTab.
func (p *Panel) CloseOtherTabs(keepTab state.SidecarTab) {
	if p == nil || p.store == nil {
		return
	}
	var removed []state.SidecarTab
	p.store.Update(func(st *state.State) {
		next := make([]state.SidecarTab, 0, 1)
		for _, t := range st.Sidecar.OpenTabs {
			if t == keepTab {
				next = append(next, t)
			} else {
				removed = append(removed, t)
			}
		}
		if len(next) == 0 && keepTab != state.SidecarWelcome {
			next = append(next, keepTab)
		}
		st.Sidecar.OpenTabs = next
		st.Sidecar.Tab = keepTab
		st.Sidecar.Error = ""
	})
	p.cleanupClosedTabs(removed)
}

// CloseTabsBefore closes all open Sidecar tabs to the left of anchorTab.
func (p *Panel) CloseTabsBefore(anchorTab state.SidecarTab) {
	if p == nil || p.store == nil {
		return
	}
	var removed []state.SidecarTab
	p.store.Update(func(st *state.State) {
		idx := -1
		for i, t := range st.Sidecar.OpenTabs {
			if t == anchorTab {
				idx = i
				break
			}
		}
		if idx <= 0 {
			return
		}
		removed = append(removed, st.Sidecar.OpenTabs[:idx]...)
		next := append([]state.SidecarTab(nil), st.Sidecar.OpenTabs[idx:]...)
		st.Sidecar.OpenTabs = next
		if !containsSidecarTab(next, st.Sidecar.Tab) {
			st.Sidecar.Tab = anchorTab
		}
	})
	p.cleanupClosedTabs(removed)
}

// CloseTabsAfter closes all open Sidecar tabs to the right of anchorTab.
func (p *Panel) CloseTabsAfter(anchorTab state.SidecarTab) {
	if p == nil || p.store == nil {
		return
	}
	var removed []state.SidecarTab
	p.store.Update(func(st *state.State) {
		idx := -1
		for i, t := range st.Sidecar.OpenTabs {
			if t == anchorTab {
				idx = i
				break
			}
		}
		if idx < 0 || idx >= len(st.Sidecar.OpenTabs)-1 {
			return
		}
		removed = append(removed, st.Sidecar.OpenTabs[idx+1:]...)
		next := append([]state.SidecarTab(nil), st.Sidecar.OpenTabs[:idx+1]...)
		st.Sidecar.OpenTabs = next
		if !containsSidecarTab(next, st.Sidecar.Tab) {
			st.Sidecar.Tab = anchorTab
		}
	})
	p.cleanupClosedTabs(removed)
}

// CloseAllTabs closes all open Sidecar tabs and returns cleanly to the Welcome Launcher Menu.
func (p *Panel) CloseAllTabs() {
	if p == nil || p.store == nil {
		return
	}
	var removed []state.SidecarTab
	p.store.Update(func(st *state.State) {
		removed = append(removed, st.Sidecar.OpenTabs...)
		st.Sidecar.OpenTabs = nil
		st.Sidecar.Tab = state.SidecarWelcome
		st.Sidecar.Error = ""
	})
	p.cleanupClosedTabs(removed)
}

func (p *Panel) cleanupClosedTabs(tabs []state.SidecarTab) {
	for _, t := range tabs {
		if isWebEmbeddedTab(t) {
			p.releasePreviewIfActive()
			p.releaseOfficePreviewIfActive()
		}
		if t == state.SidecarTerminal {
			p.closePlatformTerminal()
		}
		if fp, ok := SidecarFilePath(t); ok {
			p.recordRecentClosedFile(fp)
			p.dropOpenFileDoc(fp)
		}
	}
}

func containsSidecarTab(tabs []state.SidecarTab, target state.SidecarTab) bool {
	for _, t := range tabs {
		if t == target {
			return true
		}
	}
	return false
}

// splitFilePathAndLine separates a file path from an optional trailing line anchor
// (#L10, #L10-L20, :42, :42:5, :42-50) while preserving Windows drive prefixes (C:\...).
func splitFilePathAndLine(raw string) (cleanPath string, line int, endLine int) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0, 0
	}
	// Check #L10 or #L10-L20
	if hashIdx := strings.LastIndex(s, "#"); hashIdx > 0 {
		frag := strings.TrimSpace(s[hashIdx+1:])
		if len(frag) >= 2 && (frag[0] == 'L' || frag[0] == 'l') {
			rest := frag[1:]
			if dash := strings.IndexByte(rest, '-'); dash > 0 {
				a := rest[:dash]
				b := strings.TrimPrefix(strings.TrimPrefix(rest[dash+1:], "L"), "l")
				if n1, err1 := strconv.Atoi(a); err1 == nil && n1 > 0 {
					n2, err2 := strconv.Atoi(b)
					if err2 == nil && n2 >= n1 {
						return strings.TrimSpace(s[:hashIdx]), n1, n2
					}
					return strings.TrimSpace(s[:hashIdx]), n1, n1
				}
			} else if n1, err1 := strconv.Atoi(rest); err1 == nil && n1 > 0 {
				return strings.TrimSpace(s[:hashIdx]), n1, n1
			}
		}
	}
	// Check trailing :line, :line:col, or :line-endLine (protecting drive colon at index 1).
	if colonIdx := strings.LastIndexByte(s, ':'); colonIdx > 1 {
		tail := s[colonIdx+1:]
		if dash := strings.IndexByte(tail, '-'); dash > 0 {
			if n1, err1 := strconv.Atoi(tail[:dash]); err1 == nil && n1 > 0 {
				if n2, err2 := strconv.Atoi(tail[dash+1:]); err2 == nil && n2 >= n1 {
					return strings.TrimSpace(s[:colonIdx]), n1, n2
				}
			}
		} else if n1, err1 := strconv.Atoi(tail); err1 == nil && n1 > 0 {
			prefix := s[:colonIdx]
			// Check for :line:col (e.g. app.go:42:8)
			if prevColon := strings.LastIndexByte(prefix, ':'); prevColon > 1 {
				if ln, err2 := strconv.Atoi(prefix[prevColon+1:]); err2 == nil && ln > 0 {
					return strings.TrimSpace(prefix[:prevColon]), ln, ln
				}
			}
			return strings.TrimSpace(prefix), n1, n1
		}
	}
	return s, 0, 0
}

func (p *Panel) setPendingLineJump(cleanPath string, line, endLine int) {
	if p == nil || cleanPath == "" || line <= 0 {
		return
	}
	if endLine < line {
		endLine = line
	}
	seq := p.lineJumpSeq.Add(1)
	p.mu.Lock()
	if p.pendingLineJumps == nil {
		p.pendingLineJumps = make(map[string]fileLineTarget)
	}
	p.pendingLineJumps[cleanPath] = fileLineTarget{line: line, endLine: endLine, seq: seq}
	p.mu.Unlock()
	p.localRev().Notify()
}

func (p *Panel) pendingLineJumpFor(cleanPath string) (fileLineTarget, bool) {
	if p == nil || cleanPath == "" {
		return fileLineTarget{}, false
	}
	if g, ok := consumeGlobalPendingLineJump(cleanPath); ok {
		p.setPendingLineJump(cleanPath, g.line, g.endLine)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	t, ok := p.pendingLineJumps[cleanPath]
	return t, ok
}

// OpenFile opens filePath as its own dedicated full-height Sidecar tab
// ("file:<path>") right beside the File Tree tab, matching real Astrorder 1:1.
// Trailing line anchors (#L42, #L10-L20, :42) are stripped from the tab path
// and queued so the native code editor scrolls directly to that exact line.
func (p *Panel) OpenFile(filePath string) {
	if p == nil || p.store == nil {
		return
	}
	cleanPath, line, endLine := splitFilePathAndLine(filePath)
	if cleanPath == "" {
		p.OpenTab(state.SidecarFiles)
		return
	}
	snap := p.snapshot()
	cleanPath = canonicalSidecarFilePath(snap.workspace, cleanPath)
	if line > 0 {
		p.setPendingLineJump(cleanPath, line, endLine)
	} else if g, ok := consumeGlobalPendingLineJump(cleanPath); ok {
		p.setPendingLineJump(cleanPath, g.line, g.endLine)
	}
	p.store.Update(func(st *state.State) {
		if st.Sidecar.SelectedFilePath != cleanPath {
			st.Sidecar.SelectedFilePath = cleanPath
			// Keep any cached content intact via Panel.fileCache; clear stale store content for other file.
			if _, cached := p.cachedFileContent(cleanPath); !cached {
				st.Sidecar.SelectedFileContent = ""
			}
		}
		st.Sidecar.Error = ""
	})
	p.OpenTab(SidecarFileTab(cleanPath))
}

// OpenFileAtLine opens filePath in its dedicated Sidecar editor tab and jumps directly
// to line (1-based), optionally highlighting the inclusive range line..endLine.
func (p *Panel) OpenFileAtLine(filePath string, line, endLine int) {
	if p == nil || p.store == nil {
		return
	}
	cleanPath, parsedLine, parsedEnd := splitFilePathAndLine(filePath)
	if line <= 0 {
		line = parsedLine
		endLine = parsedEnd
	}
	if cleanPath == "" {
		p.OpenTab(state.SidecarFiles)
		return
	}
	cleanPath = canonicalSidecarFilePath(p.snapshot().workspace, cleanPath)
	if line > 0 {
		p.setPendingLineJump(cleanPath, line, endLine)
	}
	p.OpenFile(cleanPath)
}

// OpenDBXWithSQL opens the Sidecar DBX workbench tab and automatically injects
// sqlText into a DBX editable query tab (matching plugins/official/dbx-viewer).
func (p *Panel) OpenDBXWithSQL(title, sqlText string) {
	if p == nil || p.store == nil {
		return
	}
	trimmedSQL := strings.TrimSpace(sqlText)
	p.mu.Lock()
	p.dbxPendingSQLTitle = strings.TrimSpace(title)
	p.dbxPendingSQLText = trimmedSQL
	if trimmedSQL != "" {
		p.dbxNeedInject = true
		p.dbxInjectStatus = dbxInjectStateInjecting
		p.dbxInjectErr = ""
	}
	p.mu.Unlock()
	p.localRev().Notify()
	p.OpenTab(SidecarDBX)
}

// ToggleTab opens tab if Sidecar is closed or on another tab, or collapses Sidecar
// cleanly when clicking the already-active tab.
func (p *Panel) ToggleTab(tab state.SidecarTab) {
	if p == nil || p.store == nil {
		return
	}
	var isOpen bool
	var curTab state.SidecarTab
	p.store.Read(func(st *state.State) {
		isOpen = st.Sidecar.Open
		curTab = st.Sidecar.Tab
	})
	if isOpen && curTab == tab {
		p.releasePreviewIfActive()
		p.store.Update(func(st *state.State) {
			st.Sidecar.Open = false
		})
		return
	}
	p.OpenTab(tab)
}

type welcomeMenuItem struct {
	ID          string
	Label       string
	Badge       string
	AccentBadge bool
	SkeuoIcon   string
	FallbackSVG string
	OnClick     func()
}

// renderWelcomeMenu draws the centered 2-column Sidecar Welcome Launcher Menu
// + Recommended Workspace card matching real Astrorder's SidecarWelcomeMenu.tsx.
func (p *Panel) renderWelcomeMenu(c *ui.Context) {
	winSize := c.Size()
	twoColMemo := ui.NewMemo(func() bool {
		sc := p.trackedSidecar()
		_, maxW := p.effectiveSplitLimits(winSize.Get().Width)
		return clampedSidecarWidth(sc.Width, maxW) >= 440
	})
	changedCountMemo := ui.NewMemo(func() int {
		gs := p.trackedSidecar().GitStatus
		n := len(gs.Files)
		if n == 0 && gs.ChangedFiles > 0 {
			n = gs.ChangedFiles
		}
		return n
	})

	ui.Dynamic(func() {
		twoCol := twoColMemo.Get()
		changedCount := changedCountMemo.Get()
		_ = p.store.ActiveSessionSig().Get()
		_ = p.store.PluginsSig().Get()
		dark := p.store.DarkSig().Get()
		p.localRev().Track()

		pal := theme.For(dark)
		snap := p.snapshot()

		var bastionApprovals, sentinelPendingOA int
		if opsPg := p.getOpsPage(); opsPg != nil {
			_, bastionApprovals, sentinelPendingOA = opsPg.PendingCounts()
		}

		items := make([]welcomeMenuItem, 0, 14)

		// 1. AI 网页台
		if p.store.IsPluginEnabled("web-ai-viewer") {
			items = append(items, welcomeMenuItem{
				ID:          "webai",
				Label:       "AI 网页台",
				Badge:       "Web AI",
				SkeuoIcon:   "sparkle",
				FallbackSVG: "sparkles",
				OnClick: func() {
					p.OpenTab(state.SidecarWebAI)
				},
			})
		}

		// 2. 黑板
		if p.store.IsPluginEnabled("blackboard-viewer") {
			items = append(items, welcomeMenuItem{
				ID:          "blackboard",
				Label:       "黑板",
				Badge:       "Ctrl+Alt+B",
				SkeuoIcon:   "blackboard",
				FallbackSVG: "blackboard",
				OnClick: func() {
					p.OpenTab(state.SidecarBlackboard)
				},
			})
		}

		// 3. 知识记忆 (识海)
		if p.store.IsPluginEnabled("memory-viewer") && p.store.IsPluginEnabled("workspace-noosphere") {
			items = append(items, welcomeMenuItem{
				ID:          "memory",
				Label:       "知识记忆",
				Badge:       "Ctrl+Alt+M",
				SkeuoIcon:   "brain",
				FallbackSVG: "brain",
				OnClick: func() {
					p.navigate(state.RouteNoosphere, state.NoosphereTabPulse)
				},
			})
		}

		// 4. 文件
		if p.store.IsPluginEnabled("filetree-viewer") {
			items = append(items, welcomeMenuItem{
				ID:          "files",
				Label:       "文件",
				Badge:       "Ctrl+Shift+E",
				SkeuoIcon:   "folder",
				FallbackSVG: "folder",
				OnClick: func() {
					p.OpenTab(state.SidecarFiles)
				},
			})
		}

		// 5. Worktree 工作区 / 变更与 Diff
		if p.store.IsPluginEnabled("git-diff-viewer") || p.store.IsPluginEnabled("git-worktrees-viewer") {
			changesBadge := "并行分支"
			changesAccent := false
			if changedCount > 0 {
				changesBadge = fmt.Sprintf("%d 变更", changedCount)
				changesAccent = true
			}
			items = append(items, welcomeMenuItem{
				ID:          "changes",
				Label:       "Worktree 工作区",
				Badge:       changesBadge,
				AccentBadge: changesAccent,
				SkeuoIcon:   "git-branch",
				FallbackSVG: "file-diff",
				OnClick: func() {
					p.OpenTab(state.SidecarChanges)
				},
			})
		}

		// 6. SSH 桥接 (堡垒机)
		if p.store.IsPluginEnabled("bastion-ssh") {
			badge := "Bastion"
			accent := false
			if bastionApprovals > 0 {
				badge = fmt.Sprintf("%d 待审", bastionApprovals)
				accent = true
			}
			items = append(items, welcomeMenuItem{
				ID:          "bastion",
				Label:       "SSH 桥接",
				Badge:       badge,
				AccentBadge: accent,
				SkeuoIcon:   "xshell-bridge",
				FallbackSVG: "terminal",
				OnClick: func() {
					p.OpenTab(SidecarBastion)
				},
			})
		}

		// 7. Colab 算力台
		if p.store.IsPluginEnabled("colab-compute") {
			items = append(items, welcomeMenuItem{
				ID:          "colab",
				Label:       "Colab 算力台",
				Badge:       "GPU",
				SkeuoIcon:   "compute",
				FallbackSVG: "lightning",
				OnClick: func() {
					p.OpenTab(SidecarColab)
				},
			})
		}

		// 8. GitLab CI 流水线
		if p.store.IsPluginEnabled("gitlab-ci-viewer") {
			items = append(items, welcomeMenuItem{
				ID:          "gitlab",
				Label:       "GitLab CI 流水线",
				Badge:       "CI / CD",
				SkeuoIcon:   "git-branch",
				FallbackSVG: "activity",
				OnClick: func() {
					p.OpenTab(SidecarGitLab)
				},
			})
		}

		// 9. 消息通道 (微信/钉钉/TG)
		if p.store.IsPluginEnabled("im-bridge") {
			items = append(items, welcomeMenuItem{
				ID:          "im-bridge",
				Label:       "消息通道 (微信/钉钉/TG)",
				Badge:       "IM",
				SkeuoIcon:   "channels",
				FallbackSVG: "send",
				OnClick: func() {
					p.navigate(state.RouteCollab, state.CollabTabIMBridge)
				},
			})
		}

		// 10. 网页哨兵 (quick Sidecar view alongside full Left NavRail page)
		if p.store.IsPluginEnabled("web-sentinel") {
			badge := "OA 审批"
			accent := false
			if sentinelPendingOA > 0 {
				badge = fmt.Sprintf("%d 待审", sentinelPendingOA)
				accent = true
			}
			items = append(items, welcomeMenuItem{
				ID:          "sentinel",
				Label:       "网页哨兵",
				Badge:       badge,
				AccentBadge: accent,
				SkeuoIcon:   "web-sentinel",
				FallbackSVG: "eye",
				OnClick: func() {
					p.OpenTab(SidecarSentinel)
				},
			})
		}

		// 11. 浏览器
		if p.store.IsPluginEnabled("browser-mirror-viewer") {
			items = append(items, welcomeMenuItem{
				ID:          "browser",
				Label:       "浏览器",
				Badge:       "Ctrl+T",
				SkeuoIcon:   "browser",
				FallbackSVG: "eye",
				OnClick: func() {
					p.clearPreviewSpec()
					p.OpenTab(state.SidecarPreview)
				},
			})
		}

		// 12. 终端
		if p.store.IsPluginEnabled("xterm-viewer") {
			items = append(items, welcomeMenuItem{
				ID:          "terminal",
				Label:       "终端",
				Badge:       "Ctrl+`",
				SkeuoIcon:   "terminal",
				FallbackSVG: "terminal",
				OnClick: func() {
					p.OpenTab(state.SidecarTerminal)
				},
			})
		}

		// 13. 数据库 (DBX 工作台)
		if p.store.IsPluginEnabled("dbx-viewer") {
			items = append(items, welcomeMenuItem{
				ID:          "dbx",
				Label:       "数据库",
				Badge:       "工作台",
				SkeuoIcon:   "database",
				FallbackSVG: "layers",
				OnClick: func() {
					p.OpenTab(SidecarDBX)
				},
			})
		}

		cardShadowCol := style.RGBA(24, 23, 19, 0.07)
		if pal.Dark {
			cardShadowCol = style.RGBA(0, 0, 0, 0.35)
		}

		ui.ScrollView().
			Key("sidecar-welcome-scroll").
			Style(style.Grow(1), style.Width(style.Fill), style.Background(pal.CanvasBg)).
			Children(func() {
				ui.Column().
					Key("sidecar-welcome-center").
					Style(style.Width(style.Fill), style.MinHeight(560), style.Align(style.Center), style.Justify(style.Center), style.Padding(28, 22)).
					Children(func() {
						ui.Column().
							Key("sidecar-welcome-wrap").
							Style(style.Width(style.Fill), style.MaxWidth(540), style.Gap(18)).
							Children(func() {
								// Main rounded launcher card matching SidecarWelcomeMenu.tsx
								ui.Column().
									Key("sidecar-welcome-card").
									Style(
										style.Width(style.Fill), style.Padding(10, 10), style.Gap(4), style.Radius(12),
										style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border),
										style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 18, Spread: -4, Color: cardShadowCol}),
									).
									Children(func() {
										if twoCol {
											for i := 0; i < len(items); i += 2 {
												left := items[i]
												var right *welcomeMenuItem
												if i+1 < len(items) {
													r := items[i+1]
													right = &r
												}
												ui.Row().Key(fmt.Sprintf("welcome-row-%d", i)).
													Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).
													Children(func() {
														p.renderWelcomeItem(pal, left, true)
														if right != nil {
															p.renderWelcomeItem(pal, *right, true)
														} else {
															ui.Box().Style(style.Grow(1), style.MinWidth(0))
														}
													})
											}
										} else {
											for _, item := range items {
												p.renderWelcomeItem(pal, item, false)
											}
										}
									})

								// Recommended Workspace section below card
								if strings.TrimSpace(snap.workspace) != "" {
									ui.Column().
										Key("sidecar-welcome-workspace").
										Style(style.Width(style.Fill), style.Gap(8)).
										Children(func() {
											ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Padding(0, 2)).Children(func() {
												if bmp := theme.UIIconBitmap("sparkle"); bmp != nil {
													ui.Image(bmp).Fit(ui.Contain).Style(style.Width(14), style.Height(14), style.NoShrink(true))
												} else if svg := theme.Icon("sparkles"); svg != nil {
													ui.Icon(svg).Style(style.FontSize(13), style.TextColor(pal.Orange))
												}
												ui.Text("推荐工作区").
													Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
											})

											wsLabel := snap.workspace
											if strings.TrimSpace(snap.projectName) != "" {
												wsLabel = snap.projectName + " · " + snap.workspace
											}
											wsBtn := ui.Row().
												Key("sidecar-welcome-workspace-btn").
												Style(
													style.Width(style.Fill), style.Height(38), style.Padding(0, 14),
													style.Align(style.Center), style.Radius(10),
													style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border),
													style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
													style.Cursor(style.CursorPointer),
												).
												Role(ui.RoleButton).
												Label("推荐工作区·打开文件").
												Tooltip(snap.workspace)
											wsBtn.Children(func() {
												ui.Text(wsLabel).
													Style(style.FontSize(12), style.FontWeight(550), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
											})
											wsBtn.OnClick(func() {
												p.OpenTab(state.SidecarFiles)
											})
										})
								}
							})
					})
			})
	})
}

func (p *Panel) renderWelcomeItem(pal theme.Palette, item welcomeMenuItem, halfWidth bool) {
	attrs := []style.Attr{
		style.Height(40), style.Padding(0, 10), style.Gap(8),
		style.Align(style.Center), style.Radius(8),
		style.Hover(style.Background(pal.CardHover)),
		style.Cursor(style.CursorPointer),
	}
	if halfWidth {
		attrs = append(attrs, style.Grow(1), style.MinWidth(0))
	} else {
		attrs = append(attrs, style.Width(style.Fill))
	}
	btn := ui.Row().
		Key("sidecar-welcome-" + item.ID).
		Style(attrs...).
		Role(ui.RoleButton).
		Label(item.Label)

	btn.Children(func() {
		if bmp := theme.UIIconBitmap(item.SkeuoIcon); bmp != nil {
			ui.Image(bmp).Fit(ui.Contain).Style(style.Width(19), style.Height(19), style.NoShrink(true))
		} else if svg := theme.Icon(item.FallbackSVG); svg != nil {
			ui.Icon(svg).Style(style.FontSize(15), style.TextColor(pal.Orange))
		}

		ui.Text(item.Label).
			Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

		if item.Badge != "" {
			bg := pal.WellBg
			border := pal.Border
			ink := pal.Muted
			if item.AccentBadge {
				bg = pal.OrangeSoft
				border = pal.Orange.Alpha(0.35)
				ink = pal.Orange
			}
			ui.Box().
				Style(style.Padding(2, 7), style.Radius(6), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.NoShrink(true)).
				Children(func() {
					ui.Text(item.Badge).
						Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(580), style.TextColor(ink), style.SingleLine(true))
				})
		}
	})

	btn.OnClick(func() {
		if item.OnClick != nil {
			item.OnClick()
		}
	})
}

func (p *Panel) renderDevPluginTab(tab state.SidecarTab) {
	opsMemo := ui.NewMemo(func() *ops.Page {
		p.localRev().Track()
		return p.getOpsPage()
	})
	ui.DynamicOn(opsMemo.Get, func(opsPg *ops.Page) {
		if opsPg == nil {
			ui.Dynamic(func() {
				pal := theme.For(p.store.DarkSig().Get())
				ui.Column().
					Key("sidecar-dev-plugin-unmounted").
					Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24, 16), style.Gap(8)).
					Children(func() {
						if svg := theme.Icon("layers"); svg != nil {
							ui.Icon(svg).Style(style.FontSize(22), style.TextColor(pal.Subtle))
						}
						ui.Text("开发者插件面板尚未初始化").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.Ink))
						ui.Text("请确认工作台已绑定 Ops 开发者插件实例。").Style(style.FontSize(12), style.TextColor(pal.Muted))
					})
			})
			return
		}

		ui.Column().
			Key("sidecar-dev-plugin-host-"+string(tab)).
			Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.MinWidth(0)).
			Children(func() {
				opsPg.ViewSidecarPanel(string(tab))
			})
	})
}
