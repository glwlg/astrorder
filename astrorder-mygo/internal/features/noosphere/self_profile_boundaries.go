package noosphere

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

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

func (p *Page) renderSelfProfileSection(c *ui.Context, _ theme.Palette, ns nsPalette, snap pageSnapshot, svc ui.Services) {
	selfData := snap.selfState
	act := selfData.Activity
	busy := snap.loadingSelf || snap.busyAction != ""
	selected := p.currentSelectedRealms(selfData)
	selectedSenses := p.currentSelectedSenses(selfData, selected)
	scopeEdited := p.isScopeEdited(selfData, selected)
	onlySenses := selfData.Generation > 0 && p.selfSelectedSensesDirty && !scopeEdited && !selfData.Stale
	dirty := scopeEdited || p.selfSelectedSensesDirty || selfData.Stale

	if snap.selfErr != "" && !snap.selfLoadedSelf {
		retryBtn := nsButton(c, ns, "ns-self-retry", "", "心室读取失败，重试", nsBtnNeutral, false, false)
		if retryBtn.Clicked() {
			p.loadSelfChamber(snap.activeRealmID, svc)
		}
		return
	}

	ui.Row(c.Key("ns-self-profile-grid")).
		FillWidth().
		AlignItems(ui.Start).
		Children(func() {
			// Left 50%: 01 自我认识与试想
			ui.Column(c).
				Grow(1).
				MinWidth(0).
				Padding(0, 32, 0, 0).
				Gap(16).
				Children(func() {
					if snap.selfActionErr != "" {
						nsBanner(c, ns, snap.selfActionErr, "error")
					}
					p.renderSelfUnderstandingBlock(c, ns, snap, selected, selectedSenses, dirty, onlySenses, busy, svc)
				})

			// Right 50%: 02 长期反思
			ui.Column(c).
				Grow(1).
				MinWidth(0).
				Padding(0, 0, 0, 32).
				BorderWidth(0, 0, 0, 1).
				BorderColor(ns.hairline).
				Gap(16).
				Children(func() {
					p.renderLongReviewBlock(c, ns, snap, act, dirty, busy, svc)
				})
		})
}

func (p *Page) renderSelfUnderstandingBlock(
	c *ui.Context,
	ns nsPalette,
	snap pageSnapshot,
	selected, selectedSenses []string,
	dirty, onlySenses, busy bool,
	svc ui.Services,
) {
	selfData := snap.selfState
	act := selfData.Activity

	ui.Column(c.Key("ns-sec-self")).FillWidth().Padding(4, 0, 8, 0).Gap(16).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(12).Wrap().Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, "01").Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.gold).SingleLine()
				ui.Text(c, "自我认识与试想").FontSize(18).FontWeight(630).TextColor(ns.ink).SingleLine()
			})
			ui.Box(c).Grow(1)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, selfStatusSummaryText(selfData)).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
				if selfData.Model != "" {
					nsPill(c, ns, selfData.Model, nsPillDefault, true)
				}
			})
		})

		if selfData.Generation == 0 {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				ui.Text(c, "心室尚未启用。点击下方按钮在本机整理个人画像与通用原则，不自动调用外部模型。").
					FontSize(13).LineHeight(1.6).TextColor(ns.inkMuted)
				initBtn := nsButton(c, ns, "ns-self-init", "", "创建本机心室", nsBtnPrimary, false, busy)
				if !busy && initBtn.Clicked() {
					payload := map[string]any{
						"action":    "initialize",
						"revision":  selfData.Revision,
						"realm_ids": selected,
					}
					if len(selectedSenses) > 0 {
						payload["senses"] = selectedSenses
					}
					p.dispatchSelfAction(payload, "已创建本机心室", snap.activeRealmID, false, svc)
				}
			})
			return
		}

		if dirty && !onlySenses {
			msg := "已调整共享域选择，请在「边界设置」保存后生效。"
			if selfData.Stale {
				msg = "授权范围权限已变更（或尚未开启自主思考前资料有改动），请同步范围后再继续；开启自主思考后，日常新增记忆与会议会自动融入，无需反复点「重新认识」。"
			}
			ui.Column(c).
				FillWidth().
				Padding(12, 14).
				Radius(4).
				Background(ns.goldSoft).
				Border(1, ns.goldBorder).
				Gap(10).
				Children(func() {
					ui.Text(c, msg).FontSize(12.5).LineHeight(1.55).TextColor(ns.ink)
					if selfData.Stale {
						syncBtn := nsButton(c, ns, "ns-self-resync", "", "重新同步范围", nsBtnPrimary, true, busy)
						if !busy && syncBtn.Clicked() {
							payload := map[string]any{
								"action":    "refresh",
								"revision":  selfData.Revision,
								"realm_ids": selected,
							}
							if len(selectedSenses) > 0 {
								payload["senses"] = selectedSenses
							}
							p.dispatchSelfAction(payload, "已重新同步授权范围", snap.activeRealmID, false, svc)
						}
					}
				})
			return
		}

		// Reflection understanding & open question
		if selfData.Reflection != nil {
			ui.Column(c).
				FillWidth().
				Padding(0, 0, 16, 0).
				BorderWidth(0, 0, 1, 0).
				BorderColor(ns.hairlineSoft).
				Gap(14).
				Children(func() {
					meta := "暂时的理解"
					if selfData.Reflection.Model != "" {
						meta += " · " + selfData.Reflection.Model
					}
					ui.Text(c, meta).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft)
					body := strings.TrimSpace(selfData.Reflection.Understanding)
					if body == "" {
						body = "暂不作判断。"
					}
					ui.Text(c, body).FontSize(15).LineHeight(1.85).TextColor(ns.ink)
					if strings.TrimSpace(selfData.Reflection.Question) != "" {
						nsCallout(c, ns, "待本人确认", "想请你确认："+selfData.Reflection.Question, false)
					}
				})
		}

		// First-time reflect prompt when paused=false && reflection==nil && len(facts)>0
		if !selfData.Paused && selfData.Reflection == nil && len(selfData.Facts) > 0 {
			if selfData.Preview != "" {
				ui.Column(c).
					FillWidth().
					Padding(0, 0, 14, 0).
					BorderWidth(0, 0, 1, 0).
					BorderColor(ns.hairlineSoft).
					Gap(10).
					Children(func() {
						ui.Text(c, fmt.Sprintf("确认后将下方资料发送给 %s（仅本次，输出长度由模型服务决定，结果只留心室）。", selfData.Model)).
							FontSize(12.5).LineHeight(1.55).TextColor(ns.inkMuted)
						refLbl := "确认并试想一次"
						if snap.busyAction == "self:reflect" {
							refLbl = "试想中…"
						}
						refBtn := nsButton(c, ns, "ns-self-reflect-now", "", refLbl, nsBtnPrimary, false, busy)
						if !busy && refBtn.Clicked() {
							p.dispatchSelfAction(map[string]any{
								"action":   "reflect",
								"revision": selfData.Revision,
								"preview":  selfData.Preview,
							}, "试想完成", snap.activeRealmID, false, svc)
						}
					})
			} else {
				ui.Text(c, "仅本机整理。试想需将默认模型设为允许处理敏感资料的 HTTP 供应商。").
					FontSize(12.5).LineHeight(1.55).TextColor(ns.inkMuted)
			}
		}

		// Grounded facts list
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, "已有依据").FontSize(12.5).FontWeight(620).TextColor(ns.ink).SingleLine()
			ui.Box(c).Grow(1)
			ui.Text(c, fmt.Sprintf("%d 条", len(selfData.Facts))).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
		})

		if len(selfData.Facts) == 0 {
			ui.Box(c).FillWidth().Padding(14, 0).BorderWidth(1, 0, 0, 0).BorderColor(ns.hairlineSoft).Children(func() {
				ui.Text(c, "暂时没有可用资料，可先完善个人画像。").FontSize(13).TextColor(ns.inkSoft)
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
			ui.Column(c).FillWidth().Children(func() {
				for i, f := range selfData.Facts {
					f := f
					ui.Row(c.Key(fmt.Sprintf("ns-fact-%d", i))).
						FillWidth().
						Padding(10, 0).
						Gap(12).
						BorderWidth(1, 0, 0, 0).
						BorderColor(ns.hairlineSoft).
						AlignItems(ui.Center).
						Children(func() {
							ui.Text(c, fmt.Sprintf("%s：%s", f.Source, f.Text)).
								Grow(1).MinWidth(0).FontSize(13).LineHeight(1.6).TextColor(ns.inkBody)
							if f.GoalRef != "" && f.RealmID != "" && !watchedGoals[f.GoalRef] {
								wBtn := nsButton(c, ns, fmt.Sprintf("ns-watch-goal-%d", i), "", "长期关注目标", nsBtnNeutral, true, busy)
								if !busy && wBtn.Clicked() {
									p.dispatchSelfAction(map[string]any{
										"action":   "watch_goal",
										"goal_ref": f.GoalRef,
										"topic":    f.Text,
										"realm_id": f.RealmID,
										"revision": selfData.Revision,
									}, "已加入长期关注目标", snap.activeRealmID, false, svc)
								}
							}
						})
				}
			})
		}
	})
}

func (p *Page) renderLongReviewBlock(c *ui.Context, ns nsPalette, snap pageSnapshot, act *api.NoosphereSelfActivity, dirty, busy bool, svc ui.Services) {
	selfData := snap.selfState
	review := selfData.LongReview

	ui.Column(c.Key("ns-sec-review")).FillWidth().Padding(4, 0, 8, 0).Gap(16).Children(func() {
		title := "长期反思"
		if review != nil {
			if nm := selfData.Sources[review.RealmID]; nm != "" {
				title = "长期反思 · " + nm
			}
		}
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(12).Wrap().Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, "02").Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.gold).SingleLine()
				ui.Text(c, title).FontSize(18).FontWeight(630).TextColor(ns.ink).SingleLine()
			})
			ui.Box(c).Grow(1)
			ui.Text(c, "180 天校准对照").Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
		})

		if review == nil {
			if act != nil && act.Enabled && !dirty && !selfData.Paused && len(selfData.RealmIDs) > 0 {
				ui.Text(c, "对照单个共享域近 180 天已校准的决定（最多 8 条），预览仅在本机进行。").
					FontSize(12.5).LineHeight(1.55).TextColor(ns.inkMuted)
				ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
					for _, rid := range selfData.RealmIDs {
						name, ok := selfData.Sources[rid]
						if !ok {
							continue
						}
						id := rid
						btn := nsButton(c, ns, "ns-preview-rev-"+id, "", "预览复盘依据 · "+name, nsBtnNeutral, true, busy)
						if !busy && btn.Clicked() {
							p.dispatchSelfAction(map[string]any{
								"action":   "preview_review",
								"realm_id": id,
								"revision": selfData.Revision,
							}, "已生成长期反思依据预览", snap.activeRealmID, false, svc)
						}
					}
				})
			} else {
				ui.Box(c).FillWidth().Padding(16, 0).BorderWidth(1, 0, 0, 0).BorderColor(ns.hairlineSoft).Children(func() {
					ui.Text(c, "开启自主思考并授权共享域后，可对照近 180 天已校准的决定做周期反思。").FontSize(13).TextColor(ns.inkSoft)
				})
			}
			return
		}

		// Calibrated decisions disclosure
		casesOpen := p.selfLongReviewCasesOpen || !review.Enabled
		p.renderDisclosure(c, ns, "ns-lr-cases", fmt.Sprintf("已校准的决定 · %d 条", len(review.Cases)), casesOpen, func(next bool) {
			p.selfLongReviewCasesOpen = next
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
				ui.Text(c, line).FontSize(12.5).LineHeight(1.6).TextColor(ns.inkMuted)
			}
		})

		if !review.Ready {
			ui.Text(c, "等待至少两条相隔七天的决定，不会为此调用模型。").FontSize(12).TextColor(ns.inkMuted)
		}

		if !review.Enabled {
			ui.Text(c, fmt.Sprintf("允许 %s 每七天最多一次在心绪中对照上述决定，不自动写入长期记忆。", selfData.Model)).
				FontSize(12).LineHeight(1.5).TextColor(ns.inkMuted)
			canAllow := !(busy || dirty || selfData.Paused || selfData.Model == "" || act == nil || !act.Enabled)
			allowBtn := nsButton(c, ns, "ns-lr-allow", "", "允许长期反思", nsBtnPrimary, true, !canAllow)
			if canAllow && allowBtn.Clicked() {
				p.dispatchSelfAction(map[string]any{
					"action":   "allow_review",
					"realm_id": review.RealmID,
					"preview":  review.Preview,
					"revision": selfData.Revision,
				}, "已开启长期反思", snap.activeRealmID, false, svc)
			}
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
			ui.Text(c, statusLine).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft)
		}

		if ans := review.Answer; ans != nil {
			ui.Column(c).
				FillWidth().
				Padding(12, 0, 0, 0).
				BorderWidth(1, 0, 0, 0).
				BorderColor(ns.hairlineSoft).
				Gap(12).
				Children(func() {
					nsCallout(c, ns, "反思认识", fmt.Sprintf("暂时认识：%s（依据 [%d]、[%d]）", ans.Insight, ans.Earlier, ans.Later), false)
					if ans.Change != "" {
						nsKVBox(c, ns, "可能的变化与局限："+ans.Change)
					}
					if ans.Question != "" {
						nsKVBox(c, ns, "想核实："+ans.Question)
					}
					if ans.Goal != "" {
						nsCallout(c, ns, "", "建议目标："+ans.Goal, true)
					}
					realmName := selfData.Sources[review.RealmID]
					ui.Text(c, fmt.Sprintf("只将点选的认识或目标送至「%s」提案箱，审核后生效。", realmName)).FontSize(12).TextColor(ns.inkMuted)
					canAct := !(busy || selfData.Paused || dirty || act == nil || !act.Enabled)
					ui.Row(c).Gap(8).Wrap().Children(func() {
						pIn := nsButton(c, ns, "ns-lr-propose-insight", "", "提交记忆提案", nsBtnPrimary, true, !canAct)
						if canAct && pIn.Clicked() {
							p.dispatchSelfAction(map[string]any{
								"action":   "propose_insight",
								"realm_id": review.RealmID,
								"preview":  review.Preview,
								"revision": selfData.Revision,
							}, "已提交，请在原域查看提案。相同内容不重复创建。", snap.activeRealmID, false, svc)
						}
						if ans.Goal != "" {
							pGoal := nsButton(c, ns, "ns-lr-propose-goal", "", "提交目标提案", nsBtnPrimary, true, !canAct)
							if canAct && pGoal.Clicked() {
								p.dispatchSelfAction(map[string]any{
									"action":   "propose_goal",
									"realm_id": review.RealmID,
									"preview":  review.Preview,
									"revision": selfData.Revision,
								}, "已提交，请在原域查看提案。相同内容不重复创建。", snap.activeRealmID, false, svc)
							}
						}
						dis := nsButton(c, ns, "ns-lr-dismiss", "", "放下这次判断", nsBtnGhost, true, !canAct)
						if canAct && dis.Clicked() {
							p.dispatchSelfAction(map[string]any{
								"action":   "dismiss_review",
								"realm_id": review.RealmID,
								"preview":  review.Preview,
								"revision": selfData.Revision,
							}, "已放下这次判断", snap.activeRealmID, false, svc)
						}
					})
				})
		}

		stopLbl := "取消预览"
		if review.Enabled {
			stopLbl = "停止反思并清除本次判断"
		}
		stopBtn := nsButton(c, ns, "ns-lr-stop", "", stopLbl, nsBtnNeutral, true, busy)
		if !busy && stopBtn.Clicked() {
			p.dispatchSelfAction(map[string]any{
				"action":   "stop_review",
				"realm_id": review.RealmID,
				"revision": selfData.Revision,
			}, "已更新长期反思状态", snap.activeRealmID, false, svc)
		}
	})
}

// --- Sub-Tab 5: 边界设置 (1:1 SelfChamber.tsx section === 'boundaries') ---

func (p *Page) ensureBoundariesMetaLoaded(snap pageSnapshot, svc ui.Services) {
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
		p.ensureSelfAgentModelsLoaded(act.AgentID, connID, false, snap, svc)
		for _, rt := range act.DelegationRoutes {
			if rt.AgentID != "" {
				rConn := ""
				for _, ag := range snap.selfState.AvailableAgents {
					if ag.ID == rt.AgentID {
						rConn = ag.ConnectionID
						break
					}
				}
				p.ensureSelfAgentModelsLoaded(rt.AgentID, rConn, false, snap, svc)
			}
		}
	} else if !snap.selfAIProvidersLoaded {
		p.loadSelfAIProviders(svc)
	}
}

func (p *Page) ensureSelfAgentModelsLoaded(agentID, connID string, force bool, snap pageSnapshot, svc ui.Services) {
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
			for _, s := range items {
				sc := s.ConnectionID
				if sc == "" {
					sc = "local"
				}
				if sc == wantConn {
					probeID = s.ID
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
		p.notifyUI(svc)
	}()
}

func (p *Page) loadSelfAIProviders(svc ui.Services) {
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
		p.notifyUI(svc)
	}()
}

func (p *Page) renderSelfBoundariesSection(c *ui.Context, pal theme.Palette, ns nsPalette, snap pageSnapshot, svc ui.Services) {
	p.ensureBoundariesMetaLoaded(snap, svc)

	selfData := snap.selfState
	busy := snap.loadingSelf || snap.busyAction != ""
	selected := p.currentSelectedRealms(selfData)
	selectedSenses := p.currentSelectedSenses(selfData, selected)
	scopeEdited := p.isScopeEdited(selfData, selected)
	onlySenses := selfData.Generation > 0 && p.selfSelectedSensesDirty && !scopeEdited && !selfData.Stale
	dirty := scopeEdited || p.selfSelectedSensesDirty || selfData.Stale

	ui.Column(c.Key("ns-boundaries-root")).FillWidth().Gap(16).Children(func() {
		if snap.selfActionErr != "" {
			nsBanner(c, ns, snap.selfActionErr, "error")
		}
		if snap.selfActionNotice != "" {
			nsBanner(c, ns, snap.selfActionNotice, "status")
		}

		// 50/50 Precision Ledger Grid (1:1 ns-boundaries-grid)
		ui.Row(c.Key("ns-boundaries-grid")).
			FillWidth().
			AlignItems(ui.Start).
			Children(func() {
				// Left 50%: 01 心绪与主动边界
				ui.Column(c).
					Grow(1).
					MinWidth(0).
					Padding(0, 32, 0, 0).
					Gap(24).
					Children(func() {
						if selfData.Activity != nil {
							p.renderBoundariesRhythmBlock(c, pal, ns, snap, dirty, busy, svc)
						} else {
							ui.Box(c).FillWidth().Padding(14, 0).Children(func() {
								ui.Text(c, "心室尚未启用。在右侧「代次与重置」创建本机心室后，可在此配置引擎、权限、预算与夜间节律。").
									FontSize(13).LineHeight(1.6).TextColor(ns.inkMuted)
							})
						}
					})

				// Right 50%: 02 共享域与感知边界 + 03 代次与重置
				ui.Column(c).
					Grow(1).
					MinWidth(0).
					Padding(0, 0, 0, 32).
					BorderWidth(0, 0, 0, 1).
					BorderColor(ns.hairline).
					Gap(24).
					Children(func() {
						p.renderBoundariesScopeBlock(c, ns, snap, selected, selectedSenses, scopeEdited, onlySenses, dirty, busy, svc)
						p.renderBoundariesLifecycleBlock(c, ns, snap, selected, selectedSenses, onlySenses, dirty, busy, svc)
					})
			})
	})
}

func (p *Page) renderBoundariesRhythmBlock(c *ui.Context, pal theme.Palette, ns nsPalette, snap pageSnapshot, dirty, busy bool, svc ui.Services) {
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

	ui.Column(c.Key("ns-sec-rhythm")).FillWidth().Padding(4, 0, 8, 0).Gap(16).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(12).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, "01").Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.gold).SingleLine()
				ui.Text(c, "心绪与主动边界").FontSize(18).FontWeight(630).TextColor(ns.ink).SingleLine()
			})
			ui.Box(c).Grow(1)
			ui.Text(c, "08:00–23:00").Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
		})

		// Engine / Permission / Model / Effort controls
		if selfData.Generation > 0 {
			ui.Column(c).
				FillWidth().
				Padding(0, 0, 14, 0).
				BorderWidth(0, 0, 1, 0).
				BorderColor(ns.hairlineSoft).
				Gap(12).
				Children(func() {
					// Row 1: 思考引擎 + (执行权限 or HTTP 模型)
					ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
						// 思考引擎
						ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
							ui.Text(c, "思考引擎").FontSize(12).FontWeight(600).TextColor(ns.ink)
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
							engBtn := nsSelectBtn(c, ns, "ns-engine-select", "思考引擎", curEngine, busy || act.Running)
							if !busy && !act.Running {
								engBtn.PopoverMenuButton(func(m *ui.Menu) {
									if m.Item("默认 HTTP 模型").Radio(act.AgentID == "").Chosen() {
										p.dispatchSelfAction(map[string]any{
											"action":         "set_agent",
											"revision":       selfData.Revision,
											"agent_id":       "",
											"agent_provider": "",
											"agent_model":    "",
											"agent_effort":   "",
											"approval_mode":  "",
										}, "已切换为默认 HTTP 模型", snap.activeRealmID, false, svc)
									}
									for _, ag := range selfData.AvailableAgents {
										ag := ag
										lbl := fmt.Sprintf("原生 Agent · %s（%s", ag.Name, ag.Kind)
										if ag.ConnectionID != "" {
											lbl += " · " + ag.ConnectionID
										}
										lbl += "）"
										if m.Item(lbl).Radio(act.AgentID == ag.ID).Chosen() {
											p.dispatchSelfAction(map[string]any{
												"action":         "set_agent",
												"revision":       selfData.Revision,
												"agent_id":       ag.ID,
												"agent_provider": "",
												"agent_model":    "",
												"agent_effort":   "",
												"approval_mode":  currentApproval,
											}, "已切换思考引擎为 "+ag.Name, snap.activeRealmID, false, svc)
										}
									}
								}, popoverMenuOpts(pal))
							}
						})

						// 执行权限 (Native) OR HTTP 模型 (HTTP)
						ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
							if isNative {
								ui.Text(c, "执行权限").FontSize(12).FontWeight(600).TextColor(ns.ink)
								permBtn := nsSelectBtn(c, ns, "ns-perm-select", "执行权限", approvalOpt.label, busy || act.Running)
								if !busy && !act.Running {
									permBtn.PopoverMenuButton(func(m *ui.Menu) {
										for _, opt := range selfApprovalOptions {
											opt := opt
											if m.Item(opt.label).Radio(currentApproval == opt.value).Chosen() {
												p.dispatchSelfAction(map[string]any{
													"action":         "set_agent",
													"revision":       selfData.Revision,
													"agent_id":       act.AgentID,
													"agent_provider": act.AgentProvider,
													"agent_model":    act.AgentModel,
													"agent_effort":   act.AgentEffort,
													"approval_mode":  opt.value,
												}, "已更新执行权限", snap.activeRealmID, false, svc)
											}
										}
									}, popoverMenuOpts(pal))
								}
							} else {
								ui.Text(c, "HTTP 模型").FontSize(12).FontWeight(600).TextColor(ns.ink)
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
								httpBtn := nsSelectBtn(c, ns, "ns-http-model-select", "HTTP 模型", curHTTP, busy || act.Running)
								if !busy && !act.Running {
									httpBtn.PopoverMenuButton(func(m *ui.Menu) {
										if m.Item("跟随系统默认模型").Radio(act.AgentModel == "").Chosen() {
											p.dispatchSelfAction(map[string]any{
												"action":         "set_agent",
												"revision":       selfData.Revision,
												"agent_id":       "",
												"agent_provider": "",
												"agent_model":    "",
												"agent_effort":   act.AgentEffort,
											}, "已设为跟随系统默认模型", snap.activeRealmID, false, svc)
										}
										for _, ho := range httpOpts {
											ho := ho
											if m.Item(ho.label).Radio(act.AgentProvider == ho.providerID && act.AgentModel == ho.model).Chosen() {
												p.dispatchSelfAction(map[string]any{
													"action":         "set_agent",
													"revision":       selfData.Revision,
													"agent_id":       "",
													"agent_provider": ho.providerID,
													"agent_model":    ho.model,
													"agent_effort":   act.AgentEffort,
												}, "已更新 HTTP 模型", snap.activeRealmID, false, svc)
											}
										}
									}, popoverMenuOpts(pal))
								}
							}
						})
					})

					// Row 2: Agent 模型 (if native) + 思考深度 (if !isNative || !isAgy)
					if isNative || !isAgy {
						ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
							if isNative {
								nativeModels := snap.selfAgentModels[act.AgentID]
								loadingModels := snap.selfAgentModelsLoading[act.AgentID]
								ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
									ui.Row(c).FillWidth().Height(18).AlignItems(ui.Center).Children(func() {
										lbl := "Agent 模型"
										if loadingModels {
											lbl += "（读取中…）"
										}
										ui.Text(c, lbl).FontSize(12).FontWeight(600).TextColor(ns.ink).SingleLine()
										ui.Box(c).Grow(1)
										rf := ui.ButtonBase(c.Key("ns-refresh-agent-models")).
											Height(18).
											Padding(0, 6).
											Radius(3).
											AlignItems(ui.Center).
											Role(ui.RoleButton).
											Label("刷新模型").
											Shrink(0)
										if loadingModels {
											rf.Opacity(0.45)
										} else {
											rf.Cursor(ui.CursorPointer)
											if rf.Hovered() {
												rf.Background(ns.subtle)
											}
										}
										rf.Children(func() {
											ui.Text(c, "刷新模型").FontSize(11).TextColor(ns.inkMuted).SingleLine()
										})
										if !loadingModels && rf.Clicked() {
											connID := ""
											if activeAgentMeta != nil {
												connID = activeAgentMeta.ConnectionID
											}
											p.ensureSelfAgentModelsLoaded(act.AgentID, connID, true, snap, svc)
										}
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
									mdlBtn := nsSelectBtn(c, ns, "ns-native-model-select", "Agent 模型", curMdl, busy || act.Running)
									if !busy && !act.Running {
										mdlBtn.PopoverMenuButton(func(m *ui.Menu) {
											eff := act.AgentEffort
											if isAgy {
												eff = ""
											}
											if m.Item("沿用 Agent 默认模型").Radio(act.AgentModel == "").Chosen() {
												p.dispatchSelfAction(map[string]any{
													"action":         "set_agent",
													"revision":       selfData.Revision,
													"agent_id":       act.AgentID,
													"agent_provider": "",
													"agent_model":    "",
													"agent_effort":   eff,
													"approval_mode":  currentApproval,
												}, "已重置为 Agent 默认模型", snap.activeRealmID, false, svc)
											}
											for _, mc := range nativeModels {
												mc := mc
												lbl := mc.Label
												if lbl == "" {
													lbl = mc.Model
												}
												if m.Item(lbl).Radio(act.AgentModel == mc.Model && act.AgentProvider == mc.Provider).Chosen() {
													p.dispatchSelfAction(map[string]any{
														"action":         "set_agent",
														"revision":       selfData.Revision,
														"agent_id":       act.AgentID,
														"agent_provider": mc.Provider,
														"agent_model":    mc.Model,
														"agent_effort":   eff,
														"approval_mode":  currentApproval,
													}, "已更新 Agent 模型", snap.activeRealmID, false, svc)
												}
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
								ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
									ui.Row(c).FillWidth().Height(18).AlignItems(ui.Center).Children(func() {
										ui.Text(c, "思考深度").FontSize(12).FontWeight(600).TextColor(ns.ink).SingleLine()
									})
									effBtn := nsSelectBtn(c, ns, "ns-effort-select", "思考深度", curEff, busy || act.Running)
									if !busy && !act.Running {
										effBtn.PopoverMenuButton(func(m *ui.Menu) {
											for _, o := range opts {
												o := o
												if m.Item(o[1]).Radio(act.AgentEffort == o[0]).Chosen() {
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
													p.dispatchSelfAction(payload, "已更新思考深度", snap.activeRealmID, false, svc)
												}
											}
										}, popoverMenuOpts(pal))
									}
								})
							}
						})
					}

					// Engine trust pill + explanation hint
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
						if isNative {
							trust := resolveSelfChannelTrust(act.AgentID, agentKindLower, act.AgentModel, selfData.ChannelTags)
							bTxt, isGold := selfTrustBadgeInfo(trust)
							tone := nsPillDefault
							if isGold {
								tone = nsPillGold
							}
							nsPill(c, ns, "主脑："+bTxt, tone, false)
							sessState := "首次思考时建立"
							if act.NativeSessionActive {
								sessState = "已建立持久上下文"
							}
							ui.Text(c, fmt.Sprintf("原生私有会话（%s）· %s 不进入日常会话列表。", sessState, approvalOpt.hint)).
								FontSize(12).LineHeight(1.5).TextColor(ns.inkMuted)
						} else {
							ui.Text(c, "默认使用仅可处理敏感资料的 HTTP 模型通道；也可随时切换为已接入的 Codex / Antigravity / Hermes 原生 Agent。").
								FontSize(12).LineHeight(1.5).TextColor(ns.inkMuted)
						}
					})

					// L1 / L2 / L3 Delegation Routes + Channel Security Tags (when native engine)
					if isNative && len(selfData.AvailableAgents) > 0 {
						p.renderDelegationRoutesBlock(c, pal, ns, snap, busy, svc)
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

			ui.Row(c).
				FillWidth().
				Padding(12, 0).
				BorderWidth(1, 0, 1, 0).
				BorderColor(ns.hairlineSoft).
				Children(func() {
					renderCell := func(label, val string, leftBorder bool) {
						col := ui.Column(c).Grow(1).MinWidth(0).Gap(4)
						if leftBorder {
							col.Padding(0, 0, 0, 14).BorderWidth(0, 0, 0, 1).BorderColor(ns.hairlineSoft)
						}
						col.Children(func() {
							ui.Text(c, label).FontSize(11).TextColor(ns.inkSoft).SingleLine()
							ui.Text(c, val).Font("monospace").FontSize(15).FontWeight(640).TextColor(ns.ink).SingleLine()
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
			ui.Text(c, statusLine).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).LineHeight(1.45)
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
			ui.Column(c).Width(300).Gap(5).Children(func() {
				ui.Text(c, "每日 Token 预算上限（含派发子会话）").FontSize(12).FontWeight(600).TextColor(ns.ink)
				bBtn := nsSelectBtn(c, ns, "ns-budget-select", "每日 Token 预算上限", curLabel, busy)
				if !busy {
					bBtn.PopoverMenuButton(func(m *ui.Menu) {
						for _, bo := range selfTokenBudgetOptions {
							bo := bo
							if m.Item(bo.label).Radio(curBudget == bo.value).Chosen() {
								p.dispatchSelfAction(map[string]any{
									"action":             "set_budget",
									"revision":           selfData.Revision,
									"daily_token_budget": bo.value,
								}, "已更新每日 Token 预算上限", snap.activeRealmID, false, svc)
							}
						}
					}, popoverMenuOpts(pal))
				}
			})
		}

		// Delegated sub-sessions list
		if len(act.DelegatedSessions) > 0 {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, fmt.Sprintf("分身近期派发的子会话（%d）", len(act.DelegatedSessions))).FontSize(12).FontWeight(600).TextColor(ns.ink)
				for _, ds := range act.DelegatedSessions {
					ds := ds
					ui.Row(c.Key("ns-ds-"+ds.Key)).
						FillWidth().
						Padding(5, 0, 5, 12).
						BorderWidth(0, 0, 0, 1).
						BorderColor(ns.hairline).
						Gap(10).
						AlignItems(ui.Center).
						Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, ds.Title).FontSize(13).FontWeight(600).TextColor(ns.ink).SingleLine().Ellipsis("…")
								meta := ds.Status
								if ds.Tokens > 0 {
									meta += " · " + formatSelfTokenCount(ds.Tokens) + " Token"
								}
								ui.Text(c, meta).Font("monospace").FontSize(11).TextColor(ns.inkSoft).SingleLine()
							})
							if p.cb.OnOpenSession != nil && ds.AgentID != "" && ds.SessionID != "" {
								openLink := nsGoldLink(c, ns, "ns-ds-open-"+ds.Key, "打开会话", true, 11.5)
								if openLink.Clicked() {
									p.cb.OnOpenSession(ds.AgentID, ds.SessionID)
								}
							} else {
								ui.Text(c, ds.Key).Font("monospace").FontSize(11).TextColor(ns.inkSoft).SingleLine()
							}
						})
				}
			})
		}

		// Enable / Disable Autonomous Thinking
		if act.Enabled {
			disBtn := nsButton(c, ns, "ns-self-disable", "", "关闭自主思考", nsBtnNeutral, true, busy)
			if !busy && disBtn.Clicked() {
				p.dispatchSelfAction(map[string]any{"action": "disable", "revision": selfData.Revision}, "已关闭自主思考", snap.activeRealmID, false, svc)
			}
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
				ui.Column(c).FillWidth().Gap(10).Children(func() {
					ui.Column(c).Width(220).Gap(5).Children(func() {
						ui.Text(c, "每日后台轮次上限").FontSize(12).FontWeight(600).TextColor(ns.ink)
						limBtn := nsSelectBtn(c, ns, "ns-daily-limit-select", "每日后台轮次上限", p.selfDailyLimitBuf+" 轮 / 天", busy)
						if !busy {
							limBtn.PopoverMenuButton(func(m *ui.Menu) {
								for _, v := range limitChoices {
									v := v
									if m.Item(v+" 轮 / 天").Radio(p.selfDailyLimitBuf == v).Chosen() {
										p.selfDailyLimitBuf = v
									}
								}
							}, popoverMenuOpts(pal))
						}
					})
					hintTxt := fmt.Sprintf("将使用 %s 在 08:00–23:00 按所选权限自主思考，每次模型请求占一轮，输出长度由模型服务决定。", selfData.Model)
					if isNative {
						hintTxt = fmt.Sprintf("将使用 %s 持续自主思考、统筹并执行你交办的任务；受每日 Token 预算（默认 1 亿）约束，交办的立即任务随时响应。", selfData.Model)
					}
					ui.Text(c, hintTxt).FontSize(12).LineHeight(1.5).TextColor(ns.inkMuted)
					enBtn := nsButton(c, ns, "ns-self-enable", "", "开启自主思考", nsBtnPrimary, false, busy)
					if !busy && enBtn.Clicked() {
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
						p.dispatchSelfAction(payload, "已开启自主思考", snap.activeRealmID, false, svc)
					}
				})
			} else {
				ui.Text(c, "请先选择可用的思考引擎与模型（HTTP 渠道需标记为可处理敏感资料）。").FontSize(12.5).TextColor(ns.inkMuted)
			}
		}

		// Messaging + Quiet 24h switch
		if act.Enabled {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				msgDisabled := busy || (selfData.Paused && !act.Messaging)
				nsSwitchRow(c, ns, "ns-msg-toggle", "允许识海主动给我发站内消息", "仅本人可见，每天最多两条，22:00 至 08:00 静默。", act.Messaging, msgDisabled, true, func(next bool) {
					action := "mute_messages"
					msg := "已关闭识海主动消息"
					if next {
						action = "allow_messages"
						msg = "已允许识海主动发站内消息"
					}
					p.dispatchSelfAction(map[string]any{"action": action, "revision": selfData.Revision}, msg, snap.activeRealmID, false, svc)
				})
				if act.Messaging {
					if act.QuietUntil > 0 {
						uq := nsButton(c, ns, "ns-unquiet", "", "结束免打扰", nsBtnNeutral, true, busy)
						if !busy && uq.Clicked() {
							p.dispatchSelfAction(map[string]any{"action": "unquiet", "revision": selfData.Revision}, "已结束免打扰", snap.activeRealmID, false, svc)
						}
					} else {
						q := nsButton(c, ns, "ns-quiet", "", "免打扰 24 小时，继续思考", nsBtnNeutral, true, busy)
						if !busy && q.Clicked() {
							p.dispatchSelfAction(map[string]any{"action": "quiet", "revision": selfData.Revision}, "已开启 24 小时免打扰", snap.activeRealmID, false, svc)
						}
					}
				}
			})
		}

		// Sleep consolidation / REM Dream / Travel toggles + sleep_now / undo / history
		if selfData.Generation > 0 && act.Sleep != nil {
			sl := act.Sleep
			ui.Column(c).
				FillWidth().
				Margin(6, 0, 0, 0).
				Padding(12, 0, 0, 0).
				BorderWidth(1, 0, 0, 0).
				BorderColor(ns.hairlineSoft).
				Gap(8).
				Children(func() {
					sleepTitle := fmt.Sprintf("夜间睡眠整合记忆（%02d:00–%02d:00）", sl.StartHour, sl.EndHour)
					nsSwitchRow(c, ns, "ns-sleep-toggle", sleepTitle, "夜间仅做去重、新旧合并与过时流水精简，不新增记忆、不占白天轮次、不发打扰消息；所有合并均软归档，支持一键撤销。", sl.Enabled, busy || selfData.Paused, false, func(next bool) {
						p.dispatchSelfAction(map[string]any{
							"action":        "sleep_config",
							"revision":      selfData.Revision,
							"sleep_enabled": next,
						}, "已更新夜间睡眠整合设置", snap.activeRealmID, false, svc)
					})

					nsSwitchRow(c, ns, "ns-dream-toggle", "夜间 REM 做梦并绘制梦境画面", "夜间整理完记忆后编织隐喻短梦并生成脱敏画作，满 7 场自然淡忘；画卷在「梦境与游历」中查看。", sl.DreamEnabled, busy || selfData.Paused, true, func(next bool) {
						p.dispatchSelfAction(map[string]any{
							"action":        "sleep_config",
							"revision":      selfData.Revision,
							"dream_enabled": next,
						}, "已更新夜间做梦设置", snap.activeRealmID, false, svc)
					})

					if act.Travel != nil {
						nsSwitchRow(c, ns, "ns-travel-toggle", "空闲时偶尔自己出门旅游（胶片明信片）", "每 2–3 天趁你空闲时自己溜去逛逛并凑当地热闹，寄回 35mm 胶片明信片；在「梦境与游历」翻看明信片册。", act.Travel.Enabled, busy || selfData.Paused, true, func(next bool) {
							p.dispatchSelfAction(map[string]any{
								"action":         "travel_config",
								"revision":       selfData.Revision,
								"travel_enabled": next,
							}, "已更新自主游历设置", snap.activeRealmID, false, svc)
						})
					}

					ui.Row(c).FillWidth().Padding(6, 0, 0, 0).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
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
						ui.Text(c, stTxt).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).Grow(1).MinWidth(0)
						if sl.CanUndoID != "" && !sl.Running {
							undoBtn := nsButton(c, ns, "ns-sleep-undo", "", "撤销上次整理", nsBtnGhost, true, busy || selfData.Paused)
							if !busy && !selfData.Paused && undoBtn.Clicked() {
								p.dispatchSelfAction(map[string]any{
									"action":   "sleep_undo",
									"revision": selfData.Revision,
									"sleep_id": sl.CanUndoID,
								}, "已撤销上次睡眠整理", snap.activeRealmID, false, svc)
							}
						}
						napLbl := "立即小睡整理"
						if sl.Running {
							napLbl = "整理中..."
						}
						canNap := !(busy || selfData.Paused || act.Running || sl.Running)
						napBtn := nsButton(c, ns, "ns-sleep-now", "", napLbl, nsBtnNeutral, true, !canNap)
						if canNap && napBtn.Clicked() {
							p.dispatchSelfAction(map[string]any{
								"action":   "sleep_now",
								"revision": selfData.Revision,
							}, "已启动小睡整理", snap.activeRealmID, false, svc)
						}
					})

					if len(sl.History) > 0 {
						p.renderDisclosure(c, ns, "ns-sleep-history", fmt.Sprintf("最近睡眠整理记录 · %d 次", len(sl.History)), p.selfSleepHistoryOpen, func(next bool) {
							p.selfSleepHistoryOpen = next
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
								ui.Column(c).
									FillWidth().
									Padding(4, 0, 4, 12).
									BorderWidth(0, 0, 0, 1).
									BorderColor(ns.hairline).
									Gap(3).
									Children(func() {
										ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Baseline).Wrap().Children(func() {
											ui.Text(c, head).FontSize(12.5).FontWeight(600).TextColor(ns.ink)
											ui.Box(c).Grow(1)
											ui.Text(c, run.Summary).Font("monospace").FontSize(11).TextColor(ns.inkSoft)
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
											ui.Text(c, line).Font("monospace").FontSize(11).LineHeight(1.5).TextColor(ns.inkMuted)
										}
									})
							}
						})
					}
				})
		}
	})
}

func (p *Page) renderDelegationRoutesBlock(c *ui.Context, pal theme.Palette, ns nsPalette, snap pageSnapshot, busy bool, svc ui.Services) {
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
		}, "已更新外派路由梯度", snap.activeRealmID, false, svc)
	}

	ui.Column(c.Key("ns-delegation-routes")).
		FillWidth().
		Padding(12, 0, 0, 0).
		BorderWidth(1, 0, 0, 0).
		BorderColor(ns.hairline).
		Gap(10).
		Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				ui.Text(c, "外派 Agent 与模型梯度（按敏感度与难度智能路由）").FontSize(12).FontWeight(620).TextColor(ns.ink)
				ui.Text(c, "自动写入分身工作台 AGENTS.md 与实时态势；主脑处理隐私与统筹，复杂开发按梯度脱敏外派。").
					FontSize(11.5).LineHeight(1.5).TextColor(ns.inkMuted)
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

				ui.Column(c.Key("ns-tier-"+tm.tier)).
					FillWidth().
					Padding(8, 0, 8, 12).
					BorderWidth(0, 0, 0, 1).
					BorderColor(ns.hairline).
					Gap(8).
					Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
							ui.Text(c, tm.label).FontSize(12.5).FontWeight(620).TextColor(ns.ink)
							ui.Box(c).Grow(1)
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
								nsPill(c, ns, bTxt, tone, false)
							} else {
								ui.Text(c, "未指定（按需自由选择）").Font("monospace").FontSize(11).TextColor(ns.inkSoft)
							}
						})

						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							// Agent selector
							agLabel := "不指定 Agent"
							if cur.AgentID != "" {
								if agMeta != nil {
									agLabel = fmt.Sprintf("%s (%s)", agMeta.Name, agMeta.Kind)
								} else {
									agLabel = cur.AgentID
								}
							}
							agSel := nsSelectBtn(c, ns, "ns-tier-ag-"+tm.tier, tm.label+" Agent", agLabel, busy)
							agSel.Grow(1).MinWidth(0)
							if !busy {
								agSel.PopoverMenuButton(func(m *ui.Menu) {
									if m.Item("不指定 Agent").Radio(cur.AgentID == "").Chosen() {
										saveRoute(tm.tier, api.NoosphereSelfDelegationRoute{Tier: tm.tier, Label: tm.label, Purpose: purpose})
									}
									for _, a := range selfData.AvailableAgents {
										a := a
										masked := resolveSelfChannelTrust(a.ID, a.Kind, "", selfData.ChannelTags) == "masked_gateway"
										optLbl := fmt.Sprintf("%s (%s", a.Name, a.Kind)
										if masked {
											optLbl += " · 脱敏"
										}
										optLbl += ")"
										if m.Item(optLbl).Radio(cur.AgentID == a.ID).Chosen() {
											saveRoute(tm.tier, api.NoosphereSelfDelegationRoute{
												Tier:    tm.tier,
												Label:   tm.label,
												AgentID: a.ID,
												Purpose: purpose,
											})
										}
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
								mSel := nsSelectBtn(c, ns, "ns-tier-mdl-"+tm.tier, tm.label+" 模型", mLabel, busy)
								mSel.Grow(1).MinWidth(0)
								if !busy {
									mSel.PopoverMenuButton(func(m *ui.Menu) {
										if m.Item("沿用 Agent 默认模型").Radio(cur.Model == "").Chosen() {
											next := cur
											next.Tier, next.Label, next.Provider, next.Model, next.Purpose = tm.tier, tm.label, "", "", purpose
											saveRoute(tm.tier, next)
										}
										for _, mc := range mItems {
											mc := mc
											l := mc.Label
											if l == "" {
												l = mc.Model
											}
											if m.Item(l).Radio(cur.Model == mc.Model && cur.Provider == mc.Provider).Chosen() {
												next := cur
												next.Tier, next.Label, next.Provider, next.Model, next.Purpose = tm.tier, tm.label, mc.Provider, mc.Model, purpose
												if isAgy {
													next.Effort = ""
												}
												saveRoute(tm.tier, next)
											}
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
								eSel := nsSelectBtn(c, ns, "ns-tier-eff-"+tm.tier, tm.label+" 思考深度", eLbl, busy)
								eSel.Width(120)
								if !busy {
									eSel.PopoverMenuButton(func(m *ui.Menu) {
										for _, eo := range selfAgentEffortOptions {
											eo := eo
											if m.Item(eo[1]).Radio(cur.Effort == eo[0]).Chosen() {
												next := cur
												next.Tier, next.Label, next.Effort, next.Purpose = tm.tier, tm.label, eo[0], purpose
												saveRoute(tm.tier, next)
											}
										}
									}, popoverMenuOpts(pal))
								}
							}
						})

						ui.Text(c, purpose).FontSize(11.5).TextColor(ns.inkMuted)
					})
			}

			// Channel security tags disclosure
			p.renderDisclosure(c, ns, "ns-channel-tags-disc", "通道安全标记：Agent 脱敏网关 & 自建模型（全局同步高敏护栏）", p.selfChannelTagsOpen, func(next bool) {
				p.selfChannelTagsOpen = next
			}, func() {
				curMasked := map[string]bool{}
				var curHosted []string
				if selfData.ChannelTags != nil {
					for k, v := range selfData.ChannelTags.AgentMasked {
						curMasked[k] = v
					}
					curHosted = append(curHosted, selfData.ChannelTags.SelfHostedModels...)
				}

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "标记走脱敏网关的 Agent（默认 Codex 走脱敏网关，可按需增删）").FontSize(12).FontWeight(600).TextColor(ns.ink)
					ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
						for _, ag := range selfData.AvailableAgents {
							ag := ag
							checked := resolveSelfChannelTrust(ag.ID, ag.Kind, "", selfData.ChannelTags) == "masked_gateway"
							style := nsBtnNeutral
							lbl := ag.Name
							if checked {
								style = nsBtnActiveGold
								lbl = "✓ " + ag.Name
							}
							btn := nsButton(c, ns, "ns-mask-ag-"+ag.ID, "", lbl, style, true, busy)
							if !busy && btn.Clicked() {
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
								}, "已更新通道脱敏标记", snap.activeRealmID, false, svc)
							}
						}
					})
				})

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "标记为自建模型（数据不出域，支持精确 ID 或通配符如 *local*）").FontSize(12).FontWeight(600).TextColor(ns.ink)
					ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
						if len(curHosted) == 0 {
							ui.Text(c, "暂未标记自建模型（例如添加 local/qwen-max）").Font("monospace").FontSize(11).TextColor(ns.inkSoft)
						} else {
							for _, pat := range curHosted {
								pat := pat
								rmBtn := nsButton(c, ns, "ns-rm-hosted-"+pat, "", pat+" ×", nsBtnActiveGold, true, busy)
								if !busy && rmBtn.Clicked() {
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
									}, "已移除自建模型标记", snap.activeRealmID, false, svc)
								}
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
						}, "已标记为自建模型", snap.activeRealmID, false, svc)
					}

					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
						inp := nsInput(c, ns, "ns-new-hosted-model", &p.selfNewHostedModelBuf, "输入模型 ID 或通配符，如 local/qwen-max")
						inp.Width(250).Height(30).FontSize(12)
						if inp.Submitted() {
							addHosted(p.selfNewHostedModelBuf)
							p.selfNewHostedModelBuf = ""
						}
						canAdd := !busy && strings.TrimSpace(p.selfNewHostedModelBuf) != ""
						addBtn := nsButton(c, ns, "ns-add-hosted-btn", "", "标记为自建模型", nsBtnNeutral, true, !canAdd)
						if canAdd && addBtn.Clicked() {
							addHosted(p.selfNewHostedModelBuf)
							p.selfNewHostedModelBuf = ""
						}
						if act.AgentModel != "" {
							already := false
							for _, x := range curHosted {
								if x == act.AgentModel {
									already = true
									break
								}
							}
							if !already {
								oneClick := nsButton(c, ns, "ns-mark-cur-hosted", "", fmt.Sprintf("一键标记当前模型 (%s)", act.AgentModel), nsBtnGhost, true, busy)
								if !busy && oneClick.Clicked() {
									addHosted(act.AgentModel)
								}
							}
						}
					})
				})
			})
		})
}

func (p *Page) renderBoundariesScopeBlock(
	c *ui.Context,
	ns nsPalette,
	snap pageSnapshot,
	selected, selectedSenses []string,
	scopeEdited, onlySenses, dirty, busy bool,
	svc ui.Services,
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

	ui.Column(c.Key("ns-sec-scope")).FillWidth().Padding(4, 0, 8, 0).Gap(14).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(12).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, "02").Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.gold).SingleLine()
				ui.Text(c, "共享域与感知边界").FontSize(18).FontWeight(630).TextColor(ns.ink).SingleLine()
			})
			ui.Box(c).Grow(1)
			ui.Text(c, fmt.Sprintf("%d / 5 共享域", len(selected))).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
		})

		if len(sourceIDs) == 0 {
			ui.Text(c, "暂无可带入的共享域：切换为原生 Agent 引擎或先创建共享域后即可勾选。").FontSize(12).TextColor(ns.inkMuted)
		} else {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "允许带入的域（可选，最多 5 个）").FontSize(12).FontWeight(600).TextColor(ns.ink)
					if isNative {
						agKind := ""
						if act != nil {
							agKind = act.AgentKind
						}
						badge := "原生主脑 · 全部域可选"
						if resolveSelfChannelTrust(act.AgentID, agKind, act.AgentModel, selfData.ChannelTags) == "self_hosted" {
							badge = "自建主脑 · 全部域可选"
						}
						nsPill(c, ns, badge, nsPillGold, false)
					}
				})
				ui.Text(c, "仅读目标名称及近 14 天的决策、里程碑和承诺标题；密码与凭证规则仍强制拦截。").FontSize(12).TextColor(ns.inkMuted)

				ui.Row(c).FillWidth().Padding(4, 0, 0, 0).Gap(8).Wrap().Children(func() {
					for _, id := range sourceIDs {
						id := id
						label := selfData.Sources[id]
						checked := selectedMap[id]
						disabled := busy || (len(selected) >= 5 && !checked)
						style := nsBtnNeutral
						if checked {
							style = nsBtnPrimary
						}
						btn := nsButton(c, ns, "ns-scope-realm-"+id, "", label, style, true, disabled)
						if !disabled && btn.Clicked() {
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
						}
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
			saveBtn := nsButton(c, ns, "ns-scope-save", "", lbl, nsBtnPrimary, true, busy || running)
			if !busy && !running && saveBtn.Clicked() {
				p.dispatchSelfAction(map[string]any{
					"action":    "refresh",
					"revision":  selfData.Revision,
					"realm_ids": selected,
					"senses":    selectedSenses,
				}, "已保存共享域与感知范围", snap.activeRealmID, false, svc)
			}
		}

		// Extra senses switches
		if len(selected) > 0 {
			ui.Column(c).FillWidth().Padding(6, 0, 0, 0).Gap(6).Children(func() {
				ui.Text(c, "额外感知（可选）").FontSize(12).FontWeight(600).TextColor(ns.ink)
				ui.Text(c, "每域每种来源最多 3 项，不含聊天正文、转写与原始日志。").FontSize(12).TextColor(ns.inkMuted)
				for idx, opt := range selfSenseOptions {
					val, lbl := opt[0], opt[1]
					checked := senseMap[val]
					nsSwitchRow(c, ns, "ns-sense-"+val, lbl, "", checked, busy, idx > 0, func(next bool) {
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
					})
				}
			})
		}

		if onlySenses {
			updBtn := nsButton(c, ns, "ns-senses-update", "", "更新感知并预览", nsBtnPrimary, true, busy)
			if !busy && updBtn.Clicked() {
				p.dispatchSelfAction(map[string]any{
					"action":    "set_senses",
					"revision":  selfData.Revision,
					"realm_ids": selfData.RealmIDs,
					"senses":    selectedSenses,
				}, "已更新额外感知设置", snap.activeRealmID, false, svc)
			}
		}

		if act != nil && len(act.Senses) > 0 {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "撤销感知将移除感知话题，保留已送达消息与书房成果。").FontSize(12).TextColor(ns.inkMuted).Grow(1).MinWidth(0)
				revBtn := nsButton(c, ns, "ns-senses-revoke", "", "撤销全部额外感知", nsBtnNeutral, true, busy)
				if !busy && revBtn.Clicked() {
					p.dispatchSelfAction(map[string]any{
						"action":   "set_senses",
						"revision": selfData.Revision,
						"senses":   []string{},
					}, "已撤销全部额外感知", snap.activeRealmID, false, svc)
				}
			})
		}

		if selfData.Generation > 0 && !dirty && act != nil && len(act.Senses) > 0 {
			p.renderDisclosure(c, ns, "ns-senses-preview", fmt.Sprintf("本机感知预览 · %d 项", len(selfData.Signals)), p.selfSensesPreviewOpen, func(next bool) {
				p.selfSensesPreviewOpen = next
			}, func() {
				if len(selfData.Signals) == 0 {
					ui.Text(c, "暂无感知信号。").FontSize(12).TextColor(ns.inkSoft)
					return
				}
				for _, sig := range selfData.Signals {
					rName := selfData.Sources[sig.RealmID]
					if rName == "" {
						rName = sig.RealmID
					}
					ui.Text(c, fmt.Sprintf("%s · %s：%s", rName, sig.Source, sig.Text)).FontSize(12.5).LineHeight(1.55).TextColor(ns.inkMuted)
				}
			})
		}
	})
}

func (p *Page) renderBoundariesLifecycleBlock(
	c *ui.Context,
	ns nsPalette,
	snap pageSnapshot,
	selected, selectedSenses []string,
	onlySenses, dirty, busy bool,
	svc ui.Services,
) {
	selfData := snap.selfState
	act := selfData.Activity

	ui.Column(c.Key("ns-sec-lifecycle")).
		FillWidth().
		Padding(22, 0, 8, 0).
		BorderWidth(1, 0, 0, 0).
		BorderColor(ns.hairline).
		Gap(14).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(12).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, "03").Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.gold).SingleLine()
					ui.Text(c, "代次与重置").FontSize(18).FontWeight(630).TextColor(ns.ink).SingleLine()
				})
				ui.Box(c).Grow(1)
				ui.Text(c, selfStatusSummaryText(selfData)).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
			})

			hint := "所有认识与书房成果均保存在本机。"
			if act != nil && len(act.Topics) > 0 && !dirty {
				hint = "重新认识会停用自主思考并清除自主话题；仅需换会话请用「保留认识并轮换」。"
			}
			ui.Text(c, hint).FontSize(12).LineHeight(1.5).TextColor(ns.inkMuted)

			ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
				if selfData.Generation > 0 {
					pLbl := "暂停思考"
					pAct := "pause"
					pMsg := "已暂停分身思考"
					if selfData.Paused {
						pLbl = "恢复运行"
						pAct = "resume"
						pMsg = "已恢复分身运行"
					}
					pBtn := nsButton(c, ns, "ns-lifecycle-pause", "", pLbl, nsBtnNeutral, true, busy)
					if !busy && pBtn.Clicked() {
						p.dispatchSelfAction(map[string]any{"action": pAct, "revision": selfData.Revision}, pMsg, snap.activeRealmID, false, svc)
					}

					running := act != nil && act.Running
					rotBtn := nsButton(c, ns, "ns-lifecycle-rotate", "", "保留认识并轮换", nsBtnNeutral, true, busy || dirty || running)
					if !busy && !dirty && !running && rotBtn.Clicked() {
						p.dispatchSelfAction(map[string]any{"action": "rotate", "revision": selfData.Revision}, "已保留认识并轮换会话", snap.activeRealmID, false, svc)
					}
				}

				refLbl := "创建本机心室"
				refAct := "initialize"
				refStyle := nsBtnPrimary
				if selfData.Generation > 0 {
					refLbl = "重新认识"
					refAct = "refresh"
					refStyle = nsBtnNeutral
				}
				refBtn := nsButton(c, ns, "ns-lifecycle-refresh", "", refLbl, refStyle, true, busy || onlySenses)
				if !busy && !onlySenses && refBtn.Clicked() {
					payload := map[string]any{
						"action":    refAct,
						"revision":  selfData.Revision,
						"realm_ids": selected,
					}
					if len(selectedSenses) > 0 {
						payload["senses"] = selectedSenses
					}
					p.dispatchSelfAction(payload, "已更新心室代次", snap.activeRealmID, false, svc)
				}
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

func (p *Page) openSelfInbox(topicID, title string, svc ui.Services) {
	p.selfInboxOpen = true
	p.selfInboxThreadID = topicID
	p.selfInboxThreadTitle = title
	p.selfInboxSelectedTopic = topicID
	p.selfInboxClearedAuto = false
	p.selfInboxPinnedReplyID = ""
	p.selfInboxReplyDraft = ""
	p.selfInboxReplyCmdID = ""
	p.loadSelfInboxMessages(0, topicID, false, svc)
}

func (p *Page) loadSelfInboxMessages(before int64, topicID string, appendMore bool, svc ui.Services) {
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
		p.notifyUI(svc)
	}()
}

func (p *Page) markSelfMessageRead(id string, svc ui.Services) {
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
			p.notifyUI(svc)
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
		p.notifyUI(svc)
	}()
}

func (p *Page) sendSelfInboxReply(cmdID, replyTo, text, topicID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.selfInboxSending = true
	p.selfInboxErr = ""
	p.mu.Unlock()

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
			p.notifyUI(svc)
			return
		}
		if p.store != nil {
			p.store.PushToast("已发送回复", state.ToastSuccess, 2*time.Second)
		}
		p.loadSelfInboxMessages(0, topicID, false, svc)
	}()
}

func (p *Page) renderSelfInboxModal(c *ui.Context, pal theme.Palette, ns nsPalette, snap pageSnapshot, svc ui.Services) {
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

	hasDraft := strings.TrimSpace(p.selfInboxReplyDraft) != ""
	canClose := p.selfInboxThreadID == "" || !hasDraft
	unread := p.countUnreadSelf(snap)
	msgRev := snap.selfMsgRevision
	if msgRev == 0 {
		msgRev = snap.selfState.Revision
	}
	busy := snap.busyAction != "" || snap.selfInboxSending

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("ns-inbox-modal-backdrop")).
			Absolute().
			Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.45)).
			Center().
			Padding(24).
			Modal().
			Role(ui.RoleDialog).
			Label("识海消息")

		if canClose && (backdrop.OverlayShortcut(0, ui.KeyEscape) || backdrop.OverlayShortcut(0, ui.KeyBack) || backdrop.Clicked()) {
			p.selfInboxOpen = false
			return
		}

		backdrop.Children(func() {
			shell := ui.Column(c.Key("ns-inbox-modal-shell")).
				Width(1020).
				MaxWidth(1040).
				Height(680).
				Radius(6).
				Background(ns.canvas).
				Border(1, ns.hairline).
				Clip()
			_ = shell.Clicked()

			shell.Children(func() {
				// Modal Header
				ui.Row(c).
					FillWidth().
					Padding(14, 22).
					Gap(10).
					BorderWidth(0, 0, 1, 0).
					BorderColor(ns.hairline).
					AlignItems(ui.Center).
					Shrink(0).
					Children(func() {
						ui.Box(c).Size(28, 28).Radius(4).Background(ns.goldSoft).Center().Shrink(0).Children(func() {
							if ic := theme.Icon("chat"); ic != nil {
								ui.Icon(c, ic).FontSize(15).TextColor(ns.goldInk)
							}
						})
						hdrTitle := "识海消息"
						if p.selfInboxThreadID != "" {
							hdrTitle = "接着聊 · " + p.selfInboxThreadTitle
						}
						ui.Text(c, hdrTitle).FontSize(17).FontWeight(630).TextColor(ns.ink).SingleLine()
						if p.selfInboxThreadID == "" && unread > 0 {
							nsPill(c, ns, fmt.Sprintf("%d 条未读", unread), nsPillGold, true)
						}
						ui.Text(c, "按话题连续对话 · 仅本人可见，回复沿原域上下文继续").FontSize(12).TextColor(ns.inkMuted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
						if canClose {
							closeBtn := nsButton(c, ns, "ns-inbox-close", "x", "", nsBtnNeutral, true, false)
							closeBtn.Label("关闭识海消息")
							if closeBtn.Clicked() {
								p.selfInboxOpen = false
							}
						}
					})

				// Error or Loading
				if snap.selfMsgErr != "" {
					ui.Column(c).Grow(1).Padding(24).Gap(12).Children(func() {
						retryBtn := nsButton(c, ns, "ns-inbox-retry", "", "消息读取失败，重试", nsBtnNeutral, false, false)
						if retryBtn.Clicked() {
							p.loadSelfInboxMessages(0, p.selfInboxThreadID, false, svc)
						}
					})
					return
				}

				// 2-Pane Split: Left Thread List (300px) | Right Chat Detail
				ui.Row(c).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
					// Left thread list
					ui.Column(c.Key("ns-inbox-list-pane")).
						Width(300).
						FillHeight().
						BorderWidth(0, 1, 0, 0).
						BorderColor(ns.hairline).
						Shrink(0).
						Children(func() {
							ui.Scroll(c.Key("ns-inbox-list-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
								ui.Column(c).FillWidth().Padding(10, 12).Gap(4).Children(func() {
									if len(threads) == 0 {
										msg := "还没有消息。可在边界设置里允许识海主动联系你。"
										if snap.selfMsgLoading {
											msg = "正在读取消息…"
										}
										ui.Text(c, msg).FontSize(12.5).TextColor(ns.inkSoft).LineHeight(1.55)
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

										itemBtn := ui.ButtonBase(c.Key("ns-inbox-th-"+th.topicID)).
											FillWidth().
											Padding(10, 12).
											Radius(4).
											BorderWidth(0, 0, 1, 2).
											BorderColor(ns.hairlineSoft).
											Role(ui.RoleButton).
											Label(th.title)
										if active {
											itemBtn.Background(ns.subtle)
										} else if !hasDraft && !snap.selfInboxSending {
											itemBtn.Cursor(ui.CursorPointer)
											if itemBtn.Hovered() {
												itemBtn.Background(ns.subtle)
											}
										}
										itemBtn.Children(func() {
											if active {
												ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).Width(2).Background(ns.gold)
											}
											ui.Column(c).FillWidth().Gap(5).Children(func() {
												ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Wrap().Children(func() {
													if hasUnread {
														ui.Box(c).Size(6, 6).Radius(3).Background(ns.gold).Shrink(0)
														nsPill(c, ns, fmt.Sprintf("%d 未读", len(th.unreadIDs)), nsPillGold, true)
													}
													tone := nsPillDefault
													if th.realmID != "" {
														tone = nsPillCobalt
													}
													nsPill(c, ns, scope, tone, false)
													if len(th.messages) > 1 {
														nsPill(c, ns, fmt.Sprintf("%d 条", len(th.messages)), nsPillDefault, true)
													}
												})
												ui.Text(c, th.title).FontSize(13.5).FontWeight(600).TextColor(ns.ink).SingleLine().Ellipsis("…")
												preview := fmt.Sprintf("%s：%s", author, th.latest.Body)
												if hasUnread && !active {
													if th.origin != "" {
														preview = "缘起：" + th.origin + " · 点击展开对话"
													} else {
														preview = "点击展开对话"
													}
												}
												ui.Text(c, truncateRunes(preview, 72)).FontSize(12).LineHeight(1.45).TextColor(ns.inkMuted)
												ui.Text(c, formatSelfDateTime(th.latest.CreatedAt)).Font("monospace").FontSize(10.5).TextColor(ns.inkSoft).SingleLine()
											})
										})
										if !hasDraft && !snap.selfInboxSending && itemBtn.Clicked() {
											if active {
												p.selfInboxSelectedTopic = ""
												p.selfInboxClearedAuto = true
											} else {
												p.selfInboxSelectedTopic = th.topicID
												p.selfInboxClearedAuto = false
												p.selfInboxPinnedReplyID = ""
												for _, uid := range th.unreadIDs {
													p.markSelfMessageRead(uid, svc)
												}
											}
										}
									}

									if snap.selfMsgMore && len(snap.selfMessages) > 0 {
										lastCursor := snap.selfMessages[len(snap.selfMessages)-1].Cursor
										moreLbl := "查看更早的对话"
										if snap.selfMsgLoading {
											moreLbl = "加载中…"
										}
										moreBtn := nsButton(c, ns, "ns-inbox-more", "", moreLbl, nsBtnNeutral, true, snap.selfMsgLoading)
										moreBtn.FillWidth()
										if !snap.selfMsgLoading && moreBtn.Clicked() {
											p.loadSelfInboxMessages(lastCursor, p.selfInboxThreadID, true, svc)
										}
									}
								})
							})
						})

					// Right detail pane
					ui.Column(c.Key("ns-inbox-detail-pane")).
						Grow(1).
						MinWidth(0).
						FillHeight().
						Children(func() {
							if activeThread == nil {
								ui.Column(c).Fill().Center().Gap(10).Padding(24).Children(func() {
									if ic := theme.Icon("chat"); ic != nil {
										ui.Icon(c, ic).FontSize(26).TextColor(ns.inkSoft)
									}
									emptyHint := "还没有消息。可在「边界设置」里允许识海主动联系你。"
									if len(threads) > 0 {
										emptyHint = "选择左侧任意一个话题，查看完整往来并继续对话。"
									}
									ui.Text(c, emptyHint).FontSize(13).TextColor(ns.inkMuted)
								})
								return
							}

							activeScope := realmNameOf(activeThread.realmID)

							// Thread Header + TopicFeedback
							ui.Column(c).
								FillWidth().
								Padding(14, 24).
								BorderWidth(0, 0, 1, 0).
								BorderColor(ns.hairlineSoft).
								Gap(10).
								Shrink(0).
								Children(func() {
									ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
										ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
											ui.Text(c, activeThread.title).FontSize(16).FontWeight(630).TextColor(ns.ink)
											ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
												nsPill(c, ns, activeScope, nsPillCobalt, false)
												if activeThread.origin != "" {
													ui.Text(c, "缘起："+activeThread.origin).FontSize(12).TextColor(ns.inkMuted)
												}
												ui.Text(c, fmt.Sprintf("%d 条消息", len(activeThread.messages))).Font("monospace").FontSize(11).TextColor(ns.inkSoft)
											})
										})
										if !hasDraft {
											snz := nsButton(c, ns, "ns-inbox-snooze", "", "稍后再想", nsBtnNeutral, true, busy)
											if !busy && snz.Clicked() {
												p.dispatchSelfAction(map[string]any{
													"action":   "snooze",
													"topic_id": activeThread.topicID,
													"hours":    24,
													"revision": msgRev,
												}, "已搁置一天", snap.activeRealmID, false, svc)
											}
											rel := nsButton(c, ns, "ns-inbox-release", "", "放下话题", nsBtnGhost, true, busy)
											if !busy && rel.Clicked() {
												p.dispatchSelfAction(map[string]any{
													"action":   "release",
													"topic_id": activeThread.topicID,
													"revision": msgRev,
												}, "已放下话题", snap.activeRealmID, false, svc)
											}
										}
									})
									if replyTarget != nil && !hasDraft {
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
										p.renderTopicFeedback(c, ns, "inbox-"+replyTarget.ID, fbTopic, replyTarget.ID, msgRev, busy, snap.activeRealmID, svc)
									}
								})

							// Message Stream
							ui.Scroll(c.Key("ns-inbox-chat-stream")).Grow(1).FillWidth().MinHeight(0).Children(func() {
								ui.Column(c).FillWidth().Padding(18, 24).Gap(16).Children(func() {
									for i, m := range activeThread.messages {
										m := m
										var prevID string
										if i > 0 {
											prevID = activeThread.messages[i-1].ID
										}
										ts := formatSelfDateTime(m.CreatedAt)

										if m.Role == "receipt" {
											ui.Row(c.Key("ns-msg-"+m.ID)).
												FillWidth().
												Padding(8, 12).
												Radius(4).
												Background(ns.subtle).
												Border(1, ns.hairline).
												Gap(8).
												AlignItems(ui.Center).
												Wrap().
												Children(func() {
													nsPill(c, ns, "投递状态", nsPillDefault, false)
													ui.Text(c, m.Body).FontSize(12).TextColor(ns.inkMuted)
													ui.Text(c, ts).Font("monospace").FontSize(11).TextColor(ns.inkSoft)
												})
											continue
										}

										isUser := m.Role == "user" || m.Role == "owner"
										isTargeted := !isUser && replyTarget != nil && replyTarget.ID == m.ID && p.selfInboxPinnedReplyID != ""
										align := ui.Start
										if isUser {
											align = ui.End
										}
										ui.Column(c.Key("ns-msg-"+m.ID)).FillWidth().AlignItems(align).Gap(5).Children(func() {
											ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
												author := "识海"
												if isUser {
													author = "我"
												}
												ui.Text(c, author).FontSize(12).FontWeight(620).TextColor(ns.ink)
												if m.ReadAt == 0 {
													nsPill(c, ns, "未读", nsPillGold, false)
												}
												ui.Text(c, ts).Font("monospace").FontSize(11).TextColor(ns.inkSoft)
											})

											bubble := ui.Column(c).Gap(8)
											if isUser {
												bubble.MaxWidth(560).Padding(11, 15).Radius(4).Background(ns.subtle).Border(1, ns.hairline)
											} else {
												bubble.FillWidth()
												if isTargeted {
													bubble.Padding(4, 0, 4, 14).BorderWidth(0, 0, 0, 2).BorderColor(ns.gold)
												}
											}
											bubble.Children(func() {
												if m.ReplyTo != "" && m.ReplyTo != prevID {
													if quoted, ok := msgByID[m.ReplyTo]; ok {
														ui.Box(c).
															FillWidth().
															Padding(4, 0, 4, 12).
															BorderWidth(0, 0, 0, 2).
															BorderColor(ns.gold).
															Children(func() {
																ui.Text(c, "引用："+truncateRunes(quoted.Body, 120)).FontSize(12).TextColor(ns.inkMuted)
															})
													}
												}
												if isUser {
													ui.Text(c, m.Body).FontSize(14).LineHeight(1.75).TextColor(ns.inkBody)
												} else {
													markdown.View(c.Key("ns-msg-md-"+m.ID), m.Body, &p.mdOpts).FillWidth()
												}
											})

											// Turn action row
											if isUser {
												contBtn := nsButton(c, ns, "ns-msg-cont-"+m.ID, "", "交给心室继续探索", nsBtnGhost, true, busy)
												if !busy && contBtn.Clicked() {
													p.dispatchSelfAction(map[string]any{
														"action":     "continue",
														"topic_id":   m.TopicID,
														"message_id": m.ID,
														"revision":   msgRev,
													}, "已交给心室继续探索", snap.activeRealmID, false, svc)
												}
											} else if len(activeThread.messages) > 1 && (activeThread.latestAssistant == nil || m.ID != activeThread.latestAssistant.ID) {
												qLbl := "引用这条"
												if isTargeted {
													qLbl = "取消指定"
												}
												qBtn := nsButton(c, ns, "ns-msg-quote-"+m.ID, "", qLbl, nsBtnGhost, true, snap.selfInboxSending || hasDraft)
												if !snap.selfInboxSending && !hasDraft && qBtn.Clicked() {
													if isTargeted {
														p.selfInboxPinnedReplyID = ""
													} else {
														p.selfInboxPinnedReplyID = m.ID
													}
												}
											}
										})
									}
									if snap.selfInboxErr != "" {
										nsBanner(c, ns, snap.selfInboxErr, "error")
									}
								})
							})

							// Reply Composer Dock
							if replyTarget != nil {
								submitReply := func() {
									txt := strings.TrimSpace(p.selfInboxReplyDraft)
									if txt == "" || snap.selfInboxSending {
										return
									}
									if p.selfInboxReplyCmdID == "" {
										p.selfInboxReplyCmdID = newSelfCommandID()
									}
									p.sendSelfInboxReply(p.selfInboxReplyCmdID, replyTarget.ID, p.selfInboxReplyDraft, p.selfInboxThreadID, svc)
								}
								ui.Column(c).
									FillWidth().
									Padding(12, 24, 16, 24).
									BorderWidth(1, 0, 0, 0).
									BorderColor(ns.hairlineSoft).
									Shrink(0).
									Children(func() {
										ui.Column(c).
											FillWidth().
											Radius(4).
											Background(ns.canvas).
											Border(1, ns.hairline).
											Gap(6).
											Padding(8, 10).
											Children(func() {
												nsTextArea(c, ns, "ns-inbox-reply-input", &p.selfInboxReplyDraft, fmt.Sprintf("回复「%s」…", activeThread.title), 58)
												ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
													hint := "仅沿当前话题继续"
													if activeThread.realmID != "" {
														hint = fmt.Sprintf("发往「%s」当前对话", activeScope)
													}
													ui.Text(c, hint).FontSize(11.5).TextColor(ns.inkSoft)
													if p.selfInboxPinnedReplyID != "" {
														rstBtn := nsButton(c, ns, "ns-inbox-unpin", "", "回复最新一条", nsBtnGhost, true, snap.selfInboxSending)
														if !snap.selfInboxSending && rstBtn.Clicked() {
															p.selfInboxPinnedReplyID = ""
														}
													}
													ui.Box(c).Grow(1)
													if hasDraft {
														clrBtn := nsButton(c, ns, "ns-inbox-clear", "", "清空", nsBtnGhost, true, snap.selfInboxSending)
														if !snap.selfInboxSending && clrBtn.Clicked() {
															p.selfInboxReplyDraft = ""
															p.selfInboxReplyCmdID = ""
														}
													}
													sendLbl := "发送回复"
													if snap.selfInboxSending {
														sendLbl = "发送中…"
													}
													canSend := !snap.selfInboxSending && hasDraft
													sendBtn := nsButton(c, ns, "ns-inbox-send", "", sendLbl, nsBtnPrimary, true, !canSend)
													if canSend && sendBtn.Clicked() {
														submitReply()
													}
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
