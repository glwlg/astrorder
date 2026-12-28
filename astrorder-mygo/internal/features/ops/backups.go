package ops

import (
	"fmt"
	"strconv"
	"strings"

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

	// Sync defaultDir once into create form
	dirEpoch       uint64
	syncedDirEpoch uint64

	// UI-thread form buffers
	showCreate      bool
	newNameBuf      string
	newConnID       string
	newSourceBuf    string
	newDestBuf      string
	newScheduleMode string
	newRetentionBuf string
	runNoteBuf      string
}

func (p *Page) loadBackups(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.backups.loading = true
	p.backups.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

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
		invalidateSafe(svc)
	}()
}

func (p *Page) loadBackupVersions(jobID string, svc ui.Services) {
	if p.client == nil || jobID == "" {
		return
	}
	p.mu.Lock()
	p.backups.selectedJobID = jobID
	p.backups.loading = true
	p.backups.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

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
		invalidateSafe(svc)
	}()
}

func (p *Page) createBackupJob(payload map[string]any, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.backups.running = true
	p.backups.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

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
			p.backups.status = "已创建备份任务：" + nonEmpty(job.Name, job.ID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("备份任务已创建", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) runBackupJob(jobID, note string, svc ui.Services) {
	if p.client == nil || jobID == "" {
		return
	}
	p.mu.Lock()
	p.backups.running = true
	p.backups.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		ver, err := p.client.RunBackupJob(ctx, jobID, note)
		p.mu.Lock()
		p.backups.running = false
		if err != nil {
			p.backups.err = "立即备份失败: " + err.Error()
		} else {
			p.backups.selectedJobID = jobID
			p.backups.versions = append([]api.BackupVersion{ver}, p.backups.versions...)
			p.backups.status = "已生成备份快照 " + nonEmpty(ver.VersionLabel, ver.ID)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("备份快照已生成", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) restoreBackupVersion(versionID string, svc ui.Services) {
	if p.client == nil || versionID == "" {
		return
	}
	p.mu.Lock()
	p.backups.running = true
	p.backups.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		_, err := p.client.RestoreBackupVersion(ctx, versionID, map[string]any{"confirm": true})
		p.mu.Lock()
		p.backups.running = false
		if err != nil {
			p.backups.err = "恢复快照失败: " + err.Error()
		} else {
			p.backups.status = "已触发快照恢复：" + versionID
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("备份快照恢复成功", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) deleteBackupJob(jobID string, svc ui.Services) {
	if p.client == nil || jobID == "" {
		return
	}
	p.mu.Lock()
	p.backups.running = true
	p.backups.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.DeleteBackupJob(ctx, jobID, false)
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
				}
			}
			p.backups.status = "已删除备份任务 " + jobID
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("备份任务已删除", state.ToastInfo)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) renderBackups(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	running := p.backups.running
	errMsg := p.backups.err
	statusMsg := p.backups.status
	targets := append([]api.BackupTarget(nil), p.backups.targets...)
	defDir := p.backups.defaultDir
	jobs := append([]api.BackupJob(nil), p.backups.jobs...)
	selJobID := p.backups.selectedJobID
	versions := append([]api.BackupVersion(nil), p.backups.versions...)
	dirEpoch := p.backups.dirEpoch
	defaultConnID := p.backups.newConnID
	p.mu.RUnlock()

	if dirEpoch != p.backups.syncedDirEpoch {
		p.backups.syncedDirEpoch = dirEpoch
		if p.backups.newDestBuf == "" {
			p.backups.newDestBuf = defDir
		}
	}

	if !p.inUnifiedView && !p.compactMode {
		opsPageHeroHeader(
			c, pal, "bkp-hero-header", "backups", "archive",
			"版本化备份管理",
			"统一调度 Local / WSL / SSH 目录增量快照，支持定时保留策略与历史版本一键恢复",
			func() {
				opsPill(c, pal, fmt.Sprintf("%d 个任务", len(jobs)), pal.WellBg, pal.Ink)
				opsPill(c, pal, fmt.Sprintf("%d 个目标", len(targets)), pal.BlueSoft, pal.Blue)
			},
			func() {
				refBtn := opsButton(c, pal, "bkp-top-refresh", "refresh", "刷新", false, running)
				if refBtn.Clicked() {
					p.loadBackups(svc)
				}
			},
		)
	}

	opsErrorBanner(c, pal, errMsg, func() { p.loadBackups(svc) })
	opsStatusBanner(c, pal, statusMsg)

	// Targets & Create Job Header Card
	opsCard(c, pal, "bkp-targets-card", func() {
		opsSectionHeader(c, pal, "archive", "备份来源目标", "支持 Local / SSH / WSL 工作区快照，默认目录: "+nonEmpty(defDir, "-"), func() {
			toggle := opsButton(c, pal, "bkp-new-toggle", "plus", "新建备份任务", !p.backups.showCreate, false)
			if toggle.Clicked() {
				p.backups.showCreate = !p.backups.showCreate
			}
		})

		if len(targets) == 0 {
			opsPill(c, pal, "本地目标 (local)", pal.WellBg, pal.Muted)
		} else {
			ui.Row(c).WidthPercent(100).Wrap().Gap(8).Children(func() {
				for _, t := range targets {
					t := t
					ui.Row(c).
						Key("bkp-tgt-"+t.ID).
						Radius(8).
						Background(pal.CardActive).
						Border(1, pal.Border).
						Padding(7, 10).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							opsPill(c, pal, backupTargetKindLabel(t.Kind), pal.BlueSoft, pal.Blue)
							ui.Text(c, nonEmpty(t.Name, t.ID)).FontSize(12).Bold().TextColor(pal.Ink)
							if t.State != "" {
								opsStatusBadge(c, pal, t.State)
							}
						})
				}
			})
		}

		// Inline Create Backup Job form
		if p.backups.showCreate {
			ui.Column(c).
				Key("bkp-create-form").
				WidthPercent(100).
				Radius(8).
				Background(pal.WellBg).
				Padding(12, 14).
				Gap(8).
				Children(func() {
					ui.Text(c, "新建版本化备份任务").FontSize(12.5).Bold().TextColor(pal.Ink)
					ui.Row(c).WidthPercent(100).Wrap().Gap(8).Children(func() {
						opsTextInput(c, pal, "bkp-new-name", &p.backups.newNameBuf, "任务名称（如 Nightly DB）").Grow(1).MinWidth(180)
						opsTextInput(c, pal, "bkp-new-src", &p.backups.newSourceBuf, "源路径（如 /workspace/data）").Grow(1).MinWidth(200)
						opsTextInput(c, pal, "bkp-new-dest", &p.backups.newDestBuf, "备份存放目录").Grow(1).MinWidth(200)
					})
					ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "调度:").FontSize(11.5).TextColor(pal.Muted).Shrink(0)
						for _, m := range []string{"manual", "interval", "daily", "weekly"} {
							m := m
							chip := opsChipButton(c, pal, "bkp-sched-"+m, m, p.backups.newScheduleMode == m)
							if chip.Clicked() {
								p.backups.newScheduleMode = m
							}
						}
						ui.Text(c, "保留版本:").FontSize(11.5).TextColor(pal.Muted).Shrink(0)
						opsTextInput(c, pal, "bkp-new-ret", &p.backups.newRetentionBuf, "20").Width(64)
						submitBtn := opsButton(c, pal, "bkp-create-submit", "check", "确认创建任务", true, running)
						if submitBtn.Clicked() {
							ret, _ := strconv.Atoi(strings.TrimSpace(p.backups.newRetentionBuf))
							if ret <= 0 {
								ret = 20
							}
							connID := defaultConnID
							if connID == "" {
								connID = "local"
							}
							p.createBackupJob(map[string]any{
								"name":             nonEmpty(strings.TrimSpace(p.backups.newNameBuf), "Manual Backup"),
								"connection_id":    connID,
								"source_path":      nonEmpty(strings.TrimSpace(p.backups.newSourceBuf), "/workspace"),
								"destination_dir":  nonEmpty(strings.TrimSpace(p.backups.newDestBuf), defDir),
								"schedule_mode":    nonEmpty(p.backups.newScheduleMode, "manual"),
								"schedule_enabled": p.backups.newScheduleMode != "manual",
								"retention_count":  ret,
							}, svc)
							p.backups.newNameBuf = ""
							p.backups.newSourceBuf = ""
							p.backups.showCreate = false
						}
					})
				})
		}
	})

	// Two-Pane Jobs & Versions
	ui.Row(c).WidthPercent(100).Wrap().Gap(12).Children(func() {
		// Left Backup Jobs
		ui.Column(c).Grow(1).MinWidth(320).Children(func() {
			opsCard(c, pal, "bkp-jobs-card", func() {
				opsSectionHeader(c, pal, "tasks", "备份任务列表", fmt.Sprintf("共 %d 个任务", len(jobs)), nil)
				opsTextInput(c, pal, "bkp-run-note", &p.backups.runNoteBuf, "立即备份快照备注（可选）").WidthPercent(100)

				if len(jobs) == 0 {
					opsEmptyState(c, pal, "archive", "暂无备份任务", "点击上方「新建备份任务」配置目录或数据库备份")
				} else {
					ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
						for _, job := range jobs {
							job := job
							sel := job.ID == selJobID
							card := ui.Column(c).
								Key("bkp-job-"+job.ID).
								WidthPercent(100).
								Radius(8).
								Background(condColor(sel, pal.SelectedBg, pal.CardActive)).
								Border(1, condColor(sel, pal.Orange, pal.Border)).
								Padding(10, 12).
								Gap(6).
								Cursor(ui.CursorPointer)
							actionClicked := false
							card.Children(func() {
								ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
									ui.Text(c, nonEmpty(job.Name, job.ID)).FontSize(13).Bold().TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine()
									if job.IsRunning {
										theme.LiveSpinner(c, pal, 13)
									}
									if job.LastStatus != nil && *job.LastStatus != "" {
										opsStatusBadge(c, pal, *job.LastStatus)
									}
									opsPill(c, pal, fmt.Sprintf("%d 版本", job.VersionCount), pal.WellBg, pal.Muted)
								})
								if job.SourcePath != "" || job.DestinationDir != "" {
									ui.Text(c, job.SourcePath+" → "+job.DestinationDir).Font("monospace").FontSize(11).TextColor(pal.Muted).Wrap()
								}
								ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
									if job.ScheduleMode != "" {
										opsPill(c, pal, formatBackupSchedule(job), pal.BlueSoft, pal.Blue)
									}
									ui.Box(c).Grow(1)
									runBtn := opsButton(c, pal, "bkp-run-"+job.ID, "rocket", "立即备份", true, running)
									if runBtn.Clicked() {
										actionClicked = true
										note := strings.TrimSpace(p.backups.runNoteBuf)
										if note == "" {
											note = "manual snapshot"
										}
										p.runBackupJob(job.ID, note, svc)
									}
									verBtn := opsButton(c, pal, "bkp-vers-"+job.ID, "clock", "历史版本", false, false)
									if verBtn.Clicked() {
										actionClicked = true
										p.loadBackupVersions(job.ID, svc)
									}
									delBtn := opsDangerButton(c, pal, "bkp-del-"+job.ID, "trash", "删除任务", running)
									if delBtn.Clicked() {
										actionClicked = true
										p.deleteBackupJob(job.ID, svc)
									}
								})
							})
							if card.Clicked() && !actionClicked && !sel {
								p.loadBackupVersions(job.ID, svc)
							}
						}
					})
				}
			})
		})

		// Right Version History & One-Click Restore
		ui.Column(c).Grow(1).MinWidth(320).Children(func() {
			var selJob *api.BackupJob
			for i := range jobs {
				if jobs[i].ID == selJobID {
					selJob = &jobs[i]
					break
				}
			}
			opsCard(c, pal, "bkp-versions-card", func() {
				selTitle := nonEmpty(selJobID, "-")
				if selJob != nil {
					selTitle = nonEmpty(selJob.Name, selJob.ID)
				}
				opsSectionHeader(c, pal, "clock", "历史版本与一键恢复", "选中任务: "+selTitle, nil)

				// 4-Cell Selected Job Metadata Grid matching BackupsPage.tsx
				if selJob != nil {
					retStr := "保留全部"
					if selJob.RetentionCount > 0 {
						retStr = fmt.Sprintf("最近 %d 个版本", selJob.RetentionCount)
					}
					ui.Row(c).Key("bkp-job-meta-grid").WidthPercent(100).Wrap().Gap(8).Children(func() {
						for _, cell := range []struct{ k, v string }{
							{"源路径", nonEmpty(selJob.SourcePath, "—")},
							{"本机保存目录", nonEmpty(selJob.DestinationDir, defDir, "—")},
							{"定时计划", formatBackupSchedule(*selJob)},
							{"保留策略", retStr},
						} {
							ui.Column(c).
								Grow(1).
								MinWidth(140).
								Radius(7).
								Background(pal.WellBg).
								Border(1, pal.Border).
								Padding(7, 9).
								Gap(2).
								Children(func() {
									ui.Text(c, cell.k).FontSize(10.5).Bold().TextColor(pal.Muted).SingleLine()
									ui.Text(c, cell.v).Font("monospace").FontSize(11).TextColor(pal.Ink).SingleLine().Ellipsis("…")
								})
						}
					})
				}

				if len(versions) == 0 {
					opsEmptyState(c, pal, "clock", "暂无历史快照版本", "点击任务行的「立即备份」生成首个可恢复版本")
				} else {
					ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
						for _, ver := range versions {
							ver := ver
							label := nonEmpty(ver.VersionLabel, fmt.Sprintf("v%d", ver.VersionNumber), ver.ID)
							ui.Column(c).
								Key("bkp-ver-"+ver.ID).
								WidthPercent(100).
								Radius(8).
								Background(pal.CardActive).
								Border(1, pal.Border).
								Padding(10, 12).
								Gap(6).
								Children(func() {
									ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
										ui.Text(c, label).Font("monospace").FontSize(12.5).Bold().TextColor(pal.Ink)
										opsStatusBadge(c, pal, nonEmpty(ver.Status, "success"))
										if ver.TriggerKind != "" {
											opsPill(c, pal, ver.TriggerKind, pal.WellBg, pal.Muted)
										}
										ui.Box(c).Grow(1)
										ui.Text(c, formatCompactTime(ver.CreatedAt)).Font("monospace").FontSize(11).TextColor(pal.Subtle)
									})
									meta := fmt.Sprintf("%d 个文件 · %s", ver.FileCount, formatBytes(ver.TotalBytes))
									if ver.Note != "" {
										meta += " · " + ver.Note
									}
									ui.Text(c, meta).FontSize(11.5).TextColor(pal.Muted).Wrap()
									if ver.LocalPath != "" {
										ui.Text(c, ver.LocalPath).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
									}
									ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
										if ver.ExistsOnDisk {
											opsPill(c, pal, "磁盘完好", pal.EmeraldSoft, pal.Emerald)
										}
										ui.Box(c).Grow(1)
										restBtn := opsButton(c, pal, "bkp-restore-"+ver.ID, "refresh", "一键恢复", true, running)
										if restBtn.Clicked() {
											p.restoreBackupVersion(ver.ID, svc)
										}
									})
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
