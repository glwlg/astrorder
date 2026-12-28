package ops

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type learningState struct {
	loaded   bool
	loading  bool
	scanning bool
	busy     bool
	err      string
	status   string

	overview        api.LearningOverviewResponse
	topics          []api.LearningTopic
	viewTab         string // "radar" | "review" | "mastered" | "history"
	statusFilter    string
	categoryFilter  string
	lookbackDays    int
	selectedTopicID string

	notesSyncID   string
	studyNotesBuf string
	reviewNoteBuf string
}

func (p *Page) loadLearning(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	stFilter := p.learning.statusFilter
	catFilter := p.learning.categoryFilter
	p.learning.loading = true
	p.learning.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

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

		p.mu.Lock()
		p.learning.loading = false
		p.learning.loaded = true
		p.learning.overview = ov
		p.learning.topics = topics
		p.badgeLearning = ov.Stats.DueReviewCount
		if p.learning.selectedTopicID == "" && len(topics) > 0 {
			p.learning.selectedTopicID = topics[0].ID
		}
		p.learning.err = strings.Join(errs, " | ")
		p.mu.Unlock()
		invalidateSafe(svc)
	}(stFilter, catFilter)
}

func (p *Page) triggerLearningScan(days int, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.learning.scanning = true
	p.learning.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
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
			p.loadLearning(svc)
			return
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) updateLearningTopic(id string, patch map[string]any, svc ui.Services) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.learning.busy = true
	p.learning.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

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
		invalidateSafe(svc)
	}()
}

func (p *Page) startLearningStudy(id, mode string, svc ui.Services) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.learning.busy = true
	p.learning.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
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
		invalidateSafe(svc)
	}()
}

func (p *Page) submitLearningReview(id, outcome, notes string, svc ui.Services) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.learning.busy = true
	p.learning.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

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
		invalidateSafe(svc)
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

func (p *Page) renderLearning(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	scanning := p.learning.scanning
	busy := p.learning.busy
	errMsg := p.learning.err
	statusMsg := p.learning.status
	ov := p.learning.overview
	topics := append([]api.LearningTopic(nil), p.learning.topics...)
	viewTab := nonEmpty(p.learning.viewTab, "radar")
	stFilter := p.learning.statusFilter
	catFilter := p.learning.categoryFilter
	lookback := p.learning.lookbackDays
	selID := p.learning.selectedTopicID
	p.mu.RUnlock()

	if !p.inUnifiedView && !p.compactMode {
		opsPageHeroHeader(
			c, pal, "lrn-hero-header", "learning", "brain",
			"学习雷达",
			"自动识别近期工作中的黑盒代码、高频摩擦与失败模式，驱动间隔复习与导师引导学习",
			func() {
				if ov.MentorBot != nil && ov.MentorBot.Name != "" {
					opsPill(c, pal, "导师: "+ov.MentorBot.Name, pal.VioletSoft, pal.Violet)
				}
			},
			func() {
				refBtn := opsButton(c, pal, "lrn-top-refresh", "refresh", "刷新", false, scanning)
				if refBtn.Clicked() {
					p.loadLearning(svc)
				}
			},
		)
	}

	// 4 View Tabs matching LearningRadarPage.tsx (盲区雷达 | 复习队列 | 已掌握档案 | 定时与历史)
	ui.Row(c).Key("lrn-view-tabs").WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
		opsSegmentedWell(c, pal, "lrn-tabs-well", func() {
			for _, tb := range []struct{ id, label string }{
				{"radar", "盲区雷达"},
				{"review", fmt.Sprintf("复习队列 (%d)", ov.Stats.DueReviewCount)},
				{"mastered", fmt.Sprintf("已掌握档案 (%d)", ov.Stats.MasteredCount)},
				{"history", fmt.Sprintf("定时与历史 (%d)", len(ov.Runs))},
			} {
				tb := tb
				seg := opsSegItem(c, pal, "lrn-vtab-"+tb.id, tb.label, viewTab == tb.id)
				if seg.Clicked() {
					p.mu.Lock()
					p.learning.viewTab = tb.id
					p.mu.Unlock()
				}
			}
		})
	})

	opsErrorBanner(c, pal, errMsg, func() { p.loadLearning(svc) })
	opsStatusBanner(c, pal, statusMsg)

	// Overview KPI Strip
	ui.Row(c).WidthPercent(100).Wrap().Gap(10).Children(func() {
		opsStatTile(c, pal, "lrn-kpi-pending", "待探索主题", fmt.Sprintf("%d", ov.Stats.PendingCount), fmt.Sprintf("本周新增 %d", ov.Stats.WeeklyNewCount), pal.Orange)
		opsStatTile(c, pal, "lrn-kpi-due", "待间隔复习", fmt.Sprintf("%d", ov.Stats.DueReviewCount), "艾宾浩斯复习到期", condColor(ov.Stats.DueReviewCount > 0, pal.Amber, pal.Emerald))
		opsStatTile(c, pal, "lrn-kpi-learning", "学习中", fmt.Sprintf("%d", ov.Stats.LearningCount), fmt.Sprintf("覆盖 %d 个项目", ov.Stats.ProjectCount), pal.Blue)
		opsStatTile(c, pal, "lrn-kpi-mastered", "已掌握", fmt.Sprintf("%d", ov.Stats.MasteredCount), fmt.Sprintf("黑盒 %d · 摩擦 %d", ov.Stats.BlackboxCount, ov.Stats.FrictionCount), pal.Emerald)
	})

	// Scan Control & Filter Card
	opsCard(c, pal, "lrn-controls-card", func() {
		ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "回溯周期:").FontSize(12).Bold().TextColor(pal.Muted).Shrink(0)
			for _, d := range []int{3, 7, 14} {
				d := d
				chip := opsChipButton(c, pal, fmt.Sprintf("lrn-days-%d", d), fmt.Sprintf("近 %d 天", d), lookback == d)
				if chip.Clicked() {
					p.mu.Lock()
					p.learning.lookbackDays = d
					p.mu.Unlock()
				}
			}
			scanBtn := opsButton(c, pal, "lrn-scan-btn", "sparkles", "触发雷达扫描", true, scanning)
			if scanBtn.Clicked() {
				p.triggerLearningScan(lookback, svc)
			}
			if ov.LatestRun != nil {
				opsStatusBadge(c, pal, ov.LatestRun.Status)
				opsPill(c, pal, fmt.Sprintf("证据 %d · 新主题 %d", ov.LatestRun.EvidenceCount, ov.LatestRun.NewTopicsCount), pal.WellBg, pal.Muted)
			}
			if ov.MentorBot != nil && ov.MentorBot.Name != "" {
				opsPill(c, pal, "导师: "+ov.MentorBot.Name, pal.VioletSoft, pal.Violet)
			}
		})

		ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "状态:").FontSize(11.5).TextColor(pal.Muted).Shrink(0)
			for _, opt := range []struct{ id, label string }{
				{"", "全部"},
				{"open", "待学习"},
				{"learning", "学习中"},
				{"review_due", "待复习"},
				{"mastered", "已掌握"},
			} {
				opt := opt
				chip := opsChipButton(c, pal, "lrn-st-"+opt.id, opt.label, stFilter == opt.id)
				if chip.Clicked() {
					p.mu.Lock()
					p.learning.statusFilter = opt.id
					p.mu.Unlock()
					p.loadLearning(svc)
				}
			}
			ui.Text(c, "分类:").FontSize(11.5).TextColor(pal.Muted).PaddingLeft(8).Shrink(0)
			for _, opt := range []struct{ id, label string }{
				{"", "全部"},
				{"blackbox_code", "黑盒代码"},
				{"recurring_friction", "高频摩擦"},
				{"failure_pattern", "失败模式"},
				{"new_domain", "新领域"},
			} {
				opt := opt
				chip := opsChipButton(c, pal, "lrn-cat-"+opt.id, opt.label, catFilter == opt.id)
				if chip.Clicked() {
					p.mu.Lock()
					p.learning.categoryFilter = opt.id
					p.mu.Unlock()
					p.loadLearning(svc)
				}
			}
		})
	})

	if viewTab == "history" {
		opsCard(c, pal, "lrn-runs-card", func() {
			opsSectionHeader(c, pal, "clock", "雷达扫描历史记录", fmt.Sprintf("最近 %d 次扫描", len(ov.Runs)), nil)
			if len(ov.Runs) == 0 && ov.LatestRun == nil {
				opsEmptyState(c, pal, "clock", "暂无扫描历史记录", "点击上方「触发雷达扫描」执行首次工作区知识盲区扫描")
				return
			}
			runs := ov.Runs
			if len(runs) == 0 && ov.LatestRun != nil {
				runs = []api.LearningScanRun{*ov.LatestRun}
			}
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				for _, run := range runs {
					run := run
					ui.Row(c).Key("lrn-run-"+run.ID).WidthPercent(100).Radius(8).Background(pal.CardActive).Border(1, pal.Border).Padding(9, 12).Gap(8).AlignItems(ui.Center).Children(func() {
						opsStatusBadge(c, pal, nonEmpty(run.Status, "completed"))
						ui.Text(c, run.ID).Font("monospace").FontSize(12).Bold().TextColor(pal.Ink)
						opsPill(c, pal, fmt.Sprintf("证据 %d · 新主题 %d", run.EvidenceCount, run.NewTopicsCount), pal.WellBg, pal.Muted)
						ui.Box(c).Grow(1)
						ui.Text(c, formatCompactTime(nonEmpty(run.FinishedAt, run.StartedAt))).Font("monospace").FontSize(11).TextColor(pal.Subtle)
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

	ui.Row(c).WidthPercent(100).Wrap().Gap(12).Children(func() {
		// Left Topic List
		ui.Column(c).Width(340).MinWidth(280).Grow(1).Children(func() {
			opsCard(c, pal, "lrn-topics-card", func() {
				opsSectionHeader(c, pal, "brain", "知识主题列表", fmt.Sprintf("匹配 %d 个主题", len(visibleTopics)), nil)
				if len(visibleTopics) == 0 {
					opsEmptyState(c, pal, "brain", "暂无匹配的学习主题", "点击「触发雷达扫描」分析近期会话与代码提交")
				} else {
					ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
						for _, tp := range visibleTopics {
							tp := tp
							isSel := selected != nil && selected.ID == tp.ID
							card := ui.Column(c).
								Key("lrn-topic-"+tp.ID).
								WidthPercent(100).
								Radius(8).
								Background(condColor(isSel, pal.SelectedBg, pal.CardActive)).
								Border(1, condColor(isSel, pal.Orange, pal.Border)).
								Padding(9, 11).
								Gap(5).
								Cursor(ui.CursorPointer)
							card.Children(func() {
								ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
									if tp.Priority != "" {
										opsStatusBadge(c, pal, tp.Priority)
									}
									if tp.Status != "" {
										opsStatusBadge(c, pal, tp.Status)
									}
									if tp.Category != "" {
										opsPill(c, pal, tp.Category, pal.WellBg, pal.Muted)
									}
								})
								ui.Text(c, nonEmpty(tp.Title, tp.ID)).FontSize(12.5).Bold().TextColor(pal.Ink).Wrap()
								meta := fmt.Sprintf("约 %d 分钟 · 出现 %d 次", tp.EstimatedMinutes, tp.OccurrenceCount)
								if tp.ProjectName != "" {
									meta = tp.ProjectName + " · " + meta
								}
								ui.Text(c, meta).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
							})
							if card.Clicked() {
								p.mu.Lock()
								p.learning.selectedTopicID = tp.ID
								p.mu.Unlock()
							}
						}
					})
				}
			})
		})

		// Right Topic Detail, Study Session & Review Submission
		ui.Column(c).Grow(2).MinWidth(360).Children(func() {
			opsCard(c, pal, "lrn-detail-card", func() {
				if selected == nil {
					opsEmptyState(c, pal, "brain", "请选择学习主题", "从左侧列表选择主题查看关键知识点、证据链并提交间隔复习")
					return
				}
				tp := *selected
				opsSectionHeader(c, pal, "target", nonEmpty(tp.Title, tp.ID), nonEmpty(tp.Workspace, tp.ProjectName), func() {
					opsStatusBadge(c, pal, nonEmpty(tp.Status, "open"))
				})

				if tp.WhyNow != "" {
					ui.Column(c).WidthPercent(100).Radius(8).Background(pal.WellBg).Padding(9, 11).Gap(3).Children(func() {
						ui.Text(c, "为什么现在需要掌握").FontSize(11).Bold().TextColor(pal.Orange)
						ui.Text(c, tp.WhyNow).FontSize(12).TextColor(pal.Ink).Wrap()
					})
				}

				if len(tp.KeyPoints) > 0 {
					ui.Column(c).WidthPercent(100).Gap(4).Children(func() {
						ui.Text(c, "核心要点").FontSize(11.5).Bold().TextColor(pal.Muted)
						for i, kp := range tp.KeyPoints {
							ui.Text(c, fmt.Sprintf("%d. %s", i+1, kp)).FontSize(12).TextColor(pal.Ink).Wrap()
						}
					})
				}

				if len(tp.Evidence) > 0 {
					ui.Column(c).WidthPercent(100).Gap(5).Children(func() {
						ui.Text(c, "真实证据链").FontSize(11.5).Bold().TextColor(pal.Muted)
						for i, ev := range tp.Evidence {
							ui.Column(c).Key(fmt.Sprintf("lrn-ev-%d", i)).WidthPercent(100).Radius(6).Background(pal.CardActive).Border(1, pal.Border).Padding(7, 9).Gap(2).Children(func() {
								ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
									opsPill(c, pal, nonEmpty(ev.Kind, "evidence"), pal.BlueSoft, pal.Blue)
									ui.Text(c, nonEmpty(ev.Label, ev.FilePath)).FontSize(11.5).Bold().TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
								})
								if ev.Snippet != "" {
									ui.Text(c, ev.Snippet).Font("monospace").FontSize(11).TextColor(pal.Muted).Wrap()
								}
							})
						}
					})
				}

				// Study Session + Quick Status Actions
				ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					studyBtn := opsButton(c, pal, "lrn-start-study", "chat", "启动学习会话", true, busy)
					if studyBtn.Clicked() {
						p.startLearningStudy(tp.ID, "quick", svc)
					}
					if tp.StudySessionKey != "" && p.cb.OnOpenSession != nil {
						openBtn := opsButton(c, pal, "lrn-open-sess", "external-link", "继续已有会话", false, false)
						if openBtn.Clicked() {
							p.openSessionKey(tp.StudySessionKey)
						}
					}
					masterBtn := opsButton(c, pal, "lrn-mark-mastered", "check-circle", "标记已掌握", false, busy)
					if masterBtn.Clicked() {
						p.updateLearningTopic(tp.ID, map[string]any{"status": "mastered"}, svc)
					}
					dismissBtn := opsButton(c, pal, "lrn-mark-dismiss", "x", "忽略主题", false, busy)
					if dismissBtn.Clicked() {
						p.updateLearningTopic(tp.ID, map[string]any{"status": "dismissed"}, svc)
					}
				})

				// Study Notes
				ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
					ui.Text(c, "学习笔记").FontSize(11.5).Bold().TextColor(pal.Muted)
					ui.TextAreaBase(c.Key("lrn-notes-ta"), &p.learning.studyNotesBuf).
						WidthPercent(100).
						MinHeight(58).
						MaxHeight(120).
						Padding(7, 9).
						FontSize(12).
						TextColor(pal.Ink).
						Placeholder("记录关键理解、踩坑复盘与实践结论…").
						PlaceholderColor(pal.Subtle).
						Background(pal.CardActive).
						Border(1, pal.Border).
						Radius(7)
					saveNoteBtn := opsButton(c, pal, "lrn-save-note", "check", "保存笔记", false, busy)
					if saveNoteBtn.Clicked() {
						p.updateLearningTopic(tp.ID, map[string]any{"study_notes": strings.TrimSpace(p.learning.studyNotesBuf)}, svc)
					}
				})

				// Spaced Repetition Review Submission
				ui.Column(c).
					Key("lrn-review-box").
					WidthPercent(100).
					Radius(8).
					Background(pal.WellBg).
					Padding(10, 12).
					Gap(8).
					Children(func() {
						ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
							ui.Text(c, "间隔复习提交").FontSize(12).Bold().TextColor(pal.Ink)
							opsPill(c, pal, fmt.Sprintf("Stage %d · 间隔 %dd", tp.Review.Stage, tp.Review.IntervalDays), pal.CardBg, pal.Muted)
							opsPill(c, pal, fmt.Sprintf("通过 %d / 模糊 %d", tp.Review.PassCount, tp.Review.FuzzyCount), pal.EmeraldSoft, pal.Emerald)
						})
						opsTextInput(c, pal, "lrn-review-note", &p.learning.reviewNoteBuf, "输入本次复习小结（可选）").WidthPercent(100)
						ui.Row(c).Wrap().Gap(8).Children(func() {
							passBtn := opsButton(c, pal, "lrn-rev-pass", "check", "复习通过", true, busy)
							if passBtn.Clicked() {
								note := strings.TrimSpace(p.learning.reviewNoteBuf)
								p.submitLearningReview(tp.ID, "pass", note, svc)
								p.learning.reviewNoteBuf = ""
							}
							fuzzyBtn := opsButton(c, pal, "lrn-rev-fuzzy", "clock", "略有模糊", false, busy)
							if fuzzyBtn.Clicked() {
								note := strings.TrimSpace(p.learning.reviewNoteBuf)
								p.submitLearningReview(tp.ID, "fuzzy", note, svc)
								p.learning.reviewNoteBuf = ""
							}
							againBtn := opsDangerButton(c, pal, "lrn-rev-again", "refresh", "需要重学", busy)
							if againBtn.Clicked() {
								note := strings.TrimSpace(p.learning.reviewNoteBuf)
								p.submitLearningReview(tp.ID, "again", note, svc)
								p.learning.reviewNoteBuf = ""
							}
						})
					})
			})
		})
	})
}
