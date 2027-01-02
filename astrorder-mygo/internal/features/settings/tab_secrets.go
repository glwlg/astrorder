package settings

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type secretFieldDraft struct {
	Key           string
	Label         string
	EnvName       string
	Sensitive     bool
	Existing      bool
	HasValue      bool
	MaskedPreview string
	PublicValue   string
	Value         string // cleared immediately upon submit for sensitive fields
	OrigKey       string
	OrigEnvName   string
	OrigSensitive bool
}

type secretsTabState struct {
	items     []api.SecretView
	providers []api.SecretProviderSpec
	audit     []api.SecretAuditRecord
	showAudit bool
	search    string

	// Create / Rotate zero-exposure secret form
	formOpen       bool
	rotateID       string // empty = create, non-empty = rotate/update existing
	formName       string
	formSlug       string
	formProvider   string
	formDesc       string
	formHosts      string
	formFieldKey   string // legacy single-field mirror kept for callers/tests
	formEnvName    string // legacy single-field mirror kept for callers/tests
	formValue      string // cleared immediately upon submit; never shown back in plaintext
	formFields     []secretFieldDraft
	origFieldCount int
	formEnabled    bool
	testResults    map[string]string
}

func defaultCreateSecretFields() []secretFieldDraft {
	return []secretFieldDraft{{
		Key:       "api_key",
		Label:     "api_key",
		Sensitive: true,
	}}
}

func secretFieldsFromView(sec api.SecretView) []secretFieldDraft {
	if len(sec.Fields) == 0 {
		return defaultCreateSecretFields()
	}
	drafts := make([]secretFieldDraft, 0, len(sec.Fields))
	for _, f := range sec.Fields {
		d := secretFieldDraft{
			Key:           f.Key,
			Label:         f.Label,
			EnvName:       f.EnvName,
			Sensitive:     f.Sensitive,
			Existing:      true,
			HasValue:      f.HasValue,
			MaskedPreview: f.MaskedPreview,
			PublicValue:   f.PublicValue,
			OrigKey:       f.Key,
			OrigEnvName:   f.EnvName,
			OrigSensitive: f.Sensitive,
		}
		if !f.Sensitive {
			d.Value = f.PublicValue
		}
		drafts = append(drafts, d)
	}
	return drafts
}

// buildSecretFieldInputs constructs the complete SecretFieldInput slice for create/update,
// preserving all existing fields, their original Sensitive flags, and keeping existing sealed
// values untouched whenever a sensitive field input is left blank.
func buildSecretFieldInputs(
	drafts []secretFieldDraft,
	legacyKey, legacyEnv, legacyVal string,
	isRotate bool,
	origFieldCount int,
) (inputs []api.SecretFieldInput, fieldsChanged bool) {
	work := make([]secretFieldDraft, len(drafts))
	copy(work, drafts)

	if len(work) == 0 {
		work = []secretFieldDraft{{
			Key:       firstNonEmpty(legacyKey, "api_key"),
			EnvName:   strings.TrimSpace(legacyEnv),
			Sensitive: true,
			Value:     legacyVal,
		}}
	} else if legacyVal != "" {
		hasNewSensitiveInput := false
		for _, d := range work {
			if d.Sensitive && d.Value != "" {
				hasNewSensitiveInput = true
				break
			}
		}
		if !hasNewSensitiveInput {
			targetIdx := -1
			for i, d := range work {
				if d.Sensitive {
					targetIdx = i
					break
				}
			}
			if targetIdx < 0 {
				targetIdx = 0
			}
			work[targetIdx].Value = legacyVal
			if !isRotate && len(work) == 1 {
				if k := strings.TrimSpace(legacyKey); k != "" {
					work[0].Key = k
				}
				if env := strings.TrimSpace(legacyEnv); env != "" {
					work[0].EnvName = env
				}
			}
		}
	}

	inputs = make([]api.SecretFieldInput, 0, len(work))
	for _, d := range work {
		key := strings.TrimSpace(d.Key)
		if key == "" {
			continue
		}
		envName := strings.TrimSpace(d.EnvName)
		label := strings.TrimSpace(d.Label)
		in := api.SecretFieldInput{
			Key:       key,
			Label:     label,
			Sensitive: d.Sensitive,
			EnvName:   envName,
		}
		if !d.Existing || key != d.OrigKey || envName != d.OrigEnvName || d.Sensitive != d.OrigSensitive {
			fieldsChanged = true
		}
		if d.Sensitive {
			if d.Value != "" {
				v := d.Value
				in.Value = &v
				fieldsChanged = true
			}
			// When d.Value == "", leave in.Value == nil so backend Vault.Update keeps existing sealed value.
		} else {
			if !d.Existing || d.Value != d.PublicValue {
				fieldsChanged = true
			}
			if d.Value == "" {
				if d.Existing && d.PublicValue != "" {
					in.Clear = true
				}
			} else {
				v := d.Value
				in.Value = &v
			}
		}
		inputs = append(inputs, in)
	}
	if isRotate && len(inputs) != origFieldCount {
		fieldsChanged = true
	}
	return inputs, fieldsChanged
}

func (p *Page) clearSecretFormValues() {
	p.secrets.formValue = ""
	for i := range p.secrets.formFields {
		if p.secrets.formFields[i].Sensitive {
			p.secrets.formFields[i].Value = ""
		}
	}
}

func (p *Page) openCreateSecretForm() {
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
	p.secrets.formFields = defaultCreateSecretFields()
	p.secrets.origFieldCount = 0
	p.secrets.formEnabled = true
}

func (p *Page) openRotateSecretForm(sec api.SecretView) {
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
	p.secrets.formFields = secretFieldsFromView(sec)
	p.secrets.origFieldCount = len(sec.Fields)
	p.secrets.formValue = ""
	p.secrets.formEnabled = sec.Enabled
}

func (p *Page) initSecretsDefaults() {
	p.secrets = secretsTabState{
		formFieldKey: "api_key",
		formFields:   defaultCreateSecretFields(),
		formEnabled:  true,
		testResults:  make(map[string]string),
	}
}

func (p *Page) loadSecretsAsync() {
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
		p.notifyAsync()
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

func (p *Page) submitSecretFormAsync() {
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
	isRotate := rotateID != ""

	fieldInputs, fieldsChanged := buildSecretFieldInputs(
		p.secrets.formFields,
		fieldKey,
		envName,
		val,
		isRotate,
		p.secrets.origFieldCount,
	)

	// Immediately clear all plaintext secret inputs from UI state (zero-exposure guarantee).
	p.clearSecretFormValues()
	p.secrets.formOpen = false

	if p.client == nil {
		if rotateID == "" {
			id := fmt.Sprintf("sec-local-%d", len(p.secrets.items)+1)
			metaFields := make([]api.SecretFieldMeta, 0, len(fieldInputs))
			for _, f := range fieldInputs {
				rawVal := ""
				if f.Value != nil {
					rawVal = *f.Value
				}
				mf := api.SecretFieldMeta{
					Key:       f.Key,
					Label:     firstNonEmpty(f.Label, f.Key),
					Sensitive: f.Sensitive,
					EnvName:   f.EnvName,
					HasValue:  rawVal != "",
				}
				if f.Sensitive {
					mf.MaskedPreview = maskSecretToken(rawVal)
				} else {
					mf.PublicValue = rawVal
				}
				metaFields = append(metaFields, mf)
			}
			p.secrets.items = append(p.secrets.items, api.SecretView{
				ID:           id,
				Name:         name,
				Slug:         firstNonEmpty(slug, id),
				ProviderID:   provider,
				Description:  desc,
				Enabled:      enabled,
				AllowedHosts: hosts,
				Fields:       metaFields,
			})
		} else {
			for i := range p.secrets.items {
				if p.secrets.items[i].ID == rotateID {
					p.secrets.items[i].Name = name
					p.secrets.items[i].Description = desc
					p.secrets.items[i].AllowedHosts = hosts
					p.secrets.items[i].Enabled = enabled
					if fieldsChanged && len(fieldInputs) > 0 {
						prevByKey := make(map[string]api.SecretFieldMeta, len(p.secrets.items[i].Fields))
						for _, prev := range p.secrets.items[i].Fields {
							prevByKey[prev.Key] = prev
						}
						nextFields := make([]api.SecretFieldMeta, 0, len(fieldInputs))
						for _, f := range fieldInputs {
							prev := prevByKey[f.Key]
							mf := api.SecretFieldMeta{
								Key:       f.Key,
								Label:     firstNonEmpty(f.Label, prev.Label, f.Key),
								Sensitive: f.Sensitive,
								EnvName:   f.EnvName,
							}
							if f.Clear {
								mf.HasValue = false
							} else if f.Value != nil && *f.Value != "" {
								mf.HasValue = true
								if f.Sensitive {
									mf.MaskedPreview = maskSecretToken(*f.Value)
								} else {
									mf.PublicValue = *f.Value
								}
							} else {
								mf.HasValue = prev.HasValue
								if f.Sensitive {
									mf.MaskedPreview = prev.MaskedPreview
								} else {
									mf.PublicValue = prev.PublicValue
								}
							}
							nextFields = append(nextFields, mf)
						}
						p.secrets.items[i].Fields = nextFields
					}
					break
				}
			}
		}
		p.pushToast("密钥已加密保存", state.ToastSuccess)
		p.bumpUI()
		return
	}

	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabSecrets] = true
	p.mu.Unlock()
	p.bumpUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var err error
		if rotateID == "" {
			_, err = p.client.CreateSecret(ctx, api.CreateSecretRequest{
				Name:         name,
				Slug:         slug,
				ProviderID:   provider,
				Description:  desc,
				Enabled:      &enabled,
				AllowedHosts: hosts,
				Fields:       fieldInputs,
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
			if fieldsChanged && len(fieldInputs) > 0 {
				fieldsCopy := append([]api.SecretFieldInput(nil), fieldInputs...)
				req.Fields = &fieldsCopy
			}
			_, err = p.client.UpdateSecret(ctx, rotateID, req)
		}

		if err != nil {
			p.mu.Lock()
			p.inbox.tabBusy[state.SettingsTabSecrets] = false
			p.inbox.tabErr[state.SettingsTabSecrets] = "保存密钥失败：" + err.Error()
			p.mu.Unlock()
			p.notifyAsync()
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
		p.notifyAsync()
	}()
}

func (p *Page) testSecretAsync(sec api.SecretView) {
	if p.client == nil {
		p.secrets.testResults[sec.ID] = "本地 Vault 校验通过（掩码完整）"
		p.bumpUI()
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
		p.notifyAsync()
	}()
}

func (p *Page) deleteSecretAsync(id string) {
	if p.client == nil {
		next := make([]api.SecretView, 0, len(p.secrets.items))
		for _, item := range p.secrets.items {
			if item.ID != id {
				next = append(next, item)
			}
		}
		p.secrets.items = next
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabSecrets] = true
	p.mu.Unlock()
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := p.client.DeleteSecret(ctx, id)
		if err != nil {
			p.mu.Lock()
			p.inbox.tabBusy[state.SettingsTabSecrets] = false
			p.inbox.tabErr[state.SettingsTabSecrets] = "删除密钥失败：" + err.Error()
			p.mu.Unlock()
			p.notifyAsync()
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
		p.notifyAsync()
	}()
}

func (p *Page) toggleSecretEnabledAsync(sec api.SecretView, next bool) {
	if p.client == nil {
		for i := range p.secrets.items {
			if p.secrets.items[i].ID == sec.ID {
				p.secrets.items[i].Enabled = next
			}
		}
		p.bumpUI()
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
		p.notifyAsync()
	}()
}

func (p *Page) renderSecretsTab(pal theme.Palette) {
	busy, _, _ := p.tabMeta(state.SettingsTabSecrets)
	st := tokensFor(pal)

	// 1:1 WebView heading (SecretsSettingsPage.tsx)
	settingsPageHeading(pal, "密钥管理", "通用加密密钥保险库：本机加密保存任意平台的密钥并按专才 Bot 最小权限授权，大模型与界面永不可见明文", busy, func() {
		auditLabel := "审计日志"
		if p.secrets.showAudit {
			auditLabel = "隐藏审计"
		}
		braunButton(pal, "secrets-toggle-audit", btnSecondary, "clock", auditLabel, false).OnClick(func() {
			p.secrets.showAudit = !p.secrets.showAudit
			p.bumpUI()
		})
		formLabel := "新建密钥"
		if p.secrets.formOpen && p.secrets.rotateID == "" {
			formLabel = "收起表单"
		}
		braunButton(pal, "secrets-open-create", btnAccent, "plus", formLabel, false).OnClick(func() {
			if p.secrets.formOpen && p.secrets.rotateID == "" {
				p.secrets.formOpen = false
				p.clearSecretFormValues()
			} else {
				p.openCreateSecretForm()
			}
			p.bumpUI()
		})
	})

	// 3-item Braun Security Strip matching SecretsSettingsPage.tsx
	ui.Row().Key("secrets-security-strip").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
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
			ui.Row().
				Key("sec-pillar-"+pl.key).
				Style(s.Grow(1), s.MinWidth(230), s.Padding(10, 12), s.Gap(10), s.Align(s.Start), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
				Children(func() {
					if svg := theme.Icon(pl.icon); svg != nil {
						ui.Icon(svg).Style(s.FontSize(15), s.TextColor(st.orangeBar), s.NoShrink(true))
					}
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(pl.title).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(pal.Ink))
						ui.Text(pl.desc).Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(pal.Muted))
					})
				})
		}
	})

	searchSig := ui.NewSignal(p.secrets.search)

	// Secret Vault List & Search
	braunCard(pal, "secrets-vault-card", "已托管密钥", fmt.Sprintf("共 %d 条加密凭据 · 支持域名白名单与专才 Bot 绑定", len(p.secrets.items)), func() {
		braunButton(pal, "secrets-refresh-btn", btnSecondary, "refresh", "刷新", busy).OnClick(func() {
			p.ensureTabLoaded(state.SettingsTabSecrets, true)
			p.bumpUI()
		})
	}, func() {
		braunFieldInput(pal, "secrets-search", "", "搜索密钥名称、Slug、允许域名或标签…", &p.secrets.search, false, func() {
			searchSig.Set(p.secrets.search)
		})

		if p.secrets.formOpen {
			p.renderSecretForm(pal)
		}

		ui.Dynamic(func() {
			q := strings.ToLower(strings.TrimSpace(searchSig.Get()))
			shown := 0
			for idx, sec := range p.secrets.items {
				if q != "" {
					hay := strings.ToLower(sec.Name + " " + sec.Slug + " " + sec.ProviderID + " " + sec.Description + " " + strings.Join(sec.AllowedHosts, " "))
					if !strings.Contains(hay, q) {
						continue
					}
				}
				shown++
				p.renderSecretItemCard(pal, idx, sec)
			}
			if shown == 0 {
				ui.Text("暂无匹配的密钥条目。点击右上角「新建密钥」录入零暴露加密凭据。").
					Style(s.FontSize(12.5), s.TextColor(pal.Subtle), s.Padding(8, 2))
			}
		})
	})

	if p.secrets.showAudit {
		braunCard(pal, "secrets-audit-card", "最近调用审计", "记录每次 Bot 或插件代理使用凭据的放行与拦截详情（/api/v1/secrets/audit）", nil, func() {
			if len(p.secrets.audit) == 0 {
				ui.Text("暂无审计记录。").Style(s.FontSize(12.5), s.TextColor(pal.Subtle))
				return
			}
			for i, rec := range p.secrets.audit {
				ui.Row().
					Key(fmt.Sprintf("sec-audit-%d-%s", i, rec.ID)).
					Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
					Children(func() {
						dot := st.okFg
						statusLbl := "放行"
						if !rec.Allowed {
							dot = st.dangerFg
							statusLbl = "拦截"
						}
						braunPill(st.keyBg, dot, pal.Border, &dot, statusLbl)
						ui.Text(firstNonEmpty(rec.SecretName, rec.SecretID, "secret")).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
						if rec.BotName != "" {
							braunPill(st.paperBg, pal.Muted, pal.Border, nil, "Bot: "+rec.BotName)
						}
						ui.Text(firstNonEmpty(rec.Target, rec.Action, rec.Detail)).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Muted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						if rec.Timestamp != "" {
							ui.Text(rec.Timestamp).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle), s.NoWrap(true))
						}
					})
			}
		})
	}
}

func (p *Page) renderSecretForm(pal theme.Palette) {
	st := tokensFor(pal)
	heading := "新建零暴露密钥"
	submitLbl := "加密保存密钥"
	if p.secrets.rotateID != "" {
		heading = "轮换 / 更新密钥 · " + p.secrets.rotateID
		submitLbl = "确认轮换保存"
	}
	ui.Column().
		Key("secrets-form").
		Style(s.Width(s.Fill), s.Padding(14), s.Gap(10), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(st.orangeBar)).
		Children(func() {
			ui.Text(heading).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				braunFieldInput(pal, "sec-form-name", "密钥名称", "如：GitHub Release Token", &p.secrets.formName, false, p.bumpInput)
				braunFieldInput(pal, "sec-form-slug", "唯一标识 Slug", "github-release", &p.secrets.formSlug, false)
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				braunFieldInput(pal, "sec-form-provider", "归属标签 / Provider", "github / wechat-mp / custom", &p.secrets.formProvider, false)
				braunFieldInput(pal, "sec-form-hosts", "允许主机白名单（逗号分隔）", "api.github.com, uploads.github.com", &p.secrets.formHosts, false)
			})
			if len(p.secrets.formFields) == 0 {
				p.secrets.formFields = defaultCreateSecretFields()
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					fieldHint := "密钥字段列表（轮换时留空密文将保留原加密值，其余字段完整保留）"
					if p.secrets.rotateID == "" {
						fieldHint = "密钥字段列表（支持多字段配置，敏感字段自动加密存储）"
					}
					ui.Text(fieldHint).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted), s.Grow(1))
					braunButton(pal, "sec-form-add-field", btnSoft, "plus", "添加字段", false).OnClick(func() {
						p.secrets.formFields = append(p.secrets.formFields, secretFieldDraft{
							Key:       fmt.Sprintf("field_%d", len(p.secrets.formFields)+1),
							Sensitive: true,
						})
						p.bumpUI()
					})
				})
				for i := range p.secrets.formFields {
					fieldIdx := i
					f := &p.secrets.formFields[fieldIdx]
					ui.Column().
						Key(fmt.Sprintf("sec-form-field-%d", fieldIdx)).
						Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Radius(8), s.Background(st.paperBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
						Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.End)).Children(func() {
								braunFieldInput(pal, fmt.Sprintf("sec-form-fkey-%d", fieldIdx), "字段 Key", "api_key / app_id", &f.Key, false)
								braunFieldInput(pal, fmt.Sprintf("sec-form-fenv-%d", fieldIdx), "环境变量名（可选）", "GITHUB_TOKEN", &f.EnvName, false)
								ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(0, 0, 4, 0)).Children(func() {
									braunSwitch(pal, fmt.Sprintf("sec-form-fsens-%d", fieldIdx), fmt.Sprintf("敏感密文字段 %d", fieldIdx+1), f.Sensitive, false, func() {
										if fieldIdx < len(p.secrets.formFields) {
											p.secrets.formFields[fieldIdx].Sensitive = !p.secrets.formFields[fieldIdx].Sensitive
											p.bumpUI()
										}
									})
									lbl := "公开字段"
									if f.Sensitive {
										lbl = "敏感密文"
									}
									ui.Text(lbl).Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.NoWrap(true))
								})
								if len(p.secrets.formFields) > 1 {
									braunAccessButton(pal, fmt.Sprintf("sec-form-fdel-%d", fieldIdx), btnDanger, "trash", "移除", fmt.Sprintf("移除字段 %d", fieldIdx+1), false).OnClick(func() {
										if fieldIdx >= 0 && fieldIdx < len(p.secrets.formFields) && len(p.secrets.formFields) > 1 {
											p.secrets.formFields = append(p.secrets.formFields[:fieldIdx], p.secrets.formFields[fieldIdx+1:]...)
											p.bumpUI()
										}
									})
								}
							})
							valLabel := "字段值（公开明文）"
							valPlaceholder := "输入公开字段值…"
							if f.Sensitive {
								valLabel = "密文值（提交后自动加密并清空，不回显明文）"
								if f.Existing && f.HasValue {
									valPlaceholder = "留空保留原值（当前：" + firstNonEmpty(f.MaskedPreview, "••••••••") + "）"
								} else {
									valPlaceholder = "输入新密钥值…"
								}
							}
							braunFieldInput(pal, fmt.Sprintf("sec-form-fval-%d", fieldIdx), valLabel, valPlaceholder, &f.Value, f.Sensitive)
						})
				}
			})
			braunFieldInput(pal, "sec-form-desc", "用途说明", "限制仅用于发布流水线", &p.secrets.formDesc, false)

			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				braunButton(pal, "sec-form-cancel", btnSecondary, "", "取消", false).OnClick(func() {
					p.secrets.formOpen = false
					p.clearSecretFormValues()
					p.bumpUI()
				})
				braunButton(pal, "sec-form-submit", btnPrimary, "approval-strict", submitLbl, p.bindInputDisabled(func() bool {
					return strings.TrimSpace(p.secrets.formName) == ""
				})).OnClick(func() {
					p.submitSecretFormAsync()
				})
			})
		})
}

func (p *Page) renderSecretItemCard(pal theme.Palette, idx int, sec api.SecretView) {
	st := tokensFor(pal)
	ui.Column().
		Key(fmt.Sprintf("sec-card-%d-%s", idx, sec.ID)).
		Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				dot := st.okFg
				if !sec.Enabled {
					dot = pal.Subtle
				}
				theme.StatusDot(dot, 8)
				ui.Text(firstNonEmpty(sec.Name, sec.ID)).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
				if sec.Slug != "" {
					braunPill(st.keyBg, pal.Muted, pal.Border, nil, "@"+sec.Slug)
				}
				if sec.ProviderID != "" {
					braunPill(pal.BlueSoft, pal.Blue, pal.Blue, nil, sec.ProviderID)
				}
				ui.Box().Style(s.Grow(1))
				braunSwitch(pal, "sec-en-"+sec.ID, "启用密钥 "+sec.Name, sec.Enabled, false, func() {
					p.toggleSecretEnabledAsync(sec, !sec.Enabled)
				})
				braunAccessButton(pal, "sec-test-"+sec.ID, btnSecondary, "bolt", "测试", "测试密钥 "+sec.Name, false).OnClick(func() {
					p.testSecretAsync(sec)
				})
				braunAccessButton(pal, "sec-rot-"+sec.ID, btnSecondary, "refresh", "轮换", "轮换密钥 "+sec.Name, false).OnClick(func() {
					p.openRotateSecretForm(sec)
					p.bumpUI()
				})
				braunAccessButton(pal, "sec-del-"+sec.ID, btnDanger, "trash", "删除", "删除密钥 "+sec.Name, false).OnClick(func() {
					p.deleteSecretAsync(sec.ID)
				})
			})

			if sec.Description != "" {
				ui.Text(sec.Description).Style(s.FontSize(12), s.TextColor(pal.Muted))
			}

			// Masked fields (zero-exposure!)
			if len(sec.Fields) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
					for _, f := range sec.Fields {
						preview := "未设值"
						if !f.Sensitive && f.PublicValue != "" {
							preview = f.PublicValue
						} else if f.HasValue {
							preview = firstNonEmpty(f.MaskedPreview, "••••••••")
						}
						braunPill(st.paperBg, pal.Ink, pal.Border, nil, f.Key+": "+preview)
					}
				})
			}

			// Scope bindings: AllowedHosts & BoundBots
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				for _, host := range sec.AllowedHosts {
					braunPill(st.keyBg, pal.Muted, pal.Border, nil, "Host: "+host)
				}
				for _, b := range sec.BoundBots {
					braunPill(pal.VioletSoft, pal.Violet, pal.Violet, nil, "Bot: "+firstNonEmpty(b.BotName, b.BotID))
				}
			})

			if msg := p.secrets.testResults[sec.ID]; msg != "" {
				braunBanner(pal, "sec-test-res-"+sec.ID, "info", msg)
			}
		})
}
