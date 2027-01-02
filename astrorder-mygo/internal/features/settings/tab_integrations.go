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

type integrationsTabState struct {
	items       []api.IntegrationItem
	editorOpen  bool
	editID      string
	editName    string
	editURL     string
	editMode    string // embed | external
	editIcon    string
	editVisible bool
	testResults map[string]string
}

func (p *Page) initIntegrationsDefaults() {
	p.integrations = integrationsTabState{
		editMode:    "embed",
		editVisible: true,
		testResults: make(map[string]string),
	}
}

func (p *Page) loadIntegrationsAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		items, err := p.client.ListIntegrations(ctx)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabIntegrations] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabIntegrations] = "加载外部集成失败：" + err.Error()
		} else {
			p.inbox.integrations = items
			p.inbox.hasIntegrations = true
			delete(p.inbox.tabErr, state.SettingsTabIntegrations)
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) drainIntegrationsLocked() {
	if p.inbox.hasIntegrations {
		p.inbox.hasIntegrations = false
		p.integrations.items = append([]api.IntegrationItem(nil), p.inbox.integrations...)
	}
	if p.inbox.hasIntMeta {
		p.inbox.hasIntMeta = false
		if p.integrations.editName == "" && p.inbox.intMetaTitle != "" {
			p.integrations.editName = p.inbox.intMetaTitle
		}
		if p.integrations.editIcon == "" && p.inbox.intMetaIcon != "" {
			p.integrations.editIcon = p.inbox.intMetaIcon
		}
	}
	for id, msg := range p.inbox.intTestMsg {
		p.integrations.testResults[id] = msg
		delete(p.inbox.intTestMsg, id)
	}
}

func (p *Page) saveIntegrationAsync(item api.IntegrationItem) {
	if p.client == nil {
		if item.ID == "" {
			item.ID = fmt.Sprintf("int-local-%d", len(p.integrations.items)+1)
			p.integrations.items = append(p.integrations.items, item)
		} else {
			for i := range p.integrations.items {
				if p.integrations.items[i].ID == item.ID {
					p.integrations.items[i] = item
					break
				}
			}
		}
		p.integrations.editorOpen = false
		p.pushToast("外部集成已保存", state.ToastSuccess)
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabIntegrations] = true
	p.mu.Unlock()
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var err error
		if item.ID == "" {
			_, err = p.client.CreateIntegration(ctx, item)
		} else {
			_, err = p.client.UpdateIntegration(ctx, item.ID, item)
		}
		if err != nil {
			p.mu.Lock()
			p.inbox.tabBusy[state.SettingsTabIntegrations] = false
			p.inbox.tabErr[state.SettingsTabIntegrations] = "保存集成失败：" + err.Error()
			p.mu.Unlock()
			p.notifyAsync()
			return
		}
		items, lErr := p.client.ListIntegrations(ctx)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabIntegrations] = false
		if lErr == nil {
			p.inbox.integrations = items
			p.inbox.hasIntegrations = true
		}
		p.inbox.tabNotice[state.SettingsTabIntegrations] = "外部集成已保存"
		p.mu.Unlock()
		p.pushToast("外部集成已保存", state.ToastSuccess)
		p.notifyAsync()
	}()
}

func (p *Page) deleteIntegrationAsync(id string) {
	if p.client == nil {
		next := make([]api.IntegrationItem, 0, len(p.integrations.items))
		for _, it := range p.integrations.items {
			if it.ID != id {
				next = append(next, it)
			}
		}
		p.integrations.items = next
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabIntegrations] = true
	p.mu.Unlock()
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.client.DeleteIntegration(ctx, id); err != nil {
			p.mu.Lock()
			p.inbox.tabBusy[state.SettingsTabIntegrations] = false
			p.inbox.tabErr[state.SettingsTabIntegrations] = "删除集成失败：" + err.Error()
			p.mu.Unlock()
			p.notifyAsync()
			return
		}
		items, lErr := p.client.ListIntegrations(ctx)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabIntegrations] = false
		if lErr == nil {
			p.inbox.integrations = items
			p.inbox.hasIntegrations = true
		}
		p.inbox.tabNotice[state.SettingsTabIntegrations] = "已移除外部集成"
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) testIntegrationAsync(key, rawURL string, fillEditor bool) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		p.integrations.testResults[key] = "请先填写目标 URL"
		p.bumpUI()
		return
	}
	if p.client == nil {
		p.integrations.testResults[key] = "URL 格式有效（离线模式）"
		p.bumpUI()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := p.client.FetchIntegrationMeta(ctx, rawURL)
		msg := "连接可达"
		if err != nil {
			msg = "探测失败：" + err.Error()
		} else {
			title := mapString(res, "title", "name")
			icon := mapString(res, "icon", "favicon", "auto_icon_value")
			if title != "" {
				msg = "连接正常 · 站点标题：" + title
			}
			if fillEditor {
				p.mu.Lock()
				p.inbox.intMetaTitle = title
				p.inbox.intMetaIcon = icon
				p.inbox.hasIntMeta = true
				p.mu.Unlock()
			}
		}
		p.mu.Lock()
		p.inbox.intTestMsg[key] = msg
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) renderIntegrationsTab(pal theme.Palette) {
	busy, _, _ := p.tabMeta(state.SettingsTabIntegrations)
	st := tokensFor(pal)

	visibleCount := 0
	for _, item := range p.integrations.items {
		if item.Visible {
			visibleCount++
		}
	}

	// 1:1 WebView heading (IntegrationsSettingsPage.tsx)
	settingsPageHeading(pal, "常用网站与集成", "将常用办公站点、在线文档、企业邮箱、监控面板或内部系统固定到侧边栏（/api/v1/integrations）", busy, func() {
		braunPill(st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("侧栏显示 %d / 共 %d", visibleCount, len(p.integrations.items)))
		lbl := "添加集成"
		if p.integrations.editorOpen {
			lbl = "收起编辑"
		}
		braunButton(pal, "int-toggle-editor", btnAccent, "plus", lbl, false).OnClick(func() {
			if p.integrations.editorOpen {
				p.integrations.editorOpen = false
			} else {
				p.integrations.editorOpen = true
				p.integrations.editID = ""
				p.integrations.editName = ""
				p.integrations.editURL = ""
				p.integrations.editMode = "embed"
				p.integrations.editIcon = ""
				p.integrations.editVisible = true
			}
			p.bumpUI()
		})
	})

	if p.integrations.editorOpen {
		p.renderIntegrationEditor(pal)
	}

	if len(p.integrations.items) == 0 {
		braunCard(pal, "integrations-empty-card", "尚未添加常用集成", "点击右上角「添加集成」即可将 Linear、Grafana、企业 OA、在线文档或自托管服务固定到工作台侧栏。", nil, nil)
		return
	}

	ui.Column().Key("integrations-list").Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		for i, item := range p.integrations.items {
			item := item
			card := ui.Column().
				Key(fmt.Sprintf("int-card-%d-%s", i, item.ID)).
				Style(
					s.Width(s.Fill), s.Padding(14, 16), s.Gap(8), s.Radius(11),
					s.Background(st.paperBg), s.BorderWidth(1), s.BorderColor(pal.Border),
					s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow}),
				)
			card.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					dot := st.okFg
					if !item.Visible {
						dot = pal.Subtle
					}
					theme.StatusDot(dot, 8)
					ui.Text(firstNonEmpty(item.Name, item.URL)).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
					modeLbl := "应用内嵌"
					if strings.EqualFold(item.OpenMode, "external") {
						modeLbl = "外部打开"
					}
					braunPill(st.inputBg, pal.Muted, pal.Border, nil, modeLbl)
					ui.Box().Style(s.Grow(1))
					braunSwitch(pal, "int-vis-"+item.ID, "启用集成 "+item.Name, item.Visible, false, func() {
						updated := item
						updated.Visible = !item.Visible
						p.saveIntegrationAsync(updated)
					})
					braunAccessButton(pal, "int-test-"+item.ID, btnSecondary, "bolt", "测试连接", "测试集成 "+item.Name, false).OnClick(func() {
						p.testIntegrationAsync(item.ID, item.URL, false)
					})
					braunAccessButton(pal, "int-open-"+item.ID, btnSecondary, "external-link", "打开", "打开集成 "+item.Name, false).OnClick(func() {
						if strings.EqualFold(item.OpenMode, "embed") && p.cb.OnOpenPluginPage != nil {
							p.cb.OnOpenPluginPage("integration-"+item.ID, item.ID, item.Name, item.URL)
						} else {
							openExternalURL(item.URL)
						}
					})
					braunAccessButton(pal, "int-edit-"+item.ID, btnSecondary, "edit", "编辑", "编辑集成 "+item.Name, false).OnClick(func() {
						p.integrations.editorOpen = true
						p.integrations.editID = item.ID
						p.integrations.editName = item.Name
						p.integrations.editURL = item.URL
						p.integrations.editMode = firstNonEmpty(item.OpenMode, "embed")
						p.integrations.editIcon = firstNonEmpty(item.IconValue, item.AutoIconValue)
						p.integrations.editVisible = item.Visible
						p.bumpUI()
					})
					braunAccessButton(pal, "int-del-"+item.ID, btnDanger, "trash", "删除", "删除集成 "+item.Name, false).OnClick(func() {
						p.deleteIntegrationAsync(item.ID)
					})
				})

				ui.Text(item.URL).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Muted), s.SingleLine(true)).TruncateMiddle()
				if msg := p.integrations.testResults[item.ID]; msg != "" {
					braunBanner(pal, "int-test-res-"+item.ID, "info", msg)
				}
			})
		}
	})
}

func (p *Page) renderIntegrationEditor(pal theme.Palette) {
	st := tokensFor(pal)
	heading := "新增外部集成"
	if p.integrations.editID != "" {
		heading = "编辑外部集成 · " + p.integrations.editID
	}
	ui.Column().
		Key("int-editor").
		Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10), s.Radius(11), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(st.orangeBar)).
		Children(func() {
			ui.Text(heading).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				braunFieldInput(pal, "int-ed-name", "显示名称", "如：Linear / Grafana / 企业 OA", &p.integrations.editName, false, p.bumpInput)
				braunFieldInput(pal, "int-ed-url", "目标地址 URL", "https://linear.app", &p.integrations.editURL, false, p.bumpInput)
			})
			braunRow(pal, "int-ed-mode-row", "打开方式", "选择在工作台内嵌打开或在系统浏览器打开", func() {
				braunSegmented(pal, "int-ed-mode", []segOption{
					{Value: "embed", Label: "应用内嵌"},
					{Value: "external", Label: "外部打开"},
				}, p.integrations.editMode, func(next string) {
					p.integrations.editMode = next
					p.bumpUI()
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
				braunFieldInput(pal, "int-ed-icon", "图标名称 / Emoji（可选）", "留空自动探测站点图标", &p.integrations.editIcon, false)
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("在侧边栏显示").Style(s.FontSize(12), s.TextColor(pal.Muted))
					braunSwitch(pal, "int-ed-vis", "侧边栏可见", p.integrations.editVisible, false, func() {
						p.integrations.editVisible = !p.integrations.editVisible
						p.bumpUI()
					})
				})
			})
			if msg := p.integrations.testResults["__editor__"]; msg != "" {
				braunBanner(pal, "int-ed-test-msg", "info", msg)
			}
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				braunButton(pal, "int-ed-probe", btnSecondary, "bolt", "检测连接与元信息", p.bindInputDisabled(func() bool {
					return strings.TrimSpace(p.integrations.editURL) == ""
				})).OnClick(func() {
					p.testIntegrationAsync("__editor__", p.integrations.editURL, true)
				})
				braunButton(pal, "int-ed-cancel", btnSecondary, "", "取消", false).OnClick(func() {
					p.integrations.editorOpen = false
					p.bumpUI()
				})
				braunButton(pal, "int-ed-save", btnPrimary, "check", "保存集成", p.bindInputDisabled(func() bool {
					return strings.TrimSpace(p.integrations.editName) == "" || strings.TrimSpace(p.integrations.editURL) == ""
				})).OnClick(func() {
					p.integrations.editorOpen = false
					p.saveIntegrationAsync(api.IntegrationItem{
						ID:        p.integrations.editID,
						Name:      strings.TrimSpace(p.integrations.editName),
						URL:       strings.TrimSpace(p.integrations.editURL),
						OpenMode:  p.integrations.editMode,
						IconValue: strings.TrimSpace(p.integrations.editIcon),
						Visible:   p.integrations.editVisible,
					})
				})
			})
		})
}
