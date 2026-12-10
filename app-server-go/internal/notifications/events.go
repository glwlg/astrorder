package notifications

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const EventType = "notification.created"

// InAppSuppressor reports whether an in-app notification for a turn outcome
// should be silenced inside Astrorder (for example, IM-originated turns whose
// replies are already delivered directly back to WeChat / DingTalk / Telegram).
type InAppSuppressor func(agentID, sessionID, kind, turnID, source string) bool

// CompletionInAppAllowlist reports whether a task_completed notification for a
// single-session turn should alert the user in-app (true only when the turn was
// initiated by the user in a UI composer). Non-composer sessions still alert on
// errors (task_failed) and approval/question prompts (approval_pending).
type CompletionInAppAllowlist func(agentID, sessionID, turnID, source string) bool

var (
	inAppSuppressorMu        sync.RWMutex
	inAppSuppressorFn        InAppSuppressor
	completionInAppAllowlist CompletionInAppAllowlist
)

// SetInAppSuppressor registers a process-wide predicate checked when building
// notification.created events. Passing nil clears the suppressor.
func SetInAppSuppressor(fn InAppSuppressor) {
	inAppSuppressorMu.Lock()
	inAppSuppressorFn = fn
	inAppSuppressorMu.Unlock()
}

// SetCompletionInAppAllowlist registers a process-wide predicate deciding whether
// single-session task_completed notifications should surface in-app. Passing nil
// disables composer-only filtering (default in isolated unit tests).
func SetCompletionInAppAllowlist(fn CompletionInAppAllowlist) {
	inAppSuppressorMu.Lock()
	completionInAppAllowlist = fn
	inAppSuppressorMu.Unlock()
}

func hasCompletionInAppAllowlist() bool {
	inAppSuppressorMu.RLock()
	fn := completionInAppAllowlist
	inAppSuppressorMu.RUnlock()
	return fn != nil
}

func isCompletionAllowedInApp(agentID, sessionID, turnID, source string) (allowed bool, enforced bool) {
	inAppSuppressorMu.RLock()
	fn := completionInAppAllowlist
	inAppSuppressorMu.RUnlock()
	if fn == nil {
		return true, false
	}
	return fn(agentID, sessionID, turnID, source), true
}

func shouldSuppressInApp(agentID, sessionID, kind, turnID, source string) bool {
	if kind != "task_completed" && kind != "task_failed" {
		return false
	}
	if strings.HasPrefix(strings.TrimSpace(turnID), "im-") {
		return true
	}
	inAppSuppressorMu.RLock()
	fn := inAppSuppressorFn
	inAppSuppressorMu.RUnlock()
	if fn == nil {
		return false
	}
	return fn(agentID, sessionID, kind, turnID, source)
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Latest supplies unread identities without treating session metadata as messages.
// It reads from the durable session_notifications table so rolling events-table
// retention (1000 rows) never erases unread indicators for idle sessions.
func Latest(ctx context.Context, st *store.Store, through int64) ([]map[string]any, error) {
	rows, err := st.QueryRows(ctx, `SELECT n.cursor,n.data FROM session_notifications n JOIN (
		SELECT agent_id,session_id,max(cursor) AS cursor FROM session_notifications
		WHERE cursor<=? AND coalesce(json_extract(data,'$.silent_in_app'),0)=0 GROUP BY agent_id,session_id
	) latest ON latest.cursor=n.cursor JOIN sessions s ON s.agent_id=n.agent_id AND s.id=n.session_id
	WHERE s.ephemeral=0 AND s.archived=0`, through)
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(rows))
	enforcedComposerOnly := hasCompletionInAppAllowlist()
	for _, row := range rows {
		data := object(row["data"])
		// When composer-only completion alerts are active, skip legacy pre-upgrade
		// single-session task_completed notices that were not explicitly tagged as
		// composer-originated so stale delegated/bot sessions leave the Action Inbox.
		if enforcedComposerOnly &&
			text(data, "kind") == "task_completed" &&
			text(data, "group_id") == "" &&
			text(data, "origin") != "composer" {
			continue
		}
		data["cursor"] = row["cursor"]
		result = append(result, data)
	}
	return result, nil
}

var secretLabel = regexp.MustCompile(`(?i)(api[_-]?key|access[_-]?token|refresh[_-]?token|token|password|passwd|secret|authorization)\s*[:=]\s*[^\s,;]+`)

func label(value string) string {
	value = secretLabel.ReplaceAllString(value, "$1=[REDACTED]")
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) > 100 {
		value = string(runes[:100])
	}
	return value
}

func text(data map[string]any, key string) string {
	value, _ := data[key].(string)
	return value
}

func object(value any) map[string]any {
	valueMap, _ := value.(map[string]any)
	return valueMap
}

func hasQuestions(value any) bool {
	switch typed := value.(type) {
	case []any:
		return len(typed) > 0
	case []map[string]any:
		return len(typed) > 0
	default:
		return false
	}
}

// Events uses the same committed native outcome for desktop reminders and Web
// Push. Only notification metadata is persisted, never transcript/question text.
func Events(ctx context.Context, db queryer, events []store.Event) ([]store.Event, error) {
	var notices []store.Event
	for _, event := range events {
		data := event.Data
		id, kind, title, target, turn := "", "", "", "", ""
		switch event.Type {
		case "codex.notification":
			frame := object(data["frame"])
			if frame == nil {
				frame = data
			}
			params := object(frame["params"])
			if text(frame, "method") != "turn/completed" {
				continue
			}
			nativeTurn := object(params["turn"])
			turn = text(nativeTurn, "id")
			if turn == "" {
				turn = text(params, "turnId")
			}
			switch text(nativeTurn, "status") {
			case "completed":
				kind, title = "task_completed", "会话已完成"
			case "failed", "interrupted":
				kind, title = "task_failed", "会话未完成"
			default:
				continue
			}
			if turn != "" {
				id = "turn:" + turn
			}
		case "message.upsert":
			if text(data, "role") != "assistant" || text(data, "delivery") != "async" || data["answered"] == true || !hasQuestions(data["questions"]) {
				continue
			}
			target, turn = text(data, "id"), text(data, "turn_id")
			if target != "" {
				id, kind, title = "question:"+target, "approval_pending", "Codex 等待你的回答"
			}
		case "approval.upsert":
			if text(data, "state") != "pending" {
				continue
			}
			target, turn = text(data, "id"), text(data, "turn_id")
			if target != "" {
				id, kind, title = "approval:"+target, "approval_pending", "操作等待审批"
				if text(data, "method") == "item/tool/requestUserInput" {
					title = "Codex 等待你的回答"
				}
			}
		case "task.upsert":
			target = text(data, "id")
			status := text(data, "status")
			if text(data, "kind") == "tool" || strings.HasPrefix(target, "codex:background:") ||
				(status == "cancelled" && text(object(data["progress"]), "type") == "goal") {
				continue
			}
			switch status {
			case "completed":
				kind, title = "task_completed", "任务已完成"
			case "failed", "cancelled":
				kind, title = "task_failed", "任务未完成"
			default:
				continue
			}
			if target != "" {
				id = "task:" + target + ":" + status
			}
		case "hermes.command_complete":
			turn = text(object(data["persisted_turn"]), "submission_id")
			if turn == "" {
				turn = text(data, "command_id")
			}
			if turn != "" {
				id, kind, title = "turn:"+turn, "task_completed", "会话已完成"
				if data["error"] != nil || text(data, "outcome") == "failed" || text(data, "outcome") == "cancelled" {
					kind, title = "task_failed", "会话未完成"
				}
			}
		case "grok.completed":
			turn = text(data, "command_id")
			if turn != "" {
				id, kind, title = "turn:"+turn, "task_completed", "会话已完成"
				if data["error"] != nil || data["cancelled"] == true {
					kind, title = "task_failed", "会话未完成"
				}
			}
		case "command.upsert":
			// Antigravity reports its terminal turn through this receipt. Codex
			// and Hermes also complete steering receipts before the turn ends.
			if data["awaiting_input"] == true || data["superseded"] == true || data["steered"] == true {
				continue
			}
			turn = text(data, "id")
			action := text(data, "action")
			if turn == "" || (action != "send" && action != "enqueue") {
				continue
			}
			state := text(data, "state")
			if action == "enqueue" && state == "cancelled" {
				continue
			}
			switch state {
			case "completed":
				kind, title = "task_completed", "会话已完成"
			case "failed", "cancelled":
				kind, title = "task_failed", "会话未完成"
			default:
				continue
			}
			id = "turn:" + turn
		default:
			continue
		}
		if id == "" || event.AgentID == "" || event.SessionID == "" {
			continue
		}
		var sessionTitle, workspace, status, agentKind string
		var ephemeral bool
		err := db.QueryRowContext(ctx, `SELECT s.title,coalesce(s.workspace,''),s.status,s.ephemeral,a.kind FROM sessions s JOIN agents a ON a.id=s.agent_id WHERE s.agent_id=? AND s.id=?`,
			event.AgentID, event.SessionID).Scan(&sessionTitle, &workspace, &status, &ephemeral, &agentKind)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		if ephemeral || (event.Type == "command.upsert" && agentKind != "antigravity" && agentKind != "antigravity-ssh") ||
			(event.Type == "hermes.command_complete" && (status == "running" || status == "waiting_approval")) {
			continue
		}
		if event.Type == "command.upsert" {
			// When steering a running Antigravity turn, agy resolves the prior prompt
			// immediately on handoff while the steering command is still active
			// (received/accepted/running). Suppress intermediate handoff receipts until
			// no newer in-flight send/enqueue command remains for this session, without
			// letting stale historic commands permanently silence future completions.
			cmdState := text(data, "state")
			otherActive, err := hasOtherActiveTurnCommand(ctx, db, event.AgentID, event.SessionID, turn, cmdState, status)
			if err != nil {
				return nil, err
			}
			if otherActive {
				continue
			}
		}
		if event.Type == "message.upsert" && (agentKind == "antigravity" || agentKind == "antigravity-ssh") {
			title = "Antigravity 等待你的回答"
		}
		sum := sha256.Sum256([]byte(event.AgentID + "\x00" + event.SessionID + "\x00" + id))
		key := "notice-" + hex.EncodeToString(sum[:])
		message := label(store.DisplaySessionTitle(sessionTitle, event.SessionID, workspace, event.AgentID))
		if message == "" {
			message = "会话"
		}
		message = fmt.Sprintf("%s · %s", message, title)
		var groupID, groupName, memberName string
		if kind != "approval_pending" {
			groupID, groupName, memberName, err = groupIdentity(ctx, db, event.AgentID, event.SessionID)
			if err != nil {
				return nil, err
			}
		}
		if groupID != "" {
			message = fmt.Sprintf("%s · %s", memberName, title)
			title = groupName
		}
		noticeData := map[string]any{
			"key": key, "kind": kind, "title": title, "message": message,
			"agent_id": event.AgentID, "session_id": event.SessionID,
			"group_id": groupID, "group_name": groupName,
			"created_at": time.Now().UTC().Format(time.RFC3339Nano),
			"target_id":  target, "turn_id": turn, "source": event.Type,
		}
		if shouldSuppressInApp(event.AgentID, event.SessionID, kind, turn, event.Type) {
			noticeData["silent_in_app"] = true
			noticeData["origin"] = "im_bridge"
		} else if kind == "task_completed" && groupID == "" {
			if allowed, enforced := isCompletionAllowedInApp(event.AgentID, event.SessionID, turn, event.Type); enforced {
				if allowed {
					noticeData["origin"] = "composer"
				} else {
					noticeData["silent_in_app"] = true
					noticeData["origin"] = "non_composer"
					noticeData["skip_im_forward"] = true
				}
			}
		}
		notices = append(notices, store.Event{
			ID: key, Type: EventType, AgentID: event.AgentID, SessionID: event.SessionID,
			Data: noticeData,
		})
	}
	return notices, nil
}

func hasOtherActiveTurnCommand(ctx context.Context, db queryer, agentID, sessionID, excludeID, cmdState, sessionStatus string) (bool, error) {
	var curRowID int64
	var curUpdatedAt string
	rowErr := db.QueryRowContext(ctx, `SELECT row_id, updated_at FROM commands
		WHERE agent_id=? AND session_id=? AND id=?`,
		agentID, sessionID, excludeID).Scan(&curRowID, &curUpdatedAt)
	if rowErr != nil && rowErr != sql.ErrNoRows {
		return false, rowErr
	}

	var count int
	if rowErr == nil {
		if cmdState == "completed" {
			// A steer handoff always creates the steering command AFTER the completing
			// command (row_id > curRowID). Older orphaned commands stuck in accepted
			// from earlier turns/days must never suppress newer turn completions.
			err := db.QueryRowContext(ctx, `SELECT count(*) FROM commands
				WHERE agent_id=? AND session_id=? AND id<>? AND row_id>?
					AND action IN ('send','enqueue')
					AND state IN ('received','accepted','running')`,
				agentID, sessionID, excludeID, curRowID).Scan(&count)
			if err != nil {
				return false, err
			}
			return count > 0, nil
		}
		// For failed/cancelled steer attempts, also suppress if the original turn
		// (row_id < curRowID) is genuinely still active right now (recently updated
		// and session not idle), while ignoring ancient orphaned commands.
		if sessionStatus == "idle" {
			err := db.QueryRowContext(ctx, `SELECT count(*) FROM commands
				WHERE agent_id=? AND session_id=? AND id<>? AND row_id>?
					AND action IN ('send','enqueue')
					AND state IN ('received','accepted','running')`,
				agentID, sessionID, excludeID, curRowID).Scan(&count)
			if err != nil {
				return false, err
			}
			return count > 0, nil
		}
		err := db.QueryRowContext(ctx, `SELECT count(*) FROM commands
			WHERE agent_id=? AND session_id=? AND id<>?
				AND action IN ('send','enqueue')
				AND state IN ('received','accepted','running')
				AND (row_id>? OR datetime(updated_at)>=datetime(?, '-2 hours'))`,
			agentID, sessionID, excludeID, curRowID, curUpdatedAt).Scan(&count)
		if err != nil {
			return false, err
		}
		return count > 0, nil
	}

	err := db.QueryRowContext(ctx, `SELECT count(*) FROM commands
		WHERE agent_id=? AND session_id=? AND id<>?
			AND action IN ('send','enqueue')
			AND state IN ('received','accepted','running')
			AND datetime(updated_at)>=datetime('now', '-2 hours')`,
		agentID, sessionID, excludeID).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// Only the exact dedicated session binding changes a notification's identity.
// The same Agent's other sessions and the original fork source remain single chats.
func groupIdentity(ctx context.Context, db queryer, agentID, sessionID string) (id, name, member string, err error) {
	err = db.QueryRowContext(ctx, `SELECT
		json_extract(g.value,'$.id'),json_extract(g.value,'$.name'),
		coalesce(nullif(json_extract(m.value,'$.alias'),''),nullif(json_extract(m.value,'$.name'),''),json_extract(m.value,'$.agent_id'))
		FROM workspace_preferences b
		JOIN workspace_preferences g ON instr(g.key,'bot_group:')=1
		JOIN json_each(g.value,'$.members') m ON
			b.key='group_session:'||json_extract(g.value,'$.id')||':'||coalesce(nullif(json_extract(m.value,'$.id'),''),json_extract(m.value,'$.agent_id'))
		WHERE instr(b.key,'group_session:')=1
			AND json_extract(b.value,'$.agent_id')=? AND json_extract(b.value,'$.session_id')=?
			AND json_extract(m.value,'$.agent_id')=? LIMIT 1`,
		agentID, sessionID, agentID).Scan(&id, &name, &member)
	if err == sql.ErrNoRows {
		err = nil
	}
	return
}
