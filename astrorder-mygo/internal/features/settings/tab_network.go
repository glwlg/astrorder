package settings

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type networkTabState struct {
	cfg            api.NetworkConfig
	publicURL      string
	allowedOrigins []string
	newOrigin      string
	authenticated  bool
	hasAuthCheck   bool
	healthOK       bool
	healthAt       string
	revealToken    bool
}

func (p *Page) initNetworkDefaults() {
	p.network = networkTabState{
		cfg: api.NetworkConfig{
			LocalIP: "127.0.0.1",
			Port:    30001,
		},
	}
}

func (p *Page) loadNetworkAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var (
			cfg     api.NetworkConfig
			cfgErr  error
			authOK  bool
			authErr error
			hlErr   error
		)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			cfg, cfgErr = p.client.GetNetworkConfig(ctx)
		}()
		go func() {
			defer wg.Done()
			authOK, authErr = p.client.GetAuthSession(ctx)
		}()
		go func() {
			defer wg.Done()
			_, hlErr = p.client.Health(ctx)
		}()
		wg.Wait()

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabNetwork] = false
		if cfgErr != nil && authErr != nil {
			p.inbox.tabErr[state.SettingsTabNetwork] = "加载网络配置失败：" + cfgErr.Error()
		} else {
			if cfgErr == nil {
				p.inbox.networkCfg = cfg
				p.inbox.hasNetwork = true
			}
			if authErr == nil {
				p.inbox.authenticated = authOK
				p.inbox.hasAuthCheck = true
			}
			p.inbox.healthCheckOK = hlErr == nil
			p.inbox.healthCheckAt = time.Now().Format("15:04:05")
			delete(p.inbox.tabErr, state.SettingsTabNetwork)
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) drainNetworkLocked() {
	if p.inbox.hasNetwork {
		p.inbox.hasNetwork = false
		p.network.cfg = p.inbox.networkCfg
		p.network.publicURL = p.inbox.networkCfg.PublicURL
		p.network.allowedOrigins = append([]string(nil), p.inbox.networkCfg.AllowedOrigins...)
	}
	if p.inbox.hasAuthCheck {
		p.inbox.hasAuthCheck = false
		p.network.authenticated = p.inbox.authenticated
		p.network.hasAuthCheck = true
	}
	if p.inbox.healthCheckAt != "" {
		p.network.healthOK = p.inbox.healthCheckOK
		p.network.healthAt = p.inbox.healthCheckAt
		p.inbox.healthCheckAt = ""
	}
}

func (p *Page) saveNetworkAsync(pubURL string, origins []string) {
	cleanPub := strings.TrimRight(strings.TrimSpace(pubURL), "/")
	dedup := make([]string, 0, len(origins)+1)
	seen := map[string]bool{}
	for _, o := range origins {
		s := strings.TrimRight(strings.TrimSpace(o), "/")
		if s != "" && !seen[s] {
			seen[s] = true
			dedup = append(dedup, s)
		}
	}
	if cleanPub != "" && !seen[cleanPub] {
		dedup = append(dedup, cleanPub)
	}

	if p.client == nil {
		p.network.publicURL = cleanPub
		p.network.allowedOrigins = dedup
		p.pushToast("网络配置已更新", state.ToastSuccess)
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabNetwork] = true
	p.mu.Unlock()
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveNetworkConfig(ctx, cleanPub, dedup)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabNetwork] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabNetwork] = "保存网络配置失败：" + err.Error()
		} else {
			p.inbox.networkCfg = saved
			p.inbox.hasNetwork = true
			p.inbox.tabNotice[state.SettingsTabNetwork] = "网络与远程访问配置已保存并立即生效"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("网络配置已保存", state.ToastSuccess)
		}
		p.notifyAsync()
	}()
}

func (p *Page) addAllowedOrigin(raw string) {
	cand := strings.TrimRight(strings.TrimSpace(raw), "/")
	if cand == "" {
		return
	}
	for _, o := range p.network.allowedOrigins {
		if o == cand {
			return
		}
	}
	p.network.allowedOrigins = append(p.network.allowedOrigins, cand)
}

func (p *Page) renderNetworkTab(pal theme.Palette) {
	busy, _, _ := p.tabMeta(state.SettingsTabNetwork)
	st := tokensFor(pal)

	var wsConnected bool
	var wsErr string
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			wsConnected = st.Connected
			wsErr = st.ConnectionError
		})
	}

	endpointURL := "同源相对路径 (/)"
	clientToken := ""
	if p.client != nil {
		u, tok := p.client.Endpoint()
		if u != "" {
			endpointURL = u
		}
		clientToken = tok
	}
	localIP := firstNonEmpty(p.network.cfg.LocalIP, "127.0.0.1")
	port := p.network.cfg.Port
	if port <= 0 {
		port = 30001
	}
	lanURL := fmt.Sprintf("http://%s:%d", localIP, port)
	effectiveToken := firstNonEmpty(p.network.cfg.Token, clientToken)

	// 1:1 WebView heading (NetworkSettingsPage.tsx)
	settingsPageHeading(pal, "网络与远程访问", "配置移动端 PWA、内网穿透公网地址、CORS 跨域白名单与远程配对凭据", busy, func() {
		braunButton(pal, "net-probe-btn", btnSecondary, "wifi", "检测连通性", p.client == nil).OnClick(func() {
			p.ensureTabLoaded(state.SettingsTabNetwork, true)
			p.bumpUI()
		})
		braunButton(pal, "net-save-btn", btnPrimary, "check", "保存网络配置", false).OnClick(func() {
			p.saveNetworkAsync(p.network.publicURL, p.network.allowedOrigins)
		})
	})

	// 1. Backend Endpoint & Live WebSocket / Auth Status
	braunCard(pal, "net-status-card", "后端端点与实时通道状态", "监测当前 Astrorder 后端 API 端点、WebSocket 实时事件流与会话鉴权状态", nil, func() {
		wsDot := st.warnFg
		wsText := "WebSocket 未连接"
		if wsConnected {
			wsDot = st.okFg
			wsText = "WebSocket 实时在线"
		}
		authDot := pal.Subtle
		authText := "鉴权未检测"
		if p.network.hasAuthCheck {
			if p.network.authenticated {
				authDot = st.okFg
				authText = "会话已认证"
			} else {
				authDot = st.dangerFg
				authText = "会话未认证"
			}
		}

		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			braunPill(st.inputBg, wsDot, pal.Border, &wsDot, wsText)
			braunPill(st.inputBg, authDot, pal.Border, &authDot, authText)
			if p.network.healthAt != "" {
				hlDot := st.okFg
				hlLbl := "健康检查正常 (" + p.network.healthAt + ")"
				if !p.network.healthOK {
					hlDot = st.dangerFg
					hlLbl = "健康检查异常 (" + p.network.healthAt + ")"
				}
				braunPill(st.inputBg, hlDot, pal.Border, &hlDot, hlLbl)
			}
		})

		if wsErr != "" {
			braunBanner(pal, "net-ws-err", "warn", "实时事件流异常："+wsErr)
		}

		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(10)).Children(func() {
			braunMetricCard(pal, "net-m-ep", "当前后端端点", endpointURL, "Astrorder Client Endpoint", pal.Ink)
			braunMetricCard(pal, "net-m-lan", "局域网访问地址 (LAN)", lanURL, fmt.Sprintf("监听端口 %d", port), pal.Blue)
		})
	})

	// 2. 移动端 (PWA) 与外网访问地址 & CORS Allowed Origins
	braunCard(pal, "net-remote-card", "移动端 (PWA) 与外网访问地址", "配置反向代理 / 内网穿透公网域名与允许跨域访问的来源白名单（/api/v1/network/config）", nil, func() {
		braunFieldInput(pal, "net-public-url", "外网访问地址 (Public URL)", "https://my.astrorder.dev", &p.network.publicURL, false)

		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.End)).Children(func() {
			braunFieldInput(pal, "net-new-origin", "添加跨域白名单来源 (Allowed Origin)", "https://app.example.com", &p.network.newOrigin, false, p.bumpInput)
			braunButton(pal, "net-add-origin", btnSecondary, "plus", "添加来源", p.bindInputDisabled(func() bool {
				return strings.TrimSpace(p.network.newOrigin) == ""
			})).OnClick(func() {
				p.addAllowedOrigin(p.network.newOrigin)
				p.network.newOrigin = ""
				p.bumpUI()
			})
		})

		// Quick-add origin chips
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text("快捷添加：").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
			braunButton(pal, "net-quick-lan", btnSoft, "plus", lanURL, false).OnClick(func() {
				p.addAllowedOrigin(lanURL)
				p.bumpUI()
			})
			localOrigin := fmt.Sprintf("http://localhost:%d", port)
			braunButton(pal, "net-quick-local", btnSoft, "plus", localOrigin, false).OnClick(func() {
				p.addAllowedOrigin(localOrigin)
				p.bumpUI()
			})
		})

		if len(p.network.allowedOrigins) == 0 {
			ui.Text("尚未配置额外允许来源（默认仅同源及本机回环地址）。").Style(style.FontSize(12), style.TextColor(pal.Subtle))
		} else {
			for i := 0; i < len(p.network.allowedOrigins); i++ {
				origin := p.network.allowedOrigins[i]
				ui.Row().
					Key(fmt.Sprintf("net-origin-%d-%s", i, origin)).
					Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
					Children(func() {
						ui.Text(origin).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						braunAccessButton(pal, fmt.Sprintf("net-rm-origin-%d", i), btnDanger, "trash", "移除", "移除来源 "+origin, false).OnClick(func() {
							next := make([]string, 0, len(p.network.allowedOrigins))
							for _, o := range p.network.allowedOrigins {
								if o != origin {
									next = append(next, o)
								}
							}
							p.network.allowedOrigins = next
							p.bumpUI()
						})
					})
			}
		}
	})

	// 3. 远程配对与认证凭据 (Bearer Token masked by default!)
	braunCard(pal, "net-pairing-card", "远程配对与认证凭据", "用于局域网手机 PWA 或远程客户端接入星序后端；令牌默认脱敏隐藏", nil, func() {
		pairAddr := firstNonEmpty(strings.TrimRight(strings.TrimSpace(p.network.publicURL), "/"), lanURL)
		braunRow(pal, "net-pair-addr", "推荐客户端接入地址", pairAddr, func() {
			braunButton(pal, "net-copy-addr", btnSecondary, "copy", "复制地址", false).OnClick(func() {
				copyToClipboard(pairAddr)
				p.pushToast("已复制接入地址", state.ToastSuccess)
			})
		})

		tokDisplay := maskSecretToken(effectiveToken)
		if p.network.revealToken && effectiveToken != "" {
			tokDisplay = effectiveToken
		}
		braunRow(pal, "net-pair-token", "访问令牌 (Bearer Token)", tokDisplay, func() {
			toggleLbl := "显示"
			if p.network.revealToken {
				toggleLbl = "隐藏"
			}
			braunButton(pal, "net-toggle-tok", btnSecondary, "eye", toggleLbl, effectiveToken == "").OnClick(func() {
				p.network.revealToken = !p.network.revealToken
				p.bumpUI()
			})
			braunButton(pal, "net-copy-tok", btnSecondary, "copy", "复制令牌", effectiveToken == "").OnClick(func() {
				copyToClipboard(effectiveToken)
				p.pushToast("已复制访问令牌", state.ToastSuccess)
			})
		})
	})
}
