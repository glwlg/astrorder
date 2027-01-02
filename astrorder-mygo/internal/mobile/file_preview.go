package mobile

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type mobFileKind uint8

const (
	mobFileKindText mobFileKind = iota
	mobFileKindMarkdown
	mobFileKindImage
	mobFileKindVideo
	mobFileKindAudio
	mobFileKindWebDoc // PDF / Office / HTML / SVG rendered natively by iOS WKWebView
	mobFileKindOther
)

type mobileFilePreviewState struct {
	open         bool
	fullPath     string
	fileName     string
	lineAnchor   string
	rawRelURL    string
	sessionID    string
	connectionID string
	kind         mobFileKind
	loading      bool
	errMsg       string
	textContent  string
	isBinary     bool
	isDir        bool
	dirEntries   []api.FileTreeEntry
	rawSize      int
	truncated    bool
	showRawMD    bool
	gen          uint64
}

const mobMaxFilePreviewBytes int64 = 512 * 1024

func mobSplitFilePathAndAnchor(raw string) (cleanPath, anchor string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	if hash := strings.IndexByte(s, '#'); hash >= 0 {
		anchor = strings.TrimSpace(s[hash+1:])
		s = s[:hash]
	}
	// Strip trailing :line, :Lline, or :line:col (preserving Windows drive letter C:\... and file:// scheme).
	minColon := 1
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		minColon = len("file://") + 1
	}
	if colon := strings.LastIndexByte(s, ':'); colon > minColon {
		tail := s[colon+1:]
		if mobIsDigitsOrLineRange(tail) {
			normTail := tail
			if !strings.HasPrefix(normTail, "L") && !strings.HasPrefix(normTail, "l") {
				normTail = "L" + normTail
			}
			if anchor == "" {
				anchor = normTail
			}
			s = s[:colon]
			if colon2 := strings.LastIndexByte(s, ':'); colon2 > minColon && mobIsDigitsOrLineRange(s[colon2+1:]) {
				linePart := s[colon2+1:]
				if !strings.HasPrefix(linePart, "L") && !strings.HasPrefix(linePart, "l") {
					linePart = "L" + linePart
				}
				anchor = linePart + ":" + tail
				s = s[:colon2]
			}
		}
	}
	return strings.TrimSpace(s), anchor
}

func mobIsDigitsOrLineRange(s string) bool {
	if s == "" {
		return false
	}
	hasDigit := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			hasDigit = true
			continue
		}
		if c == '-' || c == 'L' || c == 'l' {
			continue
		}
		return false
	}
	return hasDigit
}

func mobIsLocalFileLink(dest string) bool {
	s := strings.TrimSpace(dest)
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "tel:") ||
		strings.HasPrefix(low, "conversation://") || strings.HasPrefix(low, "data:") ||
		strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "#") {
		return false
	}
	if strings.HasPrefix(low, "file://") || strings.HasPrefix(low, "/api/v1/files/raw?") {
		return true
	}
	clean, _ := mobSplitFilePathAndAnchor(s)
	if mobIsAbsoluteLocalPath(clean) {
		return true
	}
	// Relative workspace path (contains slash or known file extension, no unknown URI scheme).
	if strings.Contains(clean, "://") {
		return false
	}
	if strings.ContainsAny(clean, `/\`) {
		return true
	}
	ext := strings.ToLower(path.Ext(clean))
	return len(ext) >= 2 && len(ext) <= 8
}

func mobClassifyFileKind(fullPath string) mobFileKind {
	clean := strings.ReplaceAll(strings.TrimSpace(fullPath), `\`, "/")
	ext := strings.ToLower(path.Ext(clean))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico", ".avif":
		return mobFileKindImage
	case ".mp4", ".m4v", ".mov", ".webm", ".ogv", ".mkv":
		return mobFileKindVideo
	case ".mp3", ".wav", ".m4a", ".ogg", ".flac", ".aac", ".opus":
		return mobFileKindAudio
	case ".pdf", ".docx", ".xlsx", ".pptx", ".html", ".htm", ".svg":
		return mobFileKindWebDoc
	case ".md", ".markdown", ".mdx":
		return mobFileKindMarkdown
	case ".txt", ".srt", ".vtt", ".log", ".csv", ".tsv", ".json", ".jsonl",
		".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".env", ".xml",
		".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rs",
		".java", ".kt", ".swift", ".c", ".cc", ".cpp", ".h", ".hpp", ".cs",
		".rb", ".php", ".sh", ".bash", ".zsh", ".ps1", ".sql", ".css", ".scss",
		".less", ".graphql", ".proto", ".dockerfile", ".makefile", ".gitignore":
		return mobFileKindText
	default:
		return mobFileKindOther
	}
}

func mobBaseName(fullPath string) string {
	clean := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(fullPath), `\`, "/"), "/")
	if clean == "" {
		return "文件"
	}
	base := path.Base(clean)
	if base == "" || base == "." || base == "/" {
		return clean
	}
	return base
}

func (m *MobileApp) activeSessionFileContext() (workspace, sessionID, connectionID string) {
	if m == nil || m.store == nil {
		return "", "", ""
	}
	m.store.Read(func(st *state.State) {
		if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
			workspace = strings.TrimSpace(sess.Workspace)
			sessionID = strings.TrimSpace(sess.ID)
			connectionID = strings.TrimSpace(sess.ConnectionID)
			if connectionID == "" {
				if ag, ok := st.Agents[sess.AgentID]; ok {
					connectionID = strings.TrimSpace(ag.ConnectionID)
				}
			}
		}
	})
	return workspace, sessionID, connectionID
}

// handleMarkdownLink handles tapping any Markdown link on Mobile (MyGo 1.0 OnLink bool):
//   - #anchor -> returns false so markdown.View / markdown.Stream scrolls to the heading natively
//   - http(s):// / mailto: -> opens in external browser via bridge.OpenExternal
//   - file:// / /api/v1/files/raw / workspace paths -> opens native Lightbox (images),
//     WKWebView native media/document viewer (video/audio/PDF/Office/HTML), or native
//     file/directory reader (Markdown/SRT/TXT/code/folders) instead of dead clipboard-only copy!
func (m *MobileApp) handleMarkdownLink(dest string) bool {
	trimmed := strings.TrimSpace(dest)
	if trimmed == "" {
		return true
	}
	if strings.HasPrefix(trimmed, "#") {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		m.openExternalURL(trimmed)
		return true
	}
	if mobIsLocalFileLink(trimmed) {
		ws, sid, cid := m.activeSessionFileContext()
		m.openMobileFileTarget(trimmed, ws, sid, cid)
		return true
	}
	m.copyToClipboard(trimmed)
	m.pushToast("已复制链接："+trimmed, state.ToastInfo)
	return true
}

func (m *MobileApp) openMobileFileLink(rawPath string, snap *mobileSnap) {
	var ws, sid, cid string
	if snap != nil {
		ws = strings.TrimSpace(snap.Session.Workspace)
		sid = strings.TrimSpace(snap.Session.ID)
		cid = strings.TrimSpace(snap.Session.ConnectionID)
		if cid == "" {
			cid = strings.TrimSpace(snap.Agent.ConnectionID)
		}
	}
	if sid == "" && ws == "" {
		ws, sid, cid = m.activeSessionFileContext()
	}
	m.openMobileFileTarget(rawPath, ws, sid, cid)
}

func (m *MobileApp) openMobileFileTarget(rawTarget, workspace, sessionID, connectionID string) {
	cleanTarget, anchor := mobSplitFilePathAndAnchor(rawTarget)
	var fullPath, rawRelURL string

	if strings.HasPrefix(strings.ToLower(cleanTarget), "/api/v1/files/raw?") {
		rawRelURL = cleanTarget
		if u, err := url.Parse(cleanTarget); err == nil {
			fullPath = strings.TrimSpace(u.Query().Get("path"))
			if qSid := strings.TrimSpace(u.Query().Get("session_id")); qSid != "" {
				sessionID = qSid
			}
			if qCid := strings.TrimSpace(u.Query().Get("connection_id")); qCid != "" {
				connectionID = qCid
			}
		}
	} else {
		parsed := mobParseLocalFileHref(cleanTarget)
		if parsed == "" {
			parsed = cleanTarget
		}
		fullPath = mobResolvePathWithWorkspace(parsed, workspace)
		rawRelURL = mobBuildFilesRawAPIURL(fullPath, sessionID, connectionID)
	}

	if fullPath == "" && rawRelURL == "" {
		m.pushToast("无效文件路径", state.ToastWarning)
		return
	}

	fileName := mobBaseName(fullPath)
	kind := mobClassifyFileKind(fullPath)

	switch kind {
	case mobFileKindImage:
		// Open pure native GPU Image Lightbox (instant pinch-to-zoom, pan, copy & external open).
		ref, _ := mobBuildImageRef(mobNonEmpty(fullPath, rawRelURL), workspace, sessionID, connectionID)
		var cachedBytes []byte
		if ref.CacheKey != "" {
			m.imgMu.RLock()
			if raw := m.imgBytes[ref.CacheKey]; len(raw) > 0 {
				cachedBytes = append([]byte(nil), raw...)
			}
			m.imgMu.RUnlock()
		}
		m.openMobileLightbox([]state.LightboxImage{{
			Name:  fileName,
			URL:   rawRelURL,
			Bytes: cachedBytes,
		}}, 0)
		return

	case mobFileKindVideo, mobFileKindAudio, mobFileKindWebDoc:
		// Stream video/audio (HTTP Range 206) or render PDF/Office/HTML/SVG natively in iOS WKWebView
		// (or open directly in a browser tab when running as mobile WASM).
		m.openMobileMediaOrDocOverlay(fileName, rawRelURL, fullPath, kind)
		return

	default:
		// Native Braun File & Directory Reader (Markdown / SRT / TXT / Code / Extensionless Folders).
		m.openMobileFilePreview(fullPath, fileName, anchor, rawRelURL, sessionID, connectionID, kind)
	}
}

func (m *MobileApp) openMobileMediaOrDocOverlay(fileName, rawRelURL, fullPath string, kind mobFileKind) {
	if runtime.GOOS == "js" {
		// Mobile browser WASM shares browser session cookies; open clean same-origin URL without ?token= (P1-14).
		fullURL := m.ResolveSafeExternalURL(rawRelURL)
		if fullURL != "" {
			m.openExternalURL(fullURL)
			m.pushToast("已打开："+fileName, state.ToastInfo)
		}
		return
	}
	prefix := "doc:"
	switch kind {
	case mobFileKindVideo:
		prefix = "media-video:"
	case mobFileKindAudio:
		prefix = "media-audio:"
	}
	m.CloseFilePreview()
	m.openMobileWebPageWithParams(prefix+fullPath, fileName, rawRelURL, false, nil)
}

func (m *MobileApp) openOrShareMobileFileExternal(fullPath, fileName, rawRelURL, sessionID, connectionID string) {
	// On live iOS runtime, fetch file bytes with Bearer auth and invoke native Share sheet
	// (Save to Files / Open in Safari / AirDrop) instead of leaking ?token= in Safari URLs (P1-14).
	if runtime.GOOS == "ios" && mygo.App.IsReady() {
		if cl := m.Client(); cl != nil && strings.TrimSpace(fullPath) != "" {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				raw, _, err := cl.ReadFileBytes(ctx, fullPath, sessionID, connectionID, 25*1024*1024)
				if err != nil || len(raw) == 0 {
					m.openExternalURL(m.ResolveSafeExternalURL(rawRelURL))
					return
				}
				safeName := mobNonEmpty(filepath.Base(mobNonEmpty(fileName, fullPath)), "file")
				tmpDir, mkErr := os.MkdirTemp("", "astrorder-share-export-*")
				if mkErr != nil {
					m.openExternalURL(m.ResolveSafeExternalURL(rawRelURL))
					return
				}
				tmpFile := filepath.Join(tmpDir, safeName)
				if wErr := os.WriteFile(tmpFile, raw, 0o600); wErr != nil {
					_ = os.RemoveAll(tmpDir)
					m.openExternalURL(m.ResolveSafeExternalURL(rawRelURL))
					return
				}
				defer func() {
					time.AfterFunc(2*time.Minute, func() { _ = os.RemoveAll(tmpDir) })
				}()
				_ = mygo.Share(mygo.ShareOptions{
					Title: safeName,
					Files: []string{tmpFile},
				})
			}()
			return
		}
	}
	if safeURL := m.ResolveSafeExternalURL(rawRelURL); safeURL != "" {
		m.openExternalURL(safeURL)
	}
}

// FilePreviewOpen reports whether the native mobile file/directory reader overlay is active.
func (m *MobileApp) FilePreviewOpen() bool {
	m.mu.RLock()
	open := m.filePreview != nil && m.filePreview.open
	m.mu.RUnlock()
	return open
}

// CloseFilePreview closes the native mobile file/directory reader overlay.
func (m *MobileApp) CloseFilePreview() {
	m.mu.Lock()
	if m.filePreview != nil {
		m.filePreview.open = false
		m.filePreview.gen++
	}
	m.mu.Unlock()
	m.notifyUI()
}

func (m *MobileApp) openMobileFilePreview(fullPath, fileName, anchor, rawRelURL, sessionID, connectionID string, kind mobFileKind) {
	m.closeAllMenusAndSheets()
	m.drawerOpen = false
	m.postUI(func() {
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
	})

	m.mu.Lock()
	if m.filePreview == nil {
		m.filePreview = &mobileFilePreviewState{}
	}
	m.filePreview.gen++
	gen := m.filePreview.gen
	m.filePreview.open = true
	m.filePreview.fullPath = fullPath
	m.filePreview.fileName = fileName
	m.filePreview.lineAnchor = anchor
	m.filePreview.rawRelURL = rawRelURL
	m.filePreview.sessionID = sessionID
	m.filePreview.connectionID = connectionID
	m.filePreview.kind = kind
	m.filePreview.loading = true
	m.filePreview.errMsg = ""
	m.filePreview.textContent = ""
	m.filePreview.isBinary = false
	m.filePreview.isDir = false
	m.filePreview.dirEntries = nil
	m.filePreview.rawSize = 0
	m.filePreview.truncated = false
	m.filePreview.showRawMD = false
	m.mu.Unlock()

	m.triggerHaptic()
	m.notifyUI()

	cl := m.Client()
	if cl == nil {
		m.mu.Lock()
		if m.filePreview != nil && m.filePreview.gen == gen {
			m.filePreview.loading = false
			m.filePreview.errMsg = "当前未连接到星序服务端，无法读取文件内容。"
		}
		m.mu.Unlock()
		m.Invalidate()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		// If the path looks extensionless (e.g. a project folder link like "fancun-safe-workspace"),
		// probe file bytes first and fall back seamlessly to directory listing when it is a folder.
		raw, _, readErr := cl.ReadFileBytes(ctx, fullPath, sessionID, connectionID, mobMaxFilePreviewBytes+1)
		if readErr != nil {
			// Try listing as a directory before surfacing a read error.
			if tree, treeErr := cl.GetFileTree(ctx, fullPath, fullPath, sessionID, connectionID, 1); treeErr == nil {
				m.mu.Lock()
				if m.filePreview != nil && m.filePreview.gen == gen {
					m.filePreview.loading = false
					m.filePreview.isDir = true
					m.filePreview.dirEntries = append([]api.FileTreeEntry(nil), tree.Items...)
					m.filePreview.errMsg = ""
				}
				m.mu.Unlock()
				m.Invalidate()
				return
			}
			m.mu.Lock()
			if m.filePreview != nil && m.filePreview.gen == gen {
				m.filePreview.loading = false
				m.filePreview.errMsg = "读取文件失败：" + readErr.Error()
			}
			m.mu.Unlock()
			m.Invalidate()
			return
		}

		truncated := false
		if int64(len(raw)) > mobMaxFilePreviewBytes {
			raw = mobTrimTrailingIncompleteUTF8(raw[:mobMaxFilePreviewBytes])
			truncated = true
		}
		isBin := mobLooksBinary(raw)
		var txt string
		if !isBin {
			txt = string(raw)
		}

		m.mu.Lock()
		if m.filePreview != nil && m.filePreview.gen == gen {
			m.filePreview.loading = false
			m.filePreview.rawSize = len(raw)
			m.filePreview.truncated = truncated
			m.filePreview.isBinary = isBin
			m.filePreview.textContent = txt
			m.filePreview.errMsg = ""
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

// mobTrimTrailingIncompleteUTF8 strips trailing bytes of an incomplete multi-byte
// UTF-8 sequence split across a fixed byte truncation boundary (e.g. 8192 or 512KB),
// leaving complete 1-4 byte UTF-8 endings untouched.
func mobTrimTrailingIncompleteUTF8(b []byte) []byte {
	n := len(b)
	if n == 0 {
		return b
	}
	for back := 1; back <= 4 && back <= n; back++ {
		idx := n - back
		if utf8.RuneStart(b[idx]) {
			if utf8.FullRune(b[idx:]) {
				return b
			}
			return b[:idx]
		}
	}
	return b
}

func mobLooksBinary(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 8192 {
		sample = mobTrimTrailingIncompleteUTF8(sample[:8192])
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	if utf8.Valid(sample) {
		return false
	}
	// Allow non-UTF8 text encodings (e.g. GBK/GB18030) when control byte ratio is low,
	// while still catching true binary formats (PNG/ZIP/ELF/PDF/etc.).
	ctrl := 0
	for _, b := range sample {
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' && b != '\f' && b != '\v' && b != 0x1b {
			ctrl++
		}
	}
	return ctrl*100 > len(sample)*5
}

// mobParseLineAnchor extracts a 1-based inclusive line range from anchors like
// "L123", "123", "L123-L140", "L123-140", or "L123:45".
func mobParseLineAnchor(anchor string) (startLine, endLine int) {
	s := strings.TrimSpace(anchor)
	if s == "" {
		return 0, 0
	}
	s = strings.TrimPrefix(s, "#")
	if colon := strings.IndexByte(s, ':'); colon > 0 {
		s = s[:colon]
	}
	parseOne := func(tok string) int {
		tok = strings.TrimSpace(tok)
		tok = strings.TrimPrefix(tok, "L")
		tok = strings.TrimPrefix(tok, "l")
		n, err := strconv.Atoi(tok)
		if err != nil || n <= 0 {
			return 0
		}
		return n
	}
	if dash := strings.IndexByte(s, '-'); dash > 0 {
		a := parseOne(s[:dash])
		b := parseOne(s[dash+1:])
		if a > 0 && b >= a {
			return a, b
		}
		if a > 0 {
			return a, a
		}
		return 0, 0
	}
	a := parseOne(s)
	return a, a
}

func (m *MobileApp) renderFilePreviewView() {
	ui.Dynamic(func() {
		m.uiRev.Track()
		p := m.currentPalette()

		m.mu.RLock()
		if m.filePreview == nil || !m.filePreview.open {
			m.mu.RUnlock()
			return
		}
		fp := *m.filePreview
		fp.dirEntries = append([]api.FileTreeEntry(nil), m.filePreview.dirEntries...)
		m.mu.RUnlock()

		barBg := p.CanvasBg
		if p.Dark {
			barBg = p.SidebarBg
		}
		extSafeURL := m.ResolveSafeExternalURL(fp.rawRelURL)

		// MyGo's window root already applies SafeArea() padding (Top & Bottom), so
		// root-tree views like FilePreview must NOT double-stack SafeTop/SafeBottom (P1-15).
		ui.Column().Key("mobile-file-preview-root").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.CanvasBg)).
			Children(func() {
				bar := ui.Row().Key("mobile-file-preview-bar").Style(
					style.Width(style.Fill),
					style.Height(44),
					style.Padding(0, 8),
					style.Gap(6),
					style.Align(style.Center),
					style.Background(barBg),
					style.BorderColor(p.Border),
					style.NoShrink(true),
					style.BorderWidth(0, 0, 1, 0),
				)
				bar.Children(func() {
					backBtn := ui.ButtonBase().Key("mobile-fp-back").
						Style(
							style.Height(34),
							style.Padding(0, 8),
							style.Gap(3),
							style.Radius(8),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
							style.Hover(style.Background(p.CardHover)),
							style.Pressed(style.Background(p.CardHover)),
						).
						Label("返回")
					backBtn.Children(func() {
						mobSVGIcon("chevron-left", 16, p.Orange)
						ui.Text("返回").Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(p.Orange), style.SingleLine(true))
					})
					backBtn.OnClick(func() {
						m.triggerHaptic()
						m.CloseFilePreview()
					})

					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						titleTxt := mobNonEmpty(fp.fileName, "文件预览")
						if fp.lineAnchor != "" {
							titleTxt += " · " + fp.lineAnchor
						}
						ui.Text(titleTxt).
							Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
					})

					if fp.kind == mobFileKindMarkdown && !fp.loading && !fp.isDir && !fp.isBinary && fp.textContent != "" {
						toggleLbl := "源码"
						if fp.showRawMD {
							toggleLbl = "渲染"
						}
						tBtn := ui.ButtonBase().Key("mobile-fp-md-toggle").
							Style(
								style.Height(28),
								style.Padding(0, 9),
								style.Radius(7),
								style.Background(p.WellBg),
								style.BorderWidth(1),
								style.BorderColor(p.Border),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
								style.Hover(style.Background(p.CardHover)),
								style.Pressed(style.Background(p.CardActive)),
							).
							Label(toggleLbl)
						tBtn.Children(func() {
							ui.Text(toggleLbl).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
						})
						tBtn.OnClick(func() {
							m.mu.Lock()
							if m.filePreview != nil {
								m.filePreview.showRawMD = !m.filePreview.showRawMD
							}
							m.mu.Unlock()
							m.notifyUI()
						})
					}

					m.renderCompactTopIconBtn(p, "mobile-fp-copy", "", "copy", "复制内容或路径", false, 0, func() {
						if fp.textContent != "" && !fp.isBinary && !fp.isDir {
							m.copyToClipboard(fp.textContent)
							m.pushToast("已复制文件内容", state.ToastSuccess)
						} else {
							m.copyToClipboard(fp.fullPath)
							m.pushToast("已复制路径", state.ToastInfo)
						}
					})

					if !fp.isDir && extSafeURL != "" {
						m.renderCompactTopIconBtn(p, "mobile-fp-external", "", "external-link", "在浏览器中打开", false, 0, func() {
							m.openOrShareMobileFileExternal(fp.fullPath, fp.fileName, fp.rawRelURL, fp.sessionID, fp.connectionID)
						})
					}
				})

				// Path subtitle strip
				ui.Row().Key("mobile-fp-path-strip").
					Style(style.Width(style.Fill), style.Padding(6, 12), style.Gap(8), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Text(fp.fullPath).
							Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						if fp.isDir {
							mobBadge(fmt.Sprintf("%d 项", len(fp.dirEntries)), p.Orange, p.OrangeSoft)
						} else if fp.rawSize > 0 {
							mobBadge(mobFormatByteSize(fp.rawSize), p.Muted, p.WellBg)
						}
					})

				// Main scrollable content (no duplicate SafeBottom padding — root already insets SafeBottom!)
				ui.ScrollView().Key("mobile-fp-scroll").
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
					Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Padding(12, 14, 20, 14), style.Gap(10)).Children(func() {
							if fp.loading {
								ui.Row().Style(style.Width(style.Fill), style.Padding(32, 12), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
									theme.LiveSpinner(p, 16)
									ui.Text("正在读取文件内容…").Style(style.FontSize(13.5), style.TextColor(p.Muted))
								})
								return
							}

							if fp.errMsg != "" {
								ui.Column().Style(style.Width(style.Fill), style.Padding(14), style.Gap(10), style.Radius(12), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
									ui.Text(fp.errMsg).Style(style.FontSize(13), style.TextColor(p.Red))
									if extSafeURL != "" {
										openBtn := ui.ButtonBase().Key("mobile-fp-err-open").
											Style(style.Height(36), style.Padding(0, 14), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Align(style.Center), style.Cursor(style.CursorPointer)).
											Label("在浏览器中尝试打开")
										openBtn.Children(func() {
											ui.Text("在浏览器中尝试打开").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
										})
										openBtn.OnClick(func() {
											m.openOrShareMobileFileExternal(fp.fullPath, fp.fileName, fp.rawRelURL, fp.sessionID, fp.connectionID)
										})
									}
								})
								return
							}

							// Directory listing view
							if fp.isDir {
								if len(fp.dirEntries) == 0 {
									ui.Box().Style(style.Width(style.Fill), style.Padding(24), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
										ui.Text("此目录为空").Style(style.FontSize(13), style.TextColor(p.Muted))
									})
									return
								}
								for _, entry := range fp.dirEntries {
									entry := entry
									ic := "file"
									icCol := p.Muted
									if entry.IsDir {
										ic = "folder"
										icCol = p.Orange
									} else {
										switch mobClassifyFileKind(entry.Path) {
										case mobFileKindVideo:
											ic = "video"
											icCol = p.Orange
										case mobFileKindImage:
											ic = "image"
											icCol = p.Blue
										case mobFileKindAudio:
											ic = "music"
											icCol = p.Orange
										}
									}
									row := ui.ButtonBase().Key("mobile-fp-dir-"+entry.Path).
										Style(
											style.Width(style.Fill),
											style.Padding(10, 12),
											style.Gap(9),
											style.Radius(11),
											style.Background(p.CardBg),
											style.BorderWidth(1),
											style.BorderColor(p.Border),
											style.Align(style.Center),
											style.Cursor(style.CursorPointer),
											style.Hover(style.Background(p.CardHover)),
											style.Pressed(style.Background(p.CardHover)),
										).
										Label("打开 " + mobNonEmpty(entry.Name, entry.Path))
									row.Children(func() {
										mobSVGIcon(ic, 16, icCol)
										ui.Text(mobNonEmpty(entry.Name, entry.Path)).
											Style(style.Font("monospace"), style.FontSize(12.5), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
										mobSVGIcon("chevron-right", 14, p.Subtle)
									})
									row.OnClick(func() {
										m.openMobileFileTarget(entry.Path, fp.fullPath, fp.sessionID, fp.connectionID)
									})
								}
								return
							}

							// Binary fallback card -> open in WKWebView or native Share/Export
							if fp.isBinary {
								ui.Column().Style(style.Width(style.Fill), style.Padding(18, 16), style.Gap(12), style.Radius(14), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center)).Children(func() {
									mobSVGIcon("package", 28, p.Orange)
									ui.Text("该文件为二进制格式，可直接使用内置浏览器预览或外部打开。").
										Style(style.FontSize(13), style.TextColor(p.Muted))
									ui.Row().Style(style.Gap(10), style.Wrap(true), style.Justify(style.Center)).Children(func() {
										wvBtn := ui.ButtonBase().Key("mobile-fp-open-webview").
											Style(style.Height(38), style.Padding(0, 16), style.Radius(10), style.Background(p.Orange), style.Align(style.Center), style.Cursor(style.CursorPointer)).
											Label("内置预览")
										wvBtn.Children(func() {
											ui.Text("内置预览").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
										})
										wvBtn.OnClick(func() {
											m.openMobileMediaOrDocOverlay(fp.fileName, fp.rawRelURL, fp.fullPath, mobFileKindWebDoc)
										})
										if extSafeURL != "" {
											extBtn := ui.ButtonBase().Key("mobile-fp-open-ext").
												Style(style.Height(38), style.Padding(0, 16), style.Radius(10), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Align(style.Center), style.Cursor(style.CursorPointer)).
												Label("在浏览器中打开")
											extBtn.Children(func() {
												ui.Text("在浏览器中打开").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
											})
											extBtn.OnClick(func() {
												m.openOrShareMobileFileExternal(fp.fullPath, fp.fileName, fp.rawRelURL, fp.sessionID, fp.connectionID)
											})
										}
									})
								})
								return
							}

							if fp.truncated {
								ui.Box().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange)).Children(func() {
									ui.Text("文件较大，当前仅预览前 512 KB；可点右上角「在浏览器中打开」查看完整文件。").
										Style(style.FontSize(11.5), style.TextColor(p.Orange))
								})
							}

							if fp.kind == mobFileKindMarkdown && !fp.showRawMD {
								m.ensureMobileMarkdown(p)
								// Use mdPreviewOpts (ShareSelection: false) so standalone Markdown
								// previews own their selection and support native copy & Copy as Markdown!
								ui.Box().Key("mobile-fp-md-body").
									Style(style.Width(style.Fill), style.Padding(12, 14), style.Radius(12), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border)).
									Children(func() {
										markdown.View(fp.textContent, &m.mdPreviewOpts)
									})
								return
							}

							// Monospace text / subtitle / code viewer with :L123 line anchor highlight & auto-scroll (P2-1)
							startLine, endLine := mobParseLineAnchor(fp.lineAnchor)
							if startLine > 0 && fp.textContent != "" {
								m.renderAnchoredFileLines(p, fp.gen, fp.textContent, startLine, endLine)
								return
							}
							ui.Box().Key("mobile-fp-text-body").
								Style(style.Width(style.Fill), style.Padding(12, 13), style.Radius(12), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).
								Children(func() {
									ui.Text(mobNonEmpty(fp.textContent, "（空文件）")).
										Style(style.Font("monospace"), style.FontSize(12), style.LineHeight(1.55), style.TextColor(p.Ink)).
										Selectable()
								})
						})
					})
			})
	})
}

func (m *MobileApp) renderAnchoredFileLines(p theme.Palette, gen uint64, content string, startLine, endLine int) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if startLine > len(lines) {
		startLine = len(lines)
	}
	if endLine < startLine {
		endLine = startLine
	}
	if endLine > len(lines) {
		endLine = len(lines)
	}
	c := ui.Current()
	ui.Column().Key(fmt.Sprintf("mobile-fp-lines-%d", gen)).
		Style(style.Width(style.Fill), style.Padding(8, 0), style.Radius(12), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder), style.Overflow(style.Clip)).
		Children(func() {
			for i, line := range lines {
				lineNo := i + 1
				highlighted := lineNo >= startLine && lineNo <= endLine
				rowAttrs := []style.Attr{
					style.Width(style.Fill),
					style.Padding(1.5, 10, 1.5, 8),
					style.Gap(8),
					style.Align(style.Start),
				}
				numCol := p.Subtle
				if highlighted {
					rowAttrs = append(rowAttrs,
						style.Background(p.OrangeSoft),
						style.BorderWidth(0, 0, 0, 3),
						style.BorderColor(p.Orange),
					)
					numCol = p.Orange
				}
				rowEl := ui.Row().Key(fmt.Sprintf("mobile-fp-line-%d-%d", gen, lineNo)).Style(rowAttrs...)
				rowEl.Children(func() {
					ui.Text(fmt.Sprintf("%4d", lineNo)).
						Style(style.Font("monospace"), style.FontSize(11), style.LineHeight(1.55), style.TextColor(numCol), style.NoShrink(true))
					displayLine := line
					if displayLine == "" {
						displayLine = " "
					}
					ui.Text(displayLine).
						Style(style.Font("monospace"), style.FontSize(12), style.LineHeight(1.55), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0)).
						Selectable()
				})
				if lineNo == startLine {
					target := rowEl
					if c != nil {
						c.Post(func() {
							target.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Center})
						})
					}
				}
			}
		})
}

func mobFormatByteSize(n int) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
