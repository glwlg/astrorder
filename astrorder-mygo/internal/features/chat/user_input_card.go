package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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
	CustomSigs   map[int]*ui.Signal[string]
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
	CustomSigs       map[string]*ui.Signal[string]
	Busy             bool
	Sent             bool
	Skipped          bool
	Error            string
	SubmittedSummary map[string]string
	SubmissionID     string
	SubmittedSkip    bool
	SubmittedAnswers map[string]api.UserInputAnswer
}

func cloneUserInputAnswers(in map[string]api.UserInputAnswer) map[string]api.UserInputAnswer {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]api.UserInputAnswer, len(in))
	for k, v := range in {
		out[k] = api.UserInputAnswer{Answers: append([]string(nil), v.Answers...)}
	}
	return out
}

func userInputAnswersEqual(a, b map[string]api.UserInputAnswer) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !slices.Equal(va.Answers, vb.Answers) {
			return false
		}
	}
	return true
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
			CustomSigs:   make(map[int]*ui.Signal[string]),
		}
		v.asyncQuestionForms[msgID] = st
	}
	return st
}

func (v *View) asyncQuestionCustomSig(st *asyncQuestionFormState, qi int) *ui.Signal[string] {
	v.metaMu.Lock()
	defer v.metaMu.Unlock()
	if st.CustomSigs == nil {
		st.CustomSigs = make(map[int]*ui.Signal[string])
	}
	if sig, ok := st.CustomSigs[qi]; ok && sig != nil {
		return sig
	}
	sig := ui.NewSignal(st.CustomValues[qi]).OwnedWrite()
	st.CustomSigs[qi] = sig
	return sig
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
			CustomSigs:       make(map[string]*ui.Signal[string]),
			SubmittedSummary: make(map[string]string),
		}
		v.syncUserInputForms[approvalID] = st
	}
	return st
}

func (v *View) syncUserInputCustomSig(st *syncUserInputFormState, qID string) *ui.Signal[string] {
	v.metaMu.Lock()
	defer v.metaMu.Unlock()
	if st.CustomSigs == nil {
		st.CustomSigs = make(map[string]*ui.Signal[string])
	}
	if sig, ok := st.CustomSigs[qID]; ok && sig != nil {
		return sig
	}
	sig := ui.NewSignal(st.CustomValues[qID]).OwnedWrite()
	st.CustomSigs[qID] = sig
	return sig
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

func renderUserInputRadioDot(p theme.Palette, checked bool) {
	bw := float32(1.25)
	bc := p.Muted
	if checked {
		bw = 4
		bc = p.Ink
	}
	ui.Box().Style(
		style.Width(14), style.Height(14), style.Radius(99), style.Margin(3, 0, 0, 0),
		style.Background(p.CardBg), style.BorderWidth(bw), style.BorderColor(bc), style.NoShrink(true),
	)
}

func renderUserInputRadioDotReactive(p theme.Palette, checked func() bool) {
	ui.Box().Style(
		style.Width(14), style.Height(14), style.Radius(99), style.Margin(3, 0, 0, 0),
		style.Background(p.CardBg), style.BorderWidth(1.25), style.BorderColor(p.Muted),
		style.When(checked, style.BorderWidth(4), style.BorderColor(p.Ink)),
		style.NoShrink(true),
	)
}

func renderUserInputCheckboxBox(p theme.Palette, checked bool) {
	bg, bc := p.CardBg, p.Muted
	if checked {
		bg, bc = p.Ink, p.Ink
	}
	box := ui.Box().Style(
		style.Width(14), style.Height(14), style.Radius(3), style.Margin(3, 0, 0, 0),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(bg), style.BorderWidth(1.25), style.BorderColor(bc), style.NoShrink(true),
	)
	if checked {
		box.Children(func() {
			svgIcon("check", 9.5, p.CardBg)
		})
	}
}

func renderUserInputAnsweredBlock(p theme.Palette, answerText string) {
	ui.Row().
		Style(style.Width(style.Percent(100)), style.Radius(7), style.Background(p.EmeraldSoft.Alpha(0.5)), style.BorderWidth(1), style.BorderColor(p.Emerald.Alpha(0.3)), style.Overflow(style.Clip)).
		Children(func() {
			ui.Box().Style(style.Width(3), style.AlignSelf(style.Stretch), style.Background(p.Emerald), style.NoShrink(true))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(8, 11), style.Gap(4)).Children(func() {
				ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
					svgIcon("check", 12, p.Emerald)
					ui.Text("我的回答").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Emerald), style.NoWrap(true))
				})
				ui.Text(answerText).Style(style.FontSize(13.5), style.LineHeight(1.55), style.TextColor(p.Ink))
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
func (v *View) renderAsyncQuestionCard(p theme.Palette, snap viewSnapshot, msg api.Message, continued bool) {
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
	v.metaMu.RUnlock()

	customSigs := make([]*ui.Signal[string], len(msg.Questions))
	for i := range msg.Questions {
		customSigs[i] = v.asyncQuestionCustomSig(st, i)
	}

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

	liveAnswerAt := func(idx int, track bool) string {
		var cust string
		if track {
			cust = customSigs[idx].Get()
		} else {
			cust = customSigs[idx].Peek()
		}
		q := msg.Questions[idx]
		v.metaMu.RLock()
		if q.MultiSelect {
			multi := st.MultiValues[idx]
			parts := make([]string, 0, len(multi)+1)
			for _, item := range multi {
				if trimmed := strings.TrimSpace(item); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
			v.metaMu.RUnlock()
			if trimmedCust := strings.TrimSpace(cust); trimmedCust != "" {
				parts = append(parts, trimmedCust)
			}
			return strings.Join(parts, "；")
		}
		single := st.SingleValues[idx]
		v.metaMu.RUnlock()
		if trimmedCust := strings.TrimSpace(cust); trimmedCust != "" {
			return trimmedCust
		}
		return strings.TrimSpace(single)
	}

	checkValid := func(track bool) bool {
		if len(msg.Questions) == 0 {
			return false
		}
		ok := true
		for i := range msg.Questions {
			if liveAnswerAt(i, track) == "" {
				ok = false
			}
		}
		return ok
	}
	isValidTracked := func() bool { return checkValid(true) }
	isValidPeek := func() bool { return checkValid(false) }

	submitAnswers := func() {
		if busy || closed || !isValidPeek() {
			return
		}
		var replyText string
		if len(msg.Questions) == 1 {
			replyText = liveAnswerAt(0, false)
		} else {
			parts := make([]string, 0, len(msg.Questions))
			for i, q := range msg.Questions {
				parts = append(parts, q.Title+"\n"+liveAnswerAt(i, false))
			}
			replyText = strings.Join(parts, "\n\n")
		}
		v.submitAsyncQuestionAnswer(snap, msg, st, replyText)
	}

	ui.Column().Key("async-q-"+msg.ID).
		Style(style.Width(style.Percent(100)), style.MaxWidth(720), style.Padding(14, 16), style.Radius(10), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border)).
		Children(func() {
			// Heading: [IconMessageQuestion] {sender} 向你提问
			ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Margin(0, 0, 12, 0)).Children(func() {
				ui.Icon(messageQuestionSVG).Style(style.FontSize(16), style.TextColor(p.Muted))
				ui.Text(sender+" 向你提问").Style(style.FontSize(12), style.FontWeight(550), style.TextColor(p.Muted), style.SingleLine(true))
			})

			if closed {
				statusText := "已有后续输入，此问题已结束。"
				if sent {
					statusText = "回答已接收。"
				} else if msg.Answered {
					statusText = "此问题已回答。"
				}
				ui.Text(statusText).Style(style.FontSize(12), style.TextColor(p.Muted), style.Margin(0, 0, 10, 0))

				perQ, fallback := parseAsyncQuestionAnswers(msg.Questions, rawAnswer)
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
					for qi, q := range msg.Questions {
						itemAttrs := []style.Attr{style.Width(style.Percent(100)), style.Gap(6)}
						if qi > 0 {
							itemAttrs = append(itemAttrs, style.Padding(10, 0, 0, 0), style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.Border))
						}
						ui.Column().Key(fmt.Sprintf("aq-done-%s-%d", msg.ID, qi)).Style(itemAttrs...).Children(func() {
							ui.Text(q.Title).Style(style.FontSize(14), style.FontWeight(550), style.LineHeight(1.55), style.TextColor(p.Ink))
							if qi < len(perQ) && perQ[qi] != "" {
								renderUserInputAnsweredBlock(p, perQ[qi])
							}
						})
					}
					if fallback != "" {
						renderUserInputAnsweredBlock(p, fallback)
					}
				})
				return
			}

			// Interactive questions form
			ui.Column().Style(style.Width(style.Percent(100))).Children(func() {
				for qi, q := range msg.Questions {
					qi := qi
					q := q
					sig := customSigs[qi]
					fieldKey := fmt.Sprintf("%s:%d", msg.ID, qi)
					fieldAttrs := []style.Attr{style.Width(style.Percent(100))}
					if qi > 0 {
						fieldAttrs = append(fieldAttrs, style.Margin(16, 0, 0, 0), style.Padding(14, 0, 0, 0), style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.Border))
					}
					ui.Column().Key("aq-field-" + fieldKey).Style(fieldAttrs...).Children(func() {
						// Question title (<legend>)
						ui.Text(q.Title).
							Style(style.FontSize(14), style.FontWeight(550), style.LineHeight(1.55), style.TextColor(p.Ink), style.Margin(0, 0, 10, 0))

						// Vertical full-width option rows (.user-input-options)
						if len(q.Options) > 0 {
							ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
								for oi, opt := range q.Options {
									oi := oi
									opt := opt
									role := ui.RoleRadio
									if q.MultiSelect {
										role = ui.RoleCheckBox
									}

									var rowAttrs []style.Attr
									var radioChecked func() bool
									var multiChecked bool
									if q.MultiSelect {
										multiChecked = containsStr(multiCopy[qi], opt)
										optBg, optBd := p.CardBg, p.Border
										if multiChecked {
											optBg, optBd = p.WellBg, p.Muted
										}
										rowAttrs = []style.Attr{
											style.Width(style.Percent(100)), style.MinHeight(38), style.Padding(8, 11),
											style.Gap(9), style.Align(style.Start), style.Radius(7),
											style.Background(optBg), style.BorderWidth(1), style.BorderColor(optBd),
										}
										if !busy {
											rowAttrs = append(rowAttrs, style.Cursor(style.CursorPointer))
											if !multiChecked {
												rowAttrs = append(rowAttrs, style.Hover(style.Background(p.WellBg.Alpha(0.7))))
											}
										}
									} else if singleCopy[qi] == opt {
										radioChecked = func() bool {
											return sig.Get() == ""
										}
										rowAttrs = []style.Attr{
											style.Width(style.Percent(100)), style.MinHeight(38), style.Padding(8, 11),
											style.Gap(9), style.Align(style.Start), style.Radius(7),
											style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border),
											style.When(radioChecked, style.Background(p.WellBg), style.BorderColor(p.Muted)),
										}
										if !busy {
											rowAttrs = append(rowAttrs,
												style.Cursor(style.CursorPointer),
												style.When(func() bool { return !radioChecked() }, style.Hover(style.Background(p.WellBg.Alpha(0.7)))),
											)
										}
									} else {
										rowAttrs = []style.Attr{
											style.Width(style.Percent(100)), style.MinHeight(38), style.Padding(8, 11),
											style.Gap(9), style.Align(style.Start), style.Radius(7),
											style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border),
										}
										if !busy {
											rowAttrs = append(rowAttrs,
												style.Cursor(style.CursorPointer),
												style.Hover(style.Background(p.WellBg.Alpha(0.7))),
											)
										}
									}

									row := ui.Row().Key(fmt.Sprintf("aq-opt-%s-%d", fieldKey, oi)).
										Style(rowAttrs...).
										Disabled(busy).
										Role(role).
										Label(opt)
									row.Children(func() {
										if q.MultiSelect {
											renderUserInputCheckboxBox(p, multiChecked)
										} else if radioChecked != nil {
											renderUserInputRadioDotReactive(p, radioChecked)
										} else {
											renderUserInputRadioDot(p, false)
										}
										ui.Text(opt).
											Style(style.FontSize(13.5), style.LineHeight(1.5), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
									})
									if !busy {
										row.OnClick(func() {
											v.metaMu.Lock()
											if q.MultiSelect {
												st.MultiValues[qi] = toggleStr(st.MultiValues[qi], opt)
											} else {
												st.SingleValues[qi] = opt
												st.CustomValues[qi] = ""
											}
											st.Error = ""
											v.metaMu.Unlock()
											if !q.MultiSelect {
												sig.Set("")
											}
											v.streamRev.Bump()
										})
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

						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5), style.Margin(10, 0, 0, 0)).Children(func() {
							ui.Text("自行填写").Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true))
							ui.Row().Key("aq-custom-wrap-"+fieldKey).
								Style(
									style.Width(style.Percent(100)), style.Height(36), style.Padding(0, 10),
									style.Align(style.Center), style.Radius(7),
									style.Background(p.CardBg), style.BorderWidth(1),
									style.BorderColor(func() style.Color {
										if sig.Get() != "" {
											return p.Muted
										}
										return p.Border
									}),
								).
								Children(func() {
									ui.TextInputBase(sig).
										Placeholder(placeholder).
										OnChange(func() {
											val := sig.Peek()
											v.metaMu.Lock()
											st.CustomValues[qi] = val
											if !q.MultiSelect {
												st.SingleValues[qi] = val
											}
											st.Error = ""
											v.metaMu.Unlock()
										}).
										OnSubmit(func() {
											if !busy && isValidPeek() {
												submitAnswers()
											}
										}).
										Key("aq-custom-"+fieldKey).
										Style(style.Grow(1), style.MinWidth(0), style.FontSize(13), style.TextColor(p.Ink), style.PlaceholderColor(p.Subtle)).
										Label(q.Title + " 自行填写").
										Disabled(busy)
								})
						})
					})
				}

				if strings.TrimSpace(errText) != "" {
					ui.Text(errText).Style(style.FontSize(12), style.TextColor(p.Red), style.Margin(10, 0, 0, 0))
				}

				// Right-aligned actions bar (.user-input-actions)
				ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Margin(12, 0, 0, 0)).Children(func() {
					if busy {
						submitBtn := ui.Row().Key("aq-submit-"+msg.ID).
							Style(
								style.MinHeight(32), style.Padding(5, 14), style.Align(style.Center), style.Radius(7),
								style.Background(p.WellBg.Alpha(0.55)), style.BorderWidth(1), style.BorderColor(p.Border),
							).
							Disabled(true).
							Role(ui.RoleButton).
							Label("发送中…")
						submitBtn.Children(func() {
							ui.Text("发送中…").Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(p.Subtle), style.NoWrap(true))
						})
						return
					}
					isDisabled := func() bool { return !isValidTracked() }
					isEnabled := func() bool { return isValidTracked() }
					submitBtn := ui.Row().Key("aq-submit-"+msg.ID).
						Style(
							style.MinHeight(32), style.Padding(5, 14), style.Align(style.Center), style.Radius(7),
							style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
							style.When(isDisabled,
								style.Background(p.WellBg.Alpha(0.55)),
								style.BorderColor(p.Border),
							),
							style.When(isEnabled,
								style.Cursor(style.CursorPointer),
								style.Hover(style.BorderColor(p.Muted), style.Background(p.CardHover)),
							),
						).
						Disabled(isDisabled).
						Role(ui.RoleButton).
						Label("发送回答")
					submitBtn.Children(func() {
						ui.Text("发送回答").Style(
							style.FontSize(12.5), style.FontWeight(550),
							style.TextColor(func() style.Color {
								if isDisabled() {
									return p.Subtle
								}
								return p.Ink
							}),
							style.NoWrap(true),
						)
					})
					submitBtn.OnClick(func() {
						if isValidPeek() {
							submitAnswers()
						}
					})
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
		v.streamRev.Bump()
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
	v.streamRev.Bump()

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
			v.streamRev.Notify()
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
			v.streamRev.Notify()
			return
		}

		v.metaMu.Lock()
		st.Busy = false
		st.Sent = true
		st.SentText = replyText
		st.Error = ""
		v.metaMu.Unlock()
		v.streamRev.Notify()

		// Pull latest messages in background so the transcript reflects the user reply.
		mCtx, mCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer mCancel()
		if items, nextCursor, mErr := v.client.ListMessages(mCtx, sessionID, agentID, "", 80); mErr == nil && len(items) > 0 {
			v.store.SetMessages(agentID, sessionID, items, nextCursor)
			v.streamRev.Notify()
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
func (v *View) renderSyncUserInputCard(p theme.Palette, snap *viewSnapshot, ap api.Approval) {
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
	summaryCopy := make(map[string]string, len(st.SubmittedSummary))
	for k, val := range st.SubmittedSummary {
		summaryCopy[k] = val
	}
	v.metaMu.RUnlock()

	customSigs := make(map[string]*ui.Signal[string], len(questions))
	hasCustomInput := false
	for _, q := range questions {
		customSigs[q.ID] = v.syncUserInputCustomSig(st, q.ID)
		if len(q.Options) == 0 || choicesCopy[q.ID] == "__other" {
			hasCustomInput = true
		}
	}

	checkValid := func(track bool) bool {
		if len(questions) == 0 {
			return false
		}
		activeChoices := choicesCopy
		if !track {
			v.metaMu.RLock()
			activeChoices = make(map[string]string, len(st.Choices))
			for k, val := range st.Choices {
				activeChoices[k] = val
			}
			v.metaMu.RUnlock()
		}
		ok := true
		for _, q := range questions {
			ch := activeChoices[q.ID]
			if len(q.Options) == 0 || ch == "__other" {
				var cust string
				if track {
					cust = customSigs[q.ID].Get()
				} else {
					cust = customSigs[q.ID].Peek()
				}
				if strings.TrimSpace(cust) == "" {
					ok = false
				}
			} else if strings.TrimSpace(ch) == "" {
				ok = false
			}
		}
		return ok
	}
	isValidTracked := func() bool { return checkValid(true) }
	isValidPeek := func() bool { return checkValid(false) }

	submitSync := func(skip bool) {
		if busy || sent {
			return
		}
		if !skip && !isValidPeek() {
			return
		}
		answers := make(map[string]api.UserInputAnswer, len(questions))
		summary := make(map[string]string, len(questions))
		if !skip {
			v.metaMu.RLock()
			liveChoices := make(map[string]string, len(st.Choices))
			for k, val := range st.Choices {
				liveChoices[k] = val
			}
			v.metaMu.RUnlock()
			for _, q := range questions {
				val := liveChoices[q.ID]
				if len(q.Options) == 0 || val == "__other" {
					val = strings.TrimSpace(customSigs[q.ID].Peek())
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

	ui.Column().Key("user-input-"+ap.ID).
		Style(style.Width(style.Percent(100)), style.MaxWidth(720), style.Padding(14, 16), style.Radius(10), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border)).
		Children(func() {
			ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Margin(0, 0, 12, 0)).Children(func() {
				ui.Icon(messageQuestionSVG).Style(style.FontSize(16), style.TextColor(p.Muted))
				ui.Text("Codex 等待你的回答").Style(style.FontSize(12), style.FontWeight(550), style.TextColor(p.Muted), style.SingleLine(true))
			})

			if sent {
				statusMsg := "回答已发送，等待 Codex 继续。"
				if skipped {
					statusMsg = "已跳过回答，等待 Codex 继续。"
				}
				ui.Text(statusMsg).Style(style.FontSize(12), style.TextColor(p.Muted), style.Margin(0, 0, 10, 0))
				if !skipped && len(questions) > 0 {
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
						for qi, q := range questions {
							itemAttrs := []style.Attr{style.Width(style.Percent(100)), style.Gap(6)}
							if qi > 0 {
								itemAttrs = append(itemAttrs, style.Padding(10, 0, 0, 0), style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.Border))
							}
							ui.Column().Key(fmt.Sprintf("ui-done-%s-%d", ap.ID, qi)).Style(itemAttrs...).Children(func() {
								ui.Text(q.Question).Style(style.FontSize(14), style.FontWeight(550), style.LineHeight(1.55), style.TextColor(p.Ink))
								if ans := summaryCopy[q.ID]; ans != "" {
									renderUserInputAnsweredBlock(p, ans)
								}
							})
						}
					})
				}
				return
			}

			ui.Column().Style(style.Width(style.Percent(100))).Children(func() {
				for qi, q := range questions {
					qi := qi
					q := q
					sig := customSigs[q.ID]
					fieldAttrs := []style.Attr{style.Width(style.Percent(100))}
					if qi > 0 {
						fieldAttrs = append(fieldAttrs, style.Margin(16, 0, 0, 0), style.Padding(14, 0, 0, 0), style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.Border))
					}
					ui.Column().Key(fmt.Sprintf("ui-field-%s-%s", ap.ID, q.ID)).Style(fieldAttrs...).Children(func() {
						ui.Text(q.Question).Style(style.FontSize(14), style.FontWeight(550), style.LineHeight(1.55), style.TextColor(p.Ink), style.Margin(0, 0, 10, 0))

						if len(q.Options) > 0 {
							ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
								for oi, opt := range q.Options {
									oi := oi
									opt := opt
									checked := choicesCopy[q.ID] == opt.Label
									optBg, optBd := p.CardBg, p.Border
									if checked {
										optBg, optBd = p.WellBg, p.Muted
									}
									rowAttrs := []style.Attr{
										style.Width(style.Percent(100)), style.MinHeight(38), style.Padding(8, 11),
										style.Gap(9), style.Align(style.Start), style.Radius(7),
										style.Background(optBg), style.BorderWidth(1), style.BorderColor(optBd),
									}
									if !busy {
										rowAttrs = append(rowAttrs, style.Cursor(style.CursorPointer))
										if !checked {
											rowAttrs = append(rowAttrs, style.Hover(style.Background(p.WellBg.Alpha(0.7))))
										}
									}
									row := ui.Row().Key(fmt.Sprintf("ui-opt-%s-%s-%d", ap.ID, q.ID, oi)).
										Style(rowAttrs...).
										Disabled(busy).
										Role(ui.RoleRadio).
										Label(opt.Label)
									row.Children(func() {
										renderUserInputRadioDot(p, checked)
										ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
											ui.Text(opt.Label).Style(style.FontSize(13.5), style.LineHeight(1.5), style.TextColor(p.Ink))
											if strings.TrimSpace(opt.Description) != "" {
												ui.Text(opt.Description).Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(p.Muted))
											}
										})
									})
									if !busy {
										row.OnClick(func() {
											v.metaMu.Lock()
											st.Choices[q.ID] = opt.Label
											st.SubmissionID = ""
											st.SubmittedAnswers = nil
											st.SubmittedSkip = false
											st.Error = ""
											v.metaMu.Unlock()
											v.streamRev.Bump()
										})
									}
								}

								if q.IsOther {
									otherChecked := choicesCopy[q.ID] == "__other"
									optBg, optBd := p.CardBg, p.Border
									if otherChecked {
										optBg, optBd = p.WellBg, p.Muted
									}
									otherAttrs := []style.Attr{
										style.Width(style.Percent(100)), style.MinHeight(38), style.Padding(8, 11),
										style.Gap(9), style.Align(style.Start), style.Radius(7),
										style.Background(optBg), style.BorderWidth(1), style.BorderColor(optBd),
									}
									if !busy {
										otherAttrs = append(otherAttrs, style.Cursor(style.CursorPointer))
										if !otherChecked {
											otherAttrs = append(otherAttrs, style.Hover(style.Background(p.WellBg.Alpha(0.7))))
										}
									}
									otherRow := ui.Row().Key(fmt.Sprintf("ui-other-%s-%s", ap.ID, q.ID)).
										Style(otherAttrs...).
										Disabled(busy).
										Role(ui.RoleRadio).
										Label("自行填写")
									otherRow.Children(func() {
										renderUserInputRadioDot(p, otherChecked)
										ui.Text("自行填写").Style(style.FontSize(13.5), style.LineHeight(1.5), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
									})
									if !busy {
										otherRow.OnClick(func() {
											v.metaMu.Lock()
											st.Choices[q.ID] = "__other"
											st.SubmissionID = ""
											st.SubmittedAnswers = nil
											st.SubmittedSkip = false
											st.Error = ""
											v.metaMu.Unlock()
											v.streamRev.Bump()
										})
									}
								}
							})
						}

						if len(q.Options) == 0 || choicesCopy[q.ID] == "__other" {
							ui.Row().Key(fmt.Sprintf("ui-custom-wrap-%s-%s", ap.ID, q.ID)).
								Style(
									style.Width(style.Percent(100)), style.Height(36), style.Margin(10, 0, 0, 0),
									style.Padding(0, 10), style.Align(style.Center), style.Radius(7),
									style.Background(p.CardBg), style.BorderWidth(1),
									style.BorderColor(func() style.Color {
										if sig.Get() != "" {
											return p.Muted
										}
										return p.Border
									}),
								).
								Children(func() {
									in := ui.TextInputBase(sig).
										Placeholder("输入你的回答…").
										OnChange(func() {
											val := sig.Peek()
											v.metaMu.Lock()
											st.CustomValues[q.ID] = val
											st.SubmissionID = ""
											st.SubmittedAnswers = nil
											st.SubmittedSkip = false
											st.Error = ""
											v.metaMu.Unlock()
										}).
										OnSubmit(func() {
											if !busy && isValidPeek() {
												submitSync(false)
											}
										})
									if q.IsSecret {
										in.Password(true)
									}
									in.Key(fmt.Sprintf("ui-custom-%s-%s", ap.ID, q.ID)).
										Style(style.Grow(1), style.MinWidth(0), style.FontSize(13), style.TextColor(p.Ink), style.PlaceholderColor(p.Subtle)).
										Label(q.Question).
										Disabled(busy)
								})
						}
					})
				}

				if strings.TrimSpace(errText) != "" {
					ui.Text(errText).Style(style.FontSize(12), style.TextColor(p.Red), style.Margin(10, 0, 0, 0))
				}

				ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Margin(12, 0, 0, 0)).Children(func() {
					skipAttrs := []style.Attr{
						style.MinHeight(32), style.Padding(5, 12), style.Align(style.Center), style.Radius(7),
						style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border),
					}
					if !busy {
						skipAttrs = append(skipAttrs,
							style.Cursor(style.CursorPointer),
							style.Hover(style.BorderColor(p.Muted)),
						)
					}
					skipBtn := ui.Row().Key("ui-skip-" + ap.ID).
						Style(skipAttrs...).
						Disabled(busy).
						Role(ui.RoleButton).
						Label("跳过")
					skipBtn.Children(func() {
						ui.Text("跳过").Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(p.Ink), style.NoWrap(true))
					})
					if !busy {
						skipBtn.OnClick(func() {
							submitSync(true)
						})
					}

					btnLbl := "发送回答"
					if busy {
						btnLbl = "发送中…"
					}
					if busy || !hasCustomInput {
						disabled := busy || !isValidPeek()
						btnBg, btnBd, btnInk := p.WellBg, p.BorderStrong, p.Ink
						if disabled {
							btnBg, btnBd, btnInk = p.WellBg.Alpha(0.55), p.Border, p.Subtle
						}
						submitAttrs := []style.Attr{
							style.MinHeight(32), style.Padding(5, 14), style.Align(style.Center), style.Radius(7),
							style.Background(btnBg), style.BorderWidth(1), style.BorderColor(btnBd),
						}
						if !disabled {
							submitAttrs = append(submitAttrs,
								style.Cursor(style.CursorPointer),
								style.Hover(style.BorderColor(p.Muted), style.Background(p.CardHover)),
							)
						}
						submitBtn := ui.Row().Key("ui-submit-" + ap.ID).
							Style(submitAttrs...).
							Disabled(disabled).
							Role(ui.RoleButton).
							Label(btnLbl)
						submitBtn.Children(func() {
							ui.Text(btnLbl).Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(btnInk), style.NoWrap(true))
						})
						if !disabled {
							submitBtn.OnClick(func() {
								submitSync(false)
							})
						}
						return
					}

					isDisabled := func() bool { return !isValidTracked() }
					isEnabled := func() bool { return isValidTracked() }
					submitBtn := ui.Row().Key("ui-submit-"+ap.ID).
						Style(
							style.MinHeight(32), style.Padding(5, 14), style.Align(style.Center), style.Radius(7),
							style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
							style.When(isDisabled,
								style.Background(p.WellBg.Alpha(0.55)),
								style.BorderColor(p.Border),
							),
							style.When(isEnabled,
								style.Cursor(style.CursorPointer),
								style.Hover(style.BorderColor(p.Muted), style.Background(p.CardHover)),
							),
						).
						Disabled(isDisabled).
						Role(ui.RoleButton).
						Label(btnLbl)
					submitBtn.Children(func() {
						ui.Text(btnLbl).Style(
							style.FontSize(12.5), style.FontWeight(550),
							style.TextColor(func() style.Color {
								if isDisabled() {
									return p.Subtle
								}
								return p.Ink
							}),
							style.NoWrap(true),
						)
					})
					submitBtn.OnClick(func() {
						if isValidPeek() {
							submitSync(false)
						}
					})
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
		v.streamRev.Bump()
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
	if st.SubmissionID == "" || st.SubmittedSkip != skip || !userInputAnswersEqual(st.SubmittedAnswers, answers) {
		st.SubmissionID = fmt.Sprintf("ui-%s-%d", ap.ID, time.Now().UnixNano())
		st.SubmittedAnswers = cloneUserInputAnswers(answers)
		st.SubmittedSkip = skip
	}
	subID := st.SubmissionID
	subAns := cloneUserInputAnswers(st.SubmittedAnswers)
	v.metaMu.Unlock()
	v.streamRev.Bump()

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
			var apiErr *api.APIError
			clearSubmission := errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500
			v.metaMu.Lock()
			st.Busy = false
			st.Error = err.Error()
			if clearSubmission {
				st.SubmissionID = ""
				st.SubmittedAnswers = nil
				st.SubmittedSkip = false
			}
			v.metaMu.Unlock()
			v.streamRev.Notify()
			return
		}
		if !accepted {
			v.metaMu.Lock()
			st.Busy = false
			st.SubmissionID = ""
			st.SubmittedAnswers = nil
			st.SubmittedSkip = false
			st.Error = "回答尚未确认"
			v.metaMu.Unlock()
			v.streamRev.Notify()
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
		v.streamRev.Notify()
	}()
}
