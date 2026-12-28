package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type idleReconnectStatus struct {
	Enabled        bool   `json:"enabled"`
	WindowStart    string `json:"window_start"`
	WindowEnd      string `json:"window_end"`
	IdleMinutes    int    `json:"idle_minutes"`
	NextRunAt      string `json:"next_run_at,omitempty"`
	LastRunAt      string `json:"last_run_at,omitempty"`
	LastSummary    string `json:"last_summary,omitempty"`
	IdleAgentCount int    `json:"idle_agent_count,omitempty"`
}

type generalTabState struct {
	// Work mode & desktop preferences (matching GeneralSettingsPage.tsx)
	appProfile    string // "developer" | "office"
	desktopNotify bool
	autoLaunch    bool

	// Agent idle reconnect (matching AgentIdleReconnectSetting.tsx)
	idleEnabled     bool
	idleWindowStart string
	idleWindowEnd   string
	idleMinutesText string
	idleStatus      idleReconnectStatus
	idleNotice      string

	// Office Persona draft (matching OfficePersonaCard.tsx)
	displayName     string
	role            string
	department      string
	defaultAudience string
	writingStyle    string
	toneRules       string
	glossary        string
	avoidWords      string
	autoInjectChat  bool

	// Office Command Center routing draft (matching OfficeCommandCenterCard.tsx)
	routingEnabled bool
	routingSession string
	routingSilent  bool
	routingOAOnly  bool
	routingPrompt  string

	// Workspace file watches (matching WorkspaceWatchCard.tsx)
	watches []api.WorkspaceWatchRule

	// Office Governance draft (matching OfficeGovernanceCard.tsx)
	govEnabled          bool
	govRequireRedact    bool
	govSensitivityRules string
	govSelfHostedModels string
	govRaw              map[string]any

	// Appearance settings (matching AppearanceSettingsPage.tsx)
	appearanceMode string // "light" | "dark" | "system"
	oledBlack      bool
	accentPreset   string
}

type writingStyleOption struct {
	ID    string
	Title string
	Desc  string
}

var writingStyleOptions = []writingStyleOption{
	{ID: "concise_exec", Title: "精炼高管", Desc: "结论先行、分点量化，适合周报与管理层汇报"},
	{ID: "formal_doc", Title: "正式公文", Desc: "措辞严谨、结构完整，适合制度方案与正式评审"},
	{ID: "friendly_sync", Title: "轻松同步", Desc: "自然直白、节奏紧凑，适合团队日常协作对齐"},
	{ID: "client_facing", Title: "对外客户", Desc: "专业得体、以价值为导向，适合客户沟通与邮件"},
}

type accentPresetSpec struct {
	ID    string
	Label string
	Desc  string
	Hex   string
}

var accentPresets = []accentPresetSpec{
	{ID: "braun-orange", Label: "经典信号橙", Desc: "Braun ET66 原生信号橙", Hex: "#DC6028"},
	{ID: "graphite", Label: "石墨墨黑", Desc: "低饱和度极简工业炭黑", Hex: "#2B2E35"},
	{ID: "cobalt", Label: "深海钴蓝", Desc: "冷静高对比研发仪表蓝", Hex: "#2D6CDF"},
	{ID: "emerald", Label: "翡翠松绿", Desc: "自然舒缓长时间阅读绿", Hex: "#2F7D57"},
	{ID: "amber", Label: "琥珀暖金", Desc: "复古仪器表盘暖琥珀色", Hex: "#B7791F"},
	{ID: "terracotta", Label: "陶土砖红", Desc: "温润手作纸感陶土赤红", Hex: "#B84A39"},
}

func (p *Page) initGeneralDefaults() {
	p.general = generalTabState{
		appProfile:      "developer",
		desktopNotify:   true,
		autoLaunch:      false,
		idleEnabled:     true,
		idleWindowStart: "03:00",
		idleWindowEnd:   "06:00",
		idleMinutesText: "10",
		idleStatus: idleReconnectStatus{
			Enabled:     true,
			WindowStart: "03:00",
			WindowEnd:   "06:00",
			IdleMinutes: 10,
			LastSummary: "每日凌晨低峰自动巡检空闲 Agent 长连接",
		},
		writingStyle:   "concise_exec",
		govRaw:         map[string]any{},
		appearanceMode: "light",
		accentPreset:   "braun-orange",
	}
}

func (p *Page) fetchIdleReconnect(ctx context.Context) (idleReconnectStatus, bool) {
	if p.client == nil {
		return idleReconnectStatus{}, false
	}
	baseURL, token := p.client.Endpoint()
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return idleReconnectStatus{}, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/connections/idle-reconnect", nil)
	if err != nil {
		return idleReconnectStatus{}, false
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	hc := &http.Client{Timeout: 4 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return idleReconnectStatus{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return idleReconnectStatus{}, false
	}
	var st idleReconnectStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return idleReconnectStatus{}, false
	}
	return st, true
}

func (p *Page) saveIdleReconnectAsync(st idleReconnectStatus, svc ui.Services) {
	p.general.idleStatus = st
	if p.client == nil {
		p.general.idleNotice = fmt.Sprintf("维护计划已更新（%s–%s，空闲 %d 分钟）", st.WindowStart, st.WindowEnd, st.IdleMinutes)
		p.pushToast("凌晨空闲重连计划已保存", state.ToastSuccess)
		return
	}
	baseURL, token := p.client.Endpoint()
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		p.general.idleNotice = "维护计划已更新（本机配置）"
		p.pushToast("凌晨空闲重连计划已保存", state.ToastSuccess)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		body, _ := json.Marshal(st)
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, baseURL+"/api/v1/connections/idle-reconnect", bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			hc := &http.Client{Timeout: 6 * time.Second}
			resp, reqErr := hc.Do(req)
			if reqErr == nil {
				defer resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					var saved idleReconnectStatus
					if json.NewDecoder(resp.Body).Decode(&saved) == nil && saved.WindowStart != "" {
						st = saved
					}
				}
			}
		}
		p.mu.Lock()
		p.inbox.idleReconnState = st
		p.inbox.hasIdleReconn = true
		p.inbox.tabNotice[state.SettingsTabGeneral] = "凌晨空闲自动重连计划已保存"
		p.mu.Unlock()
		p.pushToast("凌晨空闲重连计划已保存", state.ToastSuccess)
		svc.Invalidate()
	}()
}

func (p *Page) runIdleReconnectNowAsync(svc ui.Services) {
	if p.client == nil {
		p.general.idleNotice = "离线模式：已模拟执行空闲 Agent 巡检（0 个超时连接）"
		p.pushToast("已完成空闲 Agent 重连巡检", state.ToastInfo)
		return
	}
	baseURL, token := p.client.Endpoint()
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		msg := "已触发空闲 Agent 重连巡检"
		if baseURL != "" {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/v1/connections/idle-reconnect/run", nil)
			if err == nil {
				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				hc := &http.Client{Timeout: 8 * time.Second}
				resp, reqErr := hc.Do(req)
				if reqErr == nil {
					defer resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 {
						msg = "已完成空闲 Agent 重连检查（正在工作中的会话不受影响）"
					}
				}
			}
		}
		p.mu.Lock()
		p.inbox.tabNotice[state.SettingsTabGeneral] = msg
		p.mu.Unlock()
		p.pushToast(msg, state.ToastSuccess)
		svc.Invalidate()
	}()
}

func (p *Page) loadGeneralAsync(svc ui.Services) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			prof       api.OfficePersonaProfile
			profErr    error
			rout       api.OfficeCommandCenterSettings
			routErr    error
			gov        map[string]any
			govErr     error
			watches    []api.WorkspaceWatchRule
			watchesErr error
			idleSt     idleReconnectStatus
			hasIdle    bool
		)
		var wg sync.WaitGroup
		wg.Add(5)
		go func() {
			defer wg.Done()
			prof, profErr = p.client.GetOfficeProfile(ctx)
		}()
		go func() {
			defer wg.Done()
			rout, routErr = p.client.GetOfficeRouting(ctx)
		}()
		go func() {
			defer wg.Done()
			gov, govErr = p.client.GetOfficeGovernance(ctx)
		}()
		go func() {
			defer wg.Done()
			watches, watchesErr = p.client.ListWorkspaceWatches(ctx)
		}()
		go func() {
			defer wg.Done()
			idleSt, hasIdle = p.fetchIdleReconnect(ctx)
		}()
		wg.Wait()

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if profErr == nil || routErr == nil || govErr == nil {
			p.inbox.hasGeneral = true
			if profErr == nil {
				p.inbox.profile = prof
			}
			if routErr == nil {
				p.inbox.routing = rout
			}
			if govErr == nil {
				p.inbox.governance = gov
			}
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
		} else {
			p.inbox.tabErr[state.SettingsTabGeneral] = "加载办公配置失败：" + profErr.Error()
		}
		if watchesErr == nil {
			p.inbox.watches = watches
			p.inbox.hasWatches = true
		}
		if hasIdle {
			p.inbox.idleReconnState = idleSt
			p.inbox.hasIdleReconn = true
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) drainGeneralLocked() {
	if p.inbox.hasGeneral {
		p.inbox.hasGeneral = false
		prof := p.inbox.profile
		p.general.displayName = prof.DisplayName
		p.general.role = prof.Role
		p.general.department = prof.Department
		p.general.defaultAudience = prof.DefaultAudience
		p.general.writingStyle = firstNonEmpty(prof.WritingStyle, "concise_exec")
		p.general.toneRules = prof.ToneRules
		p.general.glossary = prof.Glossary
		p.general.avoidWords = prof.AvoidWords
		p.general.autoInjectChat = prof.AutoInjectChat

		rout := p.inbox.routing
		p.general.routingEnabled = rout.Enabled
		p.general.routingSession = rout.SessionKey
		p.general.routingSilent = rout.Silent
		p.general.routingOAOnly = rout.OAOnly
		p.general.routingPrompt = rout.PromptTemplate

		gov := p.inbox.governance
		if gov != nil {
			p.general.govRaw = gov
			if b, ok := mapBool(gov, "enabled"); ok {
				p.general.govEnabled = b
			}
			if b, ok := mapBool(gov, "require_desensitization"); ok {
				p.general.govRequireRedact = b
			}
			p.general.govSensitivityRules = strings.Join(mapStringSlice(gov, "sensitivity_rules"), ", ")
			p.general.govSelfHostedModels = strings.Join(mapStringSlice(gov, "self_hosted_models"), ", ")
		}
	}
	if p.inbox.hasWatches {
		p.inbox.hasWatches = false
		p.general.watches = append([]api.WorkspaceWatchRule(nil), p.inbox.watches...)
	}
	if p.inbox.hasIdleReconn {
		p.inbox.hasIdleReconn = false
		st := p.inbox.idleReconnState
		p.general.idleStatus = st
		p.general.idleEnabled = st.Enabled
		if st.WindowStart != "" {
			p.general.idleWindowStart = st.WindowStart
		}
		if st.WindowEnd != "" {
			p.general.idleWindowEnd = st.WindowEnd
		}
		if st.IdleMinutes > 0 {
			p.general.idleMinutesText = strconv.Itoa(st.IdleMinutes)
		}
	}
}

func (p *Page) saveOfficeProfileAsync(prof api.OfficePersonaProfile, svc ui.Services) {
	if p.client == nil {
		p.setTabStatus(state.SettingsTabGeneral, "", "离线模式：已更新个人办公画像草稿")
		p.pushToast("个人办公画像已保存", state.ToastSuccess)
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabGeneral] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveOfficeProfile(ctx, prof)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabGeneral] = "保存个人办公画像失败：" + err.Error()
		} else {
			p.inbox.profile = saved
			p.inbox.hasGeneral = true
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
			p.inbox.tabNotice[state.SettingsTabGeneral] = "个人办公画像已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("个人办公画像已保存", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) saveOfficeRoutingAsync(cfg api.OfficeCommandCenterSettings, svc ui.Services) {
	if p.client == nil {
		p.setTabStatus(state.SettingsTabGeneral, "", "离线模式：已更新办公收件箱路由草稿")
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabGeneral] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveOfficeRouting(ctx, cfg)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabGeneral] = "保存指令路由失败：" + err.Error()
		} else {
			p.inbox.routing = saved
			p.inbox.hasGeneral = true
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
			p.inbox.tabNotice[state.SettingsTabGeneral] = "办公指令路由已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("办公指令路由已保存", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) saveOfficeGovernanceAsync(payload map[string]any, svc ui.Services) {
	if p.client == nil {
		p.setTabStatus(state.SettingsTabGeneral, "", "离线模式：已更新治理策略草稿")
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabGeneral] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveOfficeGovernance(ctx, payload)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabGeneral] = "保存治理配置失败：" + err.Error()
		} else {
			p.inbox.governance = saved
			p.inbox.hasGeneral = true
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
			p.inbox.tabNotice[state.SettingsTabGeneral] = "办公数据治理配置已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("办公数据治理配置已保存", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) renderGeneralTab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	var dark, perfHUD bool
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			dark = st.Dark
			perfHUD = st.PerfHUDVisible
		})
	}
	if p.general.appearanceMode != "system" {
		if dark {
			p.general.appearanceMode = "dark"
		} else {
			p.general.appearanceMode = "light"
		}
	}
	busy, _, _ := p.tabMeta(state.SettingsTabGeneral)
	st := tokensFor(pal)

	// Editorial page heading matching GeneralSettingsPage.tsx
	settingsPageHeading(c, pal, "常规与外观", "管理工作模式、桌面启动行为、明暗外观与界面主题配色", busy, func() {
		if braunButton(c, pal, "gen-refresh-btn", btnSecondary, "refresh", "刷新", busy).Clicked() {
			p.ensureTabLoaded(state.SettingsTabGeneral, svc, true)
		}
	})

	// 1. 工作模式 (Work Mode: [办公模式 | 研发模式])
	workModeDesc := "研发模式：显示完整的环境连接、终端、代码、数据库与扩展能力。"
	if p.general.appProfile == "office" {
		workModeDesc = "办公模式：聚焦文档、会议与智能办公收件箱，隐藏底层开发配置。"
	}
	stSettingRow(c, pal, "gen-work-mode-row", "工作模式", workModeDesc, false, func() {
		if next, changed := braunSegmented(c, pal, "gen-work-mode-seg", []segOption{
			{Value: "office", Label: "办公模式"},
			{Value: "developer", Label: "研发模式"},
		}, p.general.appProfile); changed {
			p.general.appProfile = next
			if next == "office" {
				p.SetSettingsMode(SettingsModeBasic)
				p.pushToast("已切换至办公模式（仅展示基础工作台设置）", state.ToastInfo)
			} else {
				p.pushToast("已切换至研发模式（可按需展开高级与开发配置）", state.ToastInfo)
			}
		}
	})

	// 2. 初始化配置向导
	stSettingRow(c, pal, "gen-wizard-row", "初始化配置向导", "重新运行星序首次引导，检测 AI Agent、常用站点集成与默认模型配置。", false, func() {
		if braunButton(c, pal, "gen-rerun-wizard", btnSecondary, "refresh", "重新运行向导", false).Clicked() {
			p.setTabStatus(state.SettingsTabGeneral, "", "已准备初始化向导：可在「AI 供应商」与「常用集成」中一步完成配置")
			p.pushToast("已触发初始化配置向导检查", state.ToastInfo)
		}
	})

	// 3. 桌面与后台通知
	stSettingRow(c, pal, "gen-notify-row", "桌面与后台通知", "当后台会话等待审批、会议纪要生成完毕或网页哨兵触发预警时弹出系统桌面通知。", false, func() {
		if braunButton(c, pal, "gen-test-notify", btnSecondary, "bell", "测试通知", !p.general.desktopNotify).Clicked() {
			p.pushToast("测试通知：星序后台通知通道工作正常", state.ToastSuccess)
			p.setTabStatus(state.SettingsTabGeneral, "", "已发送一条桌面测试通知")
		}
		if braunSwitch(c, pal, "gen-notify-sw", "启用桌面与后台通知", p.general.desktopNotify, false) {
			p.general.desktopNotify = !p.general.desktopNotify
		}
	})

	// 4. 开机自动启动
	stSettingRow(c, pal, "gen-autolaunch-row", "开机自动启动", "登录操作系统后自动在后台启动星序守护进程与桌面托盘。", false, func() {
		if braunSwitch(c, pal, "gen-autolaunch-sw", "开机自动启动", p.general.autoLaunch, false) {
			p.general.autoLaunch = !p.general.autoLaunch
			msg := "已关闭开机自动启动"
			if p.general.autoLaunch {
				msg = "已开启开机自动启动"
			}
			p.pushToast(msg, state.ToastInfo)
		}
	})

	// 5. 凌晨空闲自动重连 Agent (matching AgentIdleReconnectSetting.tsx)
	stSectionBlock(c, pal, "gen-idle-reconnect-sec", "凌晨空闲自动重连 Agent", "在每日低峰维护窗口内自动重连处于空闲态的 Agent 守护进程，防止隔夜长连接句柄过期或状态漂移。", func() {
		statusLbl := "已暂停"
		dotCol := pal.Subtle
		if p.general.idleEnabled {
			statusLbl = fmt.Sprintf("维护窗口 %s–%s", firstNonEmpty(p.general.idleWindowStart, "03:00"), firstNonEmpty(p.general.idleWindowEnd, "06:00"))
			dotCol = st.okFg
		}
		braunPill(c, st.inputBg, pal.Muted, pal.Border, &dotCol, statusLbl)
		if braunSwitch(c, pal, "gen-idle-sw", "启用凌晨空闲自动重连", p.general.idleEnabled, false) {
			p.general.idleEnabled = !p.general.idleEnabled
		}
	}, func() {
		ui.Column(c).
			FillWidth().
			Padding(12, 14).
			Gap(10).
			Radius(10).
			Background(st.inputBg).
			Border(1, pal.Border).
			Children(func() {
				ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.End).Children(func() {
					braunFieldInput(c, pal, "gen-idle-start", "开始时间", "03:00", &p.general.idleWindowStart, false)
					braunFieldInput(c, pal, "gen-idle-end", "结束时间", "06:00", &p.general.idleWindowEnd, false)
					braunFieldInput(c, pal, "gen-idle-mins", "空闲判定 (分钟)", "10", &p.general.idleMinutesText, false)
				})
				liveInfo := firstNonEmpty(p.general.idleNotice, p.general.idleStatus.LastSummary, "仅重连无活跃流式输出的空闲 Agent，正在运行的会话与会议录音不受影响。")
				if p.general.idleStatus.NextRunAt != "" {
					liveInfo += " · 下次巡检：" + p.general.idleStatus.NextRunAt
				}
				ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, liveInfo).FontSize(12).TextColor(pal.Muted).Grow(1).MinWidth(180)
					if braunButton(c, pal, "gen-idle-run-now", btnSecondary, "refresh", "立即重连空闲 Agent", false).Clicked() {
						p.runIdleReconnectNowAsync(svc)
					}
					if braunButton(c, pal, "gen-idle-save", btnPrimary, "check", "保存维护计划", false).Clicked() {
						mins, err := strconv.Atoi(strings.TrimSpace(p.general.idleMinutesText))
						if err != nil || mins <= 0 {
							mins = 10
						}
						p.saveIdleReconnectAsync(idleReconnectStatus{
							Enabled:     p.general.idleEnabled,
							WindowStart: firstNonEmpty(p.general.idleWindowStart, "03:00"),
							WindowEnd:   firstNonEmpty(p.general.idleWindowEnd, "06:00"),
							IdleMinutes: mins,
						}, svc)
					}
				})
			})
	})

	// 6. 个人办公画像 (OfficePersonaCard.tsx)
	braunCard(c, pal, "general-persona-card", "个人办公画像", "让星序与所有 AI 助手记住你的称呼、岗位角色、汇报受众与写作偏好（/api/v1/office/profile）", func() {
		if braunButton(c, pal, "general-reset-profile", btnSecondary, "refresh", "重置", false).Clicked() {
			p.general.writingStyle = "concise_exec"
			p.general.toneRules = ""
			p.general.glossary = ""
			p.general.avoidWords = ""
			p.pushToast("已重置写作偏好草稿", state.ToastInfo)
		}
		if braunAccessButton(c, pal, "general-save-profile", btnPrimary, "check", "保存", "保存办公人格", false).Clicked() {
			p.saveOfficeProfileAsync(api.OfficePersonaProfile{
				DisplayName:     strings.TrimSpace(p.general.displayName),
				Role:            strings.TrimSpace(p.general.role),
				Department:      strings.TrimSpace(p.general.department),
				DefaultAudience: strings.TrimSpace(p.general.defaultAudience),
				WritingStyle:    p.general.writingStyle,
				ToneRules:       strings.TrimSpace(p.general.toneRules),
				Glossary:        strings.TrimSpace(p.general.glossary),
				AvoidWords:      strings.TrimSpace(p.general.avoidWords),
				AutoInjectChat:  p.general.autoInjectChat,
			}, svc)
		}
	}, func() {
		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			braunFieldInput(c, pal, "gen-display-name", "你的称呼 / 姓名", "如：陆维", &p.general.displayName, false)
			braunFieldInput(c, pal, "gen-role", "角色 / 岗位", "如：架构负责人", &p.general.role, false)
		})
		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			braunFieldInput(c, pal, "gen-department", "所属部门", "如：基础架构部", &p.general.department, false)
			braunFieldInput(c, pal, "gen-audience", "默认汇报受众", "如：技术委员会 / 管理层", &p.general.defaultAudience, false)
		})

		// 4 selectable Braun writing-style cards
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "默认写作风格").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
				for _, opt := range writingStyleOptions {
					opt := opt
					selected := p.general.writingStyle == opt.ID
					tile := ui.ButtonBase(c.Key("gen-style-" + opt.ID)).
						Grow(1).
						MinWidth(170).
						Padding(10, 12).
						Radius(9).
						AlignItems(ui.Start).
						Cursor(ui.CursorPointer).
						Label("写作风格 " + opt.Title)
					if selected {
						tile.Background(st.keyBg).
							BorderWidth(1, 1, 2, 1).
							BorderColor(st.orangeBar).
							Shadow(0, 1, 2, 0, st.keyShadow)
					} else {
						tile.Background(st.inputBg).Border(1, pal.Border)
					}
					tile.Children(func() {
						ui.Column(c).FillWidth().Gap(3).Children(func() {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, opt.Title).FontSize(12.5).FontWeight(650).TextColor(pal.Ink).Grow(1)
								if selected {
									theme.StatusDot(c, st.orangeBar, 7)
								}
							})
							ui.Text(c, opt.Desc).FontSize(11).LineHeight(1.4).TextColor(pal.Muted)
						})
					})
					if tile.Clicked() {
						p.general.writingStyle = opt.ID
					}
				}
			})
		})

		braunTextArea(c, pal, "gen-tone", "语气规范", "如：结论先行、量化指标优先、避免空泛套话", &p.general.toneRules, 64)
		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			braunFieldInput(c, pal, "gen-glossary", "专有术语表", "Astrorder, 识海, MyGo", &p.general.glossary, false)
			braunFieldInput(c, pal, "gen-avoid", "禁用词", "空泛口号, 待定", &p.general.avoidWords, false)
		})

		braunRow(c, pal, "gen-autoinject-row", "对话自动注入办公画像", "开启后在新建会话与周报起草时自动附加称呼、风格与专有术语", func() {
			if braunSwitch(c, pal, "gen-autoinject-sw", "自动注入办公人格", p.general.autoInjectChat, false) {
				p.general.autoInjectChat = !p.general.autoInjectChat
			}
		})
	})

	// 7a. 办公指令中心 (OfficeCommandCenterCard.tsx)
	braunCard(c, pal, "general-routing-card", "办公指令中心", "将网页哨兵 OA 审批与待办事件自动路由至指定指令会话（/api/v1/office/routing）", func() {
		if braunButton(c, pal, "general-save-routing", btnSecondary, "check", "保存路由", false).Clicked() {
			p.saveOfficeRoutingAsync(api.OfficeCommandCenterSettings{
				Enabled:        p.general.routingEnabled,
				SessionKey:     strings.TrimSpace(p.general.routingSession),
				Silent:         p.general.routingSilent,
				OAOnly:         p.general.routingOAOnly,
				PromptTemplate: strings.TrimSpace(p.general.routingPrompt),
			}, svc)
		}
	}, func() {
		braunRow(c, pal, "gen-routing-enabled", "启用办公收件箱自动路由", "检测到待审批 OA 或网页变更时自动触发指定会话处理", func() {
			if braunSwitch(c, pal, "gen-routing-sw", "启用办公指令路由", p.general.routingEnabled, false) {
				p.general.routingEnabled = !p.general.routingEnabled
			}
		})
		braunFieldInput(c, pal, "gen-routing-session", "目标指令会话 Key", "agentId::sessionId", &p.general.routingSession, false)
		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			ui.Row(c).Grow(1).MinWidth(220).Children(func() {
				braunRow(c, pal, "gen-routing-silent", "静默执行模式", "后台汇总并减少非关键弹窗打扰", func() {
					if braunSwitch(c, pal, "gen-routing-silent-sw", "静默模式", p.general.routingSilent, false) {
						p.general.routingSilent = !p.general.routingSilent
					}
				})
			})
			ui.Row(c).Grow(1).MinWidth(220).Children(func() {
				braunRow(c, pal, "gen-routing-oa", "仅限 OA 审批事件", "仅路由 OA 审批单与签核类通知", func() {
					if braunSwitch(c, pal, "gen-routing-oa-sw", "仅 OA 范围", p.general.routingOAOnly, false) {
						p.general.routingOAOnly = !p.general.routingOAOnly
					}
				})
			})
		})
		braunFieldInput(c, pal, "gen-routing-prompt", "附加提示词模板", "可选：自定义路由指令前言", &p.general.routingPrompt, false)
	})

	// 7b. 工作区监听 (WorkspaceWatchCard.tsx)
	braunCard(c, pal, "general-watches-card", "工作区监听", "监测指定本地目录中的新文件或文档更新，静默通知指挥中枢（/api/v1/workspace-watches）", func() {
		braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("%d 条监听规则", len(p.general.watches)))
	}, func() {
		if len(p.general.watches) == 0 {
			ui.Text(c, "尚未配置目录文件哨兵规则。当在工作区添加文件监听后将在此实时显示状态。").
				FontSize(12).TextColor(pal.Subtle)
		} else {
			for i, w := range p.general.watches {
				dot := st.okFg
				stLbl := "监听中"
				if !w.Enabled {
					dot = pal.Subtle
					stLbl = "已暂停"
				}
				ui.Row(c).
					Key(fmt.Sprintf("gen-watch-%d-%s", i, w.ID)).
					FillWidth().
					Padding(9, 12).
					Gap(8).
					AlignItems(ui.Center).
					Radius(8).
					Background(st.inputBg).
					Border(1, pal.Border).
					Children(func() {
						theme.StatusDot(c, dot, 7)
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, firstNonEmpty(w.Name, w.Workspace, w.ID)).FontSize(12.5).FontWeight(600).TextColor(pal.Ink)
							ui.Text(c, w.Workspace).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().TruncateMiddle()
						})
						if len(w.Patterns) > 0 {
							braunPill(c, st.keyBg, pal.Muted, pal.Border, nil, strings.Join(w.Patterns, ", "))
						}
						braunPill(c, st.keyBg, dot, pal.Border, &dot, stLbl)
					})
			}
		}
	})

	// 7c. 办公数据治理 (OfficeGovernanceCard.tsx)
	braunCard(c, pal, "general-governance-card", "办公数据治理", "定义跨 Agent 共享偏好、敏感项目分级规则、强制脱敏护栏与自托管安全模型清单（/api/v1/office/governance）", func() {
		if braunButton(c, pal, "general-save-gov", btnSecondary, "check", "保存治理策略", false).Clicked() {
			payload := map[string]any{}
			for k, v := range p.general.govRaw {
				payload[k] = v
			}
			payload["enabled"] = p.general.govEnabled
			payload["require_desensitization"] = p.general.govRequireRedact
			payload["sensitivity_rules"] = splitCommaList(p.general.govSensitivityRules)
			payload["self_hosted_models"] = splitCommaList(p.general.govSelfHostedModels)
			p.saveOfficeGovernanceAsync(payload, svc)
		}
	}, func() {
		braunRow(c, pal, "gen-gov-enabled", "启用项目数据治理", "对敏感项目强制校验模型白名单与脱敏策略", func() {
			if braunSwitch(c, pal, "gen-gov-enabled-sw", "启用治理策略", p.general.govEnabled, false) {
				p.general.govEnabled = !p.general.govEnabled
			}
		})
		braunRow(c, pal, "gen-gov-redact", "强制先脱敏后发送", "发送上下文至外部模型前要求经过隐私脱敏拦截", func() {
			if braunSwitch(c, pal, "gen-gov-redact-sw", "强制脱敏", p.general.govRequireRedact, false) {
				p.general.govRequireRedact = !p.general.govRequireRedact
			}
		})
		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			braunFieldInput(c, pal, "gen-gov-rules", "敏感路径 / 规则（逗号分隔）", "finance/, hr/, *.secret", &p.general.govSensitivityRules, false)
			braunFieldInput(c, pal, "gen-gov-models", "自托管安全模型（逗号分隔）", "qwen-local, deepseek-intranet", &p.general.govSelfHostedModels, false)
		})
	})

	// 8. 外观与主题 (AppearanceSettingsPage.tsx — placed neatly at bottom per GeneralSettingsPage.tsx)
	stSectionBlock(c, pal, "general-appearance-section", "外观与主题", "切换 Braun ET66 浅色 / 深色界面模式、主题配色方案与悬浮性能指示条", nil, func() {
		// 明暗主题
		stSettingRow(c, pal, "general-theme-row", "明暗主题", "在 Braun ET66 暖白纸感浅色与低噪炭黑深色之间即时切换", true, func() {
			if next, changed := braunSegmented(c, pal, "general-theme-seg", []segOption{
				{Value: "light", Label: "浅色"},
				{Value: "dark", Label: "深色"},
				{Value: "system", Label: "跟随系统"},
			}, p.general.appearanceMode); changed {
				p.general.appearanceMode = next
				if next == "light" && dark {
					if p.cb.OnToggleTheme != nil {
						p.cb.OnToggleTheme()
					} else if p.store != nil {
						p.store.SetDark(false)
					}
				} else if next == "dark" && !dark {
					if p.cb.OnToggleTheme != nil {
						p.cb.OnToggleTheme()
					} else if p.store != nil {
						p.store.SetDark(true)
					}
				}
			}
			if braunButton(c, pal, "general-theme-toggle-btn", btnSecondary, "theme-moon", "切换主题", false).Clicked() {
				if p.cb.OnToggleTheme != nil {
					p.cb.OnToggleTheme()
				} else if p.store != nil {
					p.store.ToggleTheme()
				}
			}
		})

		// OLED 纯黑深色
		stSettingRow(c, pal, "general-oled-row", "OLED 纯黑深色", "深色模式下将背景面板压暗至纯黑，降低 OLED 屏幕功耗与眩光", true, func() {
			if braunSwitch(c, pal, "general-oled-sw", "OLED 纯黑深色", p.general.oledBlack, false) {
				p.general.oledBlack = !p.general.oledBlack
			}
		})

		// 主题预设 Swatch Grid
		ui.Column(c).FillWidth().Padding(14, 0, 14, 0).Gap(10).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
			ui.Text(c, "主题预设").FontSize(14).FontWeight(600).TextColor(pal.Ink)
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
				for _, preset := range accentPresets {
					preset := preset
					selected := p.general.accentPreset == preset.ID
					btn := ui.ButtonBase(c.Key("gen-accent-" + preset.ID)).
						Grow(1).
						MinWidth(210).
						Padding(9, 12).
						Gap(10).
						Radius(9).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("主题预设 " + preset.Label)
					if selected {
						btn.Background(st.keyBg).
							BorderWidth(1, 1, 2, 1).
							BorderColor(ui.Hex(preset.Hex)).
							Shadow(0, 1, 2, 0, st.keyShadow)
					} else {
						btn.Background(st.inputBg).Border(1, pal.Border)
					}
					btn.Children(func() {
						ui.Box(c).Size(18, 18).Radius(9).Background(ui.Hex(preset.Hex)).Border(1, pal.Border).Shrink(0)
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, preset.Label).FontSize(12.5).FontWeight(600).TextColor(pal.Ink)
							ui.Text(c, preset.Desc).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
						})
						if selected {
							if svg := theme.Icon("check"); svg != nil {
								ui.Icon(c, svg).FontSize(13).TextColor(ui.Hex(preset.Hex)).Shrink(0)
							}
						}
					})
					if btn.Clicked() {
						p.general.accentPreset = preset.ID
						p.pushToast("已选择主题配色："+preset.Label, state.ToastInfo)
					}
				}
			})
		})

		// Compact 性能监控 HUD switch tucked neatly inside 外观与主题
		hudLabel := "已关闭"
		if perfHUD {
			hudLabel = "已开启"
		}
		stSettingRow(c, pal, "general-perfhud-row", "性能监控 HUD (F12)", "在工作台右上角显示轻量化 Braun LCD 帧率 / 内存 / 协程实时胶囊", true, func() {
			ui.Text(c, hudLabel).FontSize(12).TextColor(pal.Muted).NoWrap()
			if braunSwitch(c, pal, "general-perfhud-switch", "切换性能 HUD", perfHUD, false) {
				if p.cb.OnTogglePerfHUD != nil {
					p.cb.OnTogglePerfHUD()
				} else if p.store != nil {
					p.store.TogglePerfHUD()
				}
			}
		})
	})
}
