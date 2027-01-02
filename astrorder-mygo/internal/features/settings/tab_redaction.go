package settings

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type redactionTabState struct {
	viewMode string // "all" | "stats" | "rules"
	cfg      api.BrowserRedactionConfig
	stats    map[string]any
	events   []map[string]any

	// New custom term form
	newPattern  string
	newCategory string
	newLabel    string
	newIsRegex  bool
	newCaseSens bool

	// New site rule form
	newSiteHost     string
	newSiteFullPage bool

	// Live preview / test box
	sampleText string
	sampleHost string
	testResult api.BrowserRedactionTestResult
	hasTested  bool
}

var (
	reSampleEmail    = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reSamplePhone    = regexp.MustCompile(`\b1[3-9]\d{9}\b`)
	reSampleToken    = regexp.MustCompile(`\b(sk-[A-Za-z0-9_\-]{6,}|ghp_[A-Za-z0-9]{6,}|Bearer\s+[A-Za-z0-9._\-]{8,})\b`)
	reSamplePrivIP   = regexp.MustCompile(`\b(10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3})\b`)
	reSampleIDCard   = regexp.MustCompile(`\b\d{17}[\dXx]\b`)
	reSampleBankCard = regexp.MustCompile(`\b\d{16,19}\b`)
)

func (p *Page) initRedactionDefaults() {
	p.redaction = redactionTabState{
		viewMode: "all",
		cfg: api.BrowserRedactionConfig{
			ConfigVersion: 2,
			Enabled:       true,
			Scope:         "model_only",
			RenderMode:    "inline",
			ShowBanner:    true,
			BuiltinRules: api.RedactionBuiltinRules{
				PasswordInputs:   true,
				SecretsAndTokens: true,
				VaultSecrets:     true,
				Phone:            true,
				IDCard:           true,
				BankCard:         true,
				Email:            true,
				PrivateIP:        false,
			},
		},
		newCategory: "company",
		sampleText:  "联系人 alice@example.com，手机号 13812345678，内网 10.20.30.40，令牌 sk-live-secret9988。",
		sampleHost:  "oa.company.local",
	}
}

func (p *Page) loadRedactionAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var (
			cfg    api.BrowserRedactionConfig
			cfgErr error
			stats  map[string]any
			evs    []map[string]any
		)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			cfg, cfgErr = p.client.GetBrowserRedactionConfig(ctx)
		}()
		go func() {
			defer wg.Done()
			stats, _ = p.client.GetBrowserRedactionStats(ctx)
		}()
		go func() {
			defer wg.Done()
			evs, _ = p.client.ListBrowserRedactionEvents(ctx, 10)
		}()
		wg.Wait()

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabRedaction] = false
		if cfgErr != nil {
			p.inbox.tabErr[state.SettingsTabRedaction] = "加载隐私脱敏配置失败：" + cfgErr.Error()
		} else {
			p.inbox.redactionCfg = cfg
			p.inbox.hasRedactionCfg = true
			delete(p.inbox.tabErr, state.SettingsTabRedaction)
		}
		if stats != nil {
			p.inbox.redactionStats = stats
			p.inbox.hasRedactionStats = true
		}
		if evs != nil {
			p.inbox.redactionEvents = evs
			p.inbox.hasRedactionEvs = true
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) drainRedactionLocked() {
	if p.inbox.hasRedactionCfg {
		p.inbox.hasRedactionCfg = false
		cfg := p.inbox.redactionCfg
		if cfg.Scope == "" {
			cfg.Scope = "model_only"
		}
		if cfg.RenderMode == "" {
			cfg.RenderMode = "inline"
		}
		p.redaction.cfg = cfg
	}
	if p.inbox.hasRedactionStats {
		p.inbox.hasRedactionStats = false
		p.redaction.stats = p.inbox.redactionStats
	}
	if p.inbox.hasRedactionTest {
		p.inbox.hasRedactionTest = false
		p.redaction.testResult = p.inbox.redactionTest
		p.redaction.hasTested = true
	}
	if p.inbox.hasRedactionEvs {
		p.inbox.hasRedactionEvs = false
		p.redaction.events = p.inbox.redactionEvents
	}
}

func (p *Page) saveRedactionAsync(cfg api.BrowserRedactionConfig) {
	if p.client == nil {
		p.redaction.cfg = cfg
		p.setTabStatus(state.SettingsTabRedaction, "", "隐私脱敏配置已更新")
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabRedaction] = true
	p.mu.Unlock()
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveBrowserRedactionConfig(ctx, cfg)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabRedaction] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabRedaction] = "保存隐私脱敏配置失败：" + err.Error()
		} else {
			p.inbox.redactionCfg = saved
			p.inbox.hasRedactionCfg = true
			p.inbox.tabNotice[state.SettingsTabRedaction] = "隐私脱敏配置已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("隐私脱敏配置已保存", state.ToastSuccess)
		}
		p.notifyAsync()
	}()
}

// localRedactPreview performs deterministic client-side redaction preview so live
// redaction testing works immediately offline or before/alongside backend verification.
func localRedactPreview(sample string, cfg api.BrowserRedactionConfig) api.BrowserRedactionTestResult {
	res := api.BrowserRedactionTestResult{
		Original:   sample,
		Redacted:   sample,
		ByCategory: map[string]int{},
	}
	if !cfg.Enabled || strings.TrimSpace(sample) == "" {
		return res
	}
	out := sample
	applyRe := func(re *regexp.Regexp, category, token string) {
		matches := re.FindAllStringIndex(out, -1)
		if len(matches) == 0 {
			return
		}
		res.HitCount += len(matches)
		res.ByCategory[category] += len(matches)
		out = re.ReplaceAllString(out, token)
	}
	if cfg.BuiltinRules.SecretsAndTokens {
		applyRe(reSampleToken, "secret", "[SECRET]")
	}
	if cfg.BuiltinRules.Email {
		applyRe(reSampleEmail, "email", "[EMAIL]")
	}
	if cfg.BuiltinRules.Phone {
		applyRe(reSamplePhone, "phone", "[PHONE]")
	}
	if cfg.BuiltinRules.IDCard {
		applyRe(reSampleIDCard, "id_card", "[ID_CARD]")
	}
	if cfg.BuiltinRules.BankCard {
		applyRe(reSampleBankCard, "bank_card", "[BANK_CARD]")
	}
	if cfg.BuiltinRules.PrivateIP {
		applyRe(reSamplePrivIP, "private_ip", "[PRIVATE_IP]")
	}
	for _, term := range cfg.CustomTerms {
		if !term.Enabled || strings.TrimSpace(term.Pattern) == "" {
			continue
		}
		tag := "[" + strings.ToUpper(firstNonEmpty(term.Label, term.Category, "REDACTED")) + "]"
		if term.IsRegex {
			pat := term.Pattern
			if !term.CaseSensitive {
				pat = "(?i)" + pat
			}
			if re, err := regexp.Compile(pat); err == nil {
				applyRe(re, firstNonEmpty(term.Category, "custom"), tag)
			}
		} else {
			pat := regexp.QuoteMeta(term.Pattern)
			if !term.CaseSensitive {
				pat = "(?i)" + pat
			}
			if re, err := regexp.Compile(pat); err == nil {
				applyRe(re, firstNonEmpty(term.Category, "custom"), tag)
			}
		}
	}
	res.Redacted = out
	res.Changed = out != sample
	return res
}

func (p *Page) testRedactionAsync(text, host string, cfg api.BrowserRedactionConfig) {
	p.redaction.testResult = localRedactPreview(text, cfg)
	p.redaction.hasTested = true
	p.bumpUI()

	if p.client == nil {
		return
	}
	cfgCopy := cfg
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := p.client.TestBrowserRedaction(ctx, text, host, &cfgCopy)
		if err != nil {
			p.setTabStatus(state.SettingsTabRedaction, "脱敏测试请求失败（已回退本地预览）："+err.Error(), "")
		} else {
			p.mu.Lock()
			p.inbox.redactionTest = res
			p.inbox.hasRedactionTest = true
			p.mu.Unlock()
		}
		p.notifyAsync()
	}()
}

func countEnabledBuiltinRules(r api.RedactionBuiltinRules) int {
	n := 0
	for _, b := range []bool{r.PasswordInputs, r.SecretsAndTokens, r.VaultSecrets, r.Phone, r.IDCard, r.BankCard, r.Email, r.PrivateIP} {
		if b {
			n++
		}
	}
	return n
}

func (p *Page) renderRedactionTab(pal theme.Palette) {
	cfg := &p.redaction.cfg
	busy, _, _ := p.tabMeta(state.SettingsTabRedaction)
	st := tokensFor(pal)

	// 1:1 WebView heading (BrowserRedactionPage.tsx)
	settingsPageHeading(pal, "隐私脱敏", "每张发给模型的浏览器截图、页面快照与网页哨兵采集内容都在本机完成敏感词替换，原文绝不外泄", busy, func() {
		braunSegmented(pal, "redact-view-seg", []segOption{
			{Value: "all", Label: "全部"},
			{Value: "stats", Label: "脱敏统计"},
			{Value: "rules", Label: "规则与词库"},
		}, p.redaction.viewMode, func(next string) {
			p.redaction.viewMode = next
			p.bumpUI()
		})
		braunButton(pal, "redact-save-btn", btnPrimary, "check", "保存脱敏配置", false).OnClick(func() {
			p.saveRedactionAsync(*cfg)
		})
	})

	showStats := p.redaction.viewMode == "all" || p.redaction.viewMode == "stats"
	showRules := p.redaction.viewMode == "all" || p.redaction.viewMode == "rules"

	// 1. Hero Overview Card ("没让模型看到的" + master toggle + key counters)
	braunCard(pal, "redact-hero-card", "没让模型看到的", "本地零泄露拦截总览 · 开启后自动遮罩浏览器截图、DOM 快照与网页哨兵中的高敏信息", func() {
		statusLbl := "已停用"
		dot := pal.Subtle
		if cfg.Enabled {
			statusLbl = "保护中"
			dot = st.okFg
		}
		braunPill(st.inputBg, dot, pal.Border, &dot, statusLbl)
		braunSwitch(pal, "redact-master-sw", "启用隐私脱敏总开关", cfg.Enabled, false, func() {
			cfg.Enabled = !cfg.Enabled
			p.saveRedactionAsync(*cfg)
		})
	}, func() {
		if showStats {
			totalHits := firstNonEmpty(mapString(p.redaction.stats, "redacted_count", "total_hits"), "0")
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				braunMetricCard(pal, "redact-m-hits", "累计拦截脱敏", totalHits+" 次", "未发送至云端模型的敏感片段", st.okFg)
				braunMetricCard(pal, "redact-m-builtin", "已启用内置规则", fmt.Sprintf("%d / 8", countEnabledBuiltinRules(cfg.BuiltinRules)), "凭据与个人隐私 (PII)", st.orangeBar)
				braunMetricCard(pal, "redact-m-custom", "自定义词条", fmt.Sprintf("%d 条", len(cfg.CustomTerms)), fmt.Sprintf("站点规则 %d 条", len(cfg.SiteRules)), pal.Blue)
			})
		}

		braunRow(pal, "redact-scope-row", "生效范围", "选择仅对发往大模型的数据脱敏，或在所有视图全局脱敏", func() {
			braunSegmented(pal, "redact-scope-seg", []segOption{
				{Value: "model_only", Label: "仅对模型"},
				{Value: "all", Label: "全局脱敏"},
			}, cfg.Scope, func(next string) {
				cfg.Scope = next
				p.bumpUI()
			})
		})

		braunRow(pal, "redact-render-row", "替换呈现方式", "选择敏感信息被替换后的占位形态", func() {
			braunSegmented(pal, "redact-render-seg", []segOption{
				{Value: "inline", Label: "行内占位"},
				{Value: "label", Label: "语义标签"},
				{Value: "mask", Label: "星号遮罩"},
			}, cfg.RenderMode, func(next string) {
				cfg.RenderMode = next
				p.bumpUI()
			})
		})
	})

	// 2. 文字替换原理与实时试测 (Live Preview Tester)
	if showStats {
		braunCard(pal, "redact-preview-card", "文字替换原理与实时试测", "输入测试文本并点击「测试脱敏效果」，即时查看本机替换结果与命中分类（/api/v1/browser/redaction/test）", func() {
			braunButton(pal, "redact-run-test", btnPrimary, "eye", "测试脱敏效果", false).OnClick(func() {
				p.testRedactionAsync(p.redaction.sampleText, strings.TrimSpace(p.redaction.sampleHost), *cfg)
			})
		}, func() {
			braunFieldInput(pal, "redact-sample-host", "模拟站点域名（可选）", "oa.company.local", &p.redaction.sampleHost, false)
			braunTextArea(pal, "redact-sample-input", "待测原始文本", "输入包含邮箱、手机号、密钥或自定义词的文本…", &p.redaction.sampleText, 72)

			if p.redaction.hasTested {
				res := p.redaction.testResult
				ui.Column().
					Key("redact-preview-output").
					Style(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.Radius(9), s.Background(pal.CodeBg), s.BorderWidth(1), s.BorderColor(pal.CodeBorder)).
					Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text("脱敏后输出").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
							hitCol := st.okFg
							if res.HitCount == 0 && !res.Changed {
								hitCol = pal.Muted
							}
							braunPill(st.paperBg, hitCol, pal.Border, nil, fmt.Sprintf("命中 %d 处", res.HitCount))
							cats := make([]string, 0, len(res.ByCategory))
							for cat := range res.ByCategory {
								cats = append(cats, cat)
							}
							sort.Strings(cats)
							for _, cat := range cats {
								braunPill(pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, fmt.Sprintf("%s: %d", cat, res.ByCategory[cat]))
							}
						})
						ui.Text(firstNonEmpty(res.Redacted, "(空)")).
							Style(s.Font("monospace"), s.FontSize(12.5), s.LineHeight(1.55), s.TextColor(pal.Ink))
					})
			}
		})
	}

	if showRules {
		// 3. 公司数据与自定义词库（「你的词」）
		braunCard(pal, "redact-custom-card", "公司数据与自定义词库（「你的词」）", "添加公司代号、内部项目名、人名或正则表达式规则，命中即替换为语义占位符", nil, func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.End)).Children(func() {
				braunFieldInput(pal, "redact-new-pat", "匹配词 / 正则", "如：Project-Orion", &p.redaction.newPattern, false, p.bumpInput)
				braunFieldInput(pal, "redact-new-lbl", "替换标签（可选）", "PROJECT", &p.redaction.newLabel, false)
				braunButton(pal, "redact-add-term", btnAccent, "plus", "添加规则", p.bindInputDisabled(func() bool {
					return strings.TrimSpace(p.redaction.newPattern) == ""
				})).OnClick(func() {
					term := api.RedactionCustomTerm{
						ID:            fmt.Sprintf("term-%d", time.Now().UnixNano()),
						Pattern:       strings.TrimSpace(p.redaction.newPattern),
						Category:      p.redaction.newCategory,
						Label:         strings.TrimSpace(p.redaction.newLabel),
						IsRegex:       p.redaction.newIsRegex,
						CaseSensitive: p.redaction.newCaseSens,
						Enabled:       true,
					}
					cfg.CustomTerms = append(cfg.CustomTerms, term)
					p.redaction.newPattern = ""
					p.redaction.newLabel = ""
					p.saveRedactionAsync(*cfg)
				})
			})

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
				braunSegmented(pal, "redact-new-cat", []segOption{
					{Value: "company", Label: "公司"},
					{Value: "project", Label: "项目"},
					{Value: "person", Label: "人名"},
					{Value: "domain", Label: "域名"},
					{Value: "custom", Label: "自定义"},
				}, p.redaction.newCategory, func(next string) {
					p.redaction.newCategory = next
					p.bumpUI()
				})
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("正则").Style(s.FontSize(12), s.TextColor(pal.Muted))
					braunSwitch(pal, "redact-new-regex", "正则模式", p.redaction.newIsRegex, false, func() {
						p.redaction.newIsRegex = !p.redaction.newIsRegex
						p.bumpUI()
					})
				})
			})

			if len(cfg.CustomTerms) == 0 {
				ui.Text("尚未添加自定义脱敏规则。").Style(s.FontSize(12), s.TextColor(pal.Subtle))
			} else {
				for i := 0; i < len(cfg.CustomTerms); i++ {
					term := cfg.CustomTerms[i]
					termID := term.ID
					ui.Row().
						Key(fmt.Sprintf("redact-term-%d-%s", i, term.ID)).
						Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
						Children(func() {
							ui.Text(term.Pattern).Style(s.Font("monospace"), s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
							braunPill(st.keyBg, pal.Muted, pal.Border, nil, firstNonEmpty(term.Category, "custom"))
							if term.IsRegex {
								braunPill(pal.VioletSoft, pal.Violet, pal.Violet, nil, "Regex")
							}
							braunSwitch(pal, "redact-term-en-"+term.ID, "启用规则 "+term.Pattern, term.Enabled, false, func() {
								for j := range cfg.CustomTerms {
									if cfg.CustomTerms[j].ID == termID {
										cfg.CustomTerms[j].Enabled = !cfg.CustomTerms[j].Enabled
										break
									}
								}
								p.saveRedactionAsync(*cfg)
							})
							braunAccessButton(pal, "redact-term-del-"+term.ID, btnDanger, "trash", "删除", "删除规则 "+term.Pattern, false).OnClick(func() {
								next := make([]api.RedactionCustomTerm, 0, len(cfg.CustomTerms))
								for _, t := range cfg.CustomTerms {
									if t.ID != termID {
										next = append(next, t)
									}
								}
								cfg.CustomTerms = next
								p.saveRedactionAsync(*cfg)
							})
						})
				}
			}
		})

		// 4. 内置机密与个人隐私规则 (2-col clean Braun grid)
		braunCard(pal, "redact-builtin-card", "内置机密与个人隐私规则", "按类别启用或关闭凭据、密钥库值与常见个人隐私 (PII) 自动识别器", nil, func() {
			items := []struct {
				key   string
				label string
				val   *bool
			}{
				{"pwd", "密码输入框", &cfg.BuiltinRules.PasswordInputs},
				{"sec", "密钥与 API 令牌", &cfg.BuiltinRules.SecretsAndTokens},
				{"vault", "密钥库 Vault 凭据", &cfg.BuiltinRules.VaultSecrets},
				{"phone", "手机号码", &cfg.BuiltinRules.Phone},
				{"idcard", "身份证号", &cfg.BuiltinRules.IDCard},
				{"bank", "银行卡号", &cfg.BuiltinRules.BankCard},
				{"email", "电子邮箱", &cfg.BuiltinRules.Email},
				{"ip", "内网私有 IP", &cfg.BuiltinRules.PrivateIP},
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
				for _, it := range items {
					it := it
					ui.Row().
						Key("redact-bi-"+it.key).
						Style(s.MinWidth(240), s.Grow(1), s.Padding(9, 12), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
						Children(func() {
							ui.Text(it.label).Style(s.FontSize(12.5), s.FontWeight(550), s.TextColor(pal.Ink), s.Grow(1))
							braunSwitch(pal, "redact-bi-sw-"+it.key, it.label, *it.val, false, func() {
								*it.val = !*it.val
								p.bumpUI()
							})
						})
				}
			})
		})

		// 5. 站点级脱敏规则 (Site Rules)
		braunCard(pal, "redact-site-card", "站点级脱敏规则", "按域名配置整页遮罩或特定站点启用状态", nil, func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.End)).Children(func() {
				braunFieldInput(pal, "redact-site-host", "目标站点匹配 (Host Pattern)", "如：*.internal.corp / oa.company.local", &p.redaction.newSiteHost, false, p.bumpInput)
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("整页遮罩").Style(s.FontSize(12), s.TextColor(pal.Muted))
					braunSwitch(pal, "redact-site-full", "整页遮罩模式", p.redaction.newSiteFullPage, false, func() {
						p.redaction.newSiteFullPage = !p.redaction.newSiteFullPage
						p.bumpUI()
					})
				})
				braunButton(pal, "redact-add-site", btnSecondary, "plus", "添加站点", p.bindInputDisabled(func() bool {
					return strings.TrimSpace(p.redaction.newSiteHost) == ""
				})).OnClick(func() {
					cfg.SiteRules = append(cfg.SiteRules, api.RedactionSiteRule{
						ID:           fmt.Sprintf("site-%d", time.Now().UnixNano()),
						HostPattern:  strings.TrimSpace(p.redaction.newSiteHost),
						FullPageMask: p.redaction.newSiteFullPage,
						Enabled:      true,
					})
					p.redaction.newSiteHost = ""
					p.redaction.newSiteFullPage = false
					p.saveRedactionAsync(*cfg)
				})
			})
			for i := 0; i < len(cfg.SiteRules); i++ {
				sr := cfg.SiteRules[i]
				srID := sr.ID
				ui.Row().
					Key(fmt.Sprintf("redact-sr-%d-%s", i, sr.ID)).
					Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
					Children(func() {
						ui.Text(sr.HostPattern).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
						if sr.FullPageMask {
							braunPill(st.warnBg, st.warnFg, st.warnBorder, nil, "整页遮罩")
						}
						braunSwitch(pal, "redact-sr-en-"+sr.ID, "启用站点规则 "+sr.HostPattern, sr.Enabled, false, func() {
							for j := range cfg.SiteRules {
								if cfg.SiteRules[j].ID == srID {
									cfg.SiteRules[j].Enabled = !cfg.SiteRules[j].Enabled
									break
								}
							}
							p.saveRedactionAsync(*cfg)
						})
						braunAccessButton(pal, "redact-sr-del-"+sr.ID, btnDanger, "trash", "删除", "删除站点规则 "+sr.HostPattern, false).OnClick(func() {
							next := make([]api.RedactionSiteRule, 0, len(cfg.SiteRules))
							for _, r := range cfg.SiteRules {
								if r.ID != srID {
									next = append(next, r)
								}
							}
							cfg.SiteRules = next
							p.saveRedactionAsync(*cfg)
						})
					})
			}
		})
	}

	// 6. 近期脱敏拦截记录
	braunCard(pal, "redact-events-card", "近期脱敏拦截记录", "查看或清空浏览器截图与页面快照的历史脱敏审计记录", func() {
		braunButton(pal, "redact-clear-events", btnSecondary, "trash", "清空拦截记录", p.client == nil || len(p.redaction.events) == 0).OnClick(func() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				if err := p.client.ClearBrowserRedactionEvents(ctx); err != nil {
					p.setTabStatus(state.SettingsTabRedaction, "清空脱敏记录失败："+err.Error(), "")
				} else {
					p.mu.Lock()
					p.inbox.redactionEvents = []map[string]any{}
					p.inbox.hasRedactionEvs = true
					p.inbox.tabNotice[state.SettingsTabRedaction] = "已清空脱敏拦截记录"
					p.mu.Unlock()
				}
				p.notifyAsync()
			}()
		})
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			braunPill(st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("近期脱敏事件：%d 条", len(p.redaction.events)))
		})
	})
}
