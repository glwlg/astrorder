package ops

import (
	"encoding/json"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type learningState struct {
	loaded        bool
	loading       bool
	scanning      bool
	busy          bool
	savingConfig  bool
	bootstrapping bool
	err           string
	status        string

	overview        api.LearningOverviewResponse
	topics          []api.LearningTopic
	bots            []api.BotSummary
	scheduleConfig  api.LearningScheduleConfig
	scheduleDraft   api.LearningScheduleConfig
	scheduleLoaded  bool
	scheduleDirty   bool
	scheduleTimeBuf string
	viewTab         string // "radar" | "review" | "mastered" | "history"
	statusFilter    string
	categoryFilter  string
	lookbackDays    int
	selectedTopicID string

	notesSyncID   string
	studyNotesBuf string
	reviewNoteBuf string
}

func defaultLearningScheduleConfig() api.LearningScheduleConfig {
	return api.LearningScheduleConfig{
		Enabled:             false,
		Weekday:             0,
		Time:                "20:00",
		LookbackDays:        7,
		MisfireCatchupHours: 48,
		NotifyDynamicIsland: true,
		SignalSources: api.LearningSignalSources{
			Sessions: true,
			Git:      true,
			Failures: true,
			Meetings: true,
		},
	}
}

func parseLearningScheduleConfig(raw map[string]any) (api.LearningScheduleConfig, bool) {
	if len(raw) == 0 {
		return defaultLearningScheduleConfig(), false
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return defaultLearningScheduleConfig(), false
	}
	cfg := defaultLearningScheduleConfig()
	if err := json.Unmarshal(b, &cfg); err != nil {
		return defaultLearningScheduleConfig(), false
	}
	if strings.TrimSpace(cfg.Time) == "" {
		cfg.Time = "20:00"
	}
	if cfg.LookbackDays <= 0 {
		cfg.LookbackDays = 7
	}
	return cfg, true
}

func (p *Page) loadLearning() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	stFilter := p.learning.statusFilter
	catFilter := p.learning.categoryFilter
	p.learning.loading = true
	p.learning.err = ""
	p.mu.Unlock()
	p.notify()

	go func(st, cat string) {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		ov, err := p.client.GetLearningOverview(ctx)
		if err != nil {
			errs = append(errs, "总览: "+err.Error())
		}
		topics, err := p.client.ListLearningTopics(ctx, st, cat)
		if err != nil {
			errs = append(errs, "主题: "+err.Error())
		}
		if len(topics) == 0 && len(ov.Topics) > 0 && st == "" && cat == "" {
			topics = ov.Topics
		}

		schedCfg, hasSched := parseLearningScheduleConfig(ov.Config)
		if !hasSched {
			if fetched, cErr := p.client.GetLearningConfig(ctx); cErr == nil {
				if strings.TrimSpace(fetched.Time) == "" {
					fetched.Time = "20:00"
				}
				if fetched.LookbackDays <= 0 {
					fetched.LookbackDays = 7
				}
				schedCfg = fetched
				hasSched = true
			}
		}
		bots, _ := p.client.ListBots(ctx)

		p.mu.Lock()
		p.learning.loading = false
		p.learning.loaded = true
		p.learning.overview = ov
		p.learning.topics = topics
		if len(bots) > 0 {
			p.learning.bots = bots
		}
		if hasSched || !p.learning.scheduleLoaded {
			p.learning.scheduleConfig = schedCfg
			if !p.learning.scheduleDirty || !p.learning.scheduleLoaded {
				p.learning.scheduleDraft = schedCfg
				p.learning.scheduleTimeBuf = nonEmpty(schedCfg.Time, "20:00")
				p.learning.scheduleDirty = false
			}
			p.learning.scheduleLoaded = true
		}
		p.badgeLearning = ov.Stats.DueReviewCount
		if p.learning.selectedTopicID == "" && len(topics) > 0 {
			p.learning.selectedTopicID = topics[0].ID
		}
		p.learning.err = strings.Join(errs, " | ")
		p.mu.Unlock()
		p.notify()
	}(stFilter, catFilter)
}

func (p *Page) bootstrapLearningMentorBot() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.learning.bootstrapping = true
	p.learning.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsLongCtx()
		defer cancel()
		resp, err := p.client.BootstrapLearningMentorBot(ctx, nil)
		p.mu.Lock()
		p.learning.bootstrapping = false
		if err != nil {
			p.learning.err = "创建/绑定成长导师 Bot 失败: " + err.Error()
		} else {
			botCopy := resp.Bot
			p.learning.overview.MentorBot = &botCopy
			cfg := resp.Config
			if strings.TrimSpace(cfg.Time) == "" {
				cfg.Time = "20:00"
			}
			if cfg.LookbackDays <= 0 {
				cfg.LookbackDays = 7
			}
			if cfg.MentorBotID == "" {
				cfg.MentorBotID = resp.Bot.ID
			}
			p.learning.scheduleConfig = cfg
			p.learning.scheduleDraft = cfg
			p.learning.scheduleTimeBuf = cfg.Time
			p.learning.scheduleLoaded = true
			p.learning.scheduleDirty = false
			if resp.Created {
				p.learning.status = "已一键创建并绑定官方成长导师 Bot：" + nonEmpty(resp.Bot.Name, resp.Bot.ID)
			} else {
				p.learning.status = "已自动绑定成长导师 Bot：" + nonEmpty(resp.Bot.Name, resp.Bot.ID)
			}
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("成长导师 Bot 已就绪", state.ToastSuccess)
			p.loadLearning()
			return
		}
		p.notify()
	}()
}

func (p *Page) saveLearningConfig(cfg api.LearningScheduleConfig) {
	if p.client == nil {
		return
	}
	cfg.Time = strings.TrimSpace(cfg.Time)
	if cfg.Time == "" {
		cfg.Time = "20:00"
	}
	if cfg.LookbackDays <= 0 {
		cfg.LookbackDays = 7
	}
	p.mu.Lock()
	p.learning.savingConfig = true
	p.learning.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		saved, err := p.client.UpdateLearningConfig(ctx, cfg)
		p.mu.Lock()
		p.learning.savingConfig = false
		if err != nil {
			p.learning.err = "保存每周定时扫描计划失败: " + err.Error()
		} else {
			if strings.TrimSpace(saved.Time) == "" {
				saved.Time = cfg.Time
			}
			p.learning.scheduleConfig = saved
			p.learning.scheduleDraft = saved
			p.learning.scheduleTimeBuf = saved.Time
			p.learning.scheduleLoaded = true
			p.learning.scheduleDirty = false
			p.learning.status = "已保存学习雷达定时计划与导师配置"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("定时扫描计划已保存", state.ToastSuccess)
			p.loadLearning()
			return
		}
		p.notify()
	}()
}

func (p *Page) deleteLearningTopic(id string) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.learning.busy = true
	p.learning.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.DeleteLearningTopic(ctx, id)
		p.mu.Lock()
		p.learning.busy = false
		if err != nil {
			p.learning.err = "删除学习主题失败: " + err.Error()
		} else {
			next := make([]api.LearningTopic, 0, len(p.learning.topics))
			for _, tp := range p.learning.topics {
				if tp.ID != id {
					next = append(next, tp)
				}
			}
			p.learning.topics = next
			if p.learning.selectedTopicID == id {
				p.learning.selectedTopicID = ""
				if len(next) > 0 {
					p.learning.selectedTopicID = next[0].ID
				}
			}
			p.learning.status = "已删除学习主题"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("学习主题已删除", state.ToastSuccess)
			p.loadLearning()
			return
		}
		p.notify()
	}()
}

func (p *Page) exportLearningProfile() {
	if p.client == nil {
		return
	}
	c := ui.Current()
	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		raw, err := p.client.ExportLearningProfile(ctx)
		if err != nil {
			p.mu.Lock()
			p.learning.err = "导出成长档案失败: " + err.Error()
			p.mu.Unlock()
			p.notify()
			return
		}
		if raw != "" && c != nil {
			c.Post(func() {
				c.WriteClipboard(raw)
			})
		}
		p.pushToast("成长档案 JSON 已复制到剪贴板", state.ToastSuccess)
	}()
}

func (p *Page) triggerLearningScan(days int) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.learning.scanning = true
	p.learning.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsLongCtx()
		defer cancel()
		run, err := p.client.TriggerLearningScan(ctx, days, "")
		p.mu.Lock()
		p.learning.scanning = false
		if err != nil {
			p.learning.err = "触发扫描失败: " + err.Error()
		} else {
			p.learning.overview.LatestRun = &run
			p.learning.status = fmt.Sprintf("学习雷达扫描已启动/完成 (%s · %s)", run.ID, run.Status)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("学习雷达扫描已触发", state.ToastSuccess)
			p.loadLearning()
			return
		}
		p.notify()
	}()
}

func (p *Page) updateLearningTopic(id string, patch map[string]any) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.learning.busy = true
	p.learning.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		updated, err := p.client.UpdateLearningTopic(ctx, id, patch)
		p.mu.Lock()
		p.learning.busy = false
		if err != nil {
			p.learning.err = "更新学习主题失败: " + err.Error()
		} else {
			p.replaceLearningTopicLocked(updated)
			p.learning.status = "已更新主题状态：" + nonEmpty(updated.Status, updated.ID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("学习主题已更新", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) startLearningStudy(id, mode string) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.learning.busy = true
	p.learning.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsLongCtx()
		defer cancel()
		res, err := p.client.StartLearningStudy(ctx, id, mode, "")
		sessKey := mapString(res, "session_key")
		agentID := mapString(res, "agent_id")
		sessionID := mapString(res, "session_id")
		p.mu.Lock()
		p.learning.busy = false
		if err != nil {
			p.learning.err = "启动学习会话失败: " + err.Error()
		} else {
			p.learning.status = "已启动引导学习会话 " + nonEmpty(sessKey, sessionID, id)
			for i := range p.learning.topics {
				if p.learning.topics[i].ID == id && sessKey != "" {
					p.learning.topics[i].StudySessionKey = sessKey
					p.learning.topics[i].Status = "learning"
				}
			}
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已启动引导学习会话", state.ToastSuccess)
			if p.cb.OnOpenSession != nil {
				if sessionID != "" {
					p.cb.OnOpenSession(agentID, sessionID)
				} else if sessKey != "" {
					p.openSessionKey(sessKey)
				}
			}
		}
		p.notify()
	}()
}

func (p *Page) submitLearningReview(id, outcome, notes string) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.learning.busy = true
	p.learning.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		updated, err := p.client.SubmitLearningReview(ctx, id, outcome, notes)
		p.mu.Lock()
		p.learning.busy = false
		if err != nil {
			p.learning.err = "提交复习结果失败: " + err.Error()
		} else {
			p.replaceLearningTopicLocked(updated)
			p.learning.status = fmt.Sprintf("已记录复习反馈 (%s) → %s", outcome, nonEmpty(updated.Status, "updated"))
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("复习进度已更新", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) replaceLearningTopicLocked(updated api.LearningTopic) {
	if updated.ID == "" {
		return
	}
	for i := range p.learning.topics {
		if p.learning.topics[i].ID == updated.ID {
			if updated.Title == "" {
				updated.Title = p.learning.topics[i].Title
			}
			p.learning.topics[i] = updated
			return
		}
	}
}

func (p *Page) renderLearningMentorOnboardingCard(
	pal theme.Palette,
	bots []api.BotSummary,
	sched api.LearningScheduleConfig,
	bootstrapping, savingConfig bool,
) {
	opsCard(pal, "lrn-mentor-onboarding-card", func() {
		opsSectionHeader(
			pal,
			"bot",
			"冷启动引导 · 绑定成长导师 Bot",
			"学习雷达由成长导师 Bot 深入读取真实源码、Git 提交与会话轨迹完成扫描与伴学，无需单独配置内置 LLM",
			func() {
				opsPill(pal, "待配置", pal.AmberSoft, pal.Amber)
			},
		)
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			bootBtn := opsButton(pal, "lrn-onboard-bootstrap-btn", "sparkles", "一键创建官方成长导师 Bot", true, bootstrapping || savingConfig)
			bootBtn.OnClick(func() {
				p.bootstrapLearningMentorBot()
			})
			schedBtn := opsButton(pal, "lrn-onboard-open-schedule", "clock", "配置每周定时扫描", false, false)
			schedBtn.OnClick(func() {
				p.mu.Lock()
				p.learning.viewTab = "history"
				p.mu.Unlock()
				p.bump()
			})
		})
		if len(bots) > 0 {
			ui.Column().Style(s.Width(s.Percent(100)), s.Gap(6)).Children(func() {
				ui.Text("或直接绑定已有 Bot：").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted))
				ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6)).Children(func() {
					for i, b := range bots {
						if i >= 6 {
							break
						}
						b := b
						lbl := nonEmpty(b.Name, b.Slug, b.ID)
						btn := opsChipButton(pal, "lrn-onboard-bind-"+b.ID, "绑定 "+lbl, sched.MentorBotID == b.ID)
						btn.OnClick(func() {
							next := sched
							next.MentorBotID = b.ID
							p.saveLearningConfig(next)
						})
					}
				})
			})
		}
	})
}

func (p *Page) renderLearningScheduleCard(
	pal theme.Palette,
	ov api.LearningOverviewResponse,
	bots []api.BotSummary,
	sched api.LearningScheduleConfig,
	savingConfig, bootstrapping bool,
) {
	weekdays := []struct {
		day   int
		label string
	}{
		{1, "周一"},
		{2, "周二"},
		{3, "周三"},
		{4, "周四"},
		{5, "周五"},
		{6, "周六"},
		{0, "周日"},
	}

	opsCard(pal, "lrn-schedule-card", func() {
		opsSectionHeader(
			pal,
			"clock",
			"每周定时扫描计划 & 成长导师 Bot",
			"配置非工作时段自动派发导师 Bot 静默整理知识盲区卡片",
			func() {
				if sched.Enabled {
					opsPill(pal, "定时已启用", pal.EmeraldSoft, pal.Emerald)
				} else {
					opsPill(pal, "定时已暂停", pal.WellBg, pal.Muted)
				}
			},
		)

		// Enable toggle + Next/Last run metadata
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			enBtn := opsChipButton(pal, "lrn-sched-toggle-enable", condStr(sched.Enabled, "自动扫描：已启用", "自动扫描：已暂停"), sched.Enabled)
			enBtn.OnClick(func() {
				p.mu.Lock()
				p.learning.scheduleDraft.Enabled = !p.learning.scheduleDraft.Enabled
				p.learning.scheduleDirty = true
				p.mu.Unlock()
				p.bump()
			})
			misfireOn := sched.MisfireCatchupHours > 0
			misfireBtn := opsChipButton(pal, "lrn-sched-misfire", "休眠错过 48h 内自动补跑", misfireOn)
			misfireBtn.OnClick(func() {
				p.mu.Lock()
				if p.learning.scheduleDraft.MisfireCatchupHours > 0 {
					p.learning.scheduleDraft.MisfireCatchupHours = 0
				} else {
					p.learning.scheduleDraft.MisfireCatchupHours = 48
				}
				p.learning.scheduleDirty = true
				p.mu.Unlock()
				p.bump()
			})
			islandBtn := opsChipButton(pal, "lrn-sched-island", "灵动岛温和提醒", sched.NotifyDynamicIsland)
			islandBtn.OnClick(func() {
				p.mu.Lock()
				p.learning.scheduleDraft.NotifyDynamicIsland = !p.learning.scheduleDraft.NotifyDynamicIsland
				p.learning.scheduleDirty = true
				p.mu.Unlock()
				p.bump()
			})
			if sched.NextRunAt != "" {
				opsPill(pal, "下次: "+formatCompactTime(sched.NextRunAt), pal.BlueSoft, pal.Blue)
			}
		})

		// Weekday picker
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("执行星期:").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoShrink(true))
			for _, wd := range weekdays {
				wd := wd
				chip := opsChipButton(pal, fmt.Sprintf("lrn-sched-wd-%d", wd.day), wd.label, sched.Weekday == wd.day)
				chip.OnClick(func() {
					p.mu.Lock()
					p.learning.scheduleDraft.Weekday = wd.day
					p.learning.scheduleDirty = true
					p.mu.Unlock()
					p.bump()
				})
			}
		})

		// Time + Lookback days
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text("本地时间:").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoShrink(true))
			opsTextInputOpts(pal, "lrn-sched-time", &p.learning.scheduleTimeBuf, "20:00", func(val string) {
				p.mu.Lock()
				p.learning.scheduleDraft.Time = strings.TrimSpace(val)
				p.learning.scheduleDirty = true
				p.mu.Unlock()
			}, nil).Style(s.Width(96))
			ui.Text("回溯窗口:").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoShrink(true))
			for _, d := range []int{7, 14, 30} {
				d := d
				chip := opsChipButton(pal, fmt.Sprintf("lrn-sched-lb-%d", d), fmt.Sprintf("近 %d 天", d), sched.LookbackDays == d)
				chip.OnClick(func() {
					p.mu.Lock()
					p.learning.scheduleDraft.LookbackDays = d
					p.learning.scheduleDirty = true
					p.mu.Unlock()
					p.bump()
				})
			}
		})

		// 4 Signal sources
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("采集信号源:").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoShrink(true))
			sessChip := opsChipButton(pal, "lrn-sig-sessions", "跨 Agent 会话", sched.SignalSources.Sessions)
			sessChip.OnClick(func() {
				p.mu.Lock()
				p.learning.scheduleDraft.SignalSources.Sessions = !p.learning.scheduleDraft.SignalSources.Sessions
				p.learning.scheduleDirty = true
				p.mu.Unlock()
				p.bump()
			})
			gitChip := opsChipButton(pal, "lrn-sig-git", "Git 提交", sched.SignalSources.Git)
			gitChip.OnClick(func() {
				p.mu.Lock()
				p.learning.scheduleDraft.SignalSources.Git = !p.learning.scheduleDraft.SignalSources.Git
				p.learning.scheduleDirty = true
				p.mu.Unlock()
				p.bump()
			})
			failChip := opsChipButton(pal, "lrn-sig-failures", "CI / 失败日志", sched.SignalSources.Failures)
			failChip.OnClick(func() {
				p.mu.Lock()
				p.learning.scheduleDraft.SignalSources.Failures = !p.learning.scheduleDraft.SignalSources.Failures
				p.learning.scheduleDirty = true
				p.mu.Unlock()
				p.bump()
			})
			mtgChip := opsChipButton(pal, "lrn-sig-meetings", "会议纪要", sched.SignalSources.Meetings)
			mtgChip.OnClick(func() {
				p.mu.Lock()
				p.learning.scheduleDraft.SignalSources.Meetings = !p.learning.scheduleDraft.SignalSources.Meetings
				p.learning.scheduleDirty = true
				p.mu.Unlock()
				p.bump()
			})
		})

		// Mentor Bot binding section
		ui.Column().Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(pal.WellBg), s.Padding(10, 12), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text("成长导师 Bot").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
				if ov.MentorBot != nil && ov.MentorBot.Name != "" {
					opsPill(pal, "当前已绑定: "+ov.MentorBot.Name, pal.VioletSoft, pal.Violet)
				} else if sched.MentorBotID != "" {
					opsPill(pal, "已选 ID: "+sched.MentorBotID, pal.VioletSoft, pal.Violet)
				} else {
					opsPill(pal, "未绑定导师 Bot", pal.AmberSoft, pal.Amber)
				}
				ui.Box().Style(s.Grow(1))
				bootBtn := opsButton(pal, "lrn-sched-bootstrap-bot", "sparkles", "一键创建官方导师 Bot", false, bootstrapping)
				bootBtn.OnClick(func() {
					p.bootstrapLearningMentorBot()
				})
			})
			if len(bots) > 0 {
				ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("切换绑定 Bot:").Style(s.FontSize(11), s.TextColor(pal.Muted), s.NoShrink(true))
					for _, b := range bots {
						b := b
						active := sched.MentorBotID == b.ID || (b.Slug != "" && sched.MentorBotID == b.Slug)
						chip := opsChipButton(pal, "lrn-sched-bot-"+b.ID, nonEmpty(b.Name, b.Slug, b.ID), active)
						chip.OnClick(func() {
							p.mu.Lock()
							p.learning.scheduleDraft.MentorBotID = b.ID
							p.learning.scheduleDirty = true
							p.mu.Unlock()
							p.bump()
						})
					}
				})
			}
		})

		// Save / Reset / Export actions
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			saveBtn := opsButton(pal, "lrn-sched-save", "check", "保存定时计划", true, savingConfig)
			saveBtn.OnClick(func() {
				p.mu.RLock()
				next := p.learning.scheduleDraft
				if t := strings.TrimSpace(p.learning.scheduleTimeBuf); t != "" {
					next.Time = t
				}
				p.mu.RUnlock()
				p.saveLearningConfig(next)
			})
			resetBtn := opsButton(pal, "lrn-sched-reset", "refresh", "重置修改", false, savingConfig)
			resetBtn.OnClick(func() {
				p.mu.Lock()
				p.learning.scheduleDraft = p.learning.scheduleConfig
				p.learning.scheduleTimeBuf = nonEmpty(p.learning.scheduleConfig.Time, "20:00")
				p.learning.scheduleDirty = false
				p.mu.Unlock()
				p.bump()
			})
			ui.Box().Style(s.Grow(1))
			exportBtn := opsButton(pal, "lrn-export-profile", "download", "导出成长档案 JSON", false, false)
			exportBtn.OnClick(func() {
				p.exportLearningProfile()
			})
		})
	})
}

func condStr(cond bool, t, f string) string {
	if cond {
		return t
	}
	return f
}

func (p *Page) renderLearning(pal theme.Palette) {
	p.mu.RLock()
	scanning := p.learning.scanning
	busy := p.learning.busy
	savingConfig := p.learning.savingConfig
	bootstrapping := p.learning.bootstrapping
	errMsg := p.learning.err
	statusMsg := p.learning.status
	ov := p.learning.overview
	topics := append([]api.LearningTopic(nil), p.learning.topics...)
	bots := append([]api.BotSummary(nil), p.learning.bots...)
	sched := p.learning.scheduleDraft
	if !p.learning.scheduleLoaded {
		sched = defaultLearningScheduleConfig()
		if parsed, ok := parseLearningScheduleConfig(ov.Config); ok {
			sched = parsed
		}
	}
	viewTab := nonEmpty(p.learning.viewTab, "radar")
	stFilter := p.learning.statusFilter
	catFilter := p.learning.categoryFilter
	lookback := p.learning.lookbackDays
	selID := p.learning.selectedTopicID
	p.mu.RUnlock()

	if !p.inUnifiedView && !p.compactMode {
		opsPageHeroHeader(
			pal, "lrn-hero-header", "learning", "brain",
			"学习雷达",
			"自动识别近期工作中的黑盒代码、高频摩擦与失败模式，驱动间隔复习与导师引导学习",
			func() {
				if ov.MentorBot != nil && ov.MentorBot.Name != "" {
					opsPill(pal, "导师: "+ov.MentorBot.Name, pal.VioletSoft, pal.Violet)
				}
			},
			func() {
				refBtn := opsButton(pal, "lrn-top-refresh", "refresh", "刷新", false, scanning)
				refBtn.OnClick(func() {
					p.loadLearning()
				})
			},
		)
	}

	// 4 View Tabs matching LearningRadarPage.tsx (盲区雷达 | 复习队列 | 已掌握档案 | 定时与历史)
	ui.Row().Key("lrn-view-tabs").Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
		opsSegmentedWell(pal, "lrn-tabs-well", func() {
			for _, tb := range []struct{ id, label string }{
				{"radar", "盲区雷达"},
				{"review", fmt.Sprintf("复习队列 (%d)", ov.Stats.DueReviewCount)},
				{"mastered", fmt.Sprintf("已掌握档案 (%d)", ov.Stats.MasteredCount)},
				{"history", fmt.Sprintf("定时与历史 (%d)", len(ov.Runs))},
			} {
				tb := tb
				seg := opsSegItem(pal, "lrn-vtab-"+tb.id, tb.label, viewTab == tb.id)
				seg.OnClick(func() {
					p.mu.Lock()
					p.learning.viewTab = tb.id
					p.mu.Unlock()
					p.bump()
				})
			}
		})
	})

	opsErrorBanner(pal, errMsg, func() { p.loadLearning() })
	opsStatusBanner(pal, statusMsg)

	// DL-04: Cold-start Mentor Bot onboarding banner when no Mentor Bot is bound yet.
	if ov.MentorBot == nil && strings.TrimSpace(sched.MentorBotID) == "" {
		p.renderLearningMentorOnboardingCard(pal, bots, sched, bootstrapping, savingConfig)
	}

	// Overview KPI Strip
	ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(10)).Children(func() {
		opsStatTile(pal, "lrn-kpi-pending", "待探索主题", fmt.Sprintf("%d", ov.Stats.PendingCount), fmt.Sprintf("本周新增 %d", ov.Stats.WeeklyNewCount), pal.Orange)
		opsStatTile(pal, "lrn-kpi-due", "待间隔复习", fmt.Sprintf("%d", ov.Stats.DueReviewCount), "艾宾浩斯复习到期", condColor(ov.Stats.DueReviewCount > 0, pal.Amber, pal.Emerald))
		opsStatTile(pal, "lrn-kpi-learning", "学习中", fmt.Sprintf("%d", ov.Stats.LearningCount), fmt.Sprintf("覆盖 %d 个项目", ov.Stats.ProjectCount), pal.Blue)
		opsStatTile(pal, "lrn-kpi-mastered", "已掌握", fmt.Sprintf("%d", ov.Stats.MasteredCount), fmt.Sprintf("黑盒 %d · 摩擦 %d", ov.Stats.BlackboxCount, ov.Stats.FrictionCount), pal.Emerald)
	})

	// Scan Control & Filter Card
	opsCard(pal, "lrn-controls-card", func() {
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("回溯周期:").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoShrink(true))
			for _, d := range []int{3, 7, 14} {
				d := d
				chip := opsChipButton(pal, fmt.Sprintf("lrn-days-%d", d), fmt.Sprintf("近 %d 天", d), lookback == d)
				chip.OnClick(func() {
					p.mu.Lock()
					p.learning.lookbackDays = d
					p.mu.Unlock()
					p.bump()
				})
			}
			scanBtn := opsButton(pal, "lrn-scan-btn", "sparkles", "触发雷达扫描", true, scanning)
			scanBtn.OnClick(func() {
				p.triggerLearningScan(lookback)
			})
			if ov.ActiveRun != nil && ov.ActiveRun.SessionKey != "" && p.cb.OnOpenSession != nil {
				runJump := opsButton(pal, "lrn-active-run-jump", "external-link", "查看运行中扫描会话", false, false)
				runJump.OnClick(func() {
					p.openSessionKey(ov.ActiveRun.SessionKey)
				})
			}
			if ov.LatestRun != nil {
				opsStatusBadge(pal, ov.LatestRun.Status)
				opsPill(pal, fmt.Sprintf("证据 %d · 新主题 %d", ov.LatestRun.EvidenceCount, ov.LatestRun.NewTopicsCount), pal.WellBg, pal.Muted)
			}
			if ov.MentorBot != nil && ov.MentorBot.Name != "" {
				opsPill(pal, "导师: "+ov.MentorBot.Name, pal.VioletSoft, pal.Violet)
			}
		})

		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("状态:").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
			for _, opt := range []struct{ id, label string }{
				{"", "全部"},
				{"open", "待学习"},
				{"learning", "学习中"},
				{"review_due", "待复习"},
				{"mastered", "已掌握"},
				{"snoozed", "已延后"},
				{"dismissed", "已忽略"},
			} {
				opt := opt
				chip := opsChipButton(pal, "lrn-st-"+opt.id, opt.label, stFilter == opt.id)
				chip.OnClick(func() {
					p.mu.Lock()
					p.learning.statusFilter = opt.id
					p.mu.Unlock()
					p.loadLearning()
				})
			}
			ui.Text("分类:").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.Padding(0, 0, 0, 8), s.NoShrink(true))
			for _, opt := range []struct{ id, label string }{
				{"", "全部"},
				{"blackbox_code", "黑盒代码"},
				{"recurring_friction", "高频摩擦"},
				{"failure_pattern", "失败模式"},
				{"new_domain", "新领域"},
			} {
				opt := opt
				chip := opsChipButton(pal, "lrn-cat-"+opt.id, opt.label, catFilter == opt.id)
				chip.OnClick(func() {
					p.mu.Lock()
					p.learning.categoryFilter = opt.id
					p.mu.Unlock()
					p.loadLearning()
				})
			}
		})
	})

	if viewTab == "history" {
		// DL-04: Weekly Schedule Config + Mentor Bot binding card
		p.renderLearningScheduleCard(pal, ov, bots, sched, savingConfig, bootstrapping)

		opsCard(pal, "lrn-runs-card", func() {
			opsSectionHeader(pal, "clock", "雷达扫描历史记录", fmt.Sprintf("最近 %d 次扫描", len(ov.Runs)), nil)
			if len(ov.Runs) == 0 && ov.LatestRun == nil {
				opsEmptyState(pal, "clock", "暂无扫描历史记录", "绑定导师 Bot 后点击上方「触发雷达扫描」执行首次工作区知识盲区扫描")
				return
			}
			runs := ov.Runs
			if len(runs) == 0 && ov.LatestRun != nil {
				runs = []api.LearningScanRun{*ov.LatestRun}
			}
			ui.Column().Style(s.Width(s.Percent(100)), s.Gap(6)).Children(func() {
				for _, run := range runs {
					run := run
					trigLbl := "手动触发"
					if run.Trigger == "scheduled" {
						trigLbl = "每周定时"
					} else if run.Trigger == "agent" {
						trigLbl = "Agent 触发"
					}
					ui.Column().Key("lrn-run-"+run.ID).Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border), s.Padding(9, 12), s.Gap(4)).Children(func() {
						ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
							opsStatusBadge(pal, nonEmpty(run.Status, "completed"))
							opsPill(pal, trigLbl, pal.WellBg, pal.Muted)
							ui.Text(run.ID).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
							opsPill(pal, fmt.Sprintf("证据 %d · 新主题 %d", run.EvidenceCount, run.NewTopicsCount), pal.WellBg, pal.Muted)
							ui.Box().Style(s.Grow(1))
							if run.SessionKey != "" && p.cb.OnOpenSession != nil {
								jumpBtn := opsButton(pal, "lrn-run-sess-"+run.ID, "external-link", "进入会话", false, false)
								jumpBtn.OnClick(func() {
									p.openSessionKey(run.SessionKey)
								})
							}
							ui.Text(formatCompactTime(nonEmpty(run.FinishedAt, run.StartedAt))).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Subtle))
						})
						if run.Summary != "" {
							ui.Text(run.Summary).Style(s.FontSize(11.5), s.TextColor(pal.Muted))
						}
						if run.Error != "" {
							ui.Text("错误: "+run.Error).Style(s.FontSize(11.5), s.TextColor(pal.Red))
						}
					})
				}
			})
		})
		return
	}

	// Filter topics according to selected view tab (盲区雷达 / 复习队列 / 已掌握档案)
	visibleTopics := make([]api.LearningTopic, 0, len(topics))
	for _, tp := range topics {
		switch viewTab {
		case "review":
			if strings.EqualFold(tp.Status, "review_due") {
				visibleTopics = append(visibleTopics, tp)
			}
		case "mastered":
			if strings.EqualFold(tp.Status, "mastered") {
				visibleTopics = append(visibleTopics, tp)
			}
		default:
			visibleTopics = append(visibleTopics, tp)
		}
	}

	// Master-Detail Split
	var selected *api.LearningTopic
	for i := range visibleTopics {
		if visibleTopics[i].ID == selID {
			selected = &visibleTopics[i]
			break
		}
	}
	if selected == nil && len(visibleTopics) > 0 {
		selected = &visibleTopics[0]
	}

	if selected != nil && p.learning.notesSyncID != selected.ID {
		p.learning.notesSyncID = selected.ID
		p.learning.studyNotesBuf = selected.StudyNotes
	}

	ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(12)).Children(func() {
		// Left Topic List
		ui.Column().Style(s.Width(340), s.MinWidth(280), s.Grow(1)).Children(func() {
			opsCard(pal, "lrn-topics-card", func() {
				opsSectionHeader(pal, "brain", "知识主题列表", fmt.Sprintf("匹配 %d 个主题", len(visibleTopics)), nil)
				if len(visibleTopics) == 0 {
					opsEmptyState(pal, "brain", "暂无匹配的学习主题", "点击「触发雷达扫描」分析近期会话与代码提交")
				} else {
					ui.Column().Style(s.Width(s.Percent(100)), s.Gap(6)).Children(func() {
						for _, tp := range visibleTopics {
							tp := tp
							isSel := selected != nil && selected.ID == tp.ID
							card := ui.Column().
								Key("lrn-topic-"+tp.ID).
								Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(condColor(isSel, pal.SelectedBg, pal.CardActive)), s.BorderWidth(1), s.BorderColor(condColor(isSel, pal.Orange, pal.Border)), s.Padding(9, 11), s.Gap(5), s.Cursor(s.CursorPointer))
							card.Children(func() {
								ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
									if tp.Priority != "" {
										opsStatusBadge(pal, tp.Priority)
									}
									if tp.Status != "" {
										opsStatusBadge(pal, tp.Status)
									}
									if tp.Category != "" {
										opsPill(pal, tp.Category, pal.WellBg, pal.Muted)
									}
								})
								ui.Text(nonEmpty(tp.Title, tp.ID)).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
								meta := fmt.Sprintf("约 %d 分钟 · 出现 %d 次", tp.EstimatedMinutes, tp.OccurrenceCount)
								if tp.ProjectName != "" {
									meta = tp.ProjectName + " · " + meta
								}
								ui.Text(meta).Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"))
							})
							card.OnClick(func() {
								p.mu.Lock()
								p.learning.selectedTopicID = tp.ID
								p.mu.Unlock()
								p.bump()
							})
						}
					})
				}
			})
		})

		// Right Topic Detail, Study Session & Review Submission
		ui.Column().Style(s.Grow(2), s.MinWidth(360)).Children(func() {
			opsCard(pal, "lrn-detail-card", func() {
				if selected == nil {
					opsEmptyState(pal, "brain", "请选择学习主题", "从左侧列表选择主题查看关键知识点、证据链并提交间隔复习")
					return
				}
				tp := *selected
				opsSectionHeader(pal, "target", nonEmpty(tp.Title, tp.ID), nonEmpty(tp.Workspace, tp.ProjectName), func() {
					opsStatusBadge(pal, nonEmpty(tp.Status, "open"))
				})

				if tp.WhyNow != "" {
					ui.Column().Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(pal.WellBg), s.Padding(9, 11), s.Gap(3)).Children(func() {
						ui.Text("为什么现在需要掌握").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.Orange))
						ui.Text(tp.WhyNow).Style(s.FontSize(12), s.TextColor(pal.Ink))
					})
				}

				if len(tp.KeyPoints) > 0 {
					ui.Column().Style(s.Width(s.Percent(100)), s.Gap(4)).Children(func() {
						ui.Text("核心要点").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted))
						for i, kp := range tp.KeyPoints {
							ui.Textf("%d. %s", i+1, kp).Style(s.FontSize(12), s.TextColor(pal.Ink))
						}
					})
				}

				if len(tp.Evidence) > 0 {
					ui.Column().Style(s.Width(s.Percent(100)), s.Gap(5)).Children(func() {
						ui.Text("真实证据链").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted))
						for i, ev := range tp.Evidence {
							ui.Column().Key(fmt.Sprintf("lrn-ev-%d", i)).Style(s.Width(s.Percent(100)), s.Radius(6), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border), s.Padding(7, 9), s.Gap(2)).Children(func() {
								ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
									opsPill(pal, nonEmpty(ev.Kind, "evidence"), pal.BlueSoft, pal.Blue)
									ui.Text(nonEmpty(ev.Label, ev.FilePath)).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
								})
								if ev.Snippet != "" {
									ui.Text(ev.Snippet).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Muted))
								}
							})
						}
					})
				}

				// Study Session + Quick Status Actions
				ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					studyBtn := opsButton(pal, "lrn-start-study", "chat", "启动学习会话", true, busy)
					studyBtn.OnClick(func() {
						p.startLearningStudy(tp.ID, "quick")
					})
					if tp.StudySessionKey != "" && p.cb.OnOpenSession != nil {
						openBtn := opsButton(pal, "lrn-open-sess", "external-link", "继续已有会话", false, false)
						openBtn.OnClick(func() {
							p.openSessionKey(tp.StudySessionKey)
						})
					}
					if tp.Status == "snoozed" || tp.Status == "dismissed" || tp.Status == "mastered" {
						restoreBtn := opsButton(pal, "lrn-mark-restore", "refresh", "恢复学习", false, busy)
						restoreBtn.OnClick(func() {
							p.updateLearningTopic(tp.ID, map[string]any{"status": "open"})
						})
					} else {
						masterBtn := opsButton(pal, "lrn-mark-mastered", "check-circle", "标记已掌握", false, busy)
						masterBtn.OnClick(func() {
							p.updateLearningTopic(tp.ID, map[string]any{"status": "mastered"})
						})
						snoozeBtn := opsButton(pal, "lrn-mark-snooze", "clock", "延后学习", false, busy)
						snoozeBtn.OnClick(func() {
							p.updateLearningTopic(tp.ID, map[string]any{"status": "snoozed"})
						})
						dismissBtn := opsButton(pal, "lrn-mark-dismiss", "x", "忽略主题", false, busy)
						dismissBtn.OnClick(func() {
							p.updateLearningTopic(tp.ID, map[string]any{"status": "dismissed"})
						})
					}
					delBtn := opsDangerButton(pal, "lrn-mark-delete", "trash", "删除", busy)
					delBtn.OnClick(func() {
						p.deleteLearningTopic(tp.ID)
					})
				})

				// Study Notes
				ui.Column().Style(s.Width(s.Percent(100)), s.Gap(6)).Children(func() {
					ui.Text("学习笔记").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted))
					opsTextArea(
						pal, "lrn-notes-ta", &p.learning.studyNotesBuf,
						"记录关键理解、踩坑复盘与实践结论…",
						s.Width(s.Percent(100)), s.MinHeight(58), s.MaxHeight(120), s.Padding(7, 9), s.FontSize(12), s.TextColor(pal.Ink), s.PlaceholderColor(pal.Subtle), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border), s.Radius(7),
					)
					saveNoteBtn := opsButton(pal, "lrn-save-note", "check", "保存笔记", false, busy)
					saveNoteBtn.OnClick(func() {
						p.updateLearningTopic(tp.ID, map[string]any{"study_notes": strings.TrimSpace(p.learning.studyNotesBuf)})
					})
				})

				// Spaced Repetition Review Submission
				ui.Column().
					Key("lrn-review-box").
					Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(pal.WellBg), s.Padding(10, 12), s.Gap(8)).
					Children(func() {
						ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
							ui.Text("间隔复习提交").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
							opsPill(pal, fmt.Sprintf("Stage %d · 间隔 %dd", tp.Review.Stage, tp.Review.IntervalDays), pal.CardBg, pal.Muted)
							opsPill(pal, fmt.Sprintf("通过 %d / 模糊 %d", tp.Review.PassCount, tp.Review.FuzzyCount), pal.EmeraldSoft, pal.Emerald)
						})
						opsTextInput(pal, "lrn-review-note", &p.learning.reviewNoteBuf, "输入本次复习小结（可选）").Style(s.Width(s.Percent(100)))
						ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
							passBtn := opsButton(pal, "lrn-rev-pass", "check", "复习通过", true, busy)
							passBtn.OnClick(func() {
								note := strings.TrimSpace(p.learning.reviewNoteBuf)
								p.learning.reviewNoteBuf = ""
								p.submitLearningReview(tp.ID, "remembered", note)
							})
							fuzzyBtn := opsButton(pal, "lrn-rev-fuzzy", "clock", "略有模糊", false, busy)
							fuzzyBtn.OnClick(func() {
								note := strings.TrimSpace(p.learning.reviewNoteBuf)
								p.learning.reviewNoteBuf = ""
								p.submitLearningReview(tp.ID, "fuzzy", note)
							})
							masteredBtn := opsButton(pal, "lrn-rev-mastered", "check-circle", "完全掌握", false, busy)
							masteredBtn.OnClick(func() {
								note := strings.TrimSpace(p.learning.reviewNoteBuf)
								p.learning.reviewNoteBuf = ""
								p.submitLearningReview(tp.ID, "mastered", note)
							})
						})
					})
			})
		})
	})
}
