package collab

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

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
	p.invalidate()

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
		p.invalidate()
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

func (p *Page) renderWeChatMPTab(c *ui.Context, pal theme.Palette) {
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

	ui.Scroll(c).Key("collab-wechat-mp-scroll").Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(18, 22).Gap(16).MaxWidth(1080).Children(func() {
			renderErrorBanner(c, pal, wxErr)

			// --- Section 1: Zero-Exposure Broker Status Hero Card ---
			braunCard(c, pal, "wxmp-broker-status-card", func() {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Box(c).
						Size(42, 42).
						Radius(11).
						Background(pal.EmeraldSoft).
						Border(1, pal.Emerald).
						Center().
						Shrink(0).
						Children(func() {
							svgIcon(c, "approval-auto", 20, pal.Emerald)
						})

					ui.Column(c).Grow(1).MinWidth(220).Gap(3).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
							ui.Text(c, "微信公众号零明文发布中枢 (wechat-mp-secret)").FontSize(15.5).FontWeight(700).TextColor(pal.Ink)
							if st.Configured && readyCount > 0 {
								statusPill(c, pal, "零明文代理就绪", pal.Emerald, pal.EmeraldSoft, true)
							} else if st.Configured {
								statusPill(c, pal, "凭证已停用", pal.Amber, pal.AmberSoft, true)
							} else {
								statusPill(c, pal, "尚未配置公众号凭证", pal.Amber, pal.AmberSoft, true)
							}
							if pluginEnabled {
								statusPill(c, pal, "插件已启用", pal.Blue, pal.BlueSoft, false)
							} else {
								statusPill(c, pal, "插件未启用", pal.Muted, pal.WellBg, false)
							}
						})
						ui.Text(c, "AppSecret 全程本机加密托管，由星序代理自动换取 2 小时短期 stable_token 并注入 api.weixin.qq.com 请求，Agent 永不接触真实密钥。").
							FontSize(12).
							TextColor(pal.Muted).
							Wrap()
					})

					if loading {
						theme.LiveSpinner(c, pal, 15)
					}
					refBtn := keycapBtn(c, pal, "wxmp-refresh-btn", "refresh", "刷新状态", "重新检查公众号密钥与审计日志", loading)
					if refBtn.Clicked() {
						p.loadWeChatMP(true)
					}
				})

				// Readiness LCD telemetry strip
				ui.Row(c).FillWidth().Gap(10).Wrap().Padding(8, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
					renderMetricPill(c, pal, "公众号密钥", fmt.Sprintf("%d 项 (%d 启用)", len(st.Secrets), readyCount))
					renderMetricPill(c, pal, "已授权专才 Bot", fmt.Sprintf("%d 个", totalBoundBots))
					renderMetricPill(c, pal, "近期代理审计", fmt.Sprintf("%d 条", len(st.Audit)))
					renderMetricPill(c, pal, "安全等级", "L1 零明文令牌代换")
				})
			})

			// --- Section 2: Configured Account & Secret Binding Readiness ---
			braunCard(c, pal, "wxmp-accounts-card", func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					svgIcon(c, "bot", 15, pal.Orange)
					ui.Text(c, fmt.Sprintf("已配置公众号与 Bot 授权就绪态 (%d)", len(st.Secrets))).FontSize(14).FontWeight(700).TextColor(pal.Ink)
				})

				if len(st.Secrets) == 0 {
					ui.Box(c).FillWidth().Padding(12, 14).Radius(9).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
						ui.Text(c, "未检测到 provider_id 为 wechat-mp（或 slug 含 wechat_mp）的加密凭证。请先在设置 → 密钥管理中添加微信公众号 AppID / AppSecret，并在「机器人」页签授权给发文专才 Bot。").
							FontSize(12).
							TextColor(pal.Muted).
							Wrap()
					})
				} else {
					ui.Column(c).FillWidth().Gap(10).Children(func() {
						for _, sec := range st.Secrets {
							sec := sec
							p.renderWeChatMPSecretCard(c, pal, sec, busy)
						}
					})
				}
			})

			// --- Section 3: Quick Draft / Media Inspection & Proxy Test (WeChatMPProxyHTTP) ---
			braunCard(c, pal, "wxmp-proxy-lab-card", func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
					svgIcon(c, "bolt", 15, pal.Orange)
					ui.Text(c, "草稿箱 / 素材库状态巡检与零明文代理测试").FontSize(14).FontWeight(700).TextColor(pal.Ink)
					ui.Box(c).Grow(1)
					ui.Text(c, "通过 POST /api/v1/agent/invoke (secrets.http) 发起零明文受控调用").Font("monospace").FontSize(10.5).TextColor(pal.Subtle)
				})

				// Quick inspection presets
				ui.Row(c).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "快捷巡检:").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)

					draftListBtn := keycapBtn(c, pal, "wxmp-preset-drafts", "file", "查询草稿箱列表", "调用 cgi-bin/draft/batchget 检查草稿数", busy != "")
					if draftListBtn.Clicked() {
						p.wxMPMethod = http.MethodPost
						p.wxMPTargetURL = "https://api.weixin.qq.com/cgi-bin/draft/batchget"
						p.wxMPBodyJSON = `{"offset":0,"count":10,"no_content":1}`
						p.runWeChatMPProxyTest()
					}

					mediaListBtn := keycapBtn(c, pal, "wxmp-preset-media", "image", "查询永久素材", "调用 cgi-bin/material/batchget_material 检查图片素材", busy != "")
					if mediaListBtn.Clicked() {
						p.wxMPMethod = http.MethodPost
						p.wxMPTargetURL = "https://api.weixin.qq.com/cgi-bin/material/batchget_material"
						p.wxMPBodyJSON = `{"type":"image","offset":0,"count":10}`
						p.runWeChatMPProxyTest()
					}

					draftCountBtn := keycapBtn(c, pal, "wxmp-preset-count", "activity", "查询草稿总数", "调用 cgi-bin/draft/count", busy != "")
					if draftCountBtn.Clicked() {
						p.wxMPMethod = http.MethodGet
						p.wxMPTargetURL = "https://api.weixin.qq.com/cgi-bin/draft/count"
						p.wxMPBodyJSON = ""
						p.runWeChatMPProxyTest()
					}
				})

				// Custom proxy test builder
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.End).Wrap().Children(func() {
					ui.Box(c).Width(180).Children(func() {
						braunTextField(c, pal, "wxmp-alias-input", "密钥别名 (alias) *", "wechat_mp", &p.wxMPAlias, false)
					})
					ui.Column(c).Gap(4).Shrink(0).Children(func() {
						ui.Text(c, "方法").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
						ui.Row(c).Padding(2, 2).Gap(2).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Children(func() {
							for _, m := range []string{http.MethodPost, http.MethodGet} {
								m := m
								sel := strings.EqualFold(p.wxMPMethod, m)
								mb := ui.ButtonBase(c).
									Key("wxmp-method-" + m).
									Height(26).
									Padding(0, 10).
									Radius(6).
									Center().
									Cursor(ui.CursorPointer).
									Label("方法 " + m)
								if sel {
									mb.Background(pal.CardBg).Border(1, pal.BorderStrong)
								}
								mb.Children(func() {
									ui.Text(c, m).Font("monospace").FontSize(11.5).FontWeight(650).TextColor(pal.Ink).SingleLine()
								})
								if mb.Clicked() {
									p.wxMPMethod = m
								}
							}
						})
					})
					ui.Box(c).Grow(1).MinWidth(260).Children(func() {
						braunTextField(c, pal, "wxmp-url-input", "微信官方 API URL *", "https://api.weixin.qq.com/cgi-bin/draft/batchget", &p.wxMPTargetURL, false)
					})
				})

				if strings.EqualFold(p.wxMPMethod, http.MethodPost) {
					braunTextArea(c, pal, "wxmp-body-input", "JSON 请求体（可选）", `{"offset":0,"count":10,"no_content":1}`, &p.wxMPBodyJSON, 54, 120, true)
				}

				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.End).Gap(8).Children(func() {
					runBtn := primaryBtn(c, pal, "wxmp-run-proxy-btn", "send", "执行代理测试", busy == "proxy" || strings.TrimSpace(p.wxMPAlias) == "" || strings.TrimSpace(p.wxMPTargetURL) == "")
					if runBtn.Clicked() {
						p.runWeChatMPProxyTest()
					}
				})

				if proxySummary != "" {
					renderInfoBanner(c, pal, proxyOK, proxySummary)
				}
				if proxyHint != "" {
					ui.Row(c).FillWidth().Padding(8, 12).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.AmberSoft).Border(1, pal.Amber).Children(func() {
						svgIcon(c, "info", 14, pal.Amber)
						ui.Text(c, proxyHint).FontSize(12).TextColor(pal.Amber).Wrap().Grow(1)
					})
				}
				if proxyRes != "" {
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						ui.Text(c, "代理响应结果").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
						ui.Box(c).
							FillWidth().
							Padding(10, 12).
							Radius(9).
							Background(pal.CodeBg).
							Border(1, pal.CodeBorder).
							Children(func() {
								ui.Text(c, proxyRes).Font("monospace").FontSize(11.5).LineHeight(1.45).TextColor(pal.Ink).Selectable().Wrap()
							})
					})
				}
			})

			// --- Section 4: Recent Secret Broker Audit Trail ---
			if len(st.Audit) > 0 {
				braunCard(c, pal, "wxmp-audit-card", func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						svgIcon(c, "clock", 14.5, pal.Muted)
						ui.Text(c, fmt.Sprintf("零明文调用审计记录 (%d)", len(st.Audit))).FontSize(13.5).FontWeight(700).TextColor(pal.Ink)
					})
					limit := len(st.Audit)
					if limit > 10 {
						limit = 10
					}
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						for _, au := range st.Audit[:limit] {
							fg, bg, lbl := pal.Emerald, pal.EmeraldSoft, "放行"
							if !au.Allowed {
								fg, bg, lbl = pal.Red, pal.RedSoft, "拦截"
							}
							ui.Row(c).
								Key("wxmp-audit-" + au.ID).
								FillWidth().
								Padding(7, 10).
								Gap(8).
								AlignItems(ui.Center).
								Radius(8).
								Background(pal.CanvasBg).
								Border(1, pal.Border).
								Children(func() {
									statusPill(c, pal, lbl, fg, bg, true)
									if au.Alias != "" {
										ui.Text(c, au.Alias).Font("monospace").FontSize(11.5).FontWeight(600).TextColor(pal.Orange).Shrink(0)
									}
									actionTxt := au.Action
									if au.Target != "" {
										actionTxt += " → " + au.Target
									}
									ui.Text(c, actionTxt).FontSize(12).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
									if au.BotName != "" {
										ui.Text(c, au.BotName).FontSize(11).TextColor(pal.Muted).Shrink(0)
									}
									if au.Timestamp != "" {
										ui.Text(c, compactTime(au.Timestamp)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).Shrink(0)
									}
								})
						}
					})
				})
			}
		})
	})
}

func (p *Page) renderWeChatMPSecretCard(c *ui.Context, pal theme.Palette, sec api.SecretView, busy string) {
	ui.Column(c).
		Key("wxmp-secret-" + sec.ID).
		FillWidth().
		Padding(12, 14).
		Gap(8).
		Radius(10).
		Background(pal.CanvasBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, sec.Name).FontSize(13.5).FontWeight(700).TextColor(pal.Ink)
				ui.Box(c).Padding(1, 7).Radius(5).Background(pal.WellBg).Children(func() {
					ui.Text(c, sec.Slug).Font("monospace").FontSize(11).TextColor(pal.Orange).SingleLine()
				})
				if sec.Enabled {
					statusPill(c, pal, "已启用", pal.Emerald, pal.EmeraldSoft, true)
				} else {
					statusPill(c, pal, "已停用", pal.Red, pal.RedSoft, true)
				}
				if sec.TokenExchange != nil && sec.TokenExchange.URL != "" {
					statusPill(c, pal, "stable_token 代换就绪", pal.Blue, pal.BlueSoft, false)
				}
				ui.Box(c).Grow(1)

				useBtn := keycapBtn(c, pal, "wxmp-use-alias-"+sec.ID, "check", "选用别名", "填入下方零明文代理测试别名", false)
				useBtn.Label("选用别名 " + sec.Slug)
				if useBtn.Clicked() {
					p.wxMPAlias = sec.Slug
				}
				testBtn := keycapBtn(c, pal, "wxmp-test-secret-"+sec.ID, "bolt", "凭证体检", "验证 AppID/AppSecret 换取 token 是否正常", busy != "")
				testBtn.Label("体检 " + sec.Slug)
				if testBtn.Clicked() {
					p.testWeChatMPSecret(sec)
				}
			})

			// Fields (AppID public value + AppSecret masked preview — NEVER plaintext!)
			if len(sec.Fields) > 0 {
				ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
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
						ui.Row(c).Padding(3, 8).Gap(5).Radius(6).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
							ui.Text(c, f.Key+":").Font("monospace").FontSize(11).TextColor(pal.Muted)
							ui.Text(c, val).Font("monospace").FontSize(11).FontWeight(600).TextColor(pal.Ink)
						})
					}
				})
			}

			// Allowed hosts + Bound bots
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				if len(sec.AllowedHosts) > 0 {
					ui.Text(c, "白名单域名: "+strings.Join(sec.AllowedHosts, ", ")).Font("monospace").FontSize(11).TextColor(pal.Subtle)
				}
				if len(sec.BoundBots) > 0 {
					ui.Text(c, "已授权 Bot:").FontSize(11).FontWeight(600).TextColor(pal.Muted)
					for _, bb := range sec.BoundBots {
						lbl := bb.BotName
						if lbl == "" {
							lbl = bb.BotSlug
						}
						statusPill(c, pal, lbl+" ("+bb.Alias+")", pal.Emerald, pal.EmeraldSoft, false)
					}
				} else {
					statusPill(c, pal, "尚未授权给任何专才 Bot", pal.Amber, pal.AmberSoft, false)
				}
			})
		})
}

func renderMetricPill(c *ui.Context, pal theme.Palette, label, val string) {
	ui.Column(c).
		Padding(7, 11).
		Gap(2).
		Radius(8).
		Background(pal.CanvasBg).
		Border(1, pal.Border).
		MinWidth(138).
		Children(func() {
			ui.Text(c, label).FontSize(10.5).TextColor(pal.Subtle).SingleLine()
			ui.Text(c, val).Font("monospace").FontSize(12.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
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
	p.invalidate()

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
		p.invalidate()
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
			p.invalidate()
			return
		}
	}

	p.mu.Lock()
	p.wxMPBusy = "proxy"
	p.wxMPProxySummary = ""
	p.wxMPProxyErrHint = ""
	p.mu.Unlock()
	p.invalidate()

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
		p.invalidate()
	}()
}
