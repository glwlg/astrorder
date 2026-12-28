package ops

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type digestState struct {
	loaded     bool
	loading    bool
	collecting bool
	generating bool
	saving     bool
	err        string
	status     string

	templates []api.DigestTemplate
	history   []api.DigestHistoryRecord

	selectedTemplateID string
	selectedHistoryID  string

	collectedItems  []map[string]any
	collectedCount  int
	collectedRaw    map[string]any
	activeTitle     string
	activeMarkdown  string
	activeModel     string
	activeFromDraft bool

	// UI-thread buffers
	fromBuf    string
	toBuf      string
	titleBuf   string
	notesBuf   string
	viewSource bool
}

func (p *Page) loadDigest(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.digest.loading = true
	p.digest.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		tpls, err := p.client.ListDigestTemplates(ctx)
		if err != nil {
			errs = append(errs, "模板: "+err.Error())
		}
		hist, err := p.client.ListDigestHistory(ctx)
		if err != nil {
			errs = append(errs, "历史: "+err.Error())
		}

		p.mu.Lock()
		p.digest.loading = false
		p.digest.loaded = true
		if tpls != nil {
			p.digest.templates = tpls
			if p.digest.selectedTemplateID == "" && len(tpls) > 0 {
				p.digest.selectedTemplateID = tpls[0].ID
			}
		}
		if hist != nil {
			p.digest.history = hist
			if p.digest.activeMarkdown == "" && len(hist) > 0 {
				p.digest.selectedHistoryID = hist[0].ID
				p.digest.activeTitle = hist[0].Title
				p.digest.activeMarkdown = hist[0].Markdown
				p.digest.activeModel = hist[0].Model
				p.digest.activeFromDraft = false
			}
		}
		p.digest.err = strings.Join(errs, " | ")
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) collectDigest(from, to string, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.digest.collecting = true
	p.digest.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		payload := map[string]any{
			"from":             from,
			"to":               to,
			"include_sessions": true,
			"include_git":      true,
			"include_meetings": true,
			"include_tasks":    true,
		}
		res, err := p.client.CollectDigest(ctx, payload)
		p.mu.Lock()
		p.digest.collecting = false
		if err != nil {
			p.digest.err = "采集素材失败: " + err.Error()
		} else {
			items := mapSlice(res, "items")
			count := len(items)
			if count == 0 {
				if n, ok := mapInt64(res, "item_count", "total_items", "count"); ok {
					count = int(n)
				}
			}
			p.digest.collectedRaw = res
			p.digest.collectedItems = items
			p.digest.collectedCount = count
			if md := mapString(res, "markdown"); md != "" && p.digest.activeMarkdown == "" {
				p.digest.activeMarkdown = md
				p.digest.activeTitle = nonEmpty(mapString(res, "title"), "采集素材摘要")
				p.digest.activeFromDraft = true
			}
			p.digest.status = fmt.Sprintf("素材采集完成（共 %d 条活动记录）", count)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已完成素材采集", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) generateDigest(from, to, templateID, title, notes string, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	items := append([]map[string]any(nil), p.digest.collectedItems...)
	p.digest.generating = true
	p.digest.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		payload := map[string]any{
			"from":        from,
			"to":          to,
			"template_id": templateID,
		}
		if title != "" {
			payload["title"] = title
		}
		if notes != "" {
			payload["manual_notes"] = notes
		}
		if len(items) > 0 {
			payload["items"] = items
		}
		res, err := p.client.GenerateDigest(ctx, payload)
		p.mu.Lock()
		p.digest.generating = false
		if err != nil {
			p.digest.err = "生成简报失败: " + err.Error()
		} else {
			md := mapString(res, "markdown", "assembled_prompt")
			genTitle := nonEmpty(mapString(res, "title"), title, "每日工作简报")
			p.digest.selectedHistoryID = ""
			p.digest.activeTitle = genTitle
			p.digest.activeMarkdown = md
			p.digest.activeModel = mapString(res, "model")
			p.digest.activeFromDraft = true
			p.digest.status = "简报生成完成：" + genTitle
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("简报生成成功", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) saveDigestHistory(rec api.DigestHistoryRecord, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.digest.saving = true
	p.digest.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		saved, err := p.client.SaveDigestHistory(ctx, rec)
		p.mu.Lock()
		p.digest.saving = false
		if err != nil {
			p.digest.err = "归档简报失败: " + err.Error()
		} else {
			p.digest.history = append([]api.DigestHistoryRecord{saved}, p.digest.history...)
			p.digest.selectedHistoryID = saved.ID
			p.digest.activeFromDraft = false
			p.digest.status = "已归档简报：" + nonEmpty(saved.Title, saved.ID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已归档到历史简报", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) deleteDigestHistory(id string, svc ui.Services) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.digest.err = ""
	p.mu.Unlock()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.DeleteDigestHistory(ctx, id)
		p.mu.Lock()
		if err != nil {
			p.digest.err = "删除历史简报失败: " + err.Error()
		} else {
			next := make([]api.DigestHistoryRecord, 0, len(p.digest.history))
			for _, rec := range p.digest.history {
				if rec.ID != id {
					next = append(next, rec)
				}
			}
			p.digest.history = next
			if p.digest.selectedHistoryID == id {
				p.digest.selectedHistoryID = ""
				if len(next) > 0 {
					p.digest.selectedHistoryID = next[0].ID
					p.digest.activeTitle = next[0].Title
					p.digest.activeMarkdown = next[0].Markdown
					p.digest.activeModel = next[0].Model
				} else {
					p.digest.activeTitle = ""
					p.digest.activeMarkdown = ""
				}
			}
			p.digest.status = "已删除历史简报 " + id
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已删除历史简报", state.ToastInfo)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) renderDigest(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	collecting := p.digest.collecting
	generating := p.digest.generating
	saving := p.digest.saving
	errMsg := p.digest.err
	statusMsg := p.digest.status
	templates := append([]api.DigestTemplate(nil), p.digest.templates...)
	history := append([]api.DigestHistoryRecord(nil), p.digest.history...)
	selectedTplID := p.digest.selectedTemplateID
	selectedHistID := p.digest.selectedHistoryID
	collectedCount := p.digest.collectedCount
	activeTitle := p.digest.activeTitle
	activeMD := p.digest.activeMarkdown
	activeModel := p.digest.activeModel
	activeFromDraft := p.digest.activeFromDraft
	p.mu.RUnlock()

	if !p.inUnifiedView && !p.compactMode {
		opsPageHeroHeader(
			c, pal, "dig-hero-header", "digest", "file",
			"每日工作简报",
			"多源聚合会话、Git 提交、会议纪要与任务进展，一键生成结构化 Markdown 简报并归档",
			func() {
				opsPill(c, pal, fmt.Sprintf("%d 份归档", len(history)), pal.WellBg, pal.Ink)
				if collectedCount > 0 {
					opsPill(c, pal, fmt.Sprintf("已采 %d 条", collectedCount), pal.BlueSoft, pal.Blue)
				}
			},
			func() {
				refBtn := opsButton(c, pal, "dig-top-refresh", "refresh", "刷新", false, collecting || generating)
				if refBtn.Clicked() {
					p.loadDigest(svc)
				}
			},
		)
	}

	opsErrorBanner(c, pal, errMsg, func() { p.loadDigest(svc) })
	opsStatusBanner(c, pal, statusMsg)

	// Top Composer & Actions Card
	opsCard(c, pal, "dig-compose-card", func() {
		opsSectionHeader(c, pal, "sparkles", "简报采集与生成", "选择报告模板与时间区间，一键采集并 AI 合成 Markdown 简报", func() {
			if collectedCount > 0 {
				opsPill(c, pal, fmt.Sprintf("已采集 %d 条素材", collectedCount), pal.BlueSoft, pal.Blue)
			}
		})

		// Template selector pills
		ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "报告模板:").FontSize(12).Bold().TextColor(pal.Muted).Shrink(0)
			if len(templates) == 0 {
				opsPill(c, pal, "默认模板", pal.WellBg, pal.Muted)
			} else {
				for _, tpl := range templates {
					tpl := tpl
					chip := opsChipButton(c, pal, "dig-tpl-"+tpl.ID, nonEmpty(tpl.Name, tpl.ID), selectedTplID == tpl.ID)
					if chip.Clicked() {
						p.mu.Lock()
						p.digest.selectedTemplateID = tpl.ID
						p.mu.Unlock()
					}
				}
			}
		})

		// Quick Date Presets + Date Range + Title + Notes (matching DigestPage.tsx)
		now := time.Now()
		todayStr := now.Format("2006-01-02")
		ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "快捷区间:").FontSize(11.5).Bold().TextColor(pal.Muted).Shrink(0)
			opsSegmentedWell(c, pal, "dig-date-presets", func() {
				presets := []struct {
					id, label, from, to string
				}{
					{"today", "今日", todayStr, todayStr},
					{"week", "本周", now.AddDate(0, 0, -int((now.Weekday()+6)%7)).Format("2006-01-02"), todayStr},
					{"last7", "近 7 天", now.AddDate(0, 0, -7).Format("2006-01-02"), todayStr},
					{"month", "本月", time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02"), todayStr},
				}
				for _, pr := range presets {
					pr := pr
					active := p.digest.fromBuf == pr.from && p.digest.toBuf == pr.to
					seg := opsSegItem(c, pal, "dig-preset-"+pr.id, pr.label, active)
					if seg.Clicked() {
						p.digest.fromBuf = pr.from
						p.digest.toBuf = pr.to
					}
				}
			})
		})

		ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			opsTextInput(c, pal, "dig-from", &p.digest.fromBuf, "开始 YYYY-MM-DD").Width(132)
			ui.Text(c, "→").FontSize(12).TextColor(pal.Subtle).Shrink(0)
			opsTextInput(c, pal, "dig-to", &p.digest.toBuf, "结束 YYYY-MM-DD").Width(132)
			opsTextInput(c, pal, "dig-title", &p.digest.titleBuf, "自定义标题（可选）").Grow(1).MinWidth(160)
			opsTextInput(c, pal, "dig-notes", &p.digest.notesBuf, "补充手动备注（可选）").Grow(1).MinWidth(160)
		})

		ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			collectBtn := opsButton(c, pal, "dig-collect-btn", "download", "一键采集素材", false, collecting || generating)
			if collectBtn.Clicked() {
				p.collectDigest(strings.TrimSpace(p.digest.fromBuf), strings.TrimSpace(p.digest.toBuf), svc)
			}

			genBtn := opsButton(c, pal, "dig-generate-btn", "sparkles", "生成简报", true, generating)
			if genBtn.Clicked() {
				p.generateDigest(
					strings.TrimSpace(p.digest.fromBuf),
					strings.TrimSpace(p.digest.toBuf),
					selectedTplID,
					strings.TrimSpace(p.digest.titleBuf),
					strings.TrimSpace(p.digest.notesBuf),
					svc,
				)
			}

			if activeFromDraft && strings.TrimSpace(activeMD) != "" {
				saveBtn := opsButton(c, pal, "dig-save-hist", "archive", "归档到历史", false, saving)
				if saveBtn.Clicked() {
					tplName := ""
					for _, t := range templates {
						if t.ID == selectedTplID {
							tplName = t.Name
							break
						}
					}
					p.saveDigestHistory(api.DigestHistoryRecord{
						Title:        nonEmpty(activeTitle, "每日工作简报"),
						TemplateID:   selectedTplID,
						TemplateName: tplName,
						From:         strings.TrimSpace(p.digest.fromBuf),
						To:           strings.TrimSpace(p.digest.toBuf),
						Markdown:     activeMD,
						Model:        activeModel,
						ItemCount:    collectedCount,
					}, svc)
				}
			}
		})
	})

	// Lower Split: History List + Markdown Reader
	ui.Row(c).WidthPercent(100).Wrap().Gap(12).Children(func() {
		// Left History List
		ui.Column(c).Width(300).MinWidth(260).Grow(1).Children(func() {
			opsCard(c, pal, "dig-history-card", func() {
				opsSectionHeader(c, pal, "clock", "历史简报归档", fmt.Sprintf("共 %d 份报告", len(history)), nil)
				if len(history) == 0 {
					opsEmptyState(c, pal, "file", "暂无历史简报", "生成简报后点击「归档到历史」保存")
				} else {
					ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
						for _, rec := range history {
							rec := rec
							sel := rec.ID == selectedHistID
							row := ui.Row(c).
								Key("dig-hist-"+rec.ID).
								WidthPercent(100).
								Radius(8).
								Background(condColor(sel, pal.SelectedBg, pal.CardActive)).
								Border(1, condColor(sel, pal.Orange, pal.Border)).
								Padding(9, 10).
								Gap(8).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer)
							delClicked := false
							row.Children(func() {
								ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
									ui.Text(c, nonEmpty(rec.Title, rec.ID)).
										FontSize(12.5).
										Bold().
										TextColor(pal.Ink).
										SingleLine().
										Ellipsis("…")
									meta := strings.TrimSpace(rec.From + " ~ " + rec.To)
									if meta == "~" {
										meta = formatCompactTime(rec.CreatedAt)
									}
									if rec.TemplateName != "" {
										meta = rec.TemplateName + " · " + meta
									}
									ui.Text(c, meta).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
								})
								delBtn := opsDangerButton(c, pal, "dig-del-"+rec.ID, "trash", "删除简报", false)
								if delBtn.Clicked() {
									delClicked = true
									p.deleteDigestHistory(rec.ID, svc)
								}
							})
							if row.Clicked() && !delClicked {
								p.mu.Lock()
								p.digest.selectedHistoryID = rec.ID
								p.digest.activeTitle = rec.Title
								p.digest.activeMarkdown = rec.Markdown
								p.digest.activeModel = rec.Model
								p.digest.activeFromDraft = false
								p.mu.Unlock()
							}
						}
					})
				}
			})
		})

		// Right ui/markdown Reader
		ui.Column(c).Grow(2).MinWidth(360).Children(func() {
			opsCard(c, pal, "dig-reader-card", func() {
				readerTitle := nonEmpty(activeTitle, "简报阅读器")
				opsSectionHeader(c, pal, "file", readerTitle, "原生 ui/markdown 渲染预览与源码查看", func() {
					if activeModel != "" {
						opsPill(c, pal, activeModel, pal.WellBg, pal.Muted)
					}
					if activeFromDraft {
						opsPill(c, pal, "未归档草稿", pal.AmberSoft, pal.Amber)
					}
					opsSegmentedWell(c, pal, "dig-reader-mode", func() {
						prevSeg := opsSegItem(c, pal, "dig-mode-preview", "预览", !p.digest.viewSource)
						if prevSeg.Clicked() {
							p.digest.viewSource = false
						}
						srcSeg := opsSegItem(c, pal, "dig-mode-source", "源码", p.digest.viewSource)
						if srcSeg.Clicked() {
							p.digest.viewSource = true
						}
					})
				})
				if strings.TrimSpace(activeMD) == "" {
					opsEmptyState(c, pal, "file", "尚未选择或生成简报", "点击「一键采集素材」和「生成简报」，或从左侧选择历史报告阅读")
				} else if p.digest.viewSource {
					opsMonoBlock(c, pal, "dig-md-source", activeMD, 420, false)
				} else {
					ui.Column(c).
						Key("dig-md-body").
						WidthPercent(100).
						Radius(8).
						Background(pal.CardActive).
						Border(1, pal.Border).
						Padding(12, 14).
						Children(func() {
							markdown.View(c, activeMD, &p.mdOpts).FillWidth()
						})
				}
			})
		})
	})
}
