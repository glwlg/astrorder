// Package plugins_host implements the Dynamic Plugin & Heavy Web Viewer Host
// for Astrorder MyGo, hosting heavy third-party web views (drawio-viewer,
// excalidraw-viewer, three-viewer, PPTX/DOCX/XLSX/PDF/Video/HTML/BrowserMirror,
// and dynamic /ext-page/:pluginId/:pageId ESM pages) through the lazy on-demand
// internal/bridge.WebHost with crisp Braun ET66 fallback on zero-WebView2 & WASM.
package plugins_host

import (
	"net/url"
	"path"
	"strings"

	"astrorder.dev/mygo/internal/state"
)

// Canonical heavy viewer & plugin page kinds.
const (
	KindDrawIO        = "drawio"
	KindExcalidraw    = "excalidraw"
	KindThree         = "three"
	KindPPTX          = "pptx"
	KindDOCX          = "docx"
	KindXLSX          = "xlsx"
	KindPDF           = "pdf"
	KindVideo         = "video"
	KindAudio         = "audio"
	KindHTML          = "html"
	KindBrowserMirror = "browser-mirror"
	KindDBX           = "dbx"
	KindExtPage       = "ext-page"
	KindWebPlugin     = "web-plugin"
)

// ViewerSpec describes a heavy Web viewer or dynamic ESM extension page mounted
// by Host.View.
type ViewerSpec struct {
	Kind             string
	Title            string
	Subtitle         string
	TargetURL        string
	LocalPath        string
	PluginID         string
	PageID           string
	IconName         string // optional theme icon key override (falls back to KindIconName(Kind))
	Compact          bool   // forces sleek 34px Sidecar/narrow toolbar regardless of outer window width
	HideCloseButtons bool   // hides redundant 释放视图/关闭 buttons when hosted inside a closable Sidecar tab
	HideToolbar      bool   // hides the outer plugins_host wrapper toolbar when embedded cleanly inside Sidecar
}

// IsHeavyWebFile classifies workspace file paths that benefit from heavy Web
// viewing (Office decks/docs/sheets, PDF, Draw.io, Excalidraw, 3D/CAD models,
// video, and standalone HTML) rather than the native code/markdown viewer.
func IsHeavyWebFile(filePath string) (kind string, ok bool) {
	cleaned := strings.TrimSpace(filePath)
	if cleaned == "" {
		return "", false
	}
	if idx := strings.IndexAny(cleaned, "?#"); idx >= 0 {
		cleaned = cleaned[:idx]
	}
	cleaned = strings.ReplaceAll(cleaned, `\`, "/")
	lower := strings.ToLower(path.Base(cleaned))
	if lower == "" || lower == "." || lower == "/" {
		return "", false
	}

	// Compound diagram / whiteboard extensions must be checked before single extensions.
	switch {
	case strings.HasSuffix(lower, ".drawio.xml"),
		strings.HasSuffix(lower, ".drawio.svg"),
		strings.HasSuffix(lower, ".drawio.png"):
		return KindDrawIO, true
	case strings.HasSuffix(lower, ".excalidraw.json"),
		strings.HasSuffix(lower, ".excalidraw.svg"):
		return KindExcalidraw, true
	}

	switch strings.ToLower(path.Ext(lower)) {
	case ".pptx", ".ppt":
		return KindPPTX, true
	case ".docx", ".doc":
		return KindDOCX, true
	case ".xlsx", ".xls":
		return KindXLSX, true
	case ".pdf":
		return KindPDF, true
	case ".drawio", ".dio":
		return KindDrawIO, true
	case ".excalidraw":
		return KindExcalidraw, true
	case ".glb", ".gltf", ".obj", ".stl":
		return KindThree, true
	case ".mp4", ".webm", ".mov", ".m4v", ".ogv", ".mkv":
		return KindVideo, true
	case ".wav", ".mp3", ".m4a", ".ogg", ".flac", ".aac", ".opus":
		return KindAudio, true
	case ".html", ".htm":
		return KindHTML, true
	default:
		return "", false
	}
}

var officialHeavyViewers = []ViewerSpec{
	{
		Kind:      KindDrawIO,
		Title:     "流程图与架构图编辑器",
		Subtitle:  "Draw.io 矢量架构图、泳道图与流程图 (.drawio / .dio)",
		TargetURL: "/ext-page/drawio-viewer/drawio-viewer",
		PluginID:  "drawio-viewer",
		PageID:    "drawio-viewer",
	},
	{
		Kind:      KindExcalidraw,
		Title:     "手绘白板",
		Subtitle:  "Excalidraw 轻量自由手绘白板与拓扑标注 (.excalidraw)",
		TargetURL: "/ext-page/excalidraw-viewer/excalidraw-viewer",
		PluginID:  "excalidraw-viewer",
		PageID:    "excalidraw-viewer",
	},
	{
		Kind:      KindThree,
		Title:     "3D 模型 / CAD 预览",
		Subtitle:  "Three.js WebGL 实时 3D 轨道检视 (.glb / .gltf / .obj / .stl)",
		TargetURL: "/ext-page/three-viewer/three-viewer",
		PluginID:  "three-viewer",
		PageID:    "three-viewer",
	},
}

// OfficialHeavyViewers returns a fresh catalog of Astrorder's official heavy
// Web viewer plugins (drawio-viewer, excalidraw-viewer, three-viewer) so Plugins
// Hub and Sidecar can launch them effortlessly.
func OfficialHeavyViewers() []ViewerSpec {
	out := make([]ViewerSpec, len(officialHeavyViewers))
	copy(out, officialHeavyViewers)
	return out
}

// officialWebViewPluginPages lists the 5 low-frequency official plugin pages
// hosted on-demand via bridge.WebHost (?embed=1&theme=...) so they render the
// 100%-complete original React/ESM UI with zero duplicate chrome and zero idle
// WebView2 RAM when returning to Chat.
var officialWebViewPluginPages = []ViewerSpec{
	{
		Kind:      KindWebPlugin,
		Title:     "消息通道",
		Subtitle:  "微信 iLink / 钉钉 / Telegram 消息通道与路由",
		TargetURL: "/im-bridge?embed=1",
		PluginID:  "im-bridge",
		PageID:    "imBridge",
		IconName:  "wifi",
	},
	{
		Kind:      KindWebPlugin,
		Title:     "工位大厅",
		Subtitle:  "全景 2.5D Live2D 工位实景与协作舞台",
		TargetURL: "/studio?embed=1",
		PluginID:  "workspace-collab-stage",
		PageID:    "studio",
		IconName:  "sparkles",
	},
	{
		Kind:      KindWebPlugin,
		Title:     "网页哨兵",
		Subtitle:  "浏览器插件配对、网页元素监测与 OA 待审批追踪",
		TargetURL: "/web-sentinel?embed=1",
		PluginID:  "web-sentinel",
		PageID:    "webSentinel",
		IconName:  "eye",
	},
	{
		Kind:      KindWebPlugin,
		Title:     "Colab 算力台",
		Subtitle:  "Google Colab GPU 算力池、抢卡队列与托管执行",
		TargetURL: "/colab-compute?embed=1",
		PluginID:  "colab-compute",
		PageID:    "colabCompute",
		IconName:  "lightning",
	},
	{
		Kind:      KindWebPlugin,
		Title:     "识海化身",
		Subtitle:  "全息语音交互球、双全工语音与常驻管家",
		TargetURL: "/noosphere/voice?embed=1",
		PluginID:  "workspace-noosphere-avatar",
		PageID:    "noosphereAvatar",
		IconName:  "mic",
	},
}

// OfficialWebViewPluginPages returns a defensive copy of the 5 official plugin
// pages routed to on-demand WebView (RoutePluginPage).
func OfficialWebViewPluginPages() []ViewerSpec {
	out := make([]ViewerSpec, len(officialWebViewPluginPages))
	copy(out, officialWebViewPluginPages)
	return out
}

// LookupWebViewPluginPage resolves one of the 5 WebView-routed official plugins
// by plugin ID (case-insensitive).
func LookupWebViewPluginPage(pluginID string) (ViewerSpec, bool) {
	pid := strings.ToLower(strings.TrimSpace(pluginID))
	if pid == "" {
		return ViewerSpec{}, false
	}
	for _, spec := range officialWebViewPluginPages {
		if strings.EqualFold(spec.PluginID, pid) {
			return spec, true
		}
	}
	return ViewerSpec{}, false
}

// LookupWebViewPluginByRoute maps legacy native (Route, SubTab) destinations for
// the WebView-routed standalone pages (通道, 工位, 哨兵, 算力) back to their
// canonical WebView ViewerSpec. Core native workspaces (识海 Pulse/Flow/Council/
// Constellation/Codex, 矩阵, 账号, 统计, 会议, 群聊/Bot) always return false.
func LookupWebViewPluginByRoute(route state.Route, subTab string) (ViewerSpec, bool) {
	sub := strings.ToLower(strings.TrimSpace(subTab))
	switch route {
	case state.RouteCollab:
		switch sub {
		case state.CollabTabIMBridge, "im_bridge", "imbridge":
			return LookupWebViewPluginPage("im-bridge")
		case state.CollabTabStage, "studio":
			return LookupWebViewPluginPage("workspace-collab-stage")
		}
	case state.RouteOps:
		switch sub {
		case state.OpsTabWebSentinel, "sentinel", "web_sentinel":
			return LookupWebViewPluginPage("web-sentinel")
		case state.OpsTabColab, "colab-compute":
			return LookupWebViewPluginPage("colab-compute")
		}
	}
	return ViewerSpec{}, false
}

// ViewerSpecForFile constructs a ready-to-launch ViewerSpec for any heavy file
// recognized by IsHeavyWebFile. Returns (zero, false) for non-heavy files.
func ViewerSpecForFile(filePath, localPath, sessionID, connectionID string) (ViewerSpec, bool) {
	trimmedFile := strings.TrimSpace(filePath)
	resolvedPath := strings.TrimSpace(localPath)
	if resolvedPath == "" {
		resolvedPath = trimmedFile
	}
	detectTarget := trimmedFile
	explicitName := ""
	if strings.HasPrefix(resolvedPath, "/api/v1/attachments/") {
		if parsed, err := url.Parse(resolvedPath); err == nil {
			if n := strings.TrimSpace(parsed.Query().Get("name")); n != "" {
				explicitName = n
				detectTarget = n
			}
			resolvedPath = parsed.Path
		}
	}
	kind, ok := IsHeavyWebFile(detectTarget)
	if !ok {
		return ViewerSpec{}, false
	}
	name := explicitName
	if name == "" {
		norm := strings.ReplaceAll(trimmedFile, `\`, "/")
		name = path.Base(norm)
		if name == "" || name == "." || name == "/" {
			name = trimmedFile
		}
	}

	q := url.Values{}
	q.Set("path", resolvedPath)
	if strings.HasPrefix(resolvedPath, "/api/v1/attachments/") && name != "" {
		q.Set("name", name)
	}
	if s := strings.TrimSpace(sessionID); s != "" {
		q.Set("session_id", s)
	}
	if cid := strings.TrimSpace(connectionID); cid != "" {
		q.Set("connection_id", cid)
	}

	// HTML files render natively and directly in WebView2 via /api/v1/files/raw —
	// zero React SPA boot, zero double-iframe nesting, and zero wasted chrome!
	targetURL := ""
	if kind == KindHTML {
		targetURL = "/api/v1/files/raw?" + q.Encode()
	} else {
		q.Set("kind", kind)
		q.Set("embed", "1")
		targetURL = "/sidecar-preview?" + q.Encode()
	}

	spec := ViewerSpec{
		Kind:      kind,
		Title:     name,
		Subtitle:  KindDisplayLabel(kind) + " · " + resolvedPath,
		TargetURL: targetURL,
		LocalPath: resolvedPath,
	}
	switch kind {
	case KindDrawIO:
		spec.PluginID = "drawio-viewer"
		spec.PageID = "drawio-viewer"
	case KindExcalidraw:
		spec.PluginID = "excalidraw-viewer"
		spec.PageID = "excalidraw-viewer"
	case KindThree:
		spec.PluginID = "three-viewer"
		spec.PageID = "three-viewer"
	}
	return spec, true
}

// ViewerSpecForPluginPage constructs a ViewerSpec targeting a dynamic ESM
// extension page at /ext-page/:pluginId/:pageId.
func ViewerSpecForPluginPage(pluginID, pageID, title, subtitle string) ViewerSpec {
	pid := strings.TrimSpace(pluginID)
	pg := strings.TrimSpace(pageID)
	if pg == "" {
		pg = pid
	}
	t := strings.TrimSpace(title)
	if t == "" {
		t = pid
	}
	if t == "" {
		t = "扩展页面"
	}
	sub := strings.TrimSpace(subtitle)
	if sub == "" && pid != "" {
		sub = "动态 ESM 扩展页面 · " + pid
	}
	target := ""
	if pid != "" {
		target = "/ext-page/" + url.PathEscape(pid) + "/" + url.PathEscape(pg)
	}
	return ViewerSpec{
		Kind:      KindExtPage,
		Title:     t,
		Subtitle:  sub,
		TargetURL: target,
		PluginID:  pid,
		PageID:    pg,
	}
}

// KindDisplayLabel returns a concise human-readable Chinese label for a viewer kind.
func KindDisplayLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case KindDrawIO:
		return "Draw.io 流程图"
	case KindExcalidraw:
		return "Excalidraw 白板"
	case KindThree:
		return "3D / CAD 模型"
	case KindPPTX:
		return "PPTX 演示文稿"
	case KindDOCX:
		return "DOCX 文档"
	case KindXLSX:
		return "XLSX 电子表格"
	case KindPDF:
		return "PDF 文档"
	case KindVideo:
		return "视频媒体"
	case KindAudio:
		return "音频媒体"
	case KindHTML:
		return "HTML 预览"
	case KindBrowserMirror:
		return "浏览器镜像"
	case KindDBX:
		return "DBX 数据库工作台"
	case KindWebPlugin:
		return "官方插件 Web 视图"
	case KindExtPage:
		return "扩展插件页面"
	default:
		return "重型 Web 视图"
	}
}

// KindIconName maps a viewer kind to an embedded SVG icon key in internal/theme.
func KindIconName(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case KindDrawIO:
		return "layers"
	case KindExcalidraw:
		return "edit"
	case KindThree:
		return "cube"
	case KindHTML:
		return "globe"
	case KindBrowserMirror:
		return "eye"
	case KindDBX:
		return "database"
	case KindWebPlugin:
		return "layers"
	case KindExtPage:
		return "prism"
	case KindXLSX:
		return "layout-dashboard"
	case KindPDF:
		return "book"
	case KindVideo:
		return "video"
	case KindPPTX, KindDOCX:
		return "file"
	case KindAudio:
		return "music"
	default:
		return "layers"
	}
}
