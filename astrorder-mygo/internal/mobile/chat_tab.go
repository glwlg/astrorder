package mobile

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

var mobChatFollowAnim = ui.Animation{
	Duration: 180 * time.Millisecond,
	Ease:     ui.EaseOut,
}

type mobChatRow struct {
	key        string
	kind       mobChatRowKind
	msg        api.Message
	steps      []state.ProcessStep
	timelineID string
	tlSummary  string
	tlRunning  bool
	tlFailed   bool
	approval   api.Approval
}

type mobStreamViewModel struct {
	snap             mobileSnap
	rows             []mobChatRow
	byKey            map[string]mobChatRow
	refs             []mobChatRowRef
	mode             string // "loading" | "welcome" | "list"
	sessionRunning   bool
	lastAssistantKey string
	userTurns        int
}

func mobChatRowRefsEqual(a, b []mobChatRowRef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type mobStepCategory struct {
	key     string
	svgIcon string
	label   string
}

func (m *MobileApp) ensureMobileMarkdown(p theme.Palette) {
	if m.mdInit && m.mdDark == p.Dark && m.mdOled == m.oledDark {
		return
	}
	m.mdInit = true
	m.mdDark = p.Dark
	m.mdOled = m.oledDark

	buildTheme := func() *markdown.Theme {
		ap := theme.Adaptive()
		mt := theme.MarkdownTheme(ap)
		mt.FontSize = 14.0
		mt.LineHeight = 1.50
		mt.CodeBlockBackground = ap.CodeBg
		mt.CodeBlockBorder = ap.CodeBorder
		mt.CodeBlockRadius = 8
		mt.CodeBlockPadding = 0.55
		mt.BlockSpacing = 0.38
		mt.ItemSpacing = 0.16
		mt.QuoteBar = ap.QuoteBar
		mt.QuoteText = ap.Muted
		mt.TableBorder = ap.Border
		mt.TableHeader = ap.CardHover
		mt.TableStripe = ap.CardActive
		mt.Rule = ap.Border
		mt.Checkbox = ap.Orange
		mt.CodeColors = markdown.DefaultCodeColors()
		mt.Alerts = [5]markdown.Color{
			style.LightDark(style.Hex("#2271D1"), style.Hex("#79B8FF")),
			style.LightDark(style.Hex("#128061"), style.Hex("#78D3B2")),
			style.LightDark(style.Hex("#7540BD"), style.Hex("#C9A6FF")),
			style.LightDark(style.Hex("#B36B00"), style.Hex("#F6C46A")),
			style.LightDark(style.Hex("#C92A47"), style.Hex("#FF94A8")),
		}
		return mt
	}

	codeLinkFn := func(code string) (string, bool) {
		trimmed := strings.TrimSpace(code)
		if mobLooksLikeInlineFileRef(trimmed) {
			return "file:" + trimmed, true
		}
		return "", false
	}
	codeBlockFn := func(b *markdown.CodeBlockView) {
		m.renderMobileMarkdownCodeBlock(b)
	}
	mathFn := func(tex string) {
		ui.Box().
			Style(style.AlignSelf(style.Stretch), style.Padding(8, 12), style.Radius(8), style.Background(theme.ColorCodeBg), style.BorderWidth(1), style.BorderColor(theme.ColorCodeBorder)).
			Children(func() {
				ui.Text(strings.TrimSpace(tex)).
					Style(style.Font("monospace"), style.FontSize(12.5), style.TextColor(theme.ColorInk))
			})
	}

	m.mdOpts.Theme = buildTheme()
	m.mdOpts.Extensions = parser.Default
	m.mdOpts.WrapCode = true
	m.mdOpts.PreserveLineBreaks = true
	m.mdOpts.ShareSelection = true
	m.mdOpts.Reveal = &markdown.Reveal{Unit: markdown.ByWord}
	m.mdOpts.OnLink = m.handleMarkdownLink
	m.mdOpts.LoadImage = m.loadMarkdownImage
	m.mdOpts.CodeLink = codeLinkFn
	m.mdOpts.CodeBlock = codeBlockFn
	m.mdOpts.Math = mathFn

	m.mdPreviewOpts.Theme = buildTheme()
	m.mdPreviewOpts.Extensions = parser.Default
	m.mdPreviewOpts.WrapCode = true
	m.mdPreviewOpts.PreserveLineBreaks = false
	m.mdPreviewOpts.ShareSelection = false
	m.mdPreviewOpts.OnLink = m.handleMarkdownLink
	m.mdPreviewOpts.LoadImage = m.loadMarkdownImage
	m.mdPreviewOpts.CodeLink = codeLinkFn
	m.mdPreviewOpts.CodeBlock = codeBlockFn
	m.mdPreviewOpts.Math = mathFn
}

func mobLooksLikeInlineFileRef(code string) bool {
	s := strings.TrimSpace(code)
	if len(s) < 3 || len(s) > 260 || strings.ContainsAny(s, " \t\r\n<>\"'|;&") {
		return false
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "data:") ||
		strings.HasPrefix(low, "javascript:") {
		return false
	}
	clean, _ := mobSplitFilePathAndAnchor(s)
	if clean == "" {
		return false
	}
	if mobIsAbsoluteLocalPath(clean) {
		return true
	}
	if strings.Contains(clean, "://") {
		return false
	}
	if strings.ContainsAny(clean, `/\`) {
		base := path.Base(strings.ReplaceAll(clean, `\`, "/"))
		return base != "" && base != "." && base != ".."
	}
	ext := strings.ToLower(path.Ext(clean))
	if len(ext) < 2 || len(ext) > 8 {
		return false
	}
	switch ext {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".py", ".rs", ".java", ".kt", ".swift",
		".c", ".cc", ".cpp", ".h", ".hpp", ".cs", ".rb", ".php", ".sh", ".sql", ".css", ".scss",
		".html", ".htm", ".xml", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".md", ".txt",
		".srt", ".vtt", ".csv", ".log", ".pdf", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg",
		".mp4", ".mov", ".mp3", ".wav", ".docx", ".xlsx", ".pptx", ".proto", ".graphql":
		return !strings.HasPrefix(clean, ".")
	default:
		return false
	}
}

func (m *MobileApp) renderMobileMarkdownCodeBlock(b *markdown.CodeBlockView) {
	if b == nil {
		return
	}
	c := ui.Current()
	lang := strings.TrimSpace(b.Language)
	langLabel := strings.ToUpper(lang)
	if langLabel == "" {
		langLabel = "CODE"
	}
	copiedSig := ui.NewSignal(false).OwnedWrite()
	var resetTimer func()
	ui.OnCleanup(func() {
		if resetTimer != nil {
			resetTimer()
		}
	})

	ui.Column().
		Style(
			style.Width(style.Percent(100)),
			style.Radius(9),
			style.Background(func() style.Color { return m.currentPalette().CodeBg }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().CodeBorder }),
			style.Overflow(style.Clip),
		).
		Children(func() {
			ui.Row().
				Style(
					style.Width(style.Percent(100)),
					style.Height(30),
					style.Padding(0, 8, 0, 10),
					style.Align(style.Center),
					style.Justify(style.SpaceBetween),
					style.BorderColor(func() style.Color { return m.currentPalette().CodeBorder }),
					style.BorderWidth(0, 0, 1, 0),
				).
				Children(func() {
					ui.Text(langLabel).
						Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(650), style.TextColor(func() style.Color { return m.currentPalette().Muted }), style.SingleLine(true))
					copyBtn := ui.Row().
						Style(
							style.Height(24),
							style.Padding(0, 8),
							style.Gap(4),
							style.Radius(6),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(theme.ColorCardHover)),
							style.Pressed(style.Background(theme.ColorCardActive)),
						).
						Role(ui.RoleButton).
						Label("复制代码")
					copyBtn.Children(func() {
						ui.Show(copiedSig, func() {
							mobSVGIcon("check", 11.5, theme.ColorEmerald)
							ui.Text("已复制").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(theme.ColorEmerald), style.SingleLine(true))
						}, func() {
							mobSVGIcon("copy", 11.5, theme.ColorMuted)
							ui.Text("复制").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(theme.ColorMuted), style.SingleLine(true))
						})
					})
					copyBtn.OnClick(func() {
						code := b.Code()
						m.copyToClipboard(code)
						m.triggerHaptic()
						copiedSig.Set(true)
						m.pushToast("已复制代码块", state.ToastSuccess)
						if resetTimer != nil {
							resetTimer()
						}
						if c != nil {
							resetTimer = c.After(2*time.Second, func() { copiedSig.Set(false) })
						}
					})
				})
			b.Body()
		})
}

// loadMarkdownImage resolves and decodes Markdown image URLs (data:, /api/v1/...,
// workspace/local paths, and http(s)://) with ctx cancellation for MyGo 1.0's built-in
// 6-worker + 128 MiB LRU image pipeline.
func (m *MobileApp) loadMarkdownImage(ctx context.Context, rawURL string) (ui.ImageSource, error) {
	ws, sid, cid := m.activeSessionFileContext()
	ref, ok := mobBuildImageRef(rawURL, ws, sid, cid)
	if !ok {
		return nil, os.ErrInvalid
	}
	if bmp := m.cachedMobileBitmap(ref.CacheKey, ref.URL); bmp != nil {
		return bmp, nil
	}

	cl := m.Client()
	if cl != nil {
		if base, _ := cl.Endpoint(); strings.TrimSpace(base) == "" {
			cl = nil
		}
	}

	var raw []byte
	var err error
	switch {
	case strings.HasPrefix(strings.ToLower(ref.URL), "data:image/"):
		raw, err = mobDecodeDataImageURL(ref.URL)
	case ref.FromAPIURL && cl != nil:
		raw, err = cl.FetchBytes(ctx, ref.URL)
	case ref.FullPath != "" && cl != nil:
		raw, _, err = cl.ReadFileBytes(ctx, ref.FullPath, sid, cid, mobMaxInlineImageBytes)
	case ref.URL != "" && cl != nil:
		raw, err = cl.FetchBytes(ctx, ref.URL)
	case ref.IsHTTP && ref.URL != "":
		raw, err = mobFetchHTTPBytes(ctx, ref.URL, mobMaxInlineImageBytes)
	case ref.FullPath != "" && filepath.IsAbs(ref.FullPath):
		raw, err = os.ReadFile(ref.FullPath)
	default:
		err = os.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, os.ErrNotExist
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("<svg")) || bytes.HasPrefix(trimmed, []byte("<?xml")) {
		if svg, sErr := ui.ParseSVG(trimmed); sErr == nil && svg != nil {
			return svg, nil
		}
	}
	bmp, dErr := ui.DecodeBitmapScaled(raw, mobMaxThumbSidePx)
	if dErr != nil || bmp == nil {
		bmp, dErr = ui.DecodeBitmap(raw)
		if dErr != nil || bmp == nil {
			return nil, dErr
		}
	}
	m.imgMu.Lock()
	m.putMobileImageCacheLocked(ref.CacheKey, bmp, raw)
	m.imgMu.Unlock()
	return bmp, nil
}

func mobComputeTimelineMeta(steps []state.ProcessStep) (summary string, isRunning, hasFailed bool) {
	if len(steps) == 0 {
		return "", false, false
	}
	for _, st := range steps {
		switch st.Status {
		case "running":
			isRunning = true
		case "failed", "error":
			hasFailed = true
		}
	}
	cats := mobDistinctStepCategories(steps)
	catLabels := make([]string, 0, len(cats))
	for _, cat := range cats {
		catLabels = append(catLabels, cat.label)
	}
	return fmt.Sprintf("%s (%d 项)", strings.Join(catLabels, " · "), len(steps)), isRunning, hasFailed
}

func (m *MobileApp) buildMobileStreamRows(snap *mobileSnap) []mobChatRow {
	if m.cachedStreamRows != nil &&
		m.streamRowsCacheVer == snap.StoreVersion &&
		m.streamRowsCacheKey == snap.ActiveSessionKey &&
		snap.StoreVersion > 0 {
		return m.cachedStreamRows
	}
	rows := make([]mobChatRow, 0, len(snap.Messages)+len(snap.Approvals)+3)
	if snap.NextCursor != "" && len(snap.Messages) > 0 {
		rows = append(rows, mobChatRow{
			key:  "mob-load-more-" + snap.NextCursor,
			kind: mobRowLoadMore,
		})
	}
	sessionRunning := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"

	lastUserIdx := -1
	lastVisibleAssistantIdx := -1
	for i, msg := range snap.Messages {
		if msg.Role == "user" {
			lastUserIdx = i
			continue
		}
		isAct := msg.Kind == "thinking" || msg.Kind == "reasoning" || msg.Kind == "tool" || msg.Role == "tool" || len(msg.Tool) > 0
		if !isAct && msg.Role == "assistant" && (strings.TrimSpace(msg.EffectiveText()) != "" || len(msg.Attachments) > 0 || len(msg.Questions) > 0) {
			lastVisibleAssistantIdx = i
		}
	}

	var pendingSteps []state.ProcessStep
	covered := make(map[string]bool)
	flushSteps := func(suffix string) {
		if len(pendingSteps) == 0 {
			return
		}
		tid := "mob-tl-" + pendingSteps[0].ID + "-" + suffix
		rows = append(rows, mobChatRow{
			key:        tid,
			kind:       mobRowProcessOnly,
			steps:      pendingSteps,
			timelineID: tid,
		})
		pendingSteps = nil
	}

	for i, msg := range snap.Messages {
		isAct := msg.Kind == "thinking" || msg.Kind == "reasoning" || msg.Kind == "tool" || msg.Role == "tool" || len(msg.Tool) > 0
		inLiveTail := sessionRunning && i > lastUserIdx && i > lastVisibleAssistantIdx

		if isAct {
			step := mobMessageToProcessStep(msg, inLiveTail)
			pendingSteps = append(pendingSteps, step)
			covered[step.ID] = true
			continue
		}
		if msg.Role == "user" {
			flushSteps("pre-" + msg.ID)
			rows = append(rows, mobChatRow{
				key:  "mob-u-" + msg.ID,
				kind: mobRowUser,
				msg:  msg,
			})
			continue
		}
		if msg.Role == "assistant" && strings.TrimSpace(msg.EffectiveText()) == "" && len(msg.Attachments) == 0 && len(msg.Questions) == 0 {
			if strings.TrimSpace(msg.Thinking) != "" || strings.TrimSpace(msg.Reasoning) != "" {
				cm := msg
				cm.Kind = "thinking"
				step := mobMessageToProcessStep(cm, inLiveTail)
				pendingSteps = append(pendingSteps, step)
				covered[step.ID] = true
			}
			continue
		}
		if msg.Role == "assistant" && (strings.TrimSpace(msg.Thinking) != "" || strings.TrimSpace(msg.Reasoning) != "") {
			cm := msg
			cm.ID = msg.ID + "-thinking"
			cm.Kind = "thinking"
			pendingSteps = append(pendingSteps, mobMessageToProcessStep(cm, false))
		}
		tid := ""
		var attached []state.ProcessStep
		if len(pendingSteps) > 0 {
			tid = "mob-tl-" + msg.ID
			attached = pendingSteps
			pendingSteps = nil
		}
		rows = append(rows, mobChatRow{
			key:        "mob-a-" + msg.ID,
			kind:       mobRowAssistant,
			msg:        msg,
			steps:      attached,
			timelineID: tid,
		})
	}

	if sessionRunning {
		for _, st := range snap.ProcessSteps {
			if !covered[st.ID] && (st.Status == "running" || st.Status == "waiting_approval") {
				pendingSteps = append(pendingSteps, st)
				covered[st.ID] = true
			}
		}
	}
	flushSteps("tail")

	for _, ap := range snap.Approvals {
		if ap.State != "" && ap.State != "pending" {
			continue
		}
		// Strictly isolate inline approvals to the active session to prevent cross-session approval leakage (P0-6).
		if !snap.HasSession || ap.SessionID != snap.Session.ID {
			continue
		}
		if ap.AgentID != "" && snap.Session.AgentID != "" && ap.AgentID != snap.Session.AgentID {
			continue
		}
		rows = append(rows, mobChatRow{
			key:      "mob-ap-" + ap.ID,
			kind:     mobRowApproval,
			approval: ap,
		})
	}

	for i := range rows {
		if len(rows[i].steps) > 0 {
			rows[i].tlSummary, rows[i].tlRunning, rows[i].tlFailed = mobComputeTimelineMeta(rows[i].steps)
		}
	}
	userTurns := 0
	for i := range rows {
		if rows[i].kind == mobRowUser {
			userTurns++
		}
	}
	if snap.StoreVersion > 0 {
		m.streamRowsCacheVer = snap.StoreVersion
		m.streamRowsCacheKey = snap.ActiveSessionKey
		m.cachedStreamRows = rows
		m.cachedStreamTurns = userTurns
	}

	return rows
}

func mobMessageToProcessStep(msg api.Message, allowRunning bool) state.ProcessStep {
	step := state.ProcessStep{
		ID:          msg.ID,
		Kind:        msg.Kind,
		StartedAt:   msg.CreatedAt,
		CompletedAt: msg.CompletedAt,
	}
	if step.Kind == "" {
		step.Kind = "tool"
	}
	if step.Kind == "thinking" || step.Kind == "reasoning" {
		step.Kind = "thinking"
		step.Title = "思考与推理"
		step.Detail = strings.TrimSpace(msg.Thinking)
		if step.Detail == "" {
			step.Detail = strings.TrimSpace(msg.Reasoning)
		}
		if step.Detail == "" {
			step.Detail = strings.TrimSpace(msg.EffectiveText())
		}
		if msg.CompletedAt != "" {
			step.Status = "completed"
		} else if allowRunning {
			step.Status = "running"
		} else {
			step.Status = "completed"
		}
		return step
	}
	var rawStatus string
	var explicitTitle string
	var maps []map[string]any
	if msg.Tool != nil {
		step.ToolName, _ = msg.Tool["name"].(string)
		explicitTitle, _ = msg.Tool["title"].(string)
		rawStatus, _ = msg.Tool["status"].(string)
		argsMap := mobParseToolSubMap(msg.Tool["arguments"])
		payloadMap := mobParseToolSubMap(msg.Tool["payload"])
		inputMap := mobParseToolSubMap(msg.Tool["input"])
		for _, mm := range []map[string]any{argsMap, payloadMap, inputMap} {
			if len(mm) > 0 {
				if step.ToolPayload == nil {
					step.ToolPayload = mm
				}
				maps = append(maps, mm)
			}
		}
		maps = append(maps, msg.Tool)
		step.Command, _ = msg.Tool["command"].(string)
		if strings.TrimSpace(step.Command) == "" {
			step.Command = strings.TrimSpace(mobFirstStringFromMaps(maps, "command", "cmd", "CommandLine", "Command"))
		}
	}
	step.ImagePath, step.ImageQuestion = mobExtractToolImageInfo(msg, step.ToolName, maps)
	if strings.TrimSpace(explicitTitle) != "" {
		step.Title = strings.TrimSpace(explicitTitle)
	} else {
		step.Title = mobDescribeToolTitle(msg, step.ToolName, maps, step.ImagePath)
	}
	if step.Title == "" {
		step.Title = "工具执行"
	}
	rawDetail := strings.TrimSpace(msg.EffectiveText())
	if rawDetail == "" && msg.Tool != nil {
		if out, ok := msg.Tool["output"].(string); ok {
			rawDetail = strings.TrimSpace(out)
		}
	}
	step.Detail = mobUnwrapReadFileJSON(step.ToolName, rawDetail)
	switch strings.ToLower(strings.TrimSpace(rawStatus)) {
	case "failed", "error":
		step.Status = "failed"
	case "running", "in_progress":
		if allowRunning {
			step.Status = "running"
		} else {
			step.Status = "completed"
		}
	default:
		if msg.Error != "" {
			step.Status = "failed"
		} else {
			step.Status = "completed"
		}
	}
	return step
}

func mobParseToolSubMap(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		if len(x) > 0 {
			return x
		}
	case string:
		tr := strings.TrimSpace(x)
		if strings.HasPrefix(tr, "{") && strings.HasSuffix(tr, "}") {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(tr), &parsed); err == nil && len(parsed) > 0 {
				return parsed
			}
		}
	}
	return nil
}

func mobFirstStringFromMaps(maps []map[string]any, keys ...string) string {
	for _, k := range keys {
		for _, mm := range maps {
			if mm == nil {
				continue
			}
			if s, ok := mm[k].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return ""
}

func mobFirstIntFromMaps(maps []map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		for _, mm := range maps {
			if mm == nil {
				continue
			}
			switch v := mm[k].(type) {
			case float64:
				return int(v), true
			case int:
				return v, true
			case int64:
				return int(v), true
			case string:
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					return n, true
				}
			}
		}
	}
	return 0, false
}

func mobIsReadTool(lname string) bool {
	switch lname {
	case "read_file", "fileread", "view_file", "view_file_outline", "view_code_item", "read_resource", "read":
		return true
	default:
		return false
	}
}

func mobIsImageTool(lname string) bool {
	switch lname {
	case "imageview", "image_view", "vision_analyze":
		return true
	default:
		return false
	}
}

func mobTrimPathArg(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "<")
	s = strings.TrimSuffix(s, ">")
	s = strings.Trim(strings.TrimSpace(s), `"'`)
	return strings.TrimSpace(s)
}

func mobIsImageFilename(raw string) bool {
	clean := strings.ToLower(mobTrimPathArg(raw))
	if clean == "" {
		return false
	}
	if strings.HasPrefix(clean, "data:image/") {
		return true
	}
	if strings.HasPrefix(clean, "/api/v1/files/raw?") {
		if u, err := url.Parse(mobTrimPathArg(raw)); err == nil {
			clean = strings.ToLower(strings.TrimSpace(u.Query().Get("path")))
		}
	}
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	if clean == "" || strings.HasSuffix(clean, ".drawio.svg") || strings.HasSuffix(clean, ".excalidraw.svg") {
		return false
	}
	ext := path.Ext(strings.ReplaceAll(clean, `\`, "/"))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp":
		return true
	default:
		return false
	}
}

func mobBaseNameOfPath(raw string) string {
	clean := mobTrimPathArg(raw)
	if clean == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(clean), "/api/v1/files/raw?") {
		if u, err := url.Parse(clean); err == nil {
			if pParam := strings.TrimSpace(u.Query().Get("path")); pParam != "" {
				clean = pParam
			}
		}
	}
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	norm := strings.TrimRight(strings.ReplaceAll(clean, `\`, "/"), "/")
	if norm == "" {
		return ""
	}
	base := path.Base(norm)
	if base == "" || base == "." || base == "/" {
		return ""
	}
	return base
}

func mobImageDisplayName(raw string) string {
	clean := mobTrimPathArg(raw)
	if strings.HasPrefix(strings.ToLower(clean), "data:") {
		return "内联图片"
	}
	if base := mobBaseNameOfPath(clean); base != "" {
		return base
	}
	return "图片"
}

func mobExtractToolImageInfo(msg api.Message, toolName string, maps []map[string]any) (imagePath, question string) {
	lname := strings.ToLower(strings.TrimSpace(toolName))
	question = strings.TrimSpace(mobFirstStringFromMaps(maps, "question", "Question"))
	if msg.Tool != nil {
		rawPath := mobTrimPathArg(mobFirstStringFromMaps(maps,
			"path", "Path", "AbsolutePath", "File", "TargetFile",
			"image_url", "image_path", "imageUrl", "imagePath", "Uri", "Url",
		))
		if rawPath != "" && (mobIsImageTool(lname) || (mobIsReadTool(lname) && mobIsImageFilename(rawPath))) {
			return rawPath, question
		}
	}
	for _, att := range msg.Attachments {
		if att.IsImage() {
			if u := strings.TrimSpace(att.URL); u != "" {
				return u, question
			}
			if sp := strings.TrimSpace(att.SourcePath); sp != "" {
				return sp, question
			}
		}
	}
	return "", ""
}

func mobDescribeToolTitle(msg api.Message, toolName string, maps []map[string]any, imagePath string) string {
	lname := strings.ToLower(strings.TrimSpace(toolName))
	attImageName := func() string {
		for _, att := range msg.Attachments {
			if att.IsImage() && strings.TrimSpace(att.Name) != "" {
				return strings.TrimSpace(att.Name)
			}
		}
		return ""
	}
	if mobIsReadTool(lname) {
		p := mobTrimPathArg(mobFirstStringFromMaps(maps, "path", "Path", "AbsolutePath", "File", "TargetFile", "Uri", "Url"))
		fromAtt := false
		if p == "" && imagePath != "" {
			p = imagePath
			fromAtt = true
		}
		if mobIsImageFilename(p) || imagePath != "" {
			target := p
			if target == "" {
				target = imagePath
			}
			fname := mobImageDisplayName(target)
			if fromAtt {
				if an := attImageName(); an != "" {
					fname = an
				}
			}
			return "查看图片 " + fname
		}
		fname := mobBaseNameOfPath(p)
		if fname == "" {
			fname = "文件"
		}
		if start, ok := mobFirstIntFromMaps(maps, "start_line", "StartLine", "offset"); ok && start > 0 {
			if end, ok2 := mobFirstIntFromMaps(maps, "end_line", "EndLine"); ok2 && end >= start {
				fname = fmt.Sprintf("%s:%d-%d", fname, start, end)
			} else {
				fname = fmt.Sprintf("%s:%d", fname, start)
			}
		}
		return "读取 " + fname
	}
	if mobIsImageTool(lname) {
		p := mobTrimPathArg(mobFirstStringFromMaps(maps, "image_url", "image_path", "imageUrl", "imagePath", "path", "Path", "AbsolutePath", "File", "TargetFile", "Uri", "Url"))
		fname := mobImageDisplayName(p)
		if p == "" {
			if an := attImageName(); an != "" {
				fname = an
			} else if imagePath != "" {
				fname = mobImageDisplayName(imagePath)
			}
		}
		if lname == "vision_analyze" {
			return "视觉分析 " + fname
		}
		return "查看图片 " + fname
	}
	if strings.TrimSpace(toolName) != "" {
		return strings.TrimSpace(toolName)
	}
	return "工具执行"
}

func mobUnwrapReadFileJSON(toolName, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
		return trimmed
	}
	lname := strings.ToLower(strings.TrimSpace(toolName))
	if lname != "" && !mobIsReadTool(lname) {
		return trimmed
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return trimmed
	}
	content, ok := obj["content"].(string)
	if !ok {
		return trimmed
	}
	cleaned := strings.Trim(content, "\r\n")
	if strings.TrimSpace(cleaned) != "" {
		return cleaned
	}
	if hint, ok := obj["hint"].(string); ok && strings.TrimSpace(hint) != "" {
		return strings.TrimSpace(hint)
	}
	return ""
}

func mobIsBinaryImagePlaceholder(out string) bool {
	low := strings.ToLower(strings.TrimSpace(out))
	return strings.HasPrefix(low, "showing binary file of type image/") ||
		strings.HasPrefix(low, "binary file of type image/")
}

// renderChatTab renders the high-density 1:1 MobileWorkspace chat layout:
// compact 2-row session sub-bar (Title + Turn count + Model pill + Context usage),
// full-bleed edge-to-edge message stream powered by MyGo 1.0 ui.List + markdown.Stream,
// and a stably-mounted floating pill composer with image paste & voice hold.
func (m *MobileApp) renderChatTab() {
	if m.expandedTimelines == nil {
		m.expandedTimelines = make(map[string]bool)
	}
	m.ensureMobileMarkdown(m.peekPalette())

	streamVM := ui.NewMemoFunc(func() *mobStreamViewModel {
		m.chatUIRev.Track()
		m.uiRev.Track()
		if m.store != nil {
			_ = m.store.MessagesSig().Get()
			_ = m.store.ActiveSessionSig().Get()
			_ = m.store.ApprovalsSig().Get()
			_ = m.store.TasksSig().Get()
			_ = m.store.ConnectedSig().Get()
			_ = m.store.ConnectionSig().Get()
		}
		snap, _ := m.captureSnapshot()
		rows := m.buildMobileStreamRows(&snap)
		byKey := make(map[string]mobChatRow, len(rows))
		refs := make([]mobChatRowRef, len(rows))
		lastAssistantKey := ""
		userTurns := 0
		for i, r := range rows {
			byKey[r.key] = r
			refs[i] = mobChatRowRef{Key: r.key, Kind: r.kind}
			if r.kind == mobRowAssistant {
				lastAssistantKey = r.key
			} else if r.kind == mobRowUser {
				userTurns++
			}
		}
		isLoadingInitial := snap.MessagesLoading ||
			(snap.HasSession && !snap.MessagesLoaded && m.Client() != nil) ||
			(!snap.HasSession && !snap.Connected && m.Client() != nil)
		mode := "list"
		if len(snap.Messages) == 0 && isLoadingInitial {
			mode = "loading"
		} else if len(rows) == 0 {
			mode = "welcome"
		}
		return &mobStreamViewModel{
			snap:             snap,
			rows:             rows,
			byKey:            byKey,
			refs:             refs,
			mode:             mode,
			sessionRunning:   snap.Session.Status == "running" || snap.Session.Status == "waiting_approval",
			lastAssistantKey: lastAssistantKey,
			userTurns:        userTurns,
		}
	}, nil)

	streamMode := ui.NewMemo(func() string {
		return streamVM.Get().mode
	})
	rowRefsMemo := ui.NewMemoFunc(func() []mobChatRowRef {
		return streamVM.Get().refs
	}, mobChatRowRefsEqual)

	showChatEdgeHandle := ui.NewMemo(func() bool {
		m.uiRev.Track()
		m.chatUIRev.Track()
		m.drawerRev.Track()
		m.sheetRev.Track()
		if m.store != nil {
			_ = m.store.OverlaySig().Get()
		}
		return !m.hasAnyOverlayOpen()
	})

	noosphereBarKey := ui.NewMemo(func() string {
		m.uiRev.Track()
		dark := false
		if m.store != nil {
			_ = m.store.NoosphereSig().Get()
			_ = m.store.ActiveSessionSig().Get()
			_ = m.store.SessionsSig().Get()
			_ = m.store.PluginsSig().Get()
			dark = m.store.DarkSig().Get()
		}
		snap, _ := m.captureSnapshot()
		if !mobIsNoosphereChat(&snap) {
			return ""
		}
		var b strings.Builder
		if dark {
			b.WriteByte('D')
		} else {
			b.WriteByte('L')
		}
		if m.store == nil || m.store.IsPluginEnabled("workspace-noosphere-avatar") {
			b.WriteString("|A1|")
		} else {
			b.WriteString("|A0|")
		}
		b.WriteString(m.mobActiveNoosphereRealmID(&snap))
		for _, rm := range m.collectMobileRealms(&snap) {
			b.WriteByte('|')
			b.WriteString(rm.ID)
			b.WriteByte(':')
			b.WriteString(rm.Slug)
			b.WriteByte(':')
			b.WriteString(rm.Name)
		}
		return b.String()
	})

	ui.Column().
		Key("mob-chat-tab").
		Style(
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Background(func() style.Color { return m.currentPalette().CanvasBg }),
			style.MinHeight(0),
		).
		Children(func() {
			// 0. Noosphere Realm Switcher + Avatar + New Chat bar (when in 识海对话)
			ui.DynamicOn(noosphereBarKey.Get, func(key string) {
				if key == "" {
					return
				}
				snap, _ := m.captureSnapshot()
				m.renderMobileNoosphereChatBar(m.currentPalette(), &snap)
			})

			// 1. Compact 2-row Session Sub-Bar (1:1 MobileWorkspace.tsx: Title + Turns + Model/Approval/Usage pills)
			ui.Dynamic(func() {
				m.uiRev.Track()
				m.sheetRev.Track()
				if m.store != nil {
					_ = m.store.ActiveSessionSig().Get()
					_ = m.store.ComposerSig().Get()
					_ = m.store.MessagesSig().Get()
					_ = m.store.DarkSig().Get()
				}
				vm := streamVM.Get()
				snap := vm.snap
				m.renderMobileSessionSubBar(m.currentPalette(), &snap, vm.userTurns)
			})

			// 2. High-density full-bleed scrollable message stream
			// Note: Left-edge drawer swipe lives on a dedicated 28pt left bezel inside streamHost
			// so it never overlaps the bottom-left composer '+' button or center-screen vertical scrolling.
			streamHost := ui.Box().
				Key("mob-chat-stream-host").
				Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0), style.Overflow(style.Clip))

			streamHost.Children(func() {
				ui.DynamicOn(streamMode.Get, func(mode string) {
					switch mode {
					case "loading":
						m.renderMobileLoadingSkeleton(streamVM)
						return
					case "welcome":
						m.renderChatWelcome(streamVM)
						return
					}

					var list *ui.ListElement[mobChatRowRef, string]
					list = ui.List(rowRefsMemo, func(ref mobChatRowRef) string { return ref.Key }, func(ref mobChatRowRef, _ ui.ListRow) {
						m.renderMobileChatRow(ref, streamVM, list)
					}).
						FollowEnd().
						FollowAnimation(mobChatFollowAnim).
						Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(6, 12, 8, 12), style.Gap(8))
					list.Selectable().CopyData(markdown.CopyData)
					list.PullToRefresh(m.chatPullRefreshingSig, func() {
						m.chatPullBusy.Store(true)
						curSnap, _ := m.peekSnapshot()
						m.refreshActiveSessionFromPull(&curSnap)
					})
					m.chatListEl = list
					ui.OnCleanup(func() {
						if m.chatListEl == list {
							m.chatListEl = nil
						}
					})
					if m.pendingScrollToEnd.Swap(false) {
						list.ScrollToEnd()
					}

					// Track unread messages arriving while the user scrolled up away from bottom (P2-7).
					type mobScrollUnreadSample struct {
						sessKey  string
						msgCount int
						atEnd    bool
					}
					ui.Watch(func() mobScrollUnreadSample {
						vm := streamVM.Get()
						atEnd := list != nil && list.Valid() && list.AtEnd()
						return mobScrollUnreadSample{
							sessKey:  vm.snap.ActiveSessionKey,
							msgCount: len(vm.snap.Messages),
							atEnd:    atEnd,
						}
					}, func(cur, _ mobScrollUnreadSample) {
						if cur.sessKey != m.chatLastAtEndSessKey {
							m.chatLastAtEndSessKey = cur.sessKey
							m.chatLastAtEndCount = cur.msgCount
							if m.chatAwayUnreadSig != nil && m.chatAwayUnreadSig.Peek() != 0 {
								m.chatAwayUnreadSig.Set(0)
							}
							return
						}
						if cur.atEnd {
							m.chatLastAtEndCount = cur.msgCount
							if m.chatAwayUnreadSig != nil && m.chatAwayUnreadSig.Peek() != 0 {
								m.chatAwayUnreadSig.Set(0)
							}
							return
						}
						if cur.msgCount > m.chatLastAtEndCount && m.chatAwayUnreadSig != nil {
							unread := cur.msgCount - m.chatLastAtEndCount
							if m.chatAwayUnreadSig.Peek() != unread {
								m.chatAwayUnreadSig.Set(unread)
							}
						}
					})

					ui.Show(func() bool { return !list.AtEnd() }, func() {
						ui.Row().
							Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(8), style.Justify(style.Center)).
							Children(func() {
								pill := ui.Row().
									Key("mob-scroll-end-pill").
									Style(
										style.Height(30),
										style.Padding(0, 12),
										style.Gap(5),
										style.Align(style.Center),
										style.Radius(99),
										style.Background(func() style.Color { return m.currentPalette().CardBg }),
										style.BorderWidth(1),
										style.BorderColor(func() style.Color {
											if m.chatAwayUnreadSig != nil && m.chatAwayUnreadSig.Get() > 0 {
												return m.currentPalette().Orange
											}
											return m.currentPalette().BorderStrong
										}),
										style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 12, Spread: 0, Color: style.RGBA(0, 0, 0, 0.14)}),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(theme.ColorCardHover)),
										style.Pressed(style.Background(theme.ColorCardActive)),
									).
									Label("回到底部")
								pill.Children(func() {
									mobSVGIcon("arrow-down", 13, theme.ColorOrange)
									ui.Text(func() string {
										if m.chatAwayUnreadSig != nil {
											if n := m.chatAwayUnreadSig.Get(); n > 0 {
												return fmt.Sprintf("有 %d 条新消息", n)
											}
										}
										return "回到底部"
									}).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(theme.ColorInk), style.SingleLine(true))
								})
								pill.OnClick(func() {
									if m.chatAwayUnreadSig != nil {
										m.chatAwayUnreadSig.Set(0)
									}
									list.ScrollToEnd()
									m.triggerHaptic()
								})
							})
					})
				})

				ui.Show(showChatEdgeHandle, func() {
					m.renderLeftEdgeDrawerHandle(14)
				})
			})

			// 3. Stably-mounted Floating Compact Pill Composer + Staged Image Thumbnails
			m.renderMobileComposerDock()
		})
}

func (m *MobileApp) renderMobileChatRow(ref mobChatRowRef, streamVM *ui.Memo[*mobStreamViewModel], list *ui.ListElement[mobChatRowRef, string]) {
	ui.Column().Style(style.Width(style.Percent(100))).Children(func() {
		switch ref.Kind {
		case mobRowLoadMore:
			// Auto-load earlier messages when row 0 naturally enters ui.List's viewport/overscan.
			c := ui.Current()
			ui.Effect(func() {
				vm := streamVM.Get()
				if vm.snap.NextCursor == "" {
					return
				}
				checkedPagination := m.streamPaginationCheckedKey == vm.snap.ActiveSessionKey
				m.streamPaginationCheckedKey = vm.snap.ActiveSessionKey
				atEnd := list != nil && list.Valid() && list.AtEnd()
				if checkedPagination && (!atEnd || len(vm.rows) <= 3) {
					m.loadingOlderMu.Lock()
					loading := m.loadingOlder
					lastCur := m.loadingOlderCursor
					inCooldown := m.olderFailCursor == vm.snap.NextCursor && time.Now().Before(m.olderRetryNotAfter)
					m.loadingOlderMu.Unlock()
					if !loading && !inCooldown && lastCur != vm.snap.NextCursor {
						snapCopy := vm.snap
						if c != nil {
							c.Post(func() { m.loadOlderMessagesWithMode(&snapCopy, false) })
						}
					}
				}
			})
			ui.Dynamic(func() {
				vm := streamVM.Get()
				snap := vm.snap
				m.renderMobileLoadMoreRow(m.currentPalette(), &snap)
			})

		case mobRowUser:
			ui.Dynamic(func() {
				vm := streamVM.Get()
				row, ok := vm.byKey[ref.Key]
				if !ok {
					return
				}
				snap := vm.snap
				m.renderMobileUserBubble(m.currentPalette(), &snap, row.msg)
			})

		case mobRowAssistant:
			m.renderMobileAssistantRowReactive(ref.Key, streamVM)

		case mobRowProcessOnly:
			ui.Dynamic(func() {
				vm := streamVM.Get()
				row, ok := vm.byKey[ref.Key]
				if !ok {
					return
				}
				snap := vm.snap
				m.renderMobileTimelineStrip(m.currentPalette(), &snap, row.timelineID, row.steps, row.tlSummary, row.tlRunning, row.tlFailed)
			})

		case mobRowApproval:
			ui.Dynamic(func() {
				vm := streamVM.Get()
				row, ok := vm.byKey[ref.Key]
				if !ok {
					return
				}
				snap := vm.snap
				m.renderMobileApprovalCard(m.currentPalette(), &snap, row.approval)
			})
		}
	})
}

// renderMobileAssistantRowReactive renders an assistant turn where the Markdown body uses
// MyGo 1.0's incremental markdown.Stream(textFn, doneFn, &m.mdOpts) so 60Hz streaming
// deltas NEVER remount the row or re-parse historical blocks.
func (m *MobileApp) renderMobileAssistantRowReactive(rowKey string, streamVM *ui.Memo[*mobStreamViewModel]) {
	hasSteps := ui.NewMemo(func() bool {
		row, ok := streamVM.Get().byKey[rowKey]
		return ok && len(row.steps) > 0
	})
	hasBody := ui.NewMemo(func() bool {
		row, ok := streamVM.Get().byKey[rowKey]
		return ok && strings.TrimSpace(row.msg.EffectiveText()) != ""
	})
	textFn := func() string {
		if row, ok := streamVM.Get().byKey[rowKey]; ok {
			return strings.TrimSpace(row.msg.EffectiveText())
		}
		return ""
	}
	doneFn := func() bool {
		vm := streamVM.Get()
		row, ok := vm.byKey[rowKey]
		if !ok {
			return true
		}
		if row.msg.CompletedAt != "" {
			return true
		}
		return !(vm.sessionRunning && vm.lastAssistantKey == rowKey)
	}

	ui.Column().Style(style.Width(style.Percent(100)), style.Align(style.Start), style.Gap(5)).Children(func() {
		ui.Show(hasSteps, func() {
			ui.Dynamic(func() {
				vm := streamVM.Get()
				row, ok := vm.byKey[rowKey]
				if !ok || len(row.steps) == 0 {
					return
				}
				snap := vm.snap
				m.renderMobileTimelineStrip(m.currentPalette(), &snap, row.timelineID, row.steps, row.tlSummary, row.tlRunning, row.tlFailed)
			})
		})

		ui.Show(hasBody, func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(0, 2)).Children(func() {
				markdown.Stream(textFn, doneFn, &m.mdOpts)
			})
		})

		ui.Dynamic(func() {
			vm := streamVM.Get()
			row, ok := vm.byKey[rowKey]
			if !ok {
				return
			}
			msg := row.msg
			p := m.currentPalette()
			if strings.TrimSpace(msg.Error) != "" {
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(7), style.Align(style.Center), style.Radius(9), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).
					Children(func() {
						mobSVGIcon("x-circle", 14, p.Red)
						ui.Text(msg.Error).Style(style.FontSize(12.5), style.TextColor(p.Red), style.Grow(1), style.MinWidth(0))
					})
			}
			if len(msg.Attachments) > 0 {
				m.renderMobileAttachmentsRow(p, &vm.snap, msg.Attachments, false)
			}
			if len(msg.Questions) > 0 {
				m.renderMobileAsyncQuestionsCard(p, &vm.snap, msg, vm.snap.Messages, vm.snap.Commands)
			}
		})
	})
}

func (m *MobileApp) renderMobileSessionSubBar(p theme.Palette, snap *mobileSnap, userTurns int) {
	titleText := "星序会话"
	if snap.HasSession {
		titleText = mobileDisplaySessionTitle(snap.Session)
	}
	modelLabel := state.FormatModelTriggerLabel(
		snap.Composer.ModelGroups,
		snap.Composer.SelectedProvider,
		snap.Composer.SelectedModel,
		snap.Composer.SelectedEffort,
	)
	usageText, usageCol := mobFormatContextUsage(p, snap.Usage)

	subBg := p.CanvasBg
	if p.Dark {
		subBg = style.Hex("#16181D")
	}

	ui.Row().Key("mob-session-subbar").
		Style(style.Width(style.Percent(100)), style.Padding(5, 8, 6, 12), style.Gap(6), style.Align(style.Center), style.Background(subBg), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				// Row 1: Session Title + Turn count pill + Running dot
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text(titleText).
						Style(style.FontSize(14), style.FontWeight(680), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))

					if userTurns > 0 {
						turnPill := ui.Row().
							Key("mob-turns-pill").
							Style(style.Height(20), style.Padding(0, 7), style.Gap(2), style.Align(style.Center), style.Radius(99), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Label(fmt.Sprintf("%d 轮", userTurns))
						turnPill.Children(func() {
							ui.Textf("%d 轮", userTurns).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
							mobSVGIcon("chevron-down", 9.5, p.Subtle)
						})
						turnPill.OnClick(func() {
							m.closeAllMenusAndSheets()
							m.activeSessionSheet = "outline"
							m.triggerHaptic()
							m.notifySheet()
						})
					}

					if snap.HasSession && snap.Session.Status == "running" {
						ui.Row().Style(style.Gap(3), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							theme.LiveSpinner(p, 11)
							ui.Text("运行中").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Blue), style.SingleLine(true))
						})
					} else if snap.HasSession && snap.Session.Status == "waiting_approval" {
						mobBadge("待审批", p.Amber, p.AmberSoft)
					}
				})

				// Row 2: Model/Effort selector pill + Context usage pill (1:1 Image 2!)
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
					modelBtn := ui.Row().
						Key("mob-model-pill").
						Style(
							style.Height(24),
							style.Padding(0, 8),
							style.Gap(4),
							style.Align(style.Center),
							style.Radius(99),
							style.Background(p.CardBg),
							style.BorderWidth(1),
							style.BorderColor(p.BorderStrong),
							style.Cursor(style.CursorPointer),
							style.Shrink(1),
							style.MinWidth(0),
							style.Hover(style.Background(p.CardHover)),
							style.Pressed(style.Background(p.CardHover)),
						).
						Label("选择模型")
					modelBtn.Children(func() {
						mobSVGIcon("sparkles", 11.5, p.Orange)
						ui.Text(modelLabel).
							Style(style.FontSize(11), style.FontWeight(640), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
					})
					modelBtn.OnClick(func() {
						curSnap, _ := m.peekSnapshot()
						m.openMobileModelAndApprovalSheet(&curSnap)
					})

					// Compact session permission / approval mode pill (1-tap access to 会话权限)
					if snap.HasSession {
						apMode := snap.ApprovalMode
						apIcon, apShort, apFull, apCol := mobApprovalModeMeta(p, apMode)
						apBg := p.CardBg
						apBorder := p.BorderStrong
						if apMode == "full_access" {
							apBg = p.OrangeSoft
							apBorder = p.Orange.Alpha(0.55)
						} else if apMode == "" {
							apBg = p.WellBg
							apBorder = p.Border
						}
						apBtn := ui.Row().
							Key("mob-approval-pill").
							Style(
								style.Height(24),
								style.Padding(0, 7),
								style.Gap(3.5),
								style.Align(style.Center),
								style.Radius(99),
								style.Background(apBg),
								style.BorderWidth(1),
								style.BorderColor(apBorder),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
								style.Hover(style.Background(p.CardHover)),
								style.Pressed(style.Background(p.CardHover)),
							).
							Label("会话权限：" + apFull)
						apBtn.Children(func() {
							mobSkeuoIcon(apIcon, apIcon, 12.5, apCol)
							ui.Text(apShort).
								Style(style.FontSize(10.5), style.FontWeight(640), style.TextColor(apCol), style.SingleLine(true))
						})
						apBtn.OnClick(func() {
							curSnap, _ := m.peekSnapshot()
							m.openMobileModelAndApprovalSheet(&curSnap)
						})
					}

					usageBtn := ui.Row().
						Key("mob-usage-pill").
						Style(
							style.Height(24),
							style.Padding(0, 8),
							style.Gap(4),
							style.Align(style.Center),
							style.Radius(99),
							style.Background(p.WellBg),
							style.BorderWidth(1),
							style.BorderColor(p.Border),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
							style.Hover(style.Background(p.CardHover)),
							style.Pressed(style.Background(p.CardHover)),
						).
						Label("上下文用量")
					usageBtn.Children(func() {
						ui.Text(usageText).
							Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(580), style.TextColor(usageCol), style.SingleLine(true))
					})
					usageBtn.OnClick(func() {
						m.closeAllMenusAndSheets()
						m.activeSessionSheet = "status"
						m.triggerHaptic()
						m.notifySheet()
					})
				})
			})

			// Right compact session overflow "⋮" trigger (1:1 MobileWorkspace.tsx session operations menu!)
			moreAttrs := []style.Attr{
				style.Width(30),
				style.Height(34),
				style.Radius(8),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Cursor(style.CursorPointer),
				style.NoShrink(true),
			}
			if m.sessionMenuOpen {
				moreAttrs = append(moreAttrs, style.Background(p.OrangeSoft))
			} else {
				moreAttrs = append(moreAttrs,
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
				)
			}
			moreBtn := ui.ButtonBase().Key("mob-session-more-btn").Style(moreAttrs...).Label("会话操作")
			moreBtn.Children(func() {
				icCol := p.Muted
				if m.sessionMenuOpen {
					icCol = p.Orange
				}
				mobSVGIcon("more", 17, icCol)
			})
			moreBtn.OnClick(func() {
				next := !m.sessionMenuOpen
				m.closeAllMenusAndSheets()
				m.drawerOpen = false
				m.sessionMenuOpen = next
				m.triggerHaptic()
				m.notifyDrawer()
				m.notifySheet()
			})
		})
}

func (m *MobileApp) renderMobileLoadMoreRow(p theme.Palette, snap *mobileSnap) {
	m.loadingOlderMu.Lock()
	loading := m.loadingOlder
	hasFailed := m.olderFailCursor == snap.NextCursor && m.olderFailCount > 0
	m.loadingOlderMu.Unlock()

	ui.Row().Key("mob-load-more-row").
		Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Padding(4, 0, 6, 0)).
		Children(func() {
			pill := ui.Row().Key("mob-load-earlier-btn").
				Style(
					style.Height(30),
					style.Padding(0, 12),
					style.Gap(6),
					style.Align(style.Center),
					style.Radius(99),
					style.Background(p.WellBg),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
				).
				Label("加载更早消息")
			pill.Children(func() {
				if loading {
					theme.LiveSpinner(p, 12)
					ui.Text("正在加载更早消息…").Style(style.FontSize(11.5), style.FontWeight(580), style.TextColor(p.Muted), style.SingleLine(true))
				} else if hasFailed {
					mobSVGIcon("refresh", 12.5, p.Amber)
					ui.Text("加载更早消息失败 · 点此重试").Style(style.FontSize(11.5), style.FontWeight(580), style.TextColor(p.Amber), style.SingleLine(true))
				} else {
					mobSVGIcon("chevron-up", 12.5, p.Orange)
					ui.Text("点此查看更早消息").Style(style.FontSize(11.5), style.FontWeight(580), style.TextColor(p.Muted), style.SingleLine(true))
				}
			})
			pill.OnClick(func() {
				m.loadingOlderMu.Lock()
				isLoading := m.loadingOlder
				if !isLoading {
					m.loadingOlderCursor = ""
					m.olderFailCount = 0
					m.olderFailCursor = ""
					m.olderRetryNotAfter = time.Time{}
				}
				m.loadingOlderMu.Unlock()
				if isLoading {
					return
				}
				m.triggerHaptic()
				curSnap, _ := m.peekSnapshot()
				m.loadOlderMessagesWithMode(&curSnap, true)
			})
		})
}

func (m *MobileApp) loadOlderMessages(snap *mobileSnap) {
	m.loadOlderMessagesWithMode(snap, true)
}

func (m *MobileApp) loadOlderMessagesWithMode(snap *mobileSnap, manual bool) {
	finishPull := func() {
		m.chatPullBusy.Store(false)
		m.postUI(func() {
			if m.chatPullRefreshingSig != nil {
				m.chatPullRefreshingSig.Set(false)
			}
		})
	}
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession || snap.NextCursor == "" {
		finishPull()
		return
	}
	m.loadingOlderMu.Lock()
	if m.loadingOlder || m.loadingOlderCursor == snap.NextCursor {
		m.loadingOlderMu.Unlock()
		finishPull()
		return
	}
	if !manual && m.olderFailCursor == snap.NextCursor && time.Now().Before(m.olderRetryNotAfter) {
		m.loadingOlderMu.Unlock()
		finishPull()
		return
	}
	m.loadingOlder = true
	m.loadingOlderCursor = snap.NextCursor
	m.loadingOlderMu.Unlock()
	m.notifyChatUI()

	sess := snap.Session
	cursor := snap.NextCursor
	go func() {
		defer finishPull()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		older, nextCursor, err := cl.ListMessages(ctx, sess.ID, sess.AgentID, cursor, 50)
		var failCount int
		m.loadingOlderMu.Lock()
		m.loadingOlder = false
		if err != nil {
			m.loadingOlderCursor = ""
			if m.olderFailCursor == cursor {
				m.olderFailCount++
			} else {
				m.olderFailCursor = cursor
				m.olderFailCount = 1
			}
			failCount = m.olderFailCount
			shift := failCount - 1
			if shift > 5 {
				shift = 5
			}
			backoff := (3 * time.Second) << shift
			if backoff > 60*time.Second {
				backoff = 60 * time.Second
			}
			m.olderRetryNotAfter = time.Now().Add(backoff)
		} else {
			m.olderFailCursor = ""
			m.olderFailCount = 0
			m.olderRetryNotAfter = time.Time{}
		}
		m.loadingOlderMu.Unlock()

		if err != nil {
			if manual || failCount == 1 {
				m.pushToast("加载更早消息失败："+err.Error(), state.ToastWarning)
			}
			m.notifyChatUI()
			return
		}
		key := sess.Key()
		m.store.Update(func(st *state.State) {
			existing := st.Messages[key]
			seen := make(map[string]bool, len(existing))
			for _, em := range existing {
				seen[em.ID] = true
			}
			merged := make([]api.Message, 0, len(older)+len(existing))
			for _, om := range older {
				if !seen[om.ID] {
					seen[om.ID] = true
					merged = append(merged, om)
				}
			}
			merged = append(merged, existing...)
			st.Messages[key] = merged
			st.MessageNextCursor[key] = nextCursor
		})
		m.notifyChatUI()
	}()
}

func (m *MobileApp) refreshActiveSessionFromPull(snap *mobileSnap) {
	finishPull := func() {
		m.chatPullBusy.Store(false)
		m.postUI(func() {
			if m.chatPullRefreshingSig != nil {
				m.chatPullRefreshingSig.Set(false)
			}
		})
	}
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		finishPull()
		return
	}
	aid, sid := snap.Session.AgentID, snap.Session.ID
	go func() {
		defer finishPull()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		m.loadSessionDetails(ctx, cl, aid, sid)
		m.pushToast("已同步最新消息", state.ToastSuccess)
		m.notifyChatUI()
	}()
}

// renderMobileLoadingSkeleton draws a live pulsing Braun ET66 skeleton transition while
// the first transcript page is loading, preventing any jarring flash of empty starter cards.
func (m *MobileApp) renderMobileLoadingSkeleton(streamVM *ui.Memo[*mobStreamViewModel]) {
	pulse := ui.Loop(1800*time.Millisecond, ui.Linear)
	shimmerA := func() style.Color {
		wave := float32(0.55 + 0.45*math.Sin(float64(pulse.Get())*2*math.Pi))
		if m.currentPalette().Dark {
			return style.Hex("#252831").Alpha(0.55 + 0.45*wave)
		}
		return style.Hex("#EAE7DF").Alpha(0.55 + 0.45*wave)
	}
	shimmerB := func() style.Color {
		wave := float32(0.55 + 0.45*math.Sin(float64(pulse.Get())*2*math.Pi-1.1))
		if m.currentPalette().Dark {
			return style.Hex("#1C1E26").Alpha(0.55 + 0.45*wave)
		}
		return style.Hex("#F2EFE8").Alpha(0.55 + 0.45*wave)
	}

	ui.Column().Key("mob-chat-loading-skeleton").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(18, 14, 20, 14), style.Gap(16)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Align(style.Center), style.Gap(7), style.Padding(2, 0)).Children(func() {
				theme.LiveSpinner(m.peekPalette(), 14)
				ui.Text(func() string {
					snap := streamVM.Get().snap
					if snap.HasSession && strings.TrimSpace(snap.Session.Title) != "" {
						return fmt.Sprintf("正在加载「%s」…", mobileDisplaySessionTitle(snap.Session))
					}
					if !snap.Connected {
						return "正在连接星序服务…"
					}
					return "正在加载对话记录…"
				}).Style(style.FontSize(12.5), style.FontWeight(580), style.TextColor(func() style.Color { return m.currentPalette().Muted }), style.SingleLine(true), style.Ellipsis("…"))
			})

			// Turn 1: User bubble skeleton (right-aligned)
			ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End)).Children(func() {
				ui.Column().
					Style(style.Width(style.Percent(68)), style.Padding(11, 13), style.Gap(7), style.Background(shimmerA), style.Radius(14, 14, 4, 14)).
					Children(func() {
						ui.Box().Style(style.Width(style.Percent(100)), style.Height(11), style.Radius(5), style.Background(shimmerB))
						ui.Box().Style(style.Width(style.Percent(62)), style.Height(11), style.Radius(5), style.Background(shimmerB))
					})
			})

			// Turn 2: Assistant full-bleed markdown skeleton
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(9)).Children(func() {
				ui.Box().Style(style.Width(style.Percent(46)), style.Height(26), style.Radius(10), style.Background(shimmerB))
				ui.Box().Style(style.Width(style.Percent(96)), style.Height(12), style.Radius(5), style.Background(shimmerA))
				ui.Box().Style(style.Width(style.Percent(88)), style.Height(12), style.Radius(5), style.Background(shimmerA))
				ui.Box().Style(style.Width(style.Percent(74)), style.Height(12), style.Radius(5), style.Background(shimmerB))
				ui.Box().Style(style.Width(style.Percent(84)), style.Height(12), style.Radius(5), style.Background(shimmerA))
				ui.Box().Style(style.Width(style.Percent(52)), style.Height(12), style.Radius(5), style.Background(shimmerB))
			})

			// Turn 3: Compact user + assistant follow-up skeleton
			ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End)).Children(func() {
				ui.Box().Style(style.Width(style.Percent(52)), style.Height(34), style.Background(shimmerA), style.Radius(14, 14, 4, 14))
			})
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(9)).Children(func() {
				ui.Box().Style(style.Width(style.Percent(90)), style.Height(12), style.Radius(5), style.Background(shimmerA))
				ui.Box().Style(style.Width(style.Percent(68)), style.Height(12), style.Radius(5), style.Background(shimmerB))
			})
		})
}

func (m *MobileApp) renderChatWelcome(streamVM *ui.Memo[*mobStreamViewModel]) {
	ui.ScrollView().
		Key("mob-chat-welcome-scroll").
		Style(style.Width(style.Fill), style.Height(style.Fill)).
		Children(func() {
			ui.Dynamic(func() {
				vm := streamVM.Get()
				snap := &vm.snap
				p := m.currentPalette()

				ui.Column().
					Style(style.Width(style.Percent(100)), style.Padding(36, 20, 24, 20), style.Align(style.Center), style.Gap(14)).
					Children(func() {
						if logo := theme.BrandLogo(p.Dark); logo != nil {
							ui.Box().
								Style(style.Padding(8), style.Radius(18), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: -4, Color: style.RGBA(0, 0, 0, 0.10)})).
								Children(func() {
									ui.Image(logo).Style(style.Width(48), style.Height(48), style.Radius(12))
								})
						}

						inNoo := mobIsNoosphereChat(snap)
						activeRealm := m.mobActiveNoosphereRealmID(snap)
						realmLabel := m.mobNoosphereRealmLabel(snap, activeRealm)

						title := "星序 · 移动控制台"
						subtitle := "随时随地操控工程会话、审批关键操作、连接识海记忆与多智能体协同。"
						if inNoo {
							title = "识海 · " + realmLabel
							subtitle = "跨项目记忆沉淀、准则守护与领域专属管家对话，可直接切换域或唤醒识海化身。"
						} else if snap.HasSession && strings.TrimSpace(snap.Session.Title) != "" {
							title = strings.TrimSpace(snap.Session.Title)
						}
						ui.Text(title).
							Style(style.FontSize(19), style.FontWeight(700), style.TextColor(p.Ink))

						ui.Text(subtitle).
							Style(style.FontSize(13), style.LineHeight(1.55), style.TextColor(p.Muted))

						type starterItem struct {
							id     string
							icon   string
							label  string
							prompt string
							accent style.Color
							onTap  func()
						}
						var starters []starterItem
						if inNoo {
							starters = []starterItem{
								{
									id:     "noo-avatar",
									icon:   "mic",
									label:  "唤醒识海化身（全屏语音交互）",
									accent: p.Violet,
									onTap:  func() { m.openNoosphereAvatar(activeRealm) },
								},
								{
									id:     "noo-new",
									icon:   "plus",
									label:  "在「" + realmLabel + "」开启识海新对话",
									accent: p.Orange,
									onTap:  func() { m.openNewNoosphereSessionSheet(activeRealm) },
								},
								{
									id:     "noo-pulse",
									icon:   "noosphere",
									label:  "查看识海待确认提案与核心准则",
									accent: p.Violet,
									onTap:  func() { m.SetTab(TabNoosphere) },
								},
								{
									id:     "noo-summary",
									icon:   "sparkles",
									label:  "梳理当前领域的待办与近期进展",
									prompt: "帮我梳理「" + realmLabel + "」领域最近的待办事项、风险与关键进展。",
								},
							}
						} else {
							starters = []starterItem{
								{id: "swarm", icon: "orbit", label: "启动 /swarm 协同", prompt: "/swarm "},
								{id: "plan", icon: "tasks", label: "先制定 /plan 方案", prompt: "/plan "},
								{id: "review", icon: "file-diff", label: "审查当前工作区变更", prompt: "请审查当前工作区的最新变更并列出关键风险。"},
							}
						}

						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8), style.Padding(8, 0, 0, 0)).Children(func() {
							for _, st := range starters {
								st := st
								icCol := p.Orange
								icBg := p.OrangeSoft
								if st.accent.A > 0 {
									icCol = st.accent
									if st.accent == p.Violet {
										icBg = p.VioletSoft
									}
								}
								chip := ui.Row().
									Key("mob-starter-"+st.id).
									Style(
										style.Width(style.Percent(100)),
										style.MinHeight(46),
										style.Padding(10, 14),
										style.Gap(10),
										style.Align(style.Center),
										style.Radius(12),
										style.Background(p.CardBg),
										style.BorderWidth(1),
										style.BorderColor(p.Border),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(p.CardHover)),
										style.Pressed(style.Background(p.CardHover)),
									).
									Label(st.label)
								chip.Children(func() {
									ui.Box().
										Style(style.Width(28), style.Height(28), style.Radius(8), style.Background(icBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
										Children(func() {
											mobSVGIcon(st.icon, 15, icCol)
										})
									ui.Text(st.label).
										Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									mobSVGIcon("chevron-right", 14, p.Subtle)
								})
								chip.OnClick(func() {
									if st.onTap != nil {
										m.triggerHaptic()
										st.onTap()
										return
									}
									m.setComposerText(st.prompt)
									m.lastSyncedStoreInput = st.prompt
									if m.store != nil {
										prompt := st.prompt
										m.store.Update(func(s *state.State) {
											s.Composer.Input = prompt
										})
									}
									m.voiceHolding = false
									m.notifyVoice()
									m.focusComposer()
									m.triggerHaptic()
								})
							}
						})
					})
			})
		})
}

func (m *MobileApp) renderMobileUserBubble(p theme.Palette, snap *mobileSnap, msg api.Message) {
	maxW := float32(316)
	if snap.ViewportW > 120 {
		maxW = min(332, snap.ViewportW*0.84)
	}
	text := strings.TrimSpace(msg.EffectiveText())
	ui.Column().Style(style.Width(style.Percent(100)), style.Align(style.End), style.Gap(4)).Children(func() {
		if len(msg.Attachments) > 0 {
			m.renderMobileAttachmentsRow(p, snap, msg.Attachments, true)
		}
		if text != "" {
			ui.Box().
				Style(style.MaxWidth(maxW), style.Padding(7, 11), style.Background(p.UserBubbleBg), style.BorderWidth(1), style.BorderColor(p.UserBubbleBorder), style.Radius(14, 14, 4, 14)).
				Children(func() {
					ui.Text(text).
						Style(style.FontSize(13.8), style.LineHeight(1.46), style.TextColor(p.Ink))
				})
		}
	})
}

func (m *MobileApp) renderMobileAttachmentsRow(p theme.Palette, snap *mobileSnap, atts []api.Attachment, alignEnd bool) {
	var ws, sid, cid string
	if snap != nil {
		ws = snap.Session.Workspace
		sid = snap.Session.ID
		cid = snap.Session.ConnectionID
		if cid == "" {
			cid = snap.Agent.ConnectionID
		}
	}
	rowAttrs := []style.Attr{style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)}
	if alignEnd {
		rowAttrs = append(rowAttrs, style.Justify(style.End))
	}
	row := ui.Row().Style(rowAttrs...)
	row.Children(func() {
		for _, a := range atts {
			a := a
			if a.IsImage() {
				bmp := m.cachedMobileBitmap(a.ID, a.URL)
				var loading bool
				var cacheKey string
				targetSrc := mobNonEmpty(a.URL, a.SourcePath)
				if bmp == nil && targetSrc != "" {
					if ref, ok := mobBuildImageRef(targetSrc, ws, sid, cid); ok {
						cacheKey = ref.CacheKey
						bmp, loading, _ = m.getOrFetchMobileImage(ref, snap)
					}
				}
				thumb := ui.Box().
					Key("mob-att-img-"+a.ID+a.Name).
					Style(style.Width(88), style.Height(88), style.Radius(10), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Cursor(style.CursorPointer), style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Center)).
					Label("查看附件图片 " + mobNonEmpty(a.Name, "图片"))
				thumb.Children(func() {
					if bmp != nil {
						ui.Image(bmp).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
					} else if loading {
						theme.LiveSpinner(p, 16)
					} else {
						mobSVGIcon("image", 20, p.Subtle)
					}
				})
				thumb.OnClick(func() {
					resolvedURL := a.URL
					if cl := m.Client(); cl != nil && resolvedURL != "" {
						resolvedURL = cl.ResolveURL(resolvedURL)
					}
					rawBytes := m.cachedMobileBytes(a.ID, a.URL)
					if len(rawBytes) == 0 && cacheKey != "" {
						rawBytes = m.cachedMobileBytes(cacheKey, a.URL)
					}
					m.openMobileLightbox([]state.LightboxImage{{
						URL:     resolvedURL,
						Name:    mobNonEmpty(a.Name, "图片"),
						Caption: mobNonEmpty(a.Name, "图片"),
						Bytes:   rawBytes,
					}}, 0)
				})
				continue
			}
			target := mobNonEmpty(a.SourcePath, a.URL)
			chipAttrs := []style.Attr{
				style.Padding(5, 9),
				style.Gap(5),
				style.Align(style.Center),
				style.Radius(8),
				style.Background(p.CardBg),
				style.BorderWidth(1),
				style.BorderColor(p.Border),
			}
			if target != "" {
				chipAttrs = append(chipAttrs,
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
				)
			}
			chip := ui.Row().
				Key("mob-att-" + a.ID + a.Name).
				Style(chipAttrs...).
				Label("附件 " + mobNonEmpty(a.Name, "附件"))
			chip.Children(func() {
				mobSVGIcon("file", 13, p.Muted)
				ui.Text(mobNonEmpty(a.Name, "附件")).Style(style.FontSize(11.5), style.TextColor(p.Ink), style.SingleLine(true), style.MaxWidth(180), style.Ellipsis("…"))
			})
			if target != "" {
				chip.OnClick(func() {
					m.openMobileFileLink(target, snap)
				})
			}
		}
	})
}

func (m *MobileApp) renderMobileTimelineStrip(p theme.Palette, snap *mobileSnap, timelineID string, steps []state.ProcessStep, summaryText string, isRunning, hasFailed bool) {
	if len(steps) == 0 {
		return
	}
	if summaryText == "" {
		summaryText, isRunning, hasFailed = mobComputeTimelineMeta(steps)
	}
	expanded := m.expandedTimelines[timelineID]

	cardBg := p.CardActive
	if p.Dark {
		cardBg = p.CardBg
	}
	borderCol := p.Border
	if isRunning {
		borderCol = p.Blue
	} else if hasFailed {
		borderCol = p.Red.Alpha(0.55)
	}

	ui.Column().
		Key("mob-tl-card-"+timelineID).
		Style(style.Width(style.Percent(100)), style.Radius(11), style.Background(cardBg), style.BorderWidth(1), style.BorderColor(borderCol), style.Overflow(style.Clip)).
		Children(func() {
			hdr := ui.Row().
				Key("mob-tl-hdr-"+timelineID).
				Style(
					style.Width(style.Percent(100)),
					style.MinHeight(34),
					style.Padding(6, 10),
					style.Gap(7),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
				).
				Label(summaryText)
			hdr.Children(func() {
				if isRunning {
					theme.LiveSpinner(p, 14)
				} else {
					chev := "chevron-right"
					if expanded {
						chev = "chevron-down"
					}
					mobSVGIcon(chev, 13, p.Muted)
				}
				ui.Text(summaryText).
					Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				if hasFailed {
					ui.Text("有失败").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true), style.NoShrink(true))
				} else if isRunning {
					ui.Text("运行中").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Blue), style.SingleLine(true), style.NoShrink(true))
				}
			})
			hdr.OnClick(func() {
				if m.chatListEl != nil && m.chatListEl.Valid() {
					m.chatListEl.HoldPlace()
				}
				m.expandedTimelines[timelineID] = !expanded
				m.triggerHaptic()
				m.notifyChatUI()
			})

			if expanded {
				ui.Column().
					Style(style.Width(style.Percent(100)), style.Padding(6, 11, 10, 11), style.Gap(8), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						for idx, st := range steps {
							st := st
							ui.Row().
								Key(fmt.Sprintf("%s-s-%d-%s", timelineID, idx, st.ID)).
								Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Start)).
								Children(func() {
									ui.Box().Style(style.Padding(2, 0, 0, 0), style.NoShrink(true)).Children(func() {
										switch st.Status {
										case "running":
											theme.LiveSpinner(p, 13)
										case "failed", "error":
											mobSVGIcon("x-circle", 13, p.Red)
										case "waiting_approval":
											mobSVGIcon("alert-triangle", 13, p.Amber)
										default:
											mobSVGIcon("check-circle", 13, p.Emerald)
										}
									})
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
										ui.Text(mobNonEmpty(st.Title, "执行步骤")).
											Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
										if strings.TrimSpace(st.ImagePath) != "" {
											m.renderMobileTimelineImageCard(p, snap, timelineID, idx, st)
										} else {
											cmd := strings.TrimSpace(st.Command)
											detail := strings.TrimSpace(st.Detail)
											if cmd != "" {
												ui.Text(cmd).
													Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted))
											} else if detail != "" {
												if mobIsReadTool(strings.ToLower(strings.TrimSpace(st.ToolName))) {
													preview := mobPreviewLines(detail, 6, 360)
													ui.Box().
														Style(style.Width(style.Percent(100)), style.Padding(6, 8), style.Radius(7), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).
														Children(func() {
															ui.Text(preview).
																Style(style.Font("monospace"), style.FontSize(11), style.LineHeight(1.42), style.TextColor(p.Muted))
														})
												} else {
													ui.Text(mobFirstLine(detail, 96)).
														Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted))
												}
											}
										}
									})
								})
						}
					})
			}
		})
}

func (m *MobileApp) renderMobileTimelineImageCard(p theme.Palette, snap *mobileSnap, timelineID string, idx int, st state.ProcessStep) {
	var ws, sid, cid string
	if snap != nil {
		ws = snap.Session.Workspace
		sid = snap.Session.ID
		cid = snap.Session.ConnectionID
	}
	ref, ok := mobBuildImageRef(st.ImagePath, ws, sid, cid)
	if !ok {
		return
	}
	bmp, loading, failed := m.getOrFetchMobileImage(ref, snap)

	openZoom := func() {
		resolvedURL := ref.URL
		if cl := m.Client(); cl != nil && resolvedURL != "" {
			resolvedURL = cl.ResolveURL(resolvedURL)
		}
		raw := m.cachedMobileBytes(ref.CacheKey, ref.URL)
		if len(raw) == 0 && strings.HasPrefix(strings.ToLower(ref.URL), "data:image/") {
			raw, _ = mobDecodeDataImageURL(ref.URL)
		}
		m.openMobileLightbox([]state.LightboxImage{
			{
				URL:     resolvedURL,
				Name:    ref.Filename,
				Caption: ref.Label,
				Bytes:   raw,
			},
		}, 0)
	}

	stageBg := style.Hex("#F5F6F8")
	if p.Dark {
		stageBg = style.Hex("#15171C")
	}
	cardKey := fmt.Sprintf("%s-%d", timelineID, idx)

	ui.Column().Key("mob-tl-img-card-"+cardKey).
		Style(style.Width(style.Percent(100)), style.Padding(7, 8), style.Gap(6), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border)).
		Children(func() {
			// Header: image icon + filename + [大图]
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
				mobSVGIcon("image", 12.5, p.Muted)
				ui.Text(ref.Filename).
					Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				if !failed {
					zoomBtn := ui.Row().Key("mob-tl-img-zoom-"+cardKey).
						Style(
							style.Height(22),
							style.Padding(0, 7),
							style.Gap(3),
							style.Radius(6),
							style.Align(style.Center),
							style.Background(p.CodeBg),
							style.BorderWidth(1),
							style.BorderColor(p.Border),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
							style.Hover(style.Background(p.CardHover)),
							style.Pressed(style.Background(p.CardHover)),
						).
						Label("放大查看 " + ref.Filename)
					zoomBtn.Children(func() {
						mobSVGIcon("zoom-in", 11, p.Muted)
						ui.Text("大图").Style(style.FontSize(10.5), style.FontWeight(620), style.TextColor(p.Ink), style.SingleLine(true))
					})
					zoomBtn.OnClick(func() {
						openZoom()
					})
				}
			})

			// Thumbnail stage (tapping opens mobile Lightbox) or clean path fallback on load error.
			if !failed {
				stage := ui.Box().Key("mob-tl-img-stage-"+cardKey).
					Style(
						style.Width(style.Percent(100)),
						style.Height(156),
						style.Padding(6),
						style.Radius(7),
						style.Background(stageBg),
						style.BorderWidth(1),
						style.BorderColor(p.Border),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.65))),
						style.Pressed(style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.65))),
					).
					Label("预览图片 " + ref.Filename)
				stage.Children(func() {
					if bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(5))
					} else if loading {
						ui.Column().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(5)).Children(func() {
							theme.LiveSpinner(p, 16)
							ui.Text("加载图片预览…").Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
						})
					} else {
						mobSVGIcon("image", 22, p.Subtle)
					}
				})
				stage.OnClick(func() {
					openZoom()
				})
			} else {
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(6, 8), style.Gap(6), style.Radius(6), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder), style.Align(style.Center)).
					Children(func() {
						ui.Text("路径").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
						ui.Text(st.ImagePath).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.Grow(1), style.MinWidth(0))
					})
			}

			if q := strings.TrimSpace(st.ImageQuestion); q != "" {
				ui.Text("问题："+q).
					Style(style.FontSize(11.5), style.LineHeight(1.42), style.TextColor(p.Muted))
			}
			if detail := strings.TrimSpace(st.Detail); detail != "" && (failed || !mobIsBinaryImagePlaceholder(detail)) {
				ui.Text(mobPreviewLines(detail, 6, 360)).
					Style(style.Font("monospace"), style.FontSize(11), style.LineHeight(1.42), style.TextColor(p.Muted))
			}
		})
}

func (m *MobileApp) openMobileLightbox(images []state.LightboxImage, index int) {
	if m.store == nil || len(images) == 0 {
		return
	}
	m.closeAllMenusAndSheets()
	m.drawerOpen = false
	m.store.OpenLightbox(images, index)
	m.triggerHaptic()
	m.notifyDrawer()
	m.notifyUI()
}

func (m *MobileApp) renderMobileApprovalCard(p theme.Palette, snap *mobileSnap, ap api.Approval) {
	if mobChatIsUserInputApproval(ap) {
		m.renderMobileSyncUserInputCard(p, snap, ap)
		return
	}
	m.approvalBusyMu.Lock()
	submitting := m.approvalSubmitting[ap.ID]
	m.approvalBusyMu.Unlock()

	ui.Column().
		Key("mob-approval-"+ap.ID).
		Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(8), style.Radius(14), style.Background(p.CardBg), style.BorderWidth(1.5), style.BorderColor(p.Orange)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(7), style.Align(style.Center)).Children(func() {
				mobSkeuoIcon("approval-strict", "alert-triangle", 17, p.Orange)
				mobBadge("待审批", p.Orange, p.OrangeSoft)
				ui.Text(mobNonEmpty(ap.Title, "操作需要授权确认")).
					Style(style.FontSize(13), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
			})

			if detail := strings.TrimSpace(ap.Detail); detail != "" {
				ui.Box().
					Style(style.Width(style.Percent(100)), style.Padding(7, 9), style.Radius(9), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).
					Children(func() {
						ui.Text(detail).
							Style(style.Font("monospace"), style.FontSize(11), style.LineHeight(1.42), style.TextColor(p.Ink))
					})
			}

			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
				approveBtn := ui.Row().
					Key("mob-ap-ok-"+ap.ID).
					Style(
						style.Grow(1),
						style.Height(44),
						style.Radius(11),
						style.Background(p.Orange),
						style.Justify(style.Center),
						style.Align(style.Center),
						style.Gap(6),
						style.Cursor(style.CursorPointer),
						style.Pressed(style.Background(p.Orange.Alpha(0.85))),
					).
					Disabled(submitting).
					Label("同意")
				approveBtn.Children(func() {
					if submitting {
						theme.LiveSpinner(p, 14)
					} else {
						mobSVGIcon("check", 16, style.Hex("#FFFFFF"))
					}
					ui.Text("同意").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
				})
				approveBtn.OnClick(func() {
					if !submitting {
						m.resolveApproval(snap, ap, true)
					}
				})

				rejectBtn := ui.Row().
					Key("mob-ap-no-"+ap.ID).
					Style(
						style.Grow(1),
						style.Height(44),
						style.Radius(11),
						style.Background(p.CardActive),
						style.BorderWidth(1),
						style.BorderColor(p.Red),
						style.Justify(style.Center),
						style.Align(style.Center),
						style.Gap(6),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.RedSoft)),
						style.Pressed(style.Background(p.RedSoft)),
					).
					Disabled(submitting).
					Label("拒绝")
				rejectBtn.Children(func() {
					mobSVGIcon("x", 16, p.Red)
					ui.Text("拒绝").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(p.Red), style.SingleLine(true))
				})
				rejectBtn.OnClick(func() {
					if !submitting {
						m.resolveApproval(snap, ap, false)
					}
				})
			})
		})
}

func (m *MobileApp) resolveApproval(snap *mobileSnap, ap api.Approval, approve bool) {
	m.approvalBusyMu.Lock()
	if m.approvalSubmitting == nil {
		m.approvalSubmitting = make(map[string]bool)
	}
	if m.approvalSubmitting[ap.ID] {
		m.approvalBusyMu.Unlock()
		return
	}
	m.approvalSubmitting[ap.ID] = true
	m.approvalBusyMu.Unlock()

	prevState := ap.State
	if prevState == "" {
		prevState = "pending"
	}
	nextState := "rejected"
	toastMsg := "已拒绝操作请求"
	if approve {
		nextState = "approved"
		toastMsg = "已同意执行操作"
	}
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			if cur, ok := st.Approvals[ap.ID]; ok {
				if cur.State != "" {
					prevState = cur.State
				}
				cur.State = nextState
				st.Approvals[ap.ID] = cur
			}
		})
	}
	m.triggerHaptic()
	m.notifyChatUI()

	cl := m.Client()
	if cl == nil {
		m.approvalBusyMu.Lock()
		delete(m.approvalSubmitting, ap.ID)
		m.approvalBusyMu.Unlock()
		m.pushToast(toastMsg, state.ToastSuccess)
		return
	}
	sid := ap.SessionID
	if sid == "" && snap != nil {
		sid = snap.Session.ID
	}
	aid := ap.AgentID
	if aid == "" && snap != nil {
		aid = snap.Session.AgentID
	}
	target := ap.TargetID
	if target == "" {
		target = ap.ID
	}
	go func() {
		defer func() {
			m.approvalBusyMu.Lock()
			delete(m.approvalSubmitting, ap.ID)
			m.approvalBusyMu.Unlock()
			m.notifyChatUI()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var (
			cmd api.Command
			err error
		)
		if approve {
			cmd, err = cl.Approve(ctx, sid, aid, target)
		} else {
			cmd, err = cl.Reject(ctx, sid, aid, target)
		}
		if err != nil || cmd.State == "failed" || cmd.State == "cancelled" {
			// Roll back optimistic state so the approval card reappears and user can retry (P1-5).
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					if cur, ok := st.Approvals[ap.ID]; ok {
						cur.State = prevState
						st.Approvals[ap.ID] = cur
					}
				})
			}
			errText := ""
			if err != nil {
				errText = err.Error()
			} else {
				errText = mobNonEmpty(cmd.Error, "后端返回状态 "+cmd.State)
			}
			m.pushToast("审批提交失败，已回滚："+errText, state.ToastError)
			return
		}
		m.pushToast(toastMsg, state.ToastSuccess)
	}()
}

// --- Mobile Interactive Codex requestUserInput & msg.Questions Cards (P0-6) ---

func mobChatIsUserInputApproval(ap api.Approval) bool {
	if ap.Data == nil {
		return false
	}
	method, _ := ap.Data["method"].(string)
	return method == "item/tool/requestUserInput"
}

func mobParseSyncUserInputQuestions(ap api.Approval) []mobSyncUserInputQuestion {
	if ap.Data == nil {
		return nil
	}
	rawQs, ok := ap.Data["questions"].([]any)
	if !ok || len(rawQs) == 0 {
		return nil
	}
	out := make([]mobSyncUserInputQuestion, 0, len(rawQs))
	for i, rq := range rawQs {
		qm, ok := rq.(map[string]any)
		if !ok {
			continue
		}
		id, _ := qm["id"].(string)
		if strings.TrimSpace(id) == "" {
			id = fmt.Sprintf("q-%d", i)
		}
		header, _ := qm["header"].(string)
		question, _ := qm["question"].(string)
		if strings.TrimSpace(question) == "" {
			question = header
		}
		isOther, _ := qm["isOther"].(bool)
		isSecret, _ := qm["isSecret"].(bool)
		var opts []mobSyncUserInputOption
		if rawOpts, ok := qm["options"].([]any); ok {
			for _, ro := range rawOpts {
				switch ov := ro.(type) {
				case map[string]any:
					lbl, _ := ov["label"].(string)
					desc, _ := ov["description"].(string)
					if strings.TrimSpace(lbl) != "" {
						opts = append(opts, mobSyncUserInputOption{Label: lbl, Description: desc})
					}
				case string:
					if strings.TrimSpace(ov) != "" {
						opts = append(opts, mobSyncUserInputOption{Label: ov})
					}
				}
			}
		}
		out = append(out, mobSyncUserInputQuestion{
			ID:       id,
			Header:   header,
			Question: question,
			IsOther:  isOther,
			IsSecret: isSecret,
			Options:  opts,
		})
	}
	return out
}

func (m *MobileApp) mobSyncUserInputFormFor(approvalID string) *mobSyncUserInputFormState {
	m.userInputMu.Lock()
	defer m.userInputMu.Unlock()
	if m.syncUserInputForms == nil {
		m.syncUserInputForms = make(map[string]*mobSyncUserInputFormState)
	}
	st := m.syncUserInputForms[approvalID]
	if st == nil {
		st = &mobSyncUserInputFormState{
			Choices:          make(map[string]string),
			CustomValues:     make(map[string]string),
			CustomSigs:       make(map[string]*ui.Signal[string]),
			SubmittedSummary: make(map[string]string),
		}
		m.syncUserInputForms[approvalID] = st
	}
	return st
}

func (m *MobileApp) mobSyncUserInputCustomSig(st *mobSyncUserInputFormState, qID string) *ui.Signal[string] {
	m.userInputMu.Lock()
	defer m.userInputMu.Unlock()
	if st.CustomSigs == nil {
		st.CustomSigs = make(map[string]*ui.Signal[string])
	}
	if sig, ok := st.CustomSigs[qID]; ok && sig != nil {
		return sig
	}
	sig := ui.NewSignal(st.CustomValues[qID]).OwnedWrite()
	st.CustomSigs[qID] = sig
	return sig
}

func (m *MobileApp) renderMobileSyncUserInputCard(p theme.Palette, snap *mobileSnap, ap api.Approval) {
	questions := mobParseSyncUserInputQuestions(ap)
	st := m.mobSyncUserInputFormFor(ap.ID)

	m.userInputMu.RLock()
	busy := st.Busy
	sent := st.Sent
	skipped := st.Skipped
	errText := st.Error
	choicesCopy := make(map[string]string, len(st.Choices))
	for k, v := range st.Choices {
		choicesCopy[k] = v
	}
	summaryCopy := make(map[string]string, len(st.SubmittedSummary))
	for k, v := range st.SubmittedSummary {
		summaryCopy[k] = v
	}
	m.userInputMu.RUnlock()

	customSigs := make(map[string]*ui.Signal[string], len(questions))
	for _, q := range questions {
		customSigs[q.ID] = m.mobSyncUserInputCustomSig(st, q.ID)
	}

	checkValid := func(track bool) bool {
		if track {
			m.uiRev.Track()
		}
		if len(questions) == 0 {
			return false
		}
		activeChoices := choicesCopy
		if !track {
			m.userInputMu.RLock()
			activeChoices = make(map[string]string, len(st.Choices))
			for k, v := range st.Choices {
				activeChoices[k] = v
			}
			m.userInputMu.RUnlock()
		}
		for _, q := range questions {
			var cust string
			if track {
				cust = customSigs[q.ID].Get()
			} else {
				cust = customSigs[q.ID].Peek()
			}
			ch := activeChoices[q.ID]
			if len(q.Options) == 0 || ch == "__other" {
				if strings.TrimSpace(cust) == "" {
					return false
				}
			} else if strings.TrimSpace(ch) == "" {
				return false
			}
		}
		return true
	}

	submitSync := func(skip bool) {
		if busy || sent {
			return
		}
		if !skip && !checkValid(false) {
			return
		}
		answers := make(map[string]api.UserInputAnswer, len(questions))
		summary := make(map[string]string, len(questions))
		if !skip {
			m.userInputMu.RLock()
			liveChoices := make(map[string]string, len(st.Choices))
			for k, v := range st.Choices {
				liveChoices[k] = v
			}
			m.userInputMu.RUnlock()
			for _, q := range questions {
				val := liveChoices[q.ID]
				if len(q.Options) == 0 || val == "__other" {
					val = strings.TrimSpace(customSigs[q.ID].Peek())
				}
				answers[q.ID] = api.UserInputAnswer{Answers: []string{val}}
				if val != "" {
					if q.IsSecret {
						summary[q.ID] = "••••••"
					} else {
						summary[q.ID] = val
					}
				}
			}
		}
		m.submitMobileSyncUserInput(snap, ap, st, skip, answers, summary)
	}

	ui.Column().
		Key("mob-user-input-"+ap.ID).
		Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(10), style.Radius(14), style.Background(p.CardBg), style.BorderWidth(1.5), style.BorderColor(p.Blue)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(7), style.Align(style.Center)).Children(func() {
				mobBadge("需要回答", p.Blue, p.BlueSoft)
				ui.Text(mobNonEmpty(ap.Title, "Codex 等待你的回答")).
					Style(style.FontSize(13), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
			})

			if sent {
				msgTxt := "回答已发送，等待 Codex 继续。"
				if skipped {
					msgTxt = "已跳过回答，等待 Codex 继续。"
				}
				ui.Text(msgTxt).Style(style.FontSize(12), style.TextColor(p.Muted))
				for qi, q := range questions {
					if ans := summaryCopy[q.ID]; ans != "" {
						ui.Column().Key(fmt.Sprintf("mob-ui-done-%s-%d", ap.ID, qi)).Style(style.Width(style.Percent(100)), style.Gap(3)).Children(func() {
							ui.Text(q.Question).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink))
							ui.Box().Style(style.Width(style.Percent(100)), style.Padding(6, 9), style.Radius(8), style.Background(p.WellBg)).Children(func() {
								ui.Text(ans).Style(style.FontSize(12.5), style.TextColor(p.Ink))
							})
						})
					}
				}
				return
			}

			for qi, q := range questions {
				qi := qi
				q := q
				sig := customSigs[q.ID]
				fieldAttrs := []style.Attr{style.Width(style.Percent(100)), style.Gap(7)}
				if qi > 0 {
					fieldAttrs = append(fieldAttrs, style.Padding(10, 0, 0, 0), style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.Border))
				}
				ui.Column().Key(fmt.Sprintf("mob-ui-field-%s-%s", ap.ID, q.ID)).Style(fieldAttrs...).Children(func() {
					ui.Text(q.Question).Style(style.FontSize(13.5), style.FontWeight(620), style.LineHeight(1.45), style.TextColor(p.Ink))

					if len(q.Options) > 0 {
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
							for oi, opt := range q.Options {
								oi := oi
								opt := opt
								checked := choicesCopy[q.ID] == opt.Label
								optBg, optBd := p.CardActive, p.Border
								if checked {
									optBg, optBd = p.SelectedBg, p.Orange
								}
								row := ui.Row().
									Key(fmt.Sprintf("mob-ui-opt-%s-%s-%d", ap.ID, q.ID, oi)).
									Style(
										style.Width(style.Percent(100)),
										style.MinHeight(44),
										style.Padding(8, 10),
										style.Gap(8),
										style.Align(style.Center),
										style.Radius(10),
										style.Background(optBg),
										style.BorderWidth(1),
										style.BorderColor(optBd),
										style.Cursor(style.CursorPointer),
									).
									Disabled(busy).
									Role(ui.RoleRadio).
									Label(opt.Label)
								row.Children(func() {
									dotBg := style.Transparent
									dotBd := p.BorderStrong
									if checked {
										dotBg = p.Orange
										dotBd = p.Orange
									}
									ui.Box().Style(style.Width(16), style.Height(16), style.Radius(8), style.Background(dotBg), style.BorderWidth(1.5), style.BorderColor(dotBd), style.NoShrink(true))
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
										ui.Text(opt.Label).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Ink))
										if strings.TrimSpace(opt.Description) != "" {
											ui.Text(opt.Description).Style(style.FontSize(11.5), style.LineHeight(1.38), style.TextColor(p.Muted))
										}
									})
								})
								row.OnClick(func() {
									if busy {
										return
									}
									m.userInputMu.Lock()
									st.Choices[q.ID] = opt.Label
									st.SubmissionID = ""
									st.SubmittedAnswers = nil
									st.SubmittedSkip = false
									st.Error = ""
									m.userInputMu.Unlock()
									m.triggerHaptic()
									m.notifyChatUI()
								})
							}

							if q.IsOther {
								otherChecked := choicesCopy[q.ID] == "__other"
								optBg, optBd := p.CardActive, p.Border
								if otherChecked {
									optBg, optBd = p.SelectedBg, p.Orange
								}
								otherRow := ui.Row().
									Key(fmt.Sprintf("mob-ui-other-%s-%s", ap.ID, q.ID)).
									Style(
										style.Width(style.Percent(100)),
										style.MinHeight(44),
										style.Padding(8, 10),
										style.Gap(8),
										style.Align(style.Center),
										style.Radius(10),
										style.Background(optBg),
										style.BorderWidth(1),
										style.BorderColor(optBd),
										style.Cursor(style.CursorPointer),
									).
									Disabled(busy).
									Role(ui.RoleRadio).
									Label("自行填写")
								otherRow.Children(func() {
									dotBg := style.Transparent
									dotBd := p.BorderStrong
									if otherChecked {
										dotBg = p.Orange
										dotBd = p.Orange
									}
									ui.Box().Style(style.Width(16), style.Height(16), style.Radius(8), style.Background(dotBg), style.BorderWidth(1.5), style.BorderColor(dotBd), style.NoShrink(true))
									ui.Text("自行填写").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
								})
								otherRow.OnClick(func() {
									if busy {
										return
									}
									m.userInputMu.Lock()
									st.Choices[q.ID] = "__other"
									st.SubmissionID = ""
									st.SubmittedAnswers = nil
									st.SubmittedSkip = false
									st.Error = ""
									m.userInputMu.Unlock()
									m.triggerHaptic()
									m.notifyChatUI()
								})
							}
						})
					}

					if len(q.Options) == 0 || choicesCopy[q.ID] == "__other" {
						ui.Row().
							Key(fmt.Sprintf("mob-ui-custom-wrap-%s-%s", ap.ID, q.ID)).
							Style(style.Width(style.Percent(100)), style.Height(42), style.Padding(0, 10), style.Align(style.Center), style.Radius(9), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong)).
							Children(func() {
								in := ui.TextInputBase(sig).
									Placeholder("输入你的回答…").
									OnChange(func() {
										val := sig.Peek()
										m.userInputMu.Lock()
										st.CustomValues[q.ID] = val
										st.SubmissionID = ""
										st.SubmittedAnswers = nil
										st.SubmittedSkip = false
										st.Error = ""
										m.userInputMu.Unlock()
									})
								if q.IsSecret {
									in.Password(true)
								}
								in.Key(fmt.Sprintf("mob-ui-custom-%s-%s", ap.ID, q.ID)).
									Style(style.Grow(1), style.MinWidth(0), style.FontSize(13.5), style.TextColor(p.Ink), style.PlaceholderColor(p.Subtle)).
									Label(q.Question).
									Disabled(busy)
							})
					}
				})
			}

			if strings.TrimSpace(errText) != "" {
				ui.Text(errText).Style(style.FontSize(12), style.TextColor(p.Red))
			}

			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
				skipBtn := ui.Row().
					Key("mob-ui-skip-"+ap.ID).
					Style(style.Height(44), style.Padding(0, 16), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
					Disabled(busy).
					Role(ui.RoleButton).
					Label("跳过")
				skipBtn.Children(func() {
					ui.Text("跳过").Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				})
				skipBtn.OnClick(func() {
					if !busy {
						submitSync(true)
					}
				})

				isDisabled := func() bool {
					valid := checkValid(true)
					return busy || !valid
				}
				btnLabel := "提交回答"
				if busy {
					btnLabel = "提交中…"
				}
				submitBtn := ui.Row().
					Key("mob-ui-submit-"+ap.ID).
					Style(
						style.Grow(1),
						style.Height(44),
						style.Radius(11),
						style.Justify(style.Center),
						style.Align(style.Center),
						style.Background(func() style.Color {
							if isDisabled() {
								return p.SubmitDisabled
							}
							return p.Orange
						}),
						style.Cursor(style.CursorPointer),
					).
					Disabled(isDisabled).
					Role(ui.RoleButton).
					Label(btnLabel)
				submitBtn.Children(func() {
					ui.Text(btnLabel).Style(
						style.FontSize(14),
						style.FontWeight(700),
						style.TextColor(func() style.Color {
							if isDisabled() {
								return p.Subtle
							}
							return style.Hex("#FFFFFF")
						}),
						style.SingleLine(true),
					)
				})
				submitBtn.OnClick(func() {
					if !busy && checkValid(false) {
						submitSync(false)
					}
				})
			})
		})
}

func (m *MobileApp) submitMobileSyncUserInput(snap *mobileSnap, ap api.Approval, st *mobSyncUserInputFormState, skip bool, answers map[string]api.UserInputAnswer, summary map[string]string) {
	cl := m.Client()
	if cl == nil {
		m.userInputMu.Lock()
		st.Sent = true
		st.Skipped = skip
		st.SubmittedSummary = summary
		st.Error = ""
		m.userInputMu.Unlock()
		if m.store != nil {
			m.store.Update(func(s *state.State) {
				if cur, ok := s.Approvals[ap.ID]; ok {
					cur.State = "approved"
					s.Approvals[ap.ID] = cur
				}
			})
		}
		m.notifyChatUI()
		return
	}
	sid := strings.TrimSpace(ap.SessionID)
	if sid == "" && snap != nil {
		sid = snap.Session.ID
	}
	aid := strings.TrimSpace(ap.AgentID)
	if aid == "" && snap != nil {
		aid = snap.Session.AgentID
	}

	m.userInputMu.Lock()
	if st.Busy {
		m.userInputMu.Unlock()
		return
	}
	st.Busy = true
	st.Error = ""
	st.SubmissionID = fmt.Sprintf("mob-ui-%s-%d", ap.ID, time.Now().UnixNano())
	subID := st.SubmissionID
	subAns := make(map[string]api.UserInputAnswer, len(answers))
	for k, v := range answers {
		subAns[k] = api.UserInputAnswer{Answers: append([]string(nil), v.Answers...)}
	}
	m.userInputMu.Unlock()
	m.triggerHaptic()
	m.notifyChatUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		accepted, err := cl.RespondUserInput(ctx, sid, api.RespondUserInputPayload{
			ID:        subID,
			AgentID:   aid,
			RequestID: ap.ID,
			Answers:   subAns,
		})
		if err != nil {
			var apiErr *api.APIError
			clearSub := errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500
			m.userInputMu.Lock()
			st.Busy = false
			st.Error = err.Error()
			if clearSub {
				st.SubmissionID = ""
			}
			m.userInputMu.Unlock()
			m.pushToast("回答提交失败："+err.Error(), state.ToastError)
			m.notifyChatUI()
			return
		}
		if !accepted {
			m.userInputMu.Lock()
			st.Busy = false
			st.SubmissionID = ""
			st.Error = "回答尚未确认，请重试"
			m.userInputMu.Unlock()
			m.notifyChatUI()
			return
		}
		m.userInputMu.Lock()
		st.Busy = false
		st.Sent = true
		st.Skipped = skip
		st.SubmittedSummary = summary
		st.Error = ""
		m.userInputMu.Unlock()
		if m.store != nil {
			m.store.Update(func(s *state.State) {
				if cur, ok := s.Approvals[ap.ID]; ok {
					cur.State = "approved"
					s.Approvals[ap.ID] = cur
				}
			})
		}
		m.pushToast("已提交回答", state.ToastSuccess)
		m.notifyChatUI()
	}()
}

func (m *MobileApp) mobAsyncQuestionFormFor(msgID string) *mobAsyncQuestionFormState {
	m.userInputMu.Lock()
	defer m.userInputMu.Unlock()
	if m.asyncQuestionForms == nil {
		m.asyncQuestionForms = make(map[string]*mobAsyncQuestionFormState)
	}
	st := m.asyncQuestionForms[msgID]
	if st == nil {
		st = &mobAsyncQuestionFormState{
			SingleValues: make(map[int]string),
			MultiValues:  make(map[int][]string),
			CustomValues: make(map[int]string),
			CustomSigs:   make(map[int]*ui.Signal[string]),
		}
		m.asyncQuestionForms[msgID] = st
	}
	return st
}

func (m *MobileApp) mobAsyncQuestionCustomSig(st *mobAsyncQuestionFormState, qi int) *ui.Signal[string] {
	m.userInputMu.Lock()
	defer m.userInputMu.Unlock()
	if st.CustomSigs == nil {
		st.CustomSigs = make(map[int]*ui.Signal[string])
	}
	if sig, ok := st.CustomSigs[qi]; ok && sig != nil {
		return sig
	}
	sig := ui.NewSignal(st.CustomValues[qi]).OwnedWrite()
	st.CustomSigs[qi] = sig
	return sig
}

func mobAsyncQuestionAlreadyAnswered(msg api.Message, msgs []api.Message, cmds []api.Command) (bool, string) {
	for i := len(cmds) - 1; i >= 0; i-- {
		cmd := cmds[i]
		if cmd.Action != "send" || cmd.State == "failed" || cmd.State == "cancelled" {
			continue
		}
		if cmd.TargetID == msg.ID || cmd.ID == "async-answer:"+msg.ID {
			return true, strings.TrimSpace(cmd.Text)
		}
	}
	seenMsg := false
	for _, other := range msgs {
		if other.ID == msg.ID {
			seenMsg = true
			continue
		}
		if seenMsg && other.Role == "user" && strings.TrimSpace(other.EffectiveText()) != "" {
			return true, strings.TrimSpace(other.EffectiveText())
		}
	}
	return false, ""
}

func (m *MobileApp) renderMobileAsyncQuestionsCard(p theme.Palette, snap *mobileSnap, msg api.Message, msgs []api.Message, cmds []api.Command) {
	if len(msg.Questions) == 0 {
		return
	}
	st := m.mobAsyncQuestionFormFor(msg.ID)
	answeredInStream, answeredText := mobAsyncQuestionAlreadyAnswered(msg, msgs, cmds)

	m.userInputMu.RLock()
	busy := st.Busy
	sent := st.Sent || answeredInStream
	sentText := mobNonEmpty(st.SentText, answeredText)
	errText := st.Error
	singles := make(map[int]string, len(st.SingleValues))
	for k, v := range st.SingleValues {
		singles[k] = v
	}
	multis := make(map[int][]string, len(st.MultiValues))
	for k, v := range st.MultiValues {
		multis[k] = append([]string(nil), v...)
	}
	m.userInputMu.RUnlock()

	customSigs := make(map[int]*ui.Signal[string], len(msg.Questions))
	for qi := range msg.Questions {
		customSigs[qi] = m.mobAsyncQuestionCustomSig(st, qi)
	}

	buildReply := func(track bool) (string, bool) {
		if track {
			m.uiRev.Track()
		}
		parts := make([]string, 0, len(msg.Questions))
		for qi, q := range msg.Questions {
			var cust string
			if track {
				cust = strings.TrimSpace(customSigs[qi].Get())
			} else {
				cust = strings.TrimSpace(customSigs[qi].Peek())
			}
			var ans string
			if q.MultiSelect {
				m.userInputMu.RLock()
				chosen := append([]string(nil), st.MultiValues[qi]...)
				m.userInputMu.RUnlock()
				if cust != "" && !slices.Contains(chosen, cust) {
					chosen = append(chosen, cust)
				}
				ans = strings.Join(chosen, "、")
			} else {
				m.userInputMu.RLock()
				ans = strings.TrimSpace(st.SingleValues[qi])
				m.userInputMu.RUnlock()
				if cust != "" {
					ans = cust
				}
			}
			if ans == "" {
				return "", false
			}
			if len(msg.Questions) > 1 && strings.TrimSpace(q.Title) != "" {
				parts = append(parts, strings.TrimSpace(q.Title)+"\n"+ans)
			} else {
				parts = append(parts, ans)
			}
		}
		return strings.Join(parts, "\n\n"), len(parts) == len(msg.Questions)
	}

	ui.Column().
		Key("mob-async-q-"+msg.ID).
		Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(10), style.Radius(13), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(7), style.Align(style.Center)).Children(func() {
				mobBadge("交互问答", p.Orange, p.OrangeSoft)
				ui.Text("请选择或填写回答").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Muted), style.Grow(1), style.MinWidth(0))
			})

			if sent {
				ui.Text("已提交回答").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Emerald))
				if sentText != "" {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(7, 9), style.Radius(8), style.Background(p.WellBg)).Children(func() {
						ui.Text(sentText).Style(style.FontSize(12.5), style.TextColor(p.Ink))
					})
				}
				return
			}

			for qi, q := range msg.Questions {
				qi := qi
				q := q
				sig := customSigs[qi]
				qAttrs := []style.Attr{style.Width(style.Percent(100)), style.Gap(6)}
				if qi > 0 {
					qAttrs = append(qAttrs, style.Padding(10, 0, 0, 0), style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.Border))
				}
				ui.Column().Key(fmt.Sprintf("mob-aq-%s-%d", msg.ID, qi)).Style(qAttrs...).Children(func() {
					titleTxt := mobNonEmpty(q.Title, fmt.Sprintf("问题 %d", qi+1))
					if q.MultiSelect {
						titleTxt += "（可多选）"
					}
					ui.Text(titleTxt).Style(style.FontSize(13.5), style.FontWeight(620), style.LineHeight(1.45), style.TextColor(p.Ink))

					if len(q.Options) > 0 {
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
							for oi, opt := range q.Options {
								oi := oi
								optVal := strings.TrimSpace(opt)
								if optVal == "" {
									continue
								}
								optLbl := optVal
								var checked bool
								if q.MultiSelect {
									checked = slices.Contains(multis[qi], optVal)
								} else {
									checked = singles[qi] == optVal
								}
								optBg, optBd := p.CardActive, p.Border
								if checked {
									optBg, optBd = p.SelectedBg, p.Orange
								}
								row := ui.Row().
									Key(fmt.Sprintf("mob-aq-opt-%s-%d-%d", msg.ID, qi, oi)).
									Style(
										style.Width(style.Percent(100)),
										style.MinHeight(42),
										style.Padding(7, 10),
										style.Gap(8),
										style.Align(style.Center),
										style.Radius(10),
										style.Background(optBg),
										style.BorderWidth(1),
										style.BorderColor(optBd),
										style.Cursor(style.CursorPointer),
									).
									Disabled(busy).
									Label(optLbl)
								row.Children(func() {
									dotBg := style.Transparent
									dotBd := p.BorderStrong
									if checked {
										dotBg = p.Orange
										dotBd = p.Orange
									}
									rad := float32(8)
									if q.MultiSelect {
										rad = 4
									}
									ui.Box().Style(style.Width(16), style.Height(16), style.Radius(rad), style.Background(dotBg), style.BorderWidth(1.5), style.BorderColor(dotBd), style.NoShrink(true))
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1.5)).Children(func() {
										ui.Text(optLbl).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Ink))
									})
								})
								row.OnClick(func() {
									if busy {
										return
									}
									m.userInputMu.Lock()
									if q.MultiSelect {
										cur := st.MultiValues[qi]
										if idx := slices.Index(cur, optVal); idx >= 0 {
											st.MultiValues[qi] = append(cur[:idx], cur[idx+1:]...)
										} else {
											st.MultiValues[qi] = append(cur, optVal)
										}
									} else {
										st.SingleValues[qi] = optVal
										st.CustomValues[qi] = ""
									}
									st.Error = ""
									m.userInputMu.Unlock()
									if !q.MultiSelect && sig.Peek() != "" {
										sig.Set("")
									}
									m.triggerHaptic()
									m.notifyChatUI()
								})
							}
						})
					}

					ui.Row().
						Key(fmt.Sprintf("mob-aq-custom-wrap-%s-%d", msg.ID, qi)).
						Style(style.Width(style.Percent(100)), style.Height(40), style.Padding(0, 10), style.Align(style.Center), style.Radius(9), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).
						Children(func() {
							ui.TextInputBase(sig).
								Placeholder("或自行填写回答…").
								OnChange(func() {
									val := sig.Peek()
									m.userInputMu.Lock()
									st.CustomValues[qi] = val
									if !q.MultiSelect && strings.TrimSpace(val) != "" {
										st.SingleValues[qi] = val
									}
									st.Error = ""
									m.userInputMu.Unlock()
								}).
								Key(fmt.Sprintf("mob-aq-custom-%s-%d", msg.ID, qi)).
								Style(style.Grow(1), style.MinWidth(0), style.FontSize(13), style.TextColor(p.Ink), style.PlaceholderColor(p.Subtle)).
								Label(titleTxt + " 自行填写").
								Disabled(busy)
						})
				})
			}

			if strings.TrimSpace(errText) != "" {
				ui.Text(errText).Style(style.FontSize(12), style.TextColor(p.Red))
			}

			isDisabled := func() bool {
				_, ok := buildReply(true)
				return busy || !ok
			}
			btnLabel := "发送回答"
			if busy {
				btnLabel = "发送中…"
			}
			submitBtn := ui.Row().
				Key("mob-aq-submit-"+msg.ID).
				Style(
					style.Width(style.Percent(100)),
					style.Height(44),
					style.Radius(11),
					style.Justify(style.Center),
					style.Align(style.Center),
					style.Background(func() style.Color {
						if isDisabled() {
							return p.SubmitDisabled
						}
						return p.Orange
					}),
					style.Cursor(style.CursorPointer),
				).
				Disabled(isDisabled).
				Role(ui.RoleButton).
				Label(btnLabel)
			submitBtn.Children(func() {
				ui.Text(btnLabel).Style(
					style.FontSize(14),
					style.FontWeight(700),
					style.TextColor(func() style.Color {
						if isDisabled() {
							return p.Subtle
						}
						return style.Hex("#FFFFFF")
					}),
					style.SingleLine(true),
				)
			})
			submitBtn.OnClick(func() {
				if busy {
					return
				}
				if reply, ok := buildReply(false); ok {
					m.submitMobileAsyncQuestionAnswer(snap, msg, st, reply)
				}
			})
		})
}

func (m *MobileApp) submitMobileAsyncQuestionAnswer(snap *mobileSnap, msg api.Message, st *mobAsyncQuestionFormState, replyText string) {
	replyText = strings.TrimSpace(replyText)
	if replyText == "" {
		return
	}
	cl := m.Client()
	if cl == nil {
		m.userInputMu.Lock()
		st.Sent = true
		st.SentText = replyText
		st.Error = ""
		m.userInputMu.Unlock()
		m.notifyChatUI()
		return
	}
	aid := strings.TrimSpace(msg.AgentID)
	if aid == "" && snap != nil {
		aid = snap.Session.AgentID
	}
	sid := strings.TrimSpace(msg.SessionID)
	if sid == "" && snap != nil {
		sid = snap.Session.ID
	}

	m.userInputMu.Lock()
	if st.Busy {
		m.userInputMu.Unlock()
		return
	}
	st.Busy = true
	st.Error = ""
	cmdID := st.SubmittedID
	if cmdID == "" {
		if st.PriorFailed {
			cmdID = fmt.Sprintf("async-answer-%s-%d", msg.ID, time.Now().UnixMilli())
		} else {
			cmdID = "async-answer:" + msg.ID
		}
		st.SubmittedID = cmdID
	}
	m.userInputMu.Unlock()
	m.triggerHaptic()
	m.notifyChatUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		targetID := msg.ID
		cmd, err := cl.CreateCommand(ctx, api.CommandPayload{
			ID:            cmdID,
			AgentID:       aid,
			SessionID:     sid,
			Action:        "send",
			Text:          replyText,
			AttachmentIDs: []string{},
			TargetID:      &targetID,
		})
		if err != nil || cmd.State == "failed" || cmd.State == "cancelled" {
			errMsg := ""
			if err != nil {
				errMsg = err.Error()
			} else {
				errMsg = mobNonEmpty(cmd.Error, "回答未发送，请重试")
			}
			m.userInputMu.Lock()
			st.Busy = false
			st.PriorFailed = true
			st.SubmittedID = ""
			st.Error = errMsg
			m.userInputMu.Unlock()
			m.pushToast("发送回答失败："+errMsg, state.ToastError)
			m.notifyChatUI()
			return
		}
		if m.store != nil {
			m.store.UpsertCommand(cmd)
		}
		m.userInputMu.Lock()
		st.Busy = false
		st.Sent = true
		st.SentText = replyText
		st.Error = ""
		m.userInputMu.Unlock()
		m.pushToast("回答已发送", state.ToastSuccess)
		m.notifyChatUI()
	}()
}

// renderMobileComposerDock mounts a stably-retained pill composer so TextAreaBase
// NEVER remounts across typing, 60Hz streaming deltas, or voice-hold overlay updates.
func (m *MobileApp) renderMobileComposerDock() {
	// Keep TextAreaBase signal synced with external Store composer input mutations
	// (e.g. session switch or persisted composer draft hydration) and legacy field writes.
	if m.store != nil {
		ui.Watch(func() string {
			_ = m.store.ComposerSig().Get()
			_ = m.store.ActiveSessionSig().Get()
			var storeIn string
			m.store.Read(func(st *state.State) {
				storeIn = st.Composer.Input
			})
			return storeIn
		}, func(storeIn, _ string) {
			if storeIn != m.lastSyncedStoreInput {
				m.lastSyncedStoreInput = storeIn
				m.composerInput = storeIn
				if m.composerInputSig.Peek() != storeIn {
					m.composerInputSig.Set(storeIn)
				}
			}
		})
	}
	ui.Watch(m.composerInputSig.Get, func(next, _ string) {
		m.composerInput = next
		if next != m.lastSyncedStoreInput {
			m.lastSyncedStoreInput = next
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					st.Composer.Input = next
				})
			}
		}
	})

	isVoiceHolding := ui.NewMemo(func() bool {
		m.voiceRev.Track()
		return m.voiceHolding
	})

	showVoiceCapture := ui.NewMemo(func() bool {
		m.voiceRev.Track()
		m.chatUIRev.Track()
		if m.isVoiceHoldOwnedBy("capture") {
			return true
		}
		return len(m.composerInputSig.Get()) == 0 && !m.composerFocusedSig.Get()
	})

	showExpandChip := ui.NewMemo(func() bool {
		txt := m.composerInputSig.Get()
		return len([]rune(txt)) >= 24 || strings.Contains(txt, "\n")
	})

	// Floating high-density bottom dock (1:1 Image 2):
	// Staged image thumbnails float right above left edge + single rounded pill composer.
	ui.Column().
		Key("mob-composer-dock").
		Style(style.Width(style.Percent(100)), style.Padding(2, 10, 6, 10), style.Gap(6), style.NoShrink(true)).
		Children(func() {
			// Live queued messages strip synced with PC & Web (1:1 desktop composer queue strip).
			ui.Dynamic(func() {
				if m.store != nil {
					_ = m.store.TasksSig().Get()
					_ = m.store.ActiveSessionSig().Get()
					_ = m.store.DarkSig().Get()
				}
				m.chatUIRev.Track()
				snap, _ := m.captureSnapshot()
				m.renderMobileQueuedCommandsStrip(m.currentPalette(), &snap)
			})

			// Floating staged attachment thumbnails strip (1:1 Image 2 bottom-left thumbnail with dark × badge!)
			ui.Dynamic(func() {
				if m.store != nil {
					_ = m.store.ComposerSig().Get()
					_ = m.store.DarkSig().Get()
				}
				m.chatUIRev.Track()
				snap, _ := m.captureSnapshot()
				if len(snap.Composer.Attachments) == 0 {
					return
				}
				p := m.currentPalette()
				ui.Row().Key("mob-staged-attachments").
					Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Padding(2, 2, 0, 2)).
					Children(func() {
						for _, att := range snap.Composer.Attachments {
							att := att
							m.renderStagedAttachmentThumb(p, att)
						}
					})
			})

			// Compact "展开编辑 · N 字" utility chip when composing longer/multi-line text (1:1 MobileWorkspace.tsx)
			ui.Show(showExpandChip, func() {
				ui.Row().Key("mob-expand-editor-row").
					Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Padding(0, 2)).
					Children(func() {
						expBtn := ui.Row().Key("mob-expand-editor-chip").
							Style(
								style.Height(24),
								style.Padding(0, 9),
								style.Gap(4),
								style.Align(style.Center),
								style.Radius(99),
								style.Background(func() style.Color { return m.currentPalette().CardBg }),
								style.BorderWidth(1),
								style.BorderColor(func() style.Color { return m.currentPalette().Border }),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(theme.ColorCardHover)),
								style.Pressed(style.Background(theme.ColorCardActive)),
							).
							Label("展开长消息编辑")
						expBtn.Children(func() {
							mobSVGIcon("maximize", 11.5, theme.ColorOrange)
							ui.Text(func() string {
								return fmt.Sprintf("展开编辑 · %d 字", len([]rune(m.composerInputSig.Get())))
							}).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(theme.ColorMuted), style.SingleLine(true))
						})
						expBtn.OnClick(func() {
							m.closeAllMenusAndSheets()
							m.activeSessionSheet = "expanded-editor"
							m.triggerHaptic()
							m.notifySheet()
						})
					})
			})

			// Single floating pill composer: [+] [草稿箱] [Auto-Grow TextArea / VoiceHold] [🎤] [Send/Stop]
			// Bottom-aligned controls stay anchored as the TextArea auto-grows from 1 to 6 real wrapped lines!
			ui.Row().Key("mob-composer-pill").
				Style(
					style.Width(style.Percent(100)),
					style.MinHeight(44),
					style.Padding(4, 6),
					style.Gap(3),
					style.Align(style.End),
					style.Radius(22),
					style.Background(func() style.Color { return m.currentPalette().CardBg }),
					style.BorderWidth(1),
					style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
					style.Shadow(style.BoxShadow{X: 0, Y: 3, Blur: 12, Spread: -2, Color: style.LightDark(style.RGBA(15, 23, 42, 0.08), style.RGBA(0, 0, 0, 0.36))}),
				).
				Children(func() {
					// 1. "+" Pure Attachment Picker button (iOS native action sheet: Photos / Camera / Files / Paste Image)
					attachBtn := ui.Box().
						Key("mob-attach-btn").
						Style(
							style.Width(32),
							style.Height(34),
							style.Radius(16),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
							style.Hover(style.Background(theme.ColorCardHover)),
							style.Pressed(style.Background(theme.ColorCardActive)),
						).
						Label("添加附件")
					attachBtn.Children(func() {
						mobSVGIcon("plus", 18, theme.ColorInk)
					})
					attachBtn.OnClick(func() {
						m.closeAllMenusAndSheets()
						m.attachSheetOpen = true
						m.triggerHaptic()
						m.notifySheet()
					})

					// 2. Compact Draft Shelf icon button (1:1 Image 2!)
					draftBtn := ui.Box().
						Key("mob-draft-btn").
						Style(
							style.Width(32),
							style.Height(34),
							style.Radius(16),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
							style.Hover(style.Background(theme.ColorCardHover)),
							style.Pressed(style.Background(theme.ColorCardActive)),
						).
						Label("草稿箱")
					draftBtn.Children(func() {
						mobSkeuoIcon("inbox", "archive", 18, theme.ColorMuted)
						ui.Show(func() bool {
							if m.store != nil {
								_ = m.store.DraftsSig().Get()
								_ = m.store.ActiveSessionSig().Get()
							}
							snap, _ := m.captureSnapshot()
							return snap.DraftCount > 0
						}, func() {
							ui.Box().
								Style(style.Position(style.Absolute), style.Top(4), style.Right(3), style.Width(7), style.Height(7), style.Radius(4), style.Background(theme.ColorOrange))
						})
					})
					draftBtn.OnClick(func() {
						curSnap, _ := m.peekSnapshot()
						m.toggleMobileDraftStash(&curSnap)
					})

					// 3. Center auto-growing TextArea using MyGo's real wrapped Lines(1, 6) shaping (incl. CJK & IME!)
					//    Press-and-hold (>= 350ms) on the unfocused empty input box activates live real-time STT.
					//    Once focused (keyboard open, CJK pinyin preedit, or native iOS Paste menu), the overlay
					//    unmounts immediately so touches reach TextAreaBase directly with zero keyboard deadlock.
					ui.Show(isVoiceHolding, func() {
						m.renderMobileVoiceHoldBar()
					}, func() {
						ui.Box().Key("mob-composer-input-well").
							Style(style.Grow(1), style.MinWidth(0), style.Padding(1, 2, 1, 2)).
							Children(func() {
								ta := ui.TextAreaBase(m.composerInputSig).
									Lines(1, 6).
									Placeholder("发消息，按住说话…").
									OnTextKey(func(k ui.TextKey) bool {
										// On mobile soft keyboards, plain Return inserts a newline (users tap Send);
										// hardware keyboards may use Cmd+Enter / Ctrl+Enter to send (P1-13).
										if k.Key == ui.KeyEnter && (k.Mods&(ui.Super|ui.Ctrl)) != 0 {
											cur := strings.TrimSpace(k.Text())
											curSnap, _ := m.peekSnapshot()
											if cur != "" || len(curSnap.Composer.Attachments) > 0 {
												m.setComposerText(cur)
												m.sendComposerMessage(&curSnap)
												k.SetText("")
											}
											return true
										}
										return false
									}).
									OnPaste(func(pastedText string) bool {
										if strings.TrimSpace(pastedText) == "" {
											curSnap, _ := m.peekSnapshot()
											if m.tryPasteClipboardImage(&curSnap) {
												m.focusComposer()
												return true
											}
										}
										return false
									})
								ta.Key("mob-composer-textarea").
									Style(
										style.Width(style.Percent(100)),
										style.Padding(6, 2, 7, 2),
										style.FontSize(14.5),
										style.LineHeight(1.42),
										style.TextColor(theme.ColorInk),
										style.PlaceholderColor(theme.ColorSubtle),
									).
									FocusRing(false).
									Label("消息输入框").
									OnFocus(func(focused bool) {
										m.composerFocusedSig.Set(focused)
									})
								m.composerTA = ta
								ui.OnCleanup(func() {
									if m.composerTA == ta {
										m.composerTA = nil
									}
									m.composerFocusedSig.Set(false)
								})
								if m.focusComposerNextFrame {
									if c := ui.Current(); c != nil {
										c.Post(m.flushPendingUIActions)
									}
								}

								// Unfocused empty-input press-and-hold capture layer (P0-7 + PR #1365):
								// - Mounted ONLY when input is empty AND TextArea is NOT focused (or while a
								//   capture-originated voice hold is actively in progress).
								// - Quick tap (< 350ms): focuses TextArea so keyboard opens cleanly and this
								//   overlay unmounts, leaving CJK marked-text preedit, native iOS Paste menu,
								//   and keyboard re-open taps 100% unobstructed.
								// - Hold (>= 350ms): activates live STT; DragAxis() claims pointer drag so MyGo's
								//   8pt touchSlop never cancels the press when sliding up to Cancel / Edit, while
								//   native ui.PointerCancel accurately cancels on system touch interruptions.
								ui.Show(showVoiceCapture, func() {
									var capBox ui.Element
									capBox = ui.Box().Key("mob-voice-hold-capture").
										Ref(&m.voiceCaptureEl).
										Style(style.Position(style.Absolute), style.Top(0), style.Right(0), style.Bottom(0), style.Left(0), style.Cursor(style.CursorPointer)).
										DragAxis().
										OnPointer(func(ev ui.PointerEvent) {
											curSnap, _ := m.peekSnapshot()
											wellW := curSnap.ViewportW - 156
											if wellW < 140 {
												wellW = 140
											}
											m.handleVoiceHoldPointer(ev, &curSnap, "capture", capBox.Bounds(), wellW, false)
										})
								})
							})
					})

					// 4. Compact Mic / Voice toggle icon inside pill (1:1 Image 2!)
					//    When in text mode: quick tap switches to full-width "按住说话" bar (hiding keyboard);
					//    press-and-hold (>= 350ms) starts live STT directly even while TextArea is focused or non-empty.
					var voiceBtn ui.Element
					voiceBtn = ui.Box().
						Key("mob-voice-toggle").
						Ref(&m.voiceToggleEl).
						Style(
							style.Width(32),
							style.Height(34),
							style.Radius(16),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
							style.Background(func() style.Color {
								if isVoiceHolding.Get() {
									return m.currentPalette().OrangeSoft
								}
								return style.Transparent
							}),
							style.Hover(style.Background(theme.ColorCardHover)),
							style.Pressed(style.Background(theme.ColorCardActive)),
						).
						Label(func() string {
							if isVoiceHolding.Get() {
								return "切回文字输入"
							}
							return "按住说话"
						}).
						DragAxis().
						OnPointer(func(ev ui.PointerEvent) {
							curSnap, _ := m.peekSnapshot()
							toggleWellW := curSnap.ViewportW - 156
							if toggleWellW < 140 {
								toggleWellW = 140
							}
							if !m.voiceHolding || m.isVoiceHoldOwnedBy("toggle") {
								m.handleVoiceHoldPointer(ev, &curSnap, "toggle", voiceBtn.Bounds(), toggleWellW, false)
								return
							}
							if ev.Button > 0 && ev.Kind == ui.PointerPress {
								return
							}
							if ev.Kind == ui.PointerRelease {
								m.voiceHolding = false
								m.cancelMobileVoiceSession()
								m.focusComposer()
								m.triggerHaptic()
								m.notifyVoice()
							}
						})
					voiceBtn.Children(func() {
						ui.Show(isVoiceHolding, func() {
							mobSVGIcon("edit", 16, theme.ColorOrange)
						}, func() {
							mobSVGIcon("mic", 17, theme.ColorMuted)
						})
					})

					// 5. Circular 36x36 Send (#2563EB) or Stop (#EA580C) button
					ui.Dynamic(func() {
						if m.store != nil {
							_ = m.store.ActiveSessionSig().Get()
							_ = m.store.ComposerSig().Get()
						}
						txt := m.composerInputSig.Get()
						p := m.currentPalette()
						snap, _ := m.captureSnapshot()
						isRunning := snap.Session.Status == "running"
						hasInput := strings.TrimSpace(txt) != "" || len(snap.Composer.Attachments) > 0

						if isRunning && !hasInput {
							stopBtn := ui.Box().
								Key("mob-stop-btn").
								Style(style.Width(36), style.Height(36), style.Radius(18), style.Background(style.Hex("#EA580C")), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
								Label("停止生成")
							stopBtn.Children(func() {
								mobSVGIcon("stop", 15, style.Hex("#FFFFFF"))
							})
							stopBtn.OnClick(func() {
								curSnap, _ := m.peekSnapshot()
								m.stopActiveSession(&curSnap)
							})
							return
						}

						sendBg := p.SubmitDisabled
						sendIconCol := p.Subtle
						sendLabel := "发送消息"
						if hasInput {
							if isRunning {
								sendBg = p.Orange
								sendLabel = "加入待发送队列"
							} else {
								sendBg = style.Hex("#2563EB")
							}
							sendIconCol = style.Hex("#FFFFFF")
						}
						sendBtn := ui.Box().
							Key("mob-send-btn").
							Style(style.Width(36), style.Height(36), style.Radius(18), style.Background(sendBg), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Label(sendLabel)
						sendBtn.Children(func() {
							mobSVGIcon("send", 15, sendIconCol)
						})
						sendBtn.OnClick(func() {
							curSnap, _ := m.peekSnapshot()
							if strings.TrimSpace(m.composerText()) != "" || len(curSnap.Composer.Attachments) > 0 {
								m.sendComposerMessage(&curSnap)
							}
						})
					})
				})
		})
}

func (m *MobileApp) renderStagedAttachmentThumb(p theme.Palette, att state.ComposerAttachment) {
	if att.Attachment.IsImage() {
		bmp := m.cachedMobileBitmap(att.Key, att.Attachment.URL)
		if bmp == nil && len(att.RawBytes) > 0 {
			bmp = m.decodeAndCacheMobileBitmap(att.Key, att.RawBytes)
		}
		wrap := ui.Box().
			Key("mob-staged-"+att.Key).
			Style(style.Width(58), style.Height(58), style.NoShrink(true))
		wrap.Children(func() {
			ui.Box().
				Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(10), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Center)).
				Children(func() {
					if bmp != nil {
						ui.Image(bmp).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
					} else {
						mobSVGIcon("image", 20, p.Subtle)
					}
				})

			rmBtn := ui.Box().
				Key("mob-staged-rm-"+att.Key).
				Style(style.Position(style.Absolute), style.Top(-5), style.Right(-5), style.Width(20), style.Height(20), style.Radius(10), style.Background(style.Hex("#1F2329")), style.BorderWidth(1.5), style.BorderColor(p.CanvasBg), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
				Label("移除附件 " + att.Attachment.Name)
			rmBtn.Children(func() {
				mobSVGIcon("x", 11, style.Hex("#FFFFFF"))
			})
			rmBtn.OnClick(func() {
				m.removeStagedAttachment(att.Key)
			})
		})
		return
	}

	chip := ui.Row().
		Key("mob-staged-file-"+att.Key).
		Style(style.Height(32), style.Padding(0, 8), style.Gap(5), style.Align(style.Center), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.NoShrink(true))
	chip.Children(func() {
		mobSVGIcon("file", 13, p.Muted)
		ui.Text(mobNonEmpty(att.Attachment.Name, "文件")).Style(style.FontSize(11.5), style.TextColor(p.Ink), style.SingleLine(true), style.MaxWidth(140), style.Ellipsis("…"))
		rmBtn := ui.Box().
			Key("mob-staged-rm-"+att.Key).
			Style(style.Width(18), style.Height(18), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
			Label("移除附件 " + att.Attachment.Name)
		rmBtn.Children(func() { mobSVGIcon("x", 11, p.Muted) })
		rmBtn.OnClick(func() {
			m.removeStagedAttachment(att.Key)
		})
	})
}

const (
	mobMaxInlineImageBytes = int64(12 * 1024 * 1024)
	mobMaxCachedBitmaps    = 36
	mobMaxThumbSidePx      = 640
	mobMaxCachedRawBytes   = 1024 * 1024
)

type mobImageRef struct {
	Label      string
	Filename   string
	FullPath   string
	URL        string
	CacheKey   string
	IsHTTP     bool
	FromAPIURL bool
}

func mobIsAbsoluteLocalPath(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(strings.ToLower(trimmed), "/api/") {
		return false
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\\`) {
		return true
	}
	if len(trimmed) >= 3 && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) && trimmed[1] == ':' && (trimmed[2] == '/' || trimmed[2] == '\\') {
		return true
	}
	return false
}

func mobParseLocalFileHref(raw string) string {
	cleaned := mobTrimPathArg(raw)
	if cleaned == "" {
		return ""
	}
	lower := strings.ToLower(cleaned)
	if strings.HasPrefix(lower, "file://") {
		if u, err := url.Parse(cleaned); err == nil {
			p := u.Path
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				p = "//" + u.Host + p
			}
			if dec, decErr := url.PathUnescape(p); decErr == nil {
				p = dec
			}
			if len(p) >= 3 && p[0] == '/' && ((p[1] >= 'a' && p[1] <= 'z') || (p[1] >= 'A' && p[1] <= 'Z')) && p[2] == ':' {
				p = p[1:]
			}
			return strings.TrimSpace(p)
		}
		rest := strings.TrimPrefix(cleaned[len("file://"):], "localhost")
		if idx := strings.IndexByte(rest, '#'); idx > 0 {
			rest = rest[:idx]
		}
		if len(rest) >= 3 && rest[0] == '/' && ((rest[1] >= 'a' && rest[1] <= 'z') || (rest[1] >= 'A' && rest[1] <= 'Z')) && rest[2] == ':' {
			rest = rest[1:]
		}
		return strings.TrimSpace(rest)
	}
	if strings.HasPrefix(lower, "file:") {
		rest := strings.TrimPrefix(cleaned, "file:")
		if idx := strings.IndexByte(rest, '#'); idx > 0 {
			rest = rest[:idx]
		}
		if len(rest) >= 3 && rest[0] == '/' && ((rest[1] >= 'a' && rest[1] <= 'z') || (rest[1] >= 'A' && rest[1] <= 'Z')) && rest[2] == ':' {
			rest = rest[1:]
		}
		return strings.TrimSpace(rest)
	}
	if idx := strings.IndexByte(cleaned, '#'); idx > 0 {
		cleaned = cleaned[:idx]
	}
	return strings.TrimSpace(cleaned)
}

func mobResolvePathWithWorkspace(rawPath, workspace string) string {
	p := strings.TrimSpace(rawPath)
	if p == "" || mobIsAbsoluteLocalPath(p) {
		return p
	}
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return p
	}
	if strings.Contains(ws, `\`) && !strings.Contains(ws, "/") {
		return strings.TrimRight(ws, `\`) + `\` + strings.ReplaceAll(p, "/", `\`)
	}
	return filepath.Join(ws, p)
}

func mobNormalizePathKey(raw string) string {
	s := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "/")
	if len(s) >= 2 && s[1] == ':' {
		return strings.ToLower(s)
	}
	return s
}

func mobBuildFilesRawAPIURL(fullPath, sessionID, connectionID string) string {
	q := url.Values{}
	q.Set("path", fullPath)
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	if connectionID != "" {
		q.Set("connection_id", connectionID)
	}
	return "/api/v1/files/raw?" + q.Encode()
}

func mobBuildImageRef(rawTarget, workspace, sessionID, connectionID string) (mobImageRef, bool) {
	target := mobTrimPathArg(rawTarget)
	if target == "" {
		return mobImageRef{}, false
	}
	lower := strings.ToLower(target)
	switch {
	case strings.HasPrefix(lower, "data:image/"):
		h := fnv.New64a()
		_, _ = h.Write([]byte(target))
		return mobImageRef{
			Label:    "内联图片",
			Filename: "内联图片",
			URL:      target,
			CacheKey: fmt.Sprintf("data:%x:%d", h.Sum64(), len(target)),
		}, true
	case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
		fname := mobImageDisplayName(target)
		return mobImageRef{
			Label:    fname,
			Filename: fname,
			URL:      target,
			CacheKey: "url:" + target,
			IsHTTP:   true,
		}, true
	case strings.HasPrefix(lower, "/api/v1/"):
		var fp string
		if u, err := url.Parse(target); err == nil && strings.EqualFold(u.Path, "/api/v1/files/raw") {
			fp = strings.TrimSpace(u.Query().Get("path"))
		}
		fname := mobImageDisplayName(target)
		cacheKey := "url:" + target
		if fp != "" {
			cacheKey = "file:" + mobNormalizePathKey(fp)
		}
		return mobImageRef{
			Label:      fname,
			Filename:   fname,
			FullPath:   fp,
			URL:        target,
			CacheKey:   cacheKey,
			FromAPIURL: true,
		}, true
	default:
		parsed := mobParseLocalFileHref(target)
		if parsed == "" {
			parsed = target
		}
		fullPath := mobResolvePathWithWorkspace(parsed, workspace)
		fname := mobImageDisplayName(fullPath)
		cacheKey := "file:" + mobNormalizePathKey(fullPath)
		if connectionID != "" {
			cacheKey = "file:" + connectionID + ":" + mobNormalizePathKey(fullPath)
		}
		return mobImageRef{
			Label:    fname,
			Filename: fname,
			FullPath: fullPath,
			URL:      mobBuildFilesRawAPIURL(fullPath, sessionID, connectionID),
			CacheKey: cacheKey,
		}, true
	}
}

func mobDecodeDataImageURL(rawURL string) ([]byte, error) {
	comma := strings.IndexByte(rawURL, ',')
	if comma <= 0 {
		return nil, os.ErrInvalid
	}
	meta := strings.ToLower(rawURL[:comma])
	payload := strings.TrimSpace(rawURL[comma+1:])
	if strings.Contains(meta, ";base64") {
		if decoded, err := base64.StdEncoding.DecodeString(payload); err == nil {
			return decoded, nil
		}
		return base64.RawStdEncoding.DecodeString(payload)
	}
	unescaped, err := url.PathUnescape(payload)
	if err != nil {
		return nil, err
	}
	return []byte(unescaped), nil
}

func mobFetchHTTPBytes(ctx context.Context, targetURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	if maxBytes <= 0 {
		maxBytes = mobMaxInlineImageBytes
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func (m *MobileApp) getOrFetchMobileImage(ref mobImageRef, snap *mobileSnap) (bmp *ui.Bitmap, loading bool, failed bool) {
	if ref.CacheKey == "" {
		return nil, false, true
	}
	m.imgMu.RLock()
	if cached := m.imgCache[ref.CacheKey]; cached != nil {
		m.imgMu.RUnlock()
		return cached, false, false
	}
	if ref.URL != "" {
		if cached := m.imgCache[ref.URL]; cached != nil {
			m.imgMu.RUnlock()
			return cached, false, false
		}
	}
	isFailed := m.imgFailed[ref.CacheKey]
	isFetching := m.imgFetching[ref.CacheKey]
	m.imgMu.RUnlock()

	if isFailed {
		return nil, false, true
	}
	if isFetching {
		return nil, true, false
	}

	m.imgMu.Lock()
	if m.imgFetching == nil {
		m.imgFetching = make(map[string]bool)
	}
	if m.imgFetching[ref.CacheKey] {
		m.imgMu.Unlock()
		return nil, true, false
	}
	m.imgFetching[ref.CacheKey] = true
	m.imgMu.Unlock()

	var sid, cid string
	if snap != nil {
		sid = snap.Session.ID
		cid = snap.Session.ConnectionID
	}

	go func(r mobImageRef, sessionID, connectionID string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		cl := m.Client()
		if cl != nil {
			if base, _ := cl.Endpoint(); strings.TrimSpace(base) == "" {
				cl = nil
			}
		}

		var raw []byte
		var err error
		switch {
		case strings.HasPrefix(strings.ToLower(r.URL), "data:image/"):
			raw, err = mobDecodeDataImageURL(r.URL)
		case r.FromAPIURL && cl != nil:
			raw, err = cl.FetchBytes(ctx, r.URL)
		case r.FullPath != "" && cl != nil:
			raw, _, err = cl.ReadFileBytes(ctx, r.FullPath, sessionID, connectionID, mobMaxInlineImageBytes)
		case r.URL != "" && cl != nil:
			raw, err = cl.FetchBytes(ctx, r.URL)
		case r.IsHTTP && r.URL != "":
			raw, err = mobFetchHTTPBytes(ctx, r.URL, mobMaxInlineImageBytes)
		case r.FullPath != "" && filepath.IsAbs(r.FullPath):
			raw, err = os.ReadFile(r.FullPath)
		default:
			err = os.ErrNotExist
		}

		var decoded *ui.Bitmap
		if err == nil && len(raw) > 0 {
			decoded, err = ui.DecodeBitmapScaled(raw, mobMaxThumbSidePx)
			if err != nil || decoded == nil {
				decoded, err = ui.DecodeBitmap(raw)
			}
		}

		m.imgMu.Lock()
		delete(m.imgFetching, r.CacheKey)
		if m.imgFailed == nil {
			m.imgFailed = make(map[string]bool)
		}
		if err == nil && decoded != nil {
			m.putMobileImageCacheLocked(r.CacheKey, decoded, raw)
			if r.URL != "" && r.URL != r.CacheKey {
				m.putMobileImageCacheLocked(r.URL, decoded, raw)
			}
			delete(m.imgFailed, r.CacheKey)
		} else {
			m.imgFailed[r.CacheKey] = true
		}
		m.imgMu.Unlock()
		m.notifyChatUI()
	}(ref, sid, cid)

	return nil, true, false
}

func (m *MobileApp) putMobileImageCacheLocked(key string, bmp *ui.Bitmap, raw []byte) {
	if m.imgCache == nil {
		m.imgCache = make(map[string]*ui.Bitmap)
	}
	if m.imgBytes == nil {
		m.imgBytes = make(map[string][]byte)
	}
	if _, exists := m.imgCache[key]; !exists {
		m.imgOrder = append(m.imgOrder, key)
		for len(m.imgOrder) > mobMaxCachedBitmaps {
			evict := m.imgOrder[0]
			m.imgOrder = m.imgOrder[1:]
			delete(m.imgCache, evict)
			delete(m.imgBytes, evict)
		}
	}
	m.imgCache[key] = bmp
	if len(raw) > 0 && len(raw) <= mobMaxCachedRawBytes {
		m.imgBytes[key] = append([]byte(nil), raw...)
	} else {
		delete(m.imgBytes, key)
	}
}

func (m *MobileApp) cachedMobileBitmap(key, rawURL string) *ui.Bitmap {
	m.imgMu.RLock()
	defer m.imgMu.RUnlock()
	if key != "" {
		if b := m.imgCache[key]; b != nil {
			return b
		}
	}
	if rawURL != "" {
		if b := m.imgCache[rawURL]; b != nil {
			return b
		}
	}
	return nil
}

func (m *MobileApp) cachedMobileBytes(key, rawURL string) []byte {
	m.imgMu.RLock()
	defer m.imgMu.RUnlock()
	if key != "" {
		if b := m.imgBytes[key]; len(b) > 0 {
			return append([]byte(nil), b...)
		}
	}
	if rawURL != "" {
		if b := m.imgBytes[rawURL]; len(b) > 0 {
			return append([]byte(nil), b...)
		}
	}
	return nil
}

func (m *MobileApp) decodeAndCacheMobileBitmap(key string, raw []byte) *ui.Bitmap {
	if key == "" || len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(raw, mobMaxThumbSidePx)
	if err != nil || bmp == nil {
		bmp, err = ui.DecodeBitmap(raw)
		if err != nil || bmp == nil {
			return nil
		}
	}
	m.imgMu.Lock()
	m.putMobileImageCacheLocked(key, bmp, raw)
	m.imgMu.Unlock()
	return bmp
}

func (m *MobileApp) removeStagedAttachment(key string) {
	if key == "" || m.store == nil {
		return
	}
	m.store.Update(func(st *state.State) {
		next := make([]state.ComposerAttachment, 0, len(st.Composer.Attachments))
		for _, a := range st.Composer.Attachments {
			if a.Key != key {
				next = append(next, a)
			}
		}
		st.Composer.Attachments = next
	})
	m.triggerHaptic()
	m.notifyChatUI()
}

func (m *MobileApp) toggleMobileDraftStash(snap *mobileSnap) {
	if m.store == nil {
		return
	}
	scope := snap.DraftScope
	if scope == "" {
		scope = state.ScopeForProject(snap.ProjectID)
	}
	rawInput := m.composerText()
	curText := strings.TrimSpace(rawInput)
	hasAtts := len(snap.Composer.Attachments) > 0
	if curText != "" || hasAtts {
		var res state.DraftActionResult
		m.store.Update(func(st *state.State) {
			if st.Drafts != nil {
				res = st.Drafts.ClickStashOrToggleWithSession(scope, snap.Session.Title, rawInput, st.Composer.Attachments)
				if res.Action == "stashed" {
					st.Composer.Input = res.NextText
					st.Composer.Attachments = res.NextAttachments
				}
			}
		})
		if res.Action == "stashed" {
			m.setComposerText("")
			m.lastSyncedStoreInput = ""
			m.triggerHaptic()
			m.pushToast("已暂存并同步到项目草稿箱", state.ToastSuccess)
			m.syncMobileDraftShelfOpAsync(scope, "stash", "")
		}
		return
	}
	// Empty composer: open interactive Draft Shelf bottom sheet and refresh from server so
	// PC/Web/Mobile drafts are immediately visible and selectable.
	m.closeAllMenusAndSheets()
	m.activeSessionSheet = "draft-shelf"
	m.triggerHaptic()
	m.notifySheet()
	go m.fetchMobileDraftShelfAsync(snap.Session, snap.Project, snap.Agent, scope)
}

// tryPasteClipboardImage reads native iOS/desktop clipboard images (UIPasteboard.general via MyGo)
// or files and stages them directly as composer attachments with live thumbnails.
func (m *MobileApp) tryPasteClipboardImage(snap *mobileSnap) bool {
	if !mygo.App.IsReady() {
		return false
	}
	if files, err := mygo.Clipboard.ReadFiles(); err == nil && len(files) > 0 {
		attached := 0
		for _, path := range files {
			if raw, rErr := os.ReadFile(path); rErr == nil && len(raw) > 0 {
				name := filepath.Base(path)
				m.stageMobileAttachmentBytes(snap, name, mobDetectMediaType(name, raw), path, raw)
				attached++
			}
		}
		if attached > 0 {
			m.triggerHaptic()
			m.pushToast(fmt.Sprintf("已粘贴 %d 个附件", attached), state.ToastSuccess)
			return true
		}
	}
	if imgBytes := mygo.Clipboard.ReadImage(); len(imgBytes) > 0 {
		name := fmt.Sprintf("clipboard-%s.png", time.Now().Format("150405"))
		m.stageMobileAttachmentBytes(snap, name, mobDetectMediaType(name, imgBytes), "", imgBytes)
		m.triggerHaptic()
		m.pushToast("已粘贴剪贴板图片", state.ToastSuccess)
		return true
	}
	return false
}

func (m *MobileApp) stageMobileAttachmentBytes(snap *mobileSnap, name, mediaType, sourcePath string, raw []byte) {
	if len(raw) == 0 || m.store == nil {
		return
	}
	seq := m.attachSeq.Add(1)
	key := fmt.Sprintf("mob-att-%d-%d", time.Now().UnixNano(), seq)
	cp := append([]byte(nil), raw...)
	if mediaType == "" {
		mediaType = mobDetectMediaType(name, cp)
	}
	ca := state.ComposerAttachment{
		Key: key,
		Attachment: api.Attachment{
			Name:       name,
			MediaType:  mediaType,
			Size:       int64(len(cp)),
			SourcePath: sourcePath,
		},
		RawBytes: cp,
	}
	if ca.Attachment.IsImage() {
		_ = m.decodeAndCacheMobileBitmap(key, cp)
	}

	originKey := ""
	if snap != nil {
		originKey = snap.ActiveSessionKey
	}
	m.store.Update(func(st *state.State) {
		st.Composer.Attachments = append(st.Composer.Attachments, ca)
	})
	m.notifyChatUI()

	cl := m.Client()
	if cl == nil {
		return
	}
	pending := &mobPendingUpload{
		done:       make(chan struct{}),
		sessionKey: originKey,
	}
	m.attUploadMu.Lock()
	if m.attUploads == nil {
		m.attUploads = make(map[string]*mobPendingUpload)
	}
	m.attUploads[key] = pending
	m.attUploadMu.Unlock()

	go func(attKey, sessKey, fName, mType string, payload []byte, pnd *mobPendingUpload) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		uploaded, err := cl.UploadAttachment(ctx, fName, mType, payload)
		m.attUploadMu.Lock()
		pnd.uploaded = uploaded
		pnd.err = err
		close(pnd.done)
		m.attUploadMu.Unlock()
		if err != nil {
			m.pushToast("上传图片失败："+err.Error(), state.ToastError)
			return
		}
		if uploaded.ID != "" {
			if bmp := m.cachedMobileBitmap(attKey, ""); bmp != nil {
				rawCopy := m.cachedMobileBytes(attKey, "")
				m.imgMu.Lock()
				m.putMobileImageCacheLocked(uploaded.ID, bmp, rawCopy)
				if uploaded.URL != "" {
					m.putMobileImageCacheLocked(uploaded.URL, bmp, rawCopy)
				}
				m.imgMu.Unlock()
			}
			m.store.UpdateComposerAttachment(sessKey, attKey, uploaded)
		}
		m.Invalidate()
	}(key, originKey, name, mediaType, cp, pending)
}

func (m *MobileApp) pickMobilePhotos(snap *mobileSnap) {
	if !mygo.App.IsReady() {
		m.pushToast("相册选择器仅在真机运行时可用", state.ToastInfo)
		return
	}
	exts := []string{"png", "jpg", "jpeg", "webp", "gif", "heic", "mov", "mp4"}
	if runtime.GOOS == "ios" {
		// Routed to native iOS PHPickerViewController by Host.swift + AstrorderMediaPicker.swift
		exts = []string{"astrorder-photo-library"}
	}
	m.openMobileDialogAndStage(snap, "从相册选择图片", true, exts)
}

func (m *MobileApp) pickMobileCamera(snap *mobileSnap) {
	if !mygo.App.IsReady() {
		m.pushToast("相机仅在真机运行时可用", state.ToastInfo)
		return
	}
	exts := []string{"jpg", "jpeg", "png"}
	if runtime.GOOS == "ios" {
		// Routed to native iOS UIImagePickerController (.camera) by Host.swift + AstrorderMediaPicker.swift
		exts = []string{"astrorder-camera"}
	}
	m.openMobileDialogAndStage(snap, "拍摄照片", false, exts)
}

func (m *MobileApp) pickMobileFiles(snap *mobileSnap) {
	if !mygo.App.IsReady() {
		m.pushToast("文件选择器仅在真机运行时可用", state.ToastInfo)
		return
	}
	m.openMobileDialogAndStage(snap, "选择文件", true, []string{"png", "jpg", "jpeg", "webp", "gif", "heic", "pdf", "txt", "md", "json", "csv", "zip"})
}

const (
	mobMaxImageAttachmentBytes = int64(20 * 1024 * 1024)
	mobMaxFileAttachmentBytes  = int64(50 * 1024 * 1024)
)

func mobAttachmentMaxBytes(name string) int64 {
	if mobIsImageFilename(name) {
		return mobMaxImageAttachmentBytes
	}
	return mobMaxFileAttachmentBytes
}

func cleanupMobilePickerTempPath(pth string) {
	clean := filepath.Clean(strings.TrimSpace(pth))
	if clean == "" {
		return
	}
	dir := filepath.Dir(clean)
	baseDir := filepath.Base(dir)
	if strings.HasPrefix(baseDir, "astrorder-picked-") || strings.HasPrefix(baseDir, "astrorder-camera-") {
		_ = os.Remove(clean)
		_ = os.Remove(dir) // succeeds when directory is now empty
	}
}

func readMobileAttachmentBounded(pth string) ([]byte, int64, error) {
	fi, err := os.Stat(pth)
	if err != nil {
		return nil, 0, err
	}
	if fi.IsDir() {
		return nil, 0, errors.New("不支持直接添加文件夹")
	}
	limit := mobAttachmentMaxBytes(filepath.Base(pth))
	if fi.Size() > limit {
		return nil, limit, fmt.Errorf("超过 %dMB 上传限制", limit/(1024*1024))
	}
	f, err := os.Open(pth)
	if err != nil {
		return nil, limit, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, limit, err
	}
	if int64(len(data)) > limit {
		return nil, limit, fmt.Errorf("超过 %dMB 上传限制", limit/(1024*1024))
	}
	return data, limit, nil
}

func (m *MobileApp) openMobileDialogAndStage(snap *mobileSnap, title string, multiple bool, extensions []string) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:    title,
			Multiple: multiple,
			Filters: []mygo.FileFilter{
				{Name: title, Extensions: extensions},
			},
		})
		if err != nil {
			if msg := strings.TrimSpace(err.Error()); msg != "" && !strings.Contains(strings.ToLower(msg), "cancel") {
				m.pushToast(msg, state.ToastWarning)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		attached := 0
		for _, pth := range paths {
			raw, _, rErr := readMobileAttachmentBounded(pth)
			cleanupMobilePickerTempPath(pth)
			if rErr != nil {
				m.pushToast(fmt.Sprintf("无法添加 %s：%v", filepath.Base(pth), rErr), state.ToastWarning)
				continue
			}
			if len(raw) == 0 {
				continue
			}
			name := filepath.Base(pth)
			m.stageMobileAttachmentBytes(snap, name, mobDetectMediaType(name, raw), pth, raw)
			attached++
		}
		if attached > 0 {
			m.triggerHaptic()
			m.pushToast(fmt.Sprintf("已添加 %d 个附件", attached), state.ToastSuccess)
		}
	}()
}

func mobDetectMediaType(name string, raw []byte) string {
	if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			if semi := strings.IndexByte(mt, ';'); semi >= 0 {
				mt = strings.TrimSpace(mt[:semi])
			}
			return mt
		}
	}
	if len(raw) > 0 {
		return http.DetectContentType(raw)
	}
	return "application/octet-stream"
}

func (m *MobileApp) renderMobileVoiceHoldBar() {
	// Stably mounted "按住说话" bar: DragAxis() claims pointer drag ownership so sliding
	// up > 8pt touchSlop to Cancel/Edit is never canceled by scroll takeover, while native
	// ui.PointerCancel cancels accurately on system touch interruptions.
	var bar ui.Element
	bar = ui.Row().
		Key("mob-voice-hold-bar").
		Ref(&m.voiceBarEl).
		Style(
			style.Grow(1),
			style.Height(42),
			style.Radius(14),
			style.Padding(0, 14),
			style.Gap(8),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Cursor(style.CursorPointer),
			style.Dynamic(func() style.Attr {
				m.voiceRev.Track()
				p := m.currentPalette()
				active, _, zone, _, _ := m.voiceHoldSnapshot()
				if active {
					barBg := p.Orange
					if zone == "cancel" {
						barBg = style.Hex("#DC2626")
					} else if zone == "edit" {
						barBg = style.Hex("#10B981")
					}
					return style.Of(style.Background(barBg), style.BorderWidth(1.5), style.BorderColor(barBg))
				}
				return style.Of(style.Background(p.CardBg), style.BorderWidth(1.5), style.BorderColor(p.BorderStrong))
			}),
		).
		Label("按住说话").
		DragAxis().
		OnPointer(func(ev ui.PointerEvent) {
			curSnap, _ := m.peekSnapshot()
			wellW := curSnap.ViewportW - 156
			if wellW < 140 {
				wellW = 140
			}
			m.handleVoiceHoldPointer(ev, &curSnap, "bar", bar.Bounds(), wellW, true)
		})

	bar.Children(func() {
		ui.Dynamic(func() {
			m.voiceRev.Track()
			p := m.currentPalette()
			active, statusStr, zone, _, _ := m.voiceHoldSnapshot()
			if active {
				mobSVGIcon("mic", 17, style.Hex("#FFFFFF"))
				label := "松手发送 · 上滑取消/编辑"
				if zone == "cancel" {
					label = "松手取消"
				} else if zone == "edit" {
					label = "松手编辑文字"
				}
				ui.Text(label).
					Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
			} else if statusStr == "transcribing" {
				mobSVGIcon("mic", 16, p.Orange)
				ui.Text("正在识别语音…").
					Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
			} else {
				mobSVGIcon("mic", 16, p.Orange)
				ui.Text("按住说话").
					Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
			}
		})
	})
}

func (m *MobileApp) sendComposerMessage(snap *mobileSnap) {
	text := strings.TrimSpace(m.composerText())
	var staged []state.ComposerAttachment
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			staged = append([]state.ComposerAttachment(nil), st.Composer.Attachments...)
		})
	}
	if text == "" && len(staged) == 0 {
		return
	}
	m.setComposerText("")
	m.lastSyncedStoreInput = ""
	if snap != nil {
		snap.Composer.Input = ""
		snap.Composer.Attachments = nil
	}
	m.triggerHaptic()

	agentID := snap.Session.AgentID
	sessionID := snap.Session.ID
	if agentID == "" {
		agentID = snap.Agent.ID
	}
	optimisticAtts := make([]api.Attachment, 0, len(staged))
	for _, sa := range staged {
		a := sa.Attachment
		if a.ID == "" {
			a.ID = sa.Key
		}
		optimisticAtts = append(optimisticAtts, a)
	}
	outgoingText := state.ExpandSystemMentions(text, api.ScopeKey(agentID, sessionID))
	enqueue := snap != nil && (snap.Session.Status == "running" || snap.Session.Status == "waiting_approval")
	var tempQueueID string
	var localMsgID string
	if m.store != nil {
		nowStr := time.Now().UTC().Format(time.RFC3339)
		if enqueue {
			tempQueueID = fmt.Sprintf("mob-q-%d", time.Now().UnixNano())
			tempCmd := api.Command{
				ID:          tempQueueID,
				SessionID:   sessionID,
				AgentID:     agentID,
				Action:      "enqueue",
				State:       "queued",
				Text:        outgoingText,
				Attachments: optimisticAtts,
				CreatedAt:   nowStr,
			}
			m.store.Update(func(st *state.State) {
				st.Composer.Input = ""
				st.Composer.Attachments = nil
			})
			m.store.UpsertCommand(tempCmd)
			m.pushToast("已加入待发送队列", state.ToastSuccess)
		} else {
			// Use "optimistic-" prefix so store.SetMessages & reducer.go deduplicate server echo cleanly (P1-2).
			localMsgID = fmt.Sprintf("optimistic-mob-%d", time.Now().UnixNano())
			localMsg := api.Message{
				ID:          localMsgID,
				SessionID:   sessionID,
				AgentID:     agentID,
				Role:        "user",
				Kind:        "message",
				Text:        outgoingText,
				Attachments: optimisticAtts,
				CreatedAt:   nowStr,
			}
			m.store.Update(func(st *state.State) {
				key := st.ActiveSessionKey
				if key == "" && agentID != "" && sessionID != "" {
					key = api.ScopeKey(agentID, sessionID)
					st.ActiveSessionKey = key
				}
				if key != "" {
					st.Messages[key] = append(st.Messages[key], localMsg)
				}
				st.Composer.Input = ""
				st.Composer.Attachments = nil
			})
			m.scrollChatToEnd()
		}
	}
	m.notifyChatUI()

	cl := m.Client()
	if cl == nil || sessionID == "" || agentID == "" {
		return
	}
	provider := snap.Composer.SelectedProvider
	model := snap.Composer.SelectedModel
	effort := snap.Composer.SelectedEffort

	go func(stagedCopy []state.ComposerAttachment, shouldEnqueue bool, localQueueID, optMsgID, rawText string) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		var finalAttIDs []string
		for _, sa := range stagedCopy {
			att := sa.Attachment
			var upErr error
			if att.ID == "" {
				m.attUploadMu.Lock()
				pnd := m.attUploads[sa.Key]
				m.attUploadMu.Unlock()
				if pnd != nil {
					select {
					case <-pnd.done:
						if pnd.err == nil && pnd.uploaded.ID != "" {
							att = pnd.uploaded
						} else if pnd.err != nil {
							upErr = pnd.err
						}
					case <-ctx.Done():
						upErr = ctx.Err()
					}
				}
			}
			if att.ID == "" && len(sa.RawBytes) > 0 {
				uploaded, retryErr := cl.UploadAttachment(ctx, att.Name, att.MediaType, sa.RawBytes)
				if retryErr == nil && uploaded.ID != "" {
					att = uploaded
					upErr = nil
				} else if retryErr != nil {
					upErr = retryErr
				}
			}
			if att.ID == "" {
				// Never silently drop failed attachments and send bare text (P1-2).
				if upErr == nil {
					upErr = errors.New("附件尚未完成上传")
				}
				m.rollbackFailedMobileSend(agentID, sessionID, optMsgID, localQueueID, rawText, stagedCopy)
				m.pushToast(fmt.Sprintf("附件「%s」上传失败，消息未发送：%v", mobNonEmpty(att.Name, "附件"), upErr), state.ToastError)
				return
			}
			finalAttIDs = append(finalAttIDs, att.ID)
		}

		cmd, err := cl.SendMessage(ctx, api.SendMessageRequest{
			SessionID:     sessionID,
			AgentID:       agentID,
			Text:          outgoingText,
			AttachmentIDs: finalAttIDs,
			Provider:      provider,
			Model:         model,
			Effort:        effort,
			Enqueue:       shouldEnqueue,
		})
		if err != nil || cmd.State == "failed" || cmd.State == "cancelled" {
			errText := ""
			if err != nil {
				errText = err.Error()
			} else {
				errText = mobNonEmpty(cmd.Error, "服务端拒绝消息 ("+cmd.State+")")
			}
			m.rollbackFailedMobileSend(agentID, sessionID, optMsgID, localQueueID, rawText, stagedCopy)
			if shouldEnqueue {
				m.pushToast("入队失败："+errText, state.ToastError)
			} else {
				m.pushToast("发送失败："+errText, state.ToastError)
			}
			return
		}
		if m.store != nil {
			if localQueueID != "" && cmd.ID != localQueueID {
				m.store.RemoveCommand(agentID, sessionID, localQueueID)
			}
			if cmd.ID != "" {
				m.store.UpsertCommand(cmd)
			}
		}
		m.notifyChatUI()
	}(staged, enqueue, tempQueueID, localMsgID, text)
}

func (m *MobileApp) rollbackFailedMobileSend(agentID, sessionID, optMsgID, localQueueID, rawText string, stagedCopy []state.ComposerAttachment) {
	if m.store != nil {
		if localQueueID != "" {
			m.store.RemoveCommand(agentID, sessionID, localQueueID)
		}
		if optMsgID != "" && agentID != "" && sessionID != "" {
			key := api.ScopeKey(agentID, sessionID)
			m.store.Update(func(st *state.State) {
				msgs := st.Messages[key]
				if len(msgs) == 0 {
					return
				}
				filtered := make([]api.Message, 0, len(msgs))
				for _, msg := range msgs {
					if msg.ID != optMsgID {
						filtered = append(filtered, msg)
					}
				}
				st.Messages[key] = filtered
			})
		}
	}
	m.postUI(func() {
		if rawText != "" && strings.TrimSpace(m.composerText()) == "" {
			m.setComposerText(rawText)
			m.lastSyncedStoreInput = rawText
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					st.Composer.Input = rawText
				})
			}
		}
		if len(stagedCopy) > 0 && m.store != nil {
			m.store.Update(func(st *state.State) {
				if len(st.Composer.Attachments) == 0 {
					st.Composer.Attachments = append([]state.ComposerAttachment(nil), stagedCopy...)
				}
			})
		}
		m.notifyChatUI()
	})
}

func (m *MobileApp) stopActiveSession(snap *mobileSnap) {
	m.triggerHaptic()
	if m.store != nil && snap.ActiveSessionKey != "" {
		m.store.Update(func(st *state.State) {
			if s, ok := st.Sessions[snap.ActiveSessionKey]; ok {
				s.Status = "idle"
				st.Sessions[snap.ActiveSessionKey] = s
			}
		})
	}
	m.pushToast("已发送停止指令", state.ToastInfo)
	m.notifyChatUI()

	cl := m.Client()
	if cl == nil || !snap.HasSession {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.StopSession(ctx, sid, aid); err != nil {
			m.pushToast("停止会话失败："+err.Error(), state.ToastError)
			m.notifyChatUI()
		}
	}()
}

// renderChatSheets draws crisp iOS-style bottom sheets for Model/Effort selection
// and Quick Attachments on ui.Overlay.
func (m *MobileApp) renderChatSheets() {
	showSheets := ui.NewMemo(func() bool {
		m.sheetRev.Track()
		return m.modelSheetOpen || m.attachSheetOpen
	})

	ui.Show(showSheets, func() {
		ui.Overlay(func() {
			ui.Dynamic(func() {
				m.sheetRev.Track()
				m.uiRev.Track()
				if m.store != nil {
					_ = m.store.ComposerSig().Get()
					_ = m.store.ActiveSessionSig().Get()
					_ = m.store.DarkSig().Get()
				}
				if !m.modelSheetOpen && !m.attachSheetOpen {
					return
				}
				snap, _ := m.captureSnapshot()
				p := m.currentPalette()
				padBottom := max(snap.SafeBottom, float32(14))

				backdrop := ui.Box().
					Key("mob-sheet-backdrop").
					Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Background(p.OverlayBackdrop), style.Cursor(style.CursorPointer)).
					Label("关闭弹窗遮罩")
				backdrop.OnClick(func() {
					m.modelSheetOpen = false
					m.attachSheetOpen = false
					m.notifySheet()
				})

				if m.attachSheetOpen {
					// Native iOS Cupertino-style Action Sheet specifically for choosing attachments (ZERO slash commands!)
					actionSheet := ui.Column().
						Key("mob-attach-action-sheet").
						Style(style.Position(style.Absolute), style.Left(10), style.Right(10), style.Bottom(max(padBottom, float32(10))), style.Gap(8))
					actionSheet.Children(func() {
						m.renderAttachSheetBody(p, &snap)
					})
					actionSheet.OverlayShortcut(0, ui.KeyEscape, func() {
						m.attachSheetOpen = false
						m.notifySheet()
					})
					return
				}

				maxSheetH := max(float32(340), snap.ViewportH*0.86)
				sheet := ui.Column().
					Key("mob-bottom-sheet").
					Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.MaxHeight(maxSheetH), style.Background(p.CardBg), style.BorderColor(p.BorderStrong), style.Padding(10, 16, padBottom, 16), style.Gap(12), style.Shadow(style.BoxShadow{X: 0, Y: -8, Blur: 28, Spread: -4, Color: style.RGBA(0, 0, 0, 0.24)}), style.BorderWidth(1, 0, 0, 0), style.Radius(18, 18, 0, 0))
				sheet.Children(func() {
					// Grabber pill
					ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Padding(0, 0, 2, 0)).Children(func() {
						ui.Box().Style(style.Width(38), style.Height(4), style.Radius(2), style.Background(p.BorderStrong))
					})
					if m.modelSheetOpen {
						m.renderModelSheetBody(p, &snap)
					}
				})
				sheet.OverlayShortcut(0, ui.KeyEscape, func() {
					m.modelSheetOpen = false
					m.attachSheetOpen = false
					m.notifySheet()
				})
			})
		})
	})
}

func (m *MobileApp) renderModelSheetBody(p theme.Palette, snap *mobileSnap) {
	groups := snap.Composer.ModelGroups
	if len(groups) == 0 {
		groups = state.GroupModels([]api.ModelChoice{
			{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
			{Provider: "antigravity", Model: "gemini-neon-medium", Label: "Gemini Neon (medium)"},
			{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
			{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (xhigh)"},
			{Provider: "antigravity", Model: "claude-opus-5.5-high", Label: "Claude Opus 5.5 (high)"},
			{Provider: "codex", Model: "gpt-5.4", Label: "GPT-5.4"},
		}, snap.Composer.ModelQuotas)
	}

	activeGroup := state.FindModelGroup(groups, snap.Composer.SelectedProvider, snap.Composer.SelectedModel)
	curEffort := state.NormalizeEffort(snap.Composer.SelectedEffort)
	if curEffort == "" && state.IsAntigravityProvider(snap.Composer.SelectedProvider) {
		_, curEffort = state.ParseAntigravityModelID(snap.Composer.SelectedModel)
	}
	if curEffort == "" {
		curEffort = "high"
	}

	// Sheet title bar
	ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center)).Children(func() {
		mobSVGIcon("sparkles", 16, p.Orange)
		ui.Box().Style(style.Width(7))
		ui.Text("模型与推理强度").Style(style.FontSize(16), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.SingleLine(true))
		closeBtn := ui.Box().
			Key("mob-model-sheet-close").
			Style(style.Width(34), style.Height(34), style.Radius(17), style.Background(p.WellBg), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
			Label("关闭")
		closeBtn.Children(func() { mobSVGIcon("x", 15, p.Muted) })
		closeBtn.OnClick(func() {
			m.modelSheetOpen = false
			m.notifySheet()
		})
	})

	// Segmented Reasoning Effort Picker (低 / 中 / 高 / 超高)
	efforts := []state.EffortOption{
		{Value: "low", Label: "低"},
		{Value: "medium", Label: "中"},
		{Value: "high", Label: "高"},
		{Value: "xhigh", Label: "超高"},
	}
	if activeGroup != nil && activeGroup.IsGrouped && len(activeGroup.Variants) > 1 {
		efforts = state.AvailableEffortsForModel(activeGroup, nil)
	}

	// Scrollable body combining 会话权限 (1:1 MobileWorkspace.tsx:2918) + 推理强度 + 可用模型
	bodyMaxH := max(float32(240), snap.ViewportH*0.72)
	ui.ScrollView().Key("mob-model-sheet-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(bodyMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(14), style.Padding(0, 0, 4, 0)).Children(func() {
			// 1. Session Permission / Approval Mode selector (请求批准 / 帮我批准 / 完全访问权限)
			if snap.HasSession {
				m.renderMobileApprovalModeSection(p, snap)
			}

			// 2. Segmented Reasoning Effort Picker (低 / 中 / 高 / 超高)
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Text("推理强度").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(4), style.Gap(4), style.Radius(12), style.Background(p.WellBg)).
					Children(func() {
						for _, opt := range efforts {
							opt := opt
							selected := opt.Value == curEffort
							effCol := theme.EffortColor(opt.Value)
							segAttrs := []style.Attr{
								style.Grow(1),
								style.Height(38),
								style.Radius(9),
								style.Justify(style.Center),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
							}
							if selected {
								segAttrs = append(segAttrs, style.Background(p.CardBg), style.BorderWidth(1.5), style.BorderColor(effCol))
							}
							seg := ui.Row().
								Key("mob-effort-" + opt.Value).
								Style(segAttrs...).
								Label("推理强度 " + opt.Label)
							seg.Children(func() {
								txtCol := p.Muted
								if selected {
									txtCol = p.Ink
								}
								ui.Text(opt.Label).Style(style.FontSize(13), style.FontWeight(680), style.TextColor(txtCol), style.SingleLine(true))
							})
							seg.OnClick(func() {
								m.applyMobileEffortSelection(snap, activeGroup, opt.Value)
							})
						}
					})
			})

			// 3. Grouped Model List
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Text("可用模型").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(7)).Children(func() {
					for _, g := range groups {
						g := g
						isSelected := activeGroup != nil && activeGroup.Key == g.Key
						rowBg := p.CardActive
						rowBorder := p.Border
						if isSelected {
							rowBg = p.SelectedBg
							rowBorder = p.Orange
						}
						row := ui.Row().
							Key("mob-model-row-"+g.Key).
							Style(style.Width(style.Percent(100)), style.MinHeight(50), style.Padding(9, 12), style.Gap(10), style.Align(style.Center), style.Radius(12), style.Background(rowBg), style.BorderWidth(1), style.BorderColor(rowBorder), style.Cursor(style.CursorPointer)).
							Label(g.BaseName)
						row.Children(func() {
							if bmp := theme.AgentBrandBitmap(g.Provider, p.Dark); bmp != nil {
								ui.Image(bmp).Fit(ui.Contain).Style(style.Width(22), style.Height(22), style.Radius(5), style.NoShrink(true))
							} else {
								mobSVGIcon("sparkles", 16, p.Orange)
							}
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Text(g.BaseName).Style(style.FontSize(14), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
								meta := strings.TrimSpace(g.Provider)
								if g.IsGrouped && len(g.EffortLevels) > 0 {
									meta += fmt.Sprintf(" · %d 档推理", len(g.EffortLevels))
								}
								ui.Text(meta).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
							})
							if g.QuotaLabel != "" {
								qBg, qFg := p.EmeraldSoft, p.Emerald
								switch g.QuotaStatus {
								case "tight":
									qBg, qFg = p.AmberSoft, p.Amber
								case "exhausted":
									qBg, qFg = p.RedSoft, p.Red
								}
								mobBadge(g.QuotaLabel, qFg, qBg)
							}
							if isSelected {
								mobSVGIcon("check", 16, p.Orange)
							}
						})
						row.OnClick(func() {
							m.applyMobileModelSelection(snap, g, curEffort)
						})
					}
				})
			})
		})
	})
}

func mobNormalizeApprovalMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "manual", "strict", "on-request", "ask":
		return "manual"
	case "auto", "default":
		return "auto"
	case "full_access", "full-access", "always-proceed", "full":
		return "full_access"
	default:
		return ""
	}
}

func mobApprovalModeMeta(p theme.Palette, mode string) (icon, shortLabel, fullLabel string, col style.Color) {
	switch mobNormalizeApprovalMode(mode) {
	case "manual":
		return "approval-strict", "请求批准", "请求批准", p.Blue
	case "auto":
		return "approval-auto", "帮我批准", "帮我批准", p.Emerald
	case "full_access":
		return "approval-full", "完全访问", "完全访问权限", p.Orange
	default:
		return "approval-auto", "权限", "未读取", p.Muted
	}
}

func mobSessionReadOnly(sess api.Session) bool {
	return strings.EqualFold(strings.TrimSpace(sess.ControlState), "read_only") ||
		strings.EqualFold(strings.TrimSpace(sess.ControlState), "readonly")
}

func (m *MobileApp) openMobileModelAndApprovalSheet(snap *mobileSnap) {
	m.closeAllMenusAndSheets()
	m.drawerOpen = false
	m.modelSheetOpen = true
	m.triggerHaptic()
	m.notifyDrawer()
	m.notifySheet()
	if snap != nil && snap.HasSession {
		m.refreshMobileApprovalModeAsync(snap, false)
	}
}

func (m *MobileApp) fetchSessionApprovalMode(ctx context.Context, cl *api.Client, agentID, sessionID string, seq uint64) {
	if cl == nil || agentID == "" || sessionID == "" {
		return
	}
	key := api.ScopeKey(agentID, sessionID)

	m.mu.Lock()
	m.approvalModeKey = key
	m.approvalModeLoading = true
	m.approvalModeErr = ""
	m.approvalModeRev++
	m.mu.Unlock()
	m.notifySheet()

	rawMode, err := cl.GetSessionApprovalMode(ctx, sessionID, agentID)
	if seq != 0 && m.sessionLoadSeq.Load() != seq {
		return
	}

	norm := mobNormalizeApprovalMode(rawMode)
	m.mu.Lock()
	if m.approvalModeKey != key {
		m.mu.Unlock()
		return
	}
	m.approvalModeLoading = false
	if err != nil {
		m.approvalModeErr = err.Error()
		m.approvalModeRev++
		m.mu.Unlock()
		m.notifySheet()
		return
	}
	if norm == "" {
		m.approvalModeErr = "原生审批模式未确认"
		m.approvalModeRev++
		m.mu.Unlock()
		m.notifySheet()
		return
	}
	m.approvalModeLoaded = true
	m.approvalModeErr = ""
	m.approvalModeRev++
	m.mu.Unlock()

	if m.store != nil {
		m.store.Update(func(st *state.State) {
			if st.ActiveSessionKey == key {
				st.Composer.ApprovalMode = norm
			}
			if sess, ok := st.Sessions[key]; ok {
				sess.SelectedApprovalMode = norm
				st.Sessions[key] = sess
			}
		})
	}
	m.notifySheet()
}

func (m *MobileApp) refreshMobileApprovalModeAsync(snap *mobileSnap, force bool) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	key := snap.ActiveSessionKey
	m.mu.RLock()
	alreadyLoaded := m.approvalModeKey == key && m.approvalModeLoaded
	alreadyLoading := m.approvalModeKey == key && m.approvalModeLoading
	m.mu.RUnlock()
	if alreadyLoading || (alreadyLoaded && !force) {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m.fetchSessionApprovalMode(ctx, cl, aid, sid, 0)
	}()
}

func (m *MobileApp) renderMobileApprovalModeSection(p theme.Palette, snap *mobileSnap) {
	readOnly := mobSessionReadOnly(snap.Session)
	curMode := snap.ApprovalMode
	saving := snap.ApprovalModeSaving
	loading := snap.ApprovalModeLoading
	errMsg := snap.ApprovalModeErr

	subtitle := "控制执行系统命令与编辑文件时的权限等级"
	if snap.OfficeMode {
		subtitle = "控制 AI 助手修改文件或联网查询时的确认方式"
	}

	type apOpt struct {
		key   string
		icon  string
		label string
		desc  string
		col   style.Color
	}
	options := []apOpt{
		{key: "manual", icon: "approval-strict", label: "请求批准", desc: "编辑外部文件和使用互联网时始终询问", col: p.Blue},
		{key: "auto", icon: "approval-auto", label: "帮我批准", desc: "仅对检测到的风险操作请求批准", col: p.Emerald},
		{key: "full_access", icon: "approval-full", label: "完全访问权限", desc: "可不受限制地访问互联网和设备上的任何文件", col: p.Orange},
	}

	ui.Column().Key("mob-approval-mode-section").Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Text("会话权限").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Muted), style.Grow(1), style.SingleLine(true))
			if readOnly {
				mobBadge("只读会话", p.Muted, p.WellBg)
			} else if saving {
				ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					theme.LiveSpinner(p, 11)
					ui.Text("切换中…").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Orange), style.SingleLine(true))
				})
			} else if loading && curMode == "" {
				ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					theme.LiveSpinner(p, 11)
					ui.Text("读取中…").Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
				})
			} else if errMsg != "" && curMode == "" {
				retryBtn := ui.Row().Key("mob-approval-retry").
					Style(style.Height(22), style.Padding(0, 8), style.Gap(4), style.Radius(99), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.4)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
					Label("重试读取审批模式")
				retryBtn.Children(func() {
					mobSVGIcon("refresh", 10.5, p.Red)
					ui.Text("读取失败 · 重试").Style(style.FontSize(10.5), style.FontWeight(620), style.TextColor(p.Red), style.SingleLine(true))
				})
				retryBtn.OnClick(func() {
					m.triggerHaptic()
					m.refreshMobileApprovalModeAsync(snap, true)
				})
			}
		})

		ui.Text(subtitle).Style(style.FontSize(11.5), style.TextColor(p.Subtle))

		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
			for _, opt := range options {
				opt := opt
				selected := curMode == opt.key
				isFull := opt.key == "full_access"
				disabled := readOnly || saving

				rowBg := p.CardActive
				rowBorder := p.Border
				if selected {
					if isFull {
						rowBg = p.OrangeSoft
						rowBorder = p.Orange
					} else {
						rowBg = p.SelectedBg
						rowBorder = opt.col
					}
				}

				rowAttrs := []style.Attr{
					style.Width(style.Percent(100)),
					style.MinHeight(48),
					style.Padding(8, 11),
					style.Gap(9),
					style.Align(style.Center),
					style.Radius(12),
					style.Background(rowBg),
					style.BorderWidth(1),
					style.BorderColor(rowBorder),
					style.Cursor(style.CursorPointer),
				}
				if !disabled && !selected {
					rowAttrs = append(rowAttrs,
						style.Hover(style.Background(p.CardHover)),
						style.Pressed(style.Background(p.CardHover)),
					)
				}
				row := ui.Row().Key("mob-approval-opt-" + opt.key).
					Style(rowAttrs...).
					Label(opt.label)
				row.Children(func() {
					mobSkeuoIcon(opt.icon, opt.icon, 18, opt.col)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1.5)).Children(func() {
						titleCol := p.Ink
						if selected && isFull {
							titleCol = p.Orange
						} else if disabled {
							titleCol = p.Muted
						}
						ui.Text(opt.label).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(titleCol), style.SingleLine(true))
						ui.Text(opt.desc).Style(style.FontSize(11), style.LineHeight(1.32), style.TextColor(p.Muted))
					})
					if selected {
						checkCol := p.Emerald
						if isFull {
							checkCol = p.Orange
						} else if opt.key == "manual" {
							checkCol = p.Blue
						}
						mobSVGIcon("check", 16, checkCol)
					}
				})
				row.OnClick(func() {
					if !disabled {
						m.applyMobileApprovalModeSelection(snap, opt.key)
					}
				})
			}
		})
	})
}

func (m *MobileApp) applyMobileApprovalModeSelection(snap *mobileSnap, mode string) {
	norm := mobNormalizeApprovalMode(mode)
	if norm == "" || snap == nil || !snap.HasSession || mobSessionReadOnly(snap.Session) {
		return
	}
	key := snap.ActiveSessionKey
	prevMode := snap.ApprovalMode
	_, _, fullLabel, _ := mobApprovalModeMeta(theme.For(snap.Dark), norm)

	if m.store != nil {
		m.store.Update(func(st *state.State) {
			if st.ActiveSessionKey == key {
				st.Composer.ApprovalMode = norm
			}
			if sess, ok := st.Sessions[key]; ok {
				sess.SelectedApprovalMode = norm
				st.Sessions[key] = sess
			}
		})
	}
	m.triggerHaptic()

	cl := m.Client()
	if cl == nil {
		m.pushToast("已切换为“"+fullLabel+"”模式", state.ToastSuccess)
		m.notifySheet()
		return
	}

	m.mu.Lock()
	m.approvalModeKey = key
	m.approvalModeSaving = true
	m.approvalModeErr = ""
	m.approvalModeRev++
	m.mu.Unlock()
	m.notifySheet()

	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := cl.SetSessionApprovalMode(ctx, sid, aid, norm)
		m.mu.Lock()
		if m.approvalModeKey == key {
			m.approvalModeSaving = false
			if err == nil {
				m.approvalModeLoaded = true
				m.approvalModeErr = ""
			}
			m.approvalModeRev++
		}
		m.mu.Unlock()

		if err != nil {
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					if st.ActiveSessionKey == key {
						st.Composer.ApprovalMode = prevMode
					}
					if sess, ok := st.Sessions[key]; ok {
						sess.SelectedApprovalMode = prevMode
						st.Sessions[key] = sess
					}
				})
			}
			m.pushToast("切换审批模式失败："+err.Error(), state.ToastError)
			m.notifySheet()
			return
		}
		m.pushToast("已切换为“"+fullLabel+"”模式", state.ToastSuccess)
		m.notifySheet()
	}()
}

func (m *MobileApp) applyMobileModelSelection(snap *mobileSnap, group state.ModelGroup, curEffort string) {
	provider, modelID, resolvedEffort := state.ResolveModelID(group, curEffort)
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			st.Composer.SelectedProvider = provider
			st.Composer.SelectedModel = modelID
			if resolvedEffort != "" {
				st.Composer.SelectedEffort = resolvedEffort
			}
			if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
				sess.SelectedModelProvider = provider
				sess.SelectedModel = modelID
				if resolvedEffort != "" {
					sess.SelectedReasoningEffort = resolvedEffort
				}
				st.Sessions[st.ActiveSessionKey] = sess
			}
		})
	}
	m.modelSheetOpen = false
	m.triggerHaptic()
	m.pushToast("已切换模型："+group.BaseName, state.ToastSuccess)
	m.notifySheet()

	cl := m.Client()
	if cl == nil || !snap.HasSession {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := cl.SetSessionModel(ctx, sid, aid, provider, modelID); err != nil {
			m.pushToast("同步模型失败："+err.Error(), state.ToastError)
			m.notifySheet()
			return
		}
		if resolvedEffort != "" && !state.IsAntigravityProvider(provider) {
			_ = cl.SetSessionReasoning(ctx, sid, aid, resolvedEffort)
		}
	}()
}

func (m *MobileApp) applyMobileEffortSelection(snap *mobileSnap, activeGroup *state.ModelGroup, effort string) {
	norm := state.NormalizeEffort(effort)
	if norm == "" {
		return
	}
	provider := snap.Composer.SelectedProvider
	modelID := snap.Composer.SelectedModel
	if activeGroup != nil && activeGroup.IsGrouped {
		provider, modelID, norm = state.ResolveModelID(*activeGroup, norm)
	}
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			st.Composer.SelectedEffort = norm
			if provider != "" {
				st.Composer.SelectedProvider = provider
			}
			if modelID != "" {
				st.Composer.SelectedModel = modelID
			}
			if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
				sess.SelectedReasoningEffort = norm
				if modelID != "" {
					sess.SelectedModel = modelID
				}
				if provider != "" {
					sess.SelectedModelProvider = provider
				}
				st.Sessions[st.ActiveSessionKey] = sess
			}
		})
	}
	m.triggerHaptic()
	m.pushToast("推理强度已设为："+state.EffortLabel(norm), state.ToastSuccess)
	m.notifySheet()

	cl := m.Client()
	if cl == nil || !snap.HasSession {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if activeGroup != nil && activeGroup.IsGrouped && modelID != "" {
			if _, err := cl.SetSessionModel(ctx, sid, aid, provider, modelID); err != nil {
				m.pushToast("同步推理强度失败："+err.Error(), state.ToastError)
				m.notifySheet()
			}
			return
		}
		if err := cl.SetSessionReasoning(ctx, sid, aid, norm); err != nil {
			m.pushToast("同步推理强度失败："+err.Error(), state.ToastError)
			m.notifySheet()
		}
	}()
}

func (m *MobileApp) renderAttachSheetBody(p theme.Palette, snap *mobileSnap) {
	// Pure iOS-native attachment action sheet (matching Safari/WKWebView <input type="file">):
	// Photos Library (PHPickerViewController) / Take Photo / Choose Files / Paste Clipboard Image + Cancel.
	actionRow := func(key, icon, title string, divider bool, onClick func()) {
		attrs := []style.Attr{
			style.Width(style.Percent(100)),
			style.Height(52),
			style.Padding(0, 18),
			style.Gap(12),
			style.Align(style.Center),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(p.CardHover)),
			style.Pressed(style.Background(p.CardHover)),
		}
		if divider {
			attrs = append(attrs, style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.Border))
		}
		row := ui.Row().Key("mob-media-" + key).Style(attrs...).Label(title)
		row.Children(func() {
			mobSVGIcon(icon, 19, p.Orange)
			ui.Text(title).Style(style.FontSize(16), style.FontWeight(550), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		})
		row.OnClick(func() {
			m.attachSheetOpen = false
			m.triggerHaptic()
			if onClick != nil {
				onClick()
			}
			m.notifySheet()
		})
	}

	ui.Column().
		Style(style.Width(style.Percent(100)), style.Radius(14), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: -4, Color: style.RGBA(0, 0, 0, 0.22)}), style.Overflow(style.Clip)).
		Children(func() {
			actionRow("album", "image", "照片图库", true, func() {
				m.pickMobilePhotos(snap)
			})
			actionRow("camera", "camera", "拍照", true, func() {
				m.pickMobileCamera(snap)
			})
			actionRow("files", "file", "选取文件", true, func() {
				m.pickMobileFiles(snap)
			})
			actionRow("paste-img", "copy", "粘贴剪贴板图片", false, func() {
				if !m.tryPasteClipboardImage(snap) {
					m.pushToast("剪贴板中暂无图片", state.ToastInfo)
				}
			})
		})

	cancelBtn := ui.Row().Key("mob-attach-sheet-close").
		Style(
			style.Width(style.Percent(100)),
			style.Height(52),
			style.Radius(14),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(p.CardHover)),
			style.Pressed(style.Background(p.CardHover)),
		).
		Label("取消")
	cancelBtn.Children(func() {
		ui.Text("取消").Style(style.FontSize(16), style.FontWeight(700), style.TextColor(p.Orange), style.SingleLine(true))
	})
	cancelBtn.OnClick(func() {
		m.attachSheetOpen = false
		m.triggerHaptic()
		m.notifySheet()
	})
}

// --- Shared Mobile Visual Helpers (prefixed mob* to avoid package collisions) ---

func mobSVGIcon(name string, size float32, col style.Color) {
	if svg := theme.Icon(name); svg != nil {
		ui.Icon(svg).Style(style.FontSize(size), style.TextColor(col), style.NoShrink(true))
	}
}

func mobSkeuoIcon(skeuoName, fallbackSVG string, size float32, col style.Color) {
	if bmp := theme.UIIconBitmap(skeuoName); bmp != nil {
		ui.Image(bmp).Fit(ui.Contain).Style(style.Width(size), style.Height(size), style.NoShrink(true))
		return
	}
	mobSVGIcon(fallbackSVG, size*0.82, col)
}

func mobBadge(label string, fg, bg style.Color) {
	ui.Box().Style(style.Padding(2, 7), style.Radius(99), style.Background(bg), style.NoShrink(true)).Children(func() {
		ui.Text(label).Style(style.FontSize(10.5), style.FontWeight(680), style.TextColor(fg), style.SingleLine(true))
	})
}

func mobNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func mobAgentLabel(ag api.Agent, fallbackID string) string {
	if strings.TrimSpace(ag.Name) != "" {
		return strings.TrimSpace(ag.Name)
	}
	k := strings.ToLower(strings.TrimSpace(ag.Kind))
	if k == "" {
		k = strings.ToLower(strings.TrimSpace(fallbackID))
	}
	switch {
	case strings.Contains(k, "antigravity") || strings.Contains(k, "agy"):
		return "Antigravity"
	case strings.Contains(k, "codex"):
		return "Codex"
	case strings.Contains(k, "hermes"):
		return "Hermes"
	case strings.Contains(k, "grok"):
		return "Grok"
	case strings.Contains(k, "claude"):
		return "Claude"
	default:
		return "星序助手"
	}
}

func mobShortModelName(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.LastIndex(s, "/"); idx >= 0 && idx+1 < len(s) {
		s = s[idx+1:]
	}
	return s
}

func mobFormatShortTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.Local().Format("15:04")
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.Local().Format("15:04")
	}
	if len(raw) >= 16 && raw[10] == 'T' {
		return raw[11:16]
	}
	return raw
}

func mobFirstLine(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}

func mobPreviewLines(s string, maxLines, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	truncated := false
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	joined := strings.Join(lines, "\n")
	r := []rune(joined)
	if maxRunes > 0 && len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	if truncated {
		return joined + "\n…"
	}
	return joined
}

func mobFormatContextUsage(p theme.Palette, u api.SessionUsage) (string, style.Color) {
	used := u.LastInputTokens
	if used == 0 {
		used = u.TotalTokens
	}
	win := u.ContextWindow
	col := p.Muted
	if win > 0 {
		pct := u.UsedPercentage
		if pct == 0 {
			pct = float64(used) * 100 / float64(win)
		}
		if pct >= 90 {
			col = p.Red
		} else if pct >= 78 {
			col = p.Amber
		}
		return fmt.Sprintf("%s / %s", mobFormatTokensK(used), mobFormatTokensK(win)), col
	}
	if used > 0 {
		return mobFormatTokensK(used), col
	}
	return "-- / --", p.Subtle
}

func mobFormatTokensK(n int64) string {
	if n >= 1000 {
		return fmt.Sprintf("%.0fk", math.Round(float64(n)/1000.0))
	}
	return fmt.Sprintf("%d", n)
}

func mobClassifyStep(st state.ProcessStep) mobStepCategory {
	kind := strings.ToLower(strings.TrimSpace(st.Kind))
	if kind == "thinking" || kind == "reasoning" {
		return mobStepCategory{key: "thinking", svgIcon: "lightbulb", label: "思考"}
	}
	combined := strings.ToLower(st.ToolName + " " + st.Title)
	switch {
	case strings.Contains(combined, "search") || strings.Contains(combined, "grep") || strings.Contains(combined, "find") || strings.Contains(combined, "搜索"):
		return mobStepCategory{key: "search", svgIcon: "search", label: "搜索"}
	case strings.Contains(combined, "read") || strings.Contains(combined, "view") || strings.Contains(combined, "读取") || strings.Contains(combined, "查看"):
		return mobStepCategory{key: "read", svgIcon: "book", label: "读取"}
	case strings.Contains(combined, "image") || strings.Contains(combined, "vision") || strings.Contains(combined, "视觉") || strings.Contains(combined, "图片"):
		return mobStepCategory{key: "image", svgIcon: "image", label: "图片"}
	case strings.Contains(combined, "edit") || strings.Contains(combined, "write") || strings.Contains(combined, "修改"):
		return mobStepCategory{key: "edit", svgIcon: "edit", label: "修改"}
	case st.Command != "" || strings.Contains(combined, "command") || strings.Contains(combined, "bash") || strings.Contains(combined, "exec") || strings.Contains(combined, "运行"):
		return mobStepCategory{key: "run", svgIcon: "terminal", label: "运行"}
	default:
		return mobStepCategory{key: "tool", svgIcon: "wrench", label: "运行"}
	}
}

func mobDistinctStepCategories(steps []state.ProcessStep) []mobStepCategory {
	seen := make(map[string]bool, 4)
	out := make([]mobStepCategory, 0, 3)
	for _, st := range steps {
		cat := mobClassifyStep(st)
		if seen[cat.key] {
			continue
		}
		seen[cat.key] = true
		out = append(out, cat)
		if len(out) >= 3 {
			break
		}
	}
	if len(out) == 0 {
		out = append(out, mobStepCategory{key: "thinking", svgIcon: "lightbulb", label: "思考"})
	}
	return out
}
