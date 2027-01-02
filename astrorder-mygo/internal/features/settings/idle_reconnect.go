package settings

import (
	"context"
	"errors"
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

const (
	idleReconnectMinMinutes = 1
	idleReconnectMaxMinutes = 120
)

// IdleReconnectViewModelFromResponse maps the canonical nested backend contract
// ({settings:{enabled,window_start,window_end,min_idle_min}, running, last_run, next_window_at, busy_reason})
// onto generalTabState's idleReconnectStatus view struct.
func IdleReconnectViewModelFromResponse(resp api.IdleReconnectStatusResponse) idleReconnectStatus {
	st := idleReconnectStatus{
		Enabled:     resp.Settings.Enabled,
		WindowStart: resp.Settings.WindowStart,
		WindowEnd:   resp.Settings.WindowEnd,
		IdleMinutes: resp.Settings.MinIdleMin,
		NextRunAt:   resp.NextWindowAt,
		LastSummary: FormatIdleReconnectSummary(resp),
	}
	if resp.LastRun != nil {
		st.LastRunAt = firstNonEmpty(resp.LastRun.FinishedAt, resp.LastRun.StartedAt)
		st.IdleAgentCount = resp.LastRun.Reconnected
	}
	return st
}

// ValidateIdleReconnectDraft validates UI inputs against backend idle-reconnect constraints
// (HH:MM start != end, min_idle_min in [1, 120]) before sending PUT /api/v1/connections/idle-reconnect.
func ValidateIdleReconnectDraft(enabled bool, windowStart, windowEnd, minIdleText string) (api.IdleReconnectSettings, error) {
	startNorm, startMin, err := parseIdleClockHHMM(windowStart)
	if err != nil {
		return api.IdleReconnectSettings{}, fmt.Errorf("开始时间无效：%w", err)
	}
	endNorm, endMin, err := parseIdleClockHHMM(windowEnd)
	if err != nil {
		return api.IdleReconnectSettings{}, fmt.Errorf("结束时间无效：%w", err)
	}
	if startMin == endMin {
		return api.IdleReconnectSettings{}, errors.New("维护窗口的开始时间与结束时间不能相同")
	}
	mins, err := strconv.Atoi(strings.TrimSpace(minIdleText))
	if err != nil || mins < idleReconnectMinMinutes || mins > idleReconnectMaxMinutes {
		return api.IdleReconnectSettings{}, fmt.Errorf("空闲等待时长需在 %d 到 %d 分钟之间", idleReconnectMinMinutes, idleReconnectMaxMinutes)
	}
	return api.IdleReconnectSettings{
		Enabled:     enabled,
		WindowStart: startNorm,
		WindowEnd:   endNorm,
		MinIdleMin:  mins,
	}, nil
}

func parseIdleClockHHMM(raw string) (string, int, error) {
	trimmed := strings.TrimSpace(raw)
	parts := strings.Split(trimmed, ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return "", 0, errors.New("时间格式须为 HH:MM（例如 03:00）")
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return "", 0, errors.New("时间范围无效（小时 00–23，分钟 00–59）")
	}
	return fmt.Sprintf("%02d:%02d", h, m), h*60 + m, nil
}

// FormatIdleReconnectSummary formats server running/busy/last_run/next_window_at status for display.
func FormatIdleReconnectSummary(resp api.IdleReconnectStatusResponse) string {
	var parts []string
	if resp.Running {
		parts = append(parts, "正在执行空闲重连巡检…")
	}
	if strings.TrimSpace(resp.BusyReason) != "" {
		parts = append(parts, "当前忙碌暂停："+strings.TrimSpace(resp.BusyReason))
	}
	if resp.LastRun != nil {
		msg := strings.TrimSpace(resp.LastRun.Message)
		if msg == "" {
			msg = fmt.Sprintf("上次巡检 %s（重连 %d / 忙碌跳过 %d / 失败 %d）",
				firstNonEmpty(resp.LastRun.Status, "done"),
				resp.LastRun.Reconnected,
				resp.LastRun.SkippedBusy,
				resp.LastRun.Failed,
			)
		}
		parts = append(parts, msg)
	}
	if len(parts) == 0 {
		if resp.Settings.Enabled {
			return fmt.Sprintf("每日 %s–%s 空闲满 %d 分钟自动重连已连接的 Agent（正在运行或等待审批的会话不受影响）",
				firstNonEmpty(resp.Settings.WindowStart, "03:00"),
				firstNonEmpty(resp.Settings.WindowEnd, "06:00"),
				max(resp.Settings.MinIdleMin, 1),
			)
		}
		return "已暂停凌晨空闲自动重连；正在运行的会话与会议录音不受影响。"
	}
	return strings.Join(parts, " · ")
}

// FetchIdleReconnectStatus queries GET /api/v1/connections/idle-reconnect through api.Client
// (c.doJSON supports both desktop absolute URLs and WASM same-origin empty baseURL).
func (p *Page) FetchIdleReconnectStatus(ctx context.Context) (api.IdleReconnectStatusResponse, error) {
	if p == nil || p.client == nil {
		return api.IdleReconnectStatusResponse{}, errors.New("API 客户端未初始化")
	}
	return p.client.GetIdleReconnect(ctx)
}

// ApplyIdleReconnectResponseToInbox stores a fetched/updated server status into the thread-safe inbox.
// Safe to call from loadGeneralAsync or any background goroutine.
func (p *Page) ApplyIdleReconnectResponseToInbox(resp api.IdleReconnectStatusResponse) {
	p.mu.Lock()
	p.inbox.idleReconnResp = resp
	p.inbox.hasIdleReconnResp = true
	p.inbox.idleReconnErr = ""
	p.mu.Unlock()
}

func (p *Page) drainIdleReconnectLocked() {
	if p.inbox.hasIdleReconnResp {
		p.inbox.hasIdleReconnResp = false
		resp := p.inbox.idleReconnResp
		p.general.idleStatus = IdleReconnectViewModelFromResponse(resp)
		p.general.idleEnabled = resp.Settings.Enabled
		if resp.Settings.WindowStart != "" {
			p.general.idleWindowStart = resp.Settings.WindowStart
		}
		if resp.Settings.WindowEnd != "" {
			p.general.idleWindowEnd = resp.Settings.WindowEnd
		}
		if resp.Settings.MinIdleMin > 0 {
			p.general.idleMinutesText = strconv.Itoa(resp.Settings.MinIdleMin)
		}
		p.general.idleNotice = FormatIdleReconnectSummary(resp)
	}
	if p.inbox.idleReconnErr != "" {
		p.general.idleNotice = p.inbox.idleReconnErr
		p.inbox.idleReconnErr = ""
	}
	if p.inbox.idleReconnNotice != "" {
		p.general.idleNotice = p.inbox.idleReconnNotice
		p.inbox.idleReconnNotice = ""
	}
}

// SaveIdleReconnectSettingsAsync validates and persists canonical IdleReconnectSettings
// via PUT /api/v1/connections/idle-reconnect (never swallowing 422/network errors or bypassing WASM).
func (p *Page) SaveIdleReconnectSettingsAsync(cfg api.IdleReconnectSettings) {
	validated, err := ValidateIdleReconnectDraft(cfg.Enabled, cfg.WindowStart, cfg.WindowEnd, strconv.Itoa(cfg.MinIdleMin))
	if err != nil {
		errMsg := "保存维护计划失败：" + err.Error()
		p.general.idleNotice = errMsg
		p.pushToast(errMsg, state.ToastError)
		p.bumpUI()
		return
	}
	if p.client == nil {
		resp := api.IdleReconnectStatusResponse{Settings: validated}
		p.general.idleStatus = IdleReconnectViewModelFromResponse(resp)
		p.general.idleEnabled = validated.Enabled
		p.general.idleWindowStart = validated.WindowStart
		p.general.idleWindowEnd = validated.WindowEnd
		p.general.idleMinutesText = strconv.Itoa(validated.MinIdleMin)
		p.general.idleNotice = fmt.Sprintf("维护计划已更新（%s–%s，空闲 %d 分钟）", validated.WindowStart, validated.WindowEnd, validated.MinIdleMin)
		p.pushToast("凌晨空闲重连计划已保存", state.ToastSuccess)
		p.bumpUI()
		return
	}

	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabGeneral] = true
	p.mu.Unlock()
	p.bumpUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		saved, reqErr := p.client.SaveIdleReconnect(ctx, validated)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if reqErr != nil {
			errMsg := "保存凌晨空闲重连计划失败：" + reqErr.Error()
			p.inbox.idleReconnErr = errMsg
			p.inbox.tabErr[state.SettingsTabGeneral] = errMsg
		} else {
			p.inbox.idleReconnResp = saved
			p.inbox.hasIdleReconnResp = true
			p.inbox.idleReconnErr = ""
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
			p.inbox.tabNotice[state.SettingsTabGeneral] = "凌晨空闲自动重连计划已保存"
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

// RunIdleReconnectSweepAsync triggers POST /api/v1/connections/idle-reconnect/run via api.Client
// (compatible with both desktop and WASM) and surfaces server last_run.message / errors accurately.
func (p *Page) RunIdleReconnectSweepAsync() {
	if p.client == nil {
		p.general.idleNotice = "离线模式：未连接后端，无法执行空闲 Agent 重连巡检"
		p.pushToast("离线模式：未连接后端", state.ToastInfo)
		p.bumpUI()
		return
	}

	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabGeneral] = true
	p.mu.Unlock()
	p.bumpUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, reqErr := p.client.RunIdleReconnect(ctx)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if reqErr != nil {
			errMsg := "执行空闲 Agent 重连失败：" + reqErr.Error()
			p.inbox.idleReconnErr = errMsg
			p.inbox.tabErr[state.SettingsTabGeneral] = errMsg
		} else {
			p.inbox.idleReconnResp = resp
			p.inbox.hasIdleReconnResp = true
			p.inbox.idleReconnErr = ""
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
			msg := FormatIdleReconnectSummary(resp)
			if resp.LastRun != nil && strings.TrimSpace(resp.LastRun.Message) != "" {
				msg = strings.TrimSpace(resp.LastRun.Message)
			}
			if resp.LastRun != nil && (resp.LastRun.Status == "failed" || resp.LastRun.Status == "partial") {
				p.inbox.tabErr[state.SettingsTabGeneral] = msg
			} else {
				p.inbox.tabNotice[state.SettingsTabGeneral] = msg
			}
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

// RenderIdleReconnectSection renders the canonical P0-1 Idle Reconnect settings card
// using backend-aligned nested contract ({settings:{min_idle_min}} + last_run + busy_reason + next_window_at).
func (p *Page) RenderIdleReconnectSection(pal theme.Palette) {
	st := tokensFor(pal)
	stSectionBlock(pal, "gen-idle-reconnect-sec", "凌晨空闲自动重连 Agent", "在每日低峰维护窗口内自动重连处于空闲态的 Agent 守护进程，防止隔夜长连接句柄过期或状态漂移。", func() {
		statusLbl := "已暂停"
		dotCol := pal.Subtle
		if p.general.idleEnabled {
			statusLbl = fmt.Sprintf("维护窗口 %s–%s", firstNonEmpty(p.general.idleWindowStart, "03:00"), firstNonEmpty(p.general.idleWindowEnd, "06:00"))
			dotCol = st.okFg
		}
		braunPill(st.inputBg, pal.Muted, pal.Border, &dotCol, statusLbl)
		braunSwitch(pal, "gen-idle-sw", "启用凌晨空闲自动重连", p.general.idleEnabled, false, func() {
			p.general.idleEnabled = !p.general.idleEnabled
			p.bumpUI()
		})
	}, func() {
		ui.Column().
			Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(10), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
			Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.End)).Children(func() {
					braunFieldInput(pal, "gen-idle-start", "开始时间 (HH:MM)", "03:00", &p.general.idleWindowStart, false)
					braunFieldInput(pal, "gen-idle-end", "结束时间 (HH:MM)", "06:00", &p.general.idleWindowEnd, false)
					braunFieldInput(pal, "gen-idle-mins", "空闲判定 (1–120 分钟)", "10", &p.general.idleMinutesText, false)
				})
				liveInfo := firstNonEmpty(p.general.idleNotice, p.general.idleStatus.LastSummary, "仅重连无活跃流式输出的空闲 Agent，正在运行的会话与会议录音不受影响。")
				if p.general.idleStatus.NextRunAt != "" {
					liveInfo += " · 下次维护窗口：" + p.general.idleStatus.NextRunAt
				}
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(liveInfo).Style(s.FontSize(12), s.TextColor(pal.Muted), s.Grow(1), s.MinWidth(180))
					braunButton(pal, "gen-idle-run-now", btnSecondary, "refresh", "立即重连空闲 Agent", false).OnClick(func() {
						p.RunIdleReconnectSweepAsync()
					})
					braunButton(pal, "gen-idle-save", btnPrimary, "check", "保存维护计划", false).OnClick(func() {
						cfg, err := ValidateIdleReconnectDraft(
							p.general.idleEnabled,
							p.general.idleWindowStart,
							p.general.idleWindowEnd,
							p.general.idleMinutesText,
						)
						if err != nil {
							errMsg := "保存维护计划失败：" + err.Error()
							p.general.idleNotice = errMsg
							p.pushToast(errMsg, state.ToastError)
							p.bumpUI()
							return
						}
						p.SaveIdleReconnectSettingsAsync(cfg)
					})
				})
			})
	})
}
