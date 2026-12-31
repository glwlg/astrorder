package mobile

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"path"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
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
	// Strip trailing :line or :line:col (preserving Windows drive letter C:\...).
	if !strings.HasPrefix(strings.ToLower(s), "file://") {
		if colon := strings.LastIndexByte(s, ':'); colon > 1 {
			tail := s[colon+1:]
			if mobIsDigitsOrLineRange(tail) {
				if anchor == "" {
					anchor = "L" + tail
				}
				s = s[:colon]
				if colon2 := strings.LastIndexByte(s, ':'); colon2 > 1 && mobIsDigitsOrLineRange(s[colon2+1:]) {
					anchor = "L" + s[colon2+1:] + ":" + tail
					s = s[:colon2]
				}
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

// handleMarkdownLink handles tapping any Markdown link on Mobile:
// - http(s):// / mailto: -> external browser
// - file:// / /api/v1/files/raw / workspace paths -> opens native Lightbox (images),
//   WKWebView native media/document viewer (video/audio/PDF/Office/HTML), or native
//   file/directory reader (Markdown/SRT/TXT/code/folders) instead of dead clipboard-only copy!
func (m *MobileApp) handleMarkdownLink(dest string) {
	trimmed := strings.TrimSpace(dest)
	if trimmed == "" {
		return
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		go func(u string) {
			_ = mygo.Shell.OpenExternal(u)
		}(trimmed)
		return
	}
	if mobIsLocalFileLink(trimmed) {
		ws, sid, cid := m.activeSessionFileContext()
		m.openMobileFileTarget(trimmed, ws, sid, cid)
		return
	}
	mygo.Clipboard.WriteText(trimmed)
	m.pushToast("已复制链接："+trimmed, state.ToastInfo)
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
		// Mobile browser WASM has no embedded WKWebView; open authenticated raw media/doc URL directly.
		dark := false
		if m.store != nil {
			m.store.Read(func(st *state.State) { dark = st.Dark })
		}
		fullURL := m.resolveMobileWebURL(rawRelURL, dark, nil)
		if fullURL != "" {
			go func(u string) {
				_ = mygo.Shell.OpenExternal(u)
			}(fullURL)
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
	m.Invalidate()
}

func (m *MobileApp) openMobileFilePreview(fullPath, fileName, anchor, rawRelURL, sessionID, connectionID string, kind mobFileKind) {
	m.closeAllMenusAndSheets()
	m.drawerOpen = false
	m.edgeDragOffset = ui.Point{}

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
	m.Invalidate()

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
			raw = raw[:mobMaxFilePreviewBytes]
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

func mobLooksBinary(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	return !utf8.Valid(sample)
}

func (m *MobileApp) renderFilePreviewView(c *ui.Context, p theme.Palette, snap *mobileSnap) {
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
	extAuthURL := m.resolveMobileWebURL(fp.rawRelURL, snap.Dark, nil)

	ui.Column(c.Key("mobile-file-preview-root")).
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			// Compact iOS top bar matching renderWebOverlayView
			bar := ui.Row(c.Key("mobile-file-preview-bar")).
				FillWidth().
				Height(44+snap.SafeTop).
				Padding(snap.SafeTop, 8, 0, 8).
				Gap(6).
				AlignItems(ui.Center).
				Background(barBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Shrink(0)
			if snap.SafeTop > 0 {
				bar.Margin(-snap.SafeTop, 0, 0, 0)
			}
			bar.Children(func() {
				backBtn := ui.ButtonBase(c.Key("mobile-fp-back")).
					Height(34).
					Padding(0, 8).
					Gap(3).
					Radius(8).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label("返回").
					Shrink(0)
				if backBtn.Pressed() || backBtn.Hovered() {
					backBtn.Background(p.CardHover)
				}
				backBtn.Children(func() {
					mobSVGIcon(c, "chevron-left", 16, p.Orange)
					ui.Text(c, "返回").FontSize(13.5).FontWeight(620).TextColor(p.Orange).SingleLine()
				})
				if backBtn.Clicked() {
					m.triggerHaptic()
					m.CloseFilePreview()
				}

				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					titleTxt := mobNonEmpty(fp.fileName, "文件预览")
					if fp.lineAnchor != "" {
						titleTxt += " · " + fp.lineAnchor
					}
					ui.Text(c, titleTxt).
						FontSize(14.5).
						FontWeight(700).
						TextColor(p.Ink).
						SingleLine().
						Ellipsis("…")
				})

				if fp.kind == mobFileKindMarkdown && !fp.loading && !fp.isDir && !fp.isBinary && fp.textContent != "" {
					toggleLbl := "源码"
					if fp.showRawMD {
						toggleLbl = "渲染"
					}
					tBtn := ui.ButtonBase(c.Key("mobile-fp-md-toggle")).
						Height(28).
						Padding(0, 9).
						Radius(7).
						Background(p.WellBg).
						Border(1, p.Border).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label(toggleLbl).
						Shrink(0)
					tBtn.Children(func() {
						ui.Text(c, toggleLbl).FontSize(12).FontWeight(600).TextColor(p.Ink).SingleLine()
					})
					if tBtn.Clicked() {
						m.mu.Lock()
						if m.filePreview != nil {
							m.filePreview.showRawMD = !m.filePreview.showRawMD
						}
						m.mu.Unlock()
						m.Invalidate()
					}
				}

				m.renderCompactTopIconBtn(c, p, "mobile-fp-copy", "", "copy", "复制内容或路径", false, 0, func() {
					if fp.textContent != "" && !fp.isBinary && !fp.isDir {
						mygo.Clipboard.WriteText(fp.textContent)
						m.pushToast("已复制文件内容", state.ToastSuccess)
					} else {
						mygo.Clipboard.WriteText(fp.fullPath)
						m.pushToast("已复制路径", state.ToastInfo)
					}
				})

				if !fp.isDir && extAuthURL != "" {
					m.renderCompactTopIconBtn(c, p, "mobile-fp-external", "", "external-link", "在浏览器中打开", false, 0, func() {
						go func(u string) {
							_ = mygo.Shell.OpenExternal(u)
						}(extAuthURL)
					})
				}
			})

			// Path subtitle strip
			ui.Row(c.Key("mobile-fp-path-strip")).
				FillWidth().
				Padding(6, 12).
				Gap(8).
				AlignItems(ui.Center).
				Background(p.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Shrink(0).
				Children(func() {
					ui.Text(c, fp.fullPath).
						Font("monospace").
						FontSize(11).
						TextColor(p.Muted).
						Grow(1).
						MinWidth(0).
						SingleLine().
						Ellipsis("…")
					if fp.isDir {
						mobBadge(c, fmt.Sprintf("%d 项", len(fp.dirEntries)), p.Orange, p.OrangeSoft)
					} else if fp.rawSize > 0 {
						mobBadge(c, mobFormatByteSize(fp.rawSize), p.Muted, p.WellBg)
					}
				})

			// Main scrollable content
			ui.Scroll(c.Key("mobile-fp-scroll")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).FillWidth().Padding(12, 14, 24+snap.SafeBottom, 14).Gap(10).Children(func() {
						if fp.loading {
							ui.Row(c).FillWidth().Padding(32, 12).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
								theme.LiveSpinner(c, p, 16)
								ui.Text(c, "正在读取文件内容…").FontSize(13.5).TextColor(p.Muted)
							})
							return
						}

						if fp.errMsg != "" {
							ui.Column(c).FillWidth().Padding(14).Gap(10).Radius(12).Background(p.RedSoft).Border(1, p.Red).Children(func() {
								ui.Text(c, fp.errMsg).FontSize(13).TextColor(p.Red).Wrap()
								if extAuthURL != "" {
									openBtn := ui.ButtonBase(c.Key("mobile-fp-err-open")).
										Height(36).
										Padding(0, 14).
										Radius(9).
										Background(p.CardBg).
										Border(1, p.BorderStrong).
										AlignItems(ui.Center).
										Cursor(ui.CursorPointer).
										Label("在浏览器中尝试打开")
									openBtn.Children(func() {
										ui.Text(c, "在浏览器中尝试打开").FontSize(13).FontWeight(650).TextColor(p.Ink).SingleLine()
									})
									if openBtn.Clicked() {
										go func(u string) { _ = mygo.Shell.OpenExternal(u) }(extAuthURL)
									}
								}
							})
							return
						}

						// Directory listing view
						if fp.isDir {
							if len(fp.dirEntries) == 0 {
								ui.Box(c).FillWidth().Padding(24).Center().Children(func() {
									ui.Text(c, "此目录为空").FontSize(13).TextColor(p.Muted)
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
								row := ui.ButtonBase(c.Key("mobile-fp-dir-"+entry.Path)).
									FillWidth().
									Padding(10, 12).
									Gap(9).
									Radius(11).
									Background(p.CardBg).
									Border(1, p.Border).
									AlignItems(ui.Center).
									Cursor(ui.CursorPointer).
									Label("打开 " + mobNonEmpty(entry.Name, entry.Path))
								if row.Pressed() || row.Hovered() {
									row.Background(p.CardHover)
								}
								row.Children(func() {
									mobSVGIcon(c, ic, 16, icCol)
									ui.Text(c, mobNonEmpty(entry.Name, entry.Path)).
										Font("monospace").
										FontSize(12.5).
										TextColor(p.Ink).
										Grow(1).
										MinWidth(0).
										SingleLine().
										Ellipsis("…")
									mobSVGIcon(c, "chevron-right", 14, p.Subtle)
								})
								if row.Clicked() {
									m.openMobileFileTarget(entry.Path, fp.fullPath, fp.sessionID, fp.connectionID)
								}
							}
							return
						}

						// Binary fallback card -> open in WKWebView or Safari
						if fp.isBinary {
							ui.Column(c).FillWidth().Padding(18, 16).Gap(12).Radius(14).Background(p.CardBg).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
								mobSVGIcon(c, "package", 28, p.Orange)
								ui.Text(c, "该文件为二进制格式，可直接使用内置浏览器预览或外部打开。").
									FontSize(13).TextColor(p.Muted).Wrap()
								ui.Row(c).Gap(10).Wrap().Justify(ui.Center).Children(func() {
									wvBtn := ui.ButtonBase(c.Key("mobile-fp-open-webview")).
										Height(38).
										Padding(0, 16).
										Radius(10).
										Background(p.Orange).
										AlignItems(ui.Center).
										Cursor(ui.CursorPointer).
										Label("内置预览")
									wvBtn.Children(func() {
										ui.Text(c, "内置预览").FontSize(13).FontWeight(650).TextColor(ui.Hex("#FFFFFF")).SingleLine()
									})
									if wvBtn.Clicked() {
										m.openMobileMediaOrDocOverlay(fp.fileName, fp.rawRelURL, fp.fullPath, mobFileKindWebDoc)
									}
									if extAuthURL != "" {
										extBtn := ui.ButtonBase(c.Key("mobile-fp-open-ext")).
											Height(38).
											Padding(0, 16).
											Radius(10).
											Background(p.CardActive).
											Border(1, p.BorderStrong).
											AlignItems(ui.Center).
											Cursor(ui.CursorPointer).
											Label("在浏览器中打开")
										extBtn.Children(func() {
											ui.Text(c, "在浏览器中打开").FontSize(13).FontWeight(600).TextColor(p.Ink).SingleLine()
										})
										if extBtn.Clicked() {
											go func(u string) { _ = mygo.Shell.OpenExternal(u) }(extAuthURL)
										}
									}
								})
							})
							return
						}

						if fp.truncated {
							ui.Box(c).FillWidth().Padding(8, 10).Radius(8).Background(p.OrangeSoft).Border(1, p.Orange).Children(func() {
								ui.Text(c, "文件较大，当前仅预览前 512 KB；可点右上角「在浏览器中打开」查看完整文件。").
									FontSize(11.5).TextColor(p.Orange).Wrap()
							})
						}

						if fp.kind == mobFileKindMarkdown && !fp.showRawMD {
							m.ensureMobileMarkdown(p)
							ui.Box(c.Key("mobile-fp-md-body")).
								FillWidth().
								Padding(12, 14).
								Radius(12).
								Background(p.CardBg).
								Border(1, p.Border).
								Children(func() {
									markdown.View(c, fp.textContent, &m.mdOpts)
								})
							return
						}

						// Clean monospace text / subtitle / code viewer
						ui.Box(c.Key("mobile-fp-text-body")).
							FillWidth().
							Padding(12, 13).
							Radius(12).
							Background(p.CodeBg).
							Border(1, p.CodeBorder).
							Children(func() {
								ui.Text(c, mobNonEmpty(fp.textContent, "（空文件）")).
									Font("monospace").
									FontSize(12).
									LineHeight(1.55).
									TextColor(p.Ink).
									Wrap().
									Selectable()
							})
					})
				})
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
