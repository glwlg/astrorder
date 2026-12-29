package meetings

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderSettingsTab(c *ui.Context, pal theme.Palette, snap pageSnapshot) {
	// 1. Meeting Summary Model & Preferences Card
	ui.Column(c.Key("meetings-settings-llm-card")).
		FillWidth().
		Padding(16, 18).
		Gap(12).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
				ui.Text(c, "会议总结模型与自动化配置").FontSize(13.5).Bold().TextColor(pal.Ink)
				if snap.LoadingSettings || snap.LoadingProviders {
					theme.LiveSpinner(c, pal, 13)
				}
				ui.Spacer(c)
				if eff := strings.TrimSpace(snap.Settings.EffectiveModel); eff != "" {
					badgePill(c, pal, "当前生效: "+eff, pal.EmeraldSoft, pal.Emerald)
				}
				manageBtn := smallGhostButton(c, pal, "settings-manage-providers", "external-link", "管理 AI 供应商")
				if manageBtn.Clicked() && p.store != nil {
					p.store.OpenSettings(state.SettingsTabModels)
				}
				refBtn := smallGhostButton(c, pal, "settings-refresh-btn", "refresh", "刷新配置")
				if refBtn.Clicked() {
					p.refreshSettingsAndPluginsAsync()
					p.refreshAIProvidersAsync()
				}
			})

			p.renderModelSettingsFields(c, pal, snap, "tab")

			// Test & Save Buttons + Test Connectivity Result
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				testLabel := "测试连接"
				if snap.TestingSettings {
					testLabel = "测试中…"
				}
				testBtn := smallGhostButton(c, pal, "settings-test-btn", "bolt", testLabel)
				if !snap.TestingSettings && testBtn.Clicked() {
					p.testMeetingSettingsAsync()
				}

				saveLabel := "保存设置"
				if snap.SavingSettings {
					saveLabel = "保存中…"
				}
				saveBtn := primaryAccentButton(c, pal, "settings-save-btn", "check", saveLabel, snap.SavingSettings).Height(28)
				if !snap.SavingSettings && saveBtn.Clicked() {
					p.saveMeetingSettingsAsync()
				}

				if tr := snap.SettingsTestResult; tr != nil {
					if tr.OK {
						badgePill(c, pal, fmt.Sprintf("连接正常 · %s (%dms)", tr.Model, tr.LatencyMs), pal.EmeraldSoft, pal.Emerald)
					} else {
						badgePill(c, pal, "连接失败: "+tr.Error, pal.RedSoft, pal.Red)
					}
				}
			})
		})

	// 2. Local Voice / Voiceprint / Local TTS Plugins Card
	ui.Column(c.Key("meetings-settings-plugins-card")).
		FillWidth().
		Padding(16, 18).
		Gap(10).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Text(c, "本地语音、声纹分离与 TTS 插件").FontSize(13.5).Bold().TextColor(pal.Ink)
			p.renderQuickVoicePluginsSection(c, pal, snap, "tab")
			p.renderPluginToggleRow(c, pal, "tab-local-tts", "本地语音合成",
				"本地离线 TTS 语音播报与朗读引擎", snap.LocalTTSPlugin, false, func(enable bool) {
					p.togglePluginAsync("local-tts", enable)
				}, nil)
		})

	// 3. Speaker Profiles (Voiceprint Registry + Audio Enrollment) Card
	ui.Column(c.Key("meetings-settings-speakers-card")).
		FillWidth().
		Padding(16, 18).
		Gap(10).
		Radius(10).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
				ui.Text(c, fmt.Sprintf("声纹说话人档案 (%d)", len(snap.SpeakerProfiles))).FontSize(13.5).Bold().TextColor(pal.Ink)
				ui.Spacer(c)
				ui.Text(c, "支持上传人声样本录入、inline 重命名与清理").FontSize(11.5).TextColor(pal.Muted)
			})

			// Upload 3~15s audio sample to enroll speaker profile (1:1 MeetingModelConfigPopover.tsx:533-581)
			vpReady := strings.EqualFold(strings.TrimSpace(snap.VoiceprintPlugin.State), "ready")
			if !vpReady && p.client != nil {
				ui.Row(c.Key("speaker-vp-not-ready-hint")).
					FillWidth().
					Padding(8, 10).
					Gap(8).
					AlignItems(ui.Center).
					Radius(8).
					Background(pal.AmberSoft).
					Border(1, pal.Amber).
					Children(func() {
						ui.Text(c, "提示：声纹分离插件尚未就绪，开启后可在会议转写中自动识别发言人并一键「记住声纹」。").
							FontSize(11.5).TextColor(pal.Ink).Grow(1).MinWidth(0)
						enBtn := smallGhostButton(c, pal, "speaker-card-enable-vp", "mic", "立即启用声纹").Height(24).Padding(0, 8)
						if enBtn.Clicked() {
							p.togglePluginAsync("voiceprint", true)
						}
					})
			}
			ui.Row(c.Key("speaker-enroll-bar")).
				FillWidth().
				Padding(9, 12).
				Gap(8).
				AlignItems(ui.Center).
				Wrap().
				Radius(8).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Text(c, "录入新声纹：").FontSize(12).Bold().TextColor(pal.Ink).NoWrap()
					enrollIn := ui.TextInput(c.Key("speaker-enroll-name-input"), &p.enrollSpeakerName).
						Placeholder("输入发言人姓名（如 张三）…").
						FontSize(12).
						Height(28).
						Grow(1).
						MinWidth(150)
					enrollLbl := "上传声纹样本"
					if snap.EnrollingSpeaker {
						enrollLbl = "提取中…"
					}
					enrollDisabled := snap.EnrollingSpeaker || strings.TrimSpace(p.enrollSpeakerName) == ""
					enrollBtn := primaryAccentButton(c, pal, "speaker-enroll-upload-btn", "upload", enrollLbl, enrollDisabled).
						Height(28).
						Tooltip("上传 3~15 秒清晰人声 WAV/MP3/M4A 样本录入本地声纹库")
					if !enrollDisabled && (enrollBtn.Clicked() || enrollIn.Submitted()) {
						name := strings.TrimSpace(p.enrollSpeakerName)
						p.enrollSpeakerName = ""
						p.enrollSpeakerAudioAsync(name)
					}
				})

			if len(snap.SpeakerProfiles) == 0 {
				ui.Column(c).FillWidth().Padding(16, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "暂无已注册声纹档案。开启声纹插件并上传样本或在转写中标注发言人后会自动积累声纹。").
						FontSize(12).
						TextColor(pal.Muted)
				})
			} else {
				for _, prof := range snap.SpeakerProfiles {
					prof := prof
					p.renderSpeakerProfileRow(c, pal, prof)
				}
			}
		})
}

func (p *Page) renderModelSettingsFields(c *ui.Context, pal theme.Palette, snap pageSnapshot, prefix string) {
	// Model source chips
	ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Text(c, "模型来源：").FontSize(12).TextColor(pal.Muted).NoWrap()
		sources := []struct {
			id, label string
		}{
			{"global", "全局默认"},
			{"provider", "指定供应商"},
			{"custom", "自定义接口"},
		}
		for _, s := range sources {
			s := s
			chip := segmentedChip(c, pal, prefix+"-settings-src-"+s.id, s.label, p.settingsModelSource == s.id)
			if chip.Clicked() {
				p.settingsModelSource = s.id
				if s.id == "provider" && p.settingsProviderID == "" && len(snap.AIProviders) > 0 {
					p.settingsProviderID = snap.AIProviders[0].ID
					if p.settingsModel == "" && len(snap.AIProviders[0].Models) > 0 {
						p.settingsModel = snap.AIProviders[0].Models[0]
					}
				}
			}
		}
	})

	// Global source status summary
	if p.settingsModelSource == "global" {
		ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Children(func() {
			dotCol := pal.Subtle
			txt := "尚未配置默认 AI 供应商"
			if snap.Settings.GlobalConfigured || snap.Settings.GlobalModel != "" {
				dotCol = pal.Emerald
				gm := snap.Settings.GlobalModel
				if gm == "" {
					gm = "deepseek-chat"
				}
				if snap.Settings.GlobalProviderName != "" {
					txt = fmt.Sprintf("复用全局默认：%s / %s", snap.Settings.GlobalProviderName, gm)
				} else {
					txt = "复用全局默认：" + gm
				}
			}
			theme.StatusDot(c, dotCol, 7)
			ui.Text(c, txt).FontSize(12).TextColor(pal.Ink).Grow(1).MinWidth(0)
			if prefix == "modal" {
				tBtn := smallGhostButton(c, pal, prefix+"-inline-test", "bolt", "测试").Height(24).Padding(0, 8)
				if !snap.TestingSettings && tBtn.Clicked() {
					p.testMeetingSettingsAsync()
				}
			}
		})
	}

	// Provider Picker + Fetch Models (1:1 MeetingModelConfigPopover.tsx:300-364)
	var selectedProvider *api.AIProviderPublic
	if p.settingsModelSource == "provider" {
		if len(snap.AIProviders) > 0 {
			for i := range snap.AIProviders {
				if snap.AIProviders[i].ID == p.settingsProviderID {
					cp := snap.AIProviders[i]
					selectedProvider = &cp
					break
				}
			}
			if selectedProvider == nil {
				cp := snap.AIProviders[0]
				selectedProvider = &cp
			}
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "已启用供应商：").FontSize(11.5).TextColor(pal.Muted).NoWrap()
					for _, prov := range snap.AIProviders {
						prov := prov
						active := selectedProvider != nil && prov.ID == selectedProvider.ID
						chip := segmentedChip(c, pal, prefix+"-prov-"+prov.ID, providerOptionLabel(prov), active)
						if chip.Clicked() {
							p.settingsProviderID = prov.ID
							if len(prov.Models) > 0 {
								found := false
								for _, m := range prov.Models {
									if m == p.settingsModel {
										found = true
										break
									}
								}
								if !found {
									p.settingsModel = prov.Models[0]
								}
							}
						}
					}
				})

				// Available model quick chips + fetch models button
				if selectedProvider != nil {
					ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Wrap().Children(func() {
						fetchLbl := "拉取模型列表"
						if snap.FetchingModels {
							fetchLbl = "拉取中…"
						}
						fetchBtn := smallGhostButton(c, pal, prefix+"-fetch-models", "refresh", fetchLbl).Height(24).Padding(0, 8)
						if !snap.FetchingModels && fetchBtn.Clicked() {
							p.fetchProviderModelsAsync(selectedProvider.ID)
						}
						for idx, m := range selectedProvider.Models {
							m := m
							if idx >= 8 {
								break
							}
							mChip := segmentedChip(c, pal, fmt.Sprintf("%s-prov-model-%d", prefix, idx), m, p.settingsModel == m).Height(22)
							if mChip.Clicked() {
								p.settingsModel = m
							}
						}
					})
				}
			})
		}
	}

	// Model / BaseURL / APIKey / Owner inputs
	ui.Row(c).FillWidth().Gap(10).Wrap().Children(func() {
		if p.settingsModelSource == "provider" && len(snap.AIProviders) == 0 {
			ui.Column(c).Grow(1).MinWidth(180).Gap(4).Children(func() {
				ui.Text(c, "供应商 ID").FontSize(11).TextColor(pal.Muted)
				ui.TextInput(c.Key(prefix+"-settings-provider-id"), &p.settingsProviderID).
					Placeholder("例如 openai / deepseek").
					FontSize(12).
					Height(30).
					FillWidth()
			})
		}
		if p.settingsModelSource == "custom" {
			ui.Column(c).Grow(2).MinWidth(200).Gap(4).Children(func() {
				ui.Text(c, "自定义 Base URL").FontSize(11).TextColor(pal.Muted)
				ui.TextInput(c.Key(prefix+"-settings-base-url"), &p.settingsBaseURL).
					Placeholder("https://api.example.com/v1").
					FontSize(12).
					Height(30).
					FillWidth()
			})
			ui.Column(c).Grow(1).MinWidth(180).Gap(4).Children(func() {
				lbl := "API Key"
				if snap.Settings.APIKeySet && snap.Settings.APIKeyPreview != "" {
					lbl += "（已配置 " + snap.Settings.APIKeyPreview + "）"
				}
				ui.Text(c, lbl).FontSize(11).TextColor(pal.Muted)
				ui.TextInput(c.Key(prefix+"-settings-api-key"), &p.settingsAPIKey).
					Placeholder("留空保持现有密钥").
					Password().
					FontSize(12).
					Height(30).
					FillWidth()
			})
		}
		ui.Column(c).Grow(1).MinWidth(180).Gap(4).Children(func() {
			ui.Text(c, "指定模型名称").FontSize(11).TextColor(pal.Muted)
			ui.TextInput(c.Key(prefix+"-settings-model-name"), &p.settingsModel).
				Placeholder(snap.Settings.GlobalModel).
				FontSize(12).
				Height(30).
				FillWidth()
		})
		if prefix == "tab" {
			ui.Column(c).Grow(1).MinWidth(160).Gap(4).Children(func() {
				ui.Text(c, "本机说话人姓名（Owner）").FontSize(11).TextColor(pal.Muted)
				ui.TextInput(c.Key(prefix+"-settings-owner-name"), &p.settingsOwnerName).
					Placeholder("例如：陆微").
					FontSize(12).
					Height(30).
					FillWidth()
			})
		}
	})

	// Summary Style + Auto Summarize Toggle + 20s/30s/60s/手动 Quick Presets (1:1 MeetingModelConfigPopover.tsx:395-436)
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "纪要风格：").FontSize(12).TextColor(pal.Muted).NoWrap()
			styles := []struct {
				id, label string
			}{
				{"concise", "简洁汇报"},
				{"detailed", "详尽纪要"},
				{"technical", "技术评审"},
			}
			for _, st := range styles {
				st := st
				chip := segmentedChip(c, pal, prefix+"-settings-style-"+st.id, st.label, p.settingsSummaryStyle == st.id)
				if chip.Clicked() {
					p.settingsSummaryStyle = st.id
				}
			}
		})

		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Checkbox(c.Key(prefix+"-settings-auto-summarize"), &p.settingsAutoSummarize, "边转写边总结")
			for _, sec := range []int{20, 30, 60} {
				secStr := strconv.Itoa(sec)
				active := p.settingsAutoSummarize && strings.TrimSpace(p.settingsAutoInterval) == secStr
				chip := segmentedChip(c, pal, prefix+"-cadence-"+secStr, secStr+"s", active).Height(24)
				if chip.Clicked() {
					p.settingsAutoSummarize = true
					p.settingsAutoInterval = secStr
				}
			}
			manChip := segmentedChip(c, pal, prefix+"-cadence-manual", "手动", !p.settingsAutoSummarize).Height(24)
			if manChip.Clicked() {
				p.settingsAutoSummarize = false
			}
			if p.settingsAutoSummarize && prefix == "tab" {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "自定义(秒)").FontSize(11).TextColor(pal.Muted).NoWrap()
					ui.TextInput(c.Key(prefix+"-settings-auto-interval"), &p.settingsAutoInterval).
						Font("monospace").
						FontSize(12).
						Width(54).
						Height(26)
				})
			}
		})
	})
}

func (p *Page) renderQuickVoicePluginsSection(c *ui.Context, pal theme.Palette, snap pageSnapshot, prefix string) {
	lvDesc := "离线实时 ASR 与 VAD 引擎（无需上传云端）"
	if strings.TrimSpace(snap.LocalVoicePlugin.Device) != "" {
		lvDesc = "本地加速设备：" + snap.LocalVoicePlugin.Device + " · " + lvDesc
	}
	lvRunning := strings.EqualFold(snap.LocalVoicePlugin.State, "ready") || strings.EqualFold(snap.LocalVoicePlugin.State, "running")
	var restartFn func()
	if lvRunning {
		restartFn = func() { p.restartLocalVoicePluginAsync() }
	}

	p.renderPluginToggleRow(c, pal, prefix+"-local-voice", "本地语音识别",
		lvDesc, snap.LocalVoicePlugin, snap.RestartingVoice, func(enable bool) {
			p.togglePluginAsync("local-voice", enable)
		}, restartFn)

	vpDesc := "按人声停顿切句并自动区分多位发言人（Silero VAD · CAM++）"
	p.renderPluginToggleRow(c, pal, prefix+"-voiceprint", "声纹分离插件",
		vpDesc, snap.VoiceprintPlugin, false, func(enable bool) {
			p.togglePluginAsync("voiceprint", enable)
		}, nil)
}

func (p *Page) renderPluginToggleRow(
	c *ui.Context,
	pal theme.Palette,
	key, title, desc string,
	st api.AudioPluginStatus,
	busy bool,
	onToggle func(bool),
	onRestart func(),
) {
	stBg := pal.WellBg
	stFg := pal.Muted
	switch strings.ToLower(strings.TrimSpace(st.State)) {
	case "ready", "running":
		stBg = pal.EmeraldSoft
		stFg = pal.Emerald
	case "installing", "starting", "stopping":
		stBg = pal.AmberSoft
		stFg = pal.Amber
	case "error":
		stBg = pal.RedSoft
		stFg = pal.Red
	}

	ui.Row(c.Key("plugin-row-"+key)).
		FillWidth().
		Padding(10, 12).
		Gap(10).
		AlignItems(ui.Center).
		Radius(8).
		Background(pal.CardActive).
		Border(1, pal.Border).
		Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, title).FontSize(12.5).Bold().TextColor(pal.Ink)
					badgePill(c, pal, pluginStateLabel(st), stBg, stFg)
					if strings.TrimSpace(st.Model) != "" {
						badgePill(c, pal, st.Model, pal.WellBg, pal.Muted)
					}
					if st.SystemAudioSupported {
						badgePill(c, pal, "支持系统声环回", pal.BlueSoft, pal.Blue)
					}
					if st.ProfileCount > 0 {
						badgePill(c, pal, fmt.Sprintf("%d 声纹", st.ProfileCount), pal.VioletSoft, pal.Violet)
					}
				})
				ui.Text(c, desc).FontSize(11.5).TextColor(pal.Muted)
				if strings.TrimSpace(st.Error) != "" {
					ui.Text(c, "错误："+st.Error).FontSize(11).TextColor(pal.Red)
				}
			})

			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				if onRestart != nil {
					rLbl := "重启引擎"
					if busy {
						rLbl = "重启中…"
					}
					rBtn := smallGhostButton(c, pal, "plugin-restart-"+key, "refresh", rLbl).Disabled(busy)
					if !busy && rBtn.Clicked() {
						onRestart()
					}
				}
				actionLabel := "启用"
				if st.Enabled {
					actionLabel = "停用"
				}
				btn := smallGhostButton(c, pal, "plugin-toggle-"+key, "sliders", actionLabel+" "+title).Disabled(busy)
				if !busy && btn.Clicked() {
					onToggle(!st.Enabled)
				}
			})
		})
}

func (p *Page) renderSpeakerProfileRow(c *ui.Context, pal theme.Palette, prof api.SpeakerProfile) {
	renaming := p.renamingProfileID == prof.ID
	confirmingDel := p.confirmDeleteProfID == prof.ID

	ui.Row(c.Key("speaker-prof-"+prof.ID)).
		FillWidth().
		Padding(9, 12).
		Gap(10).
		AlignItems(ui.Center).
		Radius(8).
		Background(pal.CardActive).
		Border(1, pal.Border).
		Children(func() {
			theme.StatusDot(c, speakerToneColor(prof.Name, p.settingsOwnerName, pal), 8)

			if renaming {
				ui.TextInput(c.Key("speaker-rename-input-"+prof.ID), &p.renameProfileDraft).
					Placeholder("输入新说话人名称…").
					FontSize(12.5).
					Height(28).
					Grow(1).
					MinWidth(120)
				saveBtn := primaryAccentButton(c, pal, "speaker-rename-save-"+prof.ID, "check", "保存名称", strings.TrimSpace(p.renameProfileDraft) == "").Height(28)
				if strings.TrimSpace(p.renameProfileDraft) != "" && saveBtn.Clicked() {
					newName := strings.TrimSpace(p.renameProfileDraft)
					p.renamingProfileID = ""
					p.renameSpeakerProfileAsync(prof.ID, newName)
				}
				cancelBtn := smallGhostButton(c, pal, "speaker-rename-cancel-"+prof.ID, "", "取消").Height(28)
				if cancelBtn.Clicked() {
					p.renamingProfileID = ""
				}
				return
			}

			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, prof.Name).FontSize(13).Bold().TextColor(pal.Ink)
				meta := fmt.Sprintf("样本数 %d · 维度 %d", prof.SampleCount, prof.Dim)
				if prof.UpdatedAt != "" {
					meta += " · 更新于 " + prof.UpdatedAt
				}
				ui.Text(c, meta).FontSize(11).TextColor(pal.Muted)
			})

			if confirmingDel {
				okBtn := dangerButton(c, pal, "speaker-del-ok-"+prof.ID, "trash", "确认删除声纹", false).Height(26)
				if okBtn.Clicked() {
					p.confirmDeleteProfID = ""
					p.deleteSpeakerProfileAsync(prof.ID)
				}
				cancelBtn := smallGhostButton(c, pal, "speaker-del-cancel-"+prof.ID, "", "取消").Height(26)
				if cancelBtn.Clicked() {
					p.confirmDeleteProfID = ""
				}
			} else {
				renBtn := smallGhostButton(c, pal, "speaker-rename-btn-"+prof.ID, "edit", "重命名").Height(26)
				if renBtn.Clicked() {
					p.renamingProfileID = prof.ID
					p.renameProfileDraft = prof.Name
					p.confirmDeleteProfID = ""
				}
				delBtn := smallGhostButton(c, pal, "speaker-del-btn-"+prof.ID, "trash", "删除声纹").Height(26)
				if delBtn.Clicked() {
					p.confirmDeleteProfID = prof.ID
				}
			}
		})
}

func (p *Page) buildSettingsPayload() api.MeetingSettings {
	interval, err := strconv.Atoi(strings.TrimSpace(p.settingsAutoInterval))
	if err != nil || interval < 10 {
		interval = 30
	}
	return api.MeetingSettings{
		ModelSource:              p.settingsModelSource,
		ProviderID:               strings.TrimSpace(p.settingsProviderID),
		BaseURL:                  strings.TrimSpace(p.settingsBaseURL),
		APIKey:                   strings.TrimSpace(p.settingsAPIKey),
		Model:                    strings.TrimSpace(p.settingsModel),
		OwnerName:                strings.TrimSpace(p.settingsOwnerName),
		SummaryStyle:             p.settingsSummaryStyle,
		AutoSummarize:            p.settingsAutoSummarize,
		AutoSummarizeIntervalSec: interval,
	}
}

func (p *Page) fetchProviderModelsAsync(providerID string) {
	if p.client == nil || strings.TrimSpace(providerID) == "" {
		return
	}
	p.mu.Lock()
	if p.fetchingModels {
		p.mu.Unlock()
		return
	}
	p.fetchingModels = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		models, err := p.client.FetchAIProviderModels(ctx, map[string]any{"provider_id": providerID})
		p.mu.Lock()
		p.fetchingModels = false
		if err == nil {
			for i := range p.aiProviders {
				if p.aiProviders[i].ID == providerID {
					p.aiProviders[i].Models = models
					break
				}
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("拉取模型列表失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast(fmt.Sprintf("已拉取 %d 个模型", len(models)), state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) saveMeetingSettingsAsync() {
	if p.client == nil {
		return
	}
	payload := p.buildSettingsPayload()
	p.mu.Lock()
	p.savingSettings = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		saved, err := p.client.SaveMeetingSettings(ctx, payload)
		p.mu.Lock()
		p.savingSettings = false
		if err != nil {
			p.lastError = "保存会议设置失败：" + err.Error()
		} else {
			p.settings = saved
			p.pendingSyncSettings = true
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存设置失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("会议设置已保存", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) testMeetingSettingsAsync() {
	if p.client == nil {
		return
	}
	payload := p.buildSettingsPayload()
	p.mu.Lock()
	p.testingSettings = true
	p.settingsTestResult = nil
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := p.client.TestMeetingSettings(ctx, &payload)
		p.mu.Lock()
		p.testingSettings = false
		if err != nil {
			p.settingsTestResult = &api.MeetingSettingsTestResponse{OK: false, Error: err.Error()}
		} else {
			p.settingsTestResult = &res
		}
		p.mu.Unlock()
		p.invalidate()
	}()
}

func (p *Page) restartLocalVoicePluginAsync() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if p.restartingVoice {
		p.mu.Unlock()
		return
	}
	p.restartingVoice = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = p.client.SetLocalVoicePlugin(ctx, false)
		st, err := p.client.SetLocalVoicePlugin(ctx, true)
		p.mu.Lock()
		p.restartingVoice = false
		if err != nil {
			p.lastError = "重启本地语音引擎失败：" + err.Error()
		} else {
			p.localVoicePlugin = st
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("重启引擎失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已重启本地语音转写引擎", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) togglePluginAsync(kind string, enable bool) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var (
			st  api.AudioPluginStatus
			err error
		)
		switch kind {
		case "local-voice":
			st, err = p.client.SetLocalVoicePlugin(ctx, enable)
		case "voiceprint":
			st, err = p.client.SetVoiceprintPlugin(ctx, enable)
		case "local-tts":
			st, err = p.client.SetLocalTTSPlugin(ctx, enable)
		default:
			return
		}
		p.mu.Lock()
		if err != nil {
			p.lastError = "切换插件状态失败：" + err.Error()
		} else {
			switch kind {
			case "local-voice":
				p.localVoicePlugin = st
			case "voiceprint":
				p.voiceprintPlugin = st
			case "local-tts":
				p.localTTSPlugin = st
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("插件切换失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("插件状态已更新", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) enrollSpeakerAudioAsync(name string) {
	if p.client == nil || strings.TrimSpace(name) == "" {
		return
	}
	pickFn := p.pickSpeakerSampleFn
	if pickFn == nil {
		pickFn = defaultPickAudioFile
	}
	p.mu.Lock()
	if p.enrollingSpeaker {
		p.mu.Unlock()
		return
	}
	p.enrollingSpeaker = true
	p.mu.Unlock()
	p.invalidate()

	go func() {
		pf, err := pickFn()
		if err != nil || len(pf.Data) == 0 {
			p.mu.Lock()
			p.enrollingSpeaker = false
			p.mu.Unlock()
			if err != nil {
				p.pushToast("选择声纹样本失败："+err.Error(), state.ToastWarning)
			}
			p.invalidate()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		saved, err := p.client.EnrollSpeakerProfileFromAudio(ctx, name, pf.Name, pf.Data)
		p.mu.Lock()
		p.enrollingSpeaker = false
		if err != nil {
			p.lastError = "声纹样本录入失败：" + err.Error()
		} else {
			replaced := false
			for i := range p.speakerProfiles {
				if p.speakerProfiles[i].ID == saved.ID {
					p.speakerProfiles[i] = saved
					replaced = true
					break
				}
			}
			if !replaced {
				p.speakerProfiles = append([]api.SpeakerProfile{saved}, p.speakerProfiles...)
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("声纹录入失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已录入「"+saved.Name+"」的声纹样本", state.ToastSuccess)
			p.refreshSettingsAndPluginsAsync()
		}
		p.invalidate()
	}()
}

func (p *Page) renameSpeakerProfileAsync(id, name string) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, err := p.client.RenameSpeakerProfile(ctx, id, name)
		p.mu.Lock()
		if err != nil {
			p.lastError = "重命名声纹失败：" + err.Error()
		} else {
			for i := range p.speakerProfiles {
				if p.speakerProfiles[i].ID == id {
					p.speakerProfiles[i] = updated
					break
				}
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("重命名失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已重命名说话人声纹为「"+name+"」", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) deleteSpeakerProfileAsync(id string) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.client.DeleteSpeakerProfile(ctx, id); err != nil {
			p.mu.Lock()
			p.lastError = "删除声纹失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("删除声纹失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		p.mu.Lock()
		next := make([]api.SpeakerProfile, 0, len(p.speakerProfiles))
		for _, prof := range p.speakerProfiles {
			if prof.ID != id {
				next = append(next, prof)
			}
		}
		p.speakerProfiles = next
		p.mu.Unlock()
		p.pushToast("已删除说话人声纹档案", state.ToastInfo)
		p.invalidate()
	}()
}
