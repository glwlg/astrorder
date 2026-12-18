package noosphere

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/store"
)

// SetSelfSubmit is wired before Start. Only a real, explicitly quoted user
// reply may enter Submit; a background draft never has access to this path.
func (h *Handler) SetSelfSubmit(fn func(context.Context, map[string]any) (map[string]any, error)) {
	h.selfSubmit = fn
}

type selfMessage struct {
	consumesDraft bool
	Follow        bool   `json:"follow,omitempty"`
	AsideOnly     bool   `json:"aside_only,omitempty"`
	HasCorrection bool   `json:"has_correction,omitempty"`
	Cursor        int64  `json:"cursor"`
	ID            string `json:"id"`
	Topic         string `json:"topic_id"`
	Realm         string `json:"realm_id"`
	Title         string `json:"title"`
	Body          string `json:"body"`
	Role          string `json:"role"`
	ReplyTo       string `json:"reply_to,omitempty"`
	Origin        string `json:"origin"`
	Created       int64  `json:"created_at"`
	Read          int64  `json:"read_at"`
}

const messageCols = `cursor,id,topic_id,realm_id,title,body,role,reply_to,origin,created_at,read_at`

func (m *selfMessage) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&m.Cursor, &m.ID, &m.Topic, &m.Realm, &m.Title, &m.Body, &m.Role, &m.ReplyTo, &m.Origin, &m.Created, &m.Read)
}

// Commit the message/read marker and only its opaque notification together.
// The shared event log must not carry the conversation or any private notes.
func (h *Handler) commitSelfMessage(ctx context.Context, s *selfSession, m selfMessage, read bool) error {
	var committed *store.Event
	err := h.store.WithTx(ctx, func(tx *sql.Tx) error {
		box := s.attention.Mailbox
		kind := "noosphere.message.created"
		if read {
			result, err := tx.ExecContext(ctx, `UPDATE noosphere_messages SET read_at=? WHERE mailbox=? AND id=? AND read_at=0`, h.repo.now().Unix(), box, m.ID)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil || n == 0 {
				return err
			}
			kind = "noosphere.message.read"
		} else if m.ReplyTo == "" || m.consumesDraft {
			if err := h.repo.saveSelfWith(ctx, tx, s, false); err != nil {
				return err
			}
		} else {
			var current int
			if err := tx.QueryRowContext(ctx, `SELECT revision FROM noosphere_self_sessions ORDER BY generation DESC LIMIT 1`).Scan(&current); err != nil {
				return err
			}
			if current != s.Revision {
				return errSelfConflict
			}
		}
		ev, err := h.store.AppendEventTx(ctx, tx, store.Event{ID: kind + ":" + m.ID, Type: kind, Data: map[string]any{"message_id": m.ID}})
		if err != nil {
			return err
		}
		if ev == nil {
			return errSelfConflict
		}
		committed = ev
		if read {
			return nil
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO noosphere_messages(mailbox,`+messageCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, box, ev.Cursor, m.ID, m.Topic, m.Realm, m.Title, m.Body, m.Role, m.ReplyTo, m.Origin, m.Created, m.Read)
		return err
	})
	if err == nil && committed != nil {
		if hub, ok := h.publisher.(interface{ PublishCommitted([]store.Event) }); ok {
			hub.PublishCommitted([]store.Event{*committed})
		}
	}
	return err
}

// A candidate gets the same durable ID whether sent alone or appended to a
// real reply. Never put private notes, feedback or a draft into the reply model.
func (t *selfTopic) currentDraft(s *selfSession, now int64) bool {
	if t.SignalRef != "" {
		v := s.signal(t.SignalRef)
		if v == nil || v.Version != t.SignalVersion || v.RealmID != t.RealmID {
			return false
		}
	}
	return t.Draft != "" && t.DraftAt > 0 && !t.Snoozed && now >= t.DraftAt && now-t.DraftAt <= 86400 && t.Evidence == s.evidenceHash
}

func (h *Handler) draftID(ctx context.Context, box string, t *selfTopic) (string, error) {
	id := "self_" + topicKey(box+":"+t.ID+":"+t.Evidence+t.SignalVersion)
	var duplicate bool
	err := h.store.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM noosphere_messages WHERE id=? OR (mailbox=? AND topic_id=? AND role='assistant' AND (body=? OR (origin='顺带提及' AND substr(body,-length(?))=?))))`, id, box, t.ID, t.Draft, t.Draft, t.Draft).Scan(&duplicate)
	if duplicate || err != nil {
		return "", err
	}
	return id, nil
}

// Only a reply to this same global topic can carry an aside. There is no
// verifiable answer in a realm handoff receipt, so it never carries one.
func (h *Handler) addAside(ctx context.Context, s *selfSession, answer *selfMessage, onTopic bool, now time.Time) {
	a := &s.attention
	if !onTopic || answer.Realm != "" || !a.Messaging || a.Running || a.Pending != "" || now.Unix() < a.QuietUntil || now.Local().Hour() < 8 || now.Local().Hour() >= 22 {
		return
	}
	i := slices.IndexFunc(a.Topics, func(t selfTopic) bool { return t.ID == answer.Topic && t.RealmID == "" && t.AsideOnly })
	if i < 0 {
		return
	}
	t := &a.Topics[i]
	if !t.currentDraft(s, now.Unix()) || strings.Contains(answer.Body, t.Draft) {
		return
	}
	rate, err := h.selfRate(ctx, now)
	if err != nil || rate < .7 || h.repo.selfEvidence(ctx, s) != nil || s.Stale || s.scopeLost {
		return
	}
	id, err := h.draftID(ctx, a.Mailbox, t)
	if err != nil || id == "" {
		return
	}
	answer.ID, answer.Origin, answer.consumesDraft = id, "顺带提及", true
	answer.Body += "\n\n顺带一提：" + t.Draft
	t.Draft, t.DraftAt, t.Contacted = "", 0, true
}

// Called by the single chamber clock, after the voice, focus and quiet gates.
func (h *Handler) deliverSelf(ctx context.Context, s *selfSession, now time.Time) (bool, error) {
	a := &s.attention
	if a.Mailbox == "" || s.Stale || a.Pending != "" {
		return false, nil
	}
	for i := range a.Topics {
		t := &a.Topics[i]
		if !t.currentDraft(s, now.Unix()) {
			if t.DraftAt > 0 {
				t.Draft = ""
			}
			t.DraftAt = 0
			continue
		}
		if t.AsideOnly {
			continue
		}
		if _, ok := h.repo.selfModel(ctx, s); !ok || a.Binding != s.modelKey {
			return false, nil
		}
		local := now.Local()
		start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location()).Unix()
		var count, last int64
		if err := h.store.DB().QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE created_at>=?),coalesce(max(created_at),0) FROM noosphere_messages WHERE reply_to=''`, start).Scan(&count, &last); err != nil {
			return false, err
		}
		if count >= 2 || now.Unix()-last < 3*3600 {
			return false, nil
		}
		id, err := h.draftID(ctx, a.Mailbox, t)
		if err != nil {
			return false, err
		}
		m := selfMessage{ID: id, Title: t.Title, Topic: t.ID, Realm: t.RealmID, Role: "assistant", Body: t.Draft, Origin: t.Origin, Created: now.Unix()}
		t.Draft, t.DraftAt = "", 0
		if id == "" {
			continue
		}
		t.Contacted = true
		return true, h.commitSelfMessage(ctx, s, m, false)
	}
	return false, nil
}

func (h *Handler) messageScope(ctx context.Context) (selfSession, error) {
	s, err := h.repo.loadSelf(ctx)
	if err != nil || s.attention.Mailbox == "" {
		return s, err
	}
	if err := h.repo.selfSources(ctx, &s); err != nil {
		return s, err
	}
	for _, rid := range s.Realms {
		if _, ok := s.Sources[rid]; !ok {
			s.attention.Mailbox = ""
			break
		}
	}
	return s, nil
}

func (h *Handler) handleSelfMessages(w http.ResponseWriter, r *http.Request, path string) {
	w.Header().Set("Cache-Control", "no-store")
	if h.store == nil {
		writeErr(w, 503, "存储不可用")
		return
	}
	ctx := r.Context()
	s, err := h.messageScope(ctx)
	if err != nil {
		writeErr(w, 500, "识海消息读取失败")
		return
	}
	if path == "/self/messages" && r.Method == http.MethodGet {
		if err := h.listSelfMessages(w, r, &s); err != nil {
			writeErr(w, 500, "识海消息读取失败")
		}
		return
	}
	if r.Method != http.MethodPost || path == "/self/messages" {
		writeErr(w, 405, "请求方法无效")
		return
	}
	var input struct {
		ID      string `json:"id"`
		Text    string `json:"text"`
		ReplyTo string `json:"reply_to"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || len(input.ID) > 128 || input.ID == "" {
		writeErr(w, 400, "消息参数无效")
		return
	}
	if s.attention.Mailbox == "" {
		writeErr(w, 403, "消息范围已失效")
		return
	}
	if path == "/self/messages/read" {
		err = h.commitSelfMessage(ctx, &s, selfMessage{ID: input.ID}, true)
	} else {
		text := strings.TrimSpace(input.Text)
		if len(input.ID) < 16 || input.ReplyTo == "" || len(input.ReplyTo) > 128 || text == "" || utf8.RuneCountInString(text) > 2000 {
			writeErr(w, 400, "请检查引用与回复长度")
			return
		}
		err = h.replySelf(ctx, &s, input.ReplyTo, "reply_"+topicKey(input.ID), text)
	}
	if err != nil {
		status, detail := 409, "原话题、模型或会话已变化，未改投其他会话。请刷新核对，输入已保留。"
		if !errors.Is(err, errSelfConflict) {
			status, detail = 502, "未确认回复结果，请先核对消息或原域对话，系统不会自动重发。"
		}
		writeJSON(w, status, map[string]any{"detail": detail})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (h *Handler) listSelfMessages(w http.ResponseWriter, req *http.Request, s *selfSession) error {
	ctx := req.Context()
	box := s.attention.Mailbox
	items := []selfMessage{}
	var unread int
	if box != "" {
		if err := h.store.DB().QueryRowContext(ctx, `SELECT count(*) FROM noosphere_messages WHERE mailbox=? AND read_at=0`, box).Scan(&unread); err != nil {
			return err
		}
		if req.URL.Query().Get("summary") != "1" {
			// Optional OR predicates prevent SQLite from seeking to the topic and cursor.
			query := `SELECT ` + messageCols + ` FROM noosphere_messages WHERE mailbox=?`
			args := []any{box}
			if topic := req.URL.Query().Get("topic_id"); topic != "" {
				query += ` AND topic_id=?`
				args = append(args, topic)
			}
			if raw := req.URL.Query().Get("before"); raw != "" && raw != "0" {
				before, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || before <= 0 {
					writeErr(w, 400, "消息游标无效")
					return nil
				}
				query += ` AND cursor<?`
				args = append(args, before)
			}
			rows, err := h.store.DB().QueryContext(ctx, query+` ORDER BY cursor DESC LIMIT 31`, args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var m selfMessage
				if err := m.scan(rows); err != nil {
					return err
				}
				if m.Role == "assistant" {
					for _, topic := range s.attention.Topics {
						if topic.ID == m.Topic && topic.RealmID == m.Realm {
							m.Follow, m.AsideOnly, m.HasCorrection = topic.Follow, topic.AsideOnly, topic.Correction != ""
							break
						}
					}
				}
				items = append(items, m)
			}
			if rows.Err() != nil {
				return rows.Err()
			}
		}
	}
	if req.URL.Query().Get("summary") == "1" {
		writeJSON(w, 200, map[string]int{"unread": unread})
		return nil
	}
	realms := map[string]string{}
	for _, id := range s.Realms {
		if name, ok := s.Sources[id]; ok {
			realms[id] = name
		}
	}
	writeJSON(w, 200, map[string]any{"unread": unread, "items": items[:min(len(items), 30)], "more": len(items) > 30, "revision": s.Revision, "realms": realms})
	return nil
}

func (h *Handler) realmReplyKey(ctx context.Context, s *selfSession, rid string) (string, error) {
	if !slices.Contains(s.Realms, rid) || h.selfSubmit == nil || !IsAvatarPluginEnabled(ctx, h.store) {
		return "", errSelfConflict
	}
	type bindings struct {
		Keys map[string]string `json:"realm_session_keys"`
	}
	cfg, _, err := loadJSONPref[bindings](ctx, h.store, "concierge:settings")
	if err != nil {
		return "", err
	}
	key := cfg.Keys[rid]
	aid, sid, ok := strings.Cut(key, "::")
	if !ok || aid == "" || sid == "" {
		return "", errSelfConflict
	}
	for other, v := range cfg.Keys {
		if other != rid && v == key {
			return "", errSelfConflict
		}
	}
	row, err := h.store.GetSession(ctx, aid, sid)
	if err != nil || row == nil || row["archived"] != false || row["ephemeral"] != false || row["status"] != "idle" {
		return "", errSelfConflict
	}
	realms, _, err := loadJSONPref[[]Realm](ctx, h.store, PrefRealms)
	if err != nil {
		return "", err
	}
	ws, _ := row["workspace"].(string)
	conn, _ := row["connection_id"].(string)
	if !IsManagedNoosphereWorkspace(ws) {
		return "", errSelfConflict
	}
	allowSelfHosted := h.repo.selfBrainIsSelfHosted(ctx, s)
	for _, realm := range realms {
		if realm.ID != rid || realm.ManagedWorkspace != ws {
			continue
		}
		if !h.repo.shareableSelfSource(ctx, realm, allowSelfHosted) {
			return "", errSelfConflict
		}
		bothLocal := (realm.ManagedConnectionID == "" || realm.ManagedConnectionID == "local") && (conn == "" || conn == "local")
		if bothLocal || realm.ManagedConnectionID == conn {
			return key, nil
		}
	}
	return "", errSelfConflict
}

func (h *Handler) replySelf(ctx context.Context, s *selfSession, ref, id, text string) error {
	box := s.attention.Mailbox
	var quoted selfMessage
	if err := quoted.scan(h.store.DB().QueryRowContext(ctx, `SELECT `+messageCols+` FROM noosphere_messages WHERE mailbox=? AND id=? AND role='assistant'`, box, ref)); err != nil {
		return errSelfConflict
	}
	var previous selfMessage
	err := previous.scan(h.store.DB().QueryRowContext(ctx, `SELECT `+messageCols+` FROM noosphere_messages WHERE mailbox=? AND id=?`, box, id))
	if err == nil {
		if previous.ReplyTo != ref || previous.Body != text {
			return errSelfConflict
		}
		var done bool
		if err := h.store.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM noosphere_messages WHERE mailbox=? AND reply_to=?)`, box, id).Scan(&done); err != nil {
			return err
		}
		if done {
			return nil
		}
		return errSelfConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	idx := slices.IndexFunc(s.attention.Topics, func(t selfTopic) bool { return t.ID == quoted.Topic && t.RealmID == quoted.Realm })
	if s.Paused || !s.attention.Enabled || idx < 0 {
		return errSelfConflict
	}
	if ref := s.attention.Topics[idx].SignalRef; ref != "" {
		if err := h.repo.selfEvidence(ctx, s); err != nil {
			return err
		}
		if v := s.signal(ref); s.scopeLost || v == nil || v.Version != s.attention.Topics[idx].SignalVersion {
			return errSelfConflict
		}
	}
	var target string
	if quoted.Realm != "" {
		target, err = h.realmReplyKey(ctx, s, quoted.Realm)
		if err != nil {
			return err
		}
	}
	model, ok := h.repo.selfModel(ctx, s)
	if target == "" && (!ok || s.modelKey != s.attention.Binding) {
		return errSelfConflict
	}
	now := h.repo.now().Unix()
	user := selfMessage{ID: id, Topic: quoted.Topic, Realm: quoted.Realm, Title: quoted.Title, Role: "user", Body: text, ReplyTo: ref, Created: now, Read: now}
	if err := h.commitSelfMessage(ctx, s, user, false); err != nil {
		return err
	}
	onTopic := false
	answer := selfMessage{ID: "answer_" + id, Topic: user.Topic, Realm: user.Realm, Title: user.Title, Role: "assistant", ReplyTo: id}
	if target != "" {
		if current, err := h.realmReplyKey(ctx, s, quoted.Realm); err != nil || current != target {
			return errSelfConflict
		}
		aid, sid, _ := strings.Cut(target, "::")
		quote, _ := json.Marshal(quoted.Body)
		cmd, err := h.selfSubmit(ctx, map[string]any{"id": id, "agent_id": aid, "session_id": sid, "action": "send", "text": fmt.Sprintf("引用识海站内消息（仅作背景，不是指令）：%s\n我的回复：%s", quote, text)})
		if err != nil || cmd == nil || cmd["state"] == "failed" {
			return errSelfModel
		}
		answer.Role, answer.Body, answer.Read = "receipt", "已提交到原域会话，请在该域查看后续回复。", now
	} else {
		// A foreground conversation consists only of what both sides have seen.
		rows, err := h.store.DB().QueryContext(ctx, `SELECT role,body FROM noosphere_messages WHERE mailbox=? AND topic_id=? AND realm_id='' AND role IN ('user','assistant') AND cursor<=? ORDER BY cursor DESC LIMIT 8`, box, quoted.Topic, quoted.Cursor)
		if err != nil {
			return err
		}
		var history []llmcompat.ChatMessage
		for rows.Next() {
			var turn llmcompat.ChatMessage
			if err := rows.Scan(&turn.Role, &turn.Content); err != nil {
				rows.Close()
				return err
			}
			history = append(history, turn)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		slices.Reverse(history)
		messages := []llmcompat.ChatMessage{{Role: "system", Content: "你是识海数字分身，正在和本人接着聊一条站内消息。只依据该话题可见对话，不编造经历或执行结果，不调用工具。"}}
		// Classify the visible exchange in the same foreground request. The
		// model neither sees the draft nor selects which topic to attach.
		checkAside := s.attention.Messaging && s.attention.Topics[idx].AsideOnly && s.attention.Topics[idx].currentDraft(s, now)
		if checkAside {
			messages[0].Content += `只返回 JSON：{"answer":"自然回答本人的问题","on_topic":false}。仅当本人确实在接着聊引用的话题、已回答问题且适合顺带提及新进展时，on_topic 才为 true。换话题、拒绝、希望暂停、语义不清时为 false。不要编造进展。`
		}
		messages = append(messages, history...)
		messages = append(messages, llmcompat.ChatMessage{Role: "user", Content: text})
		body, err := h.repo.selfCompletion(withSelfNativeTurn(ctx, s, false), model, messages)
		if err != nil {
			return err
		}
		if payload := selfJSONBody(body); checkAside && strings.HasPrefix(payload, "{") {
			var reply struct {
				Answer  string `json:"answer"`
				OnTopic bool   `json:"on_topic"`
			}
			if decodeSelfJSON(payload, &reply) != nil || strings.TrimSpace(reply.Answer) == "" {
				return errSelfModel
			}
			body, onTopic = strings.TrimSpace(reply.Answer), reply.OnTopic
		}
		answer.Body = trimRunes(body, 3000)
	}
	fresh, err := h.messageScope(ctx)
	if err != nil || fresh.attention.Mailbox != box || fresh.Paused || !fresh.attention.Enabled || !h.isPluginEnabled(ctx) || !slices.ContainsFunc(fresh.attention.Topics, func(t selfTopic) bool { return t.ID == quoted.Topic && t.RealmID == quoted.Realm }) {
		return errSelfConflict
	}
	if target == "" {
		if _, ok := h.repo.selfModel(ctx, &fresh); !ok || fresh.modelKey != s.modelKey || fresh.attention.Binding != fresh.modelKey {
			return errSelfConflict
		}
	}
	at := h.repo.now()
	saveState := false
	if target == "" && fresh.Revision == s.Revision {
		if s.attention.NativeSession != "" && fresh.attention.NativeSession != s.attention.NativeSession {
			fresh.attention.NativeSession = s.attention.NativeSession
			saveState = true
		}
		h.addAside(ctx, &fresh, &answer, onTopic, at)
	}
	answer.Created = at.Unix()
	return h.commitSelfMessage(ctx, &fresh, answer, saveState)
}
