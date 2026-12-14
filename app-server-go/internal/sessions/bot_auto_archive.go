package sessions

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultBotSessionAutoArchiveDays automatically archives inactive Bot sessions after 1 month (30 days).
	DefaultBotSessionAutoArchiveDays = 30
	botAutoArchiveInitialDelay       = 60 * time.Second
	botAutoArchiveInterval           = time.Hour
	botAutoArchiveSweepTimeout       = 2 * time.Minute
)

// BotAutoArchiveTarget identifies one registered Bot workspace and its inactivity
// threshold in days before idle sessions are automatically archived.
// AutoArchiveDays == 0 disables auto-archiving; < 0 falls back to DefaultBotSessionAutoArchiveDays.
type BotAutoArchiveTarget struct {
	BotID           string
	Slug            string
	Name            string
	Workspace       string
	ConnectionID    string
	AutoArchiveDays int
}

// BotAutoArchiveProvider lists active registered Bot targets for auto-archiving.
type BotAutoArchiveProvider func(ctx context.Context) ([]BotAutoArchiveTarget, error)

// SetBotAutoArchiveProvider configures the Bot registry lookup used by RunBotAutoArchive.
func (h *Handler) SetBotAutoArchiveProvider(provider BotAutoArchiveProvider) {
	if h == nil {
		return
	}
	h.botAutoArchiveMu.Lock()
	h.botAutoArchiveProvider = provider
	h.botAutoArchiveMu.Unlock()
}

func (h *Handler) getBotAutoArchiveProvider() BotAutoArchiveProvider {
	if h == nil {
		return nil
	}
	h.botAutoArchiveMu.RLock()
	defer h.botAutoArchiveMu.RUnlock()
	return h.botAutoArchiveProvider
}

// RunBotAutoArchive periodically archives idle Bot sessions that have been
// inactive for at least the Bot's configured retention window (default 30 days).
func (h *Handler) RunBotAutoArchive(ctx context.Context) {
	runOnce := func() {
		sweepCtx, cancel := context.WithTimeout(ctx, botAutoArchiveSweepTimeout)
		defer cancel()
		count, err := h.SweepExpiredBotSessions(sweepCtx, time.Now().UTC())
		if err != nil && ctx.Err() == nil {
			slog.Warn("bot session auto-archive sweep failed", "error", err)
			return
		}
		if count > 0 {
			slog.Info("bot session auto-archive sweep completed", "archived_count", count)
		}
	}

	initial := time.NewTimer(botAutoArchiveInitialDelay)
	defer initial.Stop()
	select {
	case <-ctx.Done():
		return
	case <-initial.C:
		runOnce()
	}

	ticker := time.NewTicker(botAutoArchiveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}

type botArchiveCandidate struct {
	agentID       string
	sessionID     string
	key           string
	target        BotAutoArchiveTarget
	retentionDays int
	idleDays      int
}

// SweepExpiredBotSessions scans registered Bot workspaces and archives idle,
// unblocked Bot sessions whose updated_at is older than the Bot's retention threshold.
func (h *Handler) SweepExpiredBotSessions(ctx context.Context, now time.Time) (int, error) {
	provider := h.getBotAutoArchiveProvider()
	if provider == nil || h == nil || h.store == nil {
		return 0, nil
	}
	nowUTC := now.UTC()
	targets, err := provider(ctx)
	if err != nil {
		return 0, err
	}
	if len(targets) == 0 {
		return 0, nil
	}

	// Build normalized (workspace, connection_id) -> retention policy lookup.
	// If multiple Bot entries reference the same workspace, prefer the more conservative
	// policy (disabled wins over positive days; larger retention wins over shorter).
	type policyEntry struct {
		target   BotAutoArchiveTarget
		days     int
		disabled bool
	}
	byScope := make(map[string]policyEntry, len(targets))
	for _, t := range targets {
		wsKey := normalizeBotWorkspaceKey(t.Workspace)
		if wsKey == "" {
			continue
		}
		scope := wsKey + "\x00" + normalizeBotConnectionKey(t.ConnectionID)
		days := t.AutoArchiveDays
		if days < 0 {
			days = DefaultBotSessionAutoArchiveDays
		}
		disabled := days == 0
		if existing, ok := byScope[scope]; ok {
			if existing.disabled || disabled {
				existing.disabled = true
				existing.days = 0
				byScope[scope] = existing
				continue
			}
			if days > existing.days {
				existing.days = days
				existing.target = t
				byScope[scope] = existing
			}
			continue
		}
		byScope[scope] = policyEntry{target: t, days: days, disabled: disabled}
	}
	if len(byScope) == 0 {
		return 0, nil
	}

	rows, err := h.store.ListSessions(ctx, "")
	if err != nil {
		return 0, err
	}

	candidates := make([]botArchiveCandidate, 0)
	for _, row := range rows {
		if archived, _ := row["archived"].(bool); archived {
			continue
		}
		status := stringValue(row, "status")
		if status == "running" || status == "waiting_approval" {
			continue
		}
		wsKey := normalizeBotWorkspaceKey(stringValue(row, "workspace"))
		if wsKey == "" {
			continue
		}
		scope := wsKey + "\x00" + normalizeBotConnectionKey(stringValue(row, "connection_id"))
		policy, ok := byScope[scope]
		if !ok || policy.disabled || policy.days <= 0 {
			continue
		}
		updatedAt, parsed := parseFlexibleTimestamp(row["updated_at"])
		if !parsed {
			continue
		}
		idle := nowUTC.Sub(updatedAt.UTC())
		threshold := time.Duration(policy.days) * 24 * time.Hour
		if idle < threshold {
			continue
		}
		aid := stringValue(row, "agent_id")
		sid := stringValue(row, "id")
		if aid == "" || sid == "" {
			continue
		}
		key := aid + "::" + sid
		if h.views.active(key, nowUTC) {
			continue
		}
		candidates = append(candidates, botArchiveCandidate{
			agentID:       aid,
			sessionID:     sid,
			key:           key,
			target:        policy.target,
			retentionDays: policy.days,
			idleDays:      int(idle / (24 * time.Hour)),
		})
	}
	if len(candidates) == 0 {
		return 0, nil
	}

	// Only load safety guard tables when at least one expired Bot session exists.
	blocked, err := h.collectAutoArchiveBlockedKeys(ctx)
	if err != nil {
		return 0, err
	}

	archivedCount := 0
	for _, cand := range candidates {
		if ctx.Err() != nil {
			return archivedCount, ctx.Err()
		}
		if blocked[cand.key] || h.views.active(cand.key, time.Now().UTC()) {
			continue
		}
		_, _, archErr := h.archiveSession(ctx, cand.agentID, cand.sessionID)
		if archErr != nil {
			var cmdErr *commandError
			if errors.As(archErr, &cmdErr) && (cmdErr.status == http.StatusConflict || cmdErr.status == http.StatusNotFound) {
				slog.Debug("bot session auto-archive skipped",
					"bot_slug", cand.target.Slug,
					"agent_id", cand.agentID,
					"session_id", cand.sessionID,
					"status", cmdErr.status,
				)
				continue
			}
			slog.Warn("bot session auto-archive failed",
				"bot_slug", cand.target.Slug,
				"agent_id", cand.agentID,
				"session_id", cand.sessionID,
				"error", archErr,
			)
			continue
		}
		archivedCount++
		slog.Info("auto-archived inactive bot session",
			"bot_id", cand.target.BotID,
			"bot_slug", cand.target.Slug,
			"agent_id", cand.agentID,
			"session_id", cand.sessionID,
			"idle_days", cand.idleDays,
			"retention_days", cand.retentionDays,
		)
	}
	return archivedCount, nil
}

func (h *Handler) collectAutoArchiveBlockedKeys(ctx context.Context) (map[string]bool, error) {
	blocked := map[string]bool{}
	commands, err := h.store.ActiveCommands(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range commands {
		action := stringValue(row, "action")
		state := stringValue(row, "state")
		if state == "accepted" && (action == "stop" || action == "approve" || action == "cancel") {
			continue
		}
		blocked[stringValue(row, "agent_id")+"::"+stringValue(row, "session_id")] = true
	}
	tasks, err := h.store.ActiveTasks(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range tasks {
		blocked[stringValue(row, "agent_id")+"::"+stringValue(row, "session_id")] = true
	}
	approvals, err := h.store.PendingApprovals(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range approvals {
		blocked[stringValue(row, "agent_id")+"::"+stringValue(row, "session_id")] = true
	}
	schedules, err := h.store.ListSessionSchedules(ctx, "", "")
	if err != nil {
		return nil, err
	}
	for _, sched := range schedules {
		if sched.Enabled && strings.TrimSpace(sched.AgentID) != "" && strings.TrimSpace(sched.SessionID) != "" {
			blocked[strings.TrimSpace(sched.AgentID)+"::"+strings.TrimSpace(sched.SessionID)] = true
		}
	}
	return blocked, nil
}

func normalizeBotWorkspaceKey(ws string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(ws), "\\", "/")
	normalized = strings.TrimRight(normalized, "/")
	if len(normalized) >= 2 && normalized[1] == ':' {
		return strings.ToLower(normalized)
	}
	return normalized
}

func normalizeBotConnectionKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "local") {
		return ""
	}
	return trimmed
}
