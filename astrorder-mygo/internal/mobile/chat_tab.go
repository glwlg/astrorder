package mobile

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type mobChatRowKind uint8

const (
	mobRowLoadMore mobChatRowKind = iota
	mobRowUser
	mobRowAssistant
	mobRowProcessOnly
	mobRowApproval
)

var mobChatFollowAnim = &ui.Animation{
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

type mobStepCategory struct {
	key     string
	svgIcon string
	label   string
}

func (m *MobileApp) ensureMobileMarkdown(p theme.Palette) {
	if m.mdInit && m.mdDark == p.Dark {
		return
	}
	m.mdInit = true
	m.mdDark = p.Dark

	mt := theme.MarkdownTheme(p)
	mt.FontSize = 14.0
	mt.LineHeight = 1.50
	mt.CodeBlockBackground = p.CodeBg
	mt.CodeBlockBorder = p.CodeBorder
	mt.CodeBlockRadius = 8
	mt.CodeBlockPadding = 0.55
	mt.BlockSpacing = 0.38
	mt.ItemSpacing = 0.16
	mt.QuoteBar = p.QuoteBar
	mt.QuoteText = p.Muted
	mt.TableBorder = p.Border
	mt.TableHeader = p.CardHover
	mt.TableStripe = p.CardActive
	mt.Rule = p.Border
	mt.Checkbox = p.Orange

	m.mdOpts.Theme = mt
	m.mdOpts.Extensions = parser.Default
	m.mdOpts.ShareSelection = true
	m.mdOpts.OnLink = func(dest string) {
		m.handleMarkdownLink(dest)
	}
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
// full-bleed edge-to-edge message stream, and floating pill composer with image paste.
func (m *MobileApp) renderChatTab(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.ensureMobileMarkdown(p)
	if m.expandedTimelines == nil {
		m.expandedTimelines = make(map[string]bool)
	}

	rows := m.buildMobileStreamRows(snap)
	userTurns := m.cachedStreamTurns
	if snap.StoreVersion == 0 {
		userTurns = 0
		for _, r := range rows {
			if r.kind == mobRowUser {
				userTurns++
			}
		}
	}

	ui.Column(c).
		Key("mob-chat-tab").
		Fill().
		Background(p.CanvasBg).
		MinHeight(0).
		Children(func() {
			// 0. Noosphere Realm Switcher + Avatar + New Chat bar (when in 识海对话)
			if mobIsNoosphereChat(snap) {
				m.renderMobileNoosphereChatBar(c, p, snap)
			}

			// 1. Compact 2-row Session Sub-Bar (1:1 MobileWorkspace.tsx: Title + Turns + Model/Approval/Usage pills)
			m.renderMobileSessionSubBar(c, p, snap, userTurns)

			// 1. High-density full-bleed scrollable message stream
			// Note: Left-edge drawer swipe lives on a dedicated 28pt left bezel inside streamHost
			// so it never overlaps the bottom-left composer '+' button or center-screen vertical scrolling.
			streamHost := ui.Box(c).
				Key("mob-chat-stream-host").
				Grow(1).
				WidthPercent(100).
				MinHeight(0).
				Clip()

			streamHost.Children(func() {
				if !m.hasAnyOverlayOpen() {
					defer m.renderLeftEdgeDrawerHandle(c, snap, 28)
				}
				isLoadingInitial := snap.MessagesLoading ||
					(snap.HasSession && !snap.MessagesLoaded && m.Client() != nil) ||
					(!snap.HasSession && !snap.Connected && m.Client() != nil)
				if len(snap.Messages) == 0 && isLoadingInitial {
					m.renderMobileLoadingSkeleton(c, p, snap)
					return
				}
				if len(rows) == 0 {
					m.renderChatWelcome(c, p, snap)
					return
				}

				m.chatListState.Key = func(i int) any {
					if i >= 0 && i < len(rows) {
						return rows[i].key
					}
					return i
				}
				m.chatListState.FollowEnd = true
				m.chatListState.FollowAnimation = mobChatFollowAnim

				checkedPagination := m.streamPaginationCheckedKey == snap.ActiveSessionKey
				m.streamPaginationCheckedKey = snap.ActiveSessionKey
				atEnd := m.chatListState.AtEnd()

				list := ui.List(c, &m.chatListState, len(rows), func(i int) {
					row := rows[i]
					ui.Column(c).WidthPercent(100).Children(func() {
						switch row.kind {
						case mobRowLoadMore:
							// Auto-load earlier messages when row 0 naturally enters ui.List's
							// viewport/overscan, avoiding per-frame ListState.Visible() double-rebuilds!
							if checkedPagination && snap.NextCursor != "" && (!atEnd || len(rows) <= 3) {
								m.loadingOlderMu.Lock()
								loading := m.loadingOlder
								lastCur := m.loadingOlderCursor
								m.loadingOlderMu.Unlock()
								if !loading && lastCur != snap.NextCursor {
									m.loadOlderMessages(snap)
								}
							}
							m.renderMobileLoadMoreRow(c, p, snap)
						case mobRowUser:
							m.renderMobileUserBubble(c, p, snap, row.msg)
						case mobRowAssistant:
							m.renderMobileAssistantCard(c, p, snap, row)
						case mobRowProcessOnly:
							m.renderMobileTimelineStrip(c, p, snap, row.timelineID, row.steps, row.tlSummary, row.tlRunning, row.tlFailed)
						case mobRowApproval:
							m.renderMobileApprovalCard(c, p, snap, row.approval)
						}
					})
				}).Fill().Padding(6, 12, 8, 12).Gap(8).Selectable()

				// Sync background pull-to-refresh completion on UI thread (race-free)
				if m.chatPullRefresh.Refreshing && !m.chatPullBusy.Load() {
					m.chatPullRefresh.Refreshing = false
				}
				// Native iOS Pull-to-Load-Earlier / Pull-to-Refresh gesture!
				if list.PullToRefresh(&m.chatPullRefresh) {
					m.chatPullBusy.Store(true)
					if snap.NextCursor != "" {
						m.loadingOlderMu.Lock()
						m.loadingOlderCursor = ""
						m.loadingOlderMu.Unlock()
						m.loadOlderMessages(snap)
					} else {
						m.refreshActiveSessionFromPull(snap)
					}
				}

				if !atEnd {
					ui.Row(c).
						Absolute().
						Left(0).
						Right(0).
						Bottom(8).
						Justify(ui.Center).
						Children(func() {
							pill := ui.Row(c).
								Key("mob-scroll-end-pill").
								Height(30).
								Padding(0, 12).
								Gap(5).
								AlignItems(ui.Center).
								Radius(99).
								Background(p.CardBg).
								Border(1, p.BorderStrong).
								Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.14)).
								Cursor(ui.CursorPointer).
								Label("回到底部")
							pill.Children(func() {
								mobSVGIcon(c, "arrow-down", 13, p.Orange)
								ui.Text(c, "回到底部").FontSize(11.5).FontWeight(650).TextColor(p.Ink).SingleLine()
							})
							if pill.Clicked() {
								m.chatListState.ScrollToEnd()
								m.triggerHaptic()
							}
						})
				}
			})

			// 2. Floating Compact Pill Composer + Staged Image Thumbnails
			m.renderMobileComposerDock(c, p, snap)
		})
}

func (m *MobileApp) renderMobileSessionSubBar(c *ui.Context, p theme.Palette, snap *mobileSnap, userTurns int) {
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
		subBg = ui.Hex("#16181D")
	}

	ui.Row(c.Key("mob-session-subbar")).
		WidthPercent(100).
		Padding(5, 8, 6, 12).
		Gap(6).
		AlignItems(ui.Center).
		Background(subBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Shrink(0).
		Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				// Row 1: Session Title + Turn count pill + Running dot
				ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, titleText).
						FontSize(14).
						FontWeight(680).
						TextColor(p.Ink).
						SingleLine().
						Ellipsis("…").
						Shrink(1).
						MinWidth(0)

					if userTurns > 0 {
						turnPill := ui.Row(c).
							Key("mob-turns-pill").
							Height(20).
							Padding(0, 7).
							Gap(2).
							AlignItems(ui.Center).
							Radius(99).
							Background(p.WellBg).
							Border(1, p.Border).
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label(fmt.Sprintf("%d 轮", userTurns))
						turnPill.Children(func() {
							ui.Text(c, fmt.Sprintf("%d 轮", userTurns)).FontSize(10.5).FontWeight(600).TextColor(p.Muted).SingleLine()
							mobSVGIcon(c, "chevron-down", 9.5, p.Subtle)
						})
						if turnPill.Clicked() {
							m.closeAllMenusAndSheets()
							m.activeSessionSheet = "outline"
							m.triggerHaptic()
							m.Invalidate()
						}
					}

					if snap.HasSession && snap.Session.Status == "running" {
						ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
							theme.LiveSpinner(c, p, 11)
							ui.Text(c, "运行中").FontSize(10.5).FontWeight(650).TextColor(p.Blue).SingleLine()
						})
					} else if snap.HasSession && snap.Session.Status == "waiting_approval" {
						mobBadge(c, "待审批", p.Amber, p.AmberSoft)
					}
				})

				// Row 2: Model/Effort selector pill + Context usage pill (1:1 Image 2!)
				ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
					modelBtn := ui.Row(c).
						Key("mob-model-pill").
						Height(24).
						Padding(0, 8).
						Gap(4).
						AlignItems(ui.Center).
						Radius(99).
						Background(p.CardBg).
						Border(1, p.BorderStrong).
						Cursor(ui.CursorPointer).
						Shrink(1).
						MinWidth(0).
						Label("选择模型")
					if modelBtn.Hovered() || modelBtn.Pressed() {
						modelBtn.Background(p.CardHover)
					}
					modelBtn.Children(func() {
						mobSVGIcon(c, "sparkles", 11.5, p.Orange)
						ui.Text(c, modelLabel).
							FontSize(11).
							FontWeight(640).
							TextColor(p.Ink).
							SingleLine().
							Ellipsis("…").
							Shrink(1).
							MinWidth(0)
					})
					if modelBtn.Clicked() {
						m.openMobileModelAndApprovalSheet(snap)
					}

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
						apBtn := ui.Row(c).
							Key("mob-approval-pill").
							Height(24).
							Padding(0, 7).
							Gap(3.5).
							AlignItems(ui.Center).
							Radius(99).
							Background(apBg).
							Border(1, apBorder).
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label("会话权限：" + apFull)
						if apBtn.Hovered() || apBtn.Pressed() {
							apBtn.Background(p.CardHover)
						}
						apBtn.Children(func() {
							mobSkeuoIcon(c, apIcon, apIcon, 12.5, apCol)
							ui.Text(c, apShort).
								FontSize(10.5).
								FontWeight(640).
								TextColor(apCol).
								SingleLine()
						})
						if apBtn.Clicked() {
							m.openMobileModelAndApprovalSheet(snap)
						}
					}

					usageBtn := ui.Row(c).
						Key("mob-usage-pill").
						Height(24).
						Padding(0, 8).
						Gap(4).
						AlignItems(ui.Center).
						Radius(99).
						Background(p.WellBg).
						Border(1, p.Border).
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("上下文用量")
					if usageBtn.Hovered() || usageBtn.Pressed() {
						usageBtn.Background(p.CardHover)
					}
					usageBtn.Children(func() {
						ui.Text(c, usageText).
							Font("monospace").
							FontSize(10.5).
							FontWeight(580).
							TextColor(usageCol).
							SingleLine()
					})
					if usageBtn.Clicked() {
						m.closeAllMenusAndSheets()
						m.activeSessionSheet = "status"
						m.triggerHaptic()
						m.Invalidate()
					}
				})
			})

			// Right compact session overflow "⋮" trigger (1:1 MobileWorkspace.tsx session operations menu!)
			moreBtn := ui.ButtonBase(c.Key("mob-session-more-btn")).
				Size(30, 34).
				Radius(8).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("会话操作").
				Shrink(0)
			if m.sessionMenuOpen {
				moreBtn.Background(p.OrangeSoft)
			} else if moreBtn.Pressed() || moreBtn.Hovered() {
				moreBtn.Background(p.CardHover)
			}
			moreBtn.Children(func() {
				icCol := p.Muted
				if m.sessionMenuOpen {
					icCol = p.Orange
				}
				mobSVGIcon(c, "more", 17, icCol)
			})
			if moreBtn.Clicked() {
				next := !m.sessionMenuOpen
				m.closeAllMenusAndSheets()
				m.drawerOpen = false
				m.sessionMenuOpen = next
				m.triggerHaptic()
				m.Invalidate()
			}
		})
}

func (m *MobileApp) renderMobileLoadMoreRow(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.loadingOlderMu.Lock()
	loading := m.loadingOlder
	m.loadingOlderMu.Unlock()

	ui.Row(c.Key("mob-load-more-row")).
		WidthPercent(100).
		Justify(ui.Center).
		Padding(4, 0, 6, 0).
		Children(func() {
			pill := ui.Row(c.Key("mob-load-earlier-btn")).
				Height(30).
				Padding(0, 12).
				Gap(6).
				AlignItems(ui.Center).
				Radius(99).
				Background(p.WellBg).
				Border(1, p.Border).
				Cursor(ui.CursorPointer).
				Label("加载更早消息")
			if pill.Hovered() || pill.Pressed() {
				pill.Background(p.CardHover)
			}
			pill.Children(func() {
				if loading {
					theme.LiveSpinner(c, p, 12)
					ui.Text(c, "正在加载更早消息…").FontSize(11.5).FontWeight(580).TextColor(p.Muted).SingleLine()
				} else {
					mobSVGIcon(c, "chevron-up", 12.5, p.Orange)
					ui.Text(c, "下拉或点此查看更早消息").FontSize(11.5).FontWeight(580).TextColor(p.Muted).SingleLine()
				}
			})
			if pill.Clicked() && !loading {
				m.loadingOlderMu.Lock()
				m.loadingOlderCursor = ""
				m.loadingOlderMu.Unlock()
				m.triggerHaptic()
				m.loadOlderMessages(snap)
			}
		})
}

func (m *MobileApp) loadOlderMessages(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession || snap.NextCursor == "" {
		m.chatPullBusy.Store(false)
		return
	}
	m.loadingOlderMu.Lock()
	if m.loadingOlder || m.loadingOlderCursor == snap.NextCursor {
		m.loadingOlderMu.Unlock()
		m.chatPullBusy.Store(false)
		return
	}
	m.loadingOlder = true
	m.loadingOlderCursor = snap.NextCursor
	m.loadingOlderMu.Unlock()
	m.Invalidate()

	sess := snap.Session
	cursor := snap.NextCursor
	go func() {
		defer m.chatPullBusy.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		older, nextCursor, err := cl.ListMessages(ctx, sess.ID, sess.AgentID, cursor, 50)
		m.loadingOlderMu.Lock()
		m.loadingOlder = false
		if err != nil {
			m.loadingOlderCursor = ""
		}
		m.loadingOlderMu.Unlock()

		if err != nil {
			m.pushToast("加载更早消息失败："+err.Error(), state.ToastWarning)
			m.Invalidate()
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
		m.Invalidate()
	}()
}

func (m *MobileApp) refreshActiveSessionFromPull(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		m.chatPullBusy.Store(false)
		return
	}
	aid, sid := snap.Session.AgentID, snap.Session.ID
	go func() {
		defer m.chatPullBusy.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		m.loadSessionDetails(ctx, cl, aid, sid)
		m.pushToast("已同步最新消息", state.ToastSuccess)
		m.Invalidate()
	}()
}

// renderMobileLoadingSkeleton draws a live pulsing Braun ET66 skeleton transition while
// the first transcript page is loading, preventing any jarring flash of empty starter cards.
func (m *MobileApp) renderMobileLoadingSkeleton(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	c.AnimationFrame()
	t := float64(now.UnixNano()) / 1e9
	wave := float32(0.55 + 0.45*math.Sin(t*3.2))
	wave2 := float32(0.55 + 0.45*math.Sin(t*3.2-1.1))

	shimmerA := ui.Hex("#EAE7DF").Alpha(0.55 + 0.45*wave)
	shimmerB := ui.Hex("#F2EFE8").Alpha(0.55 + 0.45*wave2)
	if p.Dark {
		shimmerA = ui.Hex("#252831").Alpha(0.55 + 0.45*wave)
		shimmerB = ui.Hex("#1C1E26").Alpha(0.55 + 0.45*wave2)
	}

	statusLabel := "正在加载对话记录…"
	if snap.HasSession && strings.TrimSpace(snap.Session.Title) != "" {
		statusLabel = fmt.Sprintf("正在加载「%s」…", mobileDisplaySessionTitle(snap.Session))
	} else if !snap.Connected {
		statusLabel = "正在连接星序服务…"
	}

	ui.Column(c.Key("mob-chat-loading-skeleton")).
		Fill().
		Padding(18, 14, 20, 14).
		Gap(16).
		Children(func() {
			ui.Row(c).WidthPercent(100).Justify(ui.Center).AlignItems(ui.Center).Gap(7).Padding(2, 0).Children(func() {
				theme.LiveSpinner(c, p, 14)
				ui.Text(c, statusLabel).FontSize(12.5).FontWeight(580).TextColor(p.Muted).SingleLine().Ellipsis("…")
			})

			// Turn 1: User bubble skeleton (right-aligned)
			ui.Row(c).WidthPercent(100).Justify(ui.End).Children(func() {
				ui.Column(c).
					WidthPercent(68).
					Padding(11, 13).
					Gap(7).
					Radius(14, 14, 4, 14).
					Background(shimmerA).
					Children(func() {
						ui.Box(c).WidthPercent(100).Height(11).Radius(5).Background(shimmerB)
						ui.Box(c).WidthPercent(62).Height(11).Radius(5).Background(shimmerB)
					})
			})

			// Turn 2: Assistant full-bleed markdown skeleton
			ui.Column(c).WidthPercent(100).Gap(9).Children(func() {
				ui.Box(c).WidthPercent(46).Height(26).Radius(10).Background(shimmerB)
				ui.Box(c).WidthPercent(96).Height(12).Radius(5).Background(shimmerA)
				ui.Box(c).WidthPercent(88).Height(12).Radius(5).Background(shimmerA)
				ui.Box(c).WidthPercent(74).Height(12).Radius(5).Background(shimmerB)
				ui.Box(c).WidthPercent(84).Height(12).Radius(5).Background(shimmerA)
				ui.Box(c).WidthPercent(52).Height(12).Radius(5).Background(shimmerB)
			})

			// Turn 3: Compact user + assistant follow-up skeleton
			ui.Row(c).WidthPercent(100).Justify(ui.End).Children(func() {
				ui.Box(c).WidthPercent(52).Height(34).Radius(14, 14, 4, 14).Background(shimmerA)
			})
			ui.Column(c).WidthPercent(100).Gap(9).Children(func() {
				ui.Box(c).WidthPercent(90).Height(12).Radius(5).Background(shimmerA)
				ui.Box(c).WidthPercent(68).Height(12).Radius(5).Background(shimmerB)
			})
		})
}

func (m *MobileApp) renderChatWelcome(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	ui.Scroll(c).
		Key("mob-chat-welcome-scroll").
		Fill().
		Children(func() {
			ui.Column(c).
				WidthPercent(100).
				Padding(36, 20, 24, 20).
				AlignItems(ui.Center).
				Gap(14).
				Children(func() {
					if logo := theme.BrandLogo(p.Dark); logo != nil {
						ui.Box(c).
							Padding(8).
							Radius(18).
							Background(p.CardBg).
							Border(1, p.Border).
							Shadow(0, 6, 18, -4, ui.RGBA(0, 0, 0, 0.10)).
							Children(func() {
								ui.Image(c, logo).Size(48, 48).Radius(12)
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
					ui.Text(c, title).
						FontSize(19).
						FontWeight(700).
						TextColor(p.Ink).
						Wrap()

					ui.Text(c, subtitle).
						FontSize(13).
						LineHeight(1.55).
						TextColor(p.Muted).
						Wrap()

					type starterItem struct {
						id     string
						icon   string
						label  string
						prompt string
						accent ui.Color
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

					ui.Column(c).WidthPercent(100).Gap(8).PaddingTop(8).Children(func() {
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
							chip := ui.Row(c).
								Key("mob-starter-"+st.id).
								WidthPercent(100).
								MinHeight(46).
								Padding(10, 14).
								Gap(10).
								AlignItems(ui.Center).
								Radius(12).
								Background(p.CardBg).
								Border(1, p.Border).
								Cursor(ui.CursorPointer).
								Label(st.label)
							if chip.Hovered() || chip.Pressed() {
								chip.Background(p.CardHover)
							}
							chip.Children(func() {
								ui.Box(c).
									Size(28, 28).
									Radius(8).
									Background(icBg).
									Center().
									Shrink(0).
									Children(func() {
										mobSVGIcon(c, st.icon, 15, icCol)
									})
								ui.Text(c, st.label).
									FontSize(13.5).
									FontWeight(620).
									TextColor(p.Ink).
									Grow(1).
									MinWidth(0).
									SingleLine().
									Ellipsis("…")
								mobSVGIcon(c, "chevron-right", 14, p.Subtle)
							})
							if chip.Clicked() {
								if st.onTap != nil {
									m.triggerHaptic()
									st.onTap()
									continue
								}
								m.composerInput = st.prompt
								m.lastSyncedStoreInput = st.prompt
								snap.Composer.Input = st.prompt
								if m.store != nil {
									prompt := st.prompt
									m.store.Update(func(s *state.State) {
										s.Composer.Input = prompt
									})
								}
								m.voiceHolding = false
								m.composerHandle.Focus(c)
								m.triggerHaptic()
								m.Invalidate()
							}
						}
					})
				})
		})
}

func (m *MobileApp) renderMobileUserBubble(c *ui.Context, p theme.Palette, snap *mobileSnap, msg api.Message) {
	maxW := float32(316)
	if snap.ViewportW > 120 {
		maxW = min(332, snap.ViewportW*0.84)
	}
	text := strings.TrimSpace(msg.EffectiveText())
	ui.Column(c).WidthPercent(100).AlignItems(ui.End).Gap(4).Children(func() {
		if len(msg.Attachments) > 0 {
			m.renderMobileAttachmentsRow(c, p, msg.Attachments, true)
		}
		if text != "" {
			ui.Box(c).
				MaxWidth(maxW).
				Padding(7, 11).
				Radius(14, 14, 4, 14).
				Background(p.UserBubbleBg).
				Border(1, p.UserBubbleBorder).
				Children(func() {
					ui.Text(c, text).
						FontSize(13.8).
						LineHeight(1.46).
						TextColor(p.Ink).
						Wrap()
				})
		}
	})
}

func (m *MobileApp) renderMobileAssistantCard(c *ui.Context, p theme.Palette, snap *mobileSnap, row mobChatRow) {
	msg := row.msg

	// Full-bleed edge-to-edge assistant turn (1:1 Image 2: NO boxed border/padding overhead!).
	ui.Column(c).WidthPercent(100).AlignItems(ui.Start).Gap(5).Children(func() {
		if len(row.steps) > 0 {
			m.renderMobileTimelineStrip(c, p, snap, row.timelineID, row.steps, row.tlSummary, row.tlRunning, row.tlFailed)
		}

		body := strings.TrimSpace(msg.EffectiveText())
		if body != "" {
			ui.Column(c).WidthPercent(100).Padding(0, 2).Children(func() {
				markdown.View(c, body, &m.mdOpts)
			})
		}

		if strings.TrimSpace(msg.Error) != "" {
			ui.Row(c).
				WidthPercent(100).
				Padding(8, 10).
				Gap(7).
				AlignItems(ui.Center).
				Radius(9).
				Background(p.RedSoft).
				Border(1, p.Red).
				Children(func() {
					mobSVGIcon(c, "x-circle", 14, p.Red)
					ui.Text(c, msg.Error).FontSize(12.5).TextColor(p.Red).Wrap().Grow(1).MinWidth(0)
				})
		}

		if len(msg.Attachments) > 0 {
			m.renderMobileAttachmentsRow(c, p, msg.Attachments, false)
		}
	})
}

func (m *MobileApp) renderMobileAttachmentsRow(c *ui.Context, p theme.Palette, atts []api.Attachment, alignEnd bool) {
	row := ui.Row(c).WidthPercent(100).Wrap().Gap(6)
	if alignEnd {
		row.Justify(ui.End)
	}
	row.Children(func() {
		for _, a := range atts {
			a := a
			if a.IsImage() {
				if bmp := m.cachedMobileBitmap(a.ID, a.URL); bmp != nil {
					thumb := ui.Box(c).
						Key("mob-att-img-"+a.ID+a.Name).
						Size(88, 88).
						Radius(10).
						Background(p.CardBg).
						Border(1, p.BorderStrong).
						Cursor(ui.CursorPointer).
						Label("查看附件图片 " + mobNonEmpty(a.Name, "图片")).
						Clip()
					thumb.Children(func() {
						ui.Image(c, bmp).Fill().Fit(ui.Cover)
					})
					if thumb.Clicked() {
						resolvedURL := a.URL
						if cl := m.Client(); cl != nil && resolvedURL != "" {
							resolvedURL = cl.ResolveURL(resolvedURL)
						}
						m.openMobileLightbox([]state.LightboxImage{{
							URL:     resolvedURL,
							Name:    mobNonEmpty(a.Name, "图片"),
							Caption: mobNonEmpty(a.Name, "图片"),
							Bytes:   m.cachedMobileBytes(a.ID, a.URL),
						}}, 0)
					}
					continue
				}
			}
			ic := "file"
			if a.IsImage() {
				ic = "image"
			}
			ui.Row(c).
				Key("mob-att-"+a.ID+a.Name).
				Padding(4, 8).
				Gap(5).
				AlignItems(ui.Center).
				Radius(8).
				Background(p.CardBg).
				Border(1, p.Border).
				Children(func() {
					mobSVGIcon(c, ic, 13, p.Muted)
					ui.Text(c, mobNonEmpty(a.Name, "附件")).FontSize(11.5).TextColor(p.Ink).SingleLine().MaxWidth(180).Ellipsis("…")
				})
		}
	})
}

func (m *MobileApp) renderMobileTimelineStrip(c *ui.Context, p theme.Palette, snap *mobileSnap, timelineID string, steps []state.ProcessStep, summaryText string, isRunning, hasFailed bool) {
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

	ui.Column(c).
		Key("mob-tl-card-"+timelineID).
		WidthPercent(100).
		Radius(11).
		Background(cardBg).
		Border(1, borderCol).
		Clip().
		Children(func() {
			hdr := ui.Row(c).
				Key("mob-tl-hdr-"+timelineID).
				WidthPercent(100).
				MinHeight(34).
				Padding(6, 10).
				Gap(7).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label(summaryText)
			if hdr.Hovered() || hdr.Pressed() {
				hdr.Background(p.CardHover)
			}
			hdr.Children(func() {
				if isRunning {
					theme.LiveSpinner(c, p, 14)
				} else {
					chev := "chevron-right"
					if expanded {
						chev = "chevron-down"
					}
					mobSVGIcon(c, chev, 13, p.Muted)
				}
				ui.Text(c, summaryText).
					FontSize(12.5).
					FontWeight(600).
					TextColor(p.Muted).
					SingleLine().
					Ellipsis("…").
					Grow(1).
					MinWidth(0)
				if hasFailed {
					ui.Text(c, "有失败").FontSize(11).FontWeight(650).TextColor(p.Red).SingleLine().Shrink(0)
				} else if isRunning {
					ui.Text(c, "运行中").FontSize(11).FontWeight(650).TextColor(p.Blue).SingleLine().Shrink(0)
				}
			})
			if hdr.Clicked() {
				m.expandedTimelines[timelineID] = !expanded
				m.triggerHaptic()
				m.Invalidate()
			}

			if expanded {
				ui.Column(c).
					WidthPercent(100).
					Padding(6, 11, 10, 11).
					Gap(8).
					BorderWidth(1, 0, 0, 0).
					BorderColor(p.Border).
					Children(func() {
						for idx, st := range steps {
							st := st
							ui.Row(c).
								Key(fmt.Sprintf("%s-s-%d-%s", timelineID, idx, st.ID)).
								WidthPercent(100).
								Gap(8).
								AlignItems(ui.Start).
								Children(func() {
									ui.Box(c).PaddingTop(2).Shrink(0).Children(func() {
										switch st.Status {
										case "running":
											theme.LiveSpinner(c, p, 13)
										case "failed", "error":
											mobSVGIcon(c, "x-circle", 13, p.Red)
										case "waiting_approval":
											mobSVGIcon(c, "alert-triangle", 13, p.Amber)
										default:
											mobSVGIcon(c, "check-circle", 13, p.Emerald)
										}
									})
									ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
										ui.Text(c, mobNonEmpty(st.Title, "执行步骤")).
											FontSize(12.5).
											FontWeight(600).
											TextColor(p.Ink).
											SingleLine().
											Ellipsis("…")
										if strings.TrimSpace(st.ImagePath) != "" {
											m.renderMobileTimelineImageCard(c, p, snap, timelineID, idx, st)
										} else {
											cmd := strings.TrimSpace(st.Command)
											detail := strings.TrimSpace(st.Detail)
											if cmd != "" {
												ui.Text(c, cmd).
													Font("monospace").
													FontSize(11).
													TextColor(p.Muted).
													Wrap()
											} else if detail != "" {
												if mobIsReadTool(strings.ToLower(strings.TrimSpace(st.ToolName))) {
													preview := mobPreviewLines(detail, 6, 360)
													ui.Box(c).
														WidthPercent(100).
														Padding(6, 8).
														Radius(7).
														Background(p.CodeBg).
														Border(1, p.CodeBorder).
														Children(func() {
															ui.Text(c, preview).
																Font("monospace").
																FontSize(11).
																LineHeight(1.42).
																TextColor(p.Muted).
																Wrap()
														})
												} else {
													ui.Text(c, mobFirstLine(detail, 96)).
														Font("monospace").
														FontSize(11).
														TextColor(p.Muted).
														Wrap()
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

func (m *MobileApp) renderMobileTimelineImageCard(c *ui.Context, p theme.Palette, snap *mobileSnap, timelineID string, idx int, st state.ProcessStep) {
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

	stageBg := ui.Hex("#F5F6F8")
	if p.Dark {
		stageBg = ui.Hex("#15171C")
	}
	cardKey := fmt.Sprintf("%s-%d", timelineID, idx)

	ui.Column(c.Key("mob-tl-img-card-"+cardKey)).
		WidthPercent(100).
		Padding(7, 8).
		Gap(6).
		Radius(9).
		Background(p.CardBg).
		Border(1, p.Border).
		Children(func() {
			// Header: image icon + filename + [大图]
			ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
				mobSVGIcon(c, "image", 12.5, p.Muted)
				ui.Text(c, ref.Filename).
					FontSize(11.5).
					FontWeight(600).
					TextColor(p.Ink).
					SingleLine().
					Ellipsis("…").
					Grow(1).
					MinWidth(0)
				if !failed {
					zoomBtn := ui.Row(c.Key("mob-tl-img-zoom-"+cardKey)).
						Height(22).
						Padding(0, 7).
						Gap(3).
						Radius(6).
						AlignItems(ui.Center).
						Background(p.CodeBg).
						Border(1, p.Border).
						Cursor(ui.CursorPointer).
						Label("放大查看 " + ref.Filename).
						Shrink(0)
					if zoomBtn.Hovered() || zoomBtn.Pressed() {
						zoomBtn.Background(p.CardHover)
					}
					zoomBtn.Children(func() {
						mobSVGIcon(c, "zoom-in", 11, p.Muted)
						ui.Text(c, "大图").FontSize(10.5).FontWeight(620).TextColor(p.Ink).SingleLine()
					})
					if zoomBtn.Clicked() {
						openZoom()
					}
				}
			})

			// Thumbnail stage (tapping opens mobile Lightbox) or clean path fallback on load error.
			if !failed {
				stage := ui.Box(c.Key("mob-tl-img-stage-"+cardKey)).
					WidthPercent(100).
					Height(156).
					Padding(6).
					Radius(7).
					Background(stageBg).
					Border(1, p.Border).
					Center().
					Cursor(ui.CursorPointer).
					Label("预览图片 " + ref.Filename)
				if stage.Hovered() || stage.Pressed() {
					stage.Border(1, p.Orange.Alpha(0.65))
				}
				stage.Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).Fill().Fit(ui.Contain).Radius(5)
					} else if loading {
						ui.Column(c).Center().Gap(5).Children(func() {
							theme.LiveSpinner(c, p, 16)
							ui.Text(c, "加载图片预览…").FontSize(11).TextColor(p.Subtle).SingleLine()
						})
					} else {
						mobSVGIcon(c, "image", 22, p.Subtle)
					}
				})
				if stage.Clicked() {
					openZoom()
				}
			} else {
				ui.Row(c).
					WidthPercent(100).
					Padding(6, 8).
					Gap(6).
					Radius(6).
					Background(p.CodeBg).
					Border(1, p.CodeBorder).
					AlignItems(ui.Center).
					Children(func() {
						ui.Text(c, "路径").FontSize(10.5).FontWeight(600).TextColor(p.Subtle).SingleLine().Shrink(0)
						ui.Text(c, st.ImagePath).Font("monospace").FontSize(10.5).TextColor(p.Muted).Wrap().Grow(1).MinWidth(0)
					})
			}

			if q := strings.TrimSpace(st.ImageQuestion); q != "" {
				ui.Text(c, "问题："+q).
					FontSize(11.5).
					LineHeight(1.42).
					TextColor(p.Muted).
					Wrap()
			}
			if detail := strings.TrimSpace(st.Detail); detail != "" && (failed || !mobIsBinaryImagePlaceholder(detail)) {
				ui.Text(c, mobPreviewLines(detail, 6, 360)).
					Font("monospace").
					FontSize(11).
					LineHeight(1.42).
					TextColor(p.Muted).
					Wrap()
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
	m.Invalidate()
}

func (m *MobileApp) renderMobileApprovalCard(c *ui.Context, p theme.Palette, snap *mobileSnap, ap api.Approval) {
	ui.Column(c).
		Key("mob-approval-"+ap.ID).
		WidthPercent(100).
		Padding(11, 12).
		Gap(8).
		Radius(14).
		Background(p.CardBg).
		Border(1.5, p.Orange).
		Children(func() {
			ui.Row(c).WidthPercent(100).Gap(7).AlignItems(ui.Center).Children(func() {
				mobSkeuoIcon(c, "approval-strict", "alert-triangle", 17, p.Orange)
				mobBadge(c, "待审批", p.Orange, p.OrangeSoft)
				ui.Text(c, mobNonEmpty(ap.Title, "操作需要授权确认")).
					FontSize(13).
					FontWeight(700).
					TextColor(p.Ink).
					Grow(1).
					MinWidth(0).
					Wrap()
			})

			if detail := strings.TrimSpace(ap.Detail); detail != "" {
				ui.Box(c).
					WidthPercent(100).
					Padding(7, 9).
					Radius(9).
					Background(p.CodeBg).
					Border(1, p.CodeBorder).
					Children(func() {
						ui.Text(c, detail).
							Font("monospace").
							FontSize(11).
							LineHeight(1.42).
							TextColor(p.Ink).
							Wrap()
					})
			}

			ui.Row(c).WidthPercent(100).Gap(10).Children(func() {
				approveBtn := ui.Row(c).
					Key("mob-ap-ok-"+ap.ID).
					Grow(1).
					Height(44).
					Radius(11).
					Background(p.Orange).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(6).
					Cursor(ui.CursorPointer).
					Label("同意")
				if approveBtn.Pressed() {
					approveBtn.Background(p.Orange.Alpha(0.85))
				}
				approveBtn.Children(func() {
					mobSVGIcon(c, "check", 16, ui.Hex("#FFFFFF"))
					ui.Text(c, "同意").FontSize(14).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
				if approveBtn.Clicked() {
					m.resolveApproval(snap, ap, true)
				}

				rejectBtn := ui.Row(c).
					Key("mob-ap-no-"+ap.ID).
					Grow(1).
					Height(44).
					Radius(11).
					Background(p.CardActive).
					Border(1, p.Red).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(6).
					Cursor(ui.CursorPointer).
					Label("拒绝")
				if rejectBtn.Hovered() || rejectBtn.Pressed() {
					rejectBtn.Background(p.RedSoft)
				}
				rejectBtn.Children(func() {
					mobSVGIcon(c, "x", 16, p.Red)
					ui.Text(c, "拒绝").FontSize(14).FontWeight(700).TextColor(p.Red).SingleLine()
				})
				if rejectBtn.Clicked() {
					m.resolveApproval(snap, ap, false)
				}
			})
		})
}

func (m *MobileApp) resolveApproval(snap *mobileSnap, ap api.Approval, approve bool) {
	nextState := "rejected"
	toastMsg := "已拒绝操作请求"
	if approve {
		nextState = "approved"
		toastMsg = "已同意执行操作"
	}
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			if cur, ok := st.Approvals[ap.ID]; ok {
				cur.State = nextState
				st.Approvals[ap.ID] = cur
			}
		})
	}
	m.triggerHaptic()
	m.pushToast(toastMsg, state.ToastSuccess)
	m.Invalidate()

	if m.client == nil {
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
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var err error
		if approve {
			_, err = m.client.Approve(ctx, sid, aid, target)
		} else {
			_, err = m.client.Reject(ctx, sid, aid, target)
		}
		if err != nil {
			m.pushToast("审批提交失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

func (m *MobileApp) renderMobileComposerDock(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	// Keep persistent TextArea buffer synchronized with external Store mutations
	// (e.g. session switch or persisted composer draft hydration).
	if snap.Composer.Input != m.lastSyncedStoreInput {
		m.composerInput = snap.Composer.Input
		m.lastSyncedStoreInput = snap.Composer.Input
	}

	isRunning := snap.Session.Status == "running"
	hasAttachments := len(snap.Composer.Attachments) > 0
	hasInput := strings.TrimSpace(m.composerInput) != "" || hasAttachments

	pillShadow := ui.RGBA(15, 23, 42, 0.08)
	if p.Dark {
		pillShadow = ui.RGBA(0, 0, 0, 0.36)
	}

	// Floating high-density bottom dock (1:1 Image 2):
	// Staged image thumbnails float right above left edge + single rounded pill composer.
	ui.Column(c).
		Key("mob-composer-dock").
		WidthPercent(100).
		Padding(2, 10, 6, 10).
		Gap(6).
		Shrink(0).
		Children(func() {
			// Live queued messages strip synced with PC & Web (1:1 desktop composer queue strip).
			m.renderMobileQueuedCommandsStrip(c, p, snap)

			// Floating staged attachment thumbnails strip (1:1 Image 2 bottom-left thumbnail with dark × badge!)
			if hasAttachments {
				ui.Row(c.Key("mob-staged-attachments")).
					WidthPercent(100).
					Wrap().
					Gap(8).
					Padding(2, 2, 0, 2).
					Children(func() {
						for _, att := range snap.Composer.Attachments {
							att := att
							m.renderStagedAttachmentThumb(c, p, att)
						}
					})
			}

			// Compact "展开编辑 · N 字" utility chip when composing longer/multi-line text (1:1 MobileWorkspace.tsx)
			if rCount := len([]rune(m.composerInput)); rCount >= 24 || strings.Contains(m.composerInput, "\n") {
				ui.Row(c.Key("mob-expand-editor-row")).
					WidthPercent(100).
					Justify(ui.End).
					Padding(0, 2).
					Children(func() {
						expBtn := ui.Row(c.Key("mob-expand-editor-chip")).
							Height(24).
							Padding(0, 9).
							Gap(4).
							AlignItems(ui.Center).
							Radius(99).
							Background(p.CardBg).
							Border(1, p.Border).
							Cursor(ui.CursorPointer).
							Label("展开长消息编辑")
						if expBtn.Hovered() || expBtn.Pressed() {
							expBtn.Background(p.CardHover)
						}
						expBtn.Children(func() {
							mobSVGIcon(c, "maximize", 11.5, p.Orange)
							ui.Text(c, fmt.Sprintf("展开编辑 · %d 字", rCount)).FontSize(11).FontWeight(600).TextColor(p.Muted).SingleLine()
						})
						if expBtn.Clicked() {
							m.closeAllMenusAndSheets()
							m.activeSessionSheet = "expanded-editor"
							m.triggerHaptic()
							m.Invalidate()
						}
					})
			}

			// Single floating pill composer: [+] [草稿箱] [Auto-Grow TextArea / VoiceHold] [🎤] [Send/Stop]
			// Bottom-aligned controls stay anchored as the TextArea auto-grows from 1 to 6 real wrapped lines!
			ui.Row(c.Key("mob-composer-pill")).
				WidthPercent(100).
				MinHeight(44).
				Padding(4, 6).
				Gap(3).
				AlignItems(ui.End).
				Radius(22).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				Shadow(0, 3, 12, -2, pillShadow).
				Children(func() {
					// 1. "+" Pure Attachment Picker button (iOS native action sheet: Photos / Camera / Files / Paste Image)
					attachBtn := ui.Box(c).
						Key("mob-attach-btn").
						Size(32, 34).
						Radius(16).
						Center().
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("添加附件")
					if attachBtn.Hovered() || attachBtn.Pressed() {
						attachBtn.Background(p.CardHover)
					}
					attachBtn.Children(func() {
						mobSVGIcon(c, "plus", 18, p.Ink)
					})
					if attachBtn.Clicked() {
						m.closeAllMenusAndSheets()
						m.attachSheetOpen = true
						m.triggerHaptic()
						m.Invalidate()
					}

					// 2. Compact Draft Shelf icon button (1:1 Image 2!)
					draftBtn := ui.Box(c).
						Key("mob-draft-btn").
						Size(32, 34).
						Radius(16).
						Center().
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("草稿箱")
					if draftBtn.Hovered() || draftBtn.Pressed() {
						draftBtn.Background(p.CardHover)
					}
					draftBtn.Children(func() {
						mobSkeuoIcon(c, "inbox", "archive", 18, p.Muted)
						if snap.DraftCount > 0 {
							ui.Box(c).
								Absolute().
								Top(4).Right(3).
								Size(7, 7).
								Radius(4).
								Background(p.Orange)
						}
					})
					if draftBtn.Clicked() {
						m.toggleMobileDraftStash(snap)
					}

					// 3. Center auto-growing TextArea using MyGo's real wrapped Lines(1, 6) shaping (incl. CJK & IME!)
					if m.voiceHolding {
						m.renderMobileVoiceHoldBar(c, p)
					} else {
						ui.Box(c.Key("mob-composer-input-well")).
							Grow(1).
							MinWidth(0).
							Padding(1, 2, 1, 2).
							Children(func() {
								ta := ui.TextAreaBase(c.Key("mob-composer-textarea"), &m.composerInput).
									Bind(&m.composerHandle).
									WidthPercent(100).
									Lines(1, 6).
									Padding(6, 2, 7, 2).
									FontSize(14.5).
									LineHeight(1.42).
									TextColor(p.Ink).
									Placeholder("随心输入…").
									PlaceholderColor(p.Subtle).
									FocusRing(false).
									Label("消息输入框")
								ta.OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEnter && k.Mods == 0 {
										cur := strings.TrimSpace(k.Text())
										if cur != "" || hasAttachments {
											m.composerInput = cur
											m.sendComposerMessage(snap)
											k.SetText("")
										}
										return true
									}
									return false
								})
								ta.OnPaste(func(pastedText string) bool {
									if strings.TrimSpace(pastedText) == "" {
										if m.tryPasteClipboardImage(snap) {
											m.composerHandle.Focus(c)
											return true
										}
									}
									return false
								})
							})
					}

					// 4. Compact Mic / Voice toggle icon inside pill (1:1 Image 2!)
					voiceBtn := ui.Box(c).
						Key("mob-voice-toggle").
						Size(32, 34).
						Radius(16).
						Center().
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("按住说话")
					if m.voiceHolding {
						voiceBtn.Background(p.OrangeSoft)
					} else if voiceBtn.Hovered() || voiceBtn.Pressed() {
						voiceBtn.Background(p.CardHover)
					}
					voiceBtn.Children(func() {
						if m.voiceHolding {
							mobSVGIcon(c, "edit", 16, p.Orange)
						} else {
							mobSVGIcon(c, "mic", 17, p.Muted)
						}
					})
					if voiceBtn.Clicked() {
						m.voiceHolding = !m.voiceHolding
						m.voiceStatus = ""
						m.triggerHaptic()
						m.Invalidate()
					}

					// 5. Circular 36x36 Send (#2563EB) or Stop (#EA580C) button
					if isRunning && !hasInput {
						stopBtn := ui.Box(c).
							Key("mob-stop-btn").
							Size(36, 36).
							Radius(18).
							Background(ui.Hex("#EA580C")).
							Center().
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label("停止生成")
						stopBtn.Children(func() {
							mobSVGIcon(c, "stop", 15, ui.Hex("#FFFFFF"))
						})
						if stopBtn.Clicked() {
							m.stopActiveSession(snap)
						}
					} else {
						sendBg := p.SubmitDisabled
						sendIconCol := p.Subtle
						sendLabel := "发送消息"
						if hasInput {
							if isRunning {
								sendBg = p.Orange
								sendLabel = "加入待发送队列"
							} else {
								sendBg = ui.Hex("#2563EB")
							}
							sendIconCol = ui.Hex("#FFFFFF")
						}
						sendBtn := ui.Box(c).
							Key("mob-send-btn").
							Size(36, 36).
							Radius(18).
							Background(sendBg).
							Center().
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label(sendLabel)
						sendBtn.Children(func() {
							mobSVGIcon(c, "send", 15, sendIconCol)
						})
						if sendBtn.Clicked() && hasInput {
							m.sendComposerMessage(snap)
						}
					}
				})
		})

	// Sync user typing back into Store so session-scoped composer drafts stay live and persisted.
	if m.composerInput != m.lastSyncedStoreInput {
		next := m.composerInput
		m.lastSyncedStoreInput = next
		if m.store != nil {
			m.store.Update(func(st *state.State) {
				st.Composer.Input = next
			})
		}
	}
}

func (m *MobileApp) renderStagedAttachmentThumb(c *ui.Context, p theme.Palette, att state.ComposerAttachment) {
	if att.Attachment.IsImage() {
		bmp := m.cachedMobileBitmap(att.Key, att.Attachment.URL)
		if bmp == nil && len(att.RawBytes) > 0 {
			bmp = m.decodeAndCacheMobileBitmap(att.Key, att.RawBytes)
		}
		wrap := ui.Box(c).
			Key("mob-staged-"+att.Key).
			Size(58, 58).
			Shrink(0)
		wrap.Children(func() {
			ui.Box(c).
				Fill().
				Radius(10).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				Clip().
				Center().
				Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).Fill().Fit(ui.Cover)
					} else {
						mobSVGIcon(c, "image", 20, p.Subtle)
					}
				})

			rmBtn := ui.Box(c).
				Key("mob-staged-rm-"+att.Key).
				Absolute().
				Top(-5).
				Right(-5).
				Size(20, 20).
				Radius(10).
				Background(ui.Hex("#1F2329")).
				Border(1.5, p.CanvasBg).
				Center().
				Cursor(ui.CursorPointer).
				Label("移除附件 " + att.Attachment.Name)
			rmBtn.Children(func() {
				mobSVGIcon(c, "x", 11, ui.Hex("#FFFFFF"))
			})
			if rmBtn.Clicked() {
				m.removeStagedAttachment(att.Key)
			}
		})
		return
	}

	chip := ui.Row(c).
		Key("mob-staged-file-"+att.Key).
		Height(32).
		Padding(0, 8).
		Gap(5).
		AlignItems(ui.Center).
		Radius(9).
		Background(p.CardBg).
		Border(1, p.BorderStrong).
		Shrink(0)
	chip.Children(func() {
		mobSVGIcon(c, "file", 13, p.Muted)
		ui.Text(c, mobNonEmpty(att.Attachment.Name, "文件")).FontSize(11.5).TextColor(p.Ink).SingleLine().MaxWidth(140).Ellipsis("…")
		rmBtn := ui.Box(c).
			Key("mob-staged-rm-"+att.Key).
			Size(18, 18).
			Radius(9).
			Center().
			Cursor(ui.CursorPointer).
			Label("移除附件 " + att.Attachment.Name)
		rmBtn.Children(func() { mobSVGIcon(c, "x", 11, p.Muted) })
		if rmBtn.Clicked() {
			m.removeStagedAttachment(att.Key)
		}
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
			delete(m.imgFailed, r.CacheKey)
		} else {
			m.imgFailed[r.CacheKey] = true
		}
		m.imgMu.Unlock()
		m.Invalidate()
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
	m.Invalidate()
}

func (m *MobileApp) toggleMobileDraftStash(snap *mobileSnap) {
	if m.store == nil {
		return
	}
	scope := snap.DraftScope
	if scope == "" {
		scope = state.ScopeForProject(snap.ProjectID)
	}
	curText := strings.TrimSpace(m.composerInput)
	hasAtts := len(snap.Composer.Attachments) > 0
	if curText != "" || hasAtts {
		var res state.DraftActionResult
		m.store.Update(func(st *state.State) {
			if st.Drafts != nil {
				res = st.Drafts.ClickStashOrToggleWithSession(scope, snap.Session.Title, m.composerInput, st.Composer.Attachments)
				if res.Action == "stashed" {
					st.Composer.Input = res.NextText
					st.Composer.Attachments = res.NextAttachments
				}
			}
		})
		if res.Action == "stashed" {
			m.composerInput = ""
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
	m.Invalidate()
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
	m.Invalidate()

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

func (m *MobileApp) openMobileDialogAndStage(snap *mobileSnap, title string, multiple bool, extensions []string) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:    title,
			Multiple: multiple,
			Filters: []mygo.FileFilter{
				{Name: title, Extensions: extensions},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		attached := 0
		for _, pth := range paths {
			if raw, rErr := os.ReadFile(pth); rErr == nil && len(raw) > 0 {
				name := filepath.Base(pth)
				m.stageMobileAttachmentBytes(snap, name, mobDetectMediaType(name, raw), pth, raw)
				attached++
			}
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

func (m *MobileApp) renderMobileVoiceHoldBar(c *ui.Context, p theme.Palette) {
	bar := ui.Row(c).
		Key("mob-voice-hold-bar").
		Grow(1).
		Height(42).
		Radius(14).
		Padding(0, 14).
		Gap(8).
		Justify(ui.Center).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label("按住说话")

	pressed := bar.Pressed()
	if pressed {
		if m.voiceStatus != "recording" {
			m.voiceStatus = "recording"
			m.triggerHaptic()
		}
		bar.Background(p.Orange).Border(1.5, p.Orange)
	} else {
		if m.voiceStatus == "recording" {
			m.voiceStatus = "captured"
			m.triggerHaptic()
			m.pushToast("语音采集完成，已准备识别发送", state.ToastInfo)
		}
		bar.Background(p.CardBg).Border(1.5, p.BorderStrong)
	}

	bar.Children(func() {
		if pressed {
			mobSVGIcon(c, "mic", 17, ui.Hex("#FFFFFF"))
			ui.Text(c, "正在聆听 · 松手完成").
				FontSize(13.5).
				FontWeight(700).
				TextColor(ui.Hex("#FFFFFF")).
				SingleLine()
		} else {
			mobSVGIcon(c, "mic", 16, p.Orange)
			label := "按住说话"
			if m.voiceStatus == "captured" {
				label = "按住继续说话"
			}
			ui.Text(c, label).
				FontSize(13.5).
				FontWeight(650).
				TextColor(p.Ink).
				SingleLine()
		}
	})
}

func (m *MobileApp) sendComposerMessage(snap *mobileSnap) {
	text := strings.TrimSpace(m.composerInput)
	var staged []state.ComposerAttachment
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			staged = append([]state.ComposerAttachment(nil), st.Composer.Attachments...)
		})
	}
	if text == "" && len(staged) == 0 {
		return
	}
	m.composerInput = ""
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
			localMsg := api.Message{
				ID:          fmt.Sprintf("mob-local-%d", time.Now().UnixNano()),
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
			m.chatListState.ScrollToEnd()
		}
	}
	m.Invalidate()

	cl := m.Client()
	if cl == nil || sessionID == "" || agentID == "" {
		return
	}
	provider := snap.Composer.SelectedProvider
	model := snap.Composer.SelectedModel
	effort := snap.Composer.SelectedEffort

	go func(stagedCopy []state.ComposerAttachment, shouldEnqueue bool, localQueueID, rawText string) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		var finalAttIDs []string
		for _, sa := range stagedCopy {
			att := sa.Attachment
			if att.ID == "" {
				m.attUploadMu.Lock()
				pnd := m.attUploads[sa.Key]
				m.attUploadMu.Unlock()
				if pnd != nil {
					select {
					case <-pnd.done:
						if pnd.err == nil && pnd.uploaded.ID != "" {
							att = pnd.uploaded
						}
					case <-ctx.Done():
					}
				}
			}
			if att.ID == "" && len(sa.RawBytes) > 0 {
				if uploaded, upErr := cl.UploadAttachment(ctx, att.Name, att.MediaType, sa.RawBytes); upErr == nil && uploaded.ID != "" {
					att = uploaded
				}
			}
			if att.ID != "" {
				finalAttIDs = append(finalAttIDs, att.ID)
			}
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
		if err != nil {
			if m.store != nil && localQueueID != "" {
				m.store.RemoveCommand(agentID, sessionID, localQueueID)
			}
			if shouldEnqueue {
				m.pushToast("入队失败："+err.Error(), state.ToastError)
			} else {
				m.pushToast("发送失败："+err.Error(), state.ToastError)
			}
			if strings.TrimSpace(m.composerInput) == "" && rawText != "" {
				m.composerInput = rawText
				m.lastSyncedStoreInput = rawText
				if m.store != nil {
					m.store.Update(func(st *state.State) {
						st.Composer.Input = rawText
					})
				}
			}
			m.Invalidate()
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
		m.Invalidate()
	}(staged, enqueue, tempQueueID, text)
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
	m.Invalidate()

	if m.client == nil || !snap.HasSession {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := m.client.StopSession(ctx, sid, aid); err != nil {
			m.pushToast("停止会话失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

// renderChatSheets draws crisp iOS-style bottom sheets for Model/Effort selection
// and Quick Attachments / Slash Commands on ui.Overlay.
func (m *MobileApp) renderChatSheets(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if !m.modelSheetOpen && !m.attachSheetOpen {
		return
	}
	padBottom := max(snap.SafeBottom, float32(14))

	ui.Overlay(c, func() {
		backdrop := ui.Box(c).
			Key("mob-sheet-backdrop").
			Absolute().
			Left(0).
			Top(0).
			Right(0).
			Bottom(0).
			Background(p.OverlayBackdrop).
			Cursor(ui.CursorPointer).
			Label("关闭弹窗遮罩")
		if backdrop.Clicked() {
			m.modelSheetOpen = false
			m.attachSheetOpen = false
			m.Invalidate()
		}

		if m.attachSheetOpen {
			// Native iOS Cupertino-style Action Sheet specifically for choosing attachments (ZERO slash commands!)
			actionSheet := ui.Column(c).
				Key("mob-attach-action-sheet").
				Absolute().
				Left(10).
				Right(10).
				Bottom(max(padBottom, float32(10))).
				Gap(8)

			actionSheet.Children(func() {
				m.renderAttachSheetBody(c, p, snap)
			})

			if actionSheet.OverlayShortcut(0, ui.KeyEscape) {
				m.attachSheetOpen = false
				m.Invalidate()
			}
			return
		}

		maxSheetH := max(float32(340), snap.ViewportH*0.86)
		sheet := ui.Column(c).
			Key("mob-bottom-sheet").
			Absolute().
			Left(0).
			Right(0).
			Bottom(0).
			MaxHeight(maxSheetH).
			Radius(18, 18, 0, 0).
			Background(p.CardBg).
			BorderWidth(1, 0, 0, 0).
			BorderColor(p.BorderStrong).
			Padding(10, 16, padBottom, 16).
			Gap(12).
			Shadow(0, -8, 28, -4, ui.RGBA(0, 0, 0, 0.24))

		sheet.Children(func() {
			// Grabber pill
			ui.Row(c).WidthPercent(100).Justify(ui.Center).PaddingBottom(2).Children(func() {
				ui.Box(c).Width(38).Height(4).Radius(2).Background(p.BorderStrong)
			})

			if m.modelSheetOpen {
				m.renderModelSheetBody(c, p, snap)
			}
		})

		if sheet.OverlayShortcut(0, ui.KeyEscape) {
			m.modelSheetOpen = false
			m.attachSheetOpen = false
			m.Invalidate()
		}
	})
}

func (m *MobileApp) renderModelSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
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
	ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
		mobSVGIcon(c, "sparkles", 16, p.Orange)
		ui.Box(c).Width(7)
		ui.Text(c, "模型与推理强度").FontSize(16).FontWeight(700).TextColor(p.Ink).Grow(1).SingleLine()
		closeBtn := ui.Box(c).
			Key("mob-model-sheet-close").
			Size(34, 34).
			Radius(17).
			Background(p.WellBg).
			Center().
			Cursor(ui.CursorPointer).
			Label("关闭")
		closeBtn.Children(func() { mobSVGIcon(c, "x", 15, p.Muted) })
		if closeBtn.Clicked() {
			m.modelSheetOpen = false
			m.Invalidate()
		}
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
	ui.Scroll(c.Key("mob-model-sheet-scroll")).WidthPercent(100).MaxHeight(bodyMaxH).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(14).PaddingBottom(4).Children(func() {
			// 1. Session Permission / Approval Mode selector (请求批准 / 帮我批准 / 完全访问权限)
			if snap.HasSession {
				m.renderMobileApprovalModeSection(c, p, snap)
			}

			// 2. Segmented Reasoning Effort Picker (低 / 中 / 高 / 超高)
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				ui.Text(c, "推理强度").FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
				ui.Row(c).
					WidthPercent(100).
					Padding(4).
					Gap(4).
					Radius(12).
					Background(p.WellBg).
					Children(func() {
						for _, opt := range efforts {
							opt := opt
							selected := opt.Value == curEffort
							effCol := theme.EffortColor(opt.Value)
							seg := ui.Row(c).
								Key("mob-effort-"+opt.Value).
								Grow(1).
								Height(38).
								Radius(9).
								Justify(ui.Center).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("推理强度 " + opt.Label)
							if selected {
								seg.Background(p.CardBg).Border(1.5, effCol)
							}
							seg.Children(func() {
								txtCol := p.Muted
								if selected {
									txtCol = p.Ink
								}
								ui.Text(c, opt.Label).FontSize(13).FontWeight(680).TextColor(txtCol).SingleLine()
							})
							if seg.Clicked() {
								m.applyMobileEffortSelection(snap, activeGroup, opt.Value)
							}
						}
					})
			})

			// 3. Grouped Model List
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				ui.Text(c, "可用模型").FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
				ui.Column(c).WidthPercent(100).Gap(7).Children(func() {
					for _, g := range groups {
						g := g
						isSelected := activeGroup != nil && activeGroup.Key == g.Key
						rowBg := p.CardActive
						rowBorder := p.Border
						if isSelected {
							rowBg = p.SelectedBg
							rowBorder = p.Orange
						}
						row := ui.Row(c).
							Key("mob-model-row-"+g.Key).
							WidthPercent(100).
							MinHeight(50).
							Padding(9, 12).
							Gap(10).
							AlignItems(ui.Center).
							Radius(12).
							Background(rowBg).
							Border(1, rowBorder).
							Cursor(ui.CursorPointer).
							Label(g.BaseName)
						row.Children(func() {
							if bmp := theme.AgentBrandBitmap(g.Provider, p.Dark); bmp != nil {
								ui.Image(c, bmp).Size(22, 22).Fit(ui.Contain).Radius(5).Shrink(0)
							} else {
								mobSVGIcon(c, "sparkles", 16, p.Orange)
							}
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, g.BaseName).FontSize(14).FontWeight(650).TextColor(p.Ink).SingleLine().Ellipsis("…")
								meta := strings.TrimSpace(g.Provider)
								if g.IsGrouped && len(g.EffortLevels) > 0 {
									meta += fmt.Sprintf(" · %d 档推理", len(g.EffortLevels))
								}
								ui.Text(c, meta).Font("monospace").FontSize(10.5).TextColor(p.Muted).SingleLine().Ellipsis("…")
							})
							if g.QuotaLabel != "" {
								qBg, qFg := p.EmeraldSoft, p.Emerald
								switch g.QuotaStatus {
								case "tight":
									qBg, qFg = p.AmberSoft, p.Amber
								case "exhausted":
									qBg, qFg = p.RedSoft, p.Red
								}
								mobBadge(c, g.QuotaLabel, qFg, qBg)
							}
							if isSelected {
								mobSVGIcon(c, "check", 16, p.Orange)
							}
						})
						if row.Clicked() {
							m.applyMobileModelSelection(snap, g, curEffort)
						}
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

func mobApprovalModeMeta(p theme.Palette, mode string) (icon, shortLabel, fullLabel string, col ui.Color) {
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
	m.Invalidate()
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
	m.Invalidate()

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
		m.Invalidate()
		return
	}
	if norm == "" {
		m.approvalModeErr = "原生审批模式未确认"
		m.approvalModeRev++
		m.mu.Unlock()
		m.Invalidate()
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
	m.Invalidate()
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

func (m *MobileApp) renderMobileApprovalModeSection(c *ui.Context, p theme.Palette, snap *mobileSnap) {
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
		col   ui.Color
	}
	options := []apOpt{
		{key: "manual", icon: "approval-strict", label: "请求批准", desc: "编辑外部文件和使用互联网时始终询问", col: p.Blue},
		{key: "auto", icon: "approval-auto", label: "帮我批准", desc: "仅对检测到的风险操作请求批准", col: p.Emerald},
		{key: "full_access", icon: "approval-full", label: "完全访问权限", desc: "可不受限制地访问互联网和设备上的任何文件", col: p.Orange},
	}

	ui.Column(c.Key("mob-approval-mode-section")).WidthPercent(100).Gap(6).Children(func() {
		ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "会话权限").FontSize(12).FontWeight(650).TextColor(p.Muted).Grow(1).SingleLine()
			if readOnly {
				mobBadge(c, "只读会话", p.Muted, p.WellBg)
			} else if saving {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
					theme.LiveSpinner(c, p, 11)
					ui.Text(c, "切换中…").FontSize(11).FontWeight(600).TextColor(p.Orange).SingleLine()
				})
			} else if loading && curMode == "" {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
					theme.LiveSpinner(c, p, 11)
					ui.Text(c, "读取中…").FontSize(11).TextColor(p.Muted).SingleLine()
				})
			} else if errMsg != "" && curMode == "" {
				retryBtn := ui.Row(c.Key("mob-approval-retry")).
					Height(22).
					Padding(0, 8).
					Gap(4).
					Radius(99).
					Background(p.RedSoft).
					Border(1, p.Red.Alpha(0.4)).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label("重试读取审批模式")
				retryBtn.Children(func() {
					mobSVGIcon(c, "refresh", 10.5, p.Red)
					ui.Text(c, "读取失败 · 重试").FontSize(10.5).FontWeight(620).TextColor(p.Red).SingleLine()
				})
				if retryBtn.Clicked() {
					m.triggerHaptic()
					m.refreshMobileApprovalModeAsync(snap, true)
				}
			}
		})

		ui.Text(c, subtitle).FontSize(11.5).TextColor(p.Subtle).Wrap()

		ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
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

				row := ui.Row(c.Key("mob-approval-opt-"+opt.key)).
					WidthPercent(100).
					MinHeight(48).
					Padding(8, 11).
					Gap(9).
					AlignItems(ui.Center).
					Radius(12).
					Background(rowBg).
					Border(1, rowBorder).
					Cursor(ui.CursorPointer).
					Label(opt.label)
				if !disabled && !selected && (row.Hovered() || row.Pressed()) {
					row.Background(p.CardHover)
				}
				row.Children(func() {
					mobSkeuoIcon(c, opt.icon, opt.icon, 18, opt.col)
					ui.Column(c).Grow(1).MinWidth(0).Gap(1.5).Children(func() {
						titleCol := p.Ink
						if selected && isFull {
							titleCol = p.Orange
						} else if disabled {
							titleCol = p.Muted
						}
						ui.Text(c, opt.label).FontSize(13.5).FontWeight(650).TextColor(titleCol).SingleLine()
						ui.Text(c, opt.desc).FontSize(11).LineHeight(1.32).TextColor(p.Muted).Wrap()
					})
					if selected {
						checkCol := p.Emerald
						if isFull {
							checkCol = p.Orange
						} else if opt.key == "manual" {
							checkCol = p.Blue
						}
						mobSVGIcon(c, "check", 16, checkCol)
					}
				})
				if row.Clicked() && !disabled {
					m.applyMobileApprovalModeSelection(snap, opt.key)
				}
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
		m.Invalidate()
		return
	}

	m.mu.Lock()
	m.approvalModeKey = key
	m.approvalModeSaving = true
	m.approvalModeErr = ""
	m.approvalModeRev++
	m.mu.Unlock()
	m.Invalidate()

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
			m.Invalidate()
			return
		}
		m.pushToast("已切换为“"+fullLabel+"”模式", state.ToastSuccess)
		m.Invalidate()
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
	m.Invalidate()

	if m.client == nil || !snap.HasSession {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := m.client.SetSessionModel(ctx, sid, aid, provider, modelID); err != nil {
			m.pushToast("同步模型失败："+err.Error(), state.ToastError)
			m.Invalidate()
			return
		}
		if resolvedEffort != "" && !state.IsAntigravityProvider(provider) {
			_ = m.client.SetSessionReasoning(ctx, sid, aid, resolvedEffort)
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
	m.Invalidate()

	if m.client == nil || !snap.HasSession {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if activeGroup != nil && activeGroup.IsGrouped && modelID != "" {
			if _, err := m.client.SetSessionModel(ctx, sid, aid, provider, modelID); err != nil {
				m.pushToast("同步推理强度失败："+err.Error(), state.ToastError)
				m.Invalidate()
			}
			return
		}
		if err := m.client.SetSessionReasoning(ctx, sid, aid, norm); err != nil {
			m.pushToast("同步推理强度失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

func (m *MobileApp) renderAttachSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	// Pure iOS-native attachment action sheet (matching Safari/WKWebView <input type="file">):
	// Photos Library (PHPickerViewController) / Take Photo / Choose Files / Paste Clipboard Image + Cancel.
	actionRow := func(key, icon, title string, divider bool, onClick func()) {
		row := ui.Row(c.Key("mob-media-"+key)).
			WidthPercent(100).
			Height(52).
			Padding(0, 18).
			Gap(12).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(title)
		if divider {
			row.BorderWidth(0, 0, 1, 0).BorderColor(p.Border)
		}
		if row.Hovered() || row.Pressed() {
			row.Background(p.CardHover)
		}
		row.Children(func() {
			mobSVGIcon(c, icon, 19, p.Orange)
			ui.Text(c, title).FontSize(16).FontWeight(550).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine()
		})
		if row.Clicked() {
			m.attachSheetOpen = false
			m.triggerHaptic()
			if onClick != nil {
				onClick()
			}
			m.Invalidate()
		}
	}

	ui.Column(c).
		WidthPercent(100).
		Radius(14).
		Background(p.CardBg).
		Border(1, p.BorderStrong).
		Shadow(0, 8, 24, -4, ui.RGBA(0, 0, 0, 0.22)).
		Clip().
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

	cancelBtn := ui.Row(c.Key("mob-attach-sheet-close")).
		WidthPercent(100).
		Height(52).
		Radius(14).
		Background(p.CardBg).
		Border(1, p.BorderStrong).
		Justify(ui.Center).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label("取消")
	if cancelBtn.Hovered() || cancelBtn.Pressed() {
		cancelBtn.Background(p.CardHover)
	}
	cancelBtn.Children(func() {
		ui.Text(c, "取消").FontSize(16).FontWeight(700).TextColor(p.Orange).SingleLine()
	})
	if cancelBtn.Clicked() {
		m.attachSheetOpen = false
		m.triggerHaptic()
		m.Invalidate()
	}
}

// --- Shared Mobile Visual Helpers (prefixed mob* to avoid package collisions) ---

func mobSVGIcon(c *ui.Context, name string, size float32, col ui.Color) {
	if svg := theme.Icon(name); svg != nil {
		ui.Icon(c, svg).FontSize(size).TextColor(col).Shrink(0)
	}
}

func mobSkeuoIcon(c *ui.Context, skeuoName, fallbackSVG string, size float32, col ui.Color) {
	if bmp := theme.UIIconBitmap(skeuoName); bmp != nil {
		ui.Image(c, bmp).Size(size, size).Fit(ui.Contain).Shrink(0)
		return
	}
	mobSVGIcon(c, fallbackSVG, size*0.82, col)
}

func mobBadge(c *ui.Context, label string, fg, bg ui.Color) {
	ui.Box(c).Padding(2, 7).Radius(99).Background(bg).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(10.5).FontWeight(680).TextColor(fg).SingleLine()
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

func mobFormatContextUsage(p theme.Palette, u api.SessionUsage) (string, ui.Color) {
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
