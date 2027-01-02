package collab

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) loadWeChatMP(force bool) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if !force && (p.wxMPLoaded || p.wxMPLoading) {
		p.mu.Unlock()
		return
	}
	p.wxMPLoading = true
	p.wxMPError = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		st, err := p.client.GetWeChatMPStatus(ctx)

		p.mu.Lock()
		p.wxMPLoading = false
		if err != nil {
			p.wxMPError = "读取微信公众号零明文代理状态失败：" + err.Error()
		} else {
			p.wxMPLoaded = true
			p.wxMPStatus = st
			if len(st.Secrets) > 0 && st.Secrets[0].Slug != "" {
				p.wxMPPendingAlias = st.Secrets[0].Slug
			}
		}
		p.mu.Unlock()
		p.notify()
	}()
}

func diagnoseWeChatMPError(raw string) string {
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "40164") || strings.Contains(low, "invalid ip"):
		return "诊断建议：当前出口 IP 未加入微信公众号 IP 白名单，请在微信公众平台 → 设置与开发 → 基本配置中添加白名单 IP。"
	case strings.Contains(low, "40013"):
		return "诊断建议：AppID 格式或归属不正确，请核对密钥库中配置的微信公众号 AppID。"
	case strings.Contains(low, "40125"):
		return "诊断建议：AppSecret 无效或已被重置，请在微信公众平台重新生成后更新密钥库凭证。"
	default:
		return ""
	}
}

func (p *Page) renderWeChatMPTab(pal theme.Palette) {
	p.mu.RLock()
	st := p.wxMPStatus
	wxErr := p.wxMPError
	loading := p.wxMPLoading
	busy := p.wxMPBusy
	proxyRes := p.wxMPProxyResult
	proxySummary := p.wxMPProxySummary
	proxyHint := p.wxMPProxyErrHint
	proxyOK := p.wxMPProxyOK
	p.mu.RUnlock()

	pluginEnabled := true
	if p.store != nil {
		pluginEnabled = p.store.IsPluginEnabled("wechat-mp-secret")
	}

	readyCount := 0
	totalBoundBots := 0
	for _, sec := range st.Secrets {
		if sec.Enabled {
			readyCount++
		}
		totalBoundBots += len(sec.BoundBots)
	}

	ui.ScrollView().Key("collab-wechat-mp-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(18, 22), s.Gap(16), s.MaxWidth(1080)).Children(func() {
			renderErrorBanner(pal, wxErr)

			// --- Section 1: Zero-Exposure Broker Status Hero Card ---
			braunCard(pal, "wxmp-broker-status-card", func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.Box().
						Style(s.Width(42), s.Height(42), s.Radius(11), s.Background(pal.EmeraldSoft), s.BorderWidth(1), s.BorderColor(pal.Emerald), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
						Children(func() {
							svgIcon("approval-auto", 20, pal.Emerald)
						})

					ui.Column().Style(s.Grow(1), s.MinWidth(220), s.Gap(3)).Children(func() {
						ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
							ui.Text("微信公众号零明文发布中枢 (wechat-mp-secret)").Style(s.FontSize(15.5), s.FontWeight(700), s.TextColor(pal.Ink))
							if st.Configured && readyCount > 0 {
								statusPill(pal, "零明文代理就绪", pal.Emerald, pal.EmeraldSoft, true)
							} else if st.Configured {
								statusPill(pal, "凭证已停用", pal.Amber, pal.AmberSoft, true)
							} else {
								statusPill(pal, "尚未配置公众号凭证", pal.Amber, pal.AmberSoft, true)
							}
							if pluginEnabled {
								statusPill(pal, "插件已启用", pal.Blue, pal.BlueSoft, false)
							} else {
								statusPill(pal, "插件未启用", pal.Muted, pal.WellBg, false)
							}
						})
						ui.Text("AppSecret 全程本机加密托管，由星序代理自动换取 2 小时短期 stable_token 并注入 api.weixin.qq.com 请求，Agent 永不接触真实密钥。").
							Style(s.FontSize(12), s.TextColor(pal.Muted))

					})

					if loading {
						theme.LiveSpinner(pal, 15)
					}
					refBtn := keycapBtn(pal, "wxmp-refresh-btn", "refresh", "刷新状态", "重新检查公众号密钥与审计日志", loading)
					refBtn.OnClick(func() {
						p.loadWeChatMP(true)
					})
				})

				// Readiness LCD telemetry strip
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Wrap(true), s.Padding(8, 0, 0, 0), s.BorderColor(pal.Border), s.BorderWidth(1, 0, 0, 0)).Children(func() {
					renderMetricPill(pal, "公众号密钥", fmt.Sprintf("%d 项 (%d 启用)", len(st.Secrets), readyCount))
					renderMetricPill(pal, "已授权专才 Bot", fmt.Sprintf("%d 个", totalBoundBots))
					renderMetricPill(pal, "近期代理审计", fmt.Sprintf("%d 条", len(st.Audit)))
					renderMetricPill(pal, "安全等级", "L1 零明文令牌代换")
				})
			})

			// --- Section 2: Configured Account & Secret Binding Readiness ---
			braunCard(pal, "wxmp-accounts-card", func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					svgIcon("bot", 15, pal.Orange)
					ui.Textf("已配置公众号与 Bot 授权就绪态 (%d)", len(st.Secrets)).Style(s.FontSize(14), s.FontWeight(700), s.TextColor(pal.Ink))
				})

				if len(st.Secrets) == 0 {
					ui.Box().Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(9), s.Background(pal.CanvasBg), s.BorderWidth(1), s.BorderColor(pal.Border)).Children(func() {
						ui.Text("未检测到 provider_id 为 wechat-mp（或 slug 含 wechat_mp）的加密凭证。请先在设置 → 密钥管理中添加微信公众号 AppID / AppSecret，并在「机器人」页签授权给发文专才 Bot。").
							Style(s.FontSize(12), s.TextColor(pal.Muted))

					})
				} else {
					ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						for _, sec := range st.Secrets {
							sec := sec
							p.renderWeChatMPSecretCard(pal, sec, busy)
						}
					})
				}
			})

			// --- Section 3: Quick Draft / Media Inspection & Proxy Test (WeChatMPProxyHTTP) ---
			braunCard(pal, "wxmp-proxy-lab-card", func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					svgIcon("bolt", 15, pal.Orange)
					ui.Text("草稿箱 / 素材库状态巡检与零明文代理测试").Style(s.FontSize(14), s.FontWeight(700), s.TextColor(pal.Ink))
					ui.Box().Style(s.Grow(1))
					ui.Text("通过 POST /api/v1/agent/invoke (secrets.http) 发起零明文受控调用").Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle))
				})

				// Quick inspection presets
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
					ui.Text("快捷巡检:").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted))

					draftListBtn := keycapBtn(pal, "wxmp-preset-drafts", "file", "查询草稿箱列表", "调用 cgi-bin/draft/batchget 检查草稿数", busy != "")
					draftListBtn.OnClick(func() {
						p.wxMPMethod = http.MethodPost
						p.setStrField("wxmp-url-input", &p.wxMPTargetURL, "https://api.weixin.qq.com/cgi-bin/draft/batchget")
						p.setStrField("wxmp-body-input", &p.wxMPBodyJSON, `{"offset":0,"count":10,"no_content":1}`)
						p.runWeChatMPProxyTest()
					})

					mediaListBtn := keycapBtn(pal, "wxmp-preset-media", "image", "查询永久素材", "调用 cgi-bin/material/batchget_material 检查图片素材", busy != "")
					mediaListBtn.OnClick(func() {
						p.wxMPMethod = http.MethodPost
						p.setStrField("wxmp-url-input", &p.wxMPTargetURL, "https://api.weixin.qq.com/cgi-bin/material/batchget_material")
						p.setStrField("wxmp-body-input", &p.wxMPBodyJSON, `{"type":"image","offset":0,"count":10}`)
						p.runWeChatMPProxyTest()
					})

					draftCountBtn := keycapBtn(pal, "wxmp-preset-count", "activity", "查询草稿总数", "调用 cgi-bin/draft/count", busy != "")
					draftCountBtn.OnClick(func() {
						p.wxMPMethod = http.MethodGet
						p.setStrField("wxmp-url-input", &p.wxMPTargetURL, "https://api.weixin.qq.com/cgi-bin/draft/count")
						p.setStrField("wxmp-body-input", &p.wxMPBodyJSON, "")
						p.runWeChatMPProxyTest()
					})
				})

				aliasSig := p.strSig("wxmp-alias-input", &p.wxMPAlias)
				urlSig := p.strSig("wxmp-url-input", &p.wxMPTargetURL)

				// Custom proxy test builder
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.End), s.Wrap(true)).Children(func() {
					ui.Box().Style(s.Width(180)).Children(func() {
						p.braunTextField(pal, "wxmp-alias-input", "密钥别名 (alias) *", "wechat_mp", &p.wxMPAlias, false)
					})
					ui.Column().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
						ui.Text("方法").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted))
						ui.Row().Style(s.Padding(2, 2), s.Gap(2), s.Radius(8), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border)).Children(func() {
							for _, m := range []string{http.MethodPost, http.MethodGet} {
								m := m
								sel := strings.EqualFold(p.wxMPMethod, m)
								mbAttrs := []s.Attr{s.Height(26), s.Padding(0, 10), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)}
								if sel {
									mbAttrs = append(mbAttrs, s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.BorderStrong))
								}
								mb := ui.ButtonBase().
									Key("wxmp-method-" + m).
									Style(mbAttrs...).
									Label("方法 " + m)
								mb.Children(func() {
									ui.Text(m).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(650), s.TextColor(pal.Ink), s.SingleLine(true))
								})
								mb.OnClick(func() {
									p.wxMPMethod = m
									p.bump()
								})
							}
						})
					})
					ui.Box().Style(s.Grow(1), s.MinWidth(260)).Children(func() {
						p.braunTextField(pal, "wxmp-url-input", "微信官方 API URL *", "https://api.weixin.qq.com/cgi-bin/draft/batchget", &p.wxMPTargetURL, false)
					})
				})

				if strings.EqualFold(p.wxMPMethod, http.MethodPost) {
					p.braunTextArea(pal, "wxmp-body-input", "JSON 请求体（可选）", `{"offset":0,"count":10,"no_content":1}`, &p.wxMPBodyJSON, 54, 120, true)
				}

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8)).Children(func() {
					ui.Dynamic(func() {
						aVal := aliasSig.Get()
						uVal := urlSig.Get()
						runBtn := primaryBtn(pal, "wxmp-run-proxy-btn", "send", "执行代理测试", busy == "proxy" || strings.TrimSpace(aVal) == "" || strings.TrimSpace(uVal) == "")
						runBtn.OnClick(func() {
							p.runWeChatMPProxyTest()
						})
					})
				})

				if proxySummary != "" {
					renderInfoBanner(pal, proxyOK, proxySummary)
				}
				if proxyHint != "" {
					ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(pal.AmberSoft), s.BorderWidth(1), s.BorderColor(pal.Amber)).Children(func() {
						svgIcon("info", 14, pal.Amber)
						ui.Text(proxyHint).Style(s.FontSize(12), s.TextColor(pal.Amber), s.Grow(1))
					})
				}
				if proxyRes != "" {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.Text("代理响应结果").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted))
						ui.Box().
							Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(9), s.Background(pal.CodeBg), s.BorderWidth(1), s.BorderColor(pal.CodeBorder)).
							Children(func() {
								ui.Text(proxyRes).Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(pal.Ink)).Selectable()
							})
					})
				}
			})

			// --- Section 4: Recent Secret Broker Audit Trail ---
			if len(st.Audit) > 0 {
				braunCard(pal, "wxmp-audit-card", func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						svgIcon("clock", 14.5, pal.Muted)
						ui.Textf("零明文调用审计记录 (%d)", len(st.Audit)).Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(pal.Ink))
					})
					limit := len(st.Audit)
					if limit > 10 {
						limit = 10
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						for _, au := range st.Audit[:limit] {
							fg, bg, lbl := pal.Emerald, pal.EmeraldSoft, "放行"
							if !au.Allowed {
								fg, bg, lbl = pal.Red, pal.RedSoft, "拦截"
							}
							ui.Row().
								Key("wxmp-audit-"+au.ID).
								Style(s.Width(s.Fill), s.Padding(7, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(pal.CanvasBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
								Children(func() {
									statusPill(pal, lbl, fg, bg, true)
									if au.Alias != "" {
										ui.Text(au.Alias).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Orange), s.NoShrink(true))
									}
									actionTxt := au.Action
									if au.Target != "" {
										actionTxt += " → " + au.Target
									}
									ui.Text(actionTxt).Style(s.FontSize(12), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
									if au.BotName != "" {
										ui.Text(au.BotName).Style(s.FontSize(11), s.TextColor(pal.Muted), s.NoShrink(true))
									}
									if au.Timestamp != "" {
										ui.Text(compactTime(au.Timestamp)).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle), s.NoShrink(true))
									}
								})
						}
					})
				})
			}
		})
	})
}

func (p *Page) renderWeChatMPSecretCard(pal theme.Palette, sec api.SecretView, busy string) {
	ui.Column().
		Key("wxmp-secret-"+sec.ID).
		Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8), s.Radius(10), s.Background(pal.CanvasBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(sec.Name).Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(pal.Ink))
				ui.Box().Style(s.Padding(1, 7), s.Radius(5), s.Background(pal.WellBg)).Children(func() {
					ui.Text(sec.Slug).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Orange), s.SingleLine(true))
				})
				if sec.Enabled {
					statusPill(pal, "已启用", pal.Emerald, pal.EmeraldSoft, true)
				} else {
					statusPill(pal, "已停用", pal.Red, pal.RedSoft, true)
				}
				if sec.TokenExchange != nil && sec.TokenExchange.URL != "" {
					statusPill(pal, "stable_token 代换就绪", pal.Blue, pal.BlueSoft, false)
				}
				ui.Box().Style(s.Grow(1))

				useBtn := keycapBtn(pal, "wxmp-use-alias-"+sec.ID, "check", "选用别名", "填入下方零明文代理测试别名", false)
				useBtn.Label("选用别名 " + sec.Slug)
				useBtn.OnClick(func() {
					p.setStrField("wxmp-alias-input", &p.wxMPAlias, sec.Slug)
				})
				testBtn := keycapBtn(pal, "wxmp-test-secret-"+sec.ID, "bolt", "凭证体检", "验证 AppID/AppSecret 换取 token 是否正常", busy != "")
				testBtn.Label("体检 " + sec.Slug)
				testBtn.OnClick(func() {
					p.testWeChatMPSecret(sec)
				})
			})

			// Fields (AppID public value + AppSecret masked preview — NEVER plaintext!)
			if len(sec.Fields) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
					for _, f := range sec.Fields {
						val := f.PublicValue
						if f.Sensitive {
							if f.MaskedPreview != "" {
								val = f.MaskedPreview
							} else if f.HasValue {
								val = "•••••••• (加密托管)"
							} else {
								val = "未填写"
							}
						}
						if val == "" {
							val = "(空)"
						}
						ui.Row().Style(s.Padding(3, 8), s.Gap(5), s.Radius(6), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border)).Children(func() {
							ui.Text(f.Key+":").Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Muted))
							ui.Text(val).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(600), s.TextColor(pal.Ink))
						})
					}
				})
			}

			// Allowed hosts + Bound bots
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				if len(sec.AllowedHosts) > 0 {
					ui.Text("白名单域名: "+strings.Join(sec.AllowedHosts, ", ")).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Subtle))
				}
				if len(sec.BoundBots) > 0 {
					ui.Text("已授权 Bot:").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(pal.Muted))
					for _, bb := range sec.BoundBots {
						lbl := bb.BotName
						if lbl == "" {
							lbl = bb.BotSlug
						}
						statusPill(pal, lbl+" ("+bb.Alias+")", pal.Emerald, pal.EmeraldSoft, false)
					}
				} else {
					statusPill(pal, "尚未授权给任何专才 Bot", pal.Amber, pal.AmberSoft, false)
				}
			})
		})
}

func renderMetricPill(pal theme.Palette, label, val string) {
	ui.Column().
		Style(s.Padding(7, 11), s.Gap(2), s.Radius(8), s.Background(pal.CanvasBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.MinWidth(138)).
		Children(func() {
			ui.Text(label).Style(s.FontSize(10.5), s.TextColor(pal.Subtle), s.SingleLine(true))
			ui.Text(val).Style(s.Font("monospace"), s.FontSize(12.5), s.FontWeight(700), s.TextColor(pal.Ink), s.SingleLine(true))
		})
}

// --- WeChat MP API Actions ---

func (p *Page) testWeChatMPSecret(sec api.SecretView) {
	if p.client == nil || sec.ID == "" {
		return
	}
	p.mu.Lock()
	p.wxMPBusy = "test-secret"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.TestSecret(ctx, sec.ID)
		p.mu.Lock()
		p.wxMPBusy = ""
		if err != nil {
			p.wxMPProxyOK = false
			p.wxMPProxySummary = "凭证体检失败：" + err.Error()
			p.wxMPProxyErrHint = diagnoseWeChatMPError(err.Error())
		} else {
			raw := prettyJSON(res)
			p.wxMPProxyOK = true
			p.wxMPProxySummary = fmt.Sprintf("公众号凭证「%s」体检通过（stable_token 代换可用）", sec.Name)
			p.wxMPProxyResult = raw
			p.wxMPProxyErrHint = diagnoseWeChatMPError(raw)
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("凭证体检失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("公众号凭证体检通过", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) runWeChatMPProxyTest() {
	if p.client == nil {
		return
	}
	alias := strings.TrimSpace(p.wxMPAlias)
	method := strings.ToUpper(strings.TrimSpace(p.wxMPMethod))
	if method == "" {
		method = http.MethodPost
	}
	targetURL := strings.TrimSpace(p.wxMPTargetURL)
	if alias == "" || targetURL == "" {
		return
	}

	var parsedBody any
	if method != http.MethodGet && strings.TrimSpace(p.wxMPBodyJSON) != "" {
		if err := json.Unmarshal([]byte(p.wxMPBodyJSON), &parsedBody); err != nil {
			p.mu.Lock()
			p.wxMPProxyOK = false
			p.wxMPProxySummary = "请求体 JSON 格式有误：" + err.Error()
			p.mu.Unlock()
			p.bump()
			return
		}
	}

	p.mu.Lock()
	p.wxMPBusy = "proxy"
	p.wxMPProxySummary = ""
	p.wxMPProxyErrHint = ""
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.WeChatMPProxyHTTP(ctx, alias, method, targetURL, parsedBody)
		p.mu.Lock()
		p.wxMPBusy = ""
		if err != nil {
			p.wxMPProxyOK = false
			p.wxMPProxySummary = "零明文代理调用失败：" + err.Error()
			p.wxMPProxyErrHint = diagnoseWeChatMPError(err.Error())
		} else {
			raw := prettyJSON(res)
			p.wxMPProxyResult = raw
			p.wxMPProxyErrHint = diagnoseWeChatMPError(raw)
			if ec, ok := res["errcode"].(float64); ok && ec != 0 {
				errmsg, _ := res["errmsg"].(string)
				p.wxMPProxyOK = false
				p.wxMPProxySummary = fmt.Sprintf("微信接口返回错误 errcode=%.0f (%s)", ec, errmsg)
			} else {
				p.wxMPProxyOK = true
				if total, ok := res["total_count"].(float64); ok {
					p.wxMPProxySummary = fmt.Sprintf("零明文代理调用成功 · 共 %.0f 条记录", total)
				} else {
					p.wxMPProxySummary = "零明文代理调用成功（AppSecret 未离开本机加密进程）"
				}
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("公众号代理调用失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("公众号零明文代理调用完成", state.ToastSuccess)
		}
		p.notify()
	}()
}
