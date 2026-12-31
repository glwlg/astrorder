package chat

import (
	"context"
	"fmt"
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

func (v *View) streamRowKey(i int) any {
	if i >= 0 && i < len(v.cachedRows) {
		return v.cachedRows[i].keyAny
	}
	return i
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

func (v *View) renderStream(c *ui.Context, p theme.Palette, snap *viewSnapshot, rows []streamRow, availW, readingW, padLeft, padRight float32) {
	// Smooth follow-bottom with zero bouncy overshoot (pure EaseOut curve).
	if v.listState.Key == nil {
		v.listState.Key = v.streamRowKey
	}
	v.listState.FollowEnd = true
	v.listState.FollowAnimation = chatFollowAnimation

	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	if v.minimapHighlightID != "" && !now.Before(v.minimapHighlightUntil) {
		v.minimapHighlightID = ""
	}
	// Commit previous layout pass's visible row span (zero ListState.Visible() double-rebuilds).
	if v.minimapLayoutFirst <= v.minimapLayoutLast && v.minimapLayoutLast < len(rows) {
		v.minimapVisFirst = v.minimapLayoutFirst
		v.minimapVisLast = v.minimapLayoutLast
	}
	v.minimapLayoutFirst = len(rows)
	v.minimapLayoutLast = -1

	paginationChecked := v.streamPaginationCheckedKey == snap.SessionKey
	fitsViewport := v.listScrollState.MaxY <= 1
	atEnd := !paginationChecked || v.listScrollToEndPend || fitsViewport || v.listScrollState.Y >= v.listScrollState.MaxY-2

	streamHost := ui.Box(c).Grow(1).WidthPercent(100).MinHeight(0).Clip()
	streamHost.Children(func() {
		if len(rows) == 0 {
			// Show Braun loading skeleton while transcript is still initializing or loading —
			// NEVER flash the empty-session welcome starter buttons before messages arrive!
			isLoadingInitial := snap.MessagesLoading ||
				(snap.HasSession && !snap.MessagesLoaded && v.client != nil) ||
				(!snap.HasSession && !snap.Connected && v.client != nil)
			if isLoadingInitial {
				v.renderLoadingSkeleton(c, p, snap, readingW, padLeft, padRight)
				return
			}
			v.renderEmptyState(c, p, snap, readingW, padLeft, padRight)
			return
		}

		// Wrap list in Selectable() so markdown.Options{ShareSelection: true} allows cross-block copy!
		// TrackScroll exposes scroll offset without setting ListState.s.read (preventing double-rebuilds).
		v.streamPaginationCheckedKey = snap.SessionKey
		listCtx := c
		if v.listUIKey != "" {
			listCtx = c.Key(v.listUIKey)
		}
		rowPadLeft := padLeft
		rowPadRight := padRight
		boundReadingCol := false
		list := ui.List(listCtx, &v.listState, len(rows), func(i int) {
			if i < v.minimapLayoutFirst {
				v.minimapLayoutFirst = i
			}
			if i > v.minimapLayoutLast {
				v.minimapLayoutLast = i
			}
			r := &rows[i]
			ui.Row(c).
				WidthPercent(100).
				Justify(ui.Center).
				Padding(0, rowPadRight, 0, rowPadLeft).
				Children(func() {
					col := ui.Column(c).WidthPercent(100).MaxWidth(theme.MaxReadingWidth)
					if !boundReadingCol {
						col.Bind(&v.readingColHandle)
						boundReadingCol = true
					}
					col.Children(func() {
						if r.dateDivider != "" {
							v.renderDateDivider(c, p, r.dateDivider)
						}
						switch r.kind {
						case rowLoadMore:
							// Auto-load older messages only after initial session layout, when the
							// user scrolls up near the top (or a short transcript fits the viewport).
							if paginationChecked && snap.NextCursor != "" && (!atEnd || fitsViewport) {
								v.metaMu.RLock()
								loading := v.loadingOlder
								lastCur := v.loadingOlderCursor
								v.metaMu.RUnlock()
								if !loading && lastCur != snap.NextCursor {
									v.loadOlderMessages(snap)
								}
							}
							v.renderLoadMoreRow(c, p, snap)
						case rowUser:
							v.renderUserMessage(c, p, snap, r, readingW)
						case rowAssistant:
							v.renderAssistantTurn(c, p, snap, r)
						case rowProcessOnly:
							v.renderProcessTimeline(c, p, snap, r.timelineID, r.steps, &r.tlMeta)
						case rowApproval:
							v.renderApprovalCard(c, p, snap, r.approval)
						case rowCompaction:
							v.renderCompactionDivider(c, p, r.msg)
						case rowHandoff:
							v.renderHandoffSummaryCard(c, p, r.msg)
						case rowSystem:
							v.renderSystemNoticeRow(c, p, r.msg)
						case rowPriorDivider:
							v.renderNoospherePriorDivider(c, p, r.priorTitle, r.priorAgent)
						}
					})
				})
		}).TrackScroll(&v.listScrollState).Fill().Padding(16, 0, 24, 0).Gap(18).Selectable()
		_ = list

		// Floating "↓ 回到底部" capsule when user scrolls away from bottom.
		if !atEnd {
			ui.Row(c).
				Absolute().
				Left(padLeft).
				Right(padRight).
				Bottom(12).
				Justify(ui.Center).
				PassThrough().
				Children(func() {
					pill := ui.Row(c).
						Height(32).
						Padding(0, 13).
						Gap(6).
						AlignItems(ui.Center).
						Radius(99).
						Background(p.CardBg).
						Border(1, p.BorderStrong).
						Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.16)).
						Cursor(ui.CursorPointer).
						Cache()
					if pill.Hovered() {
						pill.Background(p.CardHover)
					}
					pill.Children(func() {
						svgIcon(c, "arrow-down", 14, p.Orange)
						ui.Text(c, "回到底部").FontSize(12).FontWeight(650).TextColor(p.Ink).SingleLine()
					})
					if pill.Clicked() {
						v.listScrollToEndPend = true
						v.listState.ScrollToEnd()
					}
				})
		}
		// Right-side message quick-jump rail ("星轨时间轴", 1:1 TurnMinimap.tsx).
		v.renderTurnMinimap(c, p, snap, rows, availW, atEnd, now)
	})
}

func (v *View) renderLoadMoreRow(c *ui.Context, p theme.Palette, snap *viewSnapshot) {
	v.metaMu.RLock()
	loading := v.loadingOlder
	v.metaMu.RUnlock()
	ui.Row(c).WidthPercent(100).Justify(ui.Center).Padding(4, 0).Children(func() {
		btn := theme.Keycap(c, p, false, 28, func() {
			if loading {
				theme.LiveSpinner(c, p, 12)
				ui.Text(c, "正在加载更早消息…").FontSize(12).TextColor(p.Muted).SingleLine()
			} else {
				svgIcon(c, "chevron-up", 13, p.Muted)
				ui.Text(c, "加载更早消息").FontSize(12).TextColor(p.Muted).SingleLine()
			}
		})
		if btn.Clicked() && !loading {
			v.metaMu.Lock()
			v.loadingOlderCursor = ""
			v.metaMu.Unlock()
			v.loadOlderMessages(snap)
		}
	})
}

func userTextNeedsMarkdown(s string) bool {
	return strings.Contains(s, "```") ||
		strings.Contains(s, "~~~") ||
		strings.Contains(s, "](") ||
		strings.Contains(strings.ToLower(s), "file://")
}

func (v *View) renderUserMessage(c *ui.Context, p theme.Palette, snap *viewSnapshot, row *streamRow, readingW float32) {
	msg := &row.msg
	cached := v.resolveUserRowParsed(snap, row)
	parsed := &cached.parsed

	if parsed.IsCompaction {
		v.renderCompactionDivider(c, p, *msg)
		return
	}
	if parsed.IsModelNotice {
		v.renderCollapsibleNoticePill(c, p, "model:"+msg.ID, "模型已切换", parsed.CleanText, "sliders", p.Muted)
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

	ui.Column(c.Key(cached.uiKey)).WidthPercent(100).AlignItems(ui.End).Gap(5).Children(func() {
		if hasBubbleContent {
			jumpHighlight := v.minimapHighlightID != "" && v.minimapHighlightID == msg.ID
			bubble := ui.Column(c).
				MaxWidth(maxBubbleW).
				Padding(11, 15).
				Gap(8).
				Radius(14, 14, 5, 14).
				Background(p.UserBubbleBg).
				Border(1, p.UserBubbleBorder)
			if jumpHighlight {
				bubble.Border(2, p.Blue).Shadow(0, 0, 0, 3, p.Blue.Alpha(0.28))
			}
			bubble.Children(func() {
					// 1. Optional skill badges stripped from prompt wrapper
					if len(parsed.SkillBadges) > 0 {
						ui.Row(c).Wrap().Gap(5).Children(func() {
							for _, sk := range parsed.SkillBadges {
								ui.Row(c).Padding(2, 7).Gap(4).AlignItems(ui.Center).Radius(6).Background(p.OrangeSoft).Children(func() {
									svgIcon(c, "sparkles", 11, p.Orange)
									ui.Text(c, sk).FontSize(11).FontWeight(600).TextColor(p.Orange).SingleLine()
								})
							}
						})
					}

					// 2. Optional quoted reply block ([Quoted ...])
					if parsed.Quoted != nil {
						ui.Column(c).
							WidthPercent(100).
							Padding(6, 10).
							Gap(3).
							Radius(7).
							Background(p.CardBg).
							BorderWidth(0, 0, 0, 3).
							BorderColor(p.QuoteBar).
							Children(func() {
								if parsed.Quoted.Header != "" {
									ui.Text(c, "引用 · "+parsed.Quoted.Header).FontSize(11).FontWeight(600).TextColor(p.Muted).SingleLine().Ellipsis("…")
								}
								if parsed.Quoted.Body != "" {
									ui.Text(c, parsed.Quoted.Body).FontSize(12).LineHeight(1.45).TextColor(p.Muted).Wrap()
								}
							})
					}

					// 3. Inside-bubble image thumbnails (clickable -> Lightbox gallery)
					if hasSafeImages {
						v.renderBubbleImageThumbnails(c, p, *snap, msg.ID, msg.Attachments, parsed.ExtractedImages)
					}

					// 4. Clean user request text (with long-message folding parity)
					if parsed.CleanText != "" {
						if parsed.IsLongFoldable {
							if !longOpen {
								ui.Text(c, parsed.LongPreview+"…").
									FontSize(14).
									LineHeight(1.62).
									TextColor(p.Ink).
									Wrap().
									Selectable()
							} else {
								if cached.userNeedsMD {
									markdown.View(c, cached.userMDText, &v.mdOpts)
								} else {
									ui.Text(c, parsed.CleanText).
										FontSize(14).
										LineHeight(1.62).
										TextColor(p.Ink).
										Wrap().
										Selectable()
								}
							}
							toggle := ui.Row(c).Padding(2, 6).Gap(6).AlignItems(ui.Center).Radius(6).Cursor(ui.CursorPointer)
							if toggle.Hovered() {
								toggle.Background(p.CardHover)
							}
							toggle.Children(func() {
								lbl := "展开全文"
								chev := "chevron-down"
								if longOpen {
									lbl = "收起长消息"
									chev = "chevron-up"
								}
								svgIcon(c, chev, 12, p.Muted)
								ui.Text(c, lbl).FontSize(11.5).FontWeight(600).TextColor(p.Muted).SingleLine()
								ui.Text(c, fmt.Sprintf("%d 字符", parsed.LongRuneCount)).Font("monospace").FontSize(11).TextColor(p.Subtle).SingleLine()
							})
							if toggle.Clicked() {
								v.expandedLongMsgs[longKey] = !longOpen
							}
						} else if cached.userNeedsMD {
							markdown.View(c, cached.userMDText, &v.mdOpts)
						} else {
							ui.Text(c, parsed.CleanText).
								FontSize(14).
								LineHeight(1.65).
								TextColor(p.Ink).
								Wrap().
								Selectable()
						}
					}

					// 5. Inside-bubble non-image file attachment chips (deduplicated against msg.Attachments!)
					if len(parsed.ExtractedFiles) > 0 {
						v.renderFileAttachmentChips(c, p, cached.attUIKey, parsed.ExtractedFiles)
					}

					// 6. Code review comments card (::code-comment{...})
					if len(parsed.CodeComments) > 0 {
						v.renderCodeCommentsCard(c, p, msg.ID, parsed.CodeComments)
					}
				})
		}

		// Right-aligned user metadata footer: optional review pill + timestamp + ✓/✓✓ ticks + copy/edit actions
		ui.Row(c).Gap(6).AlignItems(ui.Center).PaddingRight(2).Children(func() {
			if isReviewMode {
				ui.Box(c).Padding(1, 6).Radius(5).Background(p.VioletSoft).Children(func() {
					ui.Text(c, "审查模式").FontSize(10.5).FontWeight(600).TextColor(p.Violet).SingleLine()
				})
			}
			if cached.shortTime != "" {
				ui.Text(c, cached.shortTime).Font("monospace").FontSize(11).TextColor(p.Subtle).SingleLine()
			}
			// Read / delivered checkmark (✓ vs indigo ✓✓ matching Transcript.tsx lines 591-593)
			if row.hasAssistantReplied || row.isAgentAccepted {
				tip := "Agent 已接收"
				if row.hasAssistantReplied {
					tip = "Agent 已响应"
				}
				tick := ui.Box(c).Size(16, 16).Center().Tooltip(tip).Label(tip)
				tick.Children(func() {
					ui.Icon(c, doubleCheckSVG).Size(14.5, 14.5).TextColor(p.Blue).Shrink(0)
				})
			} else {
				tick := ui.Box(c).Size(14, 14).Center().Tooltip("已发送").Label("已发送")
				tick.Children(func() {
					svgIcon(c, "check", 12.5, p.Subtle)
				})
			}

			copyText := cached.userCopyText
			if copyText != "" {
				copyBtn := ui.Box(c).Size(22, 22).Center().Radius(5).Cursor(ui.CursorPointer).Tooltip("复制内容").Label("复制消息")
				if copyBtn.Hovered() {
					copyBtn.Background(p.CardHover)
				}
				copyBtn.Children(func() {
					svgIcon(c, "copy", 12, p.Subtle)
				})
				if copyBtn.Clicked() {
					mygo.Clipboard.WriteText(copyText)
					v.store.PushToast("已复制消息", state.ToastSuccess, 2*time.Second)
				}
			}

			if row.isLastUser && parsed.CleanText != "" {
				editBtn := ui.Box(c).Size(22, 22).Center().Radius(5).Cursor(ui.CursorPointer).Tooltip("编辑消息").Label("编辑消息")
				if editBtn.Hovered() {
					editBtn.Background(p.CardHover)
				}
				editBtn.Children(func() {
					svgIcon(c, "edit", 12, p.Subtle)
				})
				if editBtn.Clicked() {
					v.store.Update(func(st *state.State) {
						st.Composer.Input = parsed.CleanText
					})
					v.composerInputHandle.Focus(c)
					v.store.PushToast("已载入输入框以便重新编辑", state.ToastInfo, 2*time.Second)
				}
			}
		})
	})
}

func (v *View) renderAssistantTurn(c *ui.Context, p theme.Palette, snap *viewSnapshot, row *streamRow) {
	msg := &row.msg
	isStreaming := snap.StreamingIDs[msg.ID]
	cached := v.resolveAssistantRowParsed(snap, row)
	parsed := &cached.parsed

	agentKind := snap.Agent.Kind
	if row.isPrior && strings.TrimSpace(row.priorAgentKind) != "" {
		agentKind = row.priorAgentKind
	}
	if agentKind == "" {
		agentKind = msg.AgentID
	}
	// Clean kind label ("Antigravity" / "Codex" / "Hermes" / "Grok Build" / "Claude") — NEVER "Antigravity · WSL"!
	authorLabel := cleanAuthorKindLabel(agentKind)

	ui.Column(c.Key(cached.uiKey)).WidthPercent(100).AlignItems(ui.Start).Gap(8).Children(func() {
		// Attached live process timeline sits cleanly ABOVE assistant message (1:1 Transcript.tsx)
		if len(row.steps) > 0 {
			v.renderProcessTimeline(c, p, snap, row.timelineID, row.steps, &row.tlMeta)
		}

		// Clean author mark ONLY when Transcript.tsx shows it (final reply or first after user),
		// never redundantly on mid-turn commentary, and never with " · WSL"!
		if row.showAuthorMark {
			ui.Row(c).AlignItems(ui.Center).Gap(7).PaddingTop(2).Children(func() {
				if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
					ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Radius(4).Shrink(0)
				} else {
					svgIcon(c, "bot", 15, p.Orange)
				}
				ui.Text(c, authorLabel).FontSize(12.5).FontWeight(650).TextColor(p.Ink).SingleLine()
				if msg.Model != "" {
					ui.Box(c).Padding(1, 6).Radius(5).Background(p.WellBg).Children(func() {
						ui.Text(c, msg.Model).Font("monospace").FontSize(10.5).TextColor(p.Muted).SingleLine()
					})
				}
				if isStreaming {
					theme.LiveSpinner(c, p, 12)
					ui.Text(c, "输出中…").FontSize(11.5).TextColor(p.Blue).SingleLine()
				}
			})
		} else if isStreaming {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				theme.LiveSpinner(c, p, 12)
				ui.Text(c, "输出中…").FontSize(11.5).TextColor(p.Blue).SingleLine()
			})
		}

		// Special assistant body kinds (interrupted / model notice / async questions / standard Markdown)
		switch {
		case parsed.IsInterrupted:
			v.renderInterruptedNotice(c, p, *msg)
		case parsed.IsModelNotice:
			v.renderCollapsibleNoticePill(c, p, "model:"+msg.ID, "模型已切换", parsed.CleanText, "sliders", p.Muted)
		case msg.Delivery == "async" && len(msg.Questions) > 0:
			v.renderAsyncQuestionCard(c, p, *snap, *msg, row.continuedAsyncInput)
		default:
			if parsed.CleanText != "" {
				ui.Column(c).WidthPercent(100).Children(func() {
					if isStreaming {
						markdown.Stream(c, parsed.CleanText, &v.mdOpts)
					} else {
						markdown.View(c, parsed.CleanText, &v.mdOpts)
					}
				})
			}
		}

		// Code review comments card (::code-comment{...})
		if len(parsed.CodeComments) > 0 {
			v.renderCodeCommentsCard(c, p, msg.ID, parsed.CodeComments)
		}

		// Chat Message <-> DBX SQL & plugin/tool linkages (cached per message in linkages.go)
		v.renderMessageLinkages(c, p, snap, *msg, *parsed)

		// Error callout if assistant reported an error
		if strings.TrimSpace(msg.Error) != "" {
			ui.Row(c).
				WidthPercent(100).
				Padding(8, 12).
				Gap(8).
				AlignItems(ui.Center).
				Radius(8).
				Background(p.RedSoft).
				Border(1, p.Red).
				Children(func() {
					svgIcon(c, "x-circle", 14, p.Red)
					ui.Text(c, msg.Error).FontSize(12.5).TextColor(p.Red).Wrap().Grow(1)
				})
		}

		// Inline Image Preview Cards (merged & deduplicated across MEDIA: lines and Markdown image links!)
		if len(cached.asstInlineImgs) > 0 {
			v.renderInlineImageCards(c, p, *snap, msg.ID, cached.asstInlineImgs)
		}

		// Non-image MEDIA: files + message attachments (deduplicated, clickable -> Lightbox / Sidecar!)
		if len(cached.asstSafeAttImgs) > 0 {
			v.renderMessageAttachments(c, p, cached.asstSafeAttImgs, false)
		}
		if len(cached.asstFileChips) > 0 {
			v.renderFileAttachmentChips(c, p, cached.attUIKey, cached.asstFileChips)
		}

		// Footer toolbar: compact meta on intermediate commentary; full toolbar on final reply!
		copyBody := cached.asstCopyBody
		v.renderAssistantFooter(c, p, snap, msg, cached.shortTime, copyBody, row.inlineMeta)

		// Noosphere sync receipt strip beneath final assistant reply (NoosphereSyncReceipt.tsx 1:1)
		if row.noosphereReceipt != nil {
			v.renderNoosphereSyncReceipt(c, p, msg.ID, row.noosphereReceipt)
		}

		// One-click QuickConfirmBar beneath latest final assistant reply asking for confirmation (QuickConfirmBar.tsx 1:1)
		if !row.isPrior && row.isLatest && row.isFinalReply && !isStreaming && v.shouldRenderQuickConfirmBar(snap, msg.ID, copyBody) {
			v.renderQuickConfirmBar(c, p, *snap, *msg, copyBody)
		}
	})
}

// renderLoadingSkeleton draws a clean, zero-jump Braun loading skeleton while session
// messages are being fetched, preventing the jarring flash of empty-session starter buttons.
func (v *View) renderLoadingSkeleton(c *ui.Context, p theme.Palette, snap *viewSnapshot, readingW, padLeft, padRight float32) {
	shimmerBase := ui.Hex("#ECEAE3")
	shimmerMuted := ui.Hex("#F3F1EB")
	if p.Dark {
		shimmerBase = ui.Hex("#23252C")
		shimmerMuted = ui.Hex("#1C1E24")
	}

	ui.Row(c.Key("chat-loading-skeleton")).
		Fill().
		Justify(ui.Center).
		Padding(28, padRight, 24, padLeft).
		Children(func() {
			ui.Column(c).
				Bind(&v.readingColHandle).
				WidthPercent(100).
				MaxWidth(theme.MaxReadingWidth).
				Gap(20).
				Children(func() {
					// Subtle status strip at top
					title := "正在加载对话记录…"
					if snap.HasSession && strings.TrimSpace(snap.Session.Title) != "" {
						title = fmt.Sprintf("正在加载「%s」的对话记录…", snap.Session.Title)
					} else if !snap.Connected {
						title = "正在连接星序服务并加载会话…"
					}
					ui.Row(c).WidthPercent(100).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Padding(4, 0).Children(func() {
						theme.LiveSpinner(c, p, 14)
						ui.Text(c, title).FontSize(12.5).FontWeight(550).TextColor(p.Muted).SingleLine().Ellipsis("…")
					})

					// Skeleton Turn 1: right-aligned user bubble
					ui.Row(c).WidthPercent(100).Justify(ui.End).Children(func() {
						ui.Column(c).
							Width(280).
							Padding(12, 16).
							Gap(8).
							Radius(14).
							Background(shimmerBase).
							Children(func() {
								ui.Box(c).FillWidth().Height(11).Radius(5).Background(shimmerMuted)
								ui.Box(c).Width(170).Height(11).Radius(5).Background(shimmerMuted)
							})
					})

					// Skeleton Turn 2: left-aligned assistant reply
					ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(18, 18).Radius(5).Background(shimmerBase)
							ui.Box(c).Width(96).Height(11).Radius(5).Background(shimmerBase)
						})
						ui.Box(c).WidthPercent(92).Height(12).Radius(5).Background(shimmerBase)
						ui.Box(c).WidthPercent(78).Height(12).Radius(5).Background(shimmerBase)
						ui.Box(c).WidthPercent(64).Height(12).Radius(5).Background(shimmerMuted)
					})

					// Skeleton Turn 3: compact user + assistant follow-up
					ui.Row(c).WidthPercent(100).Justify(ui.End).Children(func() {
						ui.Box(c).Width(210).Height(38).Radius(14).Background(shimmerBase)
					})
					ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
						ui.Box(c).WidthPercent(86).Height(12).Radius(5).Background(shimmerBase)
						ui.Box(c).WidthPercent(55).Height(12).Radius(5).Background(shimmerMuted)
					})
				})
		})
}

func (v *View) renderMessageAttachments(c *ui.Context, p theme.Palette, atts []api.Attachment, alignEnd bool) {
	var gallery []state.LightboxImage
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
		}
	}

	row := ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center)
	if alignEnd {
		row.Justify(ui.End)
	}
	row.Children(func() {
		for i, a := range atts {
			a := a
			if a.IsImage() {
				idx, ok := imgIndexByAtt[i]
				if !ok {
					continue
				}
				bmp := v.getOrFetchBitmap(a.ID, a.URL, nil)
				thumb := ui.Column(c.Key("msg-att-"+a.ID+a.Name)).
					Padding(4).
					Gap(4).
					Radius(10).
					Background(p.CardBg).
					Border(1, p.Border).
					Cursor(ui.CursorPointer).
					Tooltip("查看图片：" + a.Name).
					Label("查看图片：" + a.Name)
				if thumb.Hovered() {
					thumb.Border(1, p.Orange)
				}
				thumb.Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).Size(156, 108).Fit(ui.Contain).Radius(7)
					} else {
						ui.Column(c).
							Size(156, 84).
							Radius(7).
							Background(p.WellBg).
							Justify(ui.Center).
							AlignItems(ui.Center).
							Gap(4).
							Children(func() {
								svgIcon(c, "image", 20, p.Muted)
								ui.Text(c, a.Name).FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…").MaxWidth(136)
							})
					}
					if a.Name != "" {
						ui.Text(c, a.Name).FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…").MaxWidth(152)
					}
				})
				if thumb.Clicked() {
					for gi := range gallery {
						if len(gallery[gi].Bytes) == 0 {
							gallery[gi].Bytes = v.cachedBytesFor(a.ID, a.URL)
						}
					}
					v.openLightbox(gallery, idx)
				}
			} else {
				aCopy := a
				v.renderFileAttachmentChips(c, p, fmt.Sprintf("att-%d-%s", i, a.ID), []extractedFileRef{{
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

func (v *View) renderAssistantFooter(c *ui.Context, p theme.Palette, snap *viewSnapshot, msg *api.Message, shortTime, body string, inlineMeta bool) {
	ui.Row(c).Gap(3).AlignItems(ui.Center).PaddingTop(2).Children(func() {
		if shortTime != "" {
			ui.Text(c, shortTime).Font("monospace").FontSize(11).TextColor(p.Subtle).PaddingRight(6).SingleLine()
		}

		footerIconBtn := func(iconName, label, tip string, accent ui.Color) bool {
			b := ui.Box(c).
				Size(24, 24).
				Center().
				Radius(6).
				Cursor(ui.CursorPointer).
				Tooltip(tip).
				Label(label).
				Shrink(0)
			icCol := p.Subtle
			if accent.A > 0 {
				icCol = accent
			}
			if b.Hovered() {
				b.Background(p.CardHover)
				icCol = p.Ink
			}
			b.Children(func() {
				svgIcon(c, iconName, 13, icCol)
			})
			return b.Clicked()
		}

		if strings.TrimSpace(body) != "" {
			if footerIconBtn("copy", "复制", "复制内容", ui.Color{}) {
				mygo.Clipboard.WriteText(body)
				v.store.PushToast("已复制 Markdown 回复", state.ToastSuccess, 2*time.Second)
			}
		}

		if inlineMeta {
			return
		}

		if strings.TrimSpace(body) != "" {
			if footerIconBtn("chat", "引用", "引用到输入框", ui.Color{}) {
				quoted := quoteMarkdown(body)
				v.store.Update(func(st *state.State) {
					if strings.TrimSpace(st.Composer.Input) == "" {
						st.Composer.Input = quoted + "\n\n"
					} else {
						st.Composer.Input = quoted + "\n\n" + st.Composer.Input
					}
				})
				v.composerInputHandle.Focus(c)
				v.store.PushToast("已引用到输入框", state.ToastInfo, 2*time.Second)
			}

			if footerIconBtn("download", "导出", "导出为 Markdown", ui.Color{}) {
				suggested := sanitizeFilename(snap.Session.Title) + "-reply.md"
				go v.saveOrCopyMarkdown(suggested, body)
			}
			if footerIconBtn("sparkles", "问 AI 网页台", "在右侧 AI 网页台打开", ui.Color{}) {
				v.openSidecar(state.SidecarPreview)
			}
			v.renderFooterLinkageActions(c, p, msg.ID, body)
		}

		if footerIconBtn("git-branch", "分支", "从此回复分叉新会话", ui.Color{}) {
			v.forkSession(*snap, *msg)
		}
	})
}

func (v *View) forkSession(snap viewSnapshot, msg api.Message) {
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
	forkTitle := title + " · 分支"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		created, err := v.client.CreateSession(ctx, api.CreateSessionRequest{
			AgentID:         snap.Session.AgentID,
			Workspace:       snap.Session.Workspace,
			Title:           forkTitle,
			ProjectID:       snap.Session.ProjectID,
			ProjectName:     snap.Session.ProjectName,
			ParentSessionID: snap.Session.ID,
			Provider:        snap.Composer.SelectedProvider,
			Model:           snap.Composer.SelectedModel,
			Effort:          snap.Composer.SelectedEffort,
		})
		if err != nil {
			v.store.PushToast("创建分支会话失败："+err.Error(), state.ToastError, 3*time.Second)
			v.invalidate()
			return
		}
		v.store.Update(func(st *state.State) {
			st.Sessions[created.Key()] = created
		})
		v.selectSession(created.AgentID, created.ID)
		v.store.PushToast("已从当前回复创建分支会话", state.ToastSuccess, 2500*time.Millisecond)
		v.invalidate()
	}()
}

func (v *View) renderEmptyState(c *ui.Context, p theme.Palette, snap *viewSnapshot, readingW, padLeft, padRight float32) {
	ui.Column(c).
		Fill().
		Justify(ui.Center).
		AlignItems(ui.Center).
		Padding(0, padRight, 0, padLeft).
		Children(func() {
			col := ui.Column(c).
				Bind(&v.readingColHandle).
				WidthPercent(100).
				MaxWidth(min(theme.MaxReadingWidth, 680)).
				AlignItems(ui.Center).
				Gap(14)
			if readingW > 0 && readingW < 680 {
				col.Width(readingW)
			}
			col.Children(func() {
				if logo := theme.BrandLogo(p.Dark); logo != nil {
					ui.Image(c, logo).Size(44, 44).Radius(12)
				}
				heading := "开始一次精准工程对话"
				if snap.HasSession && strings.TrimSpace(snap.Session.Title) != "" {
					heading = snap.Session.Title
				}
				ui.Text(c, heading).FontSize(19).FontWeight(700).TextColor(p.Ink)
				ui.Text(c, "输入 / 触发命令面板，输入 @ 提及文件或黑板，或直接拖放截图与代码文件。").
					FontSize(13).
					TextColor(p.Muted).
					Wrap()

				ui.Row(c).Wrap().Gap(8).Justify(ui.Center).PaddingTop(4).Children(func() {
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
						chip := theme.Keycap(c, p, false, 32, func() {
							svgIcon(c, st.icon, 14, p.Orange)
							ui.Text(c, st.label).FontSize(12.5).FontWeight(600).TextColor(p.Ink).SingleLine()
						})
						if chip.Clicked() {
							v.store.Update(func(s *state.State) {
								s.Composer.Input = st.text
								s.Picker.UpdateFromInput(st.text, v.pickerSourcesFromState(s))
							})
							v.composerInputHandle.Focus(c)
						}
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

func (v *View) renderNoospherePriorDivider(c *ui.Context, p theme.Palette, title, agent string) {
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
	ui.Row(c).
		WidthPercent(100).
		Padding(8, 0, 10, 0).
		Gap(10).
		AlignItems(ui.Center).
		Children(func() {
			ui.Box(c).Grow(1).Height(1).Background(p.Border)
			ui.Row(c).
				Padding(3, 10).
				Gap(6).
				Radius(99).
				Background(p.WellBg).
				Border(1, p.Border).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					ui.Text(c, "── "+label+" ──").
						FontSize(11).
						FontWeight(600).
						TextColor(p.Muted).
						SingleLine()
					if meta != "" {
						ui.Text(c, meta).
							FontSize(10.5).
							TextColor(p.Subtle).
							MaxWidth(220).
							SingleLine().
							Ellipsis("…")
					}
				})
			ui.Box(c).Grow(1).Height(1).Background(p.Border)
		})
}
