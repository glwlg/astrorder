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
	KindHTML          = "html"
	KindBrowserMirror = "browser-mirror"
	KindDBX           = "dbx"
	KindExtPage       = "ext-page"
)

// ViewerSpec describes a heavy Web viewer or dynamic ESM extension page mounted
// by Host.View.
type ViewerSpec struct {
	Kind      string
	Title     string
	Subtitle  string
	TargetURL string
	LocalPath string
	PluginID         string
	PageID           string
	Compact          bool // forces sleek 34px Sidecar/narrow toolbar regardless of outer window width
	HideCloseButtons bool // hides redundant 释放视图/关闭 buttons when hosted inside a closable Sidecar tab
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
	case ".mp4", ".webm", ".mov":
		return KindVideo, true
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

// ViewerSpecForFile constructs a ready-to-launch ViewerSpec for any heavy file
// recognized by IsHeavyWebFile. Returns (zero, false) for non-heavy files.
func ViewerSpecForFile(filePath, localPath, sessionID, connectionID string) (ViewerSpec, bool) {
	kind, ok := IsHeavyWebFile(filePath)
	if !ok {
		return ViewerSpec{}, false
	}
	norm := strings.ReplaceAll(strings.TrimSpace(filePath), `\`, "/")
	name := path.Base(norm)
	if name == "" || name == "." || name == "/" {
		name = strings.TrimSpace(filePath)
	}

	q := url.Values{}
	q.Set("path", strings.TrimSpace(filePath))
	q.Set("kind", kind)
	if s := strings.TrimSpace(sessionID); s != "" {
		q.Set("session_id", s)
	}
	if cid := strings.TrimSpace(connectionID); cid != "" {
		q.Set("connection_id", cid)
	}

	spec := ViewerSpec{
		Kind:      kind,
		Title:     name,
		Subtitle:  KindDisplayLabel(kind) + " · " + strings.TrimSpace(filePath),
		TargetURL: "/sidecar-preview?" + q.Encode(),
		LocalPath: strings.TrimSpace(localPath),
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
	case KindHTML:
		return "HTML 预览"
	case KindBrowserMirror:
		return "浏览器镜像"
	case KindDBX:
		return "DBX 数据库工作台"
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
		return "file-code"
	case KindBrowserMirror:
		return "eye"
	case KindDBX:
		return "database"
	case KindExtPage:
		return "prism"
	case KindPPTX, KindDOCX, KindXLSX, KindPDF, KindVideo:
		return "file"
	default:
		return "layers"
	}
}
