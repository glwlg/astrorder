package chat

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// --- File chip classification & Sidecar routing ---

type fileChipMeta struct {
	SVGIcon     string
	ViewerTitle string
	Tooltip     string
	SidecarTab  state.SidecarTab
	IsImage     bool
	IsHeavy     bool
	AccentKind  string // "video" | "audio" | "pdf" | "word" | "sheet" | "ppt" | "diagram" | "html" | "code" | "config" | "doc" | "image" | "file"
}

func fileExtLower(nameOrPath string) string {
	clean := strings.ToLower(strings.TrimSpace(nameOrPath))
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	clean = strings.ReplaceAll(clean, `\`, "/")
	base := path.Base(clean)
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return ".env"
	}
	return path.Ext(base)
}

func isDrawioOrExcalidrawFile(nameOrPath string) bool {
	lower := strings.ToLower(strings.TrimSpace(nameOrPath))
	if idx := strings.IndexAny(lower, "?#"); idx >= 0 {
		lower = lower[:idx]
	}
	return strings.HasSuffix(lower, ".drawio") ||
		strings.HasSuffix(lower, ".dio") ||
		strings.HasSuffix(lower, ".drawio.xml") ||
		strings.HasSuffix(lower, ".drawio.svg") ||
		strings.HasSuffix(lower, ".drawio.png") ||
		strings.HasSuffix(lower, ".excalidraw") ||
		strings.HasSuffix(lower, ".excalidraw.json") ||
		strings.HasSuffix(lower, ".excalidraw.svg")
}

// isImageFilename reports whether nameOrPath represents a viewable image file
// (excluding compound diagram SVGs like .drawio.svg / .excalidraw.svg).
func isImageFilename(nameOrPath string) bool {
	if isDrawioOrExcalidrawFile(nameOrPath) {
		return false
	}
	switch fileExtLower(nameOrPath) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".ico", ".avif", ".apng":
		return true
	default:
		return false
	}
}

// classifyFileChip maps a filename/path + optional MIME type to its exact
// WebView-parity icon, accent kind, tooltip, and target Sidecar tab.
func classifyFileChip(name, mediaType string) fileChipMeta {
	displayName := strings.TrimSpace(name)
	if displayName == "" {
		displayName = "文件"
	}
	ext := fileExtLower(displayName)
	mt := strings.ToLower(strings.TrimSpace(mediaType))

	// Compound diagram files take precedence over .svg/.xml/.json/.png
	if isDrawioOrExcalidrawFile(displayName) {
		return fileChipMeta{
			SVGIcon:     "prism",
			ViewerTitle: "图表",
			Tooltip:     "在右侧打开图表：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "diagram",
		}
	}

	// Video (.mp4/.mov/.webm/.m4v/.ogv/.mkv or video/*) -> 视频审片台
	switch ext {
	case ".mp4", ".mov", ".webm", ".m4v", ".ogv", ".mkv":
		return fileChipMeta{
			SVGIcon:     "video",
			ViewerTitle: "视频审片台",
			Tooltip:     "在右侧打开视频审片台：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "video",
		}
	}
	if strings.HasPrefix(mt, "video/") {
		return fileChipMeta{
			SVGIcon:     "video",
			ViewerTitle: "视频审片台",
			Tooltip:     "在右侧打开视频审片台：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "video",
		}
	}

	// Audio (.wav/.mp3/.m4a/.ogg/.flac/.aac/.opus or audio/*) -> 音频试听器
	switch ext {
	case ".wav", ".mp3", ".m4a", ".ogg", ".flac", ".aac", ".opus":
		return fileChipMeta{
			SVGIcon:     "music",
			ViewerTitle: "音频试听器",
			Tooltip:     "在右侧打开音频试听器：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "audio",
		}
	}
	if strings.HasPrefix(mt, "audio/") {
		return fileChipMeta{
			SVGIcon:     "music",
			ViewerTitle: "音频试听器",
			Tooltip:     "在右侧打开音频试听器：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "audio",
		}
	}

	// PDF -> PDF 阅读器
	if ext == ".pdf" || mt == "application/pdf" {
		return fileChipMeta{
			SVGIcon:     "book",
			ViewerTitle: "PDF 阅读器",
			Tooltip:     "在右侧打开 PDF 阅读器：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "pdf",
		}
	}

	// Word -> Word 文档查看器
	if ext == ".docx" || ext == ".doc" || strings.Contains(mt, "wordprocessingml") {
		return fileChipMeta{
			SVGIcon:     "file",
			ViewerTitle: "Word 文档查看与比对器",
			Tooltip:     "在右侧打开 Word 文档：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "word",
		}
	}

	// Excel / CSV -> Excel / CSV 表格查看器
	if ext == ".xlsx" || ext == ".xls" || ext == ".csv" || ext == ".tsv" || strings.Contains(mt, "spreadsheetml") || mt == "text/csv" {
		tab := state.SidecarPreview
		heavy := ext == ".xlsx" || ext == ".xls" || strings.Contains(mt, "spreadsheetml")
		if !heavy {
			tab = state.SidecarFiles
		}
		return fileChipMeta{
			SVGIcon:     "layout-dashboard",
			ViewerTitle: "Excel / CSV 表格查看器",
			Tooltip:     "在右侧打开电子表格：" + displayName,
			SidecarTab:  tab,
			IsHeavy:     heavy,
			AccentKind:  "sheet",
		}
	}

	// PowerPoint -> PPT 演示预览
	if ext == ".pptx" || ext == ".ppt" || strings.Contains(mt, "presentationml") {
		return fileChipMeta{
			SVGIcon:     "layers",
			ViewerTitle: "PPT 演示预览",
			Tooltip:     "在右侧打开 PPT 演示预览：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "ppt",
		}
	}

	// 3D models -> 3D 模型预览
	switch ext {
	case ".glb", ".gltf", ".obj", ".stl":
		return fileChipMeta{
			SVGIcon:     "cube",
			ViewerTitle: "3D 模型预览",
			Tooltip:     "在右侧打开 3D 模型预览：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "diagram",
		}
	}

	// HTML -> HTML 页面预览
	if ext == ".html" || ext == ".htm" || mt == "text/html" {
		return fileChipMeta{
			SVGIcon:     "globe",
			ViewerTitle: "HTML 页面预览",
			Tooltip:     "在右侧打开 HTML 页面预览：" + displayName,
			SidecarTab:  state.SidecarPreview,
			IsHeavy:     true,
			AccentKind:  "html",
		}
	}

	// Mermaid diagram
	if ext == ".mmd" || ext == ".mermaid" || mt == "text/vnd.mermaid" {
		return fileChipMeta{
			SVGIcon:     "prism",
			ViewerTitle: "Mermaid 架构图",
			Tooltip:     "在右侧打开 Mermaid 架构图：" + displayName,
			SidecarTab:  state.SidecarFiles,
			AccentKind:  "diagram",
		}
	}

	// Image
	if isImageFilename(displayName) || strings.HasPrefix(mt, "image/") {
		return fileChipMeta{
			SVGIcon:     "image",
			ViewerTitle: "图片查看器",
			Tooltip:     "查看图片：" + displayName,
			SidecarTab:  state.SidecarFiles,
			IsImage:     true,
			AccentKind:  "image",
		}
	}

	// Diff / Patch
	if ext == ".diff" || ext == ".patch" || mt == "text/x-diff" {
		return fileChipMeta{
			SVGIcon:     "file-diff",
			ViewerTitle: "代码变更比对",
			Tooltip:     "在右侧打开代码变更：" + displayName,
			SidecarTab:  state.SidecarFiles,
			AccentKind:  "code",
		}
	}

	// Config files
	switch ext {
	case ".json", ".yaml", ".yml", ".toml", ".ini", ".env", ".conf", ".cfg", ".properties", ".xml":
		return fileChipMeta{
			SVGIcon:     "braces",
			ViewerTitle: "代码与文本编辑器",
			Tooltip:     "在右侧打开配置文件：" + displayName,
			SidecarTab:  state.SidecarFiles,
			AccentKind:  "config",
		}
	}

	// Docs / Markdown / Text
	switch ext {
	case ".md", ".markdown", ".txt", ".log":
		return fileChipMeta{
			SVGIcon:     "book",
			ViewerTitle: "文档阅读器",
			Tooltip:     "在右侧打开文档：" + displayName,
			SidecarTab:  state.SidecarFiles,
			AccentKind:  "doc",
		}
	}

	// SQL query & migration scripts
	switch ext {
	case ".sql", ".ddl", ".psql", ".plpgsql", ".plsql", ".tsql":
		return fileChipMeta{
			SVGIcon:     "database",
			ViewerTitle: "SQL 查询脚本",
			Tooltip:     "在右侧打开 SQL 脚本：" + displayName,
			SidecarTab:  state.SidecarFiles,
			AccentKind:  "sql",
		}
	}

	// Source code files
	switch ext {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".rs", ".c", ".cpp", ".h", ".hpp",
		".java", ".kt", ".swift", ".cs", ".rb", ".php", ".sh", ".bash", ".zsh", ".ps1",
		".css", ".scss", ".less", ".vue", ".svelte", ".proto", ".graphql", ".tf",
		".dockerfile", ".makefile":
		return fileChipMeta{
			SVGIcon:     "file-code",
			ViewerTitle: "代码与文本编辑器",
			Tooltip:     "在右侧打开代码文件：" + displayName,
			SidecarTab:  state.SidecarFiles,
			AccentKind:  "code",
		}
	}

	return fileChipMeta{
		SVGIcon:     "file",
		ViewerTitle: "文件预览",
		Tooltip:     "在右侧打开文件：" + displayName,
		SidecarTab:  state.SidecarFiles,
		AccentKind:  "file",
	}
}

func accentColorForFileChip(p theme.Palette, kind string) style.Color {
	switch kind {
	case "video", "audio", "diagram":
		return p.Violet
	case "pdf":
		return p.Red
	case "word", "code", "html":
		return p.Blue
	case "sheet", "sql":
		return p.Emerald
	case "ppt":
		return p.Orange
	case "config":
		return p.Amber
	case "image":
		return p.Blue
	default:
		return p.Muted
	}
}

// --- Safe Attachment URL Validation (Transcript.images.test.tsx 1:1) ---

var safeDataImageRe = regexp.MustCompile(`^data:image/(?:png|jpeg|gif|webp);base64,[A-Za-z0-9+/]+={0,2}$`)

// isSafeAttachmentURL mirrors frontend/src/domain/attachmentHref.ts:
// only allows safe raster data:image/(png|jpeg|gif|webp);base64,... URLs or
// same-origin relative paths (/api/... or /...). Rejects javascript:,
// data:text/html, data:image/svg+xml, raw file://, and external URLs.
func isSafeAttachmentURL(rawURL, mediaType string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return false
	}
	lower := strings.ToLower(u)
	if strings.HasPrefix(lower, "data:") {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(mediaType)), "image/") && mediaType != "" {
			return false
		}
		return safeDataImageRe.MatchString(u)
	}
	if strings.HasPrefix(lower, "javascript:") ||
		strings.HasPrefix(lower, "vbscript:") ||
		strings.HasPrefix(lower, "file:") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(u, "//") {
		return false
	}
	// Relative same-origin path (/api/v1/..., /attachments/...)
	return strings.HasPrefix(u, "/")
}

// isSafeMarkdownLinkURL rejects executable schemes (javascript:, vbscript:, data:text/html)
// and protocol-relative URLs (//evil.example) while allowing http(s), mailto, anchors,
// relative paths, and local file:// paths.
func isSafeMarkdownLinkURL(raw string) bool {
	u := strings.TrimSpace(raw)
	if u == "" {
		return false
	}
	lower := strings.ToLower(u)
	if strings.HasPrefix(lower, "javascript:") ||
		strings.HasPrefix(lower, "vbscript:") ||
		strings.HasPrefix(lower, "data:text/html") ||
		strings.HasPrefix(u, "//") {
		return false
	}
	return true
}

// --- Message Classification & Normalization ---

// normalizeMessagePresentation mirrors frontend/src/domain/messagePresentation.ts:
// older Codex projections store native item types in Kind.
func normalizeMessagePresentation(m api.Message) api.Message {
	switch m.Kind {
	case "reasoning":
		m.Role = "assistant"
		m.Kind = "thinking"
	case "userMessage":
		m.Role = "user"
		m.Kind = "message"
	case "agentMessage", "plan":
		m.Role = "assistant"
		m.Kind = "message"
	}
	return m
}

func isMessageActivity(m api.Message) bool {
	return m.Kind == "thinking" || m.Kind == "reasoning" || m.Kind == "tool" || m.Role == "tool" || (m.Role != "user" && len(m.Tool) > 0 && strings.TrimSpace(m.EffectiveText()) == "")
}

// isCompactionMessage mirrors frontend/src/features/chat/CompactionDivider.tsx.
func isCompactionMessage(m api.Message) bool {
	if m.Tool != nil {
		if tn, _ := m.Tool["name"].(string); tn == "contextCompaction" || tn == "compaction" {
			return true
		}
	}
	trimmed := strings.TrimSpace(m.EffectiveText())
	if trimmed == "" {
		return false
	}
	upper := strings.ToUpper(trimmed)
	if strings.HasPrefix(upper, "[CONTEXT COMPACTION") {
		return true
	}
	if strings.HasPrefix(trimmed, "正在压缩上下文") ||
		strings.HasPrefix(trimmed, "上下文压缩完成") ||
		strings.HasPrefix(trimmed, "上下文压缩失败") ||
		strings.HasPrefix(trimmed, "上下文压缩状态未确认") {
		return true
	}
	return false
}

// isModelChangeNotice matches MessageBody.tsx line 68.
func isModelChangeNotice(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "[System: The active model for this chat has changed to ")
}

// isHandoffMessage detects session handoff summary envelopes.
func isHandoffMessage(m api.Message) bool {
	if strings.EqualFold(strings.TrimSpace(m.Kind), "handoff") {
		return true
	}
	trimmed := strings.TrimSpace(m.EffectiveText())
	if trimmed == "" {
		return false
	}
	upper := strings.ToUpper(trimmed)
	return strings.HasPrefix(upper, "[HANDOFF") ||
		strings.HasPrefix(upper, "[SESSION HANDOFF") ||
		strings.HasPrefix(trimmed, "<!-- astrorder:handoff -->") ||
		strings.HasPrefix(trimmed, "# Handoff Summary") ||
		strings.HasPrefix(trimmed, "## Handoff Summary")
}

func hasVisibleMessageContent(m api.Message) bool {
	if strings.TrimSpace(m.EffectiveText()) != "" {
		return true
	}
	if len(m.Attachments) > 0 {
		return true
	}
	if len(m.Tool) > 0 {
		return true
	}
	if m.Delivery == "async" && len(m.Questions) > 0 {
		return true
	}
	if strings.TrimSpace(m.Thinking) != "" || strings.TrimSpace(m.Reasoning) != "" || strings.TrimSpace(m.Error) != "" {
		return true
	}
	return false
}

// --- Code Comment Directives (CodeCommentsBlock.tsx 1:1) ---

type codeCommentItem struct {
	Title    string
	Body     string
	File     string
	Start    int
	End      int
	Priority int // -1 when unspecified (displays as P2)
}

var (
	codeCommentBlockRe = regexp.MustCompile(`::code-comment\{((?:[^}"']|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')*)\}`)
	codeCommentAttrRe  = regexp.MustCompile(`(?i)(?:^|\s)(title|body|file|start|end|priority)\s*=\s*(?:"((?:\\.|[^"\\])*)"|'((?:\\.|[^'\\])*)'|([^\s}]+))`)
	multiBlankLinesRe  = regexp.MustCompile(`\n{3,}`)
	priorityPrefixRe   = regexp.MustCompile(`(?i)^\[P\d+\]\s*`)
)

func unescapeCodeCommentAttr(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\'' || s[i+1] == '\\') {
			b.WriteByte(s[i+1])
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func cleanCodeCommentFilePath(file string) string {
	s := strings.TrimSpace(file)
	s = strings.TrimPrefix(s, "<>")
	s = strings.TrimPrefix(s, "</>")
	s = strings.TrimPrefix(s, "<")
	s = strings.TrimSuffix(s, "[代码]")
	s = strings.TrimSuffix(s, "[code]")
	s = strings.Trim(strings.TrimSpace(s), "`'\"")
	return strings.TrimSpace(s)
}

func displayCodeCommentFile(cleanPath string, start, end int) string {
	norm := strings.ReplaceAll(cleanPath, `\`, "/")
	parts := strings.Split(norm, "/")
	var nonEmpty []string
	for _, p := range parts {
		if p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	short := cleanPath
	if len(nonEmpty) > 2 {
		short = strings.Join(nonEmpty[len(nonEmpty)-2:], "/")
	}
	if start > 0 {
		if end > 0 && end != start {
			return fmt.Sprintf("%s:%d-%d", short, start, end)
		}
		return fmt.Sprintf("%s:%d", short, start)
	}
	return short
}

func extractCodeComments(rawText string) (comments []codeCommentItem, cleanText string) {
	if !strings.Contains(rawText, "::code-comment{") {
		return nil, rawText
	}
	clean := codeCommentBlockRe.ReplaceAllStringFunc(rawText, func(match string) string {
		sub := codeCommentBlockRe.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		attrs := make(map[string]string, 6)
		for _, am := range codeCommentAttrRe.FindAllStringSubmatch(sub[1], -1) {
			if len(am) < 5 {
				continue
			}
			key := strings.ToLower(am[1])
			val := am[2]
			if val == "" {
				val = am[3]
			}
			if val == "" {
				val = am[4]
			}
			attrs[key] = unescapeCodeCommentAttr(val)
		}
		title := attrs["title"]
		body := attrs["body"]
		file := attrs["file"]
		if title != "" || body != "" || file != "" {
			if title == "" {
				title = "未命名注释"
			}
			item := codeCommentItem{
				Title:    title,
				Body:     body,
				File:     file,
				Priority: -1,
			}
			if n, err := strconv.Atoi(attrs["start"]); err == nil {
				item.Start = n
			}
			if n, err := strconv.Atoi(attrs["end"]); err == nil {
				item.End = n
			}
			if n, err := strconv.Atoi(attrs["priority"]); err == nil {
				item.Priority = n
			}
			comments = append(comments, item)
		}
		return ""
	})
	clean = strings.TrimSpace(multiBlankLinesRe.ReplaceAllString(clean, "\n\n"))
	return comments, clean
}

// --- Message Body Parsing (MessageBody.tsx 1:1 + ALL Prompt Wrappers) ---

type extractedFileRef struct {
	ID         string
	Name       string
	Path       string // local or workspace file path (for Sidecar open)
	URL        string // optional /api/v1/... URL
	MediaType  string
	Size       int64
	Attachment *api.Attachment // non-nil when backed by msg.Attachments
}

type quotedBlock struct {
	Header string
	Body   string
}

type parsedMessageBody struct {
	CleanText       string
	OriginalText    string
	ExtractedImages []inlineImageRef
	ExtractedFiles  []extractedFileRef
	Visualizations  []string
	CodeComments    []codeCommentItem
	Quoted          *quotedBlock
	SkillBadges     []string
	IsInterrupted   bool
	IsModelNotice   bool
	IsCompaction    bool
	IsLongFoldable  bool
	LongPreview     string
	LongRuneCount   int
}

var (
	mentionedFileHeadingRe = regexp.MustCompile(`(?m)^##\s+([^\r\n:]+?):\s+([^\r\n]+)$`)
	imgTagPathRe           = regexp.MustCompile(`(?i)<image\s+[^>]*path=["']([^"']+)["']`)
	attachedFileTagRe      = regexp.MustCompile(`(?is)<attached_file\b([^>]*)>(.*?)</attached_file>`)
	attachedFilesWrapRe    = regexp.MustCompile(`(?is)<attached_files\b[^>]*>(.*?)</attached_files>`)
	xmlFileTagRe           = regexp.MustCompile(`(?is)<file\b([^>]*)>(.*?)</file>`)
	xmlAttrNameRe          = regexp.MustCompile(`(?i)\bname\s*=\s*["']([^"']+)["']`)
	xmlAttrPathRe          = regexp.MustCompile(`(?i)\bpath\s*=\s*["']([^"']+)["']`)
	skillTagRe             = regexp.MustCompile(`(?is)<skill\b([^>]*)>(.*?)</skill>`)
	skillBracketLineRe     = regexp.MustCompile(`(?i)^\[Skill:\s*([^\]]+)\]$`)
	worktreeContextTagRe   = regexp.MustCompile(`(?is)<(?:worktree_context|office_context|system_notice|system-reminder)\b[^>]*>.*?</(?:worktree_context|office_context|system_notice|system-reminder)>`)
	htmlCommentDirectiveRe = regexp.MustCompile(`(?s)<!--\s*astrorder:[^>]*-->`)
	quotedEnvelopeRe       = regexp.MustCompile(`(?is)^\[(?:Quoted(?:\s+(?:message|from|reply))?|引用)(?:\s*[:：]\s*|\s+)([^\]]+)\]\s*\n?([\s\S]*)$`)
)

// longMessagePreview mirrors MessageBody.tsx lines 18-24:
// folds user messages exceeding 4000 runes OR 40 newlines, returning an 8-line / 600-rune preview.
func longMessagePreview(value string) (preview string, runeCount int, foldable bool) {
	runes := []rune(value)
	runeCount = len(runes)
	newlines := strings.Count(value, "\n")
	if runeCount <= 4000 && newlines < 40 {
		return "", runeCount, false
	}
	capped := runes
	if len(capped) > 600 {
		capped = capped[:600]
	}
	head := string(capped)
	lines := strings.SplitN(head, "\n", 9)
	if len(lines) > 8 {
		lines = lines[:8]
	}
	return strings.TrimRight(strings.Join(lines, "\n"), " \t\r\n"), runeCount, true
}

func normalizePathKey(p string) string {
	s := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), `\`, "/"), "/")
	if len(s) >= 2 && s[1] == ':' {
		return strings.ToLower(s)
	}
	return s
}

func baseNameOfPath(p string) string {
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), `\`, "/"), "/")
	b := path.Base(norm)
	if b == "" || b == "." || b == "/" {
		return strings.TrimSpace(p)
	}
	return b
}

// parseUserMessageBody implements 1:1 MessageBody.tsx user-message normalization:
// strips `# Files mentioned by the user:` + `## My request:`, `<USER_REQUEST>`,
// `<attached_file>`, `[Image attached at: ...]`, `@image:...`, `[Quoted ...]`,
// skill/worktree/office wrappers, and `::code-comment{...}`, while merging and
// deduplicating extracted image/file references against msg.Attachments.
func parseUserMessageBody(msg api.Message, sess api.Session) parsedMessageBody {
	raw := strings.ReplaceAll(msg.EffectiveText(), "\r\n", "\n")
	res := parsedMessageBody{
		OriginalText: raw,
	}

	trimmedRaw := strings.TrimSpace(raw)
	if isCompactionMessage(msg) {
		res.IsCompaction = true
		res.CleanText = trimmedRaw
		return res
	}
	if isModelChangeNotice(trimmedRaw) {
		res.IsModelNotice = true
		res.CleanText = trimmedRaw
		return res
	}

	// Build attachment lookup maps for deduplication & path enrichment.
	attachedImageNames := make(map[string]bool, len(msg.Attachments))
	attachedFileByName := make(map[string]int) // lowercase name -> index in res.ExtractedFiles
	seenFilePaths := make(map[string]bool)
	seenImgPaths := make(map[string]bool)

	for _, a := range msg.Attachments {
		aCopy := a
		lowerName := strings.ToLower(strings.TrimSpace(a.Name))
		if a.IsImage() {
			if lowerName != "" {
				attachedImageNames[lowerName] = true
			}
			continue
		}
		if lowerName != "" {
			attachedFileByName[lowerName] = len(res.ExtractedFiles)
		}
		fp := strings.TrimSpace(a.SourcePath)
		if fp != "" {
			seenFilePaths[normalizePathKey(fp)] = true
		}
		res.ExtractedFiles = append(res.ExtractedFiles, extractedFileRef{
			ID:         a.ID,
			Name:       a.Name,
			Path:       fp,
			URL:        a.URL,
			MediaType:  a.MediaType,
			Size:       a.Size,
			Attachment: &aCopy,
		})
	}

	addExtractedImage := func(name, rawPath string) {
		p := strings.TrimSpace(rawPath)
		if p == "" {
			return
		}
		if name == "" {
			name = baseNameOfPath(p)
		}
		if name == "" {
			name = "image.png"
		}
		if attachedImageNames[strings.ToLower(name)] {
			return
		}
		fullPath := resolveInlinePathWithWorkspace(parseLocalFileHref(p), sess.Workspace)
		norm := normalizePathKey(fullPath)
		if seenImgPaths[norm] {
			return
		}
		seenImgPaths[norm] = true
		res.ExtractedImages = append(res.ExtractedImages, inlineImageRef{
			Label:    name,
			Filename: name,
			FullPath: fullPath,
			URL:      buildFilesRawAPIURL(fullPath, sess.ID, sess.ConnectionID),
			CacheKey: "file:" + norm,
		})
	}

	addExtractedFile := func(name, rawPath string) {
		p := strings.TrimSpace(rawPath)
		n := strings.TrimSpace(name)
		if n == "" && p != "" {
			n = baseNameOfPath(p)
		}
		if n == "" || p == "" {
			return
		}
		fullPath := resolveInlinePathWithWorkspace(parseLocalFileHref(p), sess.Workspace)
		norm := normalizePathKey(fullPath)
		lowerName := strings.ToLower(n)

		// Deduplicate against msg.Attachments (and enrich missing SourcePath on the attachment chip!).
		if idx, exists := attachedFileByName[lowerName]; exists {
			if res.ExtractedFiles[idx].Path == "" && fullPath != "" {
				res.ExtractedFiles[idx].Path = fullPath
				seenFilePaths[norm] = true
			}
			return
		}
		if seenFilePaths[norm] {
			return
		}
		seenFilePaths[norm] = true
		attachedFileByName[lowerName] = len(res.ExtractedFiles)
		res.ExtractedFiles = append(res.ExtractedFiles, extractedFileRef{
			ID:   "ref-" + norm,
			Name: n,
			Path: fullPath,
			URL:  buildFilesRawAPIURL(fullPath, sess.ID, sess.ConnectionID),
		})
	}

	text := raw

	// 1. Parse <attached_file ...> / <attached_files> / <file path="..."> XML wrappers (outside fences)
	// before unwrapping <USER_REQUEST> so sibling attachment/skill tags are never discarded.
	extractXMLFiles := func(s string) string {
		handleTag := func(attrs string) {
			var fname, fpath string
			if m := xmlAttrNameRe.FindStringSubmatch(attrs); len(m) >= 2 {
				fname = strings.TrimSpace(m[1])
			}
			if m := xmlAttrPathRe.FindStringSubmatch(attrs); len(m) >= 2 {
				fpath = strings.TrimSpace(m[1])
			}
			if fpath == "" && fname == "" {
				return
			}
			if fname == "" {
				fname = baseNameOfPath(fpath)
			}
			if isImageFilename(fname) || isImageFilename(fpath) {
				addExtractedImage(fname, fpath)
			} else {
				addExtractedFile(fname, fpath)
			}
		}
		if strings.Contains(strings.ToLower(s), "<attached_file") {
			s = attachedFileTagRe.ReplaceAllStringFunc(s, func(m string) string {
				sub := attachedFileTagRe.FindStringSubmatch(m)
				if len(sub) >= 2 {
					handleTag(sub[1])
				}
				return ""
			})
			s = attachedFilesWrapRe.ReplaceAllStringFunc(s, func(m string) string {
				sub := attachedFilesWrapRe.FindStringSubmatch(m)
				if len(sub) >= 2 {
					for _, fm := range xmlFileTagRe.FindAllStringSubmatch(sub[1], -1) {
						if len(fm) >= 2 {
							handleTag(fm[1])
						}
					}
				}
				return ""
			})
		}
		if strings.Contains(strings.ToLower(s), "<file ") && strings.Contains(strings.ToLower(s), "path=") {
			s = xmlFileTagRe.ReplaceAllStringFunc(s, func(m string) string {
				sub := xmlFileTagRe.FindStringSubmatch(m)
				if len(sub) >= 2 {
					handleTag(sub[1])
				}
				return ""
			})
		}
		return s
	}
	text = transformOutsideFences(text, extractXMLFiles)

	// 2. Strip skill / worktree / office XML/HTML wrappers (outside fences).
	seenSkills := make(map[string]bool)
	addSkill := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seenSkills[strings.ToLower(s)] {
			return
		}
		seenSkills[strings.ToLower(s)] = true
		res.SkillBadges = append(res.SkillBadges, s)
	}
	text = transformOutsideFences(text, func(s string) string {
		if strings.Contains(strings.ToLower(s), "<skill") {
			s = skillTagRe.ReplaceAllStringFunc(s, func(m string) string {
				sub := skillTagRe.FindStringSubmatch(m)
				if len(sub) >= 2 {
					if nm := xmlAttrNameRe.FindStringSubmatch(sub[1]); len(nm) >= 2 {
						addSkill(nm[1])
					}
				}
				return ""
			})
		}
		s = worktreeContextTagRe.ReplaceAllString(s, "")
		s = htmlCommentDirectiveRe.ReplaceAllString(s, "")
		return s
	})

	// 3. Parse Codex / Astrorder `# Files mentioned by the user:` wrapper (MessageBody.tsx lines 154-184).
	if strings.Contains(text, "# Files mentioned by the user:") {
		reqIdx := strings.Index(text, "## My request:")
		headerSection := text
		if reqIdx >= 0 {
			headerSection = text[:reqIdx]
		}
		for _, m := range mentionedFileHeadingRe.FindAllStringSubmatch(headerSection, -1) {
			if len(m) < 3 {
				continue
			}
			fileName := strings.TrimSpace(m[1])
			filePath := strings.TrimSpace(m[2])
			if fileName == "" || filePath == "" || strings.EqualFold(fileName, "my request") {
				continue
			}
			if isImageFilename(fileName) {
				addExtractedImage(fileName, filePath)
			} else {
				addExtractedFile(fileName, filePath)
			}
		}
		for _, m := range imgTagPathRe.FindAllStringSubmatch(headerSection, -1) {
			if len(m) >= 2 {
				p := strings.TrimSpace(m[1])
				addExtractedImage(baseNameOfPath(p), p)
			}
		}
		if reqIdx >= 0 {
			after := strings.TrimSpace(text[reqIdx+len("## My request:"):])
			text = after
		} else if len(res.ExtractedFiles) > 0 || len(res.ExtractedImages) > 0 {
			// Wrapper without `## My request:` still shouldn't leak raw boilerplate.
			text = ""
		}
	}

	// 4. Strip outer <USER_REQUEST>...</USER_REQUEST> envelope if present.
	if trimmed := strings.TrimSpace(text); strings.HasPrefix(trimmed, "<USER_REQUEST>") && strings.HasSuffix(trimmed, "</USER_REQUEST>") {
		inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, "<USER_REQUEST>"), "</USER_REQUEST>")
		text = strings.TrimSpace(inner)
	} else if startIdx := strings.Index(text, "<USER_REQUEST>"); startIdx >= 0 {
		if endIdx := strings.Index(text[startIdx:], "</USER_REQUEST>"); endIdx > 0 {
			before := strings.TrimSpace(text[:startIdx])
			inner := strings.TrimSpace(text[startIdx+len("<USER_REQUEST>") : startIdx+endIdx])
			after := strings.TrimSpace(text[startIdx+endIdx+len("</USER_REQUEST>"):])
			if inner != "" {
				parts := make([]string, 0, 3)
				if before != "" && !strings.HasPrefix(before, "<") {
					parts = append(parts, before)
				}
				parts = append(parts, inner)
				if after != "" {
					parts = append(parts, after)
				}
				text = strings.Join(parts, "\n")
			}
		}
	}

	// 5. Line-level stripping (outside code fences): [Image attached at: ...], @image:..., [Skill: ...]
	var keptLines []string
	var fenced bool
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
			keptLines = append(keptLines, line)
			continue
		}
		if !fenced {
			if m := nativeAttachRe.FindStringSubmatch(trimmed); len(m) == 2 {
				addExtractedImage(baseNameOfPath(m[1]), m[1])
				continue
			}
			if m := atImageLineRe.FindStringSubmatch(trimmed); len(m) == 2 {
				addExtractedImage(baseNameOfPath(m[1]), m[1])
				continue
			}
			if m := skillBracketLineRe.FindStringSubmatch(trimmed); len(m) == 2 {
				addSkill(m[1])
				continue
			}
		}
		keptLines = append(keptLines, line)
	}
	text = strings.TrimSpace(strings.Join(keptLines, "\n"))

	// 6. Optional [Quoted ...] leading envelope -> structured quote card + reply body.
	if m := quotedEnvelopeRe.FindStringSubmatch(text); len(m) == 3 {
		header := strings.TrimSpace(m[1])
		rest := strings.TrimSpace(m[2])
		if rest != "" {
			// Split leading `> ...` lines into quote body if present; otherwise split on blank line.
			restLines := strings.Split(rest, "\n")
			var qLines []string
			idx := 0
			for idx < len(restLines) && strings.HasPrefix(strings.TrimSpace(restLines[idx]), ">") {
				qLines = append(qLines, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(restLines[idx]), ">")))
				idx++
			}
			if len(qLines) > 0 {
				res.Quoted = &quotedBlock{
					Header: header,
					Body:   strings.Join(qLines, "\n"),
				}
				text = strings.TrimSpace(strings.Join(restLines[idx:], "\n"))
			} else if parts := strings.SplitN(rest, "\n\n", 2); len(parts) == 2 {
				res.Quoted = &quotedBlock{
					Header: header,
					Body:   strings.TrimSpace(parts[0]),
				}
				text = strings.TrimSpace(parts[1])
			} else {
				res.Quoted = &quotedBlock{Header: header}
				text = rest
			}
		}
	}

	// 7. Extract ::code-comment{...} directives (MessageBody.tsx line 208).
	comments, cleanAfterComments := extractCodeComments(text)
	res.CodeComments = comments
	if len(comments) > 0 {
		text = cleanAfterComments
	}

	res.CleanText = strings.TrimSpace(multiBlankLinesRe.ReplaceAllString(text, "\n\n"))

	// 8. Long user message folding check (MessageBody.tsx lines 18-55).
	if prev, count, ok := longMessagePreview(res.CleanText); ok {
		res.IsLongFoldable = true
		res.LongPreview = prev
		res.LongRuneCount = count
	}

	return res
}

// parseAssistantMessageBody implements 1:1 MessageBody.tsx assistant normalization:
// native notices, `Operation interrupted.`, `::code-comment{...}` extraction,
// `MEDIA:<path>` stripping into image cards or file chips, and `file://` link prettification.
func parseAssistantMessageBody(msg api.Message, sess api.Session) parsedMessageBody {
	raw := strings.ReplaceAll(msg.EffectiveText(), "\r\n", "\n")
	res := parsedMessageBody{
		OriginalText: raw,
	}
	trimmed := strings.TrimSpace(raw)
	if isCompactionMessage(msg) {
		res.IsCompaction = true
		res.CleanText = trimmed
		return res
	}
	if isModelChangeNotice(trimmed) {
		res.IsModelNotice = true
		res.CleanText = trimmed
		return res
	}
	if trimmed == "Operation interrupted." {
		res.IsInterrupted = true
		res.CleanText = trimmed
		return res
	}

	attachedNames := make(map[string]bool, len(msg.Attachments))
	for _, a := range msg.Attachments {
		if a.Name != "" {
			attachedNames[strings.ToLower(strings.TrimSpace(a.Name))] = true
		}
	}

	// 0. Extract Codex interactive HTML visualization envelopes (\uE200visualize\uE202{...}\uE201, CodexVisualization.tsx 1:1).
	rawWithoutVis, visPaths := extractCodexVisualizations(raw)
	res.Visualizations = visPaths

	// 1. Extract ::code-comment{...} directives.
	comments, afterComments := extractCodeComments(rawWithoutVis)
	res.CodeComments = comments
	processed := rawWithoutVis
	if len(comments) > 0 {
		processed = afterComments
	}

	// 2. Strip MEDIA:<path> lines outside code fences (MessageBody.tsx lines 89-110).
	var remainingLines []string
	var fenced bool
	seenImg := make(map[string]bool)
	seenFile := make(map[string]bool)
	for _, line := range strings.Split(processed, "\n") {
		lt := strings.TrimSpace(line)
		if strings.HasPrefix(lt, "```") || strings.HasPrefix(lt, "~~~") {
			fenced = !fenced
			remainingLines = append(remainingLines, line)
			continue
		}
		if !fenced {
			if m := mediaLineRe.FindStringSubmatch(lt); len(m) == 2 {
				cleanPath := strings.Trim(strings.TrimSpace(m[1]), "<`\"'>")
				if cleanPath == "" {
					continue
				}
				fullPath := resolveInlinePathWithWorkspace(parseLocalFileHref(cleanPath), sess.Workspace)
				fname := baseNameOfPath(fullPath)
				if fname == "" {
					fname = "media.png"
				}
				norm := normalizePathKey(fullPath)
				if isInlineImagePath(fullPath) || isImageFilename(fname) {
					if !attachedNames[strings.ToLower(fname)] && !seenImg[norm] {
						seenImg[norm] = true
						res.ExtractedImages = append(res.ExtractedImages, inlineImageRef{
							Label:    fname,
							Filename: fname,
							FullPath: fullPath,
							URL:      buildFilesRawAPIURL(fullPath, sess.ID, sess.ConnectionID),
							CacheKey: "file:" + norm,
						})
					}
				} else if !attachedNames[strings.ToLower(fname)] && !seenFile[norm] {
					seenFile[norm] = true
					res.ExtractedFiles = append(res.ExtractedFiles, extractedFileRef{
						ID:   "media-" + norm,
						Name: fname,
						Path: fullPath,
						URL:  buildFilesRawAPIURL(fullPath, sess.ID, sess.ConnectionID),
					})
				}
				continue
			}
		}
		remainingLines = append(remainingLines, line)
	}

	cleanedMD := strings.TrimSpace(strings.Join(remainingLines, "\n"))
	res.CleanText = prettifyMarkdownFileLinks(cleanedMD)
	return res
}

// transformOutsideFences applies fn only to non-fenced chunks of text.
func transformOutsideFences(text string, fn func(string) string) string {
	lines := strings.Split(text, "\n")
	var out []string
	var buf []string
	var fenceChar byte
	fenceLen := 0

	flushBuf := func() {
		if len(buf) == 0 {
			return
		}
		transformed := fn(strings.Join(buf, "\n"))
		out = append(out, transformed)
		buf = nil
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fenceChar == 0 {
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				ch := trimmed[0]
				n := 0
				for n < len(trimmed) && trimmed[n] == ch {
					n++
				}
				if n >= 3 {
					flushBuf()
					fenceChar = ch
					fenceLen = n
					out = append(out, line)
					continue
				}
			}
			buf = append(buf, line)
		} else {
			out = append(out, line)
			n := 0
			for n < len(trimmed) && trimmed[n] == fenceChar {
				n++
			}
			if n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				fenceChar = 0
				fenceLen = 0
			}
		}
	}
	flushBuf()
	return strings.Join(out, "\n")
}

// --- Markdown file:// Link Prettifier ---

var (
	fileHrefLineAnchorRe = regexp.MustCompile(`(?i)#L(\d+)(?:-L?(\d+))?$`)
	colonLineInLabelRe   = regexp.MustCompile(`:\d+`)
)

func extractFileLineSuffix(rawDest string) string {
	cleaned := strings.Trim(strings.TrimSpace(rawDest), "<>")
	if m := fileHrefLineAnchorRe.FindStringSubmatch(cleaned); len(m) >= 2 {
		if len(m) >= 3 && m[2] != "" && m[2] != m[1] {
			return ":" + m[1] + "-" + m[2]
		}
		return ":" + m[1]
	}
	return ""
}

// prettifyMarkdownFileLinks strips raw `file://` URL ugliness outside code fences & inline code:
//   - Bare `file:///a/b/foo.go#L10-L20` -> `[foo.go:10-20](<file:///a/b/foo.go#L10-L20>)`
//   - `[file:///a/b/foo.pdf](file:///a/b/foo.pdf)` -> `[foo.pdf](<file:///a/b/foo.pdf>)`
//   - `[foo.go](file:///a/b/foo.go#L10-L20)` -> `[foo.go:10-20](<file:///a/b/foo.go#L10-L20>)`
func prettifyMarkdownFileLinks(src string) string {
	if !strings.Contains(strings.ToLower(src), "file://") {
		return src
	}
	return transformOutsideFences(src, func(chunk string) string {
		lines := strings.Split(chunk, "\n")
		for i, line := range lines {
			if !strings.Contains(strings.ToLower(line), "file://") {
				continue
			}
			lines[i] = prettifyFileLinksInLine(line)
		}
		return strings.Join(lines, "\n")
	})
}

func prettifyFileLinksInLine(line string) string {
	// Split around inline code spans so backticked code is never touched.
	idxs := inlineCodeTickRe.FindAllStringIndex(line, -1)
	if len(idxs) == 0 {
		return prettifyFileLinksInProse(line)
	}
	var b strings.Builder
	pos := 0
	for _, span := range idxs {
		if span[0] > pos {
			b.WriteString(prettifyFileLinksInProse(line[pos:span[0]]))
		}
		b.WriteString(line[span[0]:span[1]])
		pos = span[1]
	}
	if pos < len(line) {
		b.WriteString(prettifyFileLinksInProse(line[pos:]))
	}
	return b.String()
}

func prettifyFileLinksInProse(seg string) string {
	if !strings.Contains(strings.ToLower(seg), "file://") {
		return seg
	}
	// First rewrite explicit markdown links with file:// destinations, preserving placeholders
	// so the bare file:// pass doesn't touch them again.
	var placeholders []string
	replaced := mdLinkInlineRe.ReplaceAllStringFunc(seg, func(m string) string {
		sub := mdLinkInlineRe.FindStringSubmatch(m)
		if len(sub) < 4 {
			return m
		}
		bang, label, dest := sub[1], sub[2], strings.TrimSpace(sub[3])
		unwrapped := strings.Trim(dest, "<>")
		if !strings.HasPrefix(strings.ToLower(unwrapped), "file://") {
			token := fmt.Sprintf("\x00MDLINK%d\x00", len(placeholders))
			placeholders = append(placeholders, m)
			return token
		}
		localPath := parseLocalFileHref(unwrapped)
		fname := baseNameOfPath(localPath)
		lineSuffix := extractFileLineSuffix(unwrapped)
		cleanLabel := strings.TrimSpace(label)
		if cleanLabel == "" ||
			strings.HasPrefix(strings.ToLower(cleanLabel), "file://") ||
			isAbsoluteLocalFilePath(cleanLabel) {
			cleanLabel = fname
		}
		if lineSuffix != "" && !colonLineInLabelRe.MatchString(cleanLabel) {
			cleanLabel += lineSuffix
		}
		out := fmt.Sprintf("%s[%s](<%s>)", bang, cleanLabel, unwrapped)
		token := fmt.Sprintf("\x00MDLINK%d\x00", len(placeholders))
		placeholders = append(placeholders, out)
		return token
	})

	// Second, convert any remaining bare file://... URLs into clean clickable links!
	replaced = bareFileURLRe.ReplaceAllStringFunc(replaced, func(rawURL string) string {
		// Trim trailing sentence punctuation that shouldn't belong to the file URL.
		trimmedURL := strings.TrimRight(rawURL, ".,;:!?。，；：！？")
		trailing := rawURL[len(trimmedURL):]
		localPath := parseLocalFileHref(trimmedURL)
		fname := baseNameOfPath(localPath)
		if fname == "" {
			return rawURL
		}
		lineSuffix := extractFileLineSuffix(trimmedURL)
		return fmt.Sprintf("[%s%s](<%s>)%s", fname, lineSuffix, trimmedURL, trailing)
	})

	for i, orig := range placeholders {
		replaced = strings.ReplaceAll(replaced, fmt.Sprintf("\x00MDLINK%d\x00", i), orig)
	}
	return replaced
}

// --- Tool Presentation & Unwrapping (toolPresentation.tsx 1:1) ---

var (
	pwshUnwrapPrefixRe = regexp.MustCompile(`(?is)^(?:"[^"]*(?:pwsh|powershell)(?:\.exe)?"|'[^']*(?:pwsh|powershell)(?:\.exe)?'|(?:[^\s"']*[\\/])?(?:pwsh|powershell)(?:\.exe)?)\s+[\s\S]*?(?:-Command|-c)\s+([\s\S]+)$`)
	unixUnwrapPrefixRe = regexp.MustCompile(`(?is)^(?:/(?:usr/)?bin/)?(?:zsh|bash|sh)\s+-[a-zA-Z]*c\s+([\s\S]+)$`)
	cmdUnwrapPrefixRe  = regexp.MustCompile(`(?is)^(?:"[^"]*cmd(?:\.exe)?"|'[^']*cmd(?:\.exe)?'|(?:[^\s"']*[\\/])?cmd(?:\.exe)?)\s+/[a-zA-Z]\s+([\s\S]+)$`)
	utf8BoilerRe       = regexp.MustCompile(`(?i)^try\s*\{\s*\[Console\]::OutputEncoding\s*=\s*\[System\.Text\.Encoding\]::UTF8\s*\}\s*catch\s*\{\s*\}\s*;?\s*[\r\n]*`)
	mdLinkCleanRe      = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	mdBoldCleanRe      = regexp.MustCompile(`\*\*([^*]+)\*\*|__([^_]+)__`)
	mdCodeCleanRe      = regexp.MustCompile("`([^`]+)`")
	leadBulletRe       = regexp.MustCompile(`^\s*(?:#+\s*|[-*+]\s+|\d+\.\s+|>\s*)+`)
)

func unquoteShellArg(s string, requireQuotes bool) (string, bool) {
	t := strings.TrimSpace(s)
	if len(t) >= 2 && (t[0] == '"' || t[0] == '\'') && t[len(t)-1] == t[0] {
		q := t[0]
		inner := t[1 : len(t)-1]
		if q == '"' {
			inner = strings.ReplaceAll(strings.ReplaceAll(inner, `\"`, `"`), `\\`, `\`)
		} else {
			inner = strings.ReplaceAll(inner, `\'`, `'`)
		}
		return strings.TrimSpace(inner), true
	}
	if requireQuotes {
		return t, false
	}
	return t, true
}

func unwrapShellCommand(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if m := pwshUnwrapPrefixRe.FindStringSubmatch(trimmed); len(m) == 2 {
		if inner, ok := unquoteShellArg(m[1], true); ok {
			trimmed = inner
		}
	} else if m := unixUnwrapPrefixRe.FindStringSubmatch(trimmed); len(m) == 2 {
		if inner, ok := unquoteShellArg(m[1], true); ok {
			trimmed = inner
		}
	} else if m := cmdUnwrapPrefixRe.FindStringSubmatch(trimmed); len(m) == 2 {
		inner, _ := unquoteShellArg(m[1], false)
		trimmed = inner
	}
	trimmed = strings.TrimSpace(utf8BoilerRe.ReplaceAllString(trimmed, ""))
	return trimmed
}

func cleanThinkingHeadline(raw string) string {
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		s := leadBulletRe.ReplaceAllString(line, "")
		s = mdLinkCleanRe.ReplaceAllString(s, "$1")
		s = mdCodeCleanRe.ReplaceAllString(s, "$1")
		s = mdBoldCleanRe.ReplaceAllString(s, "$1$2")
		s = strings.ReplaceAll(s, "*", "")
		s = strings.Join(strings.Fields(s), " ")
		if s != "" {
			return s
		}
	}
	return ""
}

func extractToolArgsMap(tool map[string]any) map[string]any {
	if len(tool) == 0 {
		return nil
	}
	if args, ok := tool["arguments"].(map[string]any); ok && len(args) > 0 {
		return args
	}
	if payload, ok := tool["payload"].(map[string]any); ok && len(payload) > 0 {
		return payload
	}
	for _, key := range []string{"input", "arguments", "payload"} {
		switch inp := tool[key].(type) {
		case map[string]any:
			if len(inp) > 0 {
				return inp
			}
		case string:
			tr := strings.TrimSpace(inp)
			if strings.HasPrefix(tr, "{") && strings.HasSuffix(tr, "}") {
				var parsed map[string]any
				if err := json.Unmarshal([]byte(tr), &parsed); err == nil && len(parsed) > 0 {
					return parsed
				}
			}
		}
	}
	return nil
}

var toolPayloadMetaKeys = map[string]bool{
	"name":         true,
	"title":        true,
	"status":       true,
	"output":       true,
	"error":        true,
	"id":           true,
	"call_id":      true,
	"tool_call_id": true,
	"kind":         true,
	"type":         true,
	"arguments":    true,
	"input":        true,
	"payload":      true,
	"exit_code":    true,
	"started_at":   true,
	"completed_at": true,
	"duration_ms":  true,
}

// extractToolPayloadMap extracts structured tool arguments via extractToolArgsMap,
// falling back to filtered non-meta keys directly on m.Tool when args is empty.
func extractToolPayloadMap(tool map[string]any) map[string]any {
	if args := extractToolArgsMap(tool); len(args) > 0 {
		return args
	}
	if len(tool) == 0 {
		return nil
	}
	var out map[string]any
	for k, val := range tool {
		if val == nil || toolPayloadMetaKeys[strings.ToLower(strings.TrimSpace(k))] {
			continue
		}
		if s, ok := val.(string); ok && strings.TrimSpace(s) == "" {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(tool))
		}
		out[k] = val
	}
	return out
}

func firstStringFromMaps(m1, m2 map[string]any, keys ...string) string {
	for _, k := range keys {
		if m1 != nil {
			if s, ok := m1[k].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
		if m2 != nil {
			if s, ok := m2[k].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return ""
}

func firstIntFromMap(m map[string]any, keys ...string) (int, bool) {
	if m == nil {
		return 0, false
	}
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return int(v), true
		case float32:
			return int(v), true
		case int:
			return v, true
		case int64:
			return int(v), true
		case int32:
			return int(v), true
		case json.Number:
			if n, err := v.Int64(); err == nil {
				return int(n), true
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func firstIntFromMaps(m1, m2 map[string]any, keys ...string) (int, bool) {
	if v, ok := firstIntFromMap(m1, keys...); ok {
		return v, true
	}
	return firstIntFromMap(m2, keys...)
}

func truncateRunesEllipsis(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-3]) + "..."
}

// describeToolForStep derives crisp Chinese title & unwrapped command for a tool message
// (preserving explicit non-empty tool["title"] when supplied by tests/callers).
func describeToolForStep(m api.Message) (title, command, toolName string) {
	if m.Tool == nil {
		return "工具调用", "", ""
	}
	toolName, _ = m.Tool["name"].(string)
	explicitTitle, _ := m.Tool["title"].(string)
	args := extractToolArgsMap(m.Tool)

	rawCmd := firstStringFromMaps(m.Tool, args, "command", "cmd", "CommandLine", "Command")
	command = unwrapShellCommand(rawCmd)
	if command == "" {
		command = strings.TrimSpace(rawCmd)
	}

	if strings.TrimSpace(explicitTitle) != "" {
		return strings.TrimSpace(explicitTitle), command, toolName
	}

	summary := firstStringFromMaps(args, m.Tool, "toolSummary", "summary", "Summary")
	lname := strings.ToLower(strings.TrimSpace(toolName))

	// 1. Shell commands
	if command != "" || lname == "commandexecution" || lname == "terminal" || lname == "bash" || lname == "sh" ||
		lname == "exec" || lname == "exec_command" || lname == "run_command" || lname == "command_status" || lname == "send_command_input" {
		if summary != "" {
			return summary, command, toolName
		}
		if command != "" {
			oneLine := strings.Join(strings.Fields(command), " ")
			return truncateRunesEllipsis(oneLine, 68), command, toolName
		}
		return "运行命令", command, toolName
	}

	// 2. File modification
	if lname == "filechange" || lname == "patch" || lname == "write_file" || lname == "write_to_file" ||
		lname == "edit" || lname == "edit_file" || lname == "replace_file_content" || lname == "multi_replace_file_content" ||
		lname == "sed_file" || lname == "notebook_edit" || (args != nil && args["changes"] != nil) {
		p := firstStringFromMaps(args, m.Tool, "path", "Path", "TargetFile", "AbsolutePath")
		fname := baseNameOfPath(strings.Trim(p, `"`))
		if fname == "" {
			fname = "文件"
		}
		if lname == "write_file" || lname == "write_to_file" {
			return "写入 " + fname, "", toolName
		}
		return "编辑 " + fname, "", toolName
	}

	// 3. Directory listing / Web fetch
	if lname == "list_dir" {
		d := baseNameOfPath(firstStringFromMaps(args, m.Tool, "DirectoryPath", "path", "Path", "AbsolutePath"))
		if d == "" {
			d = "目录"
		}
		return "浏览目录 " + d, "", toolName
	}
	if lname == "read_url_content" || lname == "open_browser_url" {
		u := firstStringFromMaps(args, m.Tool, "Url", "url", "Uri", "uri")
		action := "抓取网页"
		if lname == "open_browser_url" {
			action = "浏览器"
		}
		if u != "" {
			return action + " " + truncateRunesEllipsis(u, 48), "", toolName
		}
		return action, "", toolName
	}

	// 4. File read (with image detection)
	if lname == "read_file" || lname == "fileread" || lname == "view_file" || lname == "view_file_outline" ||
		lname == "view_code_item" || lname == "read_resource" || lname == "read" {
		p := strings.Trim(firstStringFromMaps(args, m.Tool, "path", "Path", "AbsolutePath", "File", "TargetFile", "Uri", "Url"), `"`)
		fname := baseNameOfPath(p)
		if fname == "" {
			fname = "文件"
		}
		if isImageFilename(p) {
			return "查看图片 " + fname, "", toolName
		}
		if start, ok := firstIntFromMaps(args, m.Tool, "start_line", "StartLine", "offset"); ok && start > 0 {
			if end, ok2 := firstIntFromMaps(args, m.Tool, "end_line", "EndLine"); ok2 && end >= start {
				fname = fmt.Sprintf("%s:%d-%d", fname, start, end)
			} else {
				fname = fmt.Sprintf("%s:%d", fname, start)
			}
		}
		return "读取 " + fname, "", toolName
	}

	// 5. Search
	if lname == "search_files" || lname == "filesearch" || lname == "grep" || lname == "web_search" ||
		lname == "grep_search" || lname == "find_by_name" || lname == "search_web" || lname == "searchcontext" {
		q := firstStringFromMaps(args, m.Tool, "pattern", "query", "Pattern", "Query", "SearchPath", "SearchDirectory")
		action := "搜索"
		if lname == "search_web" || lname == "web_search" {
			action = "联网搜索"
		}
		if q != "" {
			return fmt.Sprintf("%s “%s”", action, truncateRunesEllipsis(q, 42)), "", toolName
		}
		return action, "", toolName
	}

	// 6. Image view / Vision
	if lname == "imageview" || lname == "image_view" || lname == "vision_analyze" {
		p := firstStringFromMaps(args, m.Tool, "image_url", "image_path", "imageUrl", "imagePath", "path", "Path")
		fname := "图片"
		if strings.HasPrefix(p, "data:") {
			fname = "内联图片"
		} else if p != "" {
			fname = baseNameOfPath(p)
		}
		if lname == "vision_analyze" {
			return "视觉分析 " + fname, "", toolName
		}
		return "查看图片 " + fname, "", toolName
	}

	// 7. Orchestration / Swarm / MCP
	switch lname {
	case "swarm":
		act := firstStringFromMaps(args, nil, "action")
		nm := firstStringFromMaps(args, nil, "name", "title")
		target := strings.TrimSpace(act + " " + nm)
		if target == "" {
			target = "协同"
		}
		return "Swarm " + target, "", toolName
	case "post_message":
		return "看板发言", "", toolName
	case "read_board":
		return "读取看板", "", toolName
	case "swarm_wait":
		return "等待看板", "", toolName
	case "invoke_subagent":
		target := firstStringFromMaps(args, nil, "Role", "Name", "TypeName")
		if target != "" {
			return "子代理 " + target, "", toolName
		}
		return "子代理", "", toolName
	case "manage_task":
		act := firstStringFromMaps(args, nil, "Action", "action")
		if act != "" {
			return "后台任务 " + act, "", toolName
		}
		return "后台任务", "", toolName
	case "schedule":
		return "定时调度", "", toolName
	case "run_workflow":
		desc := firstStringFromMaps(args, nil, "Description", "ScriptPath")
		if desc != "" {
			return "工作流 " + truncateRunesEllipsis(desc, 44), "", toolName
		}
		return "工作流", "", toolName
	}
	if strings.HasPrefix(lname, "mcp:") {
		return "MCP " + strings.TrimSpace(toolName[4:]), "", toolName
	}

	if strings.TrimSpace(toolName) != "" {
		return toolName, command, toolName
	}
	return "工具调用", command, toolName
}

// extractToolImageInfo resolves the image path/URL (and optional vision question)
// for image-reading tool steps (read_file/view_file on image files, imageView, vision_analyze),
// matching frontend/src/features/chat/ToolOutputBlock.tsx 1:1.
func extractToolImageInfo(m api.Message) (imagePath, question string) {
	if m.Tool != nil {
		toolName, _ := m.Tool["name"].(string)
		lname := strings.ToLower(strings.TrimSpace(toolName))
		args := extractToolArgsMap(m.Tool)

		isImageTool := lname == "imageview" || lname == "image_view" || lname == "vision_analyze"
		isReadTool := lname == "read_file" || lname == "fileread" || lname == "view_file" ||
			lname == "view_file_outline" || lname == "view_code_item" || lname == "read_resource" || lname == "read"

		rawPath := strings.Trim(firstStringFromMaps(args, m.Tool,
			"path", "Path", "AbsolutePath", "File", "TargetFile",
			"image_url", "image_path", "imageUrl", "imagePath", "Uri", "Url",
		), `"`)
		rawPath = strings.TrimSpace(rawPath)
		if rawPath != "" && (isImageTool || (isReadTool && (isImageFilename(rawPath) || isInlineImagePath(rawPath) || strings.HasPrefix(strings.ToLower(rawPath), "data:image/")))) {
			q := strings.TrimSpace(firstStringFromMaps(args, m.Tool, "question", "Question"))
			return rawPath, q
		}
	}
	for _, att := range m.Attachments {
		if att.IsImage() {
			if strings.TrimSpace(att.URL) != "" {
				return strings.TrimSpace(att.URL), ""
			}
			if strings.TrimSpace(att.SourcePath) != "" {
				return strings.TrimSpace(att.SourcePath), ""
			}
		}
	}
	return "", ""
}

// --- Noosphere Sync Receipt Extraction (NoosphereSyncReceipt.tsx 1:1) ---

type noosphereSyncEntityRef struct {
	ID      string
	Label   string
	RealmID string
}

type noosphereSyncReceipt struct {
	EntitiesCount      int
	RelationsCount     int
	MemoriesCount      int
	PrinciplesCount    int
	RealmsCount        int
	DecisionsCount     int
	ProposalsResolved  int
	LoopsResolved      int
	PreflightsResolved int
	SamplesAdded       int
	BriefingsPublished int
	DeletedCount       int
	CouncilRuns        int
	DreamRuns          int
	WarroomRuns        int
	AssimilateCreated  int
	IdentityUpdated    bool
	PrimaryRealmID     string
	EntityRefs         []noosphereSyncEntityRef
	Notes              []string
}

func (r *noosphereSyncReceipt) badges() []string {
	var b []string
	if r.EntitiesCount > 0 {
		b = append(b, fmt.Sprintf("%d 实体", r.EntitiesCount))
	}
	if r.RelationsCount > 0 {
		b = append(b, fmt.Sprintf("%d 关系", r.RelationsCount))
	}
	if r.MemoriesCount > 0 {
		b = append(b, fmt.Sprintf("%d 记忆", r.MemoriesCount))
	}
	if r.PrinciplesCount > 0 {
		b = append(b, fmt.Sprintf("%d 准则", r.PrinciplesCount))
	}
	if r.RealmsCount > 0 {
		b = append(b, fmt.Sprintf("%d 领域", r.RealmsCount))
	}
	if r.DecisionsCount > 0 {
		b = append(b, fmt.Sprintf("%d 决策", r.DecisionsCount))
	}
	if r.SamplesAdded > 0 {
		b = append(b, fmt.Sprintf("%d 范本", r.SamplesAdded))
	}
	if r.ProposalsResolved > 0 {
		b = append(b, fmt.Sprintf("处理 %d 待确认", r.ProposalsResolved))
	}
	if r.LoopsResolved > 0 {
		b = append(b, fmt.Sprintf("跟进 %d 承诺", r.LoopsResolved))
	}
	if r.PreflightsResolved > 0 {
		b = append(b, fmt.Sprintf("处理 %d 预审", r.PreflightsResolved))
	}
	if r.BriefingsPublished > 0 {
		b = append(b, fmt.Sprintf("发布 %d 简报", r.BriefingsPublished))
	}
	if r.AssimilateCreated > 0 {
		b = append(b, fmt.Sprintf("提炼 %d 提案", r.AssimilateCreated))
	}
	if r.CouncilRuns > 0 {
		b = append(b, fmt.Sprintf("%d 次推演", r.CouncilRuns))
	}
	if r.DreamRuns > 0 {
		b = append(b, "夜间整理")
	}
	if r.WarroomRuns > 0 {
		b = append(b, fmt.Sprintf("%d 协同推演", r.WarroomRuns))
	}
	if r.DeletedCount > 0 {
		b = append(b, fmt.Sprintf("清理 %d 项", r.DeletedCount))
	}
	if r.IdentityUpdated {
		b = append(b, "更新身份")
	}
	return b
}

// extractJSONObjectsBalanced extracts top-level JSON objects from compound command outputs.
func extractJSONObjectsBalanced(raw string) []map[string]any {
	var results []map[string]any
	n := len(raw)
	for i := 0; i < n; {
		if raw[i] != '{' {
			i++
			continue
		}
		depth := 0
		inStr := false
		escaped := false
		end := -1
		for j := i; j < n; j++ {
			ch := raw[j]
			if inStr {
				if escaped {
					escaped = false
				} else if ch == '\\' {
					escaped = true
				} else if ch == '"' {
					inStr = false
				}
				continue
			}
			switch ch {
			case '"':
				inStr = true
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end = j
				}
			}
			if end >= 0 {
				break
			}
		}
		if end > i {
			var obj map[string]any
			if err := json.Unmarshal([]byte(raw[i:end+1]), &obj); err == nil && obj != nil {
				results = append(results, obj)
				i = end + 1
				continue
			}
		}
		i++
	}
	return results
}

var (
	mindWriteCapRe  = regexp.MustCompile(`(?i)^mind\.(?:identity\.set|realms\.upsert|entities\.(?:upsert|delete)|relations\.(?:upsert|delete)|memories\.(?:add|capture|delete)|principles\.(?:upsert|delete)|proposals\.(?:create|resolve|batch_resolve)|batch|assimilate|mirror|loops\.resolve|briefing\.publish|council|decisions\.(?:log|calibrate)|preflight\.(?:resolve|reconcile)|dream|reflex\.run|style\.samples\.(?:add|delete)|warroom)$`)
	mindCLISubRe    = regexp.MustCompile(`(?i)\b(?:aoa|astrorder-agent)(?:\.exe)?\b[\s\S]*\b(?:mind\s+(?:identity|batch|capture|assimilate|council|dream|realms\s+upsert|entities\s+(?:upsert|delete)|relations\s+(?:upsert|delete)|memories\s+(?:add|capture|delete)|principles\s+(?:upsert|delete)|proposals\s+(?:create|resolve|batch-resolve|batch_resolve)|loops\s+resolve|briefing\s+publish|decisions\s+(?:log|calibrate)|preflight\s+(?:resolve|reconcile)|reflex\s+run|style(?:\s+samples?)?\s+(?:add|delete)|mirror[\s\S]*--save-as-memory|warroom[\s\S]*(?:--objective|-o))|(?:invoke|call)\s+mind\.[a-z0-9_.-]+)`)
	mindHTTPWriteRe = regexp.MustCompile(`(?i)/api/v1/noosphere/`)
)

func jsonPosInt(v any) int {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return int(x)
		}
	case int:
		if x > 0 {
			return x
		}
	}
	return 0
}

func isReadOnlyNoospherePayload(obj map[string]any) bool {
	if _, ok := obj["realms"].([]any); ok {
		if _, ok2 := obj["entities"].([]any); ok2 {
			if _, ok3 := obj["counts"].(map[string]any); ok3 {
				return true
			}
		}
	}
	if _, ok := obj["matched_projects"].([]any); ok {
		return true
	}
	if _, ok := obj["unmatched_projects"].([]any); ok {
		return true
	}
	if obj["entity"] != nil {
		if _, ok := obj["relations"].([]any); ok {
			return true
		}
		if _, ok := obj["memories"].([]any); ok {
			return true
		}
	}
	if _, ok := obj["char_count"].(float64); ok && obj["memory"] == nil && obj["saved_memory"] == nil {
		return true
	}
	if _, ok := obj["hits"].([]any); ok && jsonPosInt(obj["entities_upserted"]) == 0 {
		return true
	}
	return false
}

// extractNoosphereSyncReceipt scans a turn's tool messages and builds a compact
// Noosphere mutation receipt if any write mutations succeeded (NoosphereSyncReceipt.tsx 1:1).
func extractNoosphereSyncReceipt(turnToolMessages []api.Message) *noosphereSyncReceipt {
	if len(turnToolMessages) == 0 {
		return nil
	}
	s := &noosphereSyncReceipt{}
	seenEnt := make(map[string]bool)
	noteRealm := func(v any) {
		if r, ok := v.(string); ok && strings.TrimSpace(r) != "" && s.PrimaryRealmID == "" {
			s.PrimaryRealmID = strings.TrimSpace(r)
		}
	}
	pushEnt := func(id, label, realmID string) {
		id = strings.TrimSpace(id)
		if id == "" || seenEnt[id] {
			return
		}
		seenEnt[id] = true
		if label = strings.TrimSpace(label); label == "" {
			label = id
		}
		if realmID != "" {
			noteRealm(realmID)
		}
		s.EntityRefs = append(s.EntityRefs, noosphereSyncEntityRef{ID: id, Label: label, RealmID: strings.TrimSpace(realmID)})
	}
	pushNote := func(text string) {
		if t := strings.TrimSpace(text); t != "" {
			s.Notes = append(s.Notes, t)
		}
	}

	for _, msg := range turnToolMessages {
		if msg.Role != "tool" && msg.Kind != "tool" {
			continue
		}
		if msg.Tool == nil {
			continue
		}
		status, _ := msg.Tool["status"].(string)
		switch strings.ToLower(strings.TrimSpace(status)) {
		case "failed", "error", "running":
			continue
		}
		tname := strings.ToLower(strings.TrimSpace(firstStringFromMaps(msg.Tool, nil, "name")))
		args := extractToolArgsMap(msg.Tool)
		cmd := unwrapShellCommand(firstStringFromMaps(msg.Tool, args, "command", "cmd", "CommandLine", "Command"))

		// Gate on direct mind.* capability or shell command invoking aoa mind / /api/v1/noosphere/
		allowed := false
		if mindWriteCapRe.MatchString(tname) {
			allowed = true
		} else if capVal := firstStringFromMaps(args, nil, "capability", "action"); mindWriteCapRe.MatchString(capVal) {
			allowed = true
		} else if cmd != "" {
			allowed = mindCLISubRe.MatchString(cmd) || mindHTTPWriteRe.MatchString(cmd)
		} else if tname == "terminal" || tname == "run_command" || tname == "commandexecution" || tname == "bash" {
			allowed = true
		}
		if !allowed {
			continue
		}

		rawOut := firstStringFromMaps(msg.Tool, nil, "output")
		if rawOut == "" {
			rawOut = msg.EffectiveText()
		}
		if !strings.Contains(rawOut, `"ok"`) {
			continue
		}

		for _, obj := range extractJSONObjectsBalanced(rawOut) {
			if okVal, _ := obj["ok"].(bool); !okVal {
				continue
			}
			if isReadOnlyNoospherePayload(obj) {
				continue
			}
			entN := jsonPosInt(obj["entities_upserted"])
			relN := jsonPosInt(obj["relations_upserted"])
			memN := jsonPosInt(obj["memories_upserted"])
			priN := jsonPosInt(obj["principles_upserted"])
			realmN := jsonPosInt(obj["realms_upserted"])
			identUpd, _ := obj["identity_updated"].(bool)
			if entN > 0 || relN > 0 || memN > 0 || priN > 0 || realmN > 0 || identUpd {
				s.EntitiesCount += entN
				s.RelationsCount += relN
				s.MemoriesCount += memN
				s.PrinciplesCount += priN
				s.RealmsCount += realmN
				if identUpd {
					s.IdentityUpdated = true
				}
				batchRealm, _ := obj["realm_id"].(string)
				if batchRealm == "" {
					batchRealm, _ = obj["default_realm_id"].(string)
				}
				noteRealm(batchRealm)
				if ents, ok := obj["entities"].([]any); ok {
					for _, rawE := range ents {
						if em, ok := rawE.(map[string]any); ok {
							if id, _ := em["id"].(string); strings.HasPrefix(id, "ent_") {
								nm, _ := em["name"].(string)
								rm, _ := em["realm_id"].(string)
								if rm == "" {
									rm = batchRealm
								}
								pushEnt(id, nm, rm)
							}
						}
					}
				}
				if refMap, ok := obj["ref_map"].(map[string]any); ok {
					keys := make([]string, 0, len(refMap))
					for k := range refMap {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, ref := range keys {
						if id, _ := refMap[ref].(string); strings.HasPrefix(id, "ent_") {
							pushEnt(id, ref, batchRealm)
						}
					}
				}
				continue
			}
			if ent, ok := obj["entity"].(map[string]any); ok {
				if id, _ := ent["id"].(string); strings.HasPrefix(id, "ent_") {
					s.EntitiesCount++
					nm, _ := ent["name"].(string)
					rm, _ := ent["realm_id"].(string)
					pushEnt(id, nm, rm)
					continue
				}
			}
			if mem, ok := obj["memory"].(map[string]any); ok {
				if id, _ := mem["id"].(string); strings.HasPrefix(id, "mem_") {
					s.MemoriesCount++
					noteRealm(mem["realm_id"])
					if title, _ := mem["title"].(string); title != "" {
						pushNote("记忆：" + title)
					}
					continue
				}
			}
			if mem, ok := obj["saved_memory"].(map[string]any); ok {
				if id, _ := mem["id"].(string); strings.HasPrefix(id, "mem_") {
					s.MemoriesCount++
					noteRealm(mem["realm_id"])
					if title, _ := mem["title"].(string); title != "" {
						pushNote("记忆：" + title)
					}
					continue
				}
			}
			if pri, ok := obj["principle"].(map[string]any); ok {
				if id, _ := pri["id"].(string); strings.HasPrefix(id, "pri_") {
					s.PrinciplesCount++
					noteRealm(pri["realm_id"])
					if title, _ := pri["title"].(string); title != "" {
						pushNote("准则：" + title)
					}
					continue
				}
			}
			if dec, ok := obj["decision"].(map[string]any); ok {
				if id, _ := dec["id"].(string); strings.TrimSpace(id) != "" {
					s.DecisionsCount++
					noteRealm(dec["realm_id"])
					if title, _ := dec["title"].(string); title != "" {
						pushNote("决策：" + title)
					}
					continue
				}
			}
			if rm, ok := obj["realm"].(map[string]any); ok {
				if id, _ := rm["id"].(string); strings.TrimSpace(id) != "" {
					s.RealmsCount++
					noteRealm(id)
					if name, _ := rm["name"].(string); name != "" {
						pushNote("领域：" + name)
					}
					continue
				}
			}
			if ident, ok := obj["identity"].(map[string]any); ok {
				s.IdentityUpdated = true
				if nm, _ := ident["owner_name"].(string); nm != "" {
					pushNote("身份：" + nm)
				}
				continue
			}
			if n := jsonPosInt(obj["resolved"]); n > 0 {
				s.ProposalsResolved += n
				noteRealm(obj["realm_id"])
				continue
			}
			if n := jsonPosInt(obj["created_proposals"]); n > 0 {
				s.AssimilateCreated += n
				noteRealm(obj["realm_id"])
				continue
			}
			if delID, _ := obj["deleted_id"].(string); delID != "" {
				s.DeletedCount++
				pushNote("已移除记录：" + delID)
			}
		}
	}

	total := s.EntitiesCount + s.RelationsCount + s.MemoriesCount + s.PrinciplesCount +
		s.RealmsCount + s.DecisionsCount + s.ProposalsResolved + s.LoopsResolved +
		s.PreflightsResolved + s.SamplesAdded + s.BriefingsPublished + s.DeletedCount +
		s.CouncilRuns + s.DreamRuns + s.WarroomRuns + s.AssimilateCreated
	if s.IdentityUpdated {
		total++
	}
	if total == 0 {
		return nil
	}
	return s
}

// cleanAuthorKindLabel mirrors frontend/src/components/AgentBrandIcon.tsx agentKindLabel():
// returns clean kind name ("Antigravity", "Codex", "Hermes", "Grok Build", "Claude")
// without redundant " · WSL" / host suffixes.
func cleanAuthorKindLabel(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch {
	case strings.Contains(k, "antigravity") || strings.Contains(k, "agy"):
		return "Antigravity"
	case strings.Contains(k, "codex"):
		return "Codex"
	case strings.Contains(k, "hermes"):
		return "Hermes"
	case strings.Contains(k, "grok"):
		return "Grok Build"
	case strings.Contains(k, "claude"):
		return "Claude"
	case k == "":
		return "Agent"
	default:
		// Strip any " · WSL" / " · SSH" suffix if passed an agent display name
		if idx := strings.Index(kind, " · "); idx > 0 {
			return strings.TrimSpace(kind[:idx])
		}
		return strings.TrimSpace(kind)
	}
}

// resolveURLPathFromRawAPI extracts the `path` query param from `/api/v1/files/raw?path=...`.
func resolveURLPathFromRawAPI(rawURL string) string {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawURL)), "/api/v1/files/raw?") {
		return ""
	}
	if u, err := url.Parse(rawURL); err == nil {
		return strings.TrimSpace(u.Query().Get("path"))
	}
	return ""
}
