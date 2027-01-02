package projection

import (
	"astrorder.dev/app-server/internal/store"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func extractStructuredErrorText(raw any) string {
	switch v := raw.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		for _, k := range []string{"message", "detail", "error", "reason"} {
			if s := extractStructuredErrorText(v[k]); s != "" {
				return s
			}
		}
		if code, ok := v["code"]; ok && code != nil {
			if s := strings.TrimSpace(fmt.Sprint(code)); s != "" {
				return s
			}
		}
		if b, err := json.Marshal(v); err == nil {
			return strings.TrimSpace(string(b))
		}
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
	return ""
}

func hermesCommandFailure(payload map[string]any) (bool, string) {
	if payload == nil {
		return false, ""
	}
	outcome, _ := payload["outcome"].(string)
	status, _ := payload["status"].(string)
	rawErr := extractStructuredErrorText(payload["error"])
	if rawErr == "" {
		rawErr = extractStructuredErrorText(payload["error_detail"])
	}
	reason, _ := payload["failure_reason"].(string)
	surface, _ := payload["error_surface"].(map[string]any)
	surfaceCode := ""
	if surface != nil {
		surfaceCode, _ = surface["code"].(string)
	}
	failed := outcome == "failed" || status == "error" || status == "failed" ||
		strings.TrimSpace(rawErr) != "" || strings.TrimSpace(reason) != "" || len(surface) > 0
	if !failed {
		return false, ""
	}
	msg := strings.TrimSpace(rawErr)
	if msg == "" {
		if text, _ := payload["text"].(string); strings.TrimSpace(text) != "" {
			msg = strings.TrimSpace(text)
		}
	}
	if msg == "" {
		if content, _ := payload["content"].(string); strings.TrimSpace(content) != "" {
			msg = strings.TrimSpace(content)
		}
	}
	tag := strings.TrimSpace(reason)
	if tag == "" {
		tag = strings.TrimSpace(surfaceCode)
	}
	if msg == "" {
		if tag != "" {
			msg = "Hermes turn failed: " + tag
		} else {
			msg = "Hermes turn failed"
		}
	} else if tag != "" {
		lower := strings.ToLower(msg)
		if !strings.Contains(lower, strings.ToLower(tag)) &&
			!strings.Contains(lower, "quota") &&
			!strings.Contains(lower, "rate limit") &&
			!strings.Contains(lower, "allowance") &&
			!strings.Contains(lower, "429") {
			msg = fmt.Sprintf("[%s] %s", tag, msg)
		}
	}
	return true, msg
}

// Native row addresses use the same projection key as the history endpoint.
func projectHermesFinalMessageTx(ctx context.Context, tx *sql.Tx, aid, sid string, payload map[string]any) ([]store.Event, error) {
	text, _ := payload["text"].(string)
	if text == "" {
		text, _ = payload["content"].(string)
	}
	if text == "" {
		return nil, nil
	}
	commandID, _ := payload["command_id"].(string)
	corrID := commandID
	if corrID == "" {
		corrID, _ = payload["stream_id"].(string)
	}
	failed, _ := hermesCommandFailure(payload)
	receipt, _ := payload["persisted_turn"].(map[string]any)
	identity := receipt["final_assistant_row_id"]
	if identity == nil && failed && receipt != nil {
		if rowIDs, ok := receipt["row_ids"].([]any); ok && len(rowIDs) > 0 {
			last := rowIDs[len(rowIDs)-1]
			if last != nil && fmt.Sprint(last) != fmt.Sprint(receipt["user_row_id"]) {
				identity = last
			}
		}
	}
	if identity == nil && !failed {
		return nil, nil
	}
	var id string
	if identity != nil {
		rows, err := queryRows(ctx, tx, "SELECT source_id,source_session_id FROM sessions WHERE agent_id=? AND id=?", aid, sid)
		if err != nil {
			return nil, err
		}
		if len(rows) != 1 {
			return nil, fmt.Errorf("Hermes final message session missing")
		}
		source, _ := rows[0]["source_id"].(string)
		if source == "" {
			source = aid
		}
		nativeID, _ := rows[0]["source_session_id"].(string)
		if nativeID == "" {
			nativeID = sid
		}
		sum := sha256.Sum256([]byte(source + "\x00" + nativeID + "\x00" + fmt.Sprint(identity)))
		id = "history-message-" + hex.EncodeToString(sum[:])[:48]
	} else {
		key := corrID
		if key == "" {
			key, _ = payload["admission_id"].(string)
		}
		if key == "" {
			key = sid
		}
		id = "hermes-error-" + key
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	event := liveMessageEvent(aid, sid, id, "assistant", "message", text, corrID, false)
	event.Data["created_at"] = now
	return []store.Event{event}, nil
}
