package chat

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// streamRowModel is a stable pointer-keyed reactive handle for one row in ui.List.
// Keeping pointer identity stable across 60Hz streaming deltas prevents ui.List from
// remounting rows so markdown.Stream reveals tokens smoothly in place.
type streamRowModel struct {
	key        string
	kind       streamRowKind
	rowSig     *ui.Signal[*streamRow]
	textSig    *ui.Signal[string]
	doneSig    *ui.Signal[bool]
	userMDSig  *ui.Signal[string]
	metaDigest string
}

type streamLaneMode struct {
	sessionKey string
	mode       uint8 // 0 = empty, 1 = loading skeleton, 2 = virtual list
}

var chatFollowAnimation = &ui.Animation{
	Duration: 180 * time.Millisecond,
	Ease:     ui.EaseOut,
}

type streamRowKind uint8

const (
	rowLoadMore streamRowKind = iota
	rowUser
	rowAssistant
	rowProcessOnly
	rowApproval
	rowCompaction
	rowHandoff
	rowSystem
	rowPriorDivider
)

type streamRow struct {
	key                 string
	keyAny              any
	kind                streamRowKind
	msg                 api.Message
	steps               []state.ProcessStep
	timelineID          string
	approval            api.Approval
	dateDivider         string
	hasAssistantReplied bool
	isAgentAccepted     bool
	isLastUser          bool
	isFinalReply        bool
	showAuthorMark      bool
	inlineMeta          bool
	isLatest            bool
	continuedAsyncInput bool
	isPrior             bool
	priorTitle          string
	priorAgent          string
	priorAgentKind      string
	noosphereReceipt    *noosphereSyncReceipt
	parsed              *cachedParsedRow
	tlMeta              *cachedTimelineMeta
}

type cachedParsedRow struct {
	role         string
	text         string
	content      string
	errText      string
	createdAt    string
	workspace    string
	sessionID    string
	connectionID string
	atts         []api.Attachment

	uiKey     string
	attUIKey  string
	shortTime string
	parsed    parsedMessageBody

	// User-specific derived outputs
	userNeedsMD     bool
	userMDText      string
	userHasSafeImgs bool
	userIsReview    bool
	userHasContent  bool
	userCopyText    string

	// Assistant-specific derived outputs
	asstInlineImgs  []inlineImageRef
	asstSafeAttImgs []api.Attachment
	asstFileChips   []extractedFileRef
	asstCopyBody    string
}

func sameAttachments(a, b []api.Attachment) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Name != b[i].Name ||
			a[i].URL != b[i].URL ||
			a[i].SourcePath != b[i].SourcePath ||
			a[i].MediaType != b[i].MediaType ||
			a[i].Size != b[i].Size {
			return false
		}
	}
	return true
}

func (c *cachedParsedRow) matches(msg api.Message, sess api.Session) bool {
	return c != nil &&
		c.role == msg.Role &&
		c.text == msg.Text &&
		c.content == msg.Content &&
		c.errText == msg.Error &&
		c.createdAt == msg.CreatedAt &&
		c.workspace == sess.Workspace &&
		c.sessionID == sess.ID &&
		c.connectionID == sess.ConnectionID &&
		sameAttachments(c.atts, msg.Attachments)
}

func (v *View) resolveUserRowParsed(snap *viewSnapshot, row *streamRow) *cachedParsedRow {
	msg := row.msg
	if row.parsed.matches(msg, snap.Session) {
		return row.parsed
	}
	if v.parsedRowCache != nil && msg.ID != "" {
		if cached, ok := v.parsedRowCache[msg.ID]; ok && cached.matches(msg, snap.Session) {
			row.parsed = cached
			return cached
		}
	}
	parsed := parseUserMessageBody(msg, snap.Session)
	needsMD := parsed.CleanText != "" && userTextNeedsMarkdown(parsed.CleanText)
	var mdText string
	if needsMD {
		mdText = prettifyMarkdownFileLinks(parsed.CleanText)
	}
	isReview := strings.Contains(parsed.CleanText, "检查我未提交的更改") ||
		strings.Contains(parsed.CleanText, "审查我的更改") ||
		strings.HasPrefix(parsed.CleanText, "/review")
	hasSafeImgs := len(parsed.ExtractedImages) > 0
	if !hasSafeImgs {
		for _, a := range msg.Attachments {
			if a.IsImage() && (isSafeAttachmentURL(a.URL, a.MediaType) || strings.TrimSpace(a.SourcePath) != "") {
				hasSafeImgs = true
				break
			}
		}
	}
	hasContent := parsed.CleanText != "" ||
		hasSafeImgs ||
		len(parsed.ExtractedFiles) > 0 ||
		len(parsed.CodeComments) > 0 ||
		parsed.Quoted != nil ||
		len(parsed.SkillBadges) > 0
	copyText := parsed.CleanText
	if copyText == "" {
		copyText = parsed.OriginalText
	}
	entry := &cachedParsedRow{
		role:            msg.Role,
		text:            msg.Text,
		content:         msg.Content,
		errText:         msg.Error,
		createdAt:       msg.CreatedAt,
		workspace:       snap.Session.Workspace,
		sessionID:       snap.Session.ID,
		connectionID:    snap.Session.ConnectionID,
		atts:            msg.Attachments,
		uiKey:           "user-msg-" + msg.ID,
		attUIKey:        "uatt-" + msg.ID,
		shortTime:       formatShortTime(msg.CreatedAt),
		parsed:          parsed,
		userNeedsMD:     needsMD,
		userMDText:      mdText,
		userHasSafeImgs: hasSafeImgs,
		userIsReview:    isReview,
		userHasContent:  hasContent,
		userCopyText:    copyText,
	}
	if msg.ID != "" {
		if v.parsedRowCache == nil {
			v.parsedRowCache = make(map[string]*cachedParsedRow)
		} else if len(v.parsedRowCache) >= 512 {
			clear(v.parsedRowCache)
		}
		v.parsedRowCache[msg.ID] = entry
	}
	row.parsed = entry
	return entry
}

func (v *View) resolveAssistantRowParsed(snap *viewSnapshot, row *streamRow) *cachedParsedRow {
	msg := row.msg
	if row.parsed.matches(msg, snap.Session) {
		return row.parsed
	}
	if v.parsedRowCache != nil && msg.ID != "" {
		if cached, ok := v.parsedRowCache[msg.ID]; ok && cached.matches(msg, snap.Session) {
			row.parsed = cached
			return cached
		}
	}
	parsed := parseAssistantMessageBody(msg, snap.Session)

	var attachedNames map[string]bool
	if len(msg.Attachments) > 0 {
		attachedNames = make(map[string]bool, len(msg.Attachments))
		for _, a := range msg.Attachments {
			if a.Name != "" {
				attachedNames[strings.ToLower(strings.TrimSpace(a.Name))] = true
			}
		}
	}
	var allInlineImgs []inlineImageRef
	var seenInlineKey map[string]bool
	if len(parsed.ExtractedImages) > 0 {
		allInlineImgs = make([]inlineImageRef, 0, len(parsed.ExtractedImages))
		seenInlineKey = make(map[string]bool, len(parsed.ExtractedImages))
		for _, ref := range parsed.ExtractedImages {
			if !seenInlineKey[ref.CacheKey] {
				seenInlineKey[ref.CacheKey] = true
				allInlineImgs = append(allInlineImgs, ref)
			}
		}
	}
	for _, ref := range extractInlineImageRefs(parsed.CleanText, snap.Session.Workspace, snap.Session.ID, snap.Session.ConnectionID, attachedNames) {
		if seenInlineKey == nil {
			seenInlineKey = make(map[string]bool)
		}
		if !seenInlineKey[ref.CacheKey] {
			seenInlineKey[ref.CacheKey] = true
			allInlineImgs = append(allInlineImgs, ref)
		}
	}

	var safeAttImages []api.Attachment
	var fileChips []extractedFileRef
	var seenFileNames map[string]bool
	if len(msg.Attachments) > 0 || len(parsed.ExtractedFiles) > 0 {
		seenFileNames = make(map[string]bool, len(msg.Attachments)+len(parsed.ExtractedFiles))
		for _, a := range msg.Attachments {
			aCopy := a
			if a.IsImage() {
				if isSafeAttachmentURL(a.URL, a.MediaType) || strings.TrimSpace(a.SourcePath) != "" {
					safeAttImages = append(safeAttImages, aCopy)
				}
				continue
			}
			ln := strings.ToLower(strings.TrimSpace(a.Name))
			if ln != "" {
				seenFileNames[ln] = true
			}
			fileChips = append(fileChips, extractedFileRef{
				ID:         a.ID,
				Name:       a.Name,
				Path:       a.SourcePath,
				URL:        a.URL,
				MediaType:  a.MediaType,
				Size:       a.Size,
				Attachment: &aCopy,
			})
		}
		for _, ef := range parsed.ExtractedFiles {
			if !seenFileNames[strings.ToLower(strings.TrimSpace(ef.Name))] {
				seenFileNames[strings.ToLower(strings.TrimSpace(ef.Name))] = true
				fileChips = append(fileChips, ef)
			}
		}
	}

	copyBody := parsed.CleanText
	if copyBody == "" {
		copyBody = msg.EffectiveText()
	}

	entry := &cachedParsedRow{
		role:            msg.Role,
		text:            msg.Text,
		content:         msg.Content,
		errText:         msg.Error,
		createdAt:       msg.CreatedAt,
		workspace:       snap.Session.Workspace,
		sessionID:       snap.Session.ID,
		connectionID:    snap.Session.ConnectionID,
		atts:            msg.Attachments,
		uiKey:           "asst-msg-" + msg.ID,
		attUIKey:        "aatt-" + msg.ID,
		shortTime:       formatShortTime(msg.CreatedAt),
		parsed:          parsed,
		asstInlineImgs:  allInlineImgs,
		asstSafeAttImgs: safeAttImages,
		asstFileChips:   fileChips,
		asstCopyBody:    copyBody,
	}
	if msg.ID != "" {
		if v.parsedRowCache == nil {
			v.parsedRowCache = make(map[string]*cachedParsedRow)
		} else if len(v.parsedRowCache) >= 512 {
			clear(v.parsedRowCache)
		}
		v.parsedRowCache[msg.ID] = entry
	}
	row.parsed = entry
	return entry
}

func (v *View) shouldRenderQuickConfirmBar(snap *viewSnapshot, msgID, text string) bool {
	if !snap.HasSession || snap.Session.ControlState == "readonly" {
		return false
	}
	if !v.qcMemoValid || v.qcMemoMsgID != msgID || v.qcMemoText != text {
		tail := ExtractQuickConfirmTail(text, 200)
		tailRunes := utf8.RuneCountInString(tail)
		var kw *QuickConfirmSuggestion
		if tailRunes >= 3 {
			kw = DetectQuickConfirm(text)
		}
		v.qcMemoValid = true
		v.qcMemoMsgID = msgID
		v.qcMemoText = text
		v.qcMemoTail = tail
		v.qcMemoTailRunes = tailRunes
		v.qcMemoKW = kw
	}
	if v.qcMemoTailRunes < 3 {
		return false
	}
	if v.client == nil {
		return v.qcMemoKW != nil
	}
	v.qcMu.RLock()
	cached, hasCached := v.qcCache[v.qcMemoTail]
	inFlight := v.qcInFlight[v.qcMemoTail]
	unconfUntil := v.qcUnconfiguredUntil
	v.qcMu.RUnlock()
	if hasCached {
		if cached.Source == "decision_model" {
			return cached.NeedsConfirm
		}
		return v.qcMemoKW != nil
	}
	if time.Now().Before(unconfUntil) || inFlight {
		return v.qcMemoKW != nil
	}
	// First encounter with an online client: let renderQuickConfirmBar launch the async probe once.
	return true
}

func formatMessageDateDivider(iso string) string {
	t, ok := parseISO(iso)
	if !ok || t.Year() <= 1971 {
		return ""
	}
	return t.Local().Format("2006/01/02")
}

// buildStreamRows mirrors frontend/src/features/chat/Transcript.tsx 1:1:
// normalizes legacy message kinds, filters empty echoes, groups consecutive
// thinking/tool steps into activity packs, computes date dividers, delivery
// ticks, author-mark visibility, final-reply metadata, Noosphere sync receipts,
// compaction dividers, handoff cards, and pending approvals (cached per store version).
func (v *View) buildStreamRows(snap *viewSnapshot) []streamRow {
	if v.rowsVersion == snap.Version && v.rowsSessionKey == snap.SessionKey && v.cachedRows != nil {
		return v.cachedRows
	}

	rows := make([]streamRow, 0, len(snap.Messages)+len(snap.Approvals)+2)

	// Task #16: In 识海会话页 (ChatHomeActive), prepend archived prior-session segments
	// above a crisp hairline divider so "+ 新对话" preserves prior history in-page.
	if snap.ChatHomeActive && len(snap.NoospherePrior) > 0 {
		for segIdx, seg := range snap.NoospherePrior {
			segPrefix := seg.SessionID
			if strings.TrimSpace(segPrefix) == "" {
				segPrefix = fmt.Sprintf("seg-%d", segIdx)
			}
			var segRowsBefore = len(rows)
			var segSteps []state.ProcessStep
			var segPrev *api.Message
			for mi, raw := range seg.Messages {
				m := normalizeMessagePresentation(raw)
				if !isCompactionMessage(m) && !isHandoffMessage(m) && !hasVisibleMessageContent(m) {
					continue
				}
				rawID := strings.TrimSpace(m.ID)
				if rawID == "" {
					rawID = fmt.Sprintf("m%d", mi)
				}
				m.ID = "prior-" + segPrefix + "-" + rawID
				if isCompactionMessage(m) || isHandoffMessage(m) {
					continue
				}
				if isMessageActivity(m) || (m.Role == "assistant" && strings.TrimSpace(m.EffectiveText()) == "" && len(m.Attachments) == 0 && len(m.Questions) == 0 && strings.TrimSpace(m.Error) == "") {
					if m.Role == "assistant" && m.Kind != "thinking" && m.Kind != "reasoning" && m.Kind != "tool" && len(m.Tool) == 0 {
						if strings.TrimSpace(m.Thinking) != "" || strings.TrimSpace(m.Reasoning) != "" {
							cm := m
							cm.Kind = "thinking"
							segSteps = append(segSteps, messageToProcessStep(cm, false))
						}
					} else {
						segSteps = append(segSteps, messageToProcessStep(m, false))
					}
					mc := m
					segPrev = &mc
					continue
				}
				if m.Role == "user" {
					if len(segSteps) > 0 {
						tid := "tl-" + segSteps[0].ID + "-prior"
						rows = append(rows, streamRow{
							key:        tid,
							kind:       rowProcessOnly,
							steps:      segSteps,
							timelineID: tid,
							isPrior:    true,
						})
						segSteps = nil
					}
					rows = append(rows, streamRow{
						key:                 "prior-" + segPrefix + "-" + rawID,
						kind:                rowUser,
						msg:                 m,
						hasAssistantReplied: true,
						isAgentAccepted:     true,
						isPrior:             true,
					})
					mc := m
					segPrev = &mc
					continue
				}
				if m.Role == "system" {
					rows = append(rows, streamRow{
						key:     "prior-sys-" + segPrefix + "-" + rawID,
						kind:    rowSystem,
						msg:     m,
						isPrior: true,
					})
					mc := m
					segPrev = &mc
					continue
				}
				// Prior assistant message
				if strings.TrimSpace(m.Thinking) != "" || strings.TrimSpace(m.Reasoning) != "" {
					cm := m
					cm.ID = m.ID + "-thinking"
					cm.Kind = "thinking"
					segSteps = append(segSteps, messageToProcessStep(cm, false))
				}
				var attached []state.ProcessStep
				var tid string
				if len(segSteps) > 0 {
					tid = "tl-" + m.ID
					attached = segSteps
					segSteps = nil
				}
				showAuthor := segPrev == nil || segPrev.Role == "user"
				rows = append(rows, streamRow{
					key:            "prior-" + segPrefix + "-" + rawID,
					kind:           rowAssistant,
					msg:            m,
					steps:          attached,
					timelineID:     tid,
					isFinalReply:   true,
					showAuthorMark: showAuthor,
					isPrior:        true,
					priorAgentKind: seg.AgentKind,
				})
				mc := m
				segPrev = &mc
			}
			if len(segSteps) > 0 {
				tid := "tl-" + segSteps[0].ID + "-prior-tail"
				rows = append(rows, streamRow{
					key:        tid,
					kind:       rowProcessOnly,
					steps:      segSteps,
					timelineID: tid,
					isPrior:    true,
				})
			}
			if len(rows) > segRowsBefore {
				rows = append(rows, streamRow{
					key:        "prior-divider-" + segPrefix,
					kind:       rowPriorDivider,
					isPrior:    true,
					priorTitle: strings.TrimSpace(seg.Title),
					priorAgent: strings.TrimSpace(seg.AgentName),
				})
			}
		}
	}

	if snap.NextCursor != "" {
		rows = append(rows, streamRow{
			key:  "load-more::" + snap.NextCursor,
			kind: rowLoadMore,
		})
	}

	// Normalize & filter empty messages (Transcript.tsx line 1075).
	visible := make([]api.Message, 0, len(snap.Messages))
	for _, raw := range snap.Messages {
		m := normalizeMessagePresentation(raw)
		if isCompactionMessage(m) || isHandoffMessage(m) || hasVisibleMessageContent(m) {
			visible = append(visible, m)
		}
	}

	n := len(visible)
	sessionRunning := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"

	isAct := func(m api.Message) bool {
		if isCompactionMessage(m) || isHandoffMessage(m) {
			return false
		}
		if isMessageActivity(m) {
			return true
		}
		// Empty assistant placeholders with thinking/reasoning fold into activity pack.
		if m.Role == "assistant" && strings.TrimSpace(m.EffectiveText()) == "" && len(m.Attachments) == 0 && len(m.Questions) == 0 && strings.TrimSpace(m.Error) == "" {
			return true
		}
		return false
	}

	// Precompute O(N) suffix flags matching Transcript.tsx lines 1114-1144.
	hasLaterNonUser := make([]bool, n)
	hasLaterUser := make([]bool, n)
	hasLaterAssistantInTurn := make([]bool, n)
	hasLaterNativeUser := make([]bool, n)
	lastUserIdx := -1
	lastVisibleAssistantIdx := -1

	seenNonUser := false
	seenUser := false
	seenAssistantBeforeNextUser := false
	seenNativeUser := false
	for i := n - 1; i >= 0; i-- {
		hasLaterNonUser[i] = seenNonUser
		hasLaterUser[i] = seenUser
		hasLaterAssistantInTurn[i] = seenAssistantBeforeNextUser
		hasLaterNativeUser[i] = seenNativeUser

		m := visible[i]
		if m.Role == "user" {
			seenAssistantBeforeNextUser = false
			if m.Kind == "" || m.Kind == "message" {
				seenUser = true
				if lastUserIdx < 0 {
					lastUserIdx = i
				}
				if !strings.HasPrefix(m.ID, "optimistic-") && (strings.TrimSpace(m.EffectiveText()) != "" || len(m.Attachments) > 0) {
					seenNativeUser = true
				}
			}
		} else {
			seenNonUser = true
			if m.Role == "assistant" && !isAct(m) && !isCompactionMessage(m) && !isHandoffMessage(m) {
				seenAssistantBeforeNextUser = true
				if lastVisibleAssistantIdx < 0 {
					lastVisibleAssistantIdx = i
				}
			}
		}
	}

	todayDate := time.Now().Local().Format("2006/01/02")
	var prevMsgDate string
	var prevVisible *api.Message
	var pendingSteps []state.ProcessStep
	var turnToolMsgs []api.Message
	coveredStepIDs := make(map[string]bool)

	flushStepsOnly := func(suffix string) {
		if len(pendingSteps) == 0 {
			return
		}
		tid := "tl-" + pendingSteps[0].ID + "-" + suffix
		rows = append(rows, streamRow{
			key:        tid,
			kind:       rowProcessOnly,
			steps:      pendingSteps,
			timelineID: tid,
		})
		pendingSteps = nil
	}

	computeDateDivider := func(m api.Message) string {
		curDate := formatMessageDateDivider(m.CreatedAt)
		if curDate == "" {
			return ""
		}
		show := curDate != prevMsgDate && (prevMsgDate != "" || curDate != todayDate)
		prevMsgDate = curDate
		if show {
			return curDate
		}
		return ""
	}

	for i := 0; i < n; i++ {
		m := visible[i]
		inLiveTail := sessionRunning && i > lastUserIdx && i > lastVisibleAssistantIdx

		if isCompactionMessage(m) {
			flushStepsOnly("pre-compact-" + m.ID)
			rows = append(rows, streamRow{
				key:  "compact-" + m.ID,
				kind: rowCompaction,
				msg:  m,
			})
			prevVisible = &visible[i]
			continue
		}

		if isHandoffMessage(m) {
			flushStepsOnly("pre-handoff-" + m.ID)
			rows = append(rows, streamRow{
				key:  "handoff-" + m.ID,
				kind: rowHandoff,
				msg:  m,
			})
			prevVisible = &visible[i]
			continue
		}

		if isAct(m) {
			if m.Role == "assistant" && m.Kind != "thinking" && m.Kind != "reasoning" && m.Kind != "tool" && len(m.Tool) == 0 {
				if strings.TrimSpace(m.Thinking) != "" || strings.TrimSpace(m.Reasoning) != "" {
					cm := m
					cm.Kind = "thinking"
					step := messageToProcessStep(cm, inLiveTail)
					pendingSteps = append(pendingSteps, step)
					coveredStepIDs[step.ID] = true
				}
				prevVisible = &visible[i]
				continue
			}
			step := messageToProcessStep(m, inLiveTail)
			pendingSteps = append(pendingSteps, step)
			coveredStepIDs[step.ID] = true
			if m.Role == "tool" || m.Kind == "tool" {
				turnToolMsgs = append(turnToolMsgs, m)
			}
			prevVisible = &visible[i]
			continue
		}

		if m.Role == "user" {
			flushStepsOnly("pre-" + m.ID)
			turnToolMsgs = nil
			replied := hasLaterNonUser[i]
			accepted := replied || (m.CommandID != "" && snap.AcceptedCmdIDs[m.CommandID])
			rows = append(rows, streamRow{
				key:                 "msg-" + m.ID,
				kind:                rowUser,
				msg:                 m,
				dateDivider:         computeDateDivider(m),
				hasAssistantReplied: replied,
				isAgentAccepted:     accepted,
				isLastUser:          i == lastUserIdx,
				isLatest:            i == n-1,
			})
			prevVisible = &visible[i]
			continue
		}

		if m.Role == "system" {
			flushStepsOnly("pre-sys-" + m.ID)
			rows = append(rows, streamRow{
				key:         "sys-" + m.ID,
				kind:        rowSystem,
				msg:         m,
				dateDivider: computeDateDivider(m),
				isLatest:    i == n-1,
			})
			prevVisible = &visible[i]
			continue
		}

		// Assistant message with visible content.
		if m.Role == "assistant" && (strings.TrimSpace(m.Thinking) != "" || strings.TrimSpace(m.Reasoning) != "") {
			cm := m
			cm.ID = m.ID + "-thinking"
			cm.Kind = "thinking"
			pendingSteps = append(pendingSteps, messageToProcessStep(cm, false))
		}
		tid := ""
		var attached []state.ProcessStep
		if len(pendingSteps) > 0 {
			tid = "tl-" + m.ID
			attached = pendingSteps
			pendingSteps = nil
		}

		isFinal := m.Role == "assistant" && !hasLaterAssistantInTurn[i] && !(sessionRunning && !hasLaterUser[i])
		// Match Transcript.tsx line 1218 1:1: show author mark only on final reply or
		// immediately after user / first message (never redundantly on mid-turn commentary!).
		showAuthor := m.Role == "assistant" && (isFinal || prevVisible == nil || prevVisible.Role == "user")
		inlineMeta := m.Role == "assistant" && !isFinal

		var receipt *noosphereSyncReceipt
		if isFinal && len(turnToolMsgs) > 0 {
			receipt = extractNoosphereSyncReceipt(turnToolMsgs)
			turnToolMsgs = nil
		}

		rows = append(rows, streamRow{
			key:                 "msg-" + m.ID,
			kind:                rowAssistant,
			msg:                 m,
			steps:               attached,
			timelineID:          tid,
			dateDivider:         computeDateDivider(m),
			isFinalReply:        isFinal,
			showAuthorMark:      showAuthor,
			inlineMeta:          inlineMeta,
			isLatest:            i == n-1,
			continuedAsyncInput: m.Delivery == "async" && len(m.Questions) > 0 && hasLaterNativeUser[i],
			noosphereReceipt:    receipt,
		})
		prevVisible = &visible[i]
	}

	// Only attach genuinely active live tasks at the bottom when the session is actively running.
	if sessionRunning {
		for _, st := range snap.ProcessSteps {
			if !coveredStepIDs[st.ID] && (st.Status == "running" || st.Status == "waiting_approval") {
				pendingSteps = append(pendingSteps, st)
				coveredStepIDs[st.ID] = true
			}
		}
	}
	flushStepsOnly("tail")

	// Inline pending approval cards.
	for _, ap := range snap.Approvals {
		rows = append(rows, streamRow{
			key:      "ap-" + ap.ID,
			kind:     rowApproval,
			approval: ap,
		})
	}

	// Pre-box row keys once per store version so ui.List's Key(i) callback allocates 0 bytes/frame.
	for i := range rows {
		rows[i].keyAny = rows[i].key
	}

	v.rowsVersion = snap.Version
	v.rowsSessionKey = snap.SessionKey
	v.cachedRows = rows
	return rows
}

func messageToProcessStep(m api.Message, allowRunning bool) state.ProcessStep {
	step := state.ProcessStep{
		ID:          m.ID,
		Kind:        m.Kind,
		StartedAt:   m.CreatedAt,
		CompletedAt: m.CompletedAt,
	}
	if step.Kind == "" {
		step.Kind = "tool"
	}
	if step.Kind == "thinking" || step.Kind == "reasoning" {
		step.Kind = "thinking"
		step.Detail = strings.TrimSpace(m.Thinking)
		if step.Detail == "" {
			step.Detail = strings.TrimSpace(m.Reasoning)
		}
		if step.Detail == "" {
			step.Detail = strings.TrimSpace(m.EffectiveText())
		}
		if headline := cleanThinkingHeadline(step.Detail); headline != "" {
			step.Title = truncateRunesEllipsis(headline, 72)
		} else {
			step.Title = "思考过程"
		}
		if m.CompletedAt != "" {
			step.Status = "completed"
		} else if allowRunning {
			step.Status = "running"
		} else {
			step.Status = "recorded"
		}
		return step
	}
	var rawToolStatus string
	if m.Tool != nil {
		rawToolStatus, _ = m.Tool["status"].(string)
	}
	step.Title, step.Command, step.ToolName = describeToolForStep(m)
	step.ToolPayload = extractToolPayloadMap(m.Tool)
	step.ImagePath, step.ImageQuestion = extractToolImageInfo(m)
	step.Detail = strings.TrimSpace(m.EffectiveText())
	if step.Detail == "" && m.Tool != nil {
		if out, ok := m.Tool["output"].(string); ok {
			step.Detail = strings.TrimSpace(out)
		}
	}
	// Match frontend/src/features/chat/toolPresentation.tsx activityState() 1:1:
	// historical steps without completed_at are "recorded" (never falsely "running").
	switch strings.ToLower(strings.TrimSpace(rawToolStatus)) {
	case "failed", "error":
		step.Status = "failed"
	case "running", "in_progress":
		if allowRunning {
			step.Status = "running"
		} else {
			step.Status = "recorded"
		}
	case "completed", "succeeded":
		step.Status = "completed"
	default:
		switch {
		case m.Error != "":
			step.Status = "failed"
		case m.CompletedAt != "":
			step.Status = "completed"
		default:
			step.Status = "recorded"
		}
	}
	return step
}

func streamRowMetaDigest(snap *viewSnapshot, row *streamRow, parsed *cachedParsedRow, isStreaming bool) string {
	var b strings.Builder
	b.Grow(96)
	b.WriteString(strconv.Itoa(int(row.kind)))
	b.WriteByte('|')
	b.WriteString(row.dateDivider)
	b.WriteByte('|')
	b.WriteString(row.timelineID)
	b.WriteByte('|')
	b.WriteString(strconv.Itoa(len(row.steps)))
	for _, st := range row.steps {
		b.WriteByte(',')
		b.WriteString(st.ID)
		b.WriteByte(':')
		b.WriteString(st.Status)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(len(st.Detail)))
	}
	b.WriteByte('|')
	b.WriteString(row.msg.ID)
	b.WriteByte('|')
	b.WriteString(row.msg.Model)
	b.WriteByte('|')
	b.WriteString(row.msg.Error)
	b.WriteByte('|')
	b.WriteString(row.msg.Delivery)
	b.WriteByte('|')
	b.WriteString(strconv.Itoa(len(row.msg.Questions)))
	b.WriteByte('|')
	b.WriteString(strconv.Itoa(len(row.msg.Attachments)))
	b.WriteByte('|')
	b.WriteString(row.approval.ID)
	b.WriteByte(':')
	b.WriteString(row.approval.State)
	b.WriteByte('|')
	if isStreaming {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	if row.hasAssistantReplied {
		b.WriteByte('r')
	}
	if row.isAgentAccepted {
		b.WriteByte('a')
	}
	if row.isLastUser {
		b.WriteByte('u')
	}
	if row.isFinalReply {
		b.WriteByte('f')
	}
	if row.showAuthorMark {
		b.WriteByte('m')
	}
	if row.inlineMeta {
		b.WriteByte('i')
	}
	if row.isLatest {
		b.WriteByte('l')
	}
	if row.continuedAsyncInput {
		b.WriteByte('c')
	}
	if row.noosphereReceipt != nil {
		b.WriteByte('n')
	}
	if parsed != nil {
		b.WriteByte('|')
		b.WriteString(strconv.Itoa(len(parsed.asstInlineImgs)))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(len(parsed.asstSafeAttImgs)))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(len(parsed.asstFileChips)))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(len(parsed.parsed.CodeComments)))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(len(parsed.parsed.Visualizations)))
		if parsed.parsed.IsInterrupted {
			b.WriteByte('I')
		}
		if parsed.parsed.IsModelNotice {
			b.WriteByte('M')
		}
		if parsed.parsed.IsCompaction {
			b.WriteByte('C')
		}
		if parsed.userNeedsMD {
			b.WriteByte('U')
		}
		if parsed.parsed.IsLongFoldable {
			b.WriteByte('L')
		}
	}
	if !isStreaming && row.kind == rowAssistant {
		b.WriteByte('|')
		b.WriteString(strconv.Itoa(len(row.msg.Text)))
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(len(row.msg.Content)))
	}
	if row.kind == rowUser || row.kind == rowCompaction || row.kind == rowHandoff || row.kind == rowSystem {
		b.WriteByte('|')
		b.WriteString(row.msg.Text)
		b.WriteByte('|')
		b.WriteString(row.msg.Content)
	}
	if row.kind == rowLoadMore {
		b.WriteByte('|')
		b.WriteString(snap.NextCursor)
	}
	return b.String()
}

// syncStreamRowModels updates keyed reactive row models in place so ui.List never
// remounts existing rows during 60Hz message.delta streaming.
func (v *View) syncStreamRowModels(snap *viewSnapshot, rows []streamRow) {
	if v.rowModels == nil {
		v.rowModels = make(map[string]*streamRowModel, len(rows))
	}
	models := make([]*streamRowModel, 0, len(rows))
	alive := make(map[string]bool, len(rows))

	for i := range rows {
		r := rows[i]
		alive[r.key] = true
		m, exists := v.rowModels[r.key]
		if !exists || m.kind != r.kind {
			rCopy := r
			isStreaming := r.kind == rowAssistant && snap.StreamingIDs[r.msg.ID]
			var asstText, userMD string
			var cached *cachedParsedRow
			if r.kind == rowAssistant {
				cached = v.resolveAssistantRowParsed(snap, &rCopy)
				asstText = cached.parsed.CleanText
			} else if r.kind == rowUser {
				cached = v.resolveUserRowParsed(snap, &rCopy)
				userMD = cached.userMDText
			}
			m = &streamRowModel{
				key:        r.key,
				kind:       r.kind,
				rowSig:     ui.NewSignalFunc(&rCopy, func(a, b *streamRow) bool { return false }).OwnedWrite(),
				textSig:    ui.NewSignal(asstText).OwnedWrite(),
				doneSig:    ui.NewSignal(!isStreaming).OwnedWrite(),
				userMDSig:  ui.NewSignal(userMD).OwnedWrite(),
				metaDigest: streamRowMetaDigest(snap, &rCopy, cached, isStreaming),
			}
			v.rowModels[r.key] = m
		} else {
			rCopy := r
			isStreaming := r.kind == rowAssistant && snap.StreamingIDs[r.msg.ID]
			var cached *cachedParsedRow
			if r.kind == rowAssistant {
				cached = v.resolveAssistantRowParsed(snap, &rCopy)
				m.textSig.Set(cached.parsed.CleanText)
				m.doneSig.Set(!isStreaming)
			} else if r.kind == rowUser {
				cached = v.resolveUserRowParsed(snap, &rCopy)
				m.userMDSig.Set(cached.userMDText)
			}
			digest := streamRowMetaDigest(snap, &rCopy, cached, isStreaming)
			if digest != m.metaDigest {
				m.metaDigest = digest
				m.rowSig.Set(&rCopy)
			}
		}
		models = append(models, m)
	}

	if len(v.rowModels) > len(alive)+32 {
		for k := range v.rowModels {
			if !alive[k] {
				delete(v.rowModels, k)
			}
		}
	}
	v.streamRowsSig.Set(models)
}

func (v *View) isStreamAtEnd(list *ui.ListElement[*streamRowModel, string]) bool {
	if list != nil && list.Valid() && list.AtEnd() {
		return true
	}
	if v.listScrollState == nil {
		return true
	}
	maxY := v.listScrollState.MaxY()
	y := v.listScrollState.Y()
	if maxY <= 1 {
		return true
	}
	return v.listScrollToEndPend || y >= maxY-2
}

func (v *View) renderStreamLane(c *ui.Context) {
	// 1. Sticky in-session search bar (Ctrl+F / TranscriptFindBar, CHAT-P1-18)
	v.renderTranscriptFindBarHost(c)

	// 2. Centered top status banners above transcript: SessionRuntimeBar, SessionWorktreeBanner,
	//    and lazy HandoffSummaryCard (CHAT-P1-20 & CHAT-P1-21)
	ui.Dynamic(func() {
		_ = v.store.ActiveSessionSig().Get()
		_ = v.store.SessionsSig().Get()
		_ = v.store.TasksSig().Get()
		_ = v.store.MessagesSig().Get()
		_ = v.store.SidecarSig().Get()
		_ = v.store.SidebarSig().Get()
		_ = v.store.NoosphereSig().Get()
		dark := v.store.DarkSig().Get()
		v.streamRev.Track()
		v.localRev.Track()
		snap := v.snapshotPtr()
		if !snap.HasSession || snap.ChatHomeActive {
			return
		}
		lay := v.layoutMetrics(c, snap)
		p := theme.For(dark)
		padLeft := lay.StreamGutter/2 + lay.OptPadLeft
		padRight := lay.StreamGutter/2 + lay.StreamPadRight
		ui.Row().Key("chat-stream-top-banners").
			Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Padding(4, padRight, 0, padLeft), style.NoShrink(true)).
			Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.MaxWidth(theme.MaxReadingWidth), style.Gap(6)).Children(func() {
					v.renderSessionRuntimeBar(p, snap)
					v.renderSessionWorktreeBanner(p, snap)
					v.renderTopHandoffSummaryBanner(p, snap)
				})
			})
	})

	streamHost := ui.Box().Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0), style.Overflow(style.Clip))
	streamHost.Children(func() {
		modeMemo := ui.NewMemo(func() streamLaneMode {
			sessKey := v.store.ActiveSessionKeySig().Get()
			_ = v.store.MessagesSig().Get()
			_ = v.store.ActiveSessionSig().Get()
			_ = v.store.ConnectionSig().Get()
			models := v.streamRowsSig.Get()
			if len(models) > 0 {
				return streamLaneMode{sessionKey: sessKey, mode: 2}
			}
			snap := v.snapshotPtr()
			isLoadingInitial := snap.MessagesLoading ||
				(snap.HasSession && !snap.MessagesLoaded && v.client != nil) ||
				(!snap.HasSession && !snap.Connected && v.client != nil)
			if isLoadingInitial {
				return streamLaneMode{sessionKey: sessKey, mode: 1}
			}
			return streamLaneMode{sessionKey: sessKey, mode: 0}
		})

		ui.DynamicOn(modeMemo.Get, func(m streamLaneMode) {
			switch m.mode {
			case 1:
				ui.Dynamic(func() {
					_ = v.store.ActiveSessionSig().Get()
					_ = v.store.ConnectionSig().Get()
					_ = v.store.SidecarSig().Get()
					_ = v.store.SidebarSig().Get()
					_ = v.store.DarkSig().Get()
					snap := v.snapshotPtr()
					lay := v.layoutMetrics(c, snap)
					p := theme.For(snap.Dark)
					v.renderLoadingSkeleton(p, snap, lay.StreamReadingW, lay.StreamGutter/2+lay.OptPadLeft, lay.StreamGutter/2+lay.StreamPadRight)
				})
			case 0:
				ui.Dynamic(func() {
					_ = v.store.ActiveSessionSig().Get()
					_ = v.store.SidecarSig().Get()
					_ = v.store.SidebarSig().Get()
					_ = v.store.DarkSig().Get()
					snap := v.snapshotPtr()
					lay := v.layoutMetrics(c, snap)
					p := theme.For(snap.Dark)
					v.renderEmptyState(p, snap, lay.StreamReadingW, lay.StreamGutter/2+lay.OptPadLeft, lay.StreamGutter/2+lay.StreamPadRight)
				})
			default:
				v.renderStreamList(c, m.sessionKey)
			}
		})
	})
}

func (v *View) renderStreamList(c *ui.Context, sessionKey string) {
	v.streamPaginationCheckedKey = sessionKey

	// Virtualized message list with FollowEnd + smooth EaseOut glide + ShareSelection CopyData.
	list := ui.List(v.streamRowsSig, func(rm *streamRowModel) string { return rm.key }, func(rm *streamRowModel, r ui.ListRow) {
		v.renderStreamRowModel(c, rm, r)
	}).
		FollowEnd().
		FollowAnimation(*chatFollowAnimation).
		KeepOffset(false).
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16, 0, 24, 0), style.Gap(18))

	list.TrackScroll(v.listScrollState)
	list.Selectable().CopyData(markdown.CopyData)
	v.listEl = list

	// Auto-load older messages when the user scrolls near the top after initial layout.
	type paginationProbe struct {
		y      float32
		maxY   float32
		listH  float32
		rowCnt int
	}
	ui.Watch(func() paginationProbe {
		sz := list.Size().Get()
		var y, maxY float32
		if v.listScrollState != nil {
			y = v.listScrollState.Y()
			maxY = v.listScrollState.MaxY()
		}
		return paginationProbe{
			y:      y,
			maxY:   maxY,
			listH:  sz.Height,
			rowCnt: len(v.streamRowsSig.Get()),
		}
	}, func(p, _ paginationProbe) {
		// Wait until ui.List has completed its initial layout pass so FollowEnd can settle first.
		if p.listH <= 1 || p.rowCnt == 0 {
			return
		}
		first, last := list.Visible()
		if last <= first {
			return
		}
		snap := v.snapshotPtr()
		if snap.NextCursor == "" || v.streamPaginationCheckedKey != snap.SessionKey {
			return
		}
		fitsViewport := p.maxY <= 1 && first == 0
		scrolledNearTop := p.maxY > 1 && p.y <= 40 && first <= 1 && !v.isStreamAtEnd(list)
		if fitsViewport || scrolledNearTop {
			v.metaMu.RLock()
			loading := v.loadingOlder
			lastCur := v.loadingOlderCursor
			v.metaMu.RUnlock()
			if !loading && lastCur != snap.NextCursor {
				v.loadOlderMessages(snap)
			}
		}
	})

	// Floating "↓ 回到底部" capsule when user scrolls away from bottom.
	ui.Show(func() bool {
		return !v.isStreamAtEnd(list)
	}, func() {
		ui.Dynamic(func() {
			_ = v.store.DarkSig().Get()
			_ = v.store.SidecarSig().Get()
			_ = v.store.SidebarSig().Get()
			snap := v.snapshotPtr()
			lay := v.layoutMetrics(c, snap)
			p := theme.For(snap.Dark)
			padLeft := lay.StreamGutter/2 + lay.OptPadLeft
			padRight := lay.StreamGutter/2 + lay.StreamPadRight
			ui.Row().
				Style(style.Position(style.Absolute), style.Left(padLeft), style.Right(padRight), style.Bottom(12), style.Justify(style.Center)).
				PassThrough(true).
				Children(func() {
					pill := ui.Row().
						Style(
							style.Height(32),
							style.Padding(0, 13),
							style.Gap(6),
							style.Align(style.Center),
							style.Radius(99),
							style.Background(p.CardBg),
							style.BorderWidth(1),
							style.BorderColor(p.BorderStrong),
							style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: style.RGBA(0, 0, 0, 0.16)}),
							style.Hover(style.Background(p.CardHover)),
							style.Cursor(style.CursorPointer),
						).
						Cache()
					pill.Children(func() {
						svgIcon("arrow-down", 14, p.Orange)
						ui.Text("回到底部").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
					})
					pill.OnClick(func() {
						v.listScrollToEndPend = true
						list.ScrollToEnd()
						v.streamRev.Bump()
					})
				})
		})
	})

	// Right-side message quick-jump rail ("星轨时间轴", 1:1 TurnMinimap.tsx).
	v.renderTurnMinimapHost(c, list)
}

func (v *View) renderStreamRowModel(c *ui.Context, rm *streamRowModel, _ ui.ListRow) {
	ui.Row().
		Style(
			style.Width(style.Percent(100)),
			style.Justify(style.Center),
			style.Dynamic(func() style.Attr {
				_ = v.store.SidecarSig().Get()
				_ = v.store.SidebarSig().Get()
				_ = v.store.CollabSig().Get()
				v.changesRev.Track()
				lay := v.layoutMetrics(c, v.snapshotPtr())
				return style.Padding(0, lay.StreamGutter/2+lay.StreamPadRight, 0, lay.StreamGutter/2+lay.OptPadLeft)
			}),
		).
		Children(func() {
			col := ui.Column().Style(style.Width(style.Percent(100)), style.MaxWidth(theme.MaxReadingWidth))
			if !v.readingColEl.Valid() {
				col.Ref(&v.readingColEl)
			}
			col.Children(func() {
				// Optional date divider
				ui.Dynamic(func() {
					row := rm.rowSig.Get()
					if row == nil || row.dateDivider == "" {
						return
					}
					p := theme.For(v.store.DarkSig().Get())
					v.renderDateDivider(p, row.dateDivider)
				})

				// Optional TranscriptFindBar match highlight pill & matched snippet (CHAT-P1-18)
				ui.Dynamic(func() {
					_ = v.findQuerySig.Get()
					v.streamRev.Track()
					if !v.findOpen {
						return
					}
					snap := v.snapshotPtr()
					cnt, isActive, ord, snippet := v.rowFindHighlightInfo(snap, rm.key)
					if cnt == 0 {
						return
					}
					p := theme.For(snap.Dark)
					bg := p.AmberSoft
					bd := p.Amber.Alpha(0.55)
					fg := p.Amber
					badge := fmt.Sprintf("搜索命中 %d 处", cnt)
					if isActive {
						bg = p.OrangeSoft
						bd = p.Orange
						fg = p.Orange
						badge = fmt.Sprintf("当前命中 #%d", ord)
					}
					ui.Row().Key("find-hit-bar-"+rm.key).
						Style(style.Width(style.Percent(100)), style.Padding(4, 9), style.Margin(0, 0, 4, 0), style.Gap(7), style.Align(style.Center), style.Radius(7), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd)).
						Children(func() {
							svgIcon("search", 11.5, fg)
							ui.Text(badge).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(fg), style.SingleLine(true), style.NoShrink(true))
							if snippet != "" {
								ui.Text(snippet).Style(style.FontSize(11), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							}
						})
				})

				switch rm.kind {
				case rowAssistant:
					v.renderAssistantTurnModel(c, rm)
				case rowUser:
					v.renderUserMessageModel(c, rm)
				default:
					ui.Dynamic(func() {
						row := rm.rowSig.Get()
						if row == nil {
							return
						}
						_ = v.store.DarkSig().Get()
						_ = v.store.ApprovalsSig().Get()
						v.streamRev.Track()
						v.localRev.Track()
						snap := v.snapshotPtr()
						p := theme.For(snap.Dark)
						switch row.kind {
						case rowLoadMore:
							v.renderLoadMoreRow(p, snap)
						case rowProcessOnly:
							v.renderProcessTimeline(p, snap, row.timelineID, row.steps, &row.tlMeta)
						case rowApproval:
							v.renderApprovalCard(p, snap, row.approval)
						case rowCompaction:
							v.renderCompactionDivider(p, row.msg)
						case rowHandoff:
							v.renderHandoffSummaryCard(p, row.msg)
						case rowSystem:
							v.renderSystemNoticeRow(p, row.msg)
						case rowPriorDivider:
							v.renderNoospherePriorDivider(p, row.priorTitle, row.priorAgent)
						}
					})
				}
			})
		})
}

func (v *View) renderLoadMoreRow(p theme.Palette, snap *viewSnapshot) {
	v.metaMu.RLock()
	loading := v.loadingOlder
	v.metaMu.RUnlock()
	ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Padding(4, 0)).Children(func() {
		btn := theme.Keycap(p, false, 28, func() {
			if loading {
				theme.LiveSpinner(p, 12)
				ui.Text("正在加载更早消息…").Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true))
			} else {
				svgIcon("chevron-up", 13, p.Muted)
				ui.Text("加载更早消息").Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true))
			}
		})
		btn.OnClick(func() {
			if loading {
				return
			}
			v.metaMu.Lock()
			v.loadingOlderCursor = ""
			v.metaMu.Unlock()
			v.loadOlderMessages(snap)
			v.streamRev.Bump()
		})
	})
}

func userTextNeedsMarkdown(s string) bool {
	return strings.Contains(s, "```") ||
		strings.Contains(s, "~~~") ||
		strings.Contains(s, "](") ||
		strings.Contains(strings.ToLower(s), "file://")
}

func (v *View) renderUserMessageModel(c *ui.Context, rm *streamRowModel) {
	ui.Dynamic(func() {
		row := rm.rowSig.Get()
		if row == nil {
			return
		}
		_ = v.store.DarkSig().Get()
		v.streamRev.Track()
		v.localRev.Track()
		highlightID := v.minimapHighlightSig.Get()
		snap := v.snapshotPtr()
		lay := v.layoutMetrics(c, snap)
		p := theme.For(snap.Dark)
		v.renderUserMessage(p, snap, row, lay.StreamReadingW, highlightID)
	})
}

func (v *View) renderUserMessage(p theme.Palette, snap *viewSnapshot, row *streamRow, readingW float32, highlightID string) {
	msg := &row.msg
	cached := v.resolveUserRowParsed(snap, row)
	parsed := &cached.parsed

	if parsed.IsCompaction {
		v.renderCompactionDivider(p, *msg)
		return
	}
	if parsed.IsModelNotice {
		v.renderCollapsibleNoticePill(p, "model:"+msg.ID, "模型已切换", parsed.CleanText, "sliders", p.Muted)
		return
	}

	maxBubbleW := float32(780)
	if readingW > 0 && readingW*0.78 < maxBubbleW {
		maxBubbleW = readingW * 0.78
	}

	isReviewMode := cached.userIsReview
	hasSafeImages := cached.userHasSafeImgs
	hasBubbleContent := cached.userHasContent

	var longKey string
	var longOpen bool
	if parsed.IsLongFoldable {
		longKey = snap.SessionKey + "::" + msg.ID
		longOpen = v.expandedLongMsgs[longKey]
	}

	ui.Column().Key(cached.uiKey).Style(style.Width(style.Percent(100)), style.Align(style.End), style.Gap(5)).Children(func() {
		if hasBubbleContent {
			jumpHighlight := highlightID != "" && highlightID == msg.ID
			bubbleAttrs := []style.Attr{
				style.MaxWidth(maxBubbleW),
				style.Padding(11, 15),
				style.Gap(8),
				style.Background(p.UserBubbleBg),
				style.BorderWidth(1),
				style.BorderColor(p.UserBubbleBorder),
				style.Radius(14, 14, 5, 14),
			}
			if jumpHighlight {
				bubbleAttrs = append(bubbleAttrs,
					style.BorderWidth(2),
					style.BorderColor(p.Blue),
					style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 3, Color: p.Blue.Alpha(0.28)}),
				)
			}
			bubble := ui.Column().Style(bubbleAttrs...)
			bubble.Children(func() {
				// 1. Optional skill badges stripped from prompt wrapper
				if len(parsed.SkillBadges) > 0 {
					ui.Row().Style(style.Wrap(true), style.Gap(5)).Children(func() {
						for _, sk := range parsed.SkillBadges {
							ui.Row().Style(style.Padding(2, 7), style.Gap(4), style.Align(style.Center), style.Radius(6), style.Background(p.OrangeSoft)).Children(func() {
								svgIcon("sparkles", 11, p.Orange)
								ui.Text(sk).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Orange), style.SingleLine(true))
							})
						}
					})
				}

				// 2. Optional quoted reply block ([Quoted ...])
				if parsed.Quoted != nil {
					ui.Column().
						Style(style.Width(style.Percent(100)), style.Padding(6, 10), style.Gap(3), style.Radius(7), style.Background(p.CardBg), style.BorderColor(p.QuoteBar), style.BorderWidth(0, 0, 0, 3)).
						Children(func() {
							if parsed.Quoted.Header != "" {
								ui.Text("引用 · "+parsed.Quoted.Header).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
							}
							if parsed.Quoted.Body != "" {
								ui.Text(parsed.Quoted.Body).Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(p.Muted))
							}
						})
				}

				// 3. Inside-bubble image thumbnails (clickable -> Lightbox gallery)
				if hasSafeImages {
					v.renderBubbleImageThumbnails(p, *snap, msg.ID, msg.Attachments, parsed.ExtractedImages)
				}

				// 4. Clean user request text (with long-message folding parity)
				if parsed.CleanText != "" {
					if parsed.IsLongFoldable {
						if !longOpen {
							ui.Text(parsed.LongPreview+"…").
								Style(style.FontSize(14), style.LineHeight(1.62), style.TextColor(p.Ink)).
								Selectable()
						} else {
							if cached.userNeedsMD {
								markdown.View(cached.userMDText, &v.mdOpts)
							} else {
								ui.Text(parsed.CleanText).
									Style(style.FontSize(14), style.LineHeight(1.62), style.TextColor(p.Ink)).
									Selectable()
							}
						}
						toggle := ui.Row().Style(
							style.Padding(2, 6),
							style.Gap(6),
							style.Align(style.Center),
							style.Radius(6),
							style.Hover(style.Background(p.CardHover)),
							style.Cursor(style.CursorPointer),
						)
						toggle.Children(func() {
							lbl := "展开全文"
							chev := "chevron-down"
							if longOpen {
								lbl = "收起长消息"
								chev = "chevron-up"
							}
							svgIcon(chev, 12, p.Muted)
							ui.Text(lbl).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
							ui.Textf("%d 字符", parsed.LongRuneCount).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
						})
						toggle.OnClick(func() {
							v.expandedLongMsgs[longKey] = !longOpen
							v.streamRev.Bump()
						})
					} else if cached.userNeedsMD {
						markdown.View(cached.userMDText, &v.mdOpts)
					} else {
						ui.Text(parsed.CleanText).
							Style(style.FontSize(14), style.LineHeight(1.65), style.TextColor(p.Ink)).
							Selectable()
					}
				}

				// 5. Inside-bubble non-image file attachment chips (deduplicated against msg.Attachments!)
				if len(parsed.ExtractedFiles) > 0 {
					v.renderFileAttachmentChips(p, cached.attUIKey, parsed.ExtractedFiles)
				}

				// 6. Code review comments card (::code-comment{...})
				if len(parsed.CodeComments) > 0 {
					v.renderCodeCommentsCard(p, msg.ID, parsed.CodeComments)
				}
			})
		}

		// Right-aligned user metadata footer: optional review pill + timestamp + ✓/✓✓ ticks + copy/edit actions
		ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Padding(0, 2, 0, 0)).Children(func() {
			if isReviewMode {
				ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(p.VioletSoft)).Children(func() {
					ui.Text("审查模式").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Violet), style.SingleLine(true))
				})
			}
			if cached.shortTime != "" {
				ui.Text(cached.shortTime).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
			}
			// Read / delivered checkmark (✓ vs indigo ✓✓ matching Transcript.tsx lines 591-593)
			if row.hasAssistantReplied || row.isAgentAccepted {
				tip := "Agent 已接收"
				if row.hasAssistantReplied {
					tip = "Agent 已响应"
				}
				tick := ui.Box().Style(style.Width(16), style.Height(16), style.Align(style.Center), style.Justify(style.Center)).Tooltip(tip).Label(tip)
				tick.Children(func() {
					ui.Icon(doubleCheckSVG).Style(style.Width(14.5), style.Height(14.5), style.TextColor(p.Blue), style.NoShrink(true))
				})
			} else {
				tick := ui.Box().Style(style.Width(14), style.Height(14), style.Align(style.Center), style.Justify(style.Center)).Tooltip("已发送").Label("已发送")
				tick.Children(func() {
					svgIcon("check", 12.5, p.Subtle)
				})
			}

			copyText := cached.userCopyText
			if copyText != "" {
				copyBtn := ui.Box().Style(
					style.Width(22), style.Height(22), style.Align(style.Center), style.Justify(style.Center),
					style.Radius(5), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer),
				).Tooltip("复制内容").Label("复制消息")
				copyBtn.Children(func() {
					svgIcon("copy", 12, p.Subtle)
				})
				copyBtn.OnClick(func() {
					writeClipboardText(copyText)
					v.store.PushToast("已复制消息", state.ToastSuccess, 2*time.Second)
				})
			}

			if row.isLastUser && parsed.CleanText != "" {
				editText := parsed.CleanText
				editBtn := ui.Box().Style(
					style.Width(22), style.Height(22), style.Align(style.Center), style.Justify(style.Center),
					style.Radius(5), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer),
				).Tooltip("编辑消息").Label("编辑消息")
				editBtn.Children(func() {
					svgIcon("edit", 12, p.Subtle)
				})
				editBtn.OnClick(func() {
					v.store.Update(func(st *state.State) {
						st.Composer.Input = editText
					})
					v.setComposerInputText(editText)
					v.focusComposerInput()
					v.store.PushToast("已载入输入框以便重新编辑", state.ToastInfo, 2*time.Second)
				})
			}
		})
	})
}

func (v *View) renderAssistantTurnModel(_ *ui.Context, rm *streamRowModel) {
	specialKindMemo := ui.NewMemo(func() uint8 {
		row := rm.rowSig.Get()
		if row == nil {
			return 0
		}
		snap := v.snapshotPtr()
		cached := v.resolveAssistantRowParsed(snap, row)
		switch {
		case cached.parsed.IsInterrupted:
			return 1
		case cached.parsed.IsModelNotice:
			return 2
		case row.msg.Delivery == "async" && len(row.msg.Questions) > 0:
			return 3
		default:
			return 0
		}
	})

	ui.Column().Key("asst-msg-"+rm.key).Style(style.Width(style.Percent(100)), style.Align(style.Start), style.Gap(8)).Children(func() {
		// 1. Attached live process timeline + author header (isolated from 60Hz text deltas!)
		ui.Dynamic(func() {
			row := rm.rowSig.Get()
			if row == nil {
				return
			}
			_ = v.store.DarkSig().Get()
			v.streamRev.Track()
			v.localRev.Track()
			snap := v.snapshotPtr()
			p := theme.For(snap.Dark)
			msg := &row.msg
			isStreaming := !rm.doneSig.Get()

			agentKind := snap.Agent.Kind
			if row.isPrior && strings.TrimSpace(row.priorAgentKind) != "" {
				agentKind = row.priorAgentKind
			}
			if agentKind == "" {
				agentKind = msg.AgentID
			}
			authorLabel := cleanAuthorKindLabel(agentKind)

			if len(row.steps) > 0 {
				v.renderProcessTimeline(p, snap, row.timelineID, row.steps, &row.tlMeta)
			}

			if row.showAuthorMark {
				ui.Row().Style(style.Align(style.Center), style.Gap(7), style.Padding(2, 0, 0, 0)).Children(func() {
					if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(18), style.Height(18), style.Radius(4), style.NoShrink(true))
					} else {
						svgIcon("bot", 15, p.Orange)
					}
					ui.Text(authorLabel).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
					if msg.Model != "" {
						ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(p.WellBg)).Children(func() {
							ui.Text(msg.Model).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true))
						})
					}
					if isStreaming {
						theme.LiveSpinner(p, 12)
						ui.Text("输出中…").Style(style.FontSize(11.5), style.TextColor(p.Blue), style.SingleLine(true))
					}
				})
			} else if isStreaming {
				ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
					theme.LiveSpinner(p, 12)
					ui.Text("输出中…").Style(style.FontSize(11.5), style.TextColor(p.Blue), style.SingleLine(true))
				})
			}
		})

		// 2. Assistant Body + Post-Body Cards (native MyGo 1.0 markdown.Stream + md.Revealed())
		ui.DynamicOn(specialKindMemo.Get, func(sk uint8) {
			switch sk {
			case 1, 2, 3:
				ui.Dynamic(func() {
					row := rm.rowSig.Get()
					if row == nil {
						return
					}
					_ = v.store.DarkSig().Get()
					v.streamRev.Track()
					v.localRev.Track()
					snap := v.snapshotPtr()
					p := theme.For(snap.Dark)
					cached := v.resolveAssistantRowParsed(snap, row)
					switch sk {
					case 1:
						v.renderInterruptedNotice(p, row.msg)
					case 2:
						v.renderCollapsibleNoticePill(p, "model:"+row.msg.ID, "模型已切换", cached.parsed.CleanText, "sliders", p.Muted)
					case 3:
						v.renderAsyncQuestionCard(p, *snap, row.msg, row.continuedAsyncInput)
					}
				})
				v.renderAssistantExtras(rm, nil)
			default:
				// Single persistent markdown.Stream for both live streaming and completed history!
				var md *markdown.ViewElement
				ui.Column().Style(style.Width(style.Percent(100))).Children(func() {
					md = markdown.Stream(rm.textSig, rm.doneSig, &v.mdOpts)
				})
				v.renderAssistantExtras(rm, md.Revealed())
			}
		})
	})
}

func (v *View) renderAssistantExtras(rm *streamRowModel, revealed ui.Reader[bool]) {
	ui.Dynamic(func() {
		row := rm.rowSig.Get()
		if row == nil {
			return
		}
		_ = v.store.DarkSig().Get()
		_ = v.store.PluginsSig().Get()
		v.streamRev.Track()
		v.linkagesRev.Track()
		v.localRev.Track()
		done := rm.doneSig.Get()
		isRevealed := true
		if revealed != nil {
			isRevealed = revealed.Get()
		}

		snap := v.snapshotPtr()
		p := theme.For(snap.Dark)
		msg := &row.msg
		cached := v.resolveAssistantRowParsed(snap, row)
		parsed := &cached.parsed

		// Code review comments card (::code-comment{...})
		if len(parsed.CodeComments) > 0 {
			v.renderCodeCommentsCard(p, msg.ID, parsed.CodeComments)
		}

		// Chat Message <-> DBX SQL & plugin/tool linkages (cached per message in linkages.go)
		v.renderMessageLinkages(p, snap, *msg, *parsed)

		// Error callout if assistant reported an error
		if strings.TrimSpace(msg.Error) != "" {
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).
				Children(func() {
					svgIcon("x-circle", 14, p.Red)
					ui.Text(msg.Error).Style(style.FontSize(12.5), style.TextColor(p.Red), style.Grow(1))
				})
		}

		// Inline Image Preview Cards (merged & deduplicated across MEDIA: lines and Markdown image links!)
		if len(cached.asstInlineImgs) > 0 {
			v.renderInlineImageCards(p, *snap, msg.ID, cached.asstInlineImgs)
		}

		// Non-image MEDIA: files + message attachments (deduplicated, clickable -> Lightbox / Sidecar!)
		if len(cached.asstSafeAttImgs) > 0 {
			v.renderMessageAttachments(p, cached.asstSafeAttImgs, false)
		}
		if len(cached.asstFileChips) > 0 {
			v.renderFileAttachmentChips(p, cached.attUIKey, cached.asstFileChips)
		}

		// Footer toolbar: revealed once done & markdown reveal finishes (or shown compactly for completed history)
		copyBody := cached.asstCopyBody
		if curText := strings.TrimSpace(rm.textSig.Peek()); curText != "" && len(curText) > len(copyBody) {
			copyBody = curText
		}
		if !done || isRevealed {
			v.renderAssistantFooter(p, snap, msg, cached.shortTime, copyBody, row.inlineMeta)
		}

		// Noosphere sync receipt strip beneath final assistant reply (NoosphereSyncReceipt.tsx 1:1)
		if row.noosphereReceipt != nil && done && isRevealed {
			v.renderNoosphereSyncReceipt(p, msg.ID, row.noosphereReceipt)
		}

		// One-click QuickConfirmBar beneath latest final assistant reply asking for confirmation
		if !row.isPrior && row.isLatest && row.isFinalReply && done && isRevealed && v.shouldRenderQuickConfirmBar(snap, msg.ID, copyBody) {
			v.renderQuickConfirmBar(p, *snap, *msg, copyBody)
		}
	})
}

// renderLoadingSkeleton draws a clean, zero-jump Braun loading skeleton while session
// messages are being fetched, preventing the jarring flash of empty-session starter buttons.
func (v *View) renderLoadingSkeleton(p theme.Palette, snap *viewSnapshot, readingW, padLeft, padRight float32) {
	shimmerBase := style.Hex("#ECEAE3")
	shimmerMuted := style.Hex("#F3F1EB")
	if p.Dark {
		shimmerBase = style.Hex("#23252C")
		shimmerMuted = style.Hex("#1C1E24")
	}

	ui.Row().Key("chat-loading-skeleton").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.Center), style.Padding(28, padRight, 24, padLeft)).
		Children(func() {
			ui.Column().
				Ref(&v.readingColEl).
				Style(style.Width(style.Percent(100)), style.MaxWidth(theme.MaxReadingWidth), style.Gap(20)).
				Children(func() {
					// Subtle status strip at top
					title := "正在加载对话记录…"
					if snap.HasSession && strings.TrimSpace(snap.Session.Title) != "" {
						title = fmt.Sprintf("正在加载「%s」的对话记录…", snap.Session.Title)
					} else if !snap.Connected {
						title = "正在连接星序服务并加载会话…"
					}
					ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Align(style.Center), style.Gap(8), style.Padding(4, 0)).Children(func() {
						theme.LiveSpinner(p, 14)
						ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
					})

					// Skeleton Turn 1: right-aligned user bubble
					ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End)).Children(func() {
						ui.Column().
							Style(style.Width(280), style.Padding(12, 16), style.Gap(8), style.Radius(14), style.Background(shimmerBase)).
							Children(func() {
								ui.Box().Style(style.Width(style.Fill), style.Height(11), style.Radius(5), style.Background(shimmerMuted))
								ui.Box().Style(style.Width(170), style.Height(11), style.Radius(5), style.Background(shimmerMuted))
							})
					})

					// Skeleton Turn 2: left-aligned assistant reply
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Box().Style(style.Width(18), style.Height(18), style.Radius(5), style.Background(shimmerBase))
							ui.Box().Style(style.Width(96), style.Height(11), style.Radius(5), style.Background(shimmerBase))
						})
						ui.Box().Style(style.Width(style.Percent(92)), style.Height(12), style.Radius(5), style.Background(shimmerBase))
						ui.Box().Style(style.Width(style.Percent(78)), style.Height(12), style.Radius(5), style.Background(shimmerBase))
						ui.Box().Style(style.Width(style.Percent(64)), style.Height(12), style.Radius(5), style.Background(shimmerMuted))
					})

					// Skeleton Turn 3: compact user + assistant follow-up
					ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End)).Children(func() {
						ui.Box().Style(style.Width(210), style.Height(38), style.Radius(14), style.Background(shimmerBase))
					})
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
						ui.Box().Style(style.Width(style.Percent(86)), style.Height(12), style.Radius(5), style.Background(shimmerBase))
						ui.Box().Style(style.Width(style.Percent(55)), style.Height(12), style.Radius(5), style.Background(shimmerMuted))
					})
				})
		})
}

func (v *View) renderMessageAttachments(p theme.Palette, atts []api.Attachment, alignEnd bool) {
	type galleryCacheKey struct {
		id  string
		url string
	}
	var gallery []state.LightboxImage
	var galleryKeys []galleryCacheKey
	imgIndexByAtt := make(map[int]int)
	for i, a := range atts {
		if a.IsImage() {
			if !isSafeAttachmentURL(a.URL, a.MediaType) && strings.TrimSpace(a.SourcePath) == "" {
				continue
			}
			imgIndexByAtt[i] = len(gallery)
			resolved := a.URL
			if v.client != nil && resolved != "" && !strings.HasPrefix(strings.ToLower(resolved), "data:") {
				resolved = v.client.ResolveURL(resolved)
			}
			gallery = append(gallery, state.LightboxImage{
				URL:     resolved,
				Name:    a.Name,
				Caption: a.Name,
				Bytes:   v.cachedBytesFor(a.ID, a.URL),
			})
			galleryKeys = append(galleryKeys, galleryCacheKey{id: a.ID, url: a.URL})
		}
	}

	rowAttrs := []style.Attr{style.Wrap(true), style.Gap(8), style.Align(style.Center)}
	if alignEnd {
		rowAttrs = append(rowAttrs, style.Justify(style.End))
	}
	row := ui.Row().Style(rowAttrs...)
	row.Children(func() {
		for i, a := range atts {
			a := a
			if a.IsImage() {
				idx, ok := imgIndexByAtt[i]
				if !ok {
					continue
				}
				bmp := v.getOrFetchBitmap(a.ID, a.URL, nil)
				thumb := ui.Column().Key("msg-att-"+a.ID+a.Name).
					Style(
						style.Padding(4),
						style.Gap(4),
						style.Radius(10),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.Border),
						style.Hover(style.BorderColor(p.Orange)),
						style.Cursor(style.CursorPointer),
					).
					Tooltip("查看图片：" + a.Name).
					Label("查看图片：" + a.Name)
				thumb.Children(func() {
					if bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(156), style.Height(108), style.Radius(7))
					} else {
						ui.Column().
							Style(style.Width(156), style.Height(84), style.Radius(7), style.Background(p.WellBg), style.Justify(style.Center), style.Align(style.Center), style.Gap(4)).
							Children(func() {
								svgIcon("image", 20, p.Muted)
								ui.Text(a.Name).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(136))
							})
					}
					if a.Name != "" {
						ui.Text(a.Name).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(152))
					}
				})
				thumb.OnClick(func() {
					openGallery := append([]state.LightboxImage(nil), gallery...)
					for gi := range openGallery {
						if len(openGallery[gi].Bytes) == 0 && gi < len(galleryKeys) {
							openGallery[gi].Bytes = v.cachedBytesFor(galleryKeys[gi].id, galleryKeys[gi].url)
						}
					}
					v.openLightbox(openGallery, idx)
				})
			} else {
				aCopy := a
				v.renderFileAttachmentChips(p, fmt.Sprintf("att-%d-%s", i, a.ID), []extractedFileRef{{
					ID:         a.ID,
					Name:       a.Name,
					Path:       a.SourcePath,
					URL:        a.URL,
					MediaType:  a.MediaType,
					Size:       a.Size,
					Attachment: &aCopy,
				}})
			}
		}
	})
}

func (v *View) renderAssistantFooter(p theme.Palette, snap *viewSnapshot, msg *api.Message, shortTime, body string, inlineMeta bool) {
	msgCopy := *msg
	snapCopy := *snap
	ui.Row().Style(style.Gap(3), style.Align(style.Center), style.Padding(2, 0, 0, 0)).Children(func() {
		if shortTime != "" {
			ui.Text(shortTime).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle), style.Padding(0, 6, 0, 0), style.SingleLine(true))
		}

		footerIconBtn := func(iconName, label, tip string, accent style.Color, onClick func()) {
			icCol := p.Subtle
			if accent.A > 0 {
				icCol = accent
			}
			b := ui.Box().
				Style(
					style.Width(24),
					style.Height(24),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Radius(6),
					style.TextColor(icCol),
					style.Hover(style.Background(p.CardHover), style.TextColor(p.Ink)),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Tooltip(tip).
				Label(label)
			b.Children(func() {
				svgIcon(iconName, 13, icCol)
			})
			b.OnClick(onClick)
		}

		if strings.TrimSpace(body) != "" {
			footerIconBtn("copy", "复制", "复制内容", style.Color{}, func() {
				writeClipboardText(body)
				v.store.PushToast("已复制 Markdown 回复", state.ToastSuccess, 2*time.Second)
			})
		}

		if inlineMeta {
			return
		}

		if strings.TrimSpace(body) != "" {
			footerIconBtn("chat", "引用", "引用到输入框", style.Color{}, func() {
				quoted := quoteMarkdown(body)
				var next string
				v.store.Update(func(st *state.State) {
					if strings.TrimSpace(st.Composer.Input) == "" {
						st.Composer.Input = quoted + "\n\n"
					} else {
						st.Composer.Input = quoted + "\n\n" + st.Composer.Input
					}
					next = st.Composer.Input
				})
				v.setComposerInputText(next)
				v.focusComposerInput()
				v.store.PushToast("已引用到输入框", state.ToastInfo, 2*time.Second)
			})

			footerIconBtn("download", "导出", "导出为 Markdown", style.Color{}, func() {
				suggested := sanitizeFilename(snapCopy.Session.Title) + "-reply.md"
				go v.saveOrCopyMarkdown(suggested, body)
			})
			if snapCopy.WebAIEnabled {
				var webAIAnchor ui.Element
				webAIBtn := ui.Box().
					Ref(&webAIAnchor).
					Style(
						style.Width(24),
						style.Height(24),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Radius(6),
						style.TextColor(p.Subtle),
						style.Hover(style.Background(p.CardHover), style.TextColor(p.Ink)),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Tooltip("发送到右侧网页 AI 提问 / 评审").
					Label("问 AI 网页台")
				webAIBtn.Children(func() {
					svgIcon("sparkles", 13, p.Subtle)
				})
				webAIBtn.OnClick(func() {
					v.openAskWebAIMenu(webAIAnchor, msgCopy.ID, body)
				})
			}
			v.renderFooterLinkageActions(p, msgCopy.ID, body)
		}

		footerIconBtn("git-branch", "分支", "从此回复分叉新会话", style.Color{}, func() {
			v.openForkModal(snapCopy, msgCopy)
		})

		// Per-turn code checkpoint badge (#N · X 文件 +A -D) opening SessionCheckpointsPanel (CHAT-P1-19)
		if snapCopy.CodeCheckpointsEnabled {
			if cp := v.checkpointForMessage(snapCopy.SessionKey, &msgCopy); cp != nil {
				cpID := cp.ID
				cpText := fmt.Sprintf("#%d", cp.TurnNumber)
				if cp.FilesChanged > 0 {
					cpText = fmt.Sprintf("#%d · %d 文件 +%d -%d", cp.TurnNumber, cp.FilesChanged, cp.Insertions, cp.Deletions)
				}
				cpChip := ui.Row().Key("msg-cp-badge-"+msgCopy.ID).
					Style(
						style.Height(22),
						style.Padding(0, 7),
						style.Margin(0, 0, 0, 4),
						style.Gap(4),
						style.Align(style.Center),
						style.Radius(6),
						style.Background(p.WellBg),
						style.BorderWidth(1),
						style.BorderColor(p.Border),
						style.Hover(style.Background(p.CardHover), style.BorderColor(p.Orange)),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Tooltip("查看此轮代码检查点并可安全回滚").
					Label("代码检查点 " + cpText)
				cpChip.Children(func() {
					svgIcon("clock", 11, p.Orange)
					ui.Text(cpText).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
				})
				cpChip.OnClick(func() {
					v.openCheckpointsPanel(snapCopy, cpID)
				})
			}
		}
	})
}

func messageForkModeForAgentKind(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "antigravity" || k == "antigravity-ssh" || k == "agy" {
		return "context_branch"
	}
	return "native"
}

func (v *View) openForkModal(snap viewSnapshot, msg api.Message) {
	if !snap.HasSession {
		return
	}
	if v.client == nil {
		v.store.PushToast("离线模式下无法创建分支会话", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	title := strings.TrimSpace(snap.Session.Title)
	if title == "" {
		title = "新会话"
	}
	mode := messageForkModeForAgentKind(snap.Agent.Kind)
	defaultTitle := title + " (分叉)"
	if mode == "context_branch" {
		defaultTitle = title + " (交接分支)"
	}
	defaultBranch := "fork-" + strconv.FormatInt(time.Now().Unix(), 36)

	v.forkMu.Lock()
	v.forkModalOpen = true
	v.forkModalSnap = snap
	v.forkTargetMsg = msg
	v.forkMode = mode
	v.forkCreateWorktree = false
	v.forkSubmitting = false
	v.forkError = ""
	v.forkMu.Unlock()

	v.forkTitleSig.Set(defaultTitle)
	v.forkBranchSig.Set(defaultBranch)
	v.overlaysRev.Bump()
}

func (v *View) closeForkModal() {
	v.forkMu.Lock()
	if v.forkSubmitting {
		v.forkMu.Unlock()
		return
	}
	v.forkModalOpen = false
	v.forkError = ""
	v.forkMu.Unlock()
	v.overlaysRev.Bump()
}

// forkSession executes a real backend ForkSession or BranchSessionWithContext carrying
// target_message_id so full turn history / handoff context is preserved (CHAT-P0-02).
func (v *View) forkSession(snap viewSnapshot, msg api.Message) {
	title := strings.TrimSpace(snap.Session.Title)
	if title == "" {
		title = "新会话"
	}
	mode := messageForkModeForAgentKind(snap.Agent.Kind)
	forkTitle := title + " (分叉)"
	if mode == "context_branch" {
		forkTitle = title + " (交接分支)"
	}
	v.executeForkSession(snap, msg, forkTitle, false, "")
}

func (v *View) executeForkSession(snap viewSnapshot, msg api.Message, customTitle string, createWorktree bool, worktreeBranch string) {
	if !snap.HasSession {
		return
	}
	if v.client == nil {
		v.store.PushToast("离线模式下无法创建分支会话", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	v.forkMu.Lock()
	if v.forkSubmitting {
		v.forkMu.Unlock()
		return
	}
	v.forkSubmitting = true
	v.forkError = ""
	v.forkMu.Unlock()
	v.overlaysRev.Bump()

	title := strings.TrimSpace(customTitle)
	if title == "" {
		base := strings.TrimSpace(snap.Session.Title)
		if base == "" {
			base = "新会话"
		}
		if messageForkModeForAgentKind(snap.Agent.Kind) == "context_branch" {
			title = base + " (交接分支)"
		} else {
			title = base + " (分叉)"
		}
	}
	branch := strings.TrimSpace(worktreeBranch)
	mode := messageForkModeForAgentKind(snap.Agent.Kind)
	agentKind := strings.ToLower(strings.TrimSpace(snap.Agent.Kind))
	useContextBranch := mode == "context_branch" || (createWorktree && agentKind == "hermes")
	msgID := strings.TrimSpace(msg.ID)
	var targetMsgPtr *string
	if msgID != "" {
		targetMsgPtr = &msgID
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		var (
			created api.Session
			err     error
		)
		if useContextBranch {
			req := api.ContextBranchRequest{
				AgentID:         snap.Session.AgentID,
				Title:           title,
				TargetMessageID: targetMsgPtr,
				CreateWorktree:  createWorktree,
			}
			if createWorktree && branch != "" {
				req.WorktreeBranch = branch
			}
			created, err = v.client.BranchSessionWithContext(ctx, snap.Session.ID, req)
		} else {
			req := api.ForkSessionRequest{
				AgentID:         snap.Session.AgentID,
				Title:           title,
				TargetMessageID: targetMsgPtr,
				CreateWorktree:  createWorktree,
			}
			if createWorktree && branch != "" {
				req.WorktreeBranch = branch
			}
			created, err = v.client.ForkSession(ctx, snap.Session.ID, req)
		}
		if err != nil {
			v.forkMu.Lock()
			v.forkSubmitting = false
			v.forkError = err.Error()
			v.forkMu.Unlock()
			label := "创建分支会话失败："
			if useContextBranch {
				label = "创建交接会话失败："
			}
			v.store.PushToast(label+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.overlaysRev.Notify()
			return
		}
		v.forkMu.Lock()
		v.forkSubmitting = false
		v.forkModalOpen = false
		v.forkError = ""
		v.forkMu.Unlock()
		v.store.Update(func(st *state.State) {
			st.Sessions[created.Key()] = created
		})
		v.selectSession(created.AgentID, created.ID)
		successMsg := "已从此回复分叉新会话"
		if useContextBranch {
			successMsg = "已截取截止此回复的上下文并创建交接会话"
		}
		v.store.PushToast(successMsg, state.ToastSuccess, 2800*time.Millisecond)
		v.invalidate()
	}()
}

func (v *View) renderEmptyState(p theme.Palette, snap *viewSnapshot, readingW, padLeft, padRight float32) {
	ui.Column().
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Padding(0, padRight, 0, padLeft)).
		Children(func() {
			colAttrs := []style.Attr{
				style.Width(style.Percent(100)),
				style.MaxWidth(min(theme.MaxReadingWidth, 680)),
				style.Align(style.Center),
				style.Gap(14),
			}
			if readingW > 0 && readingW < 680 {
				colAttrs = append(colAttrs, style.Width(readingW))
			}
			col := ui.Column().
				Ref(&v.readingColEl).
				Style(colAttrs...)
			col.Children(func() {
				if logo := theme.BrandLogo(p.Dark); logo != nil {
					ui.Image(logo).Style(style.Width(44), style.Height(44), style.Radius(12))
				}
				heading := "开始一次精准工程对话"
				if snap.HasSession && strings.TrimSpace(snap.Session.Title) != "" {
					heading = snap.Session.Title
				}
				ui.Text(heading).Style(style.FontSize(19), style.FontWeight(700), style.TextColor(p.Ink))
				ui.Text("输入 / 触发命令面板，输入 @ 提及文件或黑板，或直接拖放截图与代码文件。").
					Style(style.FontSize(13), style.TextColor(p.Muted))

				ui.Row().Style(style.Wrap(true), style.Gap(8), style.Justify(style.Center), style.Padding(4, 0, 0, 0)).Children(func() {
					starters := []struct {
						icon  string
						label string
						text  string
					}{
						{"orbit", "启动 /swarm 协同", "/swarm "},
						{"tasks", "先制定 /plan 方案", "/plan "},
						{"file-diff", "检查当前 Git 变更", "请审查当前工作区的 Git 变更并指出潜在风险。"},
					}
					for _, st := range starters {
						st := st
						chip := theme.Keycap(p, false, 32, func() {
							svgIcon(st.icon, 14, p.Orange)
							ui.Text(st.label).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
						})
						chip.OnClick(func() {
							v.store.Update(func(s *state.State) {
								s.Composer.Input = st.text
								s.Picker.UpdateFromInput(st.text, v.pickerSourcesFromState(s))
							})
							v.setComposerInputText(st.text)
							v.focusComposerInput()
						})
					}
				})
			})
		})
}

func quoteMarkdown(body string) string {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if len(lines) > 4 {
		lines = append(lines[:4], "…")
	}
	for i := range lines {
		lines[i] = "> " + lines[i]
	}
	return strings.Join(lines, "\n")
}

func (v *View) renderNoospherePriorDivider(p theme.Palette, title, agent string) {
	label := "以上为上一轮识海对话记录"
	meta := ""
	switch {
	case title != "" && agent != "":
		meta = title + " · " + agent
	case title != "":
		meta = title
	case agent != "":
		meta = agent
	}
	ui.Row().
		Style(style.Width(style.Percent(100)), style.Padding(8, 0, 10, 0), style.Gap(10), style.Align(style.Center)).
		Children(func() {
			ui.Box().Style(style.Grow(1), style.Height(1), style.Background(p.Border))
			ui.Row().
				Style(style.Padding(3, 10), style.Gap(6), style.Radius(99), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.NoShrink(true)).
				Children(func() {
					ui.Text("── "+label+" ──").
						Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
					if meta != "" {
						ui.Text(meta).
							Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.MaxWidth(220), style.SingleLine(true), style.Ellipsis("…"))
					}
				})
			ui.Box().Style(style.Grow(1), style.Height(1), style.Background(p.Border))
		})
}
