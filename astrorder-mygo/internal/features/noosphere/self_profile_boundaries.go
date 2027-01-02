package noosphere

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// --- Constants & Trust Classification Helpers (1:1 SelfChamber.tsx) ---

type selfApprovalOption struct {
	value string
	label string
	hint  string
}

var selfApprovalOptions = []selfApprovalOption{
	{
		value: "read_only",
		label: "只读洞察（仅读不改）",
		hint:  "仅阅读授权资料与思考；Codex 强制启用 read-only 沙箱，不改动本地文件。",
	},
	{
		value: "auto",
		label: "自主工作台（工作区读写 + 星序编排）",
		hint:  "允许在专属工作台 noosphere-self/ 内读写原型并通过星序 aoa 洞察与协作；未经本人确认不改动外部生产代码仓。",
	},
	{
		value: "full_access",
		label: "完全访问（自动读写、执行与编排）",
		hint:  "自动放行工具读写、命令执行与星序协作（后台无需人工逐次确认），默认工作目录隔离在 noosphere-self/。",
	},
}

type selfTokenBudgetOption struct {
	value int64
	label string
}

var selfTokenBudgetOptions = []selfTokenBudgetOption{
	{10_000_000, "1,000 万 / 天"},
	{30_000_000, "3,000 万 / 天"},
	{50_000_000, "5,000 万 / 天"},
	{100_000_000, "1 亿 / 天（默认）"},
	{200_000_000, "2 亿 / 天"},
	{500_000_000, "5 亿 / 天"},
	{1_000_000_000, "10 亿 / 天"},
}

type selfDelegationTierMeta struct {
	tier           string
	label          string
	defaultPurpose string
}

var selfDelegationTiers = []selfDelegationTierMeta{
	{tier: "l1_private", label: "L1 · 轻量 / 隐私内网", defaultPurpose: "涉密/内部资料、日常整理与轻量任务"},
	{tier: "l2_standard", label: "L2 · 常规开发 / 调研", defaultPurpose: "中等代码实现、多文件调研与原型脚本"},
	{tier: "l3_complex", label: "L3 · 复杂开发 / 攻坚", defaultPurpose: "复杂系统架构、疑难排障与重型开发"},
}

var selfAgentEffortOptions = [][2]string{
	{"", "沿用默认"},
	{"low", "低 (low)"},
	{"medium", "中 (medium)"},
	{"high", "高 (high)"},
	{"xhigh", "超高 (xhigh)"},
	{"max", "极限 (max)"},
}

var selfHTTPEffortOptions = [][2]string{
	{"", "沿用供应商默认"},
	{"none", "关闭思考 (none)"},
	{"low", "低 (low)"},
	{"medium", "中 (medium)"},
	{"high", "高 (high)"},
}

var selfSenseOptions = [][2]string{
	{"projects", "项目名称和近 14 天的会话状态统计"},
	{"todos", "已关联项目的待办标题、优先级、状态和日期"},
	{"meetings", "已结束的项目会议标题、决议和未完行动项数量"},
	{"calendar", "未来 14 天的日程日期和标题"},
	{"tools", "已挂载的 GitLab、网页哨兵和目录变化待处理状态"},
}

func matchSelfModelPattern(patRaw, modelRaw string) bool {
	pat := strings.ToLower(strings.TrimSpace(patRaw))
	mdl := strings.ToLower(strings.TrimSpace(modelRaw))
	if pat == "" || mdl == "" {
		return false
	}
	if !strings.ContainsAny(pat, "*?") {
		return pat == mdl
	}
	ok, err := path.Match(pat, mdl)
	if err == nil && ok {
		return true
	}
	// Fallback substring wildcard match for paths containing '/'.
	parts := strings.Split(pat, "*")
	cur := mdl
	for i, part := range parts {
		if part == "" {
			continue
		}
		idx := strings.Index(cur, part)
		if idx < 0 || (i == 0 && !strings.HasPrefix(pat, "*") && idx != 0) {
			return false
		}
		cur = cur[idx+len(part):]
	}
	if !strings.HasSuffix(pat, "*") && len(parts) > 0 && parts[len(parts)-1] != "" && cur != "" {
		return false
	}
	return true
}

func resolveSelfChannelTrust(agentID, agentKind, model string, tags *api.NoosphereSelfChannelTags) string {
	if model != "" && tags != nil {
		for _, pat := range tags.SelfHostedModels {
			if matchSelfModelPattern(pat, model) {
				return "self_hosted"
			}
		}
	}
	if agentID != "" && tags != nil && tags.AgentMasked != nil {
		if masked, ok := tags.AgentMasked[agentID]; ok {
			if masked {
				return "masked_gateway"
			}
			return "external"
		}
	}
	k := strings.ToLower(strings.TrimSpace(agentKind))
	if k == "codex" || k == "codex-ssh" {
		return "masked_gateway"
	}
	return "external"
}

func selfTrustBadgeInfo(trust string) (string, bool) {
	switch trust {
	case "self_hosted":
		return "自建模型 · 不出域", true
	case "masked_gateway":
		return "脱敏网关", false
	default:
		return "外部通道（外派前脱敏）", false
	}
}

func selfStatusSummaryText(st api.NoosphereSelf) string {
	if st.Generation <= 0 {
		return "尚未启用"
	}
	stateTxt := "手动试运行"
	switch {
	case st.Paused:
		stateTxt = "已暂停"
	case st.Activity != nil && st.Activity.Running:
		stateTxt = "正在思考"
	case st.Activity != nil && st.Activity.Enabled:
		stateTxt = "自主思考已开启"
	}
	return fmt.Sprintf("第 %d 代 · %s", st.Generation, stateTxt)
}

func (p *Page) currentSelectedRealms(st api.NoosphereSelf) []string {
	raw := st.RealmIDs
	if p.selfSelectedRealmsDirty {
		raw = p.selfSelectedRealms
	}
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		if _, ok := st.Sources[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

func (p *Page) currentSelectedSenses(st api.NoosphereSelf, selectedRealms []string) []string {
	if len(selectedRealms) == 0 {
		return nil
	}
	if p.selfSelectedSensesDirty {
		return append([]string(nil), p.selfSelectedSenses...)
	}
	if st.Activity != nil {
		return append([]string(nil), st.Activity.Senses...)
	}
	return nil
}

func (p *Page) isScopeEdited(st api.NoosphereSelf, selectedRealms []string) bool {
	if !p.selfSelectedRealmsDirty {
		return false
	}
	if len(selectedRealms) != len(st.RealmIDs) {
		return true
	}
	orig := make(map[string]bool, len(st.RealmIDs))
	for _, id := range st.RealmIDs {
		orig[id] = true
	}
	for _, id := range selectedRealms {
		if !orig[id] {
			return true
		}
	}
	return false
}

// --- Sub-Tab 3: 自我认识 (1:1 SelfChamber.tsx section === 'self') ---

func (p *Page) renderSelfProfileSection(_ theme.Palette, ns nsPalette, snap pageSnapshot) {
	selfData := snap.selfState
	act := selfData.Activity
	busy := snap.loadingSelf || snap.busyAction != ""
	selected := p.currentSelectedRealms(selfData)
	selectedSenses := p.currentSelectedSenses(selfData, selected)
	scopeEdited := p.isScopeEdited(selfData, selected)
	onlySenses := selfData.Generation > 0 && p.selfSelectedSensesDirty && !scopeEdited && !selfData.Stale
	dirty := scopeEdited || p.selfSelectedSensesDirty || selfData.Stale

	if snap.selfErr != "" && !snap.selfLoadedSelf {
		retryBtn := nsButton(ns, "ns-self-retry", "", "心室读取失败，重试", nsBtnNeutral, false, false)
		retryBtn.OnClick(func() {
			p.loadSelfChamber(snap.activeRealmID)
		})
		return
	}

	ui.Row().Key("ns-self-profile-grid").
		Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Start)).
		Children(func() {
			// Left 50%: 01 自我认识与试想
			ui.Column().
				Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Padding(0, 32, 0, 0), mygostyle.Gap(16)).
				Children(func() {
					if snap.selfActionErr != "" {
						nsBanner(ns, snap.selfActionErr, "error")
					}
					p.renderSelfUnderstandingBlock(ns, snap, selected, selectedSenses, dirty, onlySenses, busy)
				})

			// Right 50%: 02 长期反思
			ui.Column().
				Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Padding(0, 0, 0, 32), mygostyle.BorderColor(ns.hairline), mygostyle.Gap(16), mygostyle.BorderWidth(0, 0, 0, 1)).
				Children(func() {
					p.renderLongReviewBlock(ns, snap, act, dirty, busy)
				})
		})
}

func (p *Page) renderSelfUnderstandingBlock(
	ns nsPalette,
	snap pageSnapshot,
	selected, selectedSenses []string,
	dirty, onlySenses, busy bool,
) {
	selfData := snap.selfState
	act := selfData.Activity

	ui.Column().Key("ns-sec-self").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 8, 0), mygostyle.Gap(16)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Baseline), mygostyle.Gap(12), mygostyle.Wrap(true)).Children(func() {
			ui.Row().Style(mygostyle.Gap(10), mygostyle.Align(mygostyle.Baseline)).Children(func() {
				ui.Text("01").Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.FontWeight(560), mygostyle.TextColor(ns.gold), mygostyle.SingleLine(true))
				ui.Text("自我认识与试想").Style(mygostyle.FontSize(18), mygostyle.FontWeight(630), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
			})
			ui.Box().Style(mygostyle.Grow(1))
			ui.Row().Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
				ui.Text(selfStatusSummaryText(selfData)).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
				if selfData.Model != "" {
					nsPill(ns, selfData.Model, nsPillDefault, true)
				}
			})
		})

		if selfData.Generation == 0 {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(12)).Children(func() {
				ui.Text("心室尚未启用。点击下方按钮在本机整理个人画像与通用原则，不自动调用外部模型。").
					Style(mygostyle.FontSize(13), mygostyle.LineHeight(1.6), mygostyle.TextColor(ns.inkMuted))
				initBtn := nsButton(ns, "ns-self-init", "", "创建本机心室", nsBtnPrimary, false, busy)
				initBtn.OnClick(func() {
					if busy {
						return
					}
					payload := map[string]any{
						"action":    "initialize",
						"revision":  selfData.Revision,
						"realm_ids": selected,
					}
					if len(selectedSenses) > 0 {
						payload["senses"] = selectedSenses
					}
					p.dispatchSelfAction(payload, "已创建本机心室", snap.activeRealmID, false)
				})
			})
			return
		}

		if dirty && !onlySenses {
			msg := "已调整共享域选择，请在「边界设置」保存后生效。"
			if selfData.Stale {
				msg = "授权范围权限已变更（或尚未开启自主思考前资料有改动），请同步范围后再继续；开启自主思考后，日常新增记忆与会议会自动融入，无需反复点「重新认识」。"
			}
			ui.Column().
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(12, 14), mygostyle.Radius(4), mygostyle.Background(ns.goldSoft), mygostyle.BorderWidth(1), mygostyle.BorderColor(ns.goldBorder), mygostyle.Gap(10)).
				Children(func() {
					ui.Text(msg).Style(mygostyle.FontSize(12.5), mygostyle.LineHeight(1.55), mygostyle.TextColor(ns.ink))
					if selfData.Stale {
						syncBtn := nsButton(ns, "ns-self-resync", "", "重新同步范围", nsBtnPrimary, true, busy)
						syncBtn.OnClick(func() {
							if busy {
								return
							}
							payload := map[string]any{
								"action":    "refresh",
								"revision":  selfData.Revision,
								"realm_ids": selected,
							}
							if len(selectedSenses) > 0 {
								payload["senses"] = selectedSenses
							}
							p.dispatchSelfAction(payload, "已重新同步授权范围", snap.activeRealmID, false)
						})
					}
				})
			return
		}

		// Reflection understanding & open question
		if selfData.Reflection != nil {
			ui.Column().
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 0, 16, 0), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.Gap(14), mygostyle.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					meta := "暂时的理解"
					if selfData.Reflection.Model != "" {
						meta += " · " + selfData.Reflection.Model
					}
					ui.Text(meta).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft))
					body := strings.TrimSpace(selfData.Reflection.Understanding)
					if body == "" {
						body = "暂不作判断。"
					}
					ui.Text(body).Style(mygostyle.FontSize(15), mygostyle.LineHeight(1.85), mygostyle.TextColor(ns.ink))
					if strings.TrimSpace(selfData.Reflection.Question) != "" {
						nsCallout(ns, "待本人确认", "想请你确认："+selfData.Reflection.Question, false)
					}
				})
		}

		// First-time reflect prompt when paused=false && reflection==nil && len(facts)>0
		if !selfData.Paused && selfData.Reflection == nil && len(selfData.Facts) > 0 {
			if selfData.Preview != "" {
				ui.Column().
					Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 0, 14, 0), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.Gap(10), mygostyle.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Textf("确认后将下方资料发送给 %s（仅本次，输出长度由模型服务决定，结果只留心室）。", selfData.Model).
							Style(mygostyle.FontSize(12.5), mygostyle.LineHeight(1.55), mygostyle.TextColor(ns.inkMuted))
						refLbl := "确认并试想一次"
						if snap.busyAction == "self:reflect" {
							refLbl = "试想中…"
						}
						refBtn := nsButton(ns, "ns-self-reflect-now", "", refLbl, nsBtnPrimary, false, busy)
						refBtn.OnClick(func() {
							if busy {
								return
							}
							p.dispatchSelfAction(map[string]any{
								"action":   "reflect",
								"revision": selfData.Revision,
								"preview":  selfData.Preview,
							}, "试想完成", snap.activeRealmID, false)
						})
					})
			} else {
				ui.Text("仅本机整理。试想需将默认模型设为允许处理敏感资料的 HTTP 供应商。").
					Style(mygostyle.FontSize(12.5), mygostyle.LineHeight(1.55), mygostyle.TextColor(ns.inkMuted))
			}
		}

		// Grounded facts list
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Baseline)).Children(func() {
			ui.Text("已有依据").Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(620), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
			ui.Box().Style(mygostyle.Grow(1))
			ui.Textf("%d 条", len(selfData.Facts)).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
		})

		if len(selfData.Facts) == 0 {
			ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(14, 0), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Text("暂时没有可用资料，可先完善个人画像。").Style(mygostyle.FontSize(13), mygostyle.TextColor(ns.inkSoft))
			})
		} else {
			watchedGoals := make(map[string]bool)
			if act != nil {
				for _, t := range act.Topics {
					if t.GoalRef != "" {
						watchedGoals[t.GoalRef] = true
					}
				}
			}
			ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
				for i, f := range selfData.Facts {
					f := f
					ui.Row().Key(fmt.Sprintf("ns-fact-%d", i)).
						Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 0), mygostyle.Gap(12), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.Align(mygostyle.Center), mygostyle.BorderWidth(1, 0, 0, 0)).
						Children(func() {
							ui.Textf("%s：%s", f.Source, f.Text).
								Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.FontSize(13), mygostyle.LineHeight(1.6), mygostyle.TextColor(ns.inkBody))
							if f.GoalRef != "" && f.RealmID != "" && !watchedGoals[f.GoalRef] {
								wBtn := nsButton(ns, fmt.Sprintf("ns-watch-goal-%d", i), "", "长期关注目标", nsBtnNeutral, true, busy)
								wBtn.OnClick(func() {
									if busy {
										return
									}
									p.dispatchSelfAction(map[string]any{
										"action":   "watch_goal",
										"goal_ref": f.GoalRef,
										"topic":    f.Text,
										"realm_id": f.RealmID,
										"revision": selfData.Revision,
									}, "已加入长期关注目标", snap.activeRealmID, false)
								})
							}
						})
				}
			})
		}
	})
}

func (p *Page) renderLongReviewBlock(ns nsPalette, snap pageSnapshot, act *api.NoosphereSelfActivity, dirty, busy bool) {
	selfData := snap.selfState
	review := selfData.LongReview

	ui.Column().Key("ns-sec-review").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 8, 0), mygostyle.Gap(16)).Children(func() {
		title := "长期反思"
		if review != nil {
			if nm := selfData.Sources[review.RealmID]; nm != "" {
				title = "长期反思 · " + nm
			}
		}
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Baseline), mygostyle.Gap(12), mygostyle.Wrap(true)).Children(func() {
			ui.Row().Style(mygostyle.Gap(10), mygostyle.Align(mygostyle.Baseline)).Children(func() {
				ui.Text("02").Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.FontWeight(560), mygostyle.TextColor(ns.gold), mygostyle.SingleLine(true))
				ui.Text(title).Style(mygostyle.FontSize(18), mygostyle.FontWeight(630), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
			})
			ui.Box().Style(mygostyle.Grow(1))
			ui.Text("180 天校准对照").Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
		})

		if review == nil {
			if act != nil && act.Enabled && !dirty && !selfData.Paused && len(selfData.RealmIDs) > 0 {
				ui.Text("对照单个共享域近 180 天已校准的决定（最多 8 条），预览仅在本机进行。").
					Style(mygostyle.FontSize(12.5), mygostyle.LineHeight(1.55), mygostyle.TextColor(ns.inkMuted))
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Wrap(true)).Children(func() {
					for _, rid := range selfData.RealmIDs {
						name, ok := selfData.Sources[rid]
						if !ok {
							continue
						}
						id := rid
						btn := nsButton(ns, "ns-preview-rev-"+id, "", "预览复盘依据 · "+name, nsBtnNeutral, true, busy)
						btn.OnClick(func() {
							if busy {
								return
							}
							p.dispatchSelfAction(map[string]any{
								"action":   "preview_review",
								"realm_id": id,
								"revision": selfData.Revision,
							}, "已生成长期反思依据预览", snap.activeRealmID, false)
						})
					}
				})
			} else {
				ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(16, 0), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
					ui.Text("开启自主思考并授权共享域后，可对照近 180 天已校准的决定做周期反思。").Style(mygostyle.FontSize(13), mygostyle.TextColor(ns.inkSoft))
				})
			}
			return
		}

		// Calibrated decisions disclosure
		casesOpen := p.selfLongReviewCasesOpen || !review.Enabled
		p.renderDisclosure(ns, "ns-lr-cases", fmt.Sprintf("已校准的决定 · %d 条", len(review.Cases)), casesOpen, func(next bool) {
			p.selfLongReviewCasesOpen = next
			p.bump()
		}, func() {
			for i, item := range review.Cases {
				outLbl := item.Outcome
				switch item.Outcome {
				case "accurate":
					outLbl = "准确"
				case "partial":
					outLbl = "部分准确"
				case "regret":
					outLbl = "后悔"
				}
				line := fmt.Sprintf("[%d] %s · %s：%s → %s", i+1, formatSelfDate(item.DecidedAt), item.Title, item.Verdict, outLbl)
				if item.Lesson != "" {
					line += " · " + item.Lesson
				}
				ui.Text(line).Style(mygostyle.FontSize(12.5), mygostyle.LineHeight(1.6), mygostyle.TextColor(ns.inkMuted))
			}
		})

		if !review.Ready {
			ui.Text("等待至少两条相隔七天的决定，不会为此调用模型。").Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted))
		}

		if !review.Enabled {
			ui.Textf("允许 %s 每七天最多一次在心绪中对照上述决定，不自动写入长期记忆。", selfData.Model).
				Style(mygostyle.FontSize(12), mygostyle.LineHeight(1.5), mygostyle.TextColor(ns.inkMuted))
			canAllow := !(busy || dirty || selfData.Paused || selfData.Model == "" || act == nil || !act.Enabled)
			allowBtn := nsButton(ns, "ns-lr-allow", "", "允许长期反思", nsBtnPrimary, true, !canAllow)
			allowBtn.OnClick(func() {
				if !canAllow {
					return
				}
				p.dispatchSelfAction(map[string]any{
					"action":   "allow_review",
					"realm_id": review.RealmID,
					"preview":  review.Preview,
					"revision": selfData.Revision,
				}, "已开启长期反思", snap.activeRealmID, false)
			})
		} else {
			statusLine := "等待合适的心绪"
			switch {
			case act == nil || !act.Enabled || selfData.Paused:
				statusLine = "自主思考已暂停或停用"
			case review.CheckedAt > 0:
				tail := "依据有变化，已隐藏旧判断"
				if review.Seen == review.Preview {
					tail = "等待新依据"
				}
				statusLine = fmt.Sprintf("上次反思 %s · %s", formatSelfDateTime(review.CheckedAt), tail)
			}
			ui.Text(statusLine).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft))
		}

		if ans := review.Answer; ans != nil {
			ui.Column().
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(12, 0, 0, 0), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.Gap(12), mygostyle.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					nsCallout(ns, "反思认识", fmt.Sprintf("暂时认识：%s（依据 [%d]、[%d]）", ans.Insight, ans.Earlier, ans.Later), false)
					if ans.Change != "" {
						nsKVBox(ns, "可能的变化与局限："+ans.Change)
					}
					if ans.Question != "" {
						nsKVBox(ns, "想核实："+ans.Question)
					}
					if ans.Goal != "" {
						nsCallout(ns, "", "建议目标："+ans.Goal, true)
					}
					realmName := selfData.Sources[review.RealmID]
					ui.Textf("只将点选的认识或目标送至「%s」提案箱，审核后生效。", realmName).Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted))
					canAct := !(busy || selfData.Paused || dirty || act == nil || !act.Enabled)
					ui.Row().Style(mygostyle.Gap(8), mygostyle.Wrap(true)).Children(func() {
						pIn := nsButton(ns, "ns-lr-propose-insight", "", "提交记忆提案", nsBtnPrimary, true, !canAct)
						pIn.OnClick(func() {
							if !canAct {
								return
							}
							p.dispatchSelfAction(map[string]any{
								"action":   "propose_insight",
								"realm_id": review.RealmID,
								"preview":  review.Preview,
								"revision": selfData.Revision,
							}, "已提交，请在原域查看提案。相同内容不重复创建。", snap.activeRealmID, false)
						})
						if ans.Goal != "" {
							pGoal := nsButton(ns, "ns-lr-propose-goal", "", "提交目标提案", nsBtnPrimary, true, !canAct)
							pGoal.OnClick(func() {
								if !canAct {
									return
								}
								p.dispatchSelfAction(map[string]any{
									"action":   "propose_goal",
									"realm_id": review.RealmID,
									"preview":  review.Preview,
									"revision": selfData.Revision,
								}, "已提交，请在原域查看提案。相同内容不重复创建。", snap.activeRealmID, false)
							})
						}
						dis := nsButton(ns, "ns-lr-dismiss", "", "放下这次判断", nsBtnGhost, true, !canAct)
						dis.OnClick(func() {
							if !canAct {
								return
							}
							p.dispatchSelfAction(map[string]any{
								"action":   "dismiss_review",
								"realm_id": review.RealmID,
								"preview":  review.Preview,
								"revision": selfData.Revision,
							}, "已放下这次判断", snap.activeRealmID, false)
						})
					})
				})
		}

		stopLbl := "取消预览"
		if review.Enabled {
			stopLbl = "停止反思并清除本次判断"
		}
		stopBtn := nsButton(ns, "ns-lr-stop", "", stopLbl, nsBtnNeutral, true, busy)
		stopBtn.OnClick(func() {
			if busy {
				return
			}
			p.dispatchSelfAction(map[string]any{
				"action":   "stop_review",
				"realm_id": review.RealmID,
				"revision": selfData.Revision,
			}, "已更新长期反思状态", snap.activeRealmID, false)
		})
	})
}

// --- Sub-Tab 5: 边界设置 (1:1 SelfChamber.tsx section === 'boundaries') ---

func (p *Page) ensureBoundariesMetaLoaded(snap pageSnapshot) {
	if !canFetchClient(p.client) {
		return
	}
	act := snap.selfState.Activity
	if act != nil && act.AgentID != "" {
		connID := ""
		for _, ag := range snap.selfState.AvailableAgents {
			if ag.ID == act.AgentID {
				connID = ag.ConnectionID
				break
			}
		}
		p.ensureSelfAgentModelsLoaded(act.AgentID, connID, false, snap)
		for _, rt := range act.DelegationRoutes {
			if rt.AgentID != "" {
				rConn := ""
				for _, ag := range snap.selfState.AvailableAgents {
					if ag.ID == rt.AgentID {
						rConn = ag.ConnectionID
						break
					}
				}
				p.ensureSelfAgentModelsLoaded(rt.AgentID, rConn, false, snap)
			}
		}
	} else if !snap.selfAIProvidersLoaded {
		p.loadSelfAIProviders()
	}
}

func (p *Page) ensureSelfAgentModelsLoaded(agentID, connID string, force bool, snap pageSnapshot) {
	if agentID == "" || !canFetchClient(p.client) {
		return
	}
	if !force {
		if _, ok := snap.selfAgentModels[agentID]; ok {
			return
		}
		if snap.selfAgentModelsLoading[agentID] {
			return
		}
	}
	p.mu.Lock()
	if p.selfAgentModelsLoading == nil {
		p.selfAgentModelsLoading = make(map[string]bool)
	}
	if p.selfAgentModelsLoading[agentID] {
		p.mu.Unlock()
		return
	}
	p.selfAgentModelsLoading[agentID] = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		items, err := p.client.ListSessions(ctx, agentID)
		var models []api.ModelChoice
		if err == nil && len(items) > 0 {
			wantConn := connID
			if wantConn == "" {
				wantConn = "local"
			}
			probeID := items[0].ID
			for _, sess := range items {
				sc := sess.ConnectionID
				if sc == "" {
					sc = "local"
				}
				if sc == wantConn {
					probeID = sess.ID
					break
				}
			}
			if probeID != "" {
				if mList, mErr := p.client.ListSessionModels(ctx, probeID, agentID); mErr == nil {
					models = mList
				}
			}
		}
		p.mu.Lock()
		delete(p.selfAgentModelsLoading, agentID)
		if p.selfAgentModels == nil {
			p.selfAgentModels = make(map[string][]api.ModelChoice)
		}
		p.selfAgentModels[agentID] = models
		p.mu.Unlock()
		p.notifyUI()
	}()
}

func (p *Page) loadSelfAIProviders() {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	if p.selfAIProvidersLoading {
		p.mu.Unlock()
		return
	}
	p.selfAIProvidersLoading = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		cfg, err := p.client.GetAIProviders(ctx)
		p.mu.Lock()
		p.selfAIProvidersLoading = false
		p.selfAIProvidersLoaded = true
		if err == nil {
			p.selfAIProviders = cfg.Providers
		}
		p.mu.Unlock()
		p.notifyUI()
	}()
}

func (p *Page) renderSelfBoundariesSection(pal theme.Palette, ns nsPalette, snap pageSnapshot) {
	p.ensureBoundariesMetaLoaded(snap)

	selfData := snap.selfState
	busy := snap.loadingSelf || snap.busyAction != ""
	selected := p.currentSelectedRealms(selfData)
	selectedSenses := p.currentSelectedSenses(selfData, selected)
	scopeEdited := p.isScopeEdited(selfData, selected)
	onlySenses := selfData.Generation > 0 && p.selfSelectedSensesDirty && !scopeEdited && !selfData.Stale
	dirty := scopeEdited || p.selfSelectedSensesDirty || selfData.Stale

	ui.Column().Key("ns-boundaries-root").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(16)).Children(func() {
		if snap.selfActionErr != "" {
			nsBanner(ns, snap.selfActionErr, "error")
		}
		if snap.selfActionNotice != "" {
			nsBanner(ns, snap.selfActionNotice, "status")
		}

		// 50/50 Precision Ledger Grid (1:1 ns-boundaries-grid)
		ui.Row().Key("ns-boundaries-grid").
			Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Start)).
			Children(func() {
				// Left 50%: 01 心绪与主动边界
				ui.Column().
					Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Padding(0, 32, 0, 0), mygostyle.Gap(24)).
					Children(func() {
						if selfData.Activity != nil {
							p.renderBoundariesRhythmBlock(pal, ns, snap, dirty, busy)
						} else {
							ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(14, 0)).Children(func() {
								ui.Text("心室尚未启用。在右侧「代次与重置」创建本机心室后，可在此配置引擎、权限、预算与夜间节律。").
									Style(mygostyle.FontSize(13), mygostyle.LineHeight(1.6), mygostyle.TextColor(ns.inkMuted))
							})
						}
					})

				// Right 50%: 02 共享域与感知边界 + 03 代次与重置
				ui.Column().
					Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Padding(0, 0, 0, 32), mygostyle.BorderColor(ns.hairline), mygostyle.Gap(24), mygostyle.BorderWidth(0, 0, 0, 1)).
					Children(func() {
						p.renderBoundariesScopeBlock(ns, snap, selected, selectedSenses, scopeEdited, onlySenses, dirty, busy)
						p.renderBoundariesLifecycleBlock(ns, snap, selected, selectedSenses, onlySenses, dirty, busy)
					})
			})
	})
}

func (p *Page) renderBoundariesRhythmBlock(pal theme.Palette, ns nsPalette, snap pageSnapshot, dirty, busy bool) {
	selfData := snap.selfState
	act := selfData.Activity
	if act == nil {
		return
	}
	isNative := strings.TrimSpace(act.AgentID) != ""
	var activeAgentMeta *api.NoosphereSelfAgentOption
	for i := range selfData.AvailableAgents {
		if selfData.AvailableAgents[i].ID == act.AgentID {
			activeAgentMeta = &selfData.AvailableAgents[i]
			break
		}
	}
	agentKindLower := strings.ToLower(strings.TrimSpace(act.AgentKind))
	if agentKindLower == "" && activeAgentMeta != nil {
		agentKindLower = strings.ToLower(strings.TrimSpace(activeAgentMeta.Kind))
	}
	isAgy := agentKindLower == "antigravity" || agentKindLower == "antigravity-ssh"

	currentApproval := act.ApprovalMode
	if currentApproval != "read_only" && currentApproval != "auto" && currentApproval != "full_access" {
		currentApproval = "auto"
	}
	approvalOpt := selfApprovalOptions[1]
	for _, opt := range selfApprovalOptions {
		if opt.value == currentApproval {
			approvalOpt = opt
			break
		}
	}

	ui.Column().Key("ns-sec-rhythm").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 8, 0), mygostyle.Gap(16)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Baseline), mygostyle.Gap(12)).Children(func() {
			ui.Row().Style(mygostyle.Gap(10), mygostyle.Align(mygostyle.Baseline)).Children(func() {
				ui.Text("01").Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.FontWeight(560), mygostyle.TextColor(ns.gold), mygostyle.SingleLine(true))
				ui.Text("心绪与主动边界").Style(mygostyle.FontSize(18), mygostyle.FontWeight(630), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
			})
			ui.Box().Style(mygostyle.Grow(1))
			ui.Text("08:00–23:00").Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
		})

		// Engine / Permission / Model / Effort controls
		if selfData.Generation > 0 {
			ui.Column().
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 0, 14, 0), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.Gap(12), mygostyle.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					// Row 1: 思考引擎 + (执行权限 or HTTP 模型)
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(14), mygostyle.Align(mygostyle.Start)).Children(func() {
						// 思考引擎
						ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(5)).Children(func() {
							ui.Text("思考引擎").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
							curEngine := "默认 HTTP 模型"
							if isNative {
								if activeAgentMeta != nil {
									curEngine = fmt.Sprintf("原生 Agent · %s（%s）", activeAgentMeta.Name, activeAgentMeta.Kind)
								} else {
									nm := act.AgentName
									if nm == "" {
										nm = act.AgentID
									}
									curEngine = fmt.Sprintf("原生 Agent · %s（已离线）", nm)
								}
							}
							engBtn := nsSelectBtn(ns, "ns-engine-select", "思考引擎", curEngine, busy || act.Running)
							if !busy && !act.Running {
								engBtn.PopoverMenuButton(func(m *ui.Menu) {
									m.Item("默认 HTTP 模型").Radio(act.AgentID == "").OnClick(func() {
										p.dispatchSelfAction(map[string]any{
											"action":         "set_agent",
											"revision":       selfData.Revision,
											"agent_id":       "",
											"agent_provider": "",
											"agent_model":    "",
											"agent_effort":   "",
											"approval_mode":  "",
										}, "已切换为默认 HTTP 模型", snap.activeRealmID, false)
									})
									for _, ag := range selfData.AvailableAgents {
										ag := ag
										lbl := fmt.Sprintf("原生 Agent · %s（%s", ag.Name, ag.Kind)
										if ag.ConnectionID != "" {
											lbl += " · " + ag.ConnectionID
										}
										lbl += "）"
										m.Item(lbl).Radio(act.AgentID == ag.ID).OnClick(func() {
											p.dispatchSelfAction(map[string]any{
												"action":         "set_agent",
												"revision":       selfData.Revision,
												"agent_id":       ag.ID,
												"agent_provider": "",
												"agent_model":    "",
												"agent_effort":   "",
												"approval_mode":  currentApproval,
											}, "已切换思考引擎为 "+ag.Name, snap.activeRealmID, false)
										})
									}
								}, popoverMenuOpts(pal))
							}
						})

						// 执行权限 (Native) OR HTTP 模型 (HTTP)
						ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(5)).Children(func() {
							if isNative {
								ui.Text("执行权限").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
								permBtn := nsSelectBtn(ns, "ns-perm-select", "执行权限", approvalOpt.label, busy || act.Running)
								if !busy && !act.Running {
									permBtn.PopoverMenuButton(func(m *ui.Menu) {
										for _, opt := range selfApprovalOptions {
											opt := opt
											m.Item(opt.label).Radio(currentApproval == opt.value).OnClick(func() {
												p.dispatchSelfAction(map[string]any{
													"action":         "set_agent",
													"revision":       selfData.Revision,
													"agent_id":       act.AgentID,
													"agent_provider": act.AgentProvider,
													"agent_model":    act.AgentModel,
													"agent_effort":   act.AgentEffort,
													"approval_mode":  opt.value,
												}, "已更新执行权限", snap.activeRealmID, false)
											})
										}
									}, popoverMenuOpts(pal))
								}
							} else {
								ui.Text("HTTP 模型").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
								curHTTP := "跟随系统默认模型"
								if act.AgentModel != "" {
									curHTTP = act.AgentModel
								}
								type httpOpt struct {
									providerID string
									model      string
									label      string
								}
								var httpOpts []httpOpt
								for _, pr := range snap.selfAIProviders {
									if !pr.Enabled || !pr.SensitiveSafe || pr.Protocol == "agent" {
										continue
									}
									for _, mdl := range pr.Models {
										clean := strings.TrimSpace(mdl)
										if clean == "" {
											continue
										}
										lbl := pr.Name + " · " + clean
										if pr.ID == act.AgentProvider && clean == act.AgentModel {
											curHTTP = lbl
										}
										httpOpts = append(httpOpts, httpOpt{providerID: pr.ID, model: clean, label: lbl})
									}
								}
								httpBtn := nsSelectBtn(ns, "ns-http-model-select", "HTTP 模型", curHTTP, busy || act.Running)
								if !busy && !act.Running {
									httpBtn.PopoverMenuButton(func(m *ui.Menu) {
										m.Item("跟随系统默认模型").Radio(act.AgentModel == "").OnClick(func() {
											p.dispatchSelfAction(map[string]any{
												"action":         "set_agent",
												"revision":       selfData.Revision,
												"agent_id":       "",
												"agent_provider": "",
												"agent_model":    "",
												"agent_effort":   act.AgentEffort,
											}, "已设为跟随系统默认模型", snap.activeRealmID, false)
										})
										for _, ho := range httpOpts {
											ho := ho
											m.Item(ho.label).Radio(act.AgentProvider == ho.providerID && act.AgentModel == ho.model).OnClick(func() {
												p.dispatchSelfAction(map[string]any{
													"action":         "set_agent",
													"revision":       selfData.Revision,
													"agent_id":       "",
													"agent_provider": ho.providerID,
													"agent_model":    ho.model,
													"agent_effort":   act.AgentEffort,
												}, "已更新 HTTP 模型", snap.activeRealmID, false)
											})
										}
									}, popoverMenuOpts(pal))
								}
							}
						})
					})

					// Row 2: Agent 模型 (if native) + 思考深度 (if !isNative || !isAgy)
					if isNative || !isAgy {
						ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(14), mygostyle.Align(mygostyle.Start)).Children(func() {
							if isNative {
								nativeModels := snap.selfAgentModels[act.AgentID]
								loadingModels := snap.selfAgentModelsLoading[act.AgentID]
								ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(5)).Children(func() {
									ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(18), mygostyle.Align(mygostyle.Center)).Children(func() {
										lbl := "Agent 模型"
										if loadingModels {
											lbl += "（读取中…）"
										}
										ui.Text(lbl).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
										ui.Box().Style(mygostyle.Grow(1))
										rfAttrs := []mygostyle.Attr{
											mygostyle.Height(18),
											mygostyle.Padding(0, 6),
											mygostyle.Radius(3),
											mygostyle.Align(mygostyle.Center),
											mygostyle.NoShrink(true),
										}
										if loadingModels {
											rfAttrs = append(rfAttrs, mygostyle.Opacity(0.45))
										} else {
											rfAttrs = append(rfAttrs, mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Hover(mygostyle.Background(ns.subtle)))
										}
										rf := ui.ButtonBase().Key("ns-refresh-agent-models").
											Style(rfAttrs...).
											Role(ui.RoleButton).
											Label("刷新模型")
										rf.Children(func() {
											ui.Text("刷新模型").Style(mygostyle.FontSize(11), mygostyle.TextColor(ns.inkMuted), mygostyle.SingleLine(true))
										})
										rf.OnClick(func() {
											if loadingModels {
												return
											}
											connID := ""
											if activeAgentMeta != nil {
												connID = activeAgentMeta.ConnectionID
											}
											p.ensureSelfAgentModelsLoaded(act.AgentID, connID, true, snap)
										})
									})
									curMdl := "沿用 Agent 默认模型"
									if act.AgentModel != "" {
										curMdl = act.AgentModel
										for _, mc := range nativeModels {
											if mc.Model == act.AgentModel && (mc.Provider == "" || mc.Provider == act.AgentProvider) {
												if mc.Label != "" {
													curMdl = mc.Label
												}
												break
											}
										}
									}
									mdlBtn := nsSelectBtn(ns, "ns-native-model-select", "Agent 模型", curMdl, busy || act.Running)
									if !busy && !act.Running {
										mdlBtn.PopoverMenuButton(func(m *ui.Menu) {
											eff := act.AgentEffort
											if isAgy {
												eff = ""
											}
											m.Item("沿用 Agent 默认模型").Radio(act.AgentModel == "").OnClick(func() {
												p.dispatchSelfAction(map[string]any{
													"action":         "set_agent",
													"revision":       selfData.Revision,
													"agent_id":       act.AgentID,
													"agent_provider": "",
													"agent_model":    "",
													"agent_effort":   eff,
													"approval_mode":  currentApproval,
												}, "已重置为 Agent 默认模型", snap.activeRealmID, false)
											})
											for _, mc := range nativeModels {
												mc := mc
												lbl := mc.Label
												if lbl == "" {
													lbl = mc.Model
												}
												m.Item(lbl).Radio(act.AgentModel == mc.Model && act.AgentProvider == mc.Provider).OnClick(func() {
													p.dispatchSelfAction(map[string]any{
														"action":         "set_agent",
														"revision":       selfData.Revision,
														"agent_id":       act.AgentID,
														"agent_provider": mc.Provider,
														"agent_model":    mc.Model,
														"agent_effort":   eff,
														"approval_mode":  currentApproval,
													}, "已更新 Agent 模型", snap.activeRealmID, false)
												})
											}
										}, popoverMenuOpts(pal))
									}
								})
							}

							if !isNative || !isAgy {
								opts := selfHTTPEffortOptions
								if isNative {
									opts = selfAgentEffortOptions
								}
								curEff := opts[0][1]
								for _, o := range opts {
									if o[0] == act.AgentEffort {
										curEff = o[1]
										break
									}
								}
								ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(5)).Children(func() {
									ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(18), mygostyle.Align(mygostyle.Center)).Children(func() {
										ui.Text("思考深度").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
									})
									effBtn := nsSelectBtn(ns, "ns-effort-select", "思考深度", curEff, busy || act.Running)
									if !busy && !act.Running {
										effBtn.PopoverMenuButton(func(m *ui.Menu) {
											for _, o := range opts {
												o := o
												m.Item(o[1]).Radio(act.AgentEffort == o[0]).OnClick(func() {
													payload := map[string]any{
														"action":         "set_agent",
														"revision":       selfData.Revision,
														"agent_id":       act.AgentID,
														"agent_provider": act.AgentProvider,
														"agent_model":    act.AgentModel,
														"agent_effort":   o[0],
													}
													if isNative {
														payload["approval_mode"] = currentApproval
													}
													p.dispatchSelfAction(payload, "已更新思考深度", snap.activeRealmID, false)
												})
											}
										}, popoverMenuOpts(pal))
									}
								})
							}
						})
					}

					// Engine trust pill + explanation hint
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
						if isNative {
							trust := resolveSelfChannelTrust(act.AgentID, agentKindLower, act.AgentModel, selfData.ChannelTags)
							bTxt, isGold := selfTrustBadgeInfo(trust)
							tone := nsPillDefault
							if isGold {
								tone = nsPillGold
							}
							nsPill(ns, "主脑："+bTxt, tone, false)
							sessState := "首次思考时建立"
							if act.NativeSessionActive {
								sessState = "已建立持久上下文"
							}
							ui.Textf("原生私有会话（%s）· %s 不进入日常会话列表。", sessState, approvalOpt.hint).
								Style(mygostyle.FontSize(12), mygostyle.LineHeight(1.5), mygostyle.TextColor(ns.inkMuted))
						} else {
							ui.Text("默认使用仅可处理敏感资料的 HTTP 模型通道；也可随时切换为已接入的 Codex / Antigravity / Hermes 原生 Agent。").
								Style(mygostyle.FontSize(12), mygostyle.LineHeight(1.5), mygostyle.TextColor(ns.inkMuted))
						}
					})

					// L1 / L2 / L3 Delegation Routes + Channel Security Tags (when native engine)
					if isNative && len(selfData.AvailableAgents) > 0 {
						p.renderDelegationRoutesBlock(pal, ns, snap, busy)
					}
				})
		}

		// 3-Column Metrics Strip
		if act.DailyLimit > 0 {
			budget := act.DailyTokenBudget
			if budget <= 0 {
				budget = 100_000_000
			}
			m1Lbl, m1Val := "每日轮次", fmt.Sprintf("%d / %d", act.Used, act.DailyLimit)
			m2Lbl, m2Val := "今日心绪", fmt.Sprintf("%d 次", act.Moods)
			if isNative {
				m1Lbl = "今日 Token"
				m1Val = fmt.Sprintf("%s / %s", formatSelfTokenCount(act.TokensUsed), formatSelfTokenCount(budget))
				m2Lbl = "今日轮次"
				m2Val = fmt.Sprintf("%d / %d", act.Used, max(act.DailyLimit, 60))
			}

			ui.Row().
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(12, 0), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.BorderWidth(1, 0, 1, 0)).
				Children(func() {
					renderCell := func(label, val string, leftBorder bool) {
						colAttrs := []mygostyle.Attr{mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(4)}
						if leftBorder {
							colAttrs = append(colAttrs, mygostyle.Padding(0, 0, 0, 14), mygostyle.BorderWidth(0, 0, 0, 1), mygostyle.BorderColor(ns.hairlineSoft))
						}
						ui.Column().Style(colAttrs...).Children(func() {
							ui.Text(label).Style(mygostyle.FontSize(11), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
							ui.Text(val).Style(mygostyle.Font("monospace"), mygostyle.FontSize(15), mygostyle.FontWeight(640), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
						})
					}
					renderCell(m1Lbl, m1Val, false)
					renderCell(m2Lbl, m2Val, true)
					renderCell("静默时段", "22:00–08:00", true)
				})

			statusLine := fmt.Sprintf("今日已用 %d/%d 轮 · 心绪 %d 次", act.Used, act.DailyLimit, act.Moods)
			if isNative {
				statusLine = fmt.Sprintf("今日已用 %s / %s Token · %d 轮", formatSelfTokenCount(act.TokensUsed), formatSelfTokenCount(budget), act.Used)
			}
			if act.LastRun > 0 {
				statusLine += fmt.Sprintf(" · 上次%s %s", act.Trigger, formatSelfDateTime(act.LastRun))
			}
			if act.Status != "" {
				statusLine += " · " + act.Status
			}
			ui.Text(statusLine).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft), mygostyle.LineHeight(1.45))
		}

		// Daily Token Budget selector (when native)
		if isNative {
			curBudget := act.DailyTokenBudget
			if curBudget <= 0 {
				curBudget = 100_000_000
			}
			curLabel := formatSelfTokenCount(curBudget) + " / 天"
			for _, bo := range selfTokenBudgetOptions {
				if bo.value == curBudget {
					curLabel = bo.label
					break
				}
			}
			ui.Column().Style(mygostyle.Width(300), mygostyle.Gap(5)).Children(func() {
				ui.Text("每日 Token 预算上限（含派发子会话）").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
				bBtn := nsSelectBtn(ns, "ns-budget-select", "每日 Token 预算上限", curLabel, busy)
				if !busy {
					bBtn.PopoverMenuButton(func(m *ui.Menu) {
						for _, bo := range selfTokenBudgetOptions {
							bo := bo
							m.Item(bo.label).Radio(curBudget == bo.value).OnClick(func() {
								p.dispatchSelfAction(map[string]any{
									"action":             "set_budget",
									"revision":           selfData.Revision,
									"daily_token_budget": bo.value,
								}, "已更新每日 Token 预算上限", snap.activeRealmID, false)
							})
						}
					}, popoverMenuOpts(pal))
				}
			})
		}

		// Delegated sub-sessions list
		if len(act.DelegatedSessions) > 0 {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
				ui.Textf("分身近期派发的子会话（%d）", len(act.DelegatedSessions)).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
				for _, ds := range act.DelegatedSessions {
					ds := ds
					ui.Row().Key("ns-ds-"+ds.Key).
						Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(5, 0, 5, 12), mygostyle.BorderColor(ns.hairline), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderWidth(0, 0, 0, 1)).
						Children(func() {
							ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
								ui.Text(ds.Title).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
								meta := ds.Status
								if ds.Tokens > 0 {
									meta += " · " + formatSelfTokenCount(ds.Tokens) + " Token"
								}
								ui.Text(meta).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
							})
							if p.cb.OnOpenSession != nil && ds.AgentID != "" && ds.SessionID != "" {
								openLink := nsGoldLink(ns, "ns-ds-open-"+ds.Key, "打开会话", true, 11.5)
								openLink.OnClick(func() {
									p.cb.OnOpenSession(ds.AgentID, ds.SessionID)
								})
							} else {
								ui.Text(ds.Key).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
							}
						})
				}
			})
		}

		// Enable / Disable Autonomous Thinking
		if act.Enabled {
			disBtn := nsButton(ns, "ns-self-disable", "", "关闭自主思考", nsBtnNeutral, true, busy)
			disBtn.OnClick(func() {
				if busy {
					return
				}
				p.dispatchSelfAction(map[string]any{"action": "disable", "revision": selfData.Revision}, "已关闭自主思考", snap.activeRealmID, false)
			})
		} else if !selfData.Paused && !dirty {
			if selfData.Preview != "" {
				limitChoices := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}
				if isNative {
					limitChoices = []string{"10", "24", "60"}
					if p.selfDailyLimitBuf != "10" && p.selfDailyLimitBuf != "24" && p.selfDailyLimitBuf != "60" {
						p.selfDailyLimitBuf = "24"
					}
				} else if p.selfDailyLimitBuf == "" {
					p.selfDailyLimitBuf = "6"
				}
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10)).Children(func() {
					ui.Column().Style(mygostyle.Width(220), mygostyle.Gap(5)).Children(func() {
						ui.Text("每日后台轮次上限").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
						limBtn := nsSelectBtn(ns, "ns-daily-limit-select", "每日后台轮次上限", p.selfDailyLimitBuf+" 轮 / 天", busy)
						if !busy {
							limBtn.PopoverMenuButton(func(m *ui.Menu) {
								for _, v := range limitChoices {
									v := v
									m.Item(v + " 轮 / 天").Radio(p.selfDailyLimitBuf == v).OnClick(func() {
										p.selfDailyLimitBuf = v
										p.bump()
									})
								}
							}, popoverMenuOpts(pal))
						}
					})
					hintTxt := fmt.Sprintf("将使用 %s 在 08:00–23:00 按所选权限自主思考，每次模型请求占一轮，输出长度由模型服务决定。", selfData.Model)
					if isNative {
						hintTxt = fmt.Sprintf("将使用 %s 持续自主思考、统筹并执行你交办的任务；受每日 Token 预算（默认 1 亿）约束，交办的立即任务随时响应。", selfData.Model)
					}
					ui.Text(hintTxt).Style(mygostyle.FontSize(12), mygostyle.LineHeight(1.5), mygostyle.TextColor(ns.inkMuted))
					enBtn := nsButton(ns, "ns-self-enable", "", "开启自主思考", nsBtnPrimary, false, busy)
					enBtn.OnClick(func() {
						if busy {
							return
						}
						lim, _ := strconv.Atoi(p.selfDailyLimitBuf)
						if lim <= 0 {
							lim = 6
						}
						payload := map[string]any{
							"action":      "enable",
							"revision":    selfData.Revision,
							"preview":     selfData.Preview,
							"daily_limit": lim,
							"unmetered":   true,
						}
						if isNative {
							b := act.DailyTokenBudget
							if b <= 0 {
								b = 100_000_000
							}
							payload["daily_token_budget"] = b
						}
						p.dispatchSelfAction(payload, "已开启自主思考", snap.activeRealmID, false)
					})
				})
			} else {
				ui.Text("请先选择可用的思考引擎与模型（HTTP 渠道需标记为可处理敏感资料）。").Style(mygostyle.FontSize(12.5), mygostyle.TextColor(ns.inkMuted))
			}
		}

		// Messaging + Quiet 24h switch
		if act.Enabled {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6)).Children(func() {
				msgDisabled := busy || (selfData.Paused && !act.Messaging)
				nsSwitchRow(ns, "ns-msg-toggle", "允许识海主动给我发站内消息", "仅本人可见，每天最多两条，22:00 至 08:00 静默。", act.Messaging, msgDisabled, true, func(next bool) {
					action := "mute_messages"
					msg := "已关闭识海主动消息"
					if next {
						action = "allow_messages"
						msg = "已允许识海主动发站内消息"
					}
					p.dispatchSelfAction(map[string]any{"action": action, "revision": selfData.Revision}, msg, snap.activeRealmID, false)
				})
				if act.Messaging {
					if act.QuietUntil > 0 {
						uq := nsButton(ns, "ns-unquiet", "", "结束免打扰", nsBtnNeutral, true, busy)
						uq.OnClick(func() {
							if busy {
								return
							}
							p.dispatchSelfAction(map[string]any{"action": "unquiet", "revision": selfData.Revision}, "已结束免打扰", snap.activeRealmID, false)
						})
					} else {
						q := nsButton(ns, "ns-quiet", "", "免打扰 24 小时，继续思考", nsBtnNeutral, true, busy)
						q.OnClick(func() {
							if busy {
								return
							}
							p.dispatchSelfAction(map[string]any{"action": "quiet", "revision": selfData.Revision}, "已开启 24 小时免打扰", snap.activeRealmID, false)
						})
					}
				}
			})
		}

		// Sleep consolidation / REM Dream / Travel toggles + sleep_now / undo / history
		if selfData.Generation > 0 && act.Sleep != nil {
			sl := act.Sleep
			ui.Column().
				Style(mygostyle.Width(mygostyle.Fill), mygostyle.Margin(6, 0, 0, 0), mygostyle.Padding(12, 0, 0, 0), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.Gap(8), mygostyle.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					sleepTitle := fmt.Sprintf("夜间睡眠整合记忆（%02d:00–%02d:00）", sl.StartHour, sl.EndHour)
					nsSwitchRow(ns, "ns-sleep-toggle", sleepTitle, "夜间仅做去重、新旧合并与过时流水精简，不新增记忆、不占白天轮次、不发打扰消息；所有合并均软归档，支持一键撤销。", sl.Enabled, busy || selfData.Paused, false, func(next bool) {
						p.dispatchSelfAction(map[string]any{
							"action":        "sleep_config",
							"revision":      selfData.Revision,
							"sleep_enabled": next,
						}, "已更新夜间睡眠整合设置", snap.activeRealmID, false)
					})

					nsSwitchRow(ns, "ns-dream-toggle", "夜间 REM 做梦并绘制梦境画面", "夜间整理完记忆后编织隐喻短梦并生成脱敏画作，满 7 场自然淡忘；画卷在「梦境与游历」中查看。", sl.DreamEnabled, busy || selfData.Paused, true, func(next bool) {
						p.dispatchSelfAction(map[string]any{
							"action":        "sleep_config",
							"revision":      selfData.Revision,
							"dream_enabled": next,
						}, "已更新夜间做梦设置", snap.activeRealmID, false)
					})

					if act.Travel != nil {
						nsSwitchRow(ns, "ns-travel-toggle", "空闲时偶尔自己出门旅游（胶片明信片）", "每 2–3 天趁你空闲时自己溜去逛逛并凑当地热闹，寄回 35mm 胶片明信片；在「梦境与游历」翻看明信片册。", act.Travel.Enabled, busy || selfData.Paused, true, func(next bool) {
							p.dispatchSelfAction(map[string]any{
								"action":         "travel_config",
								"revision":       selfData.Revision,
								"travel_enabled": next,
							}, "已更新自主游历设置", snap.activeRealmID, false)
						})
					}

					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(6, 0, 0, 0), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
						stTxt := sl.Status
						if sl.Running {
							if stTxt == "" {
								stTxt = "正在睡眠整理与入梦..."
							}
						} else {
							if stTxt == "" {
								stTxt = "等待夜间窗口自动梳理"
							}
							if sl.LastAt > 0 {
								stTxt += " · 上次 " + formatSelfDateTime(sl.LastAt)
							}
						}
						ui.Text(stTxt).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft), mygostyle.Grow(1), mygostyle.MinWidth(0))
						if sl.CanUndoID != "" && !sl.Running {
							undoBtn := nsButton(ns, "ns-sleep-undo", "", "撤销上次整理", nsBtnGhost, true, busy || selfData.Paused)
							undoBtn.OnClick(func() {
								if busy || selfData.Paused {
									return
								}
								p.dispatchSelfAction(map[string]any{
									"action":   "sleep_undo",
									"revision": selfData.Revision,
									"sleep_id": sl.CanUndoID,
								}, "已撤销上次睡眠整理", snap.activeRealmID, false)
							})
						}
						napLbl := "立即小睡整理"
						if sl.Running {
							napLbl = "整理中..."
						}
						canNap := !(busy || selfData.Paused || act.Running || sl.Running)
						napBtn := nsButton(ns, "ns-sleep-now", "", napLbl, nsBtnNeutral, true, !canNap)
						napBtn.OnClick(func() {
							if !canNap {
								return
							}
							p.dispatchSelfAction(map[string]any{
								"action":   "sleep_now",
								"revision": selfData.Revision,
							}, "已启动小睡整理", snap.activeRealmID, false)
						})
					})

					if len(sl.History) > 0 {
						p.renderDisclosure(ns, "ns-sleep-history", fmt.Sprintf("最近睡眠整理记录 · %d 次", len(sl.History)), p.selfSleepHistoryOpen, func(next bool) {
							p.selfSleepHistoryOpen = next
							p.bump()
						}, func() {
							for _, run := range sl.History {
								trig := "手动小睡"
								if run.Trigger == "auto" {
									trig = "夜间睡眠"
								}
								head := fmt.Sprintf("%s · %s", run.Day, trig)
								if run.Undone {
									head += "（已撤销）"
								}
								ui.Column().
									Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 4, 12), mygostyle.BorderColor(ns.hairline), mygostyle.Gap(3), mygostyle.BorderWidth(0, 0, 0, 1)).
									Children(func() {
										ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Baseline), mygostyle.Wrap(true)).Children(func() {
											ui.Text(head).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
											ui.Box().Style(mygostyle.Grow(1))
											ui.Text(run.Summary).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(ns.inkSoft))
										})
										for _, ch := range run.Changes {
											kindLbl := "流水精简"
											switch ch.Kind {
											case "merge_principles":
												kindLbl = "原则合并"
											case "merge_knowledge":
												kindLbl = "知识整合"
											case "merge_memories":
												kindLbl = "记忆合并"
											}
											line := fmt.Sprintf("· [%s]", kindLbl)
											if ch.KeepTitle != "" {
												line += fmt.Sprintf(" 保留「%s」，收拢 %d 条", ch.KeepTitle, len(ch.AbsorbedIDs))
											} else {
												line += fmt.Sprintf(" 归档 %d 条", len(ch.AbsorbedIDs))
											}
											if ch.Reason != "" {
												line += " — " + ch.Reason
											}
											ui.Text(line).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.LineHeight(1.5), mygostyle.TextColor(ns.inkMuted))
										}
									})
							}
						})
					}
				})
		}
	})
}

func (p *Page) renderDelegationRoutesBlock(pal theme.Palette, ns nsPalette, snap pageSnapshot, busy bool) {
	selfData := snap.selfState
	act := selfData.Activity
	if act == nil {
		return
	}

	saveRoute := func(tier string, nextRow api.NoosphereSelfDelegationRoute) {
		var nextList []api.NoosphereSelfDelegationRoute
		for _, r := range act.DelegationRoutes {
			if r.Tier != tier {
				nextList = append(nextList, r)
			}
		}
		if nextRow.AgentID != "" {
			nextList = append(nextList, nextRow)
		}
		p.dispatchSelfAction(map[string]any{
			"action":            "set_routes",
			"revision":          selfData.Revision,
			"delegation_routes": nextList,
		}, "已更新外派路由梯度", snap.activeRealmID, false)
	}

	ui.Column().Key("ns-delegation-routes").
		Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(12, 0, 0, 0), mygostyle.BorderColor(ns.hairline), mygostyle.Gap(10), mygostyle.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2)).Children(func() {
				ui.Text("外派 Agent 与模型梯度（按敏感度与难度智能路由）").Style(mygostyle.FontSize(12), mygostyle.FontWeight(620), mygostyle.TextColor(ns.ink))
				ui.Text("自动写入分身工作台 AGENTS.md 与实时态势；主脑处理隐私与统筹，复杂开发按梯度脱敏外派。").
					Style(mygostyle.FontSize(11.5), mygostyle.LineHeight(1.5), mygostyle.TextColor(ns.inkMuted))
			})

			for _, tm := range selfDelegationTiers {
				tm := tm
				var cur api.NoosphereSelfDelegationRoute
				for _, r := range act.DelegationRoutes {
					if r.Tier == tm.tier {
						cur = r
						break
					}
				}
				var agMeta *api.NoosphereSelfAgentOption
				for i := range selfData.AvailableAgents {
					if selfData.AvailableAgents[i].ID == cur.AgentID {
						agMeta = &selfData.AvailableAgents[i]
						break
					}
				}
				isAgy := agMeta != nil && strings.ToLower(agMeta.Kind) == "antigravity"
				purpose := cur.Purpose
				if purpose == "" {
					purpose = tm.defaultPurpose
				}

				ui.Column().Key("ns-tier-"+tm.tier).
					Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 0, 8, 12), mygostyle.BorderColor(ns.hairline), mygostyle.Gap(8), mygostyle.BorderWidth(0, 0, 0, 1)).
					Children(func() {
						ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
							ui.Text(tm.label).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(620), mygostyle.TextColor(ns.ink))
							ui.Box().Style(mygostyle.Grow(1))
							if cur.AgentID != "" {
								agKind := ""
								if agMeta != nil {
									agKind = agMeta.Kind
								}
								tr := resolveSelfChannelTrust(cur.AgentID, agKind, cur.Model, selfData.ChannelTags)
								bTxt, isGold := selfTrustBadgeInfo(tr)
								tone := nsPillDefault
								if isGold {
									tone = nsPillGold
								}
								nsPill(ns, bTxt, tone, false)
							} else {
								ui.Text("未指定（按需自由选择）").Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(ns.inkSoft))
							}
						})

						ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
							// Agent selector
							agLabel := "不指定 Agent"
							if cur.AgentID != "" {
								if agMeta != nil {
									agLabel = fmt.Sprintf("%s (%s)", agMeta.Name, agMeta.Kind)
								} else {
									agLabel = cur.AgentID
								}
							}
							agSel := nsSelectBtn(ns, "ns-tier-ag-"+tm.tier, tm.label+" Agent", agLabel, busy)
							agSel.Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
							if !busy {
								agSel.PopoverMenuButton(func(m *ui.Menu) {
									m.Item("不指定 Agent").Radio(cur.AgentID == "").OnClick(func() {
										saveRoute(tm.tier, api.NoosphereSelfDelegationRoute{Tier: tm.tier, Label: tm.label, Purpose: purpose})
									})
									for _, a := range selfData.AvailableAgents {
										a := a
										masked := resolveSelfChannelTrust(a.ID, a.Kind, "", selfData.ChannelTags) == "masked_gateway"
										optLbl := fmt.Sprintf("%s (%s", a.Name, a.Kind)
										if masked {
											optLbl += " · 脱敏"
										}
										optLbl += ")"
										m.Item(optLbl).Radio(cur.AgentID == a.ID).OnClick(func() {
											saveRoute(tm.tier, api.NoosphereSelfDelegationRoute{
												Tier:    tm.tier,
												Label:   tm.label,
												AgentID: a.ID,
												Purpose: purpose,
											})
										})
									}
								}, popoverMenuOpts(pal))
							}

							// Model selector
							if cur.AgentID != "" {
								mItems := snap.selfAgentModels[cur.AgentID]
								mLabel := "沿用 Agent 默认模型"
								if snap.selfAgentModelsLoading[cur.AgentID] {
									mLabel = "读取模型中…"
								} else if cur.Model != "" {
									mLabel = cur.Model
									for _, mc := range mItems {
										if mc.Model == cur.Model && mc.Provider == cur.Provider && mc.Label != "" {
											mLabel = mc.Label
											break
										}
									}
								}
								mSel := nsSelectBtn(ns, "ns-tier-mdl-"+tm.tier, tm.label+" 模型", mLabel, busy)
								mSel.Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
								if !busy {
									mSel.PopoverMenuButton(func(m *ui.Menu) {
										m.Item("沿用 Agent 默认模型").Radio(cur.Model == "").OnClick(func() {
											next := cur
											next.Tier, next.Label, next.Provider, next.Model, next.Purpose = tm.tier, tm.label, "", "", purpose
											saveRoute(tm.tier, next)
										})
										for _, mc := range mItems {
											mc := mc
											l := mc.Label
											if l == "" {
												l = mc.Model
											}
											m.Item(l).Radio(cur.Model == mc.Model && cur.Provider == mc.Provider).OnClick(func() {
												next := cur
												next.Tier, next.Label, next.Provider, next.Model, next.Purpose = tm.tier, tm.label, mc.Provider, mc.Model, purpose
												if isAgy {
													next.Effort = ""
												}
												saveRoute(tm.tier, next)
											})
										}
									}, popoverMenuOpts(pal))
								}
							}

							// Effort selector
							if cur.AgentID != "" && !isAgy {
								eLbl := selfAgentEffortOptions[0][1]
								for _, eo := range selfAgentEffortOptions {
									if eo[0] == cur.Effort {
										eLbl = eo[1]
										break
									}
								}
								eSel := nsSelectBtn(ns, "ns-tier-eff-"+tm.tier, tm.label+" 思考深度", eLbl, busy)
								eSel.Style(mygostyle.Width(120))
								if !busy {
									eSel.PopoverMenuButton(func(m *ui.Menu) {
										for _, eo := range selfAgentEffortOptions {
											eo := eo
											m.Item(eo[1]).Radio(cur.Effort == eo[0]).OnClick(func() {
												next := cur
												next.Tier, next.Label, next.Effort, next.Purpose = tm.tier, tm.label, eo[0], purpose
												saveRoute(tm.tier, next)
											})
										}
									}, popoverMenuOpts(pal))
								}
							}
						})

						ui.Text(purpose).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkMuted))
					})
			}

			// Channel security tags disclosure
			p.renderDisclosure(ns, "ns-channel-tags-disc", "通道安全标记：Agent 脱敏网关 & 自建模型（全局同步高敏护栏）", p.selfChannelTagsOpen, func(next bool) {
				p.selfChannelTagsOpen = next
				p.bump()
			}, func() {
				curMasked := map[string]bool{}
				var curHosted []string
				if selfData.ChannelTags != nil {
					for k, v := range selfData.ChannelTags.AgentMasked {
						curMasked[k] = v
					}
					curHosted = append(curHosted, selfData.ChannelTags.SelfHostedModels...)
				}

				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6)).Children(func() {
					ui.Text("标记走脱敏网关的 Agent（默认 Codex 走脱敏网关，可按需增删）").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Wrap(true)).Children(func() {
						for _, ag := range selfData.AvailableAgents {
							ag := ag
							checked := resolveSelfChannelTrust(ag.ID, ag.Kind, "", selfData.ChannelTags) == "masked_gateway"
							bStyle := nsBtnNeutral
							lbl := ag.Name
							if checked {
								bStyle = nsBtnActiveGold
								lbl = "✓ " + ag.Name
							}
							btn := nsButton(ns, "ns-mask-ag-"+ag.ID, "", lbl, bStyle, true, busy)
							btn.OnClick(func() {
								if busy {
									return
								}
								nextMap := make(map[string]bool, len(curMasked)+1)
								for k, v := range curMasked {
									nextMap[k] = v
								}
								nextMap[ag.ID] = !checked
								p.dispatchSelfAction(map[string]any{
									"action":             "set_channel_tags",
									"revision":           selfData.Revision,
									"agent_masked":       nextMap,
									"self_hosted_models": curHosted,
								}, "已更新通道脱敏标记", snap.activeRealmID, false)
							})
						}
					})
				})

				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6)).Children(func() {
					ui.Text("标记为自建模型（数据不出域，支持精确 ID 或通配符如 *local*）").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Wrap(true)).Children(func() {
						if len(curHosted) == 0 {
							ui.Text("暂未标记自建模型（例如添加 local/qwen-max）").Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(ns.inkSoft))
						} else {
							for _, pat := range curHosted {
								pat := pat
								rmBtn := nsButton(ns, "ns-rm-hosted-"+pat, "", pat+" ×", nsBtnActiveGold, true, busy)
								rmBtn.OnClick(func() {
									if busy {
										return
									}
									nextList := make([]string, 0, len(curHosted))
									for _, x := range curHosted {
										if x != pat {
											nextList = append(nextList, x)
										}
									}
									p.dispatchSelfAction(map[string]any{
										"action":             "set_channel_tags",
										"revision":           selfData.Revision,
										"agent_masked":       curMasked,
										"self_hosted_models": nextList,
									}, "已移除自建模型标记", snap.activeRealmID, false)
								})
							}
						}
					})

					addHosted := func(pat string) {
						pat = strings.TrimSpace(pat)
						if pat == "" || busy {
							return
						}
						for _, x := range curHosted {
							if x == pat {
								return
							}
						}
						nextList := append(append([]string(nil), curHosted...), pat)
						p.dispatchSelfAction(map[string]any{
							"action":             "set_channel_tags",
							"revision":           selfData.Revision,
							"agent_masked":       curMasked,
							"self_hosted_models": nextList,
						}, "已标记为自建模型", snap.activeRealmID, false)
					}

					hostedSig := p.textSig(sigSelfNewHostedModel)
					hasHosted := ui.NewMemo(func() bool {
						return strings.TrimSpace(hostedSig.Get()) != ""
					})

					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
						inp := nsInput(ns, "ns-new-hosted-model", hostedSig, "输入模型 ID 或通配符，如 local/qwen-max")
						inp.Style(mygostyle.Width(250), mygostyle.Height(30), mygostyle.FontSize(12))
						inp.OnSubmit(func() {
							v := p.textVal(sigSelfNewHostedModel)
							if strings.TrimSpace(v) == "" || busy {
								return
							}
							addHosted(v)
							p.selfNewHostedModelBuf = ""
							p.setTextVal(sigSelfNewHostedModel, "")
						})
						ui.Dynamic(func() {
							canAdd := !busy && hasHosted.Get()
							addBtn := nsButton(ns, "ns-add-hosted-btn", "", "标记为自建模型", nsBtnNeutral, true, !canAdd)
							addBtn.OnClick(func() {
								if !canAdd {
									return
								}
								addHosted(p.textVal(sigSelfNewHostedModel))
								p.selfNewHostedModelBuf = ""
								p.setTextVal(sigSelfNewHostedModel, "")
							})
						})
						if act.AgentModel != "" {
							already := false
							for _, x := range curHosted {
								if x == act.AgentModel {
									already = true
									break
								}
							}
							if !already {
								oneClick := nsButton(ns, "ns-mark-cur-hosted", "", fmt.Sprintf("一键标记当前模型 (%s)", act.AgentModel), nsBtnGhost, true, busy)
								oneClick.OnClick(func() {
									if !busy {
										addHosted(act.AgentModel)
									}
								})
							}
						}
					})
				})
			})
		})
}

func (p *Page) renderBoundariesScopeBlock(
	ns nsPalette,
	snap pageSnapshot,
	selected, selectedSenses []string,
	scopeEdited, onlySenses, dirty, busy bool,
) {
	selfData := snap.selfState
	act := selfData.Activity
	isNative := act != nil && strings.TrimSpace(act.AgentID) != ""

	sourceIDs := make([]string, 0, len(selfData.Sources))
	for id := range selfData.Sources {
		sourceIDs = append(sourceIDs, id)
	}
	sort.Strings(sourceIDs)

	selectedMap := make(map[string]bool, len(selected))
	for _, id := range selected {
		selectedMap[id] = true
	}
	senseMap := make(map[string]bool, len(selectedSenses))
	for _, s := range selectedSenses {
		senseMap[s] = true
	}

	ui.Column().Key("ns-sec-scope").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 8, 0), mygostyle.Gap(14)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Baseline), mygostyle.Gap(12)).Children(func() {
			ui.Row().Style(mygostyle.Gap(10), mygostyle.Align(mygostyle.Baseline)).Children(func() {
				ui.Text("02").Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.FontWeight(560), mygostyle.TextColor(ns.gold), mygostyle.SingleLine(true))
				ui.Text("共享域与感知边界").Style(mygostyle.FontSize(18), mygostyle.FontWeight(630), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
			})
			ui.Box().Style(mygostyle.Grow(1))
			ui.Textf("%d / 5 共享域", len(selected)).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
		})

		if len(sourceIDs) == 0 {
			ui.Text("暂无可带入的共享域：切换为原生 Agent 引擎或先创建共享域后即可勾选。").Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted))
		} else {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6)).Children(func() {
				ui.Row().Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
					ui.Text("允许带入的域（可选，最多 5 个）").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
					if isNative {
						agKind := ""
						if act != nil {
							agKind = act.AgentKind
						}
						badge := "原生主脑 · 全部域可选"
						if resolveSelfChannelTrust(act.AgentID, agKind, act.AgentModel, selfData.ChannelTags) == "self_hosted" {
							badge = "自建主脑 · 全部域可选"
						}
						nsPill(ns, badge, nsPillGold, false)
					}
				})
				ui.Text("仅读目标名称及近 14 天的决策、里程碑和承诺标题；密码与凭证规则仍强制拦截。").Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted))

				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 0, 0), mygostyle.Gap(8), mygostyle.Wrap(true)).Children(func() {
					for _, id := range sourceIDs {
						id := id
						label := selfData.Sources[id]
						checked := selectedMap[id]
						disabled := busy || (len(selected) >= 5 && !checked)
						bStyle := nsBtnNeutral
						if checked {
							bStyle = nsBtnPrimary
						}
						btn := nsButton(ns, "ns-scope-realm-"+id, "", label, bStyle, true, disabled)
						btn.OnClick(func() {
							if disabled {
								return
							}
							var next []string
							if checked {
								for _, x := range selected {
									if x != id {
										next = append(next, x)
									}
								}
							} else {
								next = append(append([]string(nil), selected...), id)
							}
							p.selfSelectedRealms = next
							p.selfSelectedRealmsDirty = true
							p.bump()
						})
					}
				})
			})
		}

		if selfData.Generation > 0 && (scopeEdited || selfData.Stale) {
			running := act != nil && act.Running
			lbl := "保存共享域与感知范围"
			if act != nil && act.Enabled {
				lbl = "保存范围并更新认识（需重新开启自主思考）"
			}
			saveBtn := nsButton(ns, "ns-scope-save", "", lbl, nsBtnPrimary, true, busy || running)
			saveBtn.OnClick(func() {
				if busy || running {
					return
				}
				p.dispatchSelfAction(map[string]any{
					"action":    "refresh",
					"revision":  selfData.Revision,
					"realm_ids": selected,
					"senses":    selectedSenses,
				}, "已保存共享域与感知范围", snap.activeRealmID, false)
			})
		}

		// Extra senses switches
		if len(selected) > 0 {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(6, 0, 0, 0), mygostyle.Gap(6)).Children(func() {
				ui.Text("额外感知（可选）").Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink))
				ui.Text("每域每种来源最多 3 项，不含聊天正文、转写与原始日志。").Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted))
				for idx, opt := range selfSenseOptions {
					val, lbl := opt[0], opt[1]
					checked := senseMap[val]
					nsSwitchRow(ns, "ns-sense-"+val, lbl, "", checked, busy, idx > 0, func(next bool) {
						var nextSenses []string
						if next {
							nextSenses = append(append([]string(nil), selectedSenses...), val)
						} else {
							for _, x := range selectedSenses {
								if x != val {
									nextSenses = append(nextSenses, x)
								}
							}
						}
						p.selfSelectedSenses = nextSenses
						p.selfSelectedSensesDirty = true
						p.bump()
					})
				}
			})
		}

		if onlySenses {
			updBtn := nsButton(ns, "ns-senses-update", "", "更新感知并预览", nsBtnPrimary, true, busy)
			updBtn.OnClick(func() {
				if busy {
					return
				}
				p.dispatchSelfAction(map[string]any{
					"action":    "set_senses",
					"revision":  selfData.Revision,
					"realm_ids": selfData.RealmIDs,
					"senses":    selectedSenses,
				}, "已更新额外感知设置", snap.activeRealmID, false)
			})
		}

		if act != nil && len(act.Senses) > 0 {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
				ui.Text("撤销感知将移除感知话题，保留已送达消息与书房成果。").Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted), mygostyle.Grow(1), mygostyle.MinWidth(0))
				revBtn := nsButton(ns, "ns-senses-revoke", "", "撤销全部额外感知", nsBtnNeutral, true, busy)
				revBtn.OnClick(func() {
					if busy {
						return
					}
					p.dispatchSelfAction(map[string]any{
						"action":   "set_senses",
						"revision": selfData.Revision,
						"senses":   []string{},
					}, "已撤销全部额外感知", snap.activeRealmID, false)
				})
			})
		}

		if selfData.Generation > 0 && !dirty && act != nil && len(act.Senses) > 0 {
			p.renderDisclosure(ns, "ns-senses-preview", fmt.Sprintf("本机感知预览 · %d 项", len(selfData.Signals)), p.selfSensesPreviewOpen, func(next bool) {
				p.selfSensesPreviewOpen = next
				p.bump()
			}, func() {
				if len(selfData.Signals) == 0 {
					ui.Text("暂无感知信号。").Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkSoft))
					return
				}
				for _, sig := range selfData.Signals {
					rName := selfData.Sources[sig.RealmID]
					if rName == "" {
						rName = sig.RealmID
					}
					ui.Textf("%s · %s：%s", rName, sig.Source, sig.Text).Style(mygostyle.FontSize(12.5), mygostyle.LineHeight(1.55), mygostyle.TextColor(ns.inkMuted))
				}
			})
		}
	})
}

func (p *Page) renderBoundariesLifecycleBlock(
	ns nsPalette,
	snap pageSnapshot,
	selected, selectedSenses []string,
	onlySenses, dirty, busy bool,
) {
	selfData := snap.selfState
	act := selfData.Activity

	ui.Column().Key("ns-sec-lifecycle").
		Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(22, 0, 8, 0), mygostyle.BorderColor(ns.hairline), mygostyle.Gap(14), mygostyle.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Baseline), mygostyle.Gap(12)).Children(func() {
				ui.Row().Style(mygostyle.Gap(10), mygostyle.Align(mygostyle.Baseline)).Children(func() {
					ui.Text("03").Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.FontWeight(560), mygostyle.TextColor(ns.gold), mygostyle.SingleLine(true))
					ui.Text("代次与重置").Style(mygostyle.FontSize(18), mygostyle.FontWeight(630), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
				})
				ui.Box().Style(mygostyle.Grow(1))
				ui.Text(selfStatusSummaryText(selfData)).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
			})

			hint := "所有认识与书房成果均保存在本机。"
			if act != nil && len(act.Topics) > 0 && !dirty {
				hint = "重新认识会停用自主思考并清除自主话题；仅需换会话请用「保留认识并轮换」。"
			}
			ui.Text(hint).Style(mygostyle.FontSize(12), mygostyle.LineHeight(1.5), mygostyle.TextColor(ns.inkMuted))

			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Wrap(true)).Children(func() {
				if selfData.Generation > 0 {
					pLbl := "暂停思考"
					pAct := "pause"
					pMsg := "已暂停分身思考"
					if selfData.Paused {
						pLbl = "恢复运行"
						pAct = "resume"
						pMsg = "已恢复分身运行"
					}
					pBtn := nsButton(ns, "ns-lifecycle-pause", "", pLbl, nsBtnNeutral, true, busy)
					pBtn.OnClick(func() {
						if busy {
							return
						}
						p.dispatchSelfAction(map[string]any{"action": pAct, "revision": selfData.Revision}, pMsg, snap.activeRealmID, false)
					})

					running := act != nil && act.Running
					rotBtn := nsButton(ns, "ns-lifecycle-rotate", "", "保留认识并轮换", nsBtnNeutral, true, busy || dirty || running)
					rotBtn.OnClick(func() {
						if busy || dirty || running {
							return
						}
						p.dispatchSelfAction(map[string]any{"action": "rotate", "revision": selfData.Revision}, "已保留认识并轮换会话", snap.activeRealmID, false)
					})
				}

				refLbl := "创建本机心室"
				refAct := "initialize"
				refStyle := nsBtnPrimary
				if selfData.Generation > 0 {
					refLbl = "重新认识"
					refAct = "refresh"
					refStyle = nsBtnNeutral
				}
				refBtn := nsButton(ns, "ns-lifecycle-refresh", "", refLbl, refStyle, true, busy || onlySenses)
				refBtn.OnClick(func() {
					if busy || onlySenses {
						return
					}
					payload := map[string]any{
						"action":    refAct,
						"revision":  selfData.Revision,
						"realm_ids": selected,
					}
					if len(selectedSenses) > 0 {
						payload["senses"] = selectedSenses
					}
					p.dispatchSelfAction(payload, "已更新心室代次", snap.activeRealmID, false)
				})
			})
		})
}

// --- SelfInbox Modal Overlay (1:1 SelfInbox.tsx SelfInboxWorkspace) ---

type selfInboxThread struct {
	topicID         string
	title           string
	realmID         string
	origin          string
	latest          api.NoosphereSelfMessage
	latestAssistant *api.NoosphereSelfMessage
	messages        []api.NoosphereSelfMessage
	unreadIDs       []string
}

func groupSelfInboxThreads(items []api.NoosphereSelfMessage) []selfInboxThread {
	byTopic := make(map[string][]api.NoosphereSelfMessage)
	for _, m := range items {
		k := m.TopicID
		if k == "" {
			k = m.ID
		}
		byTopic[k] = append(byTopic[k], m)
	}
	threads := make([]selfInboxThread, 0, len(byTopic))
	for topicID, grp := range byTopic {
		chron := append([]api.NoosphereSelfMessage(nil), grp...)
		sort.SliceStable(chron, func(i, j int) bool {
			if chron[i].CreatedAt != chron[j].CreatedAt {
				return chron[i].CreatedAt < chron[j].CreatedAt
			}
			return chron[i].Cursor < chron[j].Cursor
		})
		latest := chron[len(chron)-1]
		var latestAssist *api.NoosphereSelfMessage
		for i := len(chron) - 1; i >= 0; i-- {
			if chron[i].Role == "assistant" || chron[i].Role == "self" {
				cp := chron[i]
				latestAssist = &cp
				break
			}
		}
		origin := ""
		var unreadIDs []string
		for _, m := range chron {
			if origin == "" && m.Origin != "" {
				origin = m.Origin
			}
			if m.ReadAt == 0 {
				unreadIDs = append(unreadIDs, m.ID)
			}
		}
		title := latest.Title
		if title == "" && latestAssist != nil {
			title = latestAssist.Title
		}
		if title == "" {
			title = "未命名话题"
		}
		realmID := latest.RealmID
		if realmID == "" && latestAssist != nil {
			realmID = latestAssist.RealmID
		}
		threads = append(threads, selfInboxThread{
			topicID:         topicID,
			title:           title,
			realmID:         realmID,
			origin:          origin,
			latest:          latest,
			latestAssistant: latestAssist,
			messages:        chron,
			unreadIDs:       unreadIDs,
		})
	}
	sort.SliceStable(threads, func(i, j int) bool {
		if threads[i].latest.CreatedAt != threads[j].latest.CreatedAt {
			return threads[i].latest.CreatedAt > threads[j].latest.CreatedAt
		}
		return threads[i].latest.Cursor > threads[j].latest.Cursor
	})
	return threads
}

func (p *Page) openSelfInbox(topicID, title string) {
	p.selfInboxOpen = true
	p.selfInboxThreadID = topicID
	p.selfInboxThreadTitle = title
	p.selfInboxSelectedTopic = topicID
	p.selfInboxClearedAuto = false
	p.selfInboxPinnedReplyID = ""
	p.selfInboxReplyDraft = ""
	p.setTextVal(sigSelfInboxReplyDraft, "")
	p.selfInboxReplyCmdID = ""
	p.bump()
	p.loadSelfInboxMessages(0, topicID, false)
}

func (p *Page) loadSelfInboxMessages(before int64, topicID string, appendMore bool) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.selfMsgLoading = true
	p.selfMsgErr = ""
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.ListNoosphereSelfMessages(ctx, before, topicID)
		unread, uErr := p.client.GetNoosphereSelfUnread(ctx)
		p.mu.Lock()
		p.selfMsgLoading = false
		if err != nil {
			p.selfMsgErr = err.Error()
		} else {
			if appendMore {
				p.selfMessages = append(p.selfMessages, res.Items...)
			} else {
				p.selfMessages = res.Items
			}
			p.selfMsgRealms = res.Realms
			p.selfMsgRevision = res.Revision
			p.selfMsgMore = res.More
			p.selfMsgLoadedTopic = topicID
		}
		if uErr == nil {
			p.selfUnread = unread
		}
		p.mu.Unlock()
		p.notifyUI()
	}()
}

func (p *Page) markSelfMessageRead(id string) {
	if id == "" || !canFetchClient(p.client) {
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.MarkNoosphereSelfMessageRead(ctx, id); err != nil {
			p.mu.Lock()
			p.selfInboxErr = "标记已读失败: " + err.Error()
			p.mu.Unlock()
			p.notifyUI()
			return
		}
		p.mu.Lock()
		now := time.Now().Unix()
		for i := range p.selfMessages {
			if p.selfMessages[i].ID == id && p.selfMessages[i].ReadAt == 0 {
				p.selfMessages[i].ReadAt = now
				if p.selfUnread > 0 {
					p.selfUnread--
				}
			}
		}
		p.mu.Unlock()
		p.notifyUI()
	}()
}

func (p *Page) sendSelfInboxReply(cmdID, replyTo, text, topicID string) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.selfInboxSending = true
	p.selfInboxErr = ""
	p.mu.Unlock()
	p.localRev().Notify()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := p.client.ReplyNoosphereSelfMessage(ctx, cmdID, replyTo, text)
		p.mu.Lock()
		p.selfInboxSending = false
		if err != nil {
			p.selfInboxErr = err.Error()
		} else {
			p.clearSelfReply = true
		}
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("发送回复失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		if p.store != nil {
			p.store.PushToast("已发送回复", state.ToastSuccess, 2*time.Second)
		}
		p.loadSelfInboxMessages(0, topicID, false)
	}()
}

func (p *Page) renderSelfInboxModal(pal theme.Palette, ns nsPalette, snap pageSnapshot) {
	threads := groupSelfInboxThreads(snap.selfMessages)
	effectiveTopic := p.selfInboxSelectedTopic
	if effectiveTopic == "" && !p.selfInboxClearedAuto && len(threads) > 0 {
		effectiveTopic = threads[0].topicID
	}
	var activeThread *selfInboxThread
	for i := range threads {
		if threads[i].topicID == effectiveTopic {
			activeThread = &threads[i]
			break
		}
	}

	msgByID := make(map[string]api.NoosphereSelfMessage, len(snap.selfMessages))
	for _, m := range snap.selfMessages {
		msgByID[m.ID] = m
	}

	var replyTarget *api.NoosphereSelfMessage
	if activeThread != nil {
		if p.selfInboxPinnedReplyID != "" {
			for i := range activeThread.messages {
				m := activeThread.messages[i]
				if m.ID == p.selfInboxPinnedReplyID && (m.Role == "assistant" || m.Role == "self") {
					replyTarget = &m
					break
				}
			}
		}
		if replyTarget == nil {
			replyTarget = activeThread.latestAssistant
		}
	}

	realmNameOf := func(rid string) string {
		if rid == "" {
			return "全局"
		}
		if nm := snap.selfMsgRealms[rid]; nm != "" {
			return nm
		}
		if nm := snap.selfState.Sources[rid]; nm != "" {
			return nm
		}
		return rid
	}

	draftSig := p.textSig(sigSelfInboxReplyDraft)
	hasDraftMemo := ui.NewMemo(func() bool {
		return strings.TrimSpace(draftSig.Get()) != ""
	})
	tryCloseInbox := func() {
		if p.selfInboxThreadID != "" && strings.TrimSpace(p.textVal(sigSelfInboxReplyDraft)) != "" {
			return
		}
		p.selfInboxOpen = false
		p.bump()
	}

	unread := p.countUnreadSelf(snap)
	msgRev := snap.selfMsgRevision
	if msgRev == 0 {
		msgRev = snap.selfState.Revision
	}
	busy := snap.busyAction != "" || snap.selfInboxSending

	ui.Overlay(func() {
		backdrop := ui.Box().Key("ns-inbox-modal-backdrop").
			Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Top(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Padding(24)).
			Modal().
			Role(ui.RoleDialog).
			Label("识海消息").
			OverlayShortcut(0, ui.KeyEscape, tryCloseInbox).
			OverlayShortcut(0, ui.KeyBack, tryCloseInbox).
			OnClick(tryCloseInbox)

		backdrop.Children(func() {
			shell := ui.Column().Key("ns-inbox-modal-shell").
				Style(mygostyle.Width(1020), mygostyle.MaxWidth(1040), mygostyle.Height(680), mygostyle.Radius(6), mygostyle.Background(ns.canvas), mygostyle.BorderWidth(1), mygostyle.BorderColor(ns.hairline), mygostyle.Overflow(mygostyle.Clip)).
				OnClick(func() {}) // absorb clicks inside modal shell

			shell.Children(func() {
				// Modal Header
				ui.Row().
					Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(14, 22), mygostyle.Gap(10), mygostyle.BorderColor(ns.hairline), mygostyle.Align(mygostyle.Center), mygostyle.NoShrink(true), mygostyle.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Box().Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.Radius(4), mygostyle.Background(ns.goldSoft), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.NoShrink(true)).Children(func() {
							if ic := theme.Icon("chat"); ic != nil {
								ui.Icon(ic).Style(mygostyle.FontSize(15), mygostyle.TextColor(ns.goldInk))
							}
						})
						hdrTitle := "识海消息"
						if p.selfInboxThreadID != "" {
							hdrTitle = "接着聊 · " + p.selfInboxThreadTitle
						}
						ui.Text(hdrTitle).Style(mygostyle.FontSize(17), mygostyle.FontWeight(630), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true))
						if p.selfInboxThreadID == "" && unread > 0 {
							nsPill(ns, fmt.Sprintf("%d 条未读", unread), nsPillGold, true)
						}
						ui.Text("按话题连续对话 · 仅本人可见，回复沿原域上下文继续").Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
						ui.Dynamic(func() {
							if p.selfInboxThreadID == "" || !hasDraftMemo.Get() {
								closeBtn := nsButton(ns, "ns-inbox-close", "x", "", nsBtnNeutral, true, false)
								closeBtn.Label("关闭识海消息")
								closeBtn.OnClick(func() {
									p.selfInboxOpen = false
									p.bump()
								})
							}
						})
					})

				// Error or Loading
				if snap.selfMsgErr != "" {
					ui.Column().Style(mygostyle.Grow(1), mygostyle.Padding(24), mygostyle.Gap(12)).Children(func() {
						retryBtn := nsButton(ns, "ns-inbox-retry", "", "消息读取失败，重试", nsBtnNeutral, false, false)
						retryBtn.OnClick(func() {
							p.loadSelfInboxMessages(0, p.selfInboxThreadID, false)
						})
					})
					return
				}

				// 2-Pane Split: Left Thread List (300px) | Right Chat Detail
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Align(mygostyle.Stretch)).Children(func() {
					// Left thread list
					ui.Column().Key("ns-inbox-list-pane").
						Style(mygostyle.Width(300), mygostyle.Height(mygostyle.Fill), mygostyle.BorderColor(ns.hairline), mygostyle.NoShrink(true), mygostyle.BorderWidth(0, 1, 0, 0)).
						Children(func() {
							ui.ScrollView().Key("ns-inbox-list-scroll").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
								ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 12), mygostyle.Gap(4)).Children(func() {
									if len(threads) == 0 {
										msg := "还没有消息。可在边界设置里允许识海主动联系你。"
										if snap.selfMsgLoading {
											msg = "正在读取消息…"
										}
										ui.Text(msg).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(ns.inkSoft), mygostyle.LineHeight(1.55))
									}
									for _, th := range threads {
										th := th
										active := effectiveTopic == th.topicID
										hasUnread := len(th.unreadIDs) > 0
										scope := realmNameOf(th.realmID)
										author := "识海"
										if th.latest.Role == "user" || th.latest.Role == "owner" {
											author = "我"
										} else if th.latest.Role == "receipt" {
											author = "投递"
										}

										itemAttrs := []mygostyle.Attr{
											mygostyle.Width(mygostyle.Fill),
											mygostyle.Padding(10, 12),
											mygostyle.Radius(4),
											mygostyle.BorderColor(ns.hairlineSoft),
											mygostyle.BorderWidth(0, 0, 1, 2),
										}
										if active {
											itemAttrs = append(itemAttrs, mygostyle.Background(ns.subtle))
										} else if !snap.selfInboxSending {
											itemAttrs = append(itemAttrs, mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Hover(mygostyle.Background(ns.subtle)))
										}
										itemBtn := ui.ButtonBase().Key("ns-inbox-th-" + th.topicID).
											Style(itemAttrs...).
											Role(ui.RoleButton).
											Label(th.title)
										itemBtn.Children(func() {
											if active {
												ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Top(0), mygostyle.Bottom(0), mygostyle.Width(2), mygostyle.Background(ns.gold))
											}
											ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(5)).Children(func() {
												ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(5), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
													if hasUnread {
														ui.Box().Style(mygostyle.Width(6), mygostyle.Height(6), mygostyle.Radius(3), mygostyle.Background(ns.gold), mygostyle.NoShrink(true))
														nsPill(ns, fmt.Sprintf("%d 未读", len(th.unreadIDs)), nsPillGold, true)
													}
													tone := nsPillDefault
													if th.realmID != "" {
														tone = nsPillCobalt
													}
													nsPill(ns, scope, tone, false)
													if len(th.messages) > 1 {
														nsPill(ns, fmt.Sprintf("%d 条", len(th.messages)), nsPillDefault, true)
													}
												})
												ui.Text(th.title).Style(mygostyle.FontSize(13.5), mygostyle.FontWeight(600), mygostyle.TextColor(ns.ink), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
												preview := fmt.Sprintf("%s：%s", author, th.latest.Body)
												if hasUnread && !active {
													if th.origin != "" {
														preview = "缘起：" + th.origin + " · 点击展开对话"
													} else {
														preview = "点击展开对话"
													}
												}
												ui.Text(truncateRunes(preview, 72)).Style(mygostyle.FontSize(12), mygostyle.LineHeight(1.45), mygostyle.TextColor(ns.inkMuted))
												ui.Text(formatSelfDateTime(th.latest.CreatedAt)).Style(mygostyle.Font("monospace"), mygostyle.FontSize(10.5), mygostyle.TextColor(ns.inkSoft), mygostyle.SingleLine(true))
											})
										})
										itemBtn.OnClick(func() {
											if strings.TrimSpace(p.textVal(sigSelfInboxReplyDraft)) != "" || snap.selfInboxSending {
												return
											}
											if active {
												p.selfInboxSelectedTopic = ""
												p.selfInboxClearedAuto = true
											} else {
												p.selfInboxSelectedTopic = th.topicID
												p.selfInboxClearedAuto = false
												p.selfInboxPinnedReplyID = ""
												for _, uid := range th.unreadIDs {
													p.markSelfMessageRead(uid)
												}
											}
											p.bump()
										})
									}

									if snap.selfMsgMore && len(snap.selfMessages) > 0 {
										lastCursor := snap.selfMessages[len(snap.selfMessages)-1].Cursor
										moreLbl := "查看更早的对话"
										if snap.selfMsgLoading {
											moreLbl = "加载中…"
										}
										moreBtn := nsButton(ns, "ns-inbox-more", "", moreLbl, nsBtnNeutral, true, snap.selfMsgLoading)
										moreBtn.Style(mygostyle.Width(mygostyle.Fill))
										moreBtn.OnClick(func() {
											if !snap.selfMsgLoading {
												p.loadSelfInboxMessages(lastCursor, p.selfInboxThreadID, true)
											}
										})
									}
								})
							})
						})

					// Right detail pane
					ui.Column().Key("ns-inbox-detail-pane").
						Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(mygostyle.Fill)).
						Children(func() {
							if activeThread == nil {
								ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Gap(10), mygostyle.Padding(24)).Children(func() {
									if ic := theme.Icon("chat"); ic != nil {
										ui.Icon(ic).Style(mygostyle.FontSize(26), mygostyle.TextColor(ns.inkSoft))
									}
									emptyHint := "还没有消息。可在「边界设置」里允许识海主动联系你。"
									if len(threads) > 0 {
										emptyHint = "选择左侧任意一个话题，查看完整往来并继续对话。"
									}
									ui.Text(emptyHint).Style(mygostyle.FontSize(13), mygostyle.TextColor(ns.inkMuted))
								})
								return
							}

							activeScope := realmNameOf(activeThread.realmID)

							// Thread Header + TopicFeedback
							ui.Column().
								Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(14, 24), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.Gap(10), mygostyle.NoShrink(true), mygostyle.BorderWidth(0, 0, 1, 0)).
								Children(func() {
									ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
										ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(4)).Children(func() {
											ui.Text(activeThread.title).Style(mygostyle.FontSize(16), mygostyle.FontWeight(630), mygostyle.TextColor(ns.ink))
											ui.Row().Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).Children(func() {
												nsPill(ns, activeScope, nsPillCobalt, false)
												if activeThread.origin != "" {
													ui.Text("缘起："+activeThread.origin).Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted))
												}
												ui.Textf("%d 条消息", len(activeThread.messages)).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(ns.inkSoft))
											})
										})
										ui.Dynamic(func() {
											if !hasDraftMemo.Get() {
												snz := nsButton(ns, "ns-inbox-snooze", "", "稍后再想", nsBtnNeutral, true, busy)
												snz.OnClick(func() {
													if busy {
														return
													}
													p.dispatchSelfAction(map[string]any{
														"action":   "snooze",
														"topic_id": activeThread.topicID,
														"hours":    24,
														"revision": msgRev,
													}, "已搁置一天", snap.activeRealmID, false)
												})
												rel := nsButton(ns, "ns-inbox-release", "", "放下话题", nsBtnGhost, true, busy)
												rel.OnClick(func() {
													if busy {
														return
													}
													p.dispatchSelfAction(map[string]any{
														"action":   "release",
														"topic_id": activeThread.topicID,
														"revision": msgRev,
													}, "已放下话题", snap.activeRealmID, false)
												})
											}
										})
									})
									if replyTarget != nil {
										ui.Dynamic(func() {
											if !hasDraftMemo.Get() {
												fbTopic := api.NoosphereSelfTopic{
													ID:        activeThread.topicID,
													Title:     activeThread.title,
													RealmID:   activeThread.realmID,
													Follow:    replyTarget.Follow,
													AsideOnly: replyTarget.AsideOnly,
												}
												if replyTarget.HasCorrection {
													fbTopic.Correction = "1"
												}
												p.renderTopicFeedback(ns, "inbox-"+replyTarget.ID, fbTopic, replyTarget.ID, msgRev, busy, snap.activeRealmID)
											}
										})
									}
								})

							// Message Stream
							ui.ScrollView().Key("ns-inbox-chat-stream").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
								ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(18, 24), mygostyle.Gap(16)).Children(func() {
									for i, m := range activeThread.messages {
										m := m
										var prevID string
										if i > 0 {
											prevID = activeThread.messages[i-1].ID
										}
										ts := formatSelfDateTime(m.CreatedAt)

										if m.Role == "receipt" {
											ui.Row().Key("ns-msg-"+m.ID).
												Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 12), mygostyle.Radius(4), mygostyle.Background(ns.subtle), mygostyle.BorderWidth(1), mygostyle.BorderColor(ns.hairline), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Wrap(true)).
												Children(func() {
													nsPill(ns, "投递状态", nsPillDefault, false)
													ui.Text(m.Body).Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted))
													ui.Text(ts).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(ns.inkSoft))
												})
											continue
										}

										isUser := m.Role == "user" || m.Role == "owner"
										isTargeted := !isUser && replyTarget != nil && replyTarget.ID == m.ID && p.selfInboxPinnedReplyID != ""
										align := mygostyle.Start
										if isUser {
											align = mygostyle.End
										}
										ui.Column().Key("ns-msg-"+m.ID).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(align), mygostyle.Gap(5)).Children(func() {
											ui.Row().Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
												author := "识海"
												if isUser {
													author = "我"
												}
												ui.Text(author).Style(mygostyle.FontSize(12), mygostyle.FontWeight(620), mygostyle.TextColor(ns.ink))
												if m.ReadAt == 0 {
													nsPill(ns, "未读", nsPillGold, false)
												}
												ui.Text(ts).Style(mygostyle.Font("monospace"), mygostyle.FontSize(11), mygostyle.TextColor(ns.inkSoft))
											})

											bubbleAttrs := []mygostyle.Attr{mygostyle.Gap(8)}
											if isUser {
												bubbleAttrs = append(bubbleAttrs,
													mygostyle.MaxWidth(560),
													mygostyle.Padding(11, 15),
													mygostyle.Radius(4),
													mygostyle.Background(ns.subtle),
													mygostyle.BorderWidth(1),
													mygostyle.BorderColor(ns.hairline),
												)
											} else {
												bubbleAttrs = append(bubbleAttrs, mygostyle.Width(mygostyle.Fill))
												if isTargeted {
													bubbleAttrs = append(bubbleAttrs,
														mygostyle.Padding(4, 0, 4, 14),
														mygostyle.BorderWidth(0, 0, 0, 2),
														mygostyle.BorderColor(ns.gold),
													)
												}
											}
											bubble := ui.Column().Style(bubbleAttrs...)
											bubble.Children(func() {
												if m.ReplyTo != "" && m.ReplyTo != prevID {
													if quoted, ok := msgByID[m.ReplyTo]; ok {
														ui.Box().
															Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 4, 12), mygostyle.BorderColor(ns.gold), mygostyle.BorderWidth(0, 0, 0, 2)).
															Children(func() {
																ui.Text("引用："+truncateRunes(quoted.Body, 120)).Style(mygostyle.FontSize(12), mygostyle.TextColor(ns.inkMuted))
															})
													}
												}
												if isUser {
													ui.Text(m.Body).Style(mygostyle.FontSize(14), mygostyle.LineHeight(1.75), mygostyle.TextColor(ns.inkBody))
												} else {
													markdown.View(m.Body, &p.mdOpts).Key("ns-msg-md-" + m.ID).Style(mygostyle.Width(mygostyle.Fill))
												}
											})

											// Turn action row
											if isUser {
												contBtn := nsButton(ns, "ns-msg-cont-"+m.ID, "", "交给心室继续探索", nsBtnGhost, true, busy)
												contBtn.OnClick(func() {
													if busy {
														return
													}
													p.dispatchSelfAction(map[string]any{
														"action":     "continue",
														"topic_id":   m.TopicID,
														"message_id": m.ID,
														"revision":   msgRev,
													}, "已交给心室继续探索", snap.activeRealmID, false)
												})
											} else if len(activeThread.messages) > 1 && (activeThread.latestAssistant == nil || m.ID != activeThread.latestAssistant.ID) {
												qLbl := "引用这条"
												if isTargeted {
													qLbl = "取消指定"
												}
												ui.Dynamic(func() {
													hasDraft := hasDraftMemo.Get()
													qBtn := nsButton(ns, "ns-msg-quote-"+m.ID, "", qLbl, nsBtnGhost, true, snap.selfInboxSending || hasDraft)
													qBtn.OnClick(func() {
														if snap.selfInboxSending || strings.TrimSpace(p.textVal(sigSelfInboxReplyDraft)) != "" {
															return
														}
														if isTargeted {
															p.selfInboxPinnedReplyID = ""
														} else {
															p.selfInboxPinnedReplyID = m.ID
														}
														p.bump()
													})
												})
											}
										})
									}
									if snap.selfInboxErr != "" {
										nsBanner(ns, snap.selfInboxErr, "error")
									}
								})
							})

							// Reply Composer Dock
							if replyTarget != nil {
								submitReply := func() {
									raw := p.textVal(sigSelfInboxReplyDraft)
									txt := strings.TrimSpace(raw)
									if txt == "" || snap.selfInboxSending {
										return
									}
									if p.selfInboxReplyCmdID == "" {
										p.selfInboxReplyCmdID = newSelfCommandID()
									}
									p.sendSelfInboxReply(p.selfInboxReplyCmdID, replyTarget.ID, raw, p.selfInboxThreadID)
								}
								ui.Column().
									Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(12, 24, 16, 24), mygostyle.BorderColor(ns.hairlineSoft), mygostyle.NoShrink(true), mygostyle.BorderWidth(1, 0, 0, 0)).
									Children(func() {
										ui.Column().
											Style(mygostyle.Width(mygostyle.Fill), mygostyle.Radius(4), mygostyle.Background(ns.canvas), mygostyle.BorderWidth(1), mygostyle.BorderColor(ns.hairline), mygostyle.Gap(6), mygostyle.Padding(8, 10)).
											Children(func() {
												nsTextArea(ns, "ns-inbox-reply-input", draftSig, fmt.Sprintf("回复「%s」…", activeThread.title), 58)
												ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Gap(8), mygostyle.Wrap(true)).Children(func() {
													hint := "仅沿当前话题继续"
													if activeThread.realmID != "" {
														hint = fmt.Sprintf("发往「%s」当前对话", activeScope)
													}
													ui.Text(hint).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(ns.inkSoft))
													if p.selfInboxPinnedReplyID != "" {
														rstBtn := nsButton(ns, "ns-inbox-unpin", "", "回复最新一条", nsBtnGhost, true, snap.selfInboxSending)
														rstBtn.OnClick(func() {
															if snap.selfInboxSending {
																return
															}
															p.selfInboxPinnedReplyID = ""
															p.bump()
														})
													}
													ui.Box().Style(mygostyle.Grow(1))
													ui.Dynamic(func() {
														hasDraft := hasDraftMemo.Get()
														if hasDraft {
															clrBtn := nsButton(ns, "ns-inbox-clear", "", "清空", nsBtnGhost, true, snap.selfInboxSending)
															clrBtn.OnClick(func() {
																if snap.selfInboxSending {
																	return
																}
																p.selfInboxReplyDraft = ""
																p.setTextVal(sigSelfInboxReplyDraft, "")
																p.selfInboxReplyCmdID = ""
															})
														}
														sendLbl := "发送回复"
														if snap.selfInboxSending {
															sendLbl = "发送中…"
														}
														canSend := !snap.selfInboxSending && hasDraft
														sendBtn := nsButton(ns, "ns-inbox-send", "", sendLbl, nsBtnPrimary, true, !canSend)
														sendBtn.OnClick(func() {
															if canSend {
																submitReply()
															}
														})
													})
												})
											})
									})
							}
						})
				})
			})
		})
	})
}
