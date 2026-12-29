package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Tabler IconMessageQuestion matching frontend/src/components/{AsyncUserInputCard,UserInputCard}.tsx.
var messageQuestionSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M8 9h8"/><path d="M8 13h6"/><path d="M14 18h-1l-5 3v-3h-2a3 3 0 0 1 -3 -3v-8a3 3 0 0 1 3 -3h12a3 3 0 0 1 3 3v4.5"/><path d="M19 22v.01"/><path d="M19 19a2.003 2.003 0 0 0 .914 -3.782a1.98 1.98 0 0 0 -2.414 .483"/></svg>`))

type asyncQuestionFormState struct {
	SingleValues map[int]string
	MultiValues  map[int][]string
	CustomValues map[int]string
	Busy         bool
	Error        string
	Sent         bool
	SentText     string
	PriorFailed  bool
	SubmittedID  string
}

type syncUserInputOption struct {
	Label       string
	Description string
}

type syncUserInputQuestion struct {
	ID       string
	Header   string
	Question string
	IsOther  bool
	IsSecret bool
	Options  []syncUserInputOption
}

type syncUserInputFormState struct {
	Choices          map[string]string
	CustomValues     map[string]string
	Busy             bool
	Sent             bool
	Skipped          bool
	Error            string
	SubmittedSummary map[string]string
	SubmissionID     string
	SubmittedAnswers map[string]api.UserInputAnswer
}

func (v *View) asyncQuestionFormFor(msgID string) *asyncQuestionFormState {
	v.metaMu.Lock()
	defer v.metaMu.Unlock()
	if v.asyncQuestionForms == nil {
		v.asyncQuestionForms = make(map[string]*asyncQuestionFormState)
	}
	st := v.asyncQuestionForms[msgID]
	if st == nil {
		st = &asyncQuestionFormState{
			SingleValues: make(map[int]string),
			MultiValues:  make(map[int][]string),
			CustomValues: make(map[int]string),
		}
		v.asyncQuestionForms[msgID] = st
	}
	return st
}

func (v *View) syncUserInputFormFor(approvalID string) *syncUserInputFormState {
	v.metaMu.Lock()
	defer v.metaMu.Unlock()
	if v.syncUserInputForms == nil {
		v.syncUserInputForms = make(map[string]*syncUserInputFormState)
	}
	st := v.syncUserInputForms[approvalID]
	if st == nil {
		st = &syncUserInputFormState{
			Choices:          make(map[string]string),
			CustomValues:     make(map[string]string),
			SubmittedSummary: make(map[string]string),
		}
		v.syncUserInputForms[approvalID] = st
	}
	return st
}

func sameAsyncQuestionMessage(a, b api.Message) bool {
	if a.AgentID != b.AgentID || a.SessionID != b.SessionID {
		return false
	}
	if a.ID == b.ID {
		return true
	}
	if a.Delivery != "async" || b.Delivery != "async" {
		return false
	}
	if len(a.Questions) > 0 && len(a.Questions) == len(b.Questions) {
		allMatch := true
		for i := range a.Questions {
			if strings.TrimSpace(a.Questions[i].Title) != strings.TrimSpace(b.Questions[i].Title) {
				allMatch = false
				break
			}
		}
		if allMatch {
			return true
		}
	}
	ta := strings.TrimSpace(a.EffectiveText())
	tb := strings.TrimSpace(b.EffectiveText())
	return ta != "" && ta == tb
}

func findMatchingAsyncQuestionCommand(cmds []api.Command, msg api.Message, msgs []api.Message) *api.Command {
	for i := len(cmds) - 1; i >= 0; i-- {
		cmd := cmds[i]
		if cmd.AgentID != msg.AgentID || cmd.SessionID != msg.SessionID || cmd.Action != "send" {
			continue
		}
		if cmd.State == "failed" || cmd.State == "cancelled" {
			continue
		}
		if cmd.TargetID == msg.ID || cmd.ID == "async-answer:"+msg.ID {
			cp := cmd
			return &cp
		}
		if cmd.TargetID != "" {
			for _, other := range msgs {
				if other.ID == cmd.TargetID && sameAsyncQuestionMessage(msg, other) {
					cp := cmd
					return &cp
				}
			}
		}
		if strings.HasPrefix(cmd.ID, "async-answer:") && len(msg.Questions) > 1 {
			allTitles := true
			for _, q := range msg.Questions {
				t := strings.TrimSpace(q.Title)
				if t == "" || !strings.Contains(cmd.Text, t) {
					allTitles = false
					break
				}
			}
			if allTitles {
				cp := cmd
				return &cp
			}
		}
	}
	return nil
}

// parseAsyncQuestionAnswers mirrors parseAsyncAnswers in AsyncUserInputCard.tsx 1:1.
func parseAsyncQuestionAnswers(questions []api.MessageQuestion, rawText string) (perQuestion []string, fallback string) {
	perQuestion = make([]string, len(questions))
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" || len(questions) == 0 {
		return perQuestion, ""
	}
	if len(questions) == 1 {
		title := strings.TrimSpace(questions[0].Title)
		if title != "" && strings.HasPrefix(trimmed, title+"\n") {
			if body := strings.TrimSpace(trimmed[len(title)+1:]); body != "" {
				perQuestion[0] = body
				return perQuestion, ""
			}
		}
		perQuestion[0] = trimmed
		return perQuestion, ""
	}
	type posInfo struct {
		idx       int
		start     int
		bodyStart int
	}
	var positions []posInfo
	cursor := 0
	for i, q := range questions {
		title := strings.TrimSpace(q.Title)
		if title == "" {
			continue
		}
		token := title + "\n"
		rel := strings.Index(trimmed[cursor:], token)
		if rel < 0 {
			return perQuestion, trimmed
		}
		found := cursor + rel
		positions = append(positions, posInfo{idx: i, start: found, bodyStart: found + len(token)})
		cursor = found + len(token)
	}
	if len(positions) != len(questions) {
		return perQuestion, trimmed
	}
	for i, pos := range positions {
		end := len(trimmed)
		if i+1 < len(positions) {
			end = positions[i+1].start
		}
		perQuestion[pos.idx] = strings.TrimSpace(trimmed[pos.bodyStart:end])
	}
	return perQuestion, ""
}

func findNextUserReplyText(msgs []api.Message, questionMsg api.Message) string {
	foundIdx := -1
	for i := range msgs {
		if msgs[i].ID == questionMsg.ID {
			foundIdx = i
			break
		}
	}
	if foundIdx < 0 {
		return ""
	}
	for i := foundIdx + 1; i < len(msgs); i++ {
		m := msgs[i]
		if m.Role == "user" && !strings.HasPrefix(m.ID, "optimistic-") {
			if txt := strings.TrimSpace(m.EffectiveText()); txt != "" {
				return txt
			}
		}
	}
	return ""
}

func containsStr(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func toggleStr(list []string, target string) []string {
	out := make([]string, 0, len(list)+1)
	found := false
	for _, s := range list {
		if s == target {
			found = true
			continue
		}
		out = append(out, s)
	}
	if !found {
		out = append(out, target)
	}
	return out
}

func renderUserInputRadioDot(c *ui.Context, p theme.Palette, checked bool) {
	box := ui.Box(c).
		Size(14, 14).
		Radius(99).
		Margin(3, 0, 0, 0).
		Background(p.CardBg).
		Shrink(0)
	if checked {
		box.Border(4, p.Ink)
	} else {
		box.Border(1.25, p.Muted)
	}
}

func renderUserInputCheckboxBox(c *ui.Context, p theme.Palette, checked bool) {
	box := ui.Box(c).
		Size(14, 14).
		Radius(3).
		Margin(3, 0, 0, 0).
		Center().
		Shrink(0)
	if checked {
		box.Background(p.Ink).Border(1.25, p.Ink)
		box.Children(func() {
			svgIcon(c, "check", 9.5, p.CardBg)
		})
	} else {
		box.Background(p.CardBg).Border(1.25, p.Muted)
	}
}

func renderUserInputAnsweredBlock(c *ui.Context, p theme.Palette, answerText string) {
	ui.Row(c).
		WidthPercent(100).
		Radius(7).
		Background(p.EmeraldSoft.Alpha(0.5)).
		Border(1, p.Emerald.Alpha(0.3)).
		Clip().
		Children(func() {
			ui.Box(c).Width(3).AlignSelf(ui.Stretch).Background(p.Emerald).Shrink(0)
			ui.Column(c).Grow(1).MinWidth(0).Padding(8, 11).Gap(4).Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					svgIcon(c, "check", 12, p.Emerald)
					ui.Text(c, "我的回答").FontSize(11.5).FontWeight(650).TextColor(p.Emerald).NoWrap()
				})
				ui.Text(c, answerText).FontSize(13.5).LineHeight(1.55).TextColor(p.Ink).Wrap()
			})
		})
}

// renderAsyncQuestionCard mirrors frontend/src/components/AsyncUserInputCard.tsx and
// frontend/src/index.css (.user-input-card) 1:1:
//   - Max-width 720px card with subtle muted heading
//   - Vertical full-width option rows with crisp radio/checkbox indicators & wrapped text
//   - Always-present "自行填写" custom answer input under every question
//   - Multi-question hairline dividers, multi-select support, right-aligned "发送回答" button
//   - Answered receipt view with green left-accent "✓ 我的回答" cards
func (v *View) renderAsyncQuestionCard(c *ui.Context, p theme.Palette, snap viewSnapshot, msg api.Message, continued bool) {
	if len(msg.Questions) == 0 {
		return
	}
	sender := cleanAuthorKindLabel(snap.Agent.Kind)
	if sender == "Agent" && msg.AgentID != "" {
		sender = cleanAuthorKindLabel(msg.AgentID)
	}

	st := v.asyncQuestionFormFor(msg.ID)
	savedCmd := findMatchingAsyncQuestionCommand(snap.AllCommands, msg, snap.Messages)

	v.metaMu.RLock()
	busy := st.Busy
	errText := st.Error
	sentLocal := st.Sent
	sentTextLocal := st.SentText
	singleCopy := make(map[int]string, len(st.SingleValues))
	for k, val := range st.SingleValues {
		singleCopy[k] = val
	}
	multiCopy := make(map[int][]string, len(st.MultiValues))
	for k, val := range st.MultiValues {
		multiCopy[k] = append([]string(nil), val...)
	}
	customCopy := make(map[int]string, len(st.CustomValues))
	for k, val := range st.CustomValues {
		customCopy[k] = val
	}
	v.metaMu.RUnlock()

	cmdSent := savedCmd != nil && (savedCmd.State == "accepted" || savedCmd.State == "running" || savedCmd.State == "completed")
	sent := sentLocal || cmdSent
	closed := continued || msg.Answered || sent

	rawAnswer := ""
	if savedCmd != nil && strings.TrimSpace(savedCmd.Text) != "" {
		rawAnswer = savedCmd.Text
	} else if strings.TrimSpace(sentTextLocal) != "" {
		rawAnswer = sentTextLocal
	} else if closed {
		rawAnswer = findNextUserReplyText(snap.Messages, msg)
	}

	answerAt := func(idx int) string {
		q := msg.Questions[idx]
		if q.MultiSelect {
			var parts []string
			for _, item := range multiCopy[idx] {
				if trimmed := strings.TrimSpace(item); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
			if cust := strings.TrimSpace(customCopy[idx]); cust != "" {
				parts = append(parts, cust)
			}
			return strings.Join(parts, "；")
		}
		if s := strings.TrimSpace(singleCopy[idx]); s != "" {
			return s
		}
		return strings.TrimSpace(customCopy[idx])
	}

	valid := len(msg.Questions) > 0
	for i := range msg.Questions {
		if answerAt(i) == "" {
			valid = false
			break
		}
	}

	submitAnswers := func() {
		if busy || closed || !valid {
			return
		}
		var replyText string
		if len(msg.Questions) == 1 {
			replyText = answerAt(0)
		} else {
			parts := make([]string, 0, len(msg.Questions))
			for i, q := range msg.Questions {
				parts = append(parts, q.Title+"\n"+answerAt(i))
			}
			replyText = strings.Join(parts, "\n\n")
		}
		v.submitAsyncQuestionAnswer(snap, msg, st, replyText)
	}

	ui.Column(c.Key("async-q-"+msg.ID)).
		WidthPercent(100).
		MaxWidth(720).
		Padding(14, 16).
		Radius(10).
		Background(p.CardBg).
		Border(1, p.Border).
		Children(func() {
			// Heading: [IconMessageQuestion] {sender} 向你提问
			ui.Row(c).Gap(7).AlignItems(ui.Center).Margin(0, 0, 12, 0).Children(func() {
				ui.Icon(c, messageQuestionSVG).FontSize(16).TextColor(p.Muted)
				ui.Text(c, sender+" 向你提问").FontSize(12).FontWeight(550).TextColor(p.Muted).SingleLine()
			})

			if closed {
				statusText := "已有后续输入，此问题已结束。"
				if sent {
					statusText = "回答已接收。"
				} else if msg.Answered {
					statusText = "此问题已回答。"
				}
				ui.Text(c, statusText).FontSize(12).TextColor(p.Muted).Margin(0, 0, 10, 0).Wrap()

				perQ, fallback := parseAsyncQuestionAnswers(msg.Questions, rawAnswer)
				ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
					for qi, q := range msg.Questions {
						item := ui.Column(c.Key(fmt.Sprintf("aq-done-%s-%d", msg.ID, qi))).WidthPercent(100).Gap(6)
						if qi > 0 {
							item.Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
						}
						item.Children(func() {
							ui.Text(c, q.Title).FontSize(14).FontWeight(550).LineHeight(1.55).TextColor(p.Ink).Wrap()
							if qi < len(perQ) && perQ[qi] != "" {
								renderUserInputAnsweredBlock(c, p, perQ[qi])
							}
						})
					}
					if fallback != "" {
						renderUserInputAnsweredBlock(c, p, fallback)
					}
				})
				return
			}

			// Interactive questions form
			ui.Column(c).WidthPercent(100).Children(func() {
				for qi, q := range msg.Questions {
					qi := qi
					q := q
					fieldKey := fmt.Sprintf("%s:%d", msg.ID, qi)
					field := ui.Column(c.Key("aq-field-"+fieldKey)).WidthPercent(100)
					if qi > 0 {
						field.Margin(16, 0, 0, 0).Padding(14, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
					}
					field.Children(func() {
						// Question title (<legend>)
						ui.Text(c, q.Title).
							FontSize(14).
							FontWeight(550).
							LineHeight(1.55).
							TextColor(p.Ink).
							Margin(0, 0, 10, 0).
							Wrap()

						// Vertical full-width option rows (.user-input-options)
						if len(q.Options) > 0 {
							ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
								for oi, opt := range q.Options {
									oi := oi
									opt := opt
									var checked bool
									if q.MultiSelect {
										checked = containsStr(multiCopy[qi], opt)
									} else {
										checked = singleCopy[qi] == opt
									}
									optBg := p.CardBg
									optBd := p.Border
									if checked {
										optBg = p.WellBg
										optBd = p.Muted
									}
									role := ui.RoleRadio
									if q.MultiSelect {
										role = ui.RoleCheckBox
									}
									row := ui.Row(c.Key(fmt.Sprintf("aq-opt-%s-%d", fieldKey, oi))).
										WidthPercent(100).
										MinHeight(38).
										Padding(8, 11).
										Gap(9).
										AlignItems(ui.Start).
										Radius(7).
										Background(optBg).
										Border(1, optBd).
										Disabled(busy).
										Role(role).
										Label(opt)
									if !busy {
										row.Cursor(ui.CursorPointer)
										if !checked && row.Hovered() {
											row.Background(p.WellBg.Alpha(0.7))
										}
									}
									row.Children(func() {
										if q.MultiSelect {
											renderUserInputCheckboxBox(c, p, checked)
										} else {
											renderUserInputRadioDot(c, p, checked)
										}
										ui.Text(c, opt).
											FontSize(13.5).
											LineHeight(1.5).
											TextColor(p.Ink).
											Wrap().
											Grow(1).
											MinWidth(0)
									})
									if row.Clicked() && !busy {
										v.metaMu.Lock()
										if q.MultiSelect {
											st.MultiValues[qi] = toggleStr(st.MultiValues[qi], opt)
										} else {
											st.SingleValues[qi] = opt
											st.CustomValues[qi] = ""
										}
										st.Error = ""
										v.metaMu.Unlock()
										v.invalidate()
									}
								}
							})
						}

						// Always-present custom input (.user-input-custom)
						placeholder := "输入你的回答…"
						if len(q.Options) > 0 {
							if q.MultiSelect {
								placeholder = "可补充其他说明…"
							} else {
								placeholder = "也可以输入其他回答…"
							}
						}
						customVal := customCopy[qi]
						prevCustom := customVal

						ui.Column(c).WidthPercent(100).Gap(5).Margin(10, 0, 0, 0).Children(func() {
							ui.Text(c, "自行填写").FontSize(12).TextColor(p.Muted).SingleLine()
							inputWrap := ui.Row(c.Key("aq-custom-wrap-"+fieldKey)).
								WidthPercent(100).
								Height(36).
								Padding(0, 10).
								AlignItems(ui.Center).
								Radius(7).
								Background(p.CardBg).
								Border(1, p.Border)
							if customVal != "" {
								inputWrap.Border(1, p.Muted)
							}
							var inEl ui.Element
							inputWrap.Children(func() {
								inEl = ui.TextInputBase(c.Key("aq-custom-"+fieldKey), &customVal).
									Grow(1).
									MinWidth(0).
									FontSize(13).
									TextColor(p.Ink).
									Placeholder(placeholder).
									PlaceholderColor(p.Subtle).
									Label(q.Title + " 自行填写").
									Disabled(busy)
							})
							if customVal != prevCustom {
								v.metaMu.Lock()
								st.CustomValues[qi] = customVal
								if !q.MultiSelect {
									st.SingleValues[qi] = customVal
								}
								st.Error = ""
								v.metaMu.Unlock()
							}
							if inEl.Submitted() && valid && !busy {
								submitAnswers()
							}
						})
					})
				}

				if strings.TrimSpace(errText) != "" {
					ui.Text(c, errText).FontSize(12).TextColor(p.Red).Margin(10, 0, 0, 0).Wrap()
				}

				// Right-aligned actions bar (.user-input-actions)
				ui.Row(c).WidthPercent(100).Justify(ui.End).Gap(8).Margin(12, 0, 0, 0).Children(func() {
					disabled := busy || !valid
					btnLbl := "发送回答"
					if busy {
						btnLbl = "发送中…"
					}
					btnBg := p.WellBg
					btnBd := p.BorderStrong
					btnInk := p.Ink
					if disabled {
						btnBg = p.WellBg.Alpha(0.55)
						btnBd = p.Border
						btnInk = p.Subtle
					}
					submitBtn := ui.Row(c.Key("aq-submit-"+msg.ID)).
						MinHeight(32).
						Padding(5, 14).
						AlignItems(ui.Center).
						Radius(7).
						Background(btnBg).
						Border(1, btnBd).
						Disabled(disabled).
						Role(ui.RoleButton).
						Label(btnLbl)
					if !disabled {
						submitBtn.Cursor(ui.CursorPointer)
						if submitBtn.Hovered() {
							submitBtn.Border(1, p.Muted).Background(p.CardHover)
						}
					}
					submitBtn.Children(func() {
						ui.Text(c, btnLbl).FontSize(12.5).FontWeight(550).TextColor(btnInk).NoWrap()
					})
					if submitBtn.Clicked() && !disabled {
						submitAnswers()
					}
				})
			})
		})
}

func (v *View) submitAsyncQuestionAnswer(snap viewSnapshot, msg api.Message, st *asyncQuestionFormState, replyText string) {
	replyText = strings.TrimSpace(replyText)
	if replyText == "" {
		return
	}
	if v.client == nil {
		v.metaMu.Lock()
		st.Sent = true
		st.SentText = replyText
		st.Error = ""
		v.metaMu.Unlock()
		v.invalidate()
		return
	}

	agentID := strings.TrimSpace(msg.AgentID)
	if agentID == "" {
		agentID = snap.Session.AgentID
	}
	sessionID := strings.TrimSpace(msg.SessionID)
	if sessionID == "" {
		sessionID = snap.Session.ID
	}

	v.metaMu.Lock()
	if st.Busy {
		v.metaMu.Unlock()
		return
	}
	st.Busy = true
	st.Error = ""
	cmdID := st.SubmittedID
	if cmdID == "" {
		if st.PriorFailed {
			cmdID = fmt.Sprintf("async-answer-%s-%d", msg.ID, time.Now().UnixMilli())
		} else {
			cmdID = "async-answer:" + msg.ID
		}
		st.SubmittedID = cmdID
	}
	v.metaMu.Unlock()
	v.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		targetID := msg.ID
		cmd, err := v.client.CreateCommand(ctx, api.CommandPayload{
			ID:            cmdID,
			AgentID:       agentID,
			SessionID:     sessionID,
			Action:        "send",
			Text:          replyText,
			AttachmentIDs: []string{},
			TargetID:      &targetID,
		})
		if err != nil {
			v.metaMu.Lock()
			st.Busy = false
			st.PriorFailed = true
			st.SubmittedID = ""
			st.Error = err.Error()
			v.metaMu.Unlock()
			v.invalidate()
			return
		}
		v.store.UpsertCommand(cmd)
		if cmd.State == "failed" || cmd.State == "cancelled" {
			errMsg := strings.TrimSpace(cmd.Error)
			if errMsg == "" {
				errMsg = "回答未发送，可修改后重新发送。"
			}
			v.metaMu.Lock()
			st.Busy = false
			st.PriorFailed = true
			st.SubmittedID = ""
			st.Error = errMsg
			v.metaMu.Unlock()
			v.invalidate()
			return
		}

		v.metaMu.Lock()
		st.Busy = false
		st.Sent = true
		st.SentText = replyText
		st.Error = ""
		v.metaMu.Unlock()
		v.invalidate()

		// Pull latest messages in background so the transcript reflects the user reply.
		mCtx, mCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer mCancel()
		if items, nextCursor, mErr := v.client.ListMessages(mCtx, sessionID, agentID, "", 80); mErr == nil && len(items) > 0 {
			v.store.SetMessages(agentID, sessionID, items, nextCursor)
			v.invalidate()
		}
	}()
}

// --- Synchronous Codex UserInputCard (item/tool/requestUserInput) ---

func isUserInputApproval(ap api.Approval) bool {
	if ap.Data == nil {
		return false
	}
	m, _ := ap.Data["method"].(string)
	return m == "item/tool/requestUserInput"
}

func parseSyncUserInputQuestions(ap api.Approval) []syncUserInputQuestion {
	if ap.Data == nil {
		return nil
	}
	rawQs, ok := ap.Data["questions"].([]any)
	if !ok || len(rawQs) == 0 {
		return nil
	}
	out := make([]syncUserInputQuestion, 0, len(rawQs))
	for i, rq := range rawQs {
		qm, ok := rq.(map[string]any)
		if !ok {
			continue
		}
		id, _ := qm["id"].(string)
		if strings.TrimSpace(id) == "" {
			id = fmt.Sprintf("q-%d", i)
		}
		header, _ := qm["header"].(string)
		question, _ := qm["question"].(string)
		if strings.TrimSpace(question) == "" {
			question = header
		}
		isOther, _ := qm["isOther"].(bool)
		isSecret, _ := qm["isSecret"].(bool)
		var opts []syncUserInputOption
		if rawOpts, ok := qm["options"].([]any); ok {
			for _, ro := range rawOpts {
				switch ov := ro.(type) {
				case map[string]any:
					lbl, _ := ov["label"].(string)
					desc, _ := ov["description"].(string)
					if strings.TrimSpace(lbl) != "" {
						opts = append(opts, syncUserInputOption{Label: lbl, Description: desc})
					}
				case string:
					if strings.TrimSpace(ov) != "" {
						opts = append(opts, syncUserInputOption{Label: ov})
					}
				}
			}
		}
		out = append(out, syncUserInputQuestion{
			ID:       id,
			Header:   header,
			Question: question,
			IsOther:  isOther,
			IsSecret: isSecret,
			Options:  opts,
		})
	}
	return out
}

// renderSyncUserInputCard mirrors frontend/src/components/UserInputCard.tsx 1:1.
func (v *View) renderSyncUserInputCard(c *ui.Context, p theme.Palette, snap *viewSnapshot, ap api.Approval) {
	questions := parseSyncUserInputQuestions(ap)
	st := v.syncUserInputFormFor(ap.ID)

	v.metaMu.RLock()
	busy := st.Busy
	sent := st.Sent
	skipped := st.Skipped
	errText := st.Error
	choicesCopy := make(map[string]string, len(st.Choices))
	for k, val := range st.Choices {
		choicesCopy[k] = val
	}
	customCopy := make(map[string]string, len(st.CustomValues))
	for k, val := range st.CustomValues {
		customCopy[k] = val
	}
	summaryCopy := make(map[string]string, len(st.SubmittedSummary))
	for k, val := range st.SubmittedSummary {
		summaryCopy[k] = val
	}
	v.metaMu.RUnlock()

	valid := len(questions) > 0
	for _, q := range questions {
		ch := choicesCopy[q.ID]
		if len(q.Options) == 0 || ch == "__other" {
			if strings.TrimSpace(customCopy[q.ID]) == "" {
				valid = false
				break
			}
		} else if strings.TrimSpace(ch) == "" {
			valid = false
			break
		}
	}

	submitSync := func(skip bool) {
		if busy || sent {
			return
		}
		answers := make(map[string]api.UserInputAnswer, len(questions))
		summary := make(map[string]string, len(questions))
		if !skip {
			for _, q := range questions {
				val := choicesCopy[q.ID]
				if len(q.Options) == 0 || val == "__other" {
					val = strings.TrimSpace(customCopy[q.ID])
				}
				answers[q.ID] = api.UserInputAnswer{Answers: []string{val}}
				if val != "" {
					if q.IsSecret {
						summary[q.ID] = "••••••"
					} else {
						summary[q.ID] = val
					}
				}
			}
		}
		v.submitSyncUserInput(snap, ap, st, skip, answers, summary)
	}

	ui.Column(c.Key("user-input-"+ap.ID)).
		WidthPercent(100).
		MaxWidth(720).
		Padding(14, 16).
		Radius(10).
		Background(p.CardBg).
		Border(1, p.Border).
		Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Margin(0, 0, 12, 0).Children(func() {
				ui.Icon(c, messageQuestionSVG).FontSize(16).TextColor(p.Muted)
				ui.Text(c, "Codex 等待你的回答").FontSize(12).FontWeight(550).TextColor(p.Muted).SingleLine()
			})

			if sent {
				statusMsg := "回答已发送，等待 Codex 继续。"
				if skipped {
					statusMsg = "已跳过回答，等待 Codex 继续。"
				}
				ui.Text(c, statusMsg).FontSize(12).TextColor(p.Muted).Margin(0, 0, 10, 0).Wrap()
				if !skipped && len(questions) > 0 {
					ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
						for qi, q := range questions {
							item := ui.Column(c.Key(fmt.Sprintf("ui-done-%s-%d", ap.ID, qi))).WidthPercent(100).Gap(6)
							if qi > 0 {
								item.Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
							}
							item.Children(func() {
								ui.Text(c, q.Question).FontSize(14).FontWeight(550).LineHeight(1.55).TextColor(p.Ink).Wrap()
								if ans := summaryCopy[q.ID]; ans != "" {
									renderUserInputAnsweredBlock(c, p, ans)
								}
							})
						}
					})
				}
				return
			}

			ui.Column(c).WidthPercent(100).Children(func() {
				for qi, q := range questions {
					qi := qi
					q := q
					field := ui.Column(c.Key(fmt.Sprintf("ui-field-%s-%s", ap.ID, q.ID))).WidthPercent(100)
					if qi > 0 {
						field.Margin(16, 0, 0, 0).Padding(14, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
					}
					field.Children(func() {
						ui.Text(c, q.Question).FontSize(14).FontWeight(550).LineHeight(1.55).TextColor(p.Ink).Margin(0, 0, 10, 0).Wrap()

						if len(q.Options) > 0 {
							ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
								for oi, opt := range q.Options {
									oi := oi
									opt := opt
									checked := choicesCopy[q.ID] == opt.Label
									optBg, optBd := p.CardBg, p.Border
									if checked {
										optBg, optBd = p.WellBg, p.Muted
									}
									row := ui.Row(c.Key(fmt.Sprintf("ui-opt-%s-%s-%d", ap.ID, q.ID, oi))).
										WidthPercent(100).
										MinHeight(38).
										Padding(8, 11).
										Gap(9).
										AlignItems(ui.Start).
										Radius(7).
										Background(optBg).
										Border(1, optBd).
										Disabled(busy).
										Role(ui.RoleRadio).
										Label(opt.Label)
									if !busy {
										row.Cursor(ui.CursorPointer)
										if !checked && row.Hovered() {
											row.Background(p.WellBg.Alpha(0.7))
										}
									}
									row.Children(func() {
										renderUserInputRadioDot(c, p, checked)
										ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
											ui.Text(c, opt.Label).FontSize(13.5).LineHeight(1.5).TextColor(p.Ink).Wrap()
											if strings.TrimSpace(opt.Description) != "" {
												ui.Text(c, opt.Description).FontSize(12).LineHeight(1.45).TextColor(p.Muted).Wrap()
											}
										})
									})
									if row.Clicked() && !busy {
										v.metaMu.Lock()
										st.Choices[q.ID] = opt.Label
										st.Error = ""
										v.metaMu.Unlock()
										v.invalidate()
									}
								}

								if q.IsOther {
									otherChecked := choicesCopy[q.ID] == "__other"
									optBg, optBd := p.CardBg, p.Border
									if otherChecked {
										optBg, optBd = p.WellBg, p.Muted
									}
									otherRow := ui.Row(c.Key(fmt.Sprintf("ui-other-%s-%s", ap.ID, q.ID))).
										WidthPercent(100).
										MinHeight(38).
										Padding(8, 11).
										Gap(9).
										AlignItems(ui.Start).
										Radius(7).
										Background(optBg).
										Border(1, optBd).
										Disabled(busy).
										Role(ui.RoleRadio).
										Label("自行填写")
									if !busy {
										otherRow.Cursor(ui.CursorPointer)
										if !otherChecked && otherRow.Hovered() {
											otherRow.Background(p.WellBg.Alpha(0.7))
										}
									}
									otherRow.Children(func() {
										renderUserInputRadioDot(c, p, otherChecked)
										ui.Text(c, "自行填写").FontSize(13.5).LineHeight(1.5).TextColor(p.Ink).Wrap().Grow(1).MinWidth(0)
									})
									if otherRow.Clicked() && !busy {
										v.metaMu.Lock()
										st.Choices[q.ID] = "__other"
										st.Error = ""
										v.metaMu.Unlock()
										v.invalidate()
									}
								}
							})
						}

						if len(q.Options) == 0 || choicesCopy[q.ID] == "__other" {
							customVal := customCopy[q.ID]
							prevCustom := customVal
							ui.Row(c.Key(fmt.Sprintf("ui-custom-wrap-%s-%s", ap.ID, q.ID))).
								WidthPercent(100).
								Height(36).
								Margin(10, 0, 0, 0).
								Padding(0, 10).
								AlignItems(ui.Center).
								Radius(7).
								Background(p.CardBg).
								Border(1, p.Border).
								Children(func() {
									inEl := ui.TextInputBase(c.Key(fmt.Sprintf("ui-custom-%s-%s", ap.ID, q.ID)), &customVal).
										Grow(1).
										MinWidth(0).
										FontSize(13).
										TextColor(p.Ink).
										Placeholder("输入你的回答…").
										PlaceholderColor(p.Subtle).
										Label(q.Question).
										Disabled(busy)
									if q.IsSecret {
										inEl.Password()
									}
									if customVal != prevCustom {
										v.metaMu.Lock()
										st.CustomValues[q.ID] = customVal
										st.Error = ""
										v.metaMu.Unlock()
									}
									if inEl.Submitted() && valid && !busy {
										submitSync(false)
									}
								})
						}
					})
				}

				if strings.TrimSpace(errText) != "" {
					ui.Text(c, errText).FontSize(12).TextColor(p.Red).Margin(10, 0, 0, 0).Wrap()
				}

				ui.Row(c).WidthPercent(100).Justify(ui.End).Gap(8).Margin(12, 0, 0, 0).Children(func() {
					skipBtn := ui.Row(c.Key("ui-skip-"+ap.ID)).
						MinHeight(32).
						Padding(5, 12).
						AlignItems(ui.Center).
						Radius(7).
						Background(p.CardBg).
						Border(1, p.Border).
						Disabled(busy).
						Role(ui.RoleButton).
						Label("跳过")
					if !busy {
						skipBtn.Cursor(ui.CursorPointer)
						if skipBtn.Hovered() {
							skipBtn.Border(1, p.Muted)
						}
					}
					skipBtn.Children(func() {
						ui.Text(c, "跳过").FontSize(12.5).FontWeight(550).TextColor(p.Ink).NoWrap()
					})
					if skipBtn.Clicked() && !busy {
						submitSync(true)
					}

					disabled := busy || !valid
					btnLbl := "发送回答"
					if busy {
						btnLbl = "发送中…"
					}
					btnBg, btnBd, btnInk := p.WellBg, p.BorderStrong, p.Ink
					if disabled {
						btnBg, btnBd, btnInk = p.WellBg.Alpha(0.55), p.Border, p.Subtle
					}
					submitBtn := ui.Row(c.Key("ui-submit-"+ap.ID)).
						MinHeight(32).
						Padding(5, 14).
						AlignItems(ui.Center).
						Radius(7).
						Background(btnBg).
						Border(1, btnBd).
						Disabled(disabled).
						Role(ui.RoleButton).
						Label(btnLbl)
					if !disabled {
						submitBtn.Cursor(ui.CursorPointer)
						if submitBtn.Hovered() {
							submitBtn.Border(1, p.Muted).Background(p.CardHover)
						}
					}
					submitBtn.Children(func() {
						ui.Text(c, btnLbl).FontSize(12.5).FontWeight(550).TextColor(btnInk).NoWrap()
					})
					if submitBtn.Clicked() && !disabled {
						submitSync(false)
					}
				})
			})
		})
}

func (v *View) submitSyncUserInput(snap *viewSnapshot, ap api.Approval, st *syncUserInputFormState, skip bool, answers map[string]api.UserInputAnswer, summary map[string]string) {
	if v.client == nil {
		v.metaMu.Lock()
		st.Sent = true
		st.Skipped = skip
		st.SubmittedSummary = summary
		st.Error = ""
		v.metaMu.Unlock()
		v.invalidate()
		return
	}
	sid := strings.TrimSpace(ap.SessionID)
	if sid == "" && snap != nil {
		sid = snap.Session.ID
	}
	aid := strings.TrimSpace(ap.AgentID)
	if aid == "" && snap != nil {
		aid = snap.Session.AgentID
	}

	v.metaMu.Lock()
	if st.Busy {
		v.metaMu.Unlock()
		return
	}
	st.Busy = true
	st.Error = ""
	if st.SubmissionID == "" {
		st.SubmissionID = fmt.Sprintf("ui-%s-%d", ap.ID, time.Now().UnixMilli())
		st.SubmittedAnswers = answers
	}
	subID := st.SubmissionID
	subAns := st.SubmittedAnswers
	v.metaMu.Unlock()
	v.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		accepted, err := v.client.RespondUserInput(ctx, sid, api.RespondUserInputPayload{
			ID:        subID,
			AgentID:   aid,
			RequestID: ap.ID,
			Answers:   subAns,
		})
		if err != nil {
			v.metaMu.Lock()
			st.Busy = false
			st.Error = err.Error()
			v.metaMu.Unlock()
			v.invalidate()
			return
		}
		if !accepted {
			v.metaMu.Lock()
			st.Busy = false
			st.Error = "回答尚未确认"
			v.metaMu.Unlock()
			v.invalidate()
			return
		}
		v.metaMu.Lock()
		st.Busy = false
		st.Sent = true
		st.Skipped = skip
		st.SubmittedSummary = summary
		st.Error = ""
		v.metaMu.Unlock()
		v.store.Update(func(s *state.State) {
			if cur, ok := s.Approvals[ap.ID]; ok {
				cur.State = "approved"
				s.Approvals[ap.ID] = cur
			}
		})
		v.invalidate()
	}()
}
