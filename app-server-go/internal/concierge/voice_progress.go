package concierge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// VoiceProgressTimings configures pacing and anti-spam thresholds for voice-mode progress narration.
type VoiceProgressTimings struct {
	FirstToolDelay           time.Duration
	ThinkingOnlyDelay        time.Duration
	MinStageChangeGap        time.Duration
	SameStageHeartbeat       time.Duration
	MaxConsecutiveHeartbeats int
	MaxCuesPerTurn           int
}

func defaultVoiceProgressTimings() VoiceProgressTimings {
	return VoiceProgressTimings{
		FirstToolDelay:           3000 * time.Millisecond,
		ThinkingOnlyDelay:        6500 * time.Millisecond,
		MinStageChangeGap:        7000 * time.Millisecond,
		SameStageHeartbeat:       20000 * time.Millisecond,
		MaxConsecutiveHeartbeats: 1,
		MaxCuesPerTurn:           12,
	}
}

// SetVoiceProgressTimings overrides non-zero pacing thresholds (primarily for tests).
func (s *Service) SetVoiceProgressTimings(t VoiceProgressTimings) {
	s.mu.Lock()
	s.voiceProgressTimings = t
	s.mu.Unlock()
}

func (s *Service) effectiveVoiceProgressTimingsLocked() VoiceProgressTimings {
	def := defaultVoiceProgressTimings()
	t := s.voiceProgressTimings
	if t.FirstToolDelay > 0 {
		def.FirstToolDelay = t.FirstToolDelay
	}
	if t.ThinkingOnlyDelay > 0 {
		def.ThinkingOnlyDelay = t.ThinkingOnlyDelay
	}
	if t.MinStageChangeGap > 0 {
		def.MinStageChangeGap = t.MinStageChangeGap
	}
	if t.SameStageHeartbeat > 0 {
		def.SameStageHeartbeat = t.SameStageHeartbeat
	}
	if t.MaxConsecutiveHeartbeats > 0 {
		def.MaxConsecutiveHeartbeats = t.MaxConsecutiveHeartbeats
	}
	if t.MaxCuesPerTurn > 0 {
		def.MaxCuesPerTurn = t.MaxCuesPerTurn
	}
	return def
}

type voiceProgressTracker struct {
	turnID     string
	realmKey   string
	watchID    string
	childKey   string
	userText   string
	userIntent string
	source     string
	startedAt  time.Time
	closed     bool
	timings    VoiceProgressTimings

	sawAnyTool     bool
	sawThinking    bool
	latestStage    string
	latestStepKey  string
	latestAct      *WatchActivity
	pendingStage   string
	pendingStepKey string
	pendingAct     *WatchActivity
	seenApprovals  map[string]bool

	cuesEmitted           int
	consecutiveHeartbeats int
	lastEmittedAt         time.Time
	lastEmittedStage      string
	lastEmittedStepKey    string
	lastEmittedText       string
	heartbeatIdx          int

	timer    *time.Timer
	timerSeq uint64
}

func (s *Service) startVoiceProgressTracker(turnID, userText, source string, settings Settings) {
	s.startVoiceProgressTrackerForRealm(turnID, "", userText, source, settings)
}

func (s *Service) startVoiceProgressTrackerForRealm(turnID, realmKey, userText, source string, _ Settings) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stopVoiceProgressLocked()
	timings := s.effectiveVoiceProgressTimingsLocked()
	tr := &voiceProgressTracker{
		turnID:        strings.TrimSpace(turnID),
		realmKey:      strings.TrimSpace(realmKey),
		userText:      strings.TrimSpace(userText),
		userIntent:    extractVoiceUserIntent(userText),
		source:        strings.TrimSpace(source),
		startedAt:     s.now(),
		timings:       timings,
		seenApprovals: map[string]bool{},
	}
	s.voiceProgress = tr
	s.progressCue = nil
	s.armVoiceProgressTimerLocked(tr, timings.ThinkingOnlyDelay)
}

func (s *Service) stopVoiceProgress() {
	s.mu.Lock()
	s.stopVoiceProgressLocked()
	s.mu.Unlock()
}

func (s *Service) stopVoiceProgressForRealm(realmKey string) {
	realmKey = strings.TrimSpace(realmKey)
	s.mu.Lock()
	if s.voiceProgress != nil && (realmKey == "" || s.voiceProgress.realmKey == realmKey) {
		s.stopVoiceProgressLocked()
	}
	s.mu.Unlock()
}

func (s *Service) stopVoiceProgressForTurn(turnID string) {
	turnID = strings.TrimSpace(turnID)
	s.mu.Lock()
	if s.voiceProgress != nil && (turnID == "" || s.voiceProgress.turnID == turnID) {
		s.stopVoiceProgressLocked()
	}
	s.mu.Unlock()
}

func (s *Service) stopVoiceProgressLocked() {
	if s.voiceProgress != nil {
		s.voiceProgress.closed = true
		if s.voiceProgress.timer != nil {
			s.voiceProgress.timer.Stop()
			s.voiceProgress.timer = nil
		}
		s.voiceProgress = nil
	}
	s.progressCue = nil
}

func (s *Service) armVoiceProgressTimerLocked(tr *voiceProgressTracker, delay time.Duration) {
	if tr == nil || tr.closed {
		return
	}
	if tr.timer != nil {
		tr.timer.Stop()
		tr.timer = nil
	}
	if delay < time.Millisecond {
		delay = time.Millisecond
	}
	tr.timerSeq++
	seq := tr.timerSeq
	tr.timer = time.AfterFunc(delay, func() {
		s.onVoiceProgressTimer(tr, seq)
	})
}

func (s *Service) stopTrackerTimerLocked(tr *voiceProgressTracker) {
	if tr == nil {
		return
	}
	tr.timerSeq++
	if tr.timer != nil {
		tr.timer.Stop()
		tr.timer = nil
	}
}

func matchVoiceProgressTracker(tr *voiceProgressTracker, act WatchActivity) bool {
	if tr == nil || tr.closed {
		return false
	}
	if act.ParentKey != "" && act.ParentKey != ParentKeySteward {
		return false
	}
	if tr.turnID != "" && act.TurnID != "" {
		return act.TurnID == tr.turnID
	}
	if tr.watchID != "" && act.WatchID != "" {
		return act.WatchID == tr.watchID
	}
	if tr.childKey != "" && act.ChildKey != "" {
		return act.ChildKey == tr.childKey
	}
	return false
}

// OnWatchProgress receives live tool/command/subagent/thinking/approval signals from
// SessionWatchManager for voice-mode Steward turns and schedules or emits natural Chinese cues.
func (s *Service) OnWatchProgress(ctx context.Context, act WatchActivity) {
	if s == nil {
		return
	}
	meetingSilent := s.isMeetingSilent()

	var cueToPublish *ProgressCueSnapshot

	s.mu.Lock()
	tr := s.voiceProgress
	if !matchVoiceProgressTracker(tr, act) {
		s.mu.Unlock()
		return
	}
	if tr.watchID == "" && act.WatchID != "" {
		tr.watchID = act.WatchID
	}
	if tr.childKey == "" && act.ChildKey != "" {
		tr.childKey = act.ChildKey
	}
	if tr.cuesEmitted >= tr.timings.MaxCuesPerTurn {
		s.stopTrackerTimerLocked(tr)
		s.mu.Unlock()
		return
	}

	kind := strings.ToLower(strings.TrimSpace(act.Kind))
	now := s.now()

	switch kind {
	case "approval":
		apprKey := firstNonEmpty(act.ActivityID, act.Title, act.Summary, "approval")
		if tr.seenApprovals[apprKey] {
			s.mu.Unlock()
			return
		}
		tr.seenApprovals[apprKey] = true
		actCopy := act
		tr.sawAnyTool = true
		tr.latestStage = "approval"
		tr.latestStepKey = "approval:" + apprKey
		tr.latestAct = &actCopy
		tr.pendingStage = ""
		tr.pendingStepKey = ""
		tr.pendingAct = nil
		s.stopTrackerTimerLocked(tr)
		cueToPublish = s.emitVoiceProgressLocked(tr, "approval", "approval:"+apprKey, &actCopy, false, meetingSilent)

	case "thinking":
		tr.sawThinking = true
		if !tr.sawAnyTool && tr.cuesEmitted == 0 && tr.timer == nil {
			rem := tr.startedAt.Add(tr.timings.ThinkingOnlyDelay).Sub(now)
			s.armVoiceProgressTimerLocked(tr, rem)
		}

	default:
		// Ignore low-value internal desktop snapshot PNG reads and silent avatar_display adjustments
		// after progress narration has begun so they do not replace real action summaries.
		if (isInternalSnapshotImageRead(act) || isAvatarDisplayControlCall(act)) && (tr.cuesEmitted > 0 || tr.pendingAct != nil) {
			s.mu.Unlock()
			return
		}
		stage := classifyWatchActivityStage(act)
		stepKey := computeWatchStepKey(stage, act)
		actCopy := act
		tr.sawAnyTool = true

		// Never let a summary-less companion event overwrite an existing rich Chinese summary
		// captured for the pending or latest step within the same short window.
		keepPendingSummary := tr.pendingAct != nil &&
			formatSpokenToolSummary(tr.pendingAct.Summary) != "" &&
			formatSpokenToolSummary(actCopy.Summary) == "" &&
			now.Sub(tr.pendingAct.Timestamp) < 2*time.Second
		if !keepPendingSummary {
			tr.latestStage = stage
			tr.latestStepKey = stepKey
			tr.latestAct = &actCopy
		}

		if tr.cuesEmitted == 0 {
			firstAt := tr.startedAt.Add(tr.timings.FirstToolDelay)
			if now.Before(firstAt) {
				if !keepPendingSummary {
					tr.pendingStage = stage
					tr.pendingStepKey = stepKey
					tr.pendingAct = &actCopy
				}
				s.armVoiceProgressTimerLocked(tr, firstAt.Sub(now))
			} else {
				useStage, useKey, useAct := stage, stepKey, &actCopy
				if keepPendingSummary && tr.pendingAct != nil {
					useStage, useKey, useAct = tr.pendingStage, tr.pendingStepKey, tr.pendingAct
				}
				tr.pendingStage = ""
				tr.pendingStepKey = ""
				tr.pendingAct = nil
				cueToPublish = s.emitVoiceProgressLocked(tr, useStage, useKey, useAct, false, meetingSilent)
				if cueToPublish != nil && tr.cuesEmitted < tr.timings.MaxCuesPerTurn {
					s.armVoiceProgressTimerLocked(tr, tr.timings.SameStageHeartbeat)
				}
			}
		} else if stepKey != tr.lastEmittedStepKey {
			earliestNext := tr.lastEmittedAt.Add(tr.timings.MinStageChangeGap)
			if !now.Before(earliestNext) {
				useStage, useKey, useAct := stage, stepKey, &actCopy
				if keepPendingSummary && tr.pendingAct != nil {
					useStage, useKey, useAct = tr.pendingStage, tr.pendingStepKey, tr.pendingAct
				}
				tr.pendingStage = ""
				tr.pendingStepKey = ""
				tr.pendingAct = nil
				cueToPublish = s.emitVoiceProgressLocked(tr, useStage, useKey, useAct, false, meetingSilent)
				if cueToPublish != nil && tr.cuesEmitted < tr.timings.MaxCuesPerTurn {
					s.armVoiceProgressTimerLocked(tr, tr.timings.SameStageHeartbeat)
				}
			} else {
				if !keepPendingSummary {
					tr.pendingStage = stage
					tr.pendingStepKey = stepKey
					tr.pendingAct = &actCopy
				}
				s.armVoiceProgressTimerLocked(tr, earliestNext.Sub(now))
			}
		} else {
			if tr.pendingStage != "" && !keepPendingSummary {
				tr.pendingStage = ""
				tr.pendingStepKey = ""
				tr.pendingAct = nil
				if stage != "approval" && stage != "thinking" &&
					tr.cuesEmitted < tr.timings.MaxCuesPerTurn &&
					tr.consecutiveHeartbeats < tr.timings.MaxConsecutiveHeartbeats {
					rem := tr.lastEmittedAt.Add(tr.timings.SameStageHeartbeat).Sub(now)
					s.armVoiceProgressTimerLocked(tr, rem)
				}
			}
		}
	}
	s.mu.Unlock()

	if cueToPublish != nil {
		s.publishProgressCue(ctx, *cueToPublish)
	}
}

func (s *Service) onVoiceProgressTimer(tr *voiceProgressTracker, seq uint64) {
	if s == nil {
		return
	}
	meetingSilent := s.isMeetingSilent()

	var cueToPublish *ProgressCueSnapshot

	s.mu.Lock()
	if s.voiceProgress != tr || tr == nil || tr.closed || tr.timerSeq != seq {
		s.mu.Unlock()
		return
	}
	tr.timer = nil
	if tr.cuesEmitted >= tr.timings.MaxCuesPerTurn {
		s.mu.Unlock()
		return
	}

	switch {
	case !tr.sawAnyTool:
		if tr.cuesEmitted == 0 {
			cueToPublish = s.emitVoiceProgressLocked(tr, "thinking", "stage:thinking", nil, false, meetingSilent)
		}

	case tr.cuesEmitted == 0:
		stage := firstNonEmpty(tr.pendingStage, tr.latestStage, "run_tool")
		stepKey := firstNonEmpty(tr.pendingStepKey, tr.latestStepKey, "stage:"+stage)
		act := tr.pendingAct
		if act == nil {
			act = tr.latestAct
		}
		tr.pendingStage = ""
		tr.pendingStepKey = ""
		tr.pendingAct = nil
		cueToPublish = s.emitVoiceProgressLocked(tr, stage, stepKey, act, false, meetingSilent)
		if cueToPublish != nil && tr.cuesEmitted < tr.timings.MaxCuesPerTurn {
			s.armVoiceProgressTimerLocked(tr, tr.timings.SameStageHeartbeat)
		}

	case tr.pendingStage != "" && tr.pendingStepKey != tr.lastEmittedStepKey:
		stage := tr.pendingStage
		stepKey := tr.pendingStepKey
		act := tr.pendingAct
		tr.pendingStage = ""
		tr.pendingStepKey = ""
		tr.pendingAct = nil
		cueToPublish = s.emitVoiceProgressLocked(tr, stage, stepKey, act, false, meetingSilent)
		if cueToPublish != nil && tr.cuesEmitted < tr.timings.MaxCuesPerTurn {
			s.armVoiceProgressTimerLocked(tr, tr.timings.SameStageHeartbeat)
		}

	default:
		if tr.lastEmittedStage != "approval" && tr.lastEmittedStage != "thinking" &&
			tr.consecutiveHeartbeats < tr.timings.MaxConsecutiveHeartbeats {
			cueToPublish = s.emitVoiceProgressLocked(tr, tr.lastEmittedStage, tr.lastEmittedStepKey, tr.latestAct, true, meetingSilent)
			if cueToPublish != nil && tr.cuesEmitted < tr.timings.MaxCuesPerTurn &&
				tr.consecutiveHeartbeats < tr.timings.MaxConsecutiveHeartbeats {
				s.armVoiceProgressTimerLocked(tr, tr.timings.SameStageHeartbeat)
			}
		}
	}
	s.mu.Unlock()

	if cueToPublish != nil {
		s.publishProgressCue(s.appCtx, *cueToPublish)
	}
}

func (s *Service) emitVoiceProgressLocked(tr *voiceProgressTracker, stage string, stepKey string, act *WatchActivity, isHeartbeat bool, meetingSilent bool) *ProgressCueSnapshot {
	if tr == nil || tr.closed || s.voiceProgress != tr {
		return nil
	}
	if tr.cuesEmitted >= tr.timings.MaxCuesPerTurn {
		return nil
	}
	latestSettings := cloneSettings(s.settings)
	if !shouldSpeakForSourceWithMeeting(tr.source, latestSettings, meetingSilent) {
		return nil
	}

	var text string
	if isHeartbeat {
		text = composeVoiceHeartbeatCue(tr.heartbeatIdx, tr.lastEmittedText)
		tr.heartbeatIdx++
		tr.consecutiveHeartbeats++
	} else {
		text = composeVoiceProgressCue(stage, act, tr.userText, tr.userIntent, tr.lastEmittedText)
		tr.consecutiveHeartbeats = 0
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if text == tr.lastEmittedText {
		if tr.consecutiveHeartbeats >= tr.timings.MaxConsecutiveHeartbeats {
			return nil
		}
		text = composeVoiceHeartbeatCue(tr.heartbeatIdx, tr.lastEmittedText)
		tr.heartbeatIdx++
		tr.consecutiveHeartbeats++
	}

	tr.cuesEmitted++
	now := s.now()
	tr.lastEmittedAt = now
	tr.lastEmittedStage = stage
	if stepKey != "" {
		tr.lastEmittedStepKey = stepKey
	} else {
		tr.lastEmittedStepKey = "stage:" + stage
	}
	tr.lastEmittedText = text

	desktopSpeak := true
	mobileSpeak := false
	if strings.EqualFold(strings.TrimSpace(tr.source), "mobile_pwa") {
		desktopSpeak = false
		mobileSpeak = true
	}

	cue := ProgressCueSnapshot{
		ID:                randomID("pcue"),
		TurnID:            tr.turnID,
		WatchID:           tr.watchID,
		Seq:               tr.cuesEmitted,
		Stage:             stage,
		Text:              text,
		ShouldSpeak:       desktopSpeak,
		MobileShouldSpeak: mobileSpeak,
		Source:            tr.source,
		CreatedAt:         now.UTC().Format(time.RFC3339),
	}
	cp := cue
	s.progressCue = &cp
	return &cue
}

func (s *Service) publishProgressCue(ctx context.Context, cue ProgressCueSnapshot) {
	if s.publisher == nil {
		return
	}
	raw, err := json.Marshal(cue)
	if err != nil {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return
	}
	pubCtx := ctx
	if pubCtx == nil || pubCtx.Err() != nil {
		pubCtx = s.appCtx
	}
	if pubCtx == nil || pubCtx.Err() != nil {
		pubCtx = context.Background()
	}
	_ = s.publisher.Publish(pubCtx, "concierge.progress", payload)
}

var (
	voicePolitePrefixes = []string{
		"请", "帮我", "麻烦", "给我", "帮忙", "能不能", "可以", "顺便", "赶紧", "现在", "马上",
	}
	voicePoliteSuffixes = []string{
		"一下", "吧", "啊", "呢", "吗", "哦",
	}
	voiceProgressHeartbeats = []string{
		"还在处理中，再稍等一下就好。",
		"这一步稍微久一点，马上好了。",
		"正在继续执行，快完成了。",
		"还在推进中，请再稍候片刻。",
	}
)

func extractVoiceUserIntent(userText string) string {
	s := strings.TrimSpace(userText)
	if s == "" {
		return ""
	}
	for {
		trimmed := strings.TrimLeft(s, " \t\r\n，,、：:")
		changed := trimmed != s
		s = trimmed
		for _, p := range voicePolitePrefixes {
			if strings.HasPrefix(s, p) {
				s = strings.TrimPrefix(s, p)
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	for {
		trimmed := strings.TrimRight(s, " \t\r\n。！!？?，,；;")
		changed := trimmed != s
		s = trimmed
		for _, suf := range voicePoliteSuffixes {
			if strings.HasSuffix(s, suf) {
				s = strings.TrimSuffix(s, suf)
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) > 12 {
		return string(runes[:12])
	}
	return s
}

func composeVoiceHeartbeatCue(idx int, prevText string) string {
	n := len(voiceProgressHeartbeats)
	for i := 0; i < n; i++ {
		cand := voiceProgressHeartbeats[(idx+i)%n]
		if cand != prevText {
			return cand
		}
	}
	return voiceProgressHeartbeats[0]
}

func classifyWatchActivityStage(act WatchActivity) string {
	kind := strings.ToLower(strings.TrimSpace(act.Kind))
	if kind == "approval" {
		return "approval"
	}
	if kind == "thinking" {
		return "thinking"
	}

	tool := strings.ToLower(strings.TrimSpace(act.ToolName))
	title := strings.ToLower(strings.TrimSpace(act.Title))
	summary := strings.ToLower(strings.TrimSpace(act.Summary))
	cmd := strings.ToLower(strings.TrimSpace(act.Command))
	path := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(act.Path), "\\", "/"))
	query := strings.ToLower(strings.TrimSpace(act.Query))
	url := strings.ToLower(strings.TrimSpace(act.URL))

	toolAndTitle := tool + " " + title
	allText := tool + " " + title + " " + summary + " " + cmd + " " + path + " " + query + " " + url

	if kind == "subagent" || act.SubagentRole != "" || containsAny(tool, "subagent", "invoke_subagent", "spawn_agent", "spawnagent", "collabagent", "delegate_task") {
		return "subagent"
	}

	// Skill loading (e.g., reading SKILL.md)
	if strings.HasSuffix(path, "/skill.md") || path == "skill.md" ||
		(strings.Contains(path, "/skills/") && strings.HasSuffix(path, ".md")) ||
		strings.Contains(cmd, "skill.md") ||
		containsAny(toolAndTitle, "load_skill", "read_skill") {
		return "load_skill"
	}

	// GitLab CI / pipeline operations
	if containsAny(allText, "gitlab", "pipeline", "astrorder-gitlab-ci", "ci_status", "ci-status", "ci/cd", "actions/runs") {
		return "ci_ops"
	}

	// Remote SSH / bastion / cluster operations
	if containsAny(allText, "bastion", "xshell", "securecrt", "putty", "kubectl", "ansible") ||
		hasCommandVerb(cmd, "ssh", "scp") {
		return "remote_ops"
	}

	// Web search / URL lookup (excluding explicit browser open/launch actions)
	if containsAny(toolAndTitle, "search_web", "web_search", "websearch", "read_url_content", "fetch_url", "webfetch", "web_fetch", "google_search", "bing_search") ||
		(url != "" && !isLaunchAction(toolAndTitle, cmd) && containsAny(toolAndTitle, "fetch", "read", "http", "search")) {
		return "web_search"
	}

	// Git operations
	if hasCommandVerb(cmd, "git") || containsAny(toolAndTitle, "git_status", "git_diff", "git_commit", "git_log") {
		return "git_ops"
	}

	// Build / test commands
	if isBuildTestCommand(cmd, summary) {
		return "build_test"
	}

	// Direct execution / launch / browser-desktop control actions (checked before generic inspect_env)
	if isLaunchAction(toolAndTitle, cmd) {
		return "execute_action"
	}

	// Environment / process / desktop inspection
	if isInspectEnvCommand(cmd, toolAndTitle, summary) {
		return "inspect_env"
	}

	// File editing
	if containsAny(toolAndTitle,
		"edit_file", "write_file", "write_to_file", "replace_file", "multi_replace",
		"apply_patch", "filechange", "file_change", "create_file", "delete_file", "str_replace", "insert_text",
	) {
		return "edit_files"
	}

	// Reading / searching local files & context
	if containsAny(toolAndTitle,
		"read_file", "view_file", "find_by_name", "grep_search", "list_dir", "glob", "ripgrep",
		"search_files", "read_resource", "list_resources", "view_code_item",
	) || hasCommandVerb(cmd, "rg", "grep", "find", "cat", "head", "tail", "tree") {
		return "read_context"
	}

	return "run_tool"
}

func hasCommandVerb(cmd string, verbs ...string) bool {
	if cmd == "" {
		return false
	}
	fields := strings.FieldsFunc(cmd, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == ';' || r == '&' || r == '|'
	})
	for _, f := range fields {
		clean := strings.Trim(f, `"'`)
		if idx := strings.LastIndexAny(clean, `/\`); idx >= 0 {
			clean = clean[idx+1:]
		}
		clean = strings.TrimSuffix(clean, ".exe")
		for _, v := range verbs {
			if clean == v {
				return true
			}
		}
	}
	return false
}

func isBuildTestCommand(cmd, summary string) bool {
	if cmd != "" && containsAny(cmd,
		"go test", "go build", "go vet",
		"npm test", "npm run build", "npm run test", "pnpm test", "pnpm build", "yarn test", "yarn build",
		"vitest", "jest", "pytest", "cargo test", "cargo build", "mvn ", "gradle", "tsc", "eslint",
		"vite build", "playwright", "cypress", "deploy-local", "verify-local-release",
	) {
		return true
	}
	if summary != "" && containsAny(summary, "unit test", "package build", "运行测试", "构建和测试") {
		return true
	}
	return false
}

func isLaunchAction(toolAndTitle, cmd string) bool {
	if containsAny(toolAndTitle,
		"browser_open", "browser_navigate", "open_browser", "desktop_launch", "desktop_click",
		"desktop_type", "launch_app", "open_app", "open_url", "im_send", "send_mail",
	) {
		return true
	}
	if cmd == "" {
		return false
	}
	// Explicit launch commands
	if containsAny(cmd, "start-process", "xdg-open", "cmd /c start", "cmd.exe /c start", "explorer.exe") ||
		hasCommandVerb(cmd, "start", "open", "explorer") {
		return true
	}
	// Astrorder browser / desktop action subcommands (excluding status/inspect/list/screenshot)
	if containsAny(cmd, "browser open", "browser navigate", "browser goto", "browser click", "browser fill", "browser type", "browser press", "browser scroll",
		"desktop launch", "desktop open", "desktop app", "desktop click", "desktop type", "desktop press", "desktop hotkey", "desktop shortcut", "desktop scroll", "desktop move", "desktop multi-edit", "desktop multi-select",
		"ext.desktop-control.app", "ext.desktop-control.click", "ext.desktop-control.type",
		"ext.desktop-control.shortcut", "ext.desktop-control.scroll", "ext.desktop-control.multi_edit", "ext.desktop-control.multi_select",
		"desktop-control app", "desktop-control click", "desktop-control type",
		"desktop-control shortcut", "desktop-control scroll", "desktop-control move", "desktop-control multi_edit", "desktop-control multi_select") {
		return true
	}
	// Direct browser/app binary invocation with URL/launch (not env-check commands like where/which/tasklist/get-process)
	if !isInspectEnvVerb(cmd) && containsAny(cmd, "chrome.exe", "msedge.exe", "firefox.exe", "wechat.exe", "dingtalk.exe", "cloudmusic.exe", "qqmusic.exe") {
		return true
	}
	return false
}

func isInspectEnvVerb(cmd string) bool {
	if cmd == "" {
		return false
	}
	if hasCommandVerb(cmd, "which", "where", "ps", "tasklist", "get-process", "get-service", "get-command", "pgrep", "uname", "whoami", "hostname", "env", "printenv", "systeminfo", "sw_vers", "wslpath") {
		return true
	}
	if containsAny(cmd, "command -v", " --version", "get-itemproperty", "test-path") {
		return true
	}
	return false
}

func isInspectEnvCommand(cmd, toolAndTitle, summary string) bool {
	if isInspectEnvVerb(cmd) {
		return true
	}
	if containsAny(cmd, "desktop status", "desktop displays", "desktop snapshot", "desktop windows", "desktop list", "desktop inspect", "desktop screenshot", "desktop visual-check", "desktop tree",
		"ext.desktop-control.snapshot", "ext.desktop-control.screenshot", "ext.desktop-control.visual_check",
		"ext.desktop-control.displays", "ext.desktop-control.status",
		"desktop-control snapshot", "desktop-control screenshot", "desktop-control visual_check",
		"desktop-control displays", "desktop-control status",
		"browser status", "browser snapshot", "browser diagnostics", "browser tabs", "status", "check") &&
		!isLaunchAction(toolAndTitle, cmd) {
		return true
	}
	if containsAny(toolAndTitle, "desktop_inspect", "desktop_screenshot", "desktop_status", "check_env", "inspect_env") {
		return true
	}
	if containsAny(summary, "check env", "check browser", "检查环境", "检查电脑环境") {
		return true
	}
	return false
}

func detectSkillLabel(act *WatchActivity) string {
	if act == nil {
		return ""
	}
	haystack := strings.ToLower(strings.ReplaceAll(act.Path+" "+act.Command+" "+act.Title+" "+act.Summary, "\\", "/"))
	skills := []struct {
		needle string
		label  string
	}{
		{"astrorder-desktop-control", "桌面控制工具"},
		{"astrorder-browser", "浏览器工具"},
		{"astrorder-gitlab-ci", "流水线工具"},
		{"astrorder-im-bridge", "消息通道工具"},
		{"astrorder-bastion-ssh", "远程运维工具"},
		{"astrorder-web-sentinel", "网页哨兵工具"},
		{"agently-mail", "邮件工具"},
		{"astrorder-sessions", "会话管理工具"},
		{"astrorder-colab-compute", "算力工具"},
	}
	for _, sk := range skills {
		if strings.Contains(haystack, sk.needle) {
			return sk.label
		}
	}
	return ""
}

func detectWellKnownTarget(act *WatchActivity, userText string) string {
	var sources []string
	if act != nil {
		sources = append(sources, act.URL+" "+act.Command+" "+act.Summary+" "+act.Title+" "+act.Query)
	}
	if userText != "" {
		sources = append(sources, userText)
	}

	// Specific sites & apps MUST come before generic browser names (chrome/msedge)
	// so e.g. `chrome.exe https://www.bilibili.com` resolves to "哔哩哔哩".
	targets := []struct {
		label   string
		needles []string
	}{
		{"哔哩哔哩", []string{"bilibili", "b站", "哔哩哔哩"}},
		{"网易云音乐", []string{"cloudmusic", "netease", "网易云音乐", "网易云"}},
		{"QQ音乐", []string{"qqmusic", "qq音乐"}},
		{"Spotify", []string{"spotify"}},
		{"微信", []string{"wechat", "weixin", "微信"}},
		{"钉钉", []string{"dingtalk", "钉钉"}},
		{"飞书", []string{"feishu", "lark", "飞书"}},
		{"GitHub", []string{"github"}},
		{"GitLab", []string{"gitlab"}},
		{"抖音", []string{"douyin", "抖音"}},
		{"知乎", []string{"zhihu", "知乎"}},
		{"小红书", []string{"xiaohongshu", "小红书"}},
		{"YouTube", []string{"youtube"}},
		{"百度", []string{"baidu", "百度"}},
		{"淘宝", []string{"taobao", "淘宝"}},
		{"京东", []string{"jd.com", "京东"}},
		{"微博", []string{"weibo", "微博"}},
		{"浏览器", []string{"chrome", "msedge", "edge", "firefox", "safari", "浏览器"}},
	}

	for _, src := range sources {
		lower := strings.ToLower(src)
		if strings.TrimSpace(lower) == "" {
			continue
		}
		for _, t := range targets {
			if containsAny(lower, t.needles...) {
				return t.label
			}
		}
	}
	return ""
}

func isAvatarDisplayControlCall(act WatchActivity) bool {
	haystack := strings.ToLower(act.ToolName + " " + act.Title + " " + act.Command)
	return containsAny(haystack, "avatar_display", "concierge/avatar/display")
}

func isInternalSnapshotImageRead(act WatchActivity) bool {
	tool := strings.ToLower(strings.TrimSpace(act.ToolName))
	if !containsAny(tool, "read_file", "view_file") {
		return false
	}
	haystack := strings.ToLower(strings.ReplaceAll(act.Path+" "+act.Title+" "+act.Summary, "\\", "/"))
	return containsAny(haystack, "desktop-control-snapshot-", "astrorder-ext-images/")
}

func computeWatchStepKey(stage string, act WatchActivity) string {
	if stage == "approval" || stage == "thinking" {
		return "stage:" + stage
	}
	if spoken := formatSpokenToolSummary(act.Summary); spoken != "" {
		return "summary:" + spoken
	}
	return "stage:" + stage
}

// formatSpokenToolSummary converts a clean Chinese toolSummary (e.g. "切换到网易云音乐窗口",
// "在网易云音乐搜索 DJ 音乐", "点击播放劲爆DJ热播歌单") into a natural short spoken progress sentence.
// Returns "" when summary is empty, non-Chinese, overly long, or contains technical/code noise.
func formatSpokenToolSummary(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.ContainsAny(s, "\r\n`{}[]\\|;&<>") {
		return ""
	}
	lower := strings.ToLower(s)
	if containsAny(lower, "http://", "https://", "/home/", "/tmp/", "c:/", " --", ".exe", ".png", ".jpg", ".json", ".go", ".ts", ".js") {
		return ""
	}
	cjkCount := 0
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			cjkCount++
		}
	}
	if cjkCount < 2 {
		return ""
	}
	for _, prefix := range []string{"正在", "已运行", "已经", "已", "开始", "去"} {
		if strings.HasPrefix(s, prefix) {
			trimmed := strings.TrimSpace(strings.TrimPrefix(s, prefix))
			if len([]rune(trimmed)) >= 2 {
				s = trimmed
			}
		}
	}
	s = strings.TrimRight(strings.TrimSpace(s), "。！!？?.,…；;：:")
	runes := []rune(s)
	if len(runes) < 2 || len(runes) > 26 {
		return ""
	}
	if len(runes) > 20 {
		s = string(runes[:20])
	}
	if strings.HasPrefix(s, "在") {
		return "正" + s + "。"
	}
	return "正在" + s + "。"
}

func composeVoiceProgressCue(stage string, act *WatchActivity, userText, userIntent, _ string) string {
	if stage == "approval" {
		return "有一步操作需要你确认一下。"
	}
	if stage == "thinking" {
		return "我在整理思路，马上回答你。"
	}
	// Prefer the Agent's real concise Chinese toolSummary whenever available so the user hears
	// the exact step happening right now (e.g. "正在切换到网易云音乐窗口。", "正在点击播放劲爆DJ热播歌单。").
	if act != nil {
		if spoken := formatSpokenToolSummary(act.Summary); spoken != "" {
			return spoken
		}
	}
	switch stage {
	case "load_skill":
		if label := detectSkillLabel(act); label != "" {
			return fmt.Sprintf("正在准备%s，稍等一下。", label)
		}
		return "正在准备相关工具，稍等一下。"

	case "inspect_env":
		return "正在检查电脑环境，稍等一下。"

	case "execute_action":
		if target := detectWellKnownTarget(act, userText); target != "" {
			return fmt.Sprintf("正在帮你打开%s，马上好。", target)
		}
		if userIntent != "" && len([]rune(userIntent)) <= 10 &&
			(strings.HasPrefix(userIntent, "打开") || strings.HasPrefix(userIntent, "启动") ||
				strings.HasPrefix(userIntent, "播放") || strings.HasPrefix(userIntent, "切到")) {
			return fmt.Sprintf("正在帮你%s，马上好。", userIntent)
		}
		return "正在帮你执行操作，马上好。"

	case "web_search":
		return "正在帮你联网查资料，稍等一下。"

	case "ci_ops":
		return "正在查看流水线状态，稍等一下。"

	case "remote_ops":
		return "正在连接远程主机排查，稍等一下。"

	case "build_test":
		return "正在运行构建和测试，请稍候。"

	case "git_ops":
		return "正在查看代码仓库状态，稍等一下。"

	case "edit_files":
		return "正在修改相关文件，稍等一下。"

	case "read_context":
		return "正在查看相关资料，稍等一下。"

	case "subagent":
		return "已安排助手协助处理，稍等一下。"

	default: // run_tool
		return "正在处理你的请求，稍等一下。"
	}
}
