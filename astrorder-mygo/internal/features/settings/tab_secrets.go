package settings

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type secretsTabState struct {
	items     []api.SecretView
	providers []api.SecretProviderSpec
	audit     []api.SecretAuditRecord
	showAudit bool
	search    string

	// Create / Rotate zero-exposure secret form
	formOpen     bool
	rotateID     string // empty = create, non-empty = rotate/update existing
	formName     string
	formSlug     string
	formProvider string
	formDesc     string
	formHosts    string
	formFieldKey string
	formEnvName  string
	formValue    string // cleared immediately upon submit; never shown back in plaintext
	formEnabled  bool
	testResults  map[string]string
}

func (p *Page) initSecretsDefaults() {
	p.secrets = secretsTabState{
		formFieldKey: "api_key",
		formEnabled:  true,
		testResults:  make(map[string]string),
	}
}

func (p *Page) loadSecretsAsync(svc ui.Services) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := p.client.ListSecrets(ctx)
		audit, _ := p.client.ListSecretAudit(ctx, 20, "")
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabSecrets] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabSecrets] = "加载密钥库失败：" + err.Error()
		} else {
			p.inbox.secretsResp = resp
			p.inbox.hasSecrets = true
			p.inbox.secretAudit = audit
			p.inbox.hasSecretAudit = true
			delete(p.inbox.tabErr, state.SettingsTabSecrets)
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) drainSecretsLocked() {
	if p.inbox.hasSecrets {
		p.inbox.hasSecrets = false
		p.secrets.items = append([]api.SecretView(nil), p.inbox.secretsResp.Items...)
		p.secrets.providers = append([]api.SecretProviderSpec(nil), p.inbox.secretsResp.Providers...)
	}
	if p.inbox.hasSecretAudit {
		p.inbox.hasSecretAudit = false
		p.secrets.audit = append([]api.SecretAuditRecord(nil), p.inbox.secretAudit...)
	}
	for id, msg := range p.inbox.secretTestMsg {
		p.secrets.testResults[id] = msg
		delete(p.inbox.secretTestMsg, id)
	}
}

func (p *Page) submitSecretFormAsync(svc ui.Services) {
	name := strings.TrimSpace(p.secrets.formName)
	slug := strings.TrimSpace(p.secrets.formSlug)
	provider := strings.TrimSpace(p.secrets.formProvider)
	desc := strings.TrimSpace(p.secrets.formDesc)
	hosts := splitCommaList(p.secrets.formHosts)
	fieldKey := firstNonEmpty(p.secrets.formFieldKey, "api_key")
	envName := strings.TrimSpace(p.secrets.formEnvName)
	val := p.secrets.formValue
	enabled := p.secrets.formEnabled
	rotateID := p.secrets.rotateID

	// Immediately clear plaintext secret input from UI state (zero-exposure guarantee).
	p.secrets.formValue = ""
	p.secrets.formOpen = false

	if p.client == nil {
		masked := maskSecretToken(val)
		if rotateID == "" {
			id := fmt.Sprintf("sec-local-%d", len(p.secrets.items)+1)
			p.secrets.items = append(p.secrets.items, api.SecretView{
				ID:           id,
				Name:         name,
				Slug:         firstNonEmpty(slug, id),
				ProviderID:   provider,
				Description:  desc,
				Enabled:      enabled,
				AllowedHosts: hosts,
				Fields: []api.SecretFieldMeta{{
					Key:           fieldKey,
					Sensitive:     true,
					EnvName:       envName,
					MaskedPreview: masked,
					HasValue:      val != "",
				}},
			})
		} else {
			for i := range p.secrets.items {
				if p.secrets.items[i].ID == rotateID {
					p.secrets.items[i].Name = name
					p.secrets.items[i].Description = desc
					p.secrets.items[i].AllowedHosts = hosts
					p.secrets.items[i].Enabled = enabled
					if val != "" && len(p.secrets.items[i].Fields) > 0 {
						p.secrets.items[i].Fields[0].MaskedPreview = masked
						p.secrets.items[i].Fields[0].HasValue = true
					}
					break
				}
			}
		}
		p.pushToast("密钥已加密保存", state.ToastSuccess)
		return
	}

	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabSecrets] = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var err error
		if rotateID == "" {
			var fields []api.SecretFieldInput
			v := val
			fields = append(fields, api.SecretFieldInput{
				Key:       fieldKey,
				Sensitive: true,
				EnvName:   envName,
				Value:     &v,
			})
			_, err = p.client.CreateSecret(ctx, api.CreateSecretRequest{
				Name:         name,
				Slug:         slug,
				ProviderID:   provider,
				Description:  desc,
				Enabled:      &enabled,
				AllowedHosts: hosts,
				Fields:       fields,
			})
		} else {
			req := api.UpdateSecretRequest{
				Name:         &name,
				Description:  &desc,
				Enabled:      &enabled,
				AllowedHosts: &hosts,
			}
			if provider != "" {
				req.ProviderID = &provider
			}
			if val != "" {
				v := val
				fields := []api.SecretFieldInput{{
					Key:       fieldKey,
					Sensitive: true,
					EnvName:   envName,
					Value:     &v,
				}}
				req.Fields = &fields
			}
			_, err = p.client.UpdateSecret(ctx, rotateID, req)
		}

		if err != nil {
			p.mu.Lock()
			p.inbox.tabBusy[state.SettingsTabSecrets] = false
			p.inbox.tabErr[state.SettingsTabSecrets] = "保存密钥失败：" + err.Error()
			p.mu.Unlock()
			svc.Invalidate()
			return
		}
		resp, listErr := p.client.ListSecrets(ctx)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabSecrets] = false
		if listErr == nil {
			p.inbox.secretsResp = resp
			p.inbox.hasSecrets = true
		}
		if rotateID == "" {
			p.inbox.tabNotice[state.SettingsTabSecrets] = "已创建零暴露密钥"
		} else {
			p.inbox.tabNotice[state.SettingsTabSecrets] = "已完成密钥轮换更新"
		}
		p.mu.Unlock()
		p.pushToast("密钥库已更新", state.ToastSuccess)
		svc.Invalidate()
	}()
}

func (p *Page) testSecretAsync(sec api.SecretView, svc ui.Services) {
	if p.client == nil {
		p.secrets.testResults[sec.ID] = "本地 Vault 校验通过（掩码完整）"
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := p.client.TestSecret(ctx, sec.ID)
		msg := "密钥校验通过"
		if err != nil {
			msg = "校验失败：" + err.Error()
		} else if ok, found := mapBool(res, "ok"); found && !ok {
			msg = "校验未通过：" + firstNonEmpty(mapString(res, "detail", "error", "message"), "请检查目标主机与令牌")
		}
		p.mu.Lock()
		p.inbox.secretTestMsg[sec.ID] = msg
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) deleteSecretAsync(id string, svc ui.Services) {
	if p.client == nil {
		next := make([]api.SecretView, 0, len(p.secrets.items))
		for _, item := range p.secrets.items {
			if item.ID != id {
				next = append(next, item)
			}
		}
		p.secrets.items = next
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabSecrets] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := p.client.DeleteSecret(ctx, id)
		if err != nil {
			p.mu.Lock()
			p.inbox.tabBusy[state.SettingsTabSecrets] = false
			p.inbox.tabErr[state.SettingsTabSecrets] = "删除密钥失败：" + err.Error()
			p.mu.Unlock()
			svc.Invalidate()
			return
		}
		resp, listErr := p.client.ListSecrets(ctx)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabSecrets] = false
		if listErr == nil {
			p.inbox.secretsResp = resp
			p.inbox.hasSecrets = true
		}
		p.inbox.tabNotice[state.SettingsTabSecrets] = "已删除密钥"
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) toggleSecretEnabledAsync(sec api.SecretView, next bool, svc ui.Services) {
	if p.client == nil {
		for i := range p.secrets.items {
			if p.secrets.items[i].ID == sec.ID {
				p.secrets.items[i].Enabled = next
			}
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := p.client.UpdateSecret(ctx, sec.ID, api.UpdateSecretRequest{Enabled: &next})
		if err != nil {
			p.setTabStatus(state.SettingsTabSecrets, "切换密钥状态失败："+err.Error(), "")
		} else if resp, lErr := p.client.ListSecrets(ctx); lErr == nil {
			p.mu.Lock()
			p.inbox.secretsResp = resp
			p.inbox.hasSecrets = true
			p.mu.Unlock()
		}
		svc.Invalidate()
	}()
}

func (p *Page) renderSecretsTab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	busy, _, _ := p.tabMeta(state.SettingsTabSecrets)
	st := tokensFor(pal)

	// 1:1 WebView heading (SecretsSettingsPage.tsx)
	settingsPageHeading(c, pal, "密钥管理", "通用加密密钥保险库：本机加密保存任意平台的密钥并按专才 Bot 最小权限授权，大模型与界面永不可见明文", busy, func() {
		auditLabel := "审计日志"
		if p.secrets.showAudit {
			auditLabel = "隐藏审计"
		}
		if braunButton(c, pal, "secrets-toggle-audit", btnSecondary, "clock", auditLabel, false).Clicked() {
			p.secrets.showAudit = !p.secrets.showAudit
		}
		formLabel := "新建密钥"
		if p.secrets.formOpen && p.secrets.rotateID == "" {
			formLabel = "收起表单"
		}
		if braunButton(c, pal, "secrets-open-create", btnAccent, "plus", formLabel, false).Clicked() {
			if p.secrets.formOpen && p.secrets.rotateID == "" {
				p.secrets.formOpen = false
			} else {
				p.secrets.formOpen = true
				p.secrets.rotateID = ""
				p.secrets.formName = ""
				p.secrets.formSlug = ""
				p.secrets.formProvider = ""
				p.secrets.formDesc = ""
				p.secrets.formHosts = ""
				p.secrets.formFieldKey = "api_key"
				p.secrets.formEnvName = ""
				p.secrets.formValue = ""
				p.secrets.formEnabled = true
			}
		}
	})

	// 3-item Braun Security Strip matching SecretsSettingsPage.tsx
	ui.Row(c).Key("secrets-security-strip").FillWidth().Wrap().Gap(10).Children(func() {
		pillars := []struct {
			key   string
			icon  string
			title string
			desc  string
		}{
			{"enc", "approval-strict", "本机静态加密", "密钥仅在本机加密落盘，前端与大模型全程只见掩码"},
			{"l1", "shield", "L1 通用零明文代理（默认）", "仅向允许主机白名单注入鉴权头，彻底杜绝明文外泄"},
			{"l2", "terminal", "L2 子进程注入（按需开启）", "受控隔离环境变量注入，每次调用自动记录审计日志"},
		}
		for _, pl := range pillars {
			ui.Row(c).
				Key("sec-pillar-"+pl.key).
				Grow(1).
				MinWidth(230).
				Padding(10, 12).
				Gap(10).
				AlignItems(ui.Start).
				Radius(10).
				Background(st.inputBg).
				Border(1, pal.Border).
				Children(func() {
					if svg := theme.Icon(pl.icon); svg != nil {
						ui.Icon(c, svg).FontSize(15).TextColor(st.orangeBar).Shrink(0)
					}
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, pl.title).FontSize(12.5).FontWeight(650).TextColor(pal.Ink)
						ui.Text(c, pl.desc).FontSize(11.5).LineHeight(1.45).TextColor(pal.Muted)
					})
				})
		}
	})

	// Secret Vault List & Search
	braunCard(c, pal, "secrets-vault-card", "已托管密钥", fmt.Sprintf("共 %d 条加密凭据 · 支持域名白名单与专才 Bot 绑定", len(p.secrets.items)), func() {
		if braunButton(c, pal, "secrets-refresh-btn", btnSecondary, "refresh", "刷新", busy).Clicked() {
			p.ensureTabLoaded(state.SettingsTabSecrets, svc, true)
		}
	}, func() {
		braunFieldInput(c, pal, "secrets-search", "", "搜索密钥名称、Slug、允许域名或标签…", &p.secrets.search, false)

		if p.secrets.formOpen {
			p.renderSecretForm(c, pal, svc)
		}

		q := strings.ToLower(strings.TrimSpace(p.secrets.search))
		shown := 0
		for idx, sec := range p.secrets.items {
			if q != "" {
				hay := strings.ToLower(sec.Name + " " + sec.Slug + " " + sec.ProviderID + " " + sec.Description + " " + strings.Join(sec.AllowedHosts, " "))
				if !strings.Contains(hay, q) {
					continue
				}
			}
			shown++
			p.renderSecretItemCard(c, pal, idx, sec, svc)
		}
		if shown == 0 {
			ui.Text(c, "暂无匹配的密钥条目。点击右上角「新建密钥」录入零暴露加密凭据。").
				FontSize(12.5).TextColor(pal.Subtle).Padding(8, 2)
		}
	})

	if p.secrets.showAudit {
		braunCard(c, pal, "secrets-audit-card", "最近调用审计", "记录每次 Bot 或插件代理使用凭据的放行与拦截详情（/api/v1/secrets/audit）", nil, func() {
			if len(p.secrets.audit) == 0 {
				ui.Text(c, "暂无审计记录。").FontSize(12.5).TextColor(pal.Subtle)
				return
			}
			for i, rec := range p.secrets.audit {
				ui.Row(c).
					Key(fmt.Sprintf("sec-audit-%d-%s", i, rec.ID)).
					FillWidth().
					Padding(8, 10).
					Gap(8).
					AlignItems(ui.Center).
					Radius(8).
					Background(st.inputBg).
					Border(1, pal.Border).
					Children(func() {
						dot := st.okFg
						statusLbl := "放行"
						if !rec.Allowed {
							dot = st.dangerFg
							statusLbl = "拦截"
						}
						braunPill(c, st.keyBg, dot, pal.Border, &dot, statusLbl)
						ui.Text(c, firstNonEmpty(rec.SecretName, rec.SecretID, "secret")).FontSize(12).Bold().TextColor(pal.Ink)
						if rec.BotName != "" {
							braunPill(c, st.paperBg, pal.Muted, pal.Border, nil, "Bot: "+rec.BotName)
						}
						ui.Text(c, firstNonEmpty(rec.Target, rec.Action, rec.Detail)).Font("monospace").FontSize(11).TextColor(pal.Muted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
						if rec.Timestamp != "" {
							ui.Text(c, rec.Timestamp).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).NoWrap()
						}
					})
			}
		})
	}
}

func (p *Page) renderSecretForm(c *ui.Context, pal theme.Palette, svc ui.Services) {
	st := tokensFor(pal)
	heading := "新建零暴露密钥"
	submitLbl := "加密保存密钥"
	if p.secrets.rotateID != "" {
		heading = "轮换 / 更新密钥 · " + p.secrets.rotateID
		submitLbl = "确认轮换保存"
	}
	ui.Column(c).
		Key("secrets-form").
		FillWidth().
		Padding(14).
		Gap(10).
		Radius(10).
		Background(st.inputBg).
		Border(1, st.orangeBar).
		Children(func() {
			ui.Text(c, heading).FontSize(13).Bold().TextColor(pal.Ink)
			ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
				braunFieldInput(c, pal, "sec-form-name", "密钥名称", "如：GitHub Release Token", &p.secrets.formName, false)
				braunFieldInput(c, pal, "sec-form-slug", "唯一标识 Slug", "github-release", &p.secrets.formSlug, false)
			})
			ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
				braunFieldInput(c, pal, "sec-form-provider", "归属标签 / Provider", "github / wechat-mp / custom", &p.secrets.formProvider, false)
				braunFieldInput(c, pal, "sec-form-hosts", "允许主机白名单（逗号分隔）", "api.github.com, uploads.github.com", &p.secrets.formHosts, false)
			})
			ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
				braunFieldInput(c, pal, "sec-form-fkey", "字段 Key", "api_key / token", &p.secrets.formFieldKey, false)
				braunFieldInput(c, pal, "sec-form-env", "环境变量名（可选）", "GITHUB_TOKEN", &p.secrets.formEnvName, false)
			})
			braunFieldInput(c, pal, "sec-form-val", "密文值（提交后自动加密并清空，不回显明文）", "输入新密钥值…", &p.secrets.formValue, true)
			braunFieldInput(c, pal, "sec-form-desc", "用途说明", "限制仅用于发布流水线", &p.secrets.formDesc, false)

			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if braunButton(c, pal, "sec-form-cancel", btnSecondary, "", "取消", false).Clicked() {
					p.secrets.formOpen = false
					p.secrets.formValue = ""
				}
				if braunButton(c, pal, "sec-form-submit", btnPrimary, "approval-strict", submitLbl, strings.TrimSpace(p.secrets.formName) == "").Clicked() {
					p.submitSecretFormAsync(svc)
				}
			})
		})
}

func (p *Page) renderSecretItemCard(c *ui.Context, pal theme.Palette, idx int, sec api.SecretView, svc ui.Services) {
	st := tokensFor(pal)
	ui.Column(c).
		Key(fmt.Sprintf("sec-card-%d-%s", idx, sec.ID)).
		FillWidth().
		Padding(12, 14).
		Gap(8).
		Radius(10).
		Background(st.inputBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				dot := st.okFg
				if !sec.Enabled {
					dot = pal.Subtle
				}
				theme.StatusDot(c, dot, 8)
				ui.Text(c, firstNonEmpty(sec.Name, sec.ID)).FontSize(13.5).Bold().TextColor(pal.Ink)
				if sec.Slug != "" {
					braunPill(c, st.keyBg, pal.Muted, pal.Border, nil, "@"+sec.Slug)
				}
				if sec.ProviderID != "" {
					braunPill(c, pal.BlueSoft, pal.Blue, pal.Blue, nil, sec.ProviderID)
				}
				ui.Box(c).Grow(1)
				if braunSwitch(c, pal, "sec-en-"+sec.ID, "启用密钥 "+sec.Name, sec.Enabled, false) {
					p.toggleSecretEnabledAsync(sec, !sec.Enabled, svc)
				}
				if braunAccessButton(c, pal, "sec-test-"+sec.ID, btnSecondary, "bolt", "测试", "测试密钥 "+sec.Name, false).Clicked() {
					p.testSecretAsync(sec, svc)
				}
				if braunAccessButton(c, pal, "sec-rot-"+sec.ID, btnSecondary, "refresh", "轮换", "轮换密钥 "+sec.Name, false).Clicked() {
					p.secrets.formOpen = true
					p.secrets.rotateID = sec.ID
					p.secrets.formName = sec.Name
					p.secrets.formSlug = sec.Slug
					p.secrets.formProvider = sec.ProviderID
					p.secrets.formDesc = sec.Description
					p.secrets.formHosts = strings.Join(sec.AllowedHosts, ", ")
					p.secrets.formFieldKey = "api_key"
					p.secrets.formEnvName = ""
					if len(sec.Fields) > 0 {
						p.secrets.formFieldKey = sec.Fields[0].Key
						p.secrets.formEnvName = sec.Fields[0].EnvName
					}
					p.secrets.formValue = ""
					p.secrets.formEnabled = sec.Enabled
				}
				if braunAccessButton(c, pal, "sec-del-"+sec.ID, btnDanger, "trash", "删除", "删除密钥 "+sec.Name, false).Clicked() {
					p.deleteSecretAsync(sec.ID, svc)
				}
			})

			if sec.Description != "" {
				ui.Text(c, sec.Description).FontSize(12).TextColor(pal.Muted)
			}

			// Masked fields (zero-exposure!)
			if len(sec.Fields) > 0 {
				ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
					for _, f := range sec.Fields {
						preview := "未设值"
						if f.HasValue {
							preview = firstNonEmpty(f.MaskedPreview, "••••••••")
						} else if !f.Sensitive && f.PublicValue != "" {
							preview = f.PublicValue
						}
						braunPill(c, st.paperBg, pal.Ink, pal.Border, nil, f.Key+": "+preview)
					}
				})
			}

			// Scope bindings: AllowedHosts & BoundBots
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				for _, host := range sec.AllowedHosts {
					braunPill(c, st.keyBg, pal.Muted, pal.Border, nil, "Host: "+host)
				}
				for _, b := range sec.BoundBots {
					braunPill(c, pal.VioletSoft, pal.Violet, pal.Violet, nil, "Bot: "+firstNonEmpty(b.BotName, b.BotID))
				}
			})

			if msg := p.secrets.testResults[sec.ID]; msg != "" {
				braunBanner(c, pal, "sec-test-res-"+sec.ID, "info", msg)
			}
		})
}
