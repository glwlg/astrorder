package ops

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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

	collectedItems     []map[string]any
	collectedProjects  []api.DigestProjectGroup
	deselectedProjects map[string]bool
	collectedCount     int
	collectedRaw       map[string]any
	activeTitle        string
	activeMarkdown     string
	activeModel        string
	activeFromDraft    bool

	// UI-thread buffers
	fromBuf    string
	toBuf      string
	titleBuf   string
	notesBuf   string
	viewSource bool
}

// extractCollectedDigestBundle decodes the canonical backend POST /api/v1/digest/collect
// DigestBundle (`projects[].items`), falling back to legacy top-level `items` if present.
func extractCollectedDigestBundle(res map[string]any) ([]map[string]any, []api.DigestProjectGroup) {
	if len(res) == 0 {
		return nil, nil
	}
	var items []map[string]any
	var groups []api.DigestProjectGroup

	// 1. Canonical backend contract: projects[].items
	if rawProjects, ok := res["projects"]; ok && rawProjects != nil {
		if encoded, err := json.Marshal(rawProjects); err == nil {
			var decoded []api.DigestProjectGroup
			if json.Unmarshal(encoded, &decoded) == nil && len(decoded) > 0 {
				groups = decoded
			}
		}
		for _, proj := range mapSlice(res, "projects") {
			projKey := mapString(proj, "project_key")
			projName := mapString(proj, "project_name")
			for _, it := range mapSlice(proj, "items") {
				cp := make(map[string]any, len(it)+3)
				for k, v := range it {
					cp[k] = v
				}
				if mapString(cp, "project_key") == "" && projKey != "" {
					cp["project_key"] = projKey
				}
				if mapString(cp, "project_name") == "" && projName != "" {
					cp["project_name"] = projName
				}
				if _, hasSel := cp["selected"]; !hasSel {
					cp["selected"] = true
				}
				items = append(items, cp)
			}
		}
	}

	// 2. Fallback for legacy/flat mock payloads: top-level items[]
	if len(items) == 0 {
		for _, it := range mapSlice(res, "items") {
			cp := make(map[string]any, len(it)+1)
			for k, v := range it {
				cp[k] = v
			}
			if _, hasSel := cp["selected"]; !hasSel {
				cp["selected"] = true
			}
			items = append(items, cp)
		}
	}
	return items, groups
}

func (p *Page) loadDigest() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.digest.loading = true
	p.digest.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) collectDigest(from, to string) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.digest.collecting = true
	p.digest.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsLongCtx()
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
			items, groups := extractCollectedDigestBundle(res)
			count := len(items)
			if count == 0 {
				if n, ok := mapInt64(res, "item_count", "total_items", "count"); ok {
					count = int(n)
				}
			}
			p.digest.collectedRaw = res
			p.digest.collectedItems = items
			p.digest.collectedProjects = groups
			p.digest.deselectedProjects = make(map[string]bool)
			p.digest.collectedCount = count
			if md := mapString(res, "markdown"); md != "" && p.digest.activeMarkdown == "" {
				p.digest.activeMarkdown = md
				p.digest.activeTitle = nonEmpty(mapString(res, "title"), "采集素材摘要")
				p.digest.activeFromDraft = true
			}
			if len(groups) > 0 {
				p.digest.status = fmt.Sprintf("素材采集完成（%d 个项目，共 %d 条活动记录）", len(groups), count)
			} else {
				p.digest.status = fmt.Sprintf("素材采集完成（共 %d 条活动记录）", count)
			}
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已完成素材采集", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) generateDigest(from, to, templateID, title, notes string) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	items := make([]map[string]any, 0, len(p.digest.collectedItems))
	for _, it := range p.digest.collectedItems {
		cp := make(map[string]any, len(it)+1)
		for k, v := range it {
			cp[k] = v
		}
		projKey := mapString(cp, "project_key")
		if projKey != "" && p.digest.deselectedProjects[projKey] {
			cp["selected"] = false
		} else if _, hasSel := cp["selected"]; !hasSel {
			cp["selected"] = true
		}
		items = append(items, cp)
	}
	p.digest.generating = true
	p.digest.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsLongCtx()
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
		p.notify()
	}()
}

func (p *Page) saveDigestHistory(rec api.DigestHistoryRecord) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.digest.saving = true
	p.digest.err = ""
	p.mu.Unlock()
	p.notify()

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
		p.notify()
	}()
}

func (p *Page) deleteDigestHistory(id string) {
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
		p.notify()
	}()
}

func (p *Page) renderDigest(pal theme.Palette) {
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
	collectedProjects := append([]api.DigestProjectGroup(nil), p.digest.collectedProjects...)
	deselectedProjects := make(map[string]bool, len(p.digest.deselectedProjects))
	for k, v := range p.digest.deselectedProjects {
		deselectedProjects[k] = v
	}
	activeTitle := p.digest.activeTitle
	activeMD := p.digest.activeMarkdown
	activeModel := p.digest.activeModel
	activeFromDraft := p.digest.activeFromDraft
	p.mu.RUnlock()

	if !p.inUnifiedView && !p.compactMode {
		opsPageHeroHeader(
			pal, "dig-hero-header", "digest", "file",
			"每日工作简报",
			"多源聚合会话、Git 提交、会议纪要与任务进展，一键生成结构化 Markdown 简报并归档",
			func() {
				opsPill(pal, fmt.Sprintf("%d 份归档", len(history)), pal.WellBg, pal.Ink)
				if collectedCount > 0 {
					opsPill(pal, fmt.Sprintf("已采 %d 条", collectedCount), pal.BlueSoft, pal.Blue)
				}
			},
			func() {
				refBtn := opsButton(pal, "dig-top-refresh", "refresh", "刷新", false, collecting || generating)
				refBtn.OnClick(func() {
					p.loadDigest()
				})
			},
		)
	}

	opsErrorBanner(pal, errMsg, func() { p.loadDigest() })
	opsStatusBanner(pal, statusMsg)

	// Top Composer & Actions Card
	opsCard(pal, "dig-compose-card", func() {
		opsSectionHeader(pal, "sparkles", "简报采集与生成", "选择报告模板与时间区间，一键采集并 AI 合成 Markdown 简报", func() {
			if collectedCount > 0 {
				opsPill(pal, fmt.Sprintf("已采集 %d 条素材", collectedCount), pal.BlueSoft, pal.Blue)
			}
		})

		// Template selector pills
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("报告模板:").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoShrink(true))
			if len(templates) == 0 {
				opsPill(pal, "默认模板", pal.WellBg, pal.Muted)
			} else {
				for _, tpl := range templates {
					tpl := tpl
					chip := opsChipButton(pal, "dig-tpl-"+tpl.ID, nonEmpty(tpl.Name, tpl.ID), selectedTplID == tpl.ID)
					chip.OnClick(func() {
						p.mu.Lock()
						p.digest.selectedTemplateID = tpl.ID
						p.mu.Unlock()
						p.bump()
					})
				}
			}
		})

		// Quick Date Presets + Date Range + Title + Notes (matching DigestPage.tsx)
		now := time.Now()
		todayStr := now.Format("2006-01-02")
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("快捷区间:").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoShrink(true))
			opsSegmentedWell(pal, "dig-date-presets", func() {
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
					seg := opsSegItem(pal, "dig-preset-"+pr.id, pr.label, active)
					seg.OnClick(func() {
						p.digest.fromBuf = pr.from
						p.digest.toBuf = pr.to
						p.bump()
					})
				}
			})
		})

		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			opsTextInput(pal, "dig-from", &p.digest.fromBuf, "开始 YYYY-MM-DD").Style(s.Width(132))
			ui.Text("→").Style(s.FontSize(12), s.TextColor(pal.Subtle), s.NoShrink(true))
			opsTextInput(pal, "dig-to", &p.digest.toBuf, "结束 YYYY-MM-DD").Style(s.Width(132))
			opsTextInput(pal, "dig-title", &p.digest.titleBuf, "自定义标题（可选）").Style(s.Grow(1), s.MinWidth(160))
			opsTextInput(pal, "dig-notes", &p.digest.notesBuf, "补充手动备注（可选）").Style(s.Grow(1), s.MinWidth(160))
		})

		if len(collectedProjects) > 0 {
			ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text("已采项目:").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.NoShrink(true))
				for _, grp := range collectedProjects {
					grp := grp
					selected := !deselectedProjects[grp.ProjectKey]
					label := fmt.Sprintf("%s (%d)", nonEmpty(grp.ProjectName, grp.ProjectKey), len(grp.Items))
					chip := opsChipButton(pal, "dig-proj-"+grp.ProjectKey, label, selected)
					chip.OnClick(func() {
						p.mu.Lock()
						if p.digest.deselectedProjects == nil {
							p.digest.deselectedProjects = make(map[string]bool)
						}
						p.digest.deselectedProjects[grp.ProjectKey] = selected
						p.mu.Unlock()
						p.bump()
					})
				}
			})
		}

		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			collectBtn := opsButton(pal, "dig-collect-btn", "download", "一键采集素材", false, collecting || generating)
			collectBtn.OnClick(func() {
				p.collectDigest(strings.TrimSpace(p.digest.fromBuf), strings.TrimSpace(p.digest.toBuf))
			})

			genBtn := opsButton(pal, "dig-generate-btn", "sparkles", "生成简报", true, generating)
			genBtn.OnClick(func() {
				p.generateDigest(
					strings.TrimSpace(p.digest.fromBuf),
					strings.TrimSpace(p.digest.toBuf),
					selectedTplID,
					strings.TrimSpace(p.digest.titleBuf),
					strings.TrimSpace(p.digest.notesBuf),
				)
			})

			if activeFromDraft && strings.TrimSpace(activeMD) != "" {
				saveBtn := opsButton(pal, "dig-save-hist", "archive", "归档到历史", false, saving)
				saveBtn.OnClick(func() {
					tplName := ""
					for _, t := range templates {
						if t.ID == selectedTplID {
							tplName = t.Name
							break
						}
					}
					var projNames []string
					for _, grp := range collectedProjects {
						if !deselectedProjects[grp.ProjectKey] {
							if n := nonEmpty(grp.ProjectName, grp.ProjectKey); n != "" {
								projNames = append(projNames, n)
							}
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
						ProjectNames: projNames,
						ItemCount:    collectedCount,
					})
				})
			}
		})
	})

	// Lower Split: History List + Markdown Reader
	ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(12)).Children(func() {
		// Left History List
		ui.Column().Style(s.Width(300), s.MinWidth(260), s.Grow(1)).Children(func() {
			opsCard(pal, "dig-history-card", func() {
				opsSectionHeader(pal, "clock", "历史简报归档", fmt.Sprintf("共 %d 份报告", len(history)), nil)
				if len(history) == 0 {
					opsEmptyState(pal, "file", "暂无历史简报", "生成简报后点击「归档到历史」保存")
				} else {
					ui.Column().Style(s.Width(s.Percent(100)), s.Gap(6)).Children(func() {
						for _, rec := range history {
							rec := rec
							sel := rec.ID == selectedHistID
							row := ui.Row().
								Key("dig-hist-"+rec.ID).
								Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(condColor(sel, pal.SelectedBg, pal.CardActive)), s.BorderWidth(1), s.BorderColor(condColor(sel, pal.Orange, pal.Border)), s.Padding(9, 10), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer))
							row.Children(func() {
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
									ui.Text(nonEmpty(rec.Title, rec.ID)).
										Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
									meta := strings.TrimSpace(rec.From + " ~ " + rec.To)
									if meta == "~" {
										meta = formatCompactTime(rec.CreatedAt)
									}
									if rec.TemplateName != "" {
										meta = rec.TemplateName + " · " + meta
									}
									ui.Text(meta).Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"))
								})
								delBtn := opsDangerButton(pal, "dig-del-"+rec.ID, "trash", "删除简报", false)
								delBtn.OnClick(func() {
									p.deleteDigestHistory(rec.ID)
								})
							})
							row.OnClick(func() {
								p.mu.Lock()
								p.digest.selectedHistoryID = rec.ID
								p.digest.activeTitle = rec.Title
								p.digest.activeMarkdown = rec.Markdown
								p.digest.activeModel = rec.Model
								p.digest.activeFromDraft = false
								p.mu.Unlock()
								p.bump()
							})
						}
					})
				}
			})
		})

		// Right ui/markdown Reader
		ui.Column().Style(s.Grow(2), s.MinWidth(360)).Children(func() {
			opsCard(pal, "dig-reader-card", func() {
				readerTitle := nonEmpty(activeTitle, "简报阅读器")
				opsSectionHeader(pal, "file", readerTitle, "原生 ui/markdown 渲染预览与源码查看", func() {
					if activeModel != "" {
						opsPill(pal, activeModel, pal.WellBg, pal.Muted)
					}
					if activeFromDraft {
						opsPill(pal, "未归档草稿", pal.AmberSoft, pal.Amber)
					}
					opsSegmentedWell(pal, "dig-reader-mode", func() {
						prevSeg := opsSegItem(pal, "dig-mode-preview", "预览", !p.digest.viewSource)
						prevSeg.OnClick(func() {
							p.digest.viewSource = false
							p.bump()
						})
						srcSeg := opsSegItem(pal, "dig-mode-source", "源码", p.digest.viewSource)
						srcSeg.OnClick(func() {
							p.digest.viewSource = true
							p.bump()
						})
					})
				})
				if strings.TrimSpace(activeMD) == "" {
					opsEmptyState(pal, "file", "尚未选择或生成简报", "点击「一键采集素材」和「生成简报」，或从左侧选择历史报告阅读")
				} else if p.digest.viewSource {
					opsMonoBlock(pal, "dig-md-source", activeMD, 420, false)
				} else {
					ui.Column().
						Key("dig-md-body").
						Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border), s.Padding(12, 14)).
						Children(func() {
							markdown.View(activeMD, &p.mdOpts).Style(s.Width(s.Fill))
						})
				}
			})
		})
	})
}
