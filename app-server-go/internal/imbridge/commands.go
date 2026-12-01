package imbridge

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
)

type approvalSnapshotItem struct {
	ID           string
	AgentID      string
	SessionID    string
	SessionTitle string
	Title        string
	Detail       string
}

func (s *Service) handleSlashCommand(ctx context.Context, msg InboundMessage, raw string) bool {
	trimmed := strings.TrimSpace(raw)
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return false
	}
	cmd := strings.ToLower(strings.Split(fields[0], "@")[0])
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
	chatKey := targetKey(msg.Channel, msg.TargetID)

	switch cmd {
	case "/help", "/h", "/start":
		_ = s.replyToInbound(ctx, msg, buildHelpText())
		return true

	case "/sessions", "/ls":
		_ = s.replyToInbound(ctx, msg, s.buildFrozenSessionsList(ctx, chatKey, msg.Channel, msg.TargetID, rest, false))
		return true

	case "/running":
		_ = s.replyToInbound(ctx, msg, s.buildFrozenSessionsList(ctx, chatKey, msg.Channel, msg.TargetID, rest, true))
		return true

	case "/use", "/u", "/bind":
		s.handleUseCommand(ctx, msg, chatKey, rest)
		return true

	case "/unbind":
		s.DeleteBinding(chatKey)
		s.mu.Lock()
		delete(s.sessionSnapshots, chatKey)
		s.mu.Unlock()
		_ = s.replyToInbound(ctx, msg, "已解除当前聊天的独立会话绑定。")
		return true

	case "/status", "/st":
		_ = s.replyToInbound(ctx, msg, s.buildStatusCommandText(ctx, msg.Channel, msg.TargetID))
		return true

	case "/last", "/tail":
		count := 3
		if rest != "" {
			if n, err := strconv.Atoi(strings.Fields(rest)[0]); err == nil && n >= 1 {
				if n > 8 {
					n = 8
				}
				count = n
			}
		}
		_ = s.replyToInbound(ctx, msg, s.buildLastMessagesText(ctx, msg.Channel, msg.TargetID, count))
		return true

	case "/stop":
		s.handleStopCommand(ctx, msg)
		return true

	case "/queue", "/q":
		s.handleQueueCommand(ctx, msg, rest)
		return true

	case "/approvals", "/ap":
		_ = s.replyToInbound(ctx, msg, s.buildFrozenApprovalsList(ctx, chatKey))
		return true

	case "/approve", "/ok":
		s.handleApprovalDecision(ctx, msg, chatKey, rest, true)
		return true

	case "/reject", "/no":
		s.handleApprovalDecision(ctx, msg, chatKey, rest, false)
		return true

	case "/get", "/file":
		s.handleGetFileCommand(ctx, msg, rest)
		return true

	case "/bots":
		_ = s.replyToInbound(ctx, msg, s.buildFrozenBotsList(ctx, chatKey))
		return true

	case "/bot":
		s.handleBotDispatchCommand(ctx, msg, chatKey, rest)
		return true

	default:
		return false
	}
}

func buildHelpText() string {
	return strings.Join([]string{
		"星序消息通道指令速查：",
		"",
		"【会话切换（序号自动锁定）】",
		"• /sessions [关键词]（/ls）— 列出最近会话并锁定编号",
		"• /running — 只看运行中 / 待审批会话并锁定编号",
		"• /use <序号|ID>（/u）— 切换到锁定列表中的对应会话",
		"• /status（/st）— 查看当前会话状态、工作区与待审批数",
		"• /unbind — 解除当前聊天绑定",
		"",
		"【会话查看与控制】",
		"• /last [条数]（/tail）— 查看当前会话最近回复（默认 3 条）",
		"• /queue <内容>（/q）— 追加排队指令，不打断当前任务",
		"• /stop — 停止当前会话正在运行的任务",
		"",
		"【远程审批】",
		"• /approvals（/ap）— 查看所有待审批操作并锁定编号",
		"• /approve [序号]（/ok）— 批准待审批操作",
		"• /reject [序号]（/no）— 拒绝待审批操作",
		"",
		"【文件与专业 Bot】",
		"• /get <路径>（/file）— 从当前工作区把图片/文件发到此聊天",
		"• /bots — 列出可用专业 Bot 并锁定编号",
		"• /bot <序号|名称> <任务> — 向专业 Bot 派单并回传结果",
	}, "\n")
}

func sessionStatusBadge(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running":
		return "🟢"
	case "waiting_approval":
		return "⏳"
	case "error":
		return "🔴"
	default:
		return "⚪"
	}
}

func sessionWorkspaceLabel(item SessionOption) string {
	if strings.TrimSpace(item.ProjectName) != "" {
		return strings.TrimSpace(item.ProjectName)
	}
	ws := strings.TrimSpace(item.Workspace)
	if ws == "" {
		return ""
	}
	clean := strings.TrimRight(strings.ReplaceAll(ws, "\\", "/"), "/")
	base := path.Base(clean)
	if base == "" || base == "." || base == "/" {
		return ""
	}
	return base
}

func (s *Service) buildFrozenSessionsList(ctx context.Context, chatKey, channel, targetID, keyword string, runningOnly bool) string {
	all, err := s.ListSessions(ctx, 200)
	if err != nil || len(all) == 0 {
		return "暂无可用星序会话，请先在星序桌面端或 PWA 创建一个会话。"
	}
	kw := strings.ToLower(strings.TrimSpace(keyword))
	filtered := make([]SessionOption, 0, 12)
	for _, item := range all {
		if runningOnly {
			st := strings.ToLower(strings.TrimSpace(item.Status))
			if st != "running" && st != "waiting_approval" {
				continue
			}
		}
		if kw != "" {
			haystack := strings.ToLower(item.Title + " " + item.ProjectName + " " + item.Workspace + " " + item.AgentID + " " + item.SessionID)
			if !strings.Contains(haystack, kw) {
				continue
			}
		}
		filtered = append(filtered, item)
		if len(filtered) >= 12 {
			break
		}
	}
	if len(filtered) == 0 {
		if runningOnly {
			return "当前没有正在运行或等待审批的会话。发送 /sessions 查看全部最近会话。"
		}
		return fmt.Sprintf("未找到包含「%s」的会话。", keyword)
	}

	// Freeze exact ordered snapshot for this chat until /use or next /sessions.
	snapshot := append([]SessionOption(nil), filtered...)
	s.mu.Lock()
	s.sessionSnapshots[chatKey] = snapshot
	s.mu.Unlock()

	currentKey := s.resolveBoundSessionKey(channel, targetID)
	var b strings.Builder
	switch {
	case runningOnly:
		b.WriteString("运行中 / 待审批会话（序号已锁定，回复 /use <序号> 切换）：\n")
	case kw != "":
		b.WriteString(fmt.Sprintf("搜索「%s」结果（序号已锁定，回复 /use <序号> 切换）：\n", keyword))
	default:
		b.WriteString("最近星序会话（序号已锁定，回复 /use <序号> 切换）：\n")
	}
	for i, item := range snapshot {
		star := ""
		if item.Key == currentKey {
			star = " ★"
		}
		wsLabel := sessionWorkspaceLabel(item)
		meta := ""
		if wsLabel != "" {
			meta = fmt.Sprintf(" (%s)", truncateRunes(wsLabel, 18))
		}
		b.WriteString(fmt.Sprintf("%d. %s %s%s%s\n", i+1, sessionStatusBadge(item.Status), truncateRunes(item.Title, 32), meta, star))
	}
	b.WriteString("提示：编号在 /use 或再次 /sessions 前固定不变；也可输入 /sessions <关键词> 筛选。")
	return strings.TrimSpace(b.String())
}

func (s *Service) buildUnboundHelpText(ctx context.Context, msg InboundMessage) string {
	chatKey := targetKey(msg.Channel, msg.TargetID)
	return "当前聊天尚未绑定星序会话。\n\n" + s.buildFrozenSessionsList(ctx, chatKey, msg.Channel, msg.TargetID, "", false)
}

func (s *Service) handleUseCommand(ctx context.Context, msg InboundMessage, chatKey, arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		_ = s.replyToInbound(ctx, msg, "用法：/use <序号|session_id>\n先发送 /sessions 锁定编号，再发送 /use <序号>。")
		return
	}

	s.mu.Lock()
	frozen := append([]SessionOption(nil), s.sessionSnapshots[chatKey]...)
	s.mu.Unlock()

	var chosen string
	var chosenTitle string
	usedSnapshot := false

	if idx, err := strconv.Atoi(arg); err == nil {
		if len(frozen) == 0 {
			_ = s.replyToInbound(ctx, msg, "当前没有锁定的会话列表，请先发送 /sessions（或 /running），再输入 /use <序号>。")
			return
		}
		if idx < 1 || idx > len(frozen) {
			_ = s.replyToInbound(ctx, msg, fmt.Sprintf("序号超出范围（当前锁定共 %d 条），请发送 1~%d 或重新 /sessions。", len(frozen), len(frozen)))
			return
		}
		chosen = frozen[idx-1].Key
		chosenTitle = frozen[idx-1].Title
		usedSnapshot = true
	} else if strings.Contains(arg, "::") {
		chosen = arg
	} else {
		// Check frozen list first, then fall back to full session list for explicit ID/title match.
		searchSpace := frozen
		if len(searchSpace) == 0 {
			searchSpace, _ = s.ListSessions(ctx, 100)
		}
		lower := strings.ToLower(arg)
		for _, item := range searchSpace {
			if item.SessionID == arg || strings.HasPrefix(strings.ToLower(item.SessionID), lower) {
				chosen = item.Key
				chosenTitle = item.Title
				break
			}
		}
		if chosen == "" {
			all, _ := s.ListSessions(ctx, 100)
			for _, item := range all {
				if item.SessionID == arg || strings.HasPrefix(strings.ToLower(item.SessionID), lower) {
					chosen = item.Key
					chosenTitle = item.Title
					break
				}
			}
		}
	}

	if chosen == "" {
		_ = s.replyToInbound(ctx, msg, fmt.Sprintf("未找到匹配「%s」的会话，请发送 /sessions 核对。", arg))
		return
	}

	b, err := s.UpsertBinding(ctx, msg.Channel, msg.TargetID, chosen)
	if err != nil {
		_ = s.replyToInbound(ctx, msg, "绑定失败："+err.Error())
		return
	}
	if usedSnapshot {
		s.mu.Lock()
		delete(s.sessionSnapshots, chatKey)
		s.mu.Unlock()
	}
	title := firstNonEmpty(b.SessionTitle, chosenTitle, b.SessionKey)
	_ = s.replyToInbound(ctx, msg, fmt.Sprintf("已切换到会话：%s\n可发 /last 查看最近上下文，或直接发消息/图片对话。", title))
}

func (s *Service) buildStatusCommandText(ctx context.Context, channel, targetID string) string {
	bound := s.resolveBoundSessionKey(channel, targetID)
	pendingCount := 0
	if s.options.Store != nil {
		if approvals, err := s.options.Store.PendingApprovals(ctx); err == nil {
			pendingCount = len(approvals)
		}
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("通道：%s（在线）", channelDisplayName(channel)))
	if bound == "" {
		lines = append(lines, "当前未绑定会话，发送 /sessions 选择会话。")
	} else {
		title := firstNonEmpty(s.lookupSessionTitle(ctx, bound), bound)
		ws, status := s.lookupSessionMeta(ctx, bound)
		lines = append(lines, fmt.Sprintf("当前会话：%s %s", sessionStatusBadge(status), title))
		if ws != "" {
			lines = append(lines, "工作区："+ws)
		}
		lines = append(lines, "状态："+firstNonEmpty(status, "idle"))
	}
	if pendingCount > 0 {
		lines = append(lines, fmt.Sprintf("待审批操作：%d 项（发 /approvals 查看，/ok 批准）", pendingCount))
	}
	return strings.Join(lines, "\n")
}

func (s *Service) lookupSessionMeta(ctx context.Context, sessionKey string) (workspace, status string) {
	if s.options.Store == nil || !strings.Contains(sessionKey, "::") {
		return "", ""
	}
	parts := strings.SplitN(sessionKey, "::", 2)
	row, err := s.options.Store.GetSession(ctx, parts[0], parts[1])
	if err != nil || row == nil {
		return "", ""
	}
	ws, _ := row["workspace"].(string)
	st, _ := row["status"].(string)
	return strings.TrimSpace(ws), strings.TrimSpace(st)
}

func (s *Service) buildLastMessagesText(ctx context.Context, channel, targetID string, count int) string {
	bound := s.resolveBoundSessionKey(channel, targetID)
	if bound == "" {
		return "当前未绑定会话，请先发 /sessions 并 /use <序号> 绑定。"
	}
	if s.options.HistoryReader == nil {
		return "当前未启用会话历史读取。"
	}
	parts := strings.SplitN(bound, "::", 2)
	if len(parts) != 2 {
		return "绑定的会话格式无效。"
	}
	msgs, err := s.options.HistoryReader(ctx, parts[0], parts[1], 30)
	if err != nil {
		return "读取最近消息失败：" + err.Error()
	}
	type entry struct {
		role string
		text string
	}
	collected := make([]entry, 0, count)
	for i := len(msgs) - 1; i >= 0 && len(collected) < count; i-- {
		m := msgs[i]
		role, _ := m["role"].(string)
		kind, _ := m["kind"].(string)
		if role != "user" && role != "assistant" {
			continue
		}
		if kind == "thinking" || kind == "tool" {
			continue
		}
		txt, _ := m["text"].(string)
		txt = strings.TrimSpace(txt)
		if txt == "" {
			continue
		}
		collected = append(collected, entry{role: role, text: txt})
	}
	if len(collected) == 0 {
		return "该会话暂无文字消息记录。"
	}
	// Reverse to chronological order.
	for i, j := 0, len(collected)-1; i < j; i, j = i+1, j-1 {
		collected[i], collected[j] = collected[j], collected[i]
	}
	title := firstNonEmpty(s.lookupSessionTitle(ctx, bound), parts[1])
	var b strings.Builder
	b.WriteString(fmt.Sprintf("【%s】最近 %d 条消息：\n", truncateRunes(title, 28), len(collected)))
	for _, e := range collected {
		who := "Agent"
		if e.role == "user" {
			who = "我"
		}
		b.WriteString(fmt.Sprintf("\n[%s]\n%s\n", who, truncateRunes(e.text, 500)))
	}
	return strings.TrimSpace(b.String())
}

func (s *Service) handleStopCommand(ctx context.Context, msg InboundMessage) {
	bound := s.resolveBoundSessionKey(msg.Channel, msg.TargetID)
	if bound == "" {
		_ = s.replyToInbound(ctx, msg, "当前未绑定会话，无法停止任务。")
		return
	}
	if s.options.SessionSubmit == nil {
		_ = s.replyToInbound(ctx, msg, "会话控制服务未就绪。")
		return
	}
	parts := strings.SplitN(bound, "::", 2)
	if len(parts) != 2 {
		return
	}
	_, err := s.options.SessionSubmit(ctx, map[string]any{
		"id":         "im-stop-" + randomHexBytes(6),
		"agent_id":   parts[0],
		"session_id": parts[1],
		"action":     "stop",
		"target_id":  parts[1],
	})
	if err != nil {
		_ = s.replyToInbound(ctx, msg, "发送停止指令失败："+err.Error())
		return
	}
	_ = s.replyToInbound(ctx, msg, fmt.Sprintf("已向会话「%s」发送停止指令。", firstNonEmpty(s.lookupSessionTitle(ctx, bound), parts[1])))
}

func (s *Service) handleQueueCommand(ctx context.Context, msg InboundMessage, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		_ = s.replyToInbound(ctx, msg, "用法：/queue <要排队的指令内容>（别名 /q）")
		return
	}
	bound := s.resolveBoundSessionKey(msg.Channel, msg.TargetID)
	if bound == "" {
		_ = s.replyToInbound(ctx, msg, "当前未绑定会话，请先 /sessions 并 /use <序号>。")
		return
	}
	if s.options.SessionSubmit == nil {
		_ = s.replyToInbound(ctx, msg, "会话投递服务未就绪。")
		return
	}
	parts := strings.SplitN(bound, "::", 2)
	if len(parts) != 2 {
		return
	}
	s.mu.Lock()
	s.pendingReplies[bound] = pendingReplyRoute{
		Channel:      msg.Channel,
		TargetID:     msg.TargetID,
		ContextToken: msg.ContextToken,
		CreatedAt:    time.Now(),
	}
	s.mu.Unlock()
	_, err := s.options.SessionSubmit(ctx, map[string]any{
		"id":             "im-q-" + randomHexBytes(6),
		"agent_id":       parts[0],
		"session_id":     parts[1],
		"action":         "enqueue",
		"text":           text,
		"attachment_ids": []any{},
		"target_id":      nil,
	})
	if err != nil {
		_ = s.replyToInbound(ctx, msg, "加入队列失败："+err.Error())
		return
	}
	_ = s.replyToInbound(ctx, msg, fmt.Sprintf("已加入「%s」排队队列，将在当前任务结束后自动执行。", firstNonEmpty(s.lookupSessionTitle(ctx, bound), parts[1])))
}

func (s *Service) loadPendingApprovals(ctx context.Context) []approvalSnapshotItem {
	if s.options.Store == nil {
		return nil
	}
	rows, err := s.options.Store.PendingApprovals(ctx)
	if err != nil || len(rows) == 0 {
		return nil
	}
	items := make([]approvalSnapshotItem, 0, len(rows))
	for _, row := range rows {
		id, _ := row["id"].(string)
		aid, _ := row["agent_id"].(string)
		sid, _ := row["session_id"].(string)
		if id == "" || aid == "" || sid == "" {
			continue
		}
		title, _ := row["title"].(string)
		detail, _ := row["detail"].(string)
		method, _ := row["method"].(string)
		sessTitle := firstNonEmpty(s.lookupSessionTitle(ctx, aid+"::"+sid), sid)
		items = append(items, approvalSnapshotItem{
			ID:           id,
			AgentID:      aid,
			SessionID:    sid,
			SessionTitle: sessTitle,
			Title:        firstNonEmpty(title, method, "操作审批"),
			Detail:       strings.TrimSpace(detail),
		})
	}
	return items
}

func (s *Service) buildFrozenApprovalsList(ctx context.Context, chatKey string) string {
	items := s.loadPendingApprovals(ctx)
	s.mu.Lock()
	if len(items) > 0 {
		s.approvalSnapshots[chatKey] = append([]approvalSnapshotItem(nil), items...)
	} else {
		delete(s.approvalSnapshots, chatKey)
	}
	s.mu.Unlock()
	if len(items) == 0 {
		return "当前没有等待审批的操作。"
	}
	var b strings.Builder
	b.WriteString("待审批列表（编号已锁定，发 /ok <序号> 批准，/no <序号> 拒绝）：\n")
	for i, it := range items {
		desc := truncateRunes(firstNonEmpty(it.Detail, it.Title), 60)
		b.WriteString(fmt.Sprintf("%d. [%s] %s — %s\n", i+1, truncateRunes(it.SessionTitle, 20), truncateRunes(it.Title, 24), desc))
	}
	return strings.TrimSpace(b.String())
}

func (s *Service) handleApprovalDecision(ctx context.Context, msg InboundMessage, chatKey, arg string, approve bool) {
	if s.options.SessionSubmit == nil {
		_ = s.replyToInbound(ctx, msg, "审批控制服务未就绪。")
		return
	}
	arg = strings.TrimSpace(arg)
	s.mu.Lock()
	frozen := append([]approvalSnapshotItem(nil), s.approvalSnapshots[chatKey]...)
	s.mu.Unlock()

	var target *approvalSnapshotItem
	if arg == "" {
		live := s.loadPendingApprovals(ctx)
		if len(live) == 0 {
			_ = s.replyToInbound(ctx, msg, "当前没有待审批的操作。")
			return
		}
		if len(live) == 1 {
			target = &live[0]
		} else {
			// Check if bound session has exactly one pending approval.
			bound := s.resolveBoundSessionKey(msg.Channel, msg.TargetID)
			var inBound []approvalSnapshotItem
			for _, it := range live {
				if it.AgentID+"::"+it.SessionID == bound {
					inBound = append(inBound, it)
				}
			}
			if len(inBound) == 1 {
				target = &inBound[0]
			} else {
				_ = s.replyToInbound(ctx, msg, "当前有多个待审批项，请指定编号：\n\n"+s.buildFrozenApprovalsList(ctx, chatKey))
				return
			}
		}
	} else if idx, err := strconv.Atoi(arg); err == nil {
		if len(frozen) == 0 {
			_ = s.replyToInbound(ctx, msg, "请先发送 /approvals 锁定编号后再使用 /ok <序号> 或 /no <序号>。")
			return
		}
		if idx < 1 || idx > len(frozen) {
			_ = s.replyToInbound(ctx, msg, fmt.Sprintf("编号超出范围（共 %d 项），请重新发送 /approvals。", len(frozen)))
			return
		}
		chosen := frozen[idx-1]
		target = &chosen
	} else {
		for _, it := range s.loadPendingApprovals(ctx) {
			if it.ID == arg {
				chosen := it
				target = &chosen
				break
			}
		}
	}

	if target == nil {
		_ = s.replyToInbound(ctx, msg, "未找到对应的待审批操作。")
		return
	}
	action := "approve"
	verb := "已批准"
	if !approve {
		action = "cancel"
		verb = "已拒绝"
	}
	_, err := s.options.SessionSubmit(ctx, map[string]any{
		"id":         "im-ap-" + randomHexBytes(6),
		"agent_id":   target.AgentID,
		"session_id": target.SessionID,
		"action":     action,
		"target_id":  target.ID,
	})
	if err != nil {
		_ = s.replyToInbound(ctx, msg, "审批提交失败："+err.Error())
		return
	}
	s.mu.Lock()
	delete(s.approvalSnapshots, chatKey)
	s.mu.Unlock()
	_ = s.replyToInbound(ctx, msg, fmt.Sprintf("%s：[%s] %s", verb, target.SessionTitle, target.Title))
}

func (s *Service) handleGetFileCommand(ctx context.Context, msg InboundMessage, rawPath string) {
	filePath := strings.TrimSpace(rawPath)
	if filePath == "" {
		_ = s.replyToInbound(ctx, msg, "用法：/get <工作区相对路径或绝对路径>\n例如：/get dist/preview.png 或 /get docs/report.pdf")
		return
	}
	bound := s.resolveBoundSessionKey(msg.Channel, msg.TargetID)
	var aid, sid, ws, connID string
	if bound != "" && strings.Contains(bound, "::") {
		parts := strings.SplitN(bound, "::", 2)
		aid, sid = parts[0], parts[1]
		ws, connID = s.lookupSessionWorkspace(ctx, aid, sid)
	}
	res, err := s.Send(ctx, SendRequest{
		Channel:      msg.Channel,
		Target:       msg.TargetID,
		Kind:         SendKindAuto,
		FilePath:     filePath,
		Workspace:    ws,
		ConnectionID: connID,
		SessionID:    sid,
		AgentID:      aid,
		QueueOnMiss:  false,
	})
	if err != nil {
		_ = s.replyToInbound(ctx, msg, "获取并发送文件失败："+err.Error())
		return
	}
	if !res.OK {
		errMsg := "发送失败"
		if len(res.Deliveries) > 0 && res.Deliveries[0].Error != "" {
			errMsg = res.Deliveries[0].Error
		}
		_ = s.replyToInbound(ctx, msg, "发送文件未成功："+errMsg)
	}
}

func (s *Service) buildFrozenBotsList(ctx context.Context, chatKey string) string {
	if s.options.BotDispatcher == nil {
		return "当前未启用专业 Bot 派单能力。"
	}
	list, err := s.options.BotDispatcher.ListBots(ctx)
	if err != nil {
		return "读取专业 Bot 列表失败：" + err.Error()
	}
	if len(list) == 0 {
		return "暂无已配置的专业 Bot。"
	}
	s.mu.Lock()
	s.botSnapshots[chatKey] = append([]BotInfo(nil), list...)
	s.mu.Unlock()

	var b strings.Builder
	b.WriteString("专业 Bot 列表（编号已锁定，发 /bot <序号|名称> <任务> 派单）：\n")
	for i, item := range list {
		desc := truncateRunes(item.Description, 28)
		if desc != "" {
			b.WriteString(fmt.Sprintf("%d. %s (%s) — %s\n", i+1, item.Name, item.Slug, desc))
		} else {
			b.WriteString(fmt.Sprintf("%d. %s (%s)\n", i+1, item.Name, item.Slug))
		}
	}
	return strings.TrimSpace(b.String())
}

func (s *Service) handleBotDispatchCommand(ctx context.Context, msg InboundMessage, chatKey, rest string) {
	if s.options.BotDispatcher == nil {
		_ = s.replyToInbound(ctx, msg, "当前未启用专业 Bot 派单能力。")
		return
	}
	parts := strings.SplitN(strings.TrimSpace(rest), " ", 2)
	if len(parts) < 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		_ = s.replyToInbound(ctx, msg, "用法：/bot <Bot序号|slug|名称> <任务内容>\n先发送 /bots 查看可用专业 Bot。")
		return
	}
	botRef := strings.TrimSpace(parts[0])
	prompt := strings.TrimSpace(parts[1])

	if idx, err := strconv.Atoi(botRef); err == nil {
		s.mu.Lock()
		frozen := append([]BotInfo(nil), s.botSnapshots[chatKey]...)
		s.mu.Unlock()
		if len(frozen) == 0 {
			_ = s.replyToInbound(ctx, msg, "请先发送 /bots 锁定编号，再使用 /bot <序号> <任务>。")
			return
		}
		if idx < 1 || idx > len(frozen) {
			_ = s.replyToInbound(ctx, msg, fmt.Sprintf("Bot 编号超出范围（共 %d 个），请重新 /bots。", len(frozen)))
			return
		}
		botRef = firstNonEmpty(frozen[idx-1].Slug, frozen[idx-1].ID, frozen[idx-1].Name)
	}

	res, err := s.options.BotDispatcher.DispatchBot(ctx, botRef, prompt, truncateRunes(prompt, 32))
	if err != nil {
		_ = s.replyToInbound(ctx, msg, "派单失败："+err.Error())
		return
	}
	if res.SessionKey != "" {
		s.mu.Lock()
		s.pendingReplies[res.SessionKey] = pendingReplyRoute{
			Channel:      msg.Channel,
			TargetID:     msg.TargetID,
			ContextToken: msg.ContextToken,
			CreatedAt:    time.Now(),
		}
		s.mu.Unlock()
		_, _ = s.UpsertBinding(ctx, msg.Channel, msg.TargetID, res.SessionKey)
	}
	_ = s.replyToInbound(ctx, msg, fmt.Sprintf("已派单给「%s」，当前聊天已自动切换到该任务会话，完成后会自动回传结果。", firstNonEmpty(res.BotName, botRef)))
}
