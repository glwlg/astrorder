package ops

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type backupsState struct {
	loaded  bool
	loading bool
	running bool
	err     string
	status  string

	targets       []api.BackupTarget
	defaultDir    string
	jobs          []api.BackupJob
	selectedJobID string
	versions      []api.BackupVersion

	pollGen uint64

	// Two-step restore preview & confirmation state
	confirmRestoreVerID   string
	confirmRestorePlan    *api.BackupRestorePlan
	confirmRestoreLoading bool

	// Delete confirmations
	confirmDeleteJobID string
	confirmDeleteFiles bool
	confirmDeleteVerID string

	// Sync defaultDir once into create form
	dirEpoch           uint64
	syncedDirEpoch     uint64
	clearCreatePending bool

	// UI-thread form buffers
	showCreate      bool
	newNameBuf      string
	newConnID       string
	newSourceBuf    string
	newDestBuf      string
	newScheduleMode string
	newIntervalBuf  string
	newDailyTimeBuf string
	newWeekday      int
	newRetentionBuf string
	runNoteBuf      string
}

func (p *Page) loadBackups() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.backups.loading = true
	p.backups.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		targets, defDir, err := p.client.ListBackupTargets(ctx)
		if err != nil {
			errs = append(errs, "目标: "+err.Error())
		}
		jobs, err := p.client.ListBackupJobs(ctx)
		if err != nil {
			errs = append(errs, "任务: "+err.Error())
		}

		p.mu.RLock()
		selJobID := p.backups.selectedJobID
		p.mu.RUnlock()
		if selJobID == "" && len(jobs) > 0 {
			selJobID = jobs[0].ID
		}

		var versions []api.BackupVersion
		if selJobID != "" {
			if vs, vErr := p.client.ListBackupVersions(ctx, selJobID); vErr == nil {
				versions = vs
			} else {
				errs = append(errs, "历史版本: "+vErr.Error())
			}
		}

		p.mu.Lock()
		p.backups.loading = false
		p.backups.loaded = true
		if targets != nil {
			p.backups.targets = targets
			if p.backups.newConnID == "" && len(targets) > 0 {
				p.backups.newConnID = nonEmpty(targets[0].ConnectionID, targets[0].ID)
			}
		}
		if defDir != "" {
			p.backups.defaultDir = defDir
			p.backups.dirEpoch++
		}
		if jobs != nil {
			p.backups.jobs = jobs
		}
		p.backups.selectedJobID = selJobID
		p.backups.versions = versions
		p.backups.err = strings.Join(errs, " | ")
		p.mu.Unlock()
		p.notify()
	}()
}

func (p *Page) loadBackupVersions(jobID string) {
	if p.client == nil || jobID == "" {
		return
	}
	p.mu.Lock()
	p.backups.selectedJobID = jobID
	p.backups.loading = true
	p.backups.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		vs, err := p.client.ListBackupVersions(ctx, jobID)
		p.mu.Lock()
		p.backups.loading = false
		if err != nil {
			p.backups.err = "拉取版本列表失败: " + err.Error()
		} else {
			p.backups.versions = vs
		}
		p.mu.Unlock()
		p.notify()
	}()
}

func (p *Page) createBackupJob(payload map[string]any) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.backups.running = true
	p.backups.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		job, err := p.client.CreateBackupJob(ctx, payload)
		p.mu.Lock()
		p.backups.running = false
		if err != nil {
			p.backups.err = "创建备份任务失败: " + err.Error()
		} else {
			p.backups.jobs = append([]api.BackupJob{job}, p.backups.jobs...)
			p.backups.selectedJobID = job.ID
			p.backups.versions = nil
			p.backups.clearCreatePending = true
			p.backups.showCreate = false
			p.backups.status = "已创建备份任务：" + nonEmpty(job.Name, job.ID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("备份任务已创建", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) runBackupJob(jobID, note string) {
	if p.client == nil || jobID == "" {
		return
	}
	p.mu.Lock()
	p.backups.running = true
	p.backups.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		ver, err := p.client.RunBackupJob(ctx, jobID, note)
		shouldPoll := false
		p.mu.Lock()
		p.backups.running = false
		if err != nil {
			p.backups.err = "立即备份失败: " + err.Error()
		} else {
			p.backups.selectedJobID = jobID
			if ver.ID != "" {
				replaced := false
				for i := range p.backups.versions {
					if p.backups.versions[i].ID == ver.ID {
						p.backups.versions[i] = ver
						replaced = true
						break
					}
				}
				if !replaced {
					p.backups.versions = append([]api.BackupVersion{ver}, p.backups.versions...)
				}
			}
			stLower := strings.ToLower(strings.TrimSpace(ver.Status))
			if stLower == "" || stLower == "running" || stLower == "pending" || stLower == "queued" {
				shouldPoll = true
				p.backups.status = "备份任务执行中：" + nonEmpty(ver.VersionLabel, ver.ID)
			} else {
				p.backups.status = "已生成备份快照 " + nonEmpty(ver.VersionLabel, ver.ID)
			}
		}
		p.mu.Unlock()
		if err == nil {
			if shouldPoll {
				p.pushToast("备份任务已启动，正在后台同步快照状态", state.ToastInfo)
				p.pollBackupCompletion(jobID, ver.ID)
			} else {
				p.pushToast("备份快照已生成", state.ToastSuccess)
			}
		}
		p.notify()
	}()
}

func (p *Page) pollBackupCompletion(jobID, versionID string) {
	if p.client == nil || jobID == "" {
		return
	}
	p.mu.Lock()
	p.backups.pollGen++
	gen := p.backups.pollGen
	p.mu.Unlock()

	go func() {
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for attempt := 0; attempt < 60; attempt++ {
			<-ticker.C
			p.mu.RLock()
			stale := p.backups.pollGen != gen
			p.mu.RUnlock()
			if stale {
				return
			}
			ctx, cancel := opsCtx()
			vs, vErr := p.client.ListBackupVersions(ctx, jobID)
			jobs, jErr := p.client.ListBackupJobs(ctx)
			cancel()
			if vErr != nil {
				continue
			}
			done := false
			var finalVer *api.BackupVersion
			for i := range vs {
				if versionID == "" || vs[i].ID == versionID {
					st := strings.ToLower(strings.TrimSpace(vs[i].Status))
					if st == "success" || st == "failed" || st == "error" || st == "canceled" {
						cp := vs[i]
						finalVer = &cp
						done = true
					}
					break
				}
			}
			p.mu.Lock()
			if p.backups.pollGen != gen {
				p.mu.Unlock()
				return
			}
			if p.backups.selectedJobID == jobID {
				p.backups.versions = vs
			}
			if jErr == nil && jobs != nil {
				p.backups.jobs = jobs
			}
			if done && finalVer != nil {
				if strings.EqualFold(finalVer.Status, "success") {
					p.backups.status = "备份快照已完成：" + nonEmpty(finalVer.VersionLabel, finalVer.ID)
				} else {
					errMsg := "备份任务未成功"
					if finalVer.ErrorDetail != nil && strings.TrimSpace(*finalVer.ErrorDetail) != "" {
						errMsg = *finalVer.ErrorDetail
					}
					p.backups.err = "备份快照失败: " + errMsg
				}
			}
			p.mu.Unlock()
			p.notify()
			if done {
				if finalVer != nil && strings.EqualFold(finalVer.Status, "success") {
					p.pushToast("备份快照已完成", state.ToastSuccess)
				}
				return
			}
		}
	}()
}

func (p *Page) requestRestorePreview(versionID string) {
	if p.client == nil || versionID == "" {
		return
	}
	p.mu.Lock()
	p.backups.confirmRestoreVerID = versionID
	p.backups.confirmRestorePlan = nil
	p.backups.confirmRestoreLoading = true
	p.backups.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		plan, err := p.client.GetBackupRestorePlan(ctx, versionID)
		p.mu.Lock()
		p.backups.confirmRestoreLoading = false
		if err != nil {
			p.backups.confirmRestoreVerID = ""
			p.backups.confirmRestorePlan = nil
			p.backups.err = "获取恢复确认信息失败: " + err.Error()
		} else {
			planCopy := plan
			p.backups.confirmRestorePlan = &planCopy
		}
		p.mu.Unlock()
		p.notify()
	}()
}

func (p *Page) restoreBackupVersion(plan api.BackupRestorePlan) {
	if p.client == nil || plan.VersionID == "" {
		return
	}
	p.mu.Lock()
	p.backups.running = true
	p.backups.err = ""
	p.backups.confirmRestoreVerID = ""
	p.backups.confirmRestorePlan = nil
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		res, err := p.client.RestoreBackupVersion(ctx, plan.VersionID, map[string]any{
			"confirmation": plan.Confirmation,
		})
		p.mu.Lock()
		p.backups.running = false
		if err != nil {
			p.backups.err = "恢复快照失败: " + err.Error()
		} else {
			detail := "已恢复快照至 " + nonEmpty(plan.TargetPath, plan.VersionID)
			if fc, ok := res["file_count"].(float64); ok && fc > 0 {
				detail = fmt.Sprintf("已恢复 %d 个文件至 %s", int(fc), nonEmpty(plan.TargetPath, plan.VersionID))
			}
			if hookErr, ok := res["hook_error"].(string); ok && strings.TrimSpace(hookErr) != "" {
				p.backups.err = "恢复完成但后置钩子失败: " + hookErr
			}
			p.backups.status = detail
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("备份快照恢复成功", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) deleteBackupVersion(versionID string) {
	if p.client == nil || versionID == "" {
		return
	}
	p.mu.Lock()
	p.backups.running = true
	p.backups.confirmDeleteVerID = ""
	p.backups.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.DeleteBackupVersion(ctx, versionID)
		p.mu.Lock()
		p.backups.running = false
		if err != nil {
			p.backups.err = "删除快照版本失败: " + err.Error()
		} else {
			next := make([]api.BackupVersion, 0, len(p.backups.versions))
			for _, v := range p.backups.versions {
				if v.ID != versionID {
					next = append(next, v)
				}
			}
			p.backups.versions = next
			p.backups.status = "已删除快照版本 " + versionID
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("已删除备份快照", state.ToastInfo)
		}
		p.notify()
	}()
}

func (p *Page) deleteBackupJob(jobID string, deleteFiles bool) {
	if p.client == nil || jobID == "" {
		return
	}
	p.mu.Lock()
	p.backups.running = true
	p.backups.confirmDeleteJobID = ""
	p.backups.confirmDeleteFiles = false
	p.backups.err = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.DeleteBackupJob(ctx, jobID, deleteFiles)
		nextSelJobID := ""
		p.mu.Lock()
		p.backups.running = false
		if err != nil {
			p.backups.err = "删除备份任务失败: " + err.Error()
		} else {
			next := make([]api.BackupJob, 0, len(p.backups.jobs))
			for _, j := range p.backups.jobs {
				if j.ID != jobID {
					next = append(next, j)
				}
			}
			p.backups.jobs = next
			if p.backups.selectedJobID == jobID {
				p.backups.selectedJobID = ""
				p.backups.versions = nil
				if len(next) > 0 {
					p.backups.selectedJobID = next[0].ID
					nextSelJobID = next[0].ID
				}
			}
			p.backups.status = "已删除备份任务 " + jobID
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("备份任务已删除", state.ToastInfo)
			if nextSelJobID != "" {
				p.loadBackupVersions(nextSelJobID)
				return
			}
		}
		p.notify()
	}()
}

func (p *Page) renderBackups(pal theme.Palette) {
	p.mu.Lock()
	running := p.backups.running
	errMsg := p.backups.err
	statusMsg := p.backups.status
	targets := append([]api.BackupTarget(nil), p.backups.targets...)
	defDir := p.backups.defaultDir
	jobs := append([]api.BackupJob(nil), p.backups.jobs...)
	selJobID := p.backups.selectedJobID
	versions := append([]api.BackupVersion(nil), p.backups.versions...)
	dirEpoch := p.backups.dirEpoch
	selectedConnID := p.backups.newConnID
	restoreVerID := p.backups.confirmRestoreVerID
	restoreLoading := p.backups.confirmRestoreLoading
	var restorePlan *api.BackupRestorePlan
	if p.backups.confirmRestorePlan != nil {
		cp := *p.backups.confirmRestorePlan
		restorePlan = &cp
	}
	confirmDelJobID := p.backups.confirmDeleteJobID
	confirmDelFiles := p.backups.confirmDeleteFiles
	confirmDelVerID := p.backups.confirmDeleteVerID
	showCreate := p.backups.showCreate
	clearCreate := p.backups.clearCreatePending
	p.backups.clearCreatePending = false
	p.mu.Unlock()

	if clearCreate {
		p.backups.newNameBuf = ""
		p.backups.newSourceBuf = ""
	}
	if dirEpoch != p.backups.syncedDirEpoch {
		p.backups.syncedDirEpoch = dirEpoch
		if p.backups.newDestBuf == "" {
			p.backups.newDestBuf = defDir
		}
	}
	if p.backups.newIntervalBuf == "" {
		p.backups.newIntervalBuf = "60"
	}
	if p.backups.newDailyTimeBuf == "" {
		p.backups.newDailyTimeBuf = "03:00"
	}

	if !p.inUnifiedView && !p.compactMode {
		opsPageHeroHeader(
			pal, "bkp-hero-header", "backups", "archive",
			"版本化备份管理",
			"统一调度 Local / WSL / SSH 目录增量快照，支持定时保留策略与历史版本一键恢复",
			func() {
				opsPill(pal, fmt.Sprintf("%d 个任务", len(jobs)), pal.WellBg, pal.Ink)
				opsPill(pal, fmt.Sprintf("%d 个目标", len(targets)), pal.BlueSoft, pal.Blue)
			},
			func() {
				refBtn := opsButton(pal, "bkp-top-refresh", "refresh", "刷新", false, running)
				refBtn.OnClick(func() {
					p.loadBackups()
				})
			},
		)
	}

	opsErrorBanner(pal, errMsg, func() { p.loadBackups() })
	opsStatusBanner(pal, statusMsg)

	// Targets & Create Job Header Card
	opsCard(pal, "bkp-targets-card", func() {
		opsSectionHeader(pal, "archive", "备份来源目标", "支持 Local / SSH / WSL 工作区快照，默认目录: "+nonEmpty(defDir, "-"), func() {
			toggle := opsButton(pal, "bkp-new-toggle", "plus", "新建备份任务", !showCreate, false)
			toggle.OnClick(func() {
				p.mu.Lock()
				p.backups.showCreate = !p.backups.showCreate
				p.mu.Unlock()
				p.bump()
			})
		})

		if len(targets) == 0 {
			opsPill(pal, "本地目标 (local)", pal.WellBg, pal.Muted)
		} else {
			ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8)).Children(func() {
				for _, t := range targets {
					t := t
					ui.Row().
						Key("bkp-tgt-"+t.ID).
						Style(s.Radius(8), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border), s.Padding(7, 10), s.Gap(6), s.Align(s.Center)).
						Children(func() {
							opsPill(pal, backupTargetKindLabel(t.Kind), pal.BlueSoft, pal.Blue)
							ui.Text(nonEmpty(t.Name, t.ID)).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
							if t.State != "" {
								opsStatusBadge(pal, t.State)
							}
						})
				}
			})
		}

		// Inline Create Backup Job form
		if showCreate {
			ui.Column().
				Key("bkp-create-form").
				Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(pal.WellBg), s.Padding(12, 14), s.Gap(8)).
				Children(func() {
					ui.Text("新建版本化备份任务").Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
					// Target selector (supports selecting any Local / WSL / SSH target)
					if len(targets) > 0 {
						ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text("目标环境:").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
							for _, t := range targets {
								t := t
								cid := nonEmpty(t.ConnectionID, t.ID)
								sel := selectedConnID == cid || (selectedConnID == "" && cid == "local")
								lbl := nonEmpty(t.Name, t.ID) + " (" + backupTargetKindLabel(t.Kind) + ")"
								chip := opsChipButton(pal, "bkp-pick-tgt-"+cid, lbl, sel)
								chip.OnClick(func() {
									p.mu.Lock()
									p.backups.newConnID = cid
									p.mu.Unlock()
									if strings.TrimSpace(p.backups.newSourceBuf) == "" && strings.TrimSpace(t.Workspace) != "" {
										p.backups.newSourceBuf = t.Workspace
									}
									p.bump()
								})
							}
						})
					}
					ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8)).Children(func() {
						opsTextInput(pal, "bkp-new-name", &p.backups.newNameBuf, "任务名称（如 Nightly DB）").Style(s.Grow(1), s.MinWidth(180))
						opsTextInput(pal, "bkp-new-src", &p.backups.newSourceBuf, "源路径（如 /workspace/data）").Style(s.Grow(1), s.MinWidth(200))
						opsTextInput(pal, "bkp-new-dest", &p.backups.newDestBuf, "备份存放目录").Style(s.Grow(1), s.MinWidth(200))
					})
					ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text("调度:").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
						for _, m := range []string{"manual", "interval", "daily", "weekly"} {
							m := m
							chip := opsChipButton(pal, "bkp-sched-"+m, m, p.backups.newScheduleMode == m)
							chip.OnClick(func() {
								p.backups.newScheduleMode = m
								p.bump()
							})
						}
						if p.backups.newScheduleMode == "interval" {
							ui.Text("间隔(分钟):").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
							opsTextInput(pal, "bkp-new-interval", &p.backups.newIntervalBuf, "60").Style(s.Width(72))
						}
						if p.backups.newScheduleMode == "daily" || p.backups.newScheduleMode == "weekly" {
							ui.Text("时间(HH:MM):").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
							opsTextInput(pal, "bkp-new-daily", &p.backups.newDailyTimeBuf, "03:00").Style(s.Width(78))
						}
						if p.backups.newScheduleMode == "weekly" {
							ui.Text("星期:").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
							wdNames := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
							for idx, lbl := range wdNames {
								idx := idx
								wdChip := opsChipButton(pal, fmt.Sprintf("bkp-wd-%d", idx), lbl, p.backups.newWeekday == idx)
								wdChip.OnClick(func() {
									p.backups.newWeekday = idx
									p.bump()
								})
							}
						}
						ui.Text("保留版本:").Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoShrink(true))
						opsTextInput(pal, "bkp-new-ret", &p.backups.newRetentionBuf, "20").Style(s.Width(64))
						submitBtn := opsButton(pal, "bkp-create-submit", "check", "确认创建任务", true, running)
						submitBtn.OnClick(func() {
							ret, _ := strconv.Atoi(strings.TrimSpace(p.backups.newRetentionBuf))
							if ret <= 0 {
								ret = 20
							}
							connID := selectedConnID
							if connID == "" {
								connID = "local"
							}
							mode := nonEmpty(p.backups.newScheduleMode, "manual")
							payload := map[string]any{
								"name":             nonEmpty(strings.TrimSpace(p.backups.newNameBuf), "Manual Backup"),
								"connection_id":    connID,
								"source_path":      nonEmpty(strings.TrimSpace(p.backups.newSourceBuf), "/workspace"),
								"destination_dir":  nonEmpty(strings.TrimSpace(p.backups.newDestBuf), defDir),
								"schedule_mode":    mode,
								"schedule_enabled": mode != "manual",
								"retention_count":  ret,
							}
							switch mode {
							case "interval":
								mins, _ := strconv.Atoi(strings.TrimSpace(p.backups.newIntervalBuf))
								if mins < 5 {
									mins = 60
								}
								payload["interval_minutes"] = mins
							case "daily":
								payload["daily_time"] = nonEmpty(strings.TrimSpace(p.backups.newDailyTimeBuf), "03:00")
							case "weekly":
								payload["daily_time"] = nonEmpty(strings.TrimSpace(p.backups.newDailyTimeBuf), "03:00")
								payload["weekday"] = p.backups.newWeekday
							}
							p.createBackupJob(payload)
						})
					})
				})
		}
	})

	// Two-Pane Jobs & Versions
	ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(12)).Children(func() {
		// Left Backup Jobs
		ui.Column().Style(s.Grow(1), s.MinWidth(320)).Children(func() {
			opsCard(pal, "bkp-jobs-card", func() {
				opsSectionHeader(pal, "tasks", "备份任务列表", fmt.Sprintf("共 %d 个任务", len(jobs)), nil)
				opsTextInput(pal, "bkp-run-note", &p.backups.runNoteBuf, "立即备份快照备注（可选）").Style(s.Width(s.Percent(100)))

				if len(jobs) == 0 {
					opsEmptyState(pal, "archive", "暂无备份任务", "点击上方「新建备份任务」配置目录或数据库备份")
				} else {
					ui.Column().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
						for _, job := range jobs {
							job := job
							sel := job.ID == selJobID
							card := ui.Column().
								Key("bkp-job-"+job.ID).
								Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(condColor(sel, pal.SelectedBg, pal.CardActive)), s.BorderWidth(1), s.BorderColor(condColor(sel, pal.Orange, pal.Border)), s.Padding(10, 12), s.Gap(6), s.Cursor(s.CursorPointer))
							card.Children(func() {
								ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
									ui.Text(nonEmpty(job.Name, job.ID)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
									if job.IsRunning {
										theme.LiveSpinner(pal, 13)
									}
									if job.LastStatus != nil && *job.LastStatus != "" {
										opsStatusBadge(pal, *job.LastStatus)
									}
									opsPill(pal, fmt.Sprintf("%d 版本", job.VersionCount), pal.WellBg, pal.Muted)
								})
								if job.SourcePath != "" || job.DestinationDir != "" {
									ui.Text(job.SourcePath+" → "+job.DestinationDir).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Muted))
								}
								ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
									if job.ScheduleMode != "" {
										opsPill(pal, formatBackupSchedule(job), pal.BlueSoft, pal.Blue)
									}
									ui.Box().Style(s.Grow(1))
									runBtn := opsButton(pal, "bkp-run-"+job.ID, "rocket", "立即备份", true, running)
									runBtn.OnClick(func() {
										note := strings.TrimSpace(p.backups.runNoteBuf)
										if note == "" {
											note = "manual snapshot"
										}
										p.runBackupJob(job.ID, note)
									})
									verBtn := opsButton(pal, "bkp-vers-"+job.ID, "clock", "历史版本", false, false)
									verBtn.OnClick(func() {
										p.loadBackupVersions(job.ID)
									})
									delBtn := opsDangerButton(pal, "bkp-del-"+job.ID, "trash", "删除任务", running)
									delBtn.OnClick(func() {
										p.mu.Lock()
										p.backups.confirmDeleteJobID = job.ID
										p.backups.confirmDeleteFiles = false
										p.mu.Unlock()
										p.bump()
									})
								})
								if confirmDelJobID == job.ID {
									ui.Row().
										Key("bkp-del-confirm-"+job.ID).
										Style(s.Width(s.Percent(100)), s.Wrap(true), s.Radius(6), s.Background(pal.RedSoft), s.BorderWidth(1), s.BorderColor(pal.Red), s.Padding(7, 10), s.Gap(8), s.Align(s.Center)).
										Children(func() {
											ui.Text("确认删除备份任务「"+nonEmpty(job.Name, job.ID)+"」？").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(pal.Red), s.Grow(1))
											dfChip := opsChipButton(pal, "bkp-del-files-"+job.ID, "同时删除磁盘快照", confirmDelFiles)
											dfChip.OnClick(func() {
												p.mu.Lock()
												p.backups.confirmDeleteFiles = !p.backups.confirmDeleteFiles
												p.mu.Unlock()
												p.bump()
											})
											cancelDel := opsButton(pal, "bkp-del-cancel-"+job.ID, "x", "取消", false, false)
											cancelDel.OnClick(func() {
												p.mu.Lock()
												p.backups.confirmDeleteJobID = ""
												p.mu.Unlock()
												p.bump()
											})
											okDel := opsDangerButton(pal, "bkp-del-ok-"+job.ID, "trash", "确认删除任务", running)
											okDel.OnClick(func() {
												p.deleteBackupJob(job.ID, confirmDelFiles)
											})
										})
								}
							})
							card.OnClick(func() {
								if !sel {
									p.loadBackupVersions(job.ID)
								}
							})
						}
					})
				}
			})
		})

		// Right Version History & One-Click Restore
		ui.Column().Style(s.Grow(1), s.MinWidth(320)).Children(func() {
			var selJob *api.BackupJob
			for i := range jobs {
				if jobs[i].ID == selJobID {
					selJob = &jobs[i]
					break
				}
			}
			opsCard(pal, "bkp-versions-card", func() {
				selTitle := nonEmpty(selJobID, "-")
				if selJob != nil {
					selTitle = nonEmpty(selJob.Name, selJob.ID)
				}
				opsSectionHeader(pal, "clock", "历史版本与一键恢复", "选中任务: "+selTitle, nil)

				// 4-Cell Selected Job Metadata Grid matching BackupsPage.tsx
				if selJob != nil {
					retStr := "保留全部"
					if selJob.RetentionCount > 0 {
						retStr = fmt.Sprintf("最近 %d 个版本", selJob.RetentionCount)
					}
					ui.Row().Key("bkp-job-meta-grid").Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(8)).Children(func() {
						for _, cell := range []struct{ k, v string }{
							{"源路径", nonEmpty(selJob.SourcePath, "—")},
							{"本机保存目录", nonEmpty(selJob.DestinationDir, defDir, "—")},
							{"定时计划", formatBackupSchedule(*selJob)},
							{"保留策略", retStr},
						} {
							ui.Column().
								Style(s.Grow(1), s.MinWidth(140), s.Radius(7), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Padding(7, 9), s.Gap(2)).
								Children(func() {
									ui.Text(cell.k).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(pal.Muted), s.SingleLine(true))
									ui.Text(cell.v).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
								})
						}
					})
				}

				// Two-step Restore Confirmation Card (displays target path & SHA-256 confirmation token preview)
				if restoreVerID != "" {
					ui.Column().
						Key("bkp-restore-confirm").
						Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(pal.AmberSoft), s.BorderWidth(1), s.BorderColor(pal.Amber), s.Padding(10, 12), s.Gap(6)).
						Children(func() {
							ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(8)).Children(func() {
								opsIcon("alert-triangle", 13, pal.Amber)
								ui.Text("确认还原备份快照（将覆盖目标路径内容）").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Amber), s.Grow(1))
								if restoreLoading {
									theme.LiveSpinner(pal, 13)
								}
							})
							if restorePlan != nil {
								ui.Text("还原目标: "+nonEmpty(restorePlan.TargetPath, "-")+" ("+nonEmpty(restorePlan.ConnectionID, "local")+")").Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Ink))
								if restorePlan.PostRestoreCommand != "" {
									ui.Text("还原后命令: "+restorePlan.PostRestoreCommand).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Muted))
								}
								ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
									cancelBtn := opsButton(pal, "bkp-restore-cancel", "x", "取消", false, false)
									cancelBtn.OnClick(func() {
										p.mu.Lock()
										p.backups.confirmRestoreVerID = ""
										p.backups.confirmRestorePlan = nil
										p.mu.Unlock()
										p.bump()
									})
									okBtn := opsDangerButton(pal, "bkp-restore-confirm-ok", "check", "确认执行恢复", running)
									okBtn.OnClick(func() {
										p.restoreBackupVersion(*restorePlan)
									})
								})
							}
						})
				}

				if len(versions) == 0 {
					opsEmptyState(pal, "clock", "暂无历史快照版本", "点击任务行的「立即备份」生成首个可恢复版本")
				} else {
					ui.Column().Style(s.Width(s.Percent(100)), s.Gap(8)).Children(func() {
						for _, ver := range versions {
							ver := ver
							label := nonEmpty(ver.VersionLabel, fmt.Sprintf("v%d", ver.VersionNumber), ver.ID)
							ui.Column().
								Key("bkp-ver-"+ver.ID).
								Style(s.Width(s.Percent(100)), s.Radius(8), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border), s.Padding(10, 12), s.Gap(6)).
								Children(func() {
									ui.Row().Style(s.Width(s.Percent(100)), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
										ui.Text(label).Style(s.Font("monospace"), s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
										opsStatusBadge(pal, nonEmpty(ver.Status, "success"))
										if ver.TriggerKind != "" {
											opsPill(pal, ver.TriggerKind, pal.WellBg, pal.Muted)
										}
										ui.Box().Style(s.Grow(1))
										ui.Text(formatCompactTime(ver.CreatedAt)).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Subtle))
									})
									meta := fmt.Sprintf("%d 个文件 · %s", ver.FileCount, formatBytes(ver.TotalBytes))
									if ver.Note != "" {
										meta += " · " + ver.Note
									}
									ui.Text(meta).Style(s.FontSize(11.5), s.TextColor(pal.Muted))
									if ver.LocalPath != "" {
										ui.Text(ver.LocalPath).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle), s.SingleLine(true), s.Ellipsis("…"))
									}
									ui.Row().Style(s.Width(s.Percent(100)), s.Gap(8), s.Align(s.Center)).Children(func() {
										if ver.ExistsOnDisk {
											opsPill(pal, "磁盘完好", pal.EmeraldSoft, pal.Emerald)
										}
										ui.Box().Style(s.Grow(1))
										delVerBtn := opsDangerButton(pal, "bkp-del-ver-"+ver.ID, "trash", "删除版本", running)
										delVerBtn.OnClick(func() {
											p.mu.Lock()
											p.backups.confirmDeleteVerID = ver.ID
											p.mu.Unlock()
											p.bump()
										})
										restBtn := opsButton(pal, "bkp-restore-"+ver.ID, "refresh", "一键恢复", true, running || restoreLoading)
										restBtn.OnClick(func() {
											p.requestRestorePreview(ver.ID)
										})
									})
									if confirmDelVerID == ver.ID {
										ui.Row().
											Key("bkp-del-ver-confirm-"+ver.ID).
											Style(s.Width(s.Percent(100)), s.Radius(6), s.Background(pal.RedSoft), s.BorderWidth(1), s.BorderColor(pal.Red), s.Padding(6, 9), s.Gap(8), s.Align(s.Center)).
											Children(func() {
												ui.Text("确认永久删除快照 "+label+"？").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(pal.Red), s.Grow(1))
												cBtn := opsButton(pal, "bkp-del-ver-cancel-"+ver.ID, "x", "取消", false, false)
												cBtn.OnClick(func() {
													p.mu.Lock()
													p.backups.confirmDeleteVerID = ""
													p.mu.Unlock()
													p.bump()
												})
												okBtn := opsDangerButton(pal, "bkp-del-ver-ok-"+ver.ID, "trash", "确认删除版本", running)
												okBtn.OnClick(func() {
													p.deleteBackupVersion(ver.ID)
												})
											})
									}
								})
						}
					})
				}
			})
		})
	})
}

func backupTargetKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "local", "":
		return "本机"
	case "wsl":
		return "WSL"
	case "ssh":
		return "SSH"
	default:
		return kind
	}
}

func formatBackupSchedule(job api.BackupJob) string {
	switch strings.ToLower(strings.TrimSpace(job.ScheduleMode)) {
	case "", "manual":
		return "仅手动"
	case "interval":
		if job.IntervalMinutes > 0 {
			return fmt.Sprintf("每 %d 分钟", job.IntervalMinutes)
		}
		return "按间隔定时"
	case "daily":
		if job.DailyTime != "" {
			return "每天 " + job.DailyTime
		}
		return "每天定时"
	case "weekly":
		return "每周定时"
	default:
		return job.ScheduleMode
	}
}
