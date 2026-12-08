package websentinel

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/imbridge"
	"astrorder.dev/app-server/internal/pluginhost"
	"astrorder.dev/app-server/internal/settingsapi"
)

var templateTokenRe = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}`)

// Service manages pairing tokens, browser extension event ingestion, downstream
// Agent/Bot/Todo/DynamicIsland/IM dispatch, and observability for Web Sentinel.
type Service struct {
	options Options
	storage *pluginhost.Storage
	logger  *slog.Logger

	mu                sync.Mutex
	pluginEnabled     bool
	tokenHash         string
	tokenMeta         tokenMeta
	events            []EventRecord
	series            map[string]TrackedItem
	pendingCmds       []RemoteCommand
	cmdWaiters        map[string]*pendingCommandWaiter
	pollWaiters       []chan struct{}
	lastExtensionSeen time.Time
	extensionTabs     []BrowserTabSummary
}

// NewService constructs the builtin Web Sentinel service.
func NewService(opts Options) *Service {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	st := pluginhost.NewStorage(opts.Store, "")
	s := &Service{
		options:       opts,
		storage:       st,
		logger:        logger,
		pluginEnabled: true,
		events:        []EventRecord{},
		series:        map[string]TrackedItem{},
		cmdWaiters:    map[string]*pendingCommandWaiter{},
	}
	ctx := context.Background()
	if enabled, err := st.IsEnabled(ctx, PluginID, true); err == nil {
		s.pluginEnabled = enabled
	}
	s.loadPersisted(ctx)
	s.loadSeriesLocked(ctx)
	return s
}

// OnEnabledChanged reacts to plugin enable/disable toggles from Plugin Manager.
func (s *Service) OnEnabledChanged(_ context.Context, enabled bool) {
	s.mu.Lock()
	s.pluginEnabled = enabled
	s.mu.Unlock()
}

func (s *Service) isEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pluginEnabled
}

func (s *Service) loadPersisted(ctx context.Context) {
	if s.storage == nil {
		return
	}
	if kv, err := s.storage.GetKV(ctx, PluginID); err == nil && kv != nil {
		if raw, ok := kv[kvEventsKey]; ok && raw != nil {
			if encoded, err := json.Marshal(raw); err == nil {
				var list []EventRecord
				if json.Unmarshal(encoded, &list) == nil {
					if len(list) > maxPersistedEvents {
						list = list[:maxPersistedEvents]
					}
					s.events = list
				}
			}
		}
		if raw, ok := kv[kvTokenMetaKey]; ok && raw != nil {
			if encoded, err := json.Marshal(raw); err == nil {
				var meta tokenMeta
				if json.Unmarshal(encoded, &meta) == nil {
					s.tokenMeta = meta
				}
			}
		}
	}
	if secrets, err := s.storage.GetRawSecrets(ctx, PluginID); err == nil && secrets != nil {
		if hash := strings.TrimSpace(secrets[secretPairingHash]); hash != "" {
			s.tokenHash = hash
		}
	}
}

func (s *Service) persistEventsLocked(ctx context.Context) {
	if s.storage == nil {
		return
	}
	_, _ = s.storage.SetKV(ctx, PluginID, map[string]any{kvEventsKey: s.events}, false)
}

func generatePairingToken() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "wsnt_" + hex.EncodeToString(raw[:]), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

func maskToken(token string) string {
	trimmed := strings.TrimSpace(token)
	if len(trimmed) <= 14 {
		return "wsnt_••••"
	}
	return trimmed[:11] + "••••" + trimmed[len(trimmed)-4:]
}

func randomEventID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "wse_" + hex.EncodeToString(b[:])
}

// EnsureToken returns the existing pairing token or creates a new one if none is configured.
func (s *Service) EnsureToken(ctx context.Context) (string, tokenMeta, error) {
	s.mu.Lock()
	existingHash := s.tokenHash
	meta := s.tokenMeta
	s.mu.Unlock()

	if existingHash != "" && s.storage != nil {
		if secrets, err := s.storage.GetRawSecrets(ctx, PluginID); err == nil {
			if raw := strings.TrimSpace(secrets[secretPairingToken]); raw != "" {
				return raw, meta, nil
			}
		}
	}
	return s.RotateToken(ctx)
}

// RevealToken returns the currently active pairing token for authenticated Astrorder UI copy.
func (s *Service) RevealToken(ctx context.Context) (string, tokenMeta, bool, error) {
	s.mu.Lock()
	existingHash := s.tokenHash
	meta := s.tokenMeta
	s.mu.Unlock()
	if existingHash == "" || s.storage == nil {
		return "", tokenMeta{}, false, nil
	}
	secrets, err := s.storage.GetRawSecrets(ctx, PluginID)
	if err != nil {
		return "", tokenMeta{}, false, err
	}
	raw := strings.TrimSpace(secrets[secretPairingToken])
	if raw == "" {
		return "", tokenMeta{}, false, nil
	}
	return raw, meta, true, nil
}

// RotateToken generates a brand new pairing token and immediately invalidates any prior token.
func (s *Service) RotateToken(ctx context.Context) (string, tokenMeta, error) {
	token, err := generatePairingToken()
	if err != nil {
		return "", tokenMeta{}, fmt.Errorf("generate pairing token: %w", err)
	}
	digest := hashToken(token)
	meta := tokenMeta{
		Preview:   maskToken(token),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if s.storage != nil {
		if err := s.storage.SetSecrets(ctx, PluginID, map[string]string{
			secretPairingToken: token,
			secretPairingHash:  digest,
		}); err != nil {
			return "", tokenMeta{}, err
		}
		_, _ = s.storage.SetKV(ctx, PluginID, map[string]any{kvTokenMetaKey: meta}, false)
	}
	s.mu.Lock()
	s.tokenHash = digest
	s.tokenMeta = meta
	s.mu.Unlock()
	return token, meta, nil
}

// RevokeToken deletes the active pairing token so all paired extensions must re-pair.
func (s *Service) RevokeToken(ctx context.Context) error {
	if s.storage != nil {
		_ = s.storage.SetSecrets(ctx, PluginID, map[string]string{
			secretPairingToken: "",
			secretPairingHash:  "",
		})
		_, _ = s.storage.SetKV(ctx, PluginID, map[string]any{kvTokenMetaKey: nil}, false)
	}
	s.mu.Lock()
	s.tokenHash = ""
	s.tokenMeta = tokenMeta{}
	s.mu.Unlock()
	return nil
}

// VerifyToken validates a candidate pairing token in constant time.
func (s *Service) VerifyToken(candidate string) bool {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" {
		return false
	}
	s.mu.Lock()
	expected := s.tokenHash
	s.mu.Unlock()
	if expected == "" {
		return false
	}
	actual := hashToken(trimmed)
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}

// Overview returns status, pairing metadata, stats, and recent captured events.
func (s *Service) Overview(ctx context.Context) Overview {
	s.mu.Lock()
	enabled := s.pluginEnabled
	configured := s.tokenHash != ""
	meta := s.tokenMeta
	eventsCopy := append([]EventRecord(nil), s.events...)
	s.mu.Unlock()

	todayPrefix := time.Now().Format("2006-01-02")
	stats := Stats{TotalEvents: len(eventsCopy)}
	for _, ev := range eventsCopy {
		if len(ev.Timestamp) >= 10 && ev.Timestamp[:10] == todayPrefix {
			stats.TodayEvents++
		}
		if ev.AuthExpired || ev.Source == "auth_expired" {
			stats.AuthAlerts++
		}
		for _, act := range ev.Actions {
			if act.Status != "ok" {
				continue
			}
			switch act.Kind {
			case "agent":
				stats.AgentRuns++
			case "todo":
				stats.TodosCreated++
			case "im":
				stats.IMPushes++
			}
		}
	}

	distDir := s.resolveExtensionDistDir()
	zipReady := distDir != ""
	extOnline, extLastSeen, extTabs := s.ExtensionStatus()
	s.mu.Lock()
	seriesCount := len(s.series)
	s.mu.Unlock()

	var botInfo *PluginBotInfo
	if s.options.BotController != nil {
		if info, err := s.options.BotController.GetPluginBot(ctx, PluginID); err == nil {
			botInfo = info
		}
	}

	return Overview{
		PluginEnabled:         enabled,
		TokenConfigured:       configured,
		TokenPreview:          meta.Preview,
		TokenCreatedAt:        meta.CreatedAt,
		ServerURL:             strings.TrimRight(strings.TrimSpace(s.options.ServerURL), "/"),
		BridgeBasePath:        BridgePrefix,
		ExtensionUnpackedPath: distDir,
		ExtensionZipReady:     zipReady,
		ExtensionOnline:       extOnline,
		ExtensionLastSeen:     extLastSeen,
		ExtensionTabs:         extTabs,
		TrackedSeriesCount:    seriesCount,
		Bot:                   botInfo,
		Stats:                 stats,
		RecentEvents:          eventsCopy,
	}
}

// ListEvents returns up to limit recent captured events.
func (s *Service) ListEvents(limit int) []EventRecord {
	if limit <= 0 || limit > maxPersistedEvents {
		limit = 50
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) <= limit {
		return append([]EventRecord(nil), s.events...)
	}
	return append([]EventRecord(nil), s.events[:limit]...)
}

// ClearEvents wipes the stored event history.
func (s *Service) ClearEvents(ctx context.Context) {
	s.mu.Lock()
	s.events = []EventRecord{}
	s.persistEventsLocked(ctx)
	s.mu.Unlock()
}

// ListTargets returns available Agents, Sessions, Bots, and IM Channels for the browser extension UI.
func (s *Service) ListTargets(ctx context.Context) TargetsResponse {
	resp := TargetsResponse{
		DefaultWorkspace: strings.TrimSpace(s.options.DefaultWorkspace),
		Agents:           []AgentTarget{},
		Sessions:         []SessionTarget{},
		Bots:             []BotTarget{},
		IMChannels:       []IMChannelTarget{},
	}

	if s.options.Store != nil {
		if agents, err := s.options.Store.ListAgents(ctx); err == nil {
			for _, a := range agents {
				id := strings.TrimSpace(stringField(a, "id"))
				if id == "" {
					continue
				}
				name := strings.TrimSpace(stringField(a, "name"))
				if name == "" {
					name = id
				}
				resp.Agents = append(resp.Agents, AgentTarget{
					ID:        id,
					Name:      name,
					Kind:      strings.TrimSpace(stringField(a, "kind")),
					Workspace: strings.TrimSpace(stringField(a, "workspace")),
				})
			}
		}
		if sessions, err := s.options.Store.ListSessions(ctx, ""); err == nil {
			sort.SliceStable(sessions, func(i, j int) bool {
				return stringField(sessions[i], "updated_at") > stringField(sessions[j], "updated_at")
			})
			for _, sess := range sessions {
				aid := strings.TrimSpace(stringField(sess, "agent_id"))
				sid := strings.TrimSpace(stringField(sess, "id"))
				if aid == "" || sid == "" {
					continue
				}
				if boolField(sess, "ephemeral") {
					continue
				}
				title := strings.TrimSpace(stringField(sess, "title"))
				if title == "" {
					title = sid
				}
				resp.Sessions = append(resp.Sessions, SessionTarget{
					Key:       aid + "::" + sid,
					AgentID:   aid,
					SessionID: sid,
					Title:     title,
					Workspace: strings.TrimSpace(stringField(sess, "workspace")),
					UpdatedAt: strings.TrimSpace(stringField(sess, "updated_at")),
				})
				if len(resp.Sessions) >= 60 {
					break
				}
			}
		}
	}

	if s.options.BotDispatcher != nil {
		if bots, err := s.options.BotDispatcher.ListBots(ctx); err == nil {
			resp.Bots = bots
		}
	}

	if s.options.IM != nil {
		for _, ch := range s.options.IM.ShareTargets(ctx) {
			resp.IMChannels = append(resp.IMChannels, IMChannelTarget{
				Channel:       ch.Channel,
				Label:         ch.Label,
				Ready:         ch.Ready,
				State:         ch.State,
				DefaultTarget: ch.DefaultTarget,
			})
		}
	}

	return resp
}

// RenderTemplate substitutes {{...}} variables safely from an incoming capture event.
func RenderTemplate(tmpl string, req IngestEventRequest) string {
	trimmed := strings.TrimSpace(tmpl)
	if trimmed == "" {
		return ""
	}
	vars := map[string]string{
		"rule.id":      strings.TrimSpace(req.RuleID),
		"rule.name":    nonEmpty(strings.TrimSpace(req.RuleName), "网页哨兵规则"),
		"page.url":     strings.TrimSpace(req.PageURL),
		"page.title":   nonEmpty(strings.TrimSpace(req.PageTitle), strings.TrimSpace(req.PageURL)),
		"source":       nonEmpty(strings.TrimSpace(req.Source), "dom"),
		"diff.summary": buildEventSummary(req),
		"diff.before":  strings.TrimSpace(req.Diff.Before),
		"diff.after":   strings.TrimSpace(req.Diff.After),
		"diff.added":   strings.Join(req.Diff.AddedItems, "\n- "),
		"diff.removed": strings.Join(req.Diff.RemovedItems, "\n- "),
		"raw_text":     strings.TrimSpace(req.RawText),
		"timestamp":    nonEmpty(strings.TrimSpace(req.Timestamp), time.Now().Format("2006-01-02 15:04:05")),
	}
	if len(req.Diff.AddedItems) > 0 {
		vars["diff.added"] = "- " + strings.Join(req.Diff.AddedItems, "\n- ")
	}
	if len(req.Diff.RemovedItems) > 0 {
		vars["diff.removed"] = "- " + strings.Join(req.Diff.RemovedItems, "\n- ")
	}
	if req.Diff.NumericDelta != nil {
		vars["diff.delta"] = strconv.FormatFloat(*req.Diff.NumericDelta, 'f', -1, 64)
	}
	if req.Diff.NumericBefore != nil {
		vars["diff.numeric_before"] = strconv.FormatFloat(*req.Diff.NumericBefore, 'f', -1, 64)
	}
	if req.Diff.NumericAfter != nil {
		vars["diff.numeric_after"] = strconv.FormatFloat(*req.Diff.NumericAfter, 'f', -1, 64)
	}
	for k, v := range req.Fields {
		vars["fields."+strings.TrimSpace(k)] = strings.TrimSpace(v)
	}

	return templateTokenRe.ReplaceAllStringFunc(trimmed, func(match string) string {
		sub := templateTokenRe.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		if val, ok := vars[sub[1]]; ok {
			return val
		}
		return ""
	})
}

func buildEventSummary(req IngestEventRequest) string {
	if s := strings.TrimSpace(req.Diff.Summary); s != "" {
		return s
	}
	if req.AuthExpired || req.Source == "auth_expired" {
		return fmt.Sprintf("检测到页面登录状态已过期，需要重新登录：%s", nonEmpty(req.PageTitle, req.PageURL))
	}
	if len(req.Diff.AddedItems) > 0 {
		preview := req.Diff.AddedItems[0]
		if len(req.Diff.AddedItems) == 1 {
			return fmt.Sprintf("新增 1 项：%s", truncateRunes(preview, 80))
		}
		return fmt.Sprintf("新增 %d 项：%s 等", len(req.Diff.AddedItems), truncateRunes(preview, 60))
	}
	if req.Diff.NumericBefore != nil && req.Diff.NumericAfter != nil {
		return fmt.Sprintf("数值由 %g 变为 %g", *req.Diff.NumericBefore, *req.Diff.NumericAfter)
	}
	if strings.TrimSpace(req.Diff.After) != "" {
		return truncateRunes(strings.TrimSpace(req.Diff.After), 120)
	}
	if strings.TrimSpace(req.RawText) != "" {
		return truncateRunes(strings.TrimSpace(req.RawText), 120)
	}
	return fmt.Sprintf("捕获到网页变动（%s）", nonEmpty(req.PageTitle, req.PageURL))
}

func buildDefaultAgentPrompt(req IngestEventRequest) string {
	var b strings.Builder
	ruleName := nonEmpty(strings.TrimSpace(req.RuleName), "网页哨兵捕获")
	b.WriteString(fmt.Sprintf("【网页哨兵 · %s】\n", ruleName))
	if req.PageTitle != "" {
		b.WriteString(fmt.Sprintf("- 页面标题：%s\n", req.PageTitle))
	}
	if req.PageURL != "" {
		b.WriteString(fmt.Sprintf("- 页面地址：%s\n", req.PageURL))
	}
	b.WriteString(fmt.Sprintf("- 变更摘要：%s\n", buildEventSummary(req)))
	if len(req.Diff.AddedItems) > 0 {
		b.WriteString("\n新增条目：\n")
		for _, item := range req.Diff.AddedItems {
			b.WriteString("- " + item + "\n")
		}
	}
	if len(req.Diff.RemovedItems) > 0 {
		b.WriteString("\n移除条目：\n")
		for _, item := range req.Diff.RemovedItems {
			b.WriteString("- " + item + "\n")
		}
	}
	if len(req.Fields) > 0 {
		b.WriteString("\n提取字段：\n")
		keys := make([]string, 0, len(req.Fields))
		for k := range req.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(fmt.Sprintf("- %s：%s\n", k, req.Fields[k]))
		}
	}
	if strings.TrimSpace(req.RawText) != "" {
		b.WriteString("\n捕获内容摘录：\n")
		b.WriteString(truncateRunes(strings.TrimSpace(req.RawText), 3000))
		b.WriteString("\n")
	}
	b.WriteString("\n请帮我梳理重点、判断优先级并给出处理建议。")
	return b.String()
}

// IngestEvent processes a captured browser event and runs all configured Astrorder actions.
func (s *Service) IngestEvent(ctx context.Context, req IngestEventRequest) (EventRecord, error) {
	if !s.isEnabled() {
		return EventRecord{}, ErrDisabled
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(req.Timestamp) == "" {
		req.Timestamp = now
	}
	if strings.TrimSpace(req.Source) == "" {
		if req.AuthExpired {
			req.Source = "auth_expired"
		} else {
			req.Source = "dom"
		}
	}
	ruleName := nonEmpty(strings.TrimSpace(req.RuleName), "网页哨兵")
	summary := buildEventSummary(req)

	record := EventRecord{
		ID:          randomEventID(),
		RuleID:      strings.TrimSpace(req.RuleID),
		RuleName:    ruleName,
		Source:      strings.TrimSpace(req.Source),
		PageURL:     strings.TrimSpace(req.PageURL),
		PageTitle:   strings.TrimSpace(req.PageTitle),
		Summary:     summary,
		Diff:        req.Diff,
		Fields:      req.Fields,
		ScrapeRows:  req.ScrapeRows,
		ScrapePages: req.ScrapePages,
		AuthExpired: req.AuthExpired || req.Source == "auth_expired",
		Actions:     []ActionOutcome{},
		Timestamp:   req.Timestamp,
	}

	// 1. Optional screenshot persistence into Astrorder attachments
	if rawShot := strings.TrimSpace(req.ScreenshotBase64); rawShot != "" && s.options.AttachmentSaver != nil {
		if imgBytes, mediaType, err := decodeBase64Image(rawShot); err == nil && len(imgBytes) > 0 {
			ext := ".png"
			if mediaType == "image/jpeg" {
				ext = ".jpg"
			} else if mediaType == "image/webp" {
				ext = ".webp"
			}
			fileName := fmt.Sprintf("web-sentinel-%s%s", record.ID, ext)
			if saved, saveErr := s.options.AttachmentSaver(ctx, fileName, mediaType, imgBytes); saveErr == nil && saved != nil {
				record.AttachmentID = stringField(saved, "id")
				record.ScreenshotURL = stringField(saved, "url")
			} else if saveErr != nil {
				s.logger.Warn("web-sentinel failed to save screenshot attachment", "error", saveErr)
			}
		}
	}

	// 1b. Optional scraped structured dataset attachment (JSON / CSV / Markdown)
	if rawData := req.DataFileContent; strings.TrimSpace(rawData) != "" && s.options.AttachmentSaver != nil {
		dataBytes := []byte(rawData)
		if len(dataBytes) <= maxScreenshotBytes {
			mediaType := strings.TrimSpace(req.DataFileType)
			if mediaType == "" {
				mediaType = "application/json"
			}
			fileName := strings.TrimSpace(req.DataFileName)
			if fileName == "" {
				ext := ".json"
				if mediaType == "text/csv" {
					ext = ".csv"
				} else if mediaType == "text/markdown" {
					ext = ".md"
				}
				fileName = fmt.Sprintf("web-sentinel-scrape-%s%s", record.ID, ext)
			}
			if saved, saveErr := s.options.AttachmentSaver(ctx, fileName, mediaType, dataBytes); saveErr == nil && saved != nil {
				record.DataFileID = stringField(saved, "id")
				record.DataFileName = nonEmpty(stringField(saved, "name"), fileName)
				record.DataFileURL = stringField(saved, "url")
			} else if saveErr != nil {
				s.logger.Warn("web-sentinel failed to save scraped dataset attachment", "error", saveErr)
			}
		}
	}

	var triggeredSessionKey string
	var triggeredAgentID string
	var triggeredSessionID string

	// 2. Execute Agent / Bot action first so Dynamic Island can deep-link into the session if created
	if req.Actions.Agent != nil && req.Actions.Agent.Enabled {
		outcome := s.executeAgentAction(ctx, req, record)
		record.Actions = append(record.Actions, outcome)
		if outcome.Status == "ok" && outcome.SessionKey != "" {
			triggeredSessionKey = outcome.SessionKey
			if parts := strings.SplitN(triggeredSessionKey, "::", 2); len(parts) == 2 {
				triggeredAgentID = parts[0]
				triggeredSessionID = parts[1]
			}
		}
	}

	// 3. Execute Personal Todo action ("待我决策")
	if req.Actions.Todo != nil && req.Actions.Todo.Enabled {
		outcome := s.executeTodoAction(ctx, req, record)
		record.Actions = append(record.Actions, outcome)
	}

	// 3b. Optional default Office Command Center auto-routing (silent triage for OA approval events)
	if hubOutcome := s.maybeRouteToOfficeHub(ctx, req, record, triggeredSessionKey); hubOutcome != nil {
		record.Actions = append(record.Actions, *hubOutcome)
		if triggeredSessionKey == "" && hubOutcome.Status == "ok" && hubOutcome.SessionKey != "" {
			triggeredSessionKey = hubOutcome.SessionKey
			if parts := strings.SplitN(triggeredSessionKey, "::", 2); len(parts) == 2 {
				triggeredAgentID = parts[0]
				triggeredSessionID = parts[1]
			}
		}
	}

	// 4. Execute Dynamic Island / Desktop Notification action
	if req.Actions.DynamicIsland != nil && req.Actions.DynamicIsland.Enabled {
		outcome := s.executeDynamicIslandAction(ctx, req, record, triggeredAgentID, triggeredSessionID)
		record.Actions = append(record.Actions, outcome)
	}

	// 5. Execute IM Bridge action (WeChat / DingTalk / Telegram)
	if req.Actions.IM != nil && req.Actions.IM.Enabled {
		outcome := s.executeIMAction(ctx, req, record)
		record.Actions = append(record.Actions, outcome)
	}

	// 6. Persist into ring buffer & notify Astrorder UI via EventHub
	s.mu.Lock()
	s.events = append([]EventRecord{record}, s.events...)
	if len(s.events) > maxPersistedEvents {
		s.events = s.events[:maxPersistedEvents]
	}
	s.persistEventsLocked(ctx)
	s.mu.Unlock()

	if s.options.EventPub != nil {
		_ = s.options.EventPub.Publish(ctx, "web_sentinel.event", map[string]any{
			"id":           record.ID,
			"rule_name":    record.RuleName,
			"title":        record.RuleName,
			"source":       record.Source,
			"summary":      record.Summary,
			"auth_expired": record.AuthExpired,
			"timestamp":    record.Timestamp,
		})
	}

	return record, nil
}

func (s *Service) executeAgentAction(ctx context.Context, req IngestEventRequest, rec EventRecord) ActionOutcome {
	spec := req.Actions.Agent
	prompt := RenderTemplate(spec.PromptTemplate, req)
	if prompt == "" {
		prompt = buildDefaultAgentPrompt(req)
	}
	mode := strings.ToLower(strings.TrimSpace(spec.Mode))
	if mode == "" {
		if strings.TrimSpace(spec.Bot) != "" {
			mode = "bot"
		} else if strings.TrimSpace(spec.SessionKey) != "" {
			mode = "existing"
		} else {
			mode = "new_session"
		}
	}

	switch mode {
	case "bot":
		if s.options.BotDispatcher == nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "Bot 调度服务未配置"}
		}
		botRef := strings.TrimSpace(spec.Bot)
		if botRef == "" {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "未指定目标 Bot"}
		}
		title := RenderTemplate(spec.SessionTitle, req)
		if title == "" {
			title = fmt.Sprintf("[哨兵] %s", truncateRunes(rec.RuleName, 28))
		}
		if spec.AttachScreenshot && rec.ScreenshotURL != "" {
			prompt += fmt.Sprintf("\n\n（已附带网页截图附件：%s）", rec.ScreenshotURL)
		}
		if rec.DataFileURL != "" {
			prompt += fmt.Sprintf("\n\n（完整采集数据文件 `%s` 已存档：%s）", rec.DataFileName, rec.DataFileURL)
		}
		res, err := s.options.BotDispatcher.DispatchBot(ctx, botRef, prompt, title)
		if err != nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: err.Error()}
		}
		return ActionOutcome{
			Kind:         "agent",
			Status:       "ok",
			Detail:       fmt.Sprintf("已派单给 Bot「%s」", nonEmpty(res.BotName, botRef)),
			SessionKey:   res.SessionKey,
			AttachmentID: rec.AttachmentID,
		}

	case "new_session":
		if s.options.SessionSpawner == nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "新建会话服务未配置"}
		}
		agentID := strings.TrimSpace(spec.AgentID)
		if agentID == "" {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "未指定目标 Agent"}
		}
		workspace := strings.TrimSpace(spec.Workspace)
		if workspace == "" {
			workspace = strings.TrimSpace(s.options.DefaultWorkspace)
		}
		title := RenderTemplate(spec.SessionTitle, req)
		if title == "" {
			title = fmt.Sprintf("[哨兵] %s", truncateRunes(rec.RuleName, 28))
		}
		if spec.AttachScreenshot && rec.ScreenshotURL != "" {
			prompt += fmt.Sprintf("\n\n（已附带网页截图附件：%s）", rec.ScreenshotURL)
		}
		if rec.DataFileURL != "" {
			prompt += fmt.Sprintf("\n\n（完整采集数据文件 `%s` 已存档：%s）", rec.DataFileName, rec.DataFileURL)
		}
		res, err := s.options.SessionSpawner(ctx, SpawnSessionRequest{
			OperationID: "wsnt-" + rec.ID,
			AgentID:     agentID,
			Title:       title,
			Workspace:   workspace,
			Prompt:      prompt,
		})
		if err != nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: err.Error()}
		}
		return ActionOutcome{
			Kind:         "agent",
			Status:       "ok",
			Detail:       fmt.Sprintf("已新建 %s 会话并发送任务", agentID),
			SessionKey:   res.SessionKey,
			AttachmentID: rec.AttachmentID,
		}

	default: // "existing"
		if s.options.SessionSubmit == nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "会话提交服务未配置"}
		}
		parts := strings.SplitN(strings.TrimSpace(spec.SessionKey), "::", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return ActionOutcome{Kind: "agent", Status: "error", Error: "目标会话格式无效（需 agent_id::session_id）"}
		}
		payload := map[string]any{
			"id":         "wsnt-" + rec.ID,
			"agent_id":   strings.TrimSpace(parts[0]),
			"session_id": strings.TrimSpace(parts[1]),
			"action":     "send",
			"text":       prompt,
		}
		attachIDs := []any{}
		if spec.AttachScreenshot && rec.AttachmentID != "" {
			attachIDs = append(attachIDs, rec.AttachmentID)
		}
		if rec.DataFileID != "" {
			attachIDs = append(attachIDs, rec.DataFileID)
		}
		if len(attachIDs) > 0 {
			payload["attachment_ids"] = attachIDs
		}
		if _, err := s.options.SessionSubmit(ctx, payload); err != nil {
			return ActionOutcome{Kind: "agent", Status: "error", Error: err.Error()}
		}
		return ActionOutcome{
			Kind:         "agent",
			Status:       "ok",
			Detail:       fmt.Sprintf("已发送至会话 %s", strings.TrimSpace(spec.SessionKey)),
			SessionKey:   strings.TrimSpace(spec.SessionKey),
			AttachmentID: rec.AttachmentID,
		}
	}
}

func (s *Service) executeTodoAction(ctx context.Context, req IngestEventRequest, rec EventRecord) ActionOutcome {
	spec := req.Actions.Todo
	if s.options.TodoCreator == nil {
		return ActionOutcome{Kind: "todo", Status: "error", Error: "个人待办服务未配置"}
	}
	title := RenderTemplate(spec.TitleTemplate, req)
	if title == "" {
		title = fmt.Sprintf("[%s] %s", rec.RuleName, truncateRunes(rec.Summary, 64))
	}
	noteLines := []string{}
	if rec.PageURL != "" {
		noteLines = append(noteLines, "来源页面："+rec.PageURL)
	}
	if rec.Summary != "" {
		noteLines = append(noteLines, "摘要："+rec.Summary)
	}
	if len(rec.Diff.AddedItems) > 0 {
		noteLines = append(noteLines, "新增：\n- "+strings.Join(rec.Diff.AddedItems, "\n- "))
	}
	dueDate := ""
	if spec.DueToday {
		dueDate = time.Now().Format("2006-01-02")
	}
	created, err := s.options.TodoCreator(ctx, settingsapi.OfficeTodoItem{
		Text:       title,
		Priority:   nonEmpty(strings.TrimSpace(spec.Priority), "high"),
		DueDate:    dueDate,
		Owner:      strings.TrimSpace(spec.Owner),
		ProjectKey: nonEmpty(strings.TrimSpace(spec.ProjectKey), "web-sentinel"),
		Note:       strings.Join(noteLines, "\n"),
	})
	if err != nil {
		return ActionOutcome{Kind: "todo", Status: "error", Error: err.Error()}
	}
	if s.options.EventPub != nil {
		_ = s.options.EventPub.Publish(ctx, "todos.changed", map[string]any{
			"todo_id": created.ID,
			"source":  PluginID,
		})
	}
	return ActionOutcome{
		Kind:   "todo",
		Status: "ok",
		Detail: fmt.Sprintf("已写入「待我决策」个人待办：%s", truncateRunes(created.Text, 48)),
		TodoID: created.ID,
	}
}

func (s *Service) executeDynamicIslandAction(ctx context.Context, req IngestEventRequest, rec EventRecord, agentID, sessionID string) ActionOutcome {
	spec := req.Actions.DynamicIsland
	if s.options.EventPub == nil {
		return ActionOutcome{Kind: "dynamic_island", Status: "error", Error: "事件总线未配置"}
	}
	kind := strings.TrimSpace(spec.Kind)
	switch kind {
	case "approval_pending", "task_completed", "task_failed":
	default:
		if rec.AuthExpired {
			kind = "task_failed"
		} else if rec.Source == "clip" || rec.Source == "scrape" {
			kind = "task_completed"
		} else {
			kind = "approval_pending"
		}
	}
	title := RenderTemplate(spec.TitleTemplate, req)
	if title == "" {
		if rec.AuthExpired {
			title = fmt.Sprintf("网页哨兵 · 登录态已过期（%s）", rec.RuleName)
		} else {
			title = fmt.Sprintf("网页哨兵 · %s", rec.RuleName)
		}
	}
	msg := RenderTemplate(spec.MessageTemplate, req)
	if msg == "" {
		msg = rec.Summary
	}
	targetPath := fmt.Sprintf("%s?tab=events&event=%s", PagePath, rec.ID)
	noticeAgent := PluginID
	noticeSession := rec.ID
	if agentID != "" && sessionID != "" {
		noticeAgent = agentID
		noticeSession = sessionID
		targetPath = fmt.Sprintf("/chat/%s?agent_id=%s", sessionID, agentID)
	}
	// Web Sentinel has its own explicit IM action toggle (Actions.IM.Enabled).
	// Dynamic Island notifications must NEVER leak into IM Bridge's global
	// proactive notification forwarder when the user disabled IM notifications.
	err := s.options.EventPub.Publish(ctx, "notification.created", map[string]any{
		"key":             "web-sentinel:" + rec.ID,
		"kind":            kind,
		"title":           title,
		"message":         msg,
		"agent_id":        noticeAgent,
		"session_id":      noticeSession,
		"target_path":     targetPath,
		"skip_im_forward": true,
		"created_at":      time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return ActionOutcome{Kind: "dynamic_island", Status: "error", Error: err.Error()}
	}
	return ActionOutcome{
		Kind:   "dynamic_island",
		Status: "ok",
		Detail: "已推送灵动岛与桌面通知",
	}
}

func (s *Service) executeIMAction(ctx context.Context, req IngestEventRequest, rec EventRecord) ActionOutcome {
	spec := req.Actions.IM
	if s.options.IM == nil {
		return ActionOutcome{Kind: "im", Status: "error", Error: "消息通道（im-bridge）未启用或未配置"}
	}
	msg := RenderTemplate(spec.MessageTemplate, req)
	if msg == "" {
		lines := []string{
			fmt.Sprintf("【网页哨兵 · %s】", rec.RuleName),
			rec.Summary,
		}
		if len(rec.Diff.AddedItems) > 0 {
			lines = append(lines, "新增：\n- "+strings.Join(rec.Diff.AddedItems, "\n- "))
		}
		if rec.PageURL != "" {
			lines = append(lines, "直达链接："+rec.PageURL)
		}
		msg = strings.Join(lines, "\n")
	}

	res, err := s.options.IM.Send(ctx, imbridge.SendRequest{
		Channel:     strings.TrimSpace(spec.Channel),
		Target:      strings.TrimSpace(spec.Target),
		Kind:        imbridge.SendKindText,
		Text:        msg,
		QueueOnMiss: true,
	})
	if err != nil {
		s.logger.Warn("web-sentinel im text send failed", "rule", rec.RuleName, "channel", spec.Channel, "error", err)
		return ActionOutcome{Kind: "im", Status: "error", Error: err.Error()}
	}

	var okChannels, queuedChannels, failedReasons []string
	needsWeChatPing := false
	if res != nil {
		for _, d := range res.Deliveries {
			chName := nonEmpty(strings.TrimSpace(d.Channel), strings.TrimSpace(spec.Channel), "IM")
			if d.OK {
				okChannels = append(okChannels, chName)
			} else if d.Queued {
				queuedChannels = append(queuedChannels, chName)
				if d.NeedsWeChatPing {
					needsWeChatPing = true
				}
			} else {
				if d.NeedsWeChatPing {
					needsWeChatPing = true
				}
				reason := nonEmpty(strings.TrimSpace(d.Error), strings.TrimSpace(d.Message), "投递失败")
				failedReasons = append(failedReasons, fmt.Sprintf("%s: %s", chName, reason))
			}
		}
	}

	// If no channel actually delivered immediately (e.g. WeChat context_token expired & queued, or API rejected),
	// never report a false "已推送到 wechat"! Surface the exact status and recovery hint clearly.
	if len(okChannels) == 0 {
		if len(queuedChannels) > 0 {
			// Also enqueue screenshot so both text & image flush together when user pings the WeChat bot
			if spec.SendScreenshot && strings.TrimSpace(req.ScreenshotBase64) != "" {
				_, _ = s.options.IM.Send(ctx, imbridge.SendRequest{
					Channel:     strings.TrimSpace(spec.Channel),
					Target:      strings.TrimSpace(spec.Target),
					Kind:        imbridge.SendKindImage,
					DataBase64:  strings.TrimSpace(req.ScreenshotBase64),
					FileName:    fmt.Sprintf("web-sentinel-%s.png", rec.ID),
					QueueOnMiss: true,
				})
			}
			hint := "微信会话上下文已过期（已暂存待发队列）：请在微信给机器人发任意一条消息激活后自动补发"
			if !needsWeChatPing && res != nil && strings.TrimSpace(res.Hint) != "" {
				hint = strings.TrimSpace(res.Hint)
			}
			s.logger.Warn("web-sentinel im push queued (not delivered immediately)", "rule", rec.RuleName, "channels", queuedChannels, "hint", hint)
			return ActionOutcome{
				Kind:         "im",
				Status:       "error",
				Error:        hint,
				AttachmentID: rec.AttachmentID,
			}
		}
		errDetail := strings.Join(failedReasons, "；")
		if errDetail == "" && res != nil {
			errDetail = strings.TrimSpace(res.Hint)
		}
		if errDetail == "" {
			errDetail = "IM 通道未返回成功投递回执"
		}
		s.logger.Warn("web-sentinel im push failed", "rule", rec.RuleName, "detail", errDetail)
		return ActionOutcome{
			Kind:         "im",
			Status:       "error",
			Error:        errDetail,
			AttachmentID: rec.AttachmentID,
		}
	}

	targetDesc := strings.Join(okChannels, ", ")
	detail := fmt.Sprintf("已推送到 %s", targetDesc)
	if len(failedReasons) > 0 {
		detail += "（部分通道失败：" + strings.Join(failedReasons, "；") + "）"
	}
	if spec.SendScreenshot && strings.TrimSpace(req.ScreenshotBase64) != "" {
		imgRes, imgErr := s.options.IM.Send(ctx, imbridge.SendRequest{
			Channel:     strings.TrimSpace(spec.Channel),
			Target:      strings.TrimSpace(spec.Target),
			Kind:        imbridge.SendKindImage,
			DataBase64:  strings.TrimSpace(req.ScreenshotBase64),
			FileName:    fmt.Sprintf("web-sentinel-%s.png", rec.ID),
			QueueOnMiss: true,
		})
		if imgErr != nil {
			s.logger.Warn("web-sentinel im screenshot failed", "rule", rec.RuleName, "error", imgErr)
			detail += "（文字已发，截图发送失败：" + imgErr.Error() + "）"
		} else if imgRes != nil && imgRes.OK {
			detail += "（含截图）"
		} else if imgRes != nil && imgRes.Queued {
			detail += "（文字已发，截图已入待发队列）"
		} else {
			imgReason := "未知错误"
			if imgRes != nil {
				for _, d := range imgRes.Deliveries {
					if !d.OK && strings.TrimSpace(d.Error) != "" {
						imgReason = strings.TrimSpace(d.Error)
						break
					}
				}
			}
			s.logger.Warn("web-sentinel im screenshot delivery rejected", "rule", rec.RuleName, "reason", imgReason)
			detail += "（文字已发，截图发送失败：" + imgReason + "）"
		}
	}

	return ActionOutcome{
		Kind:         "im",
		Status:       "ok",
		Detail:       detail,
		AttachmentID: rec.AttachmentID,
	}
}

// BuildExtensionZip packs extensions/web-sentinel/dist into an in-memory ZIP archive for one-click download.
func (s *Service) BuildExtensionZip() ([]byte, error) {
	distDir := s.resolveExtensionDistDir()
	if distDir == "" {
		return nil, errors.New("未找到已构建的浏览器插件目录（extensions/web-sentinel/dist）")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.WalkDir(distDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(distDir, p)
		if err != nil {
			return err
		}
		zipPath := filepath.ToSlash(filepath.Join("astrorder-web-sentinel", rel))
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fw, err := zw.Create(zipPath)
		if err != nil {
			return err
		}
		_, err = fw.Write(data)
		return err
	})
	if err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Service) resolveExtensionDistDir() string {
	candidates := []string{}
	if trimmed := strings.TrimSpace(s.options.ExtensionDistDir); trimmed != "" {
		candidates = append(candidates, trimmed)
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		candidates = append(candidates,
			filepath.Join(wd, "extensions", "web-sentinel", "dist"),
			filepath.Join(wd, "..", "extensions", "web-sentinel", "dist"),
		)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "extensions", "web-sentinel", "dist"),
			filepath.Join(exeDir, "..", "extensions", "web-sentinel", "dist"),
			filepath.Join(exeDir, "web-sentinel-ext"),
		)
	}
	for _, dir := range candidates {
		manifest := filepath.Join(dir, "manifest.json")
		if info, err := os.Stat(manifest); err == nil && !info.IsDir() {
			if abs, err := filepath.Abs(dir); err == nil {
				return abs
			}
			return dir
		}
	}
	return ""
}

func decodeBase64Image(raw string) ([]byte, string, error) {
	trimmed := strings.TrimSpace(raw)
	mediaType := "image/png"
	if strings.HasPrefix(trimmed, "data:") {
		if idx := strings.Index(trimmed, ","); idx > 0 {
			header := trimmed[5:idx]
			if semi := strings.Index(header, ";"); semi > 0 {
				if mt := strings.TrimSpace(header[:semi]); mt != "" {
					mediaType = mt
				}
			}
			trimmed = trimmed[idx+1:]
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(trimmed)
		if err != nil {
			return nil, "", err
		}
	}
	if len(decoded) > maxScreenshotBytes {
		return nil, "", fmt.Errorf("screenshot exceeds %d bytes", maxScreenshotBytes)
	}
	return decoded, mediaType, nil
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func boolField(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, _ := m[key].(bool)
	return v
}

func nonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen-1]) + "…"
}
