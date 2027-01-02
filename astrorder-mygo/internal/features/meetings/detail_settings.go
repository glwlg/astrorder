package meetings

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderSettingsTab(pal theme.Palette, snap pageSnapshot) {
	// 1. Meeting Summary Model & Preferences Card
	ui.Column().Key("meetings-settings-llm-card").
		Style(style.Width(style.Fill), style.Padding(16, 18), style.Gap(12), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Text("会议总结模型与自动化配置").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
				if snap.LoadingSettings || snap.LoadingProviders {
					theme.LiveSpinner(pal, 13)
				}
				ui.Spacer()
				if eff := strings.TrimSpace(snap.Settings.EffectiveModel); eff != "" {
					badgePill(pal, "当前生效: "+eff, pal.EmeraldSoft, pal.Emerald)
				}
				manageBtn := smallGhostButton(pal, "settings-manage-providers", "external-link", "管理 AI 供应商")
				manageBtn.OnClick(func() {
					if p.store != nil {
						p.store.OpenSettings(state.SettingsTabModels)
					}
				})
				refBtn := smallGhostButton(pal, "settings-refresh-btn", "refresh", "刷新配置")
				refBtn.OnClick(func() {
					p.refreshSettingsAndPluginsAsync()
					p.refreshAIProvidersAsync()
				})
			})

			p.renderModelSettingsFields(pal, snap, "tab")

			// Test & Save Buttons + Test Connectivity Result
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				testLabel := "测试连接"
				if snap.TestingSettings {
					testLabel = "测试中…"
				}
				testBtn := smallGhostButton(pal, "settings-test-btn", "bolt", testLabel).Disabled(snap.TestingSettings)
				testBtn.OnClick(func() {
					if !snap.TestingSettings {
						p.testMeetingSettingsAsync()
					}
				})

				saveLabel := "保存设置"
				if snap.SavingSettings {
					saveLabel = "保存中…"
				}
				saveBtn := primaryAccentButton(pal, "settings-save-btn", "check", saveLabel, snap.SavingSettings).Style(style.Height(28))
				saveBtn.OnClick(func() {
					if !snap.SavingSettings {
						p.saveMeetingSettingsAsync()
					}
				})

				if tr := snap.SettingsTestResult; tr != nil {
					if tr.OK {
						badgePill(pal, fmt.Sprintf("连接正常 · %s (%dms)", tr.Model, tr.LatencyMs), pal.EmeraldSoft, pal.Emerald)
					} else {
						badgePill(pal, "连接失败: "+tr.Error, pal.RedSoft, pal.Red)
					}
				}
			})
		})

	// 2. Local Voice / Voiceprint / Local TTS Plugins Card
	ui.Column().Key("meetings-settings-plugins-card").
		Style(style.Width(style.Fill), style.Padding(16, 18), style.Gap(10), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			ui.Text("本地语音、声纹分离与 TTS 插件").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
			p.renderQuickVoicePluginsSection(pal, snap, "tab")
			p.renderPluginToggleRow(pal, "tab-local-tts", "本地语音合成",
				"本地离线 TTS 语音播报与朗读引擎", snap.LocalTTSPlugin, false, func(enable bool) {
					p.togglePluginAsync("local-tts", enable)
				}, nil)
		})

	// 3. Speaker Profiles (Voiceprint Registry + Audio Enrollment) Card
	ui.Column().Key("meetings-settings-speakers-card").
		Style(style.Width(style.Fill), style.Padding(16, 18), style.Gap(10), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Textf("声纹说话人档案 (%d)", len(snap.SpeakerProfiles)).Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
				ui.Spacer()
				ui.Text("支持上传人声样本录入、inline 重命名与清理").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
			})

			// Upload 3~15s audio sample to enroll speaker profile (1:1 MeetingModelConfigPopover.tsx:533-581)
			vpReady := strings.EqualFold(strings.TrimSpace(snap.VoiceprintPlugin.State), "ready")
			if !vpReady && p.client != nil {
				ui.Row().Key("speaker-vp-not-ready-hint").
					Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.AmberSoft), style.BorderWidth(1), style.BorderColor(pal.Amber)).
					Children(func() {
						ui.Text("提示：声纹分离插件尚未就绪，开启后可在会议转写中自动识别发言人并一键「记住声纹」。").
							Style(style.FontSize(11.5), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
						enBtn := smallGhostButton(pal, "speaker-card-enable-vp", "mic", "立即启用声纹").Style(style.Height(24), style.Padding(0, 8))
						enBtn.OnClick(func() {
							p.togglePluginAsync("voiceprint", true)
						})
					})
			}
			ui.Row().Key("speaker-enroll-bar").
				Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
				Children(func() {
					ui.Text("录入新声纹：").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.NoWrap(true))
					submitEnroll := func() {
						if snap.EnrollingSpeaker {
							return
						}
						name := strings.TrimSpace(p.enrollSpeakerNameSig.Peek())
						if name == "" {
							return
						}
						p.enrollSpeakerNameSig.Set("")
						p.enrollSpeakerAudioAsync(name)
					}
					ui.TextInput(p.enrollSpeakerNameSig).
						Placeholder("输入发言人姓名（如 张三）…").
						OnSubmit(submitEnroll).
						Key("speaker-enroll-name-input").
						Style(style.FontSize(12), style.Height(28), style.Grow(1), style.MinWidth(150))
					enrollLbl := "上传声纹样本"
					if snap.EnrollingSpeaker {
						enrollLbl = "提取中…"
					}
					enrollBtn := primaryAccentButtonReactive(pal, "speaker-enroll-upload-btn", "upload", enrollLbl, func() bool {
						return snap.EnrollingSpeaker || strings.TrimSpace(p.enrollSpeakerNameSig.Get()) == ""
					}).
						Style(style.Height(28)).
						Tooltip("上传 3~15 秒清晰人声 WAV/MP3/M4A 样本录入本地声纹库")
					enrollBtn.OnClick(submitEnroll)
				})

			if len(snap.SpeakerProfiles) == 0 {
				ui.Column().Style(style.Width(style.Fill), style.Padding(16, 8), style.Align(style.Center)).Children(func() {
					ui.Text("暂无已注册声纹档案。开启声纹插件并上传样本或在转写中标注发言人后会自动积累声纹。").
						Style(style.FontSize(12), style.TextColor(pal.Muted))
				})
			} else {
				for _, prof := range snap.SpeakerProfiles {
					prof := prof
					p.renderSpeakerProfileRow(pal, prof)
				}
			}
		})
}

func (p *Page) renderModelSettingsFields(pal theme.Palette, snap pageSnapshot, prefix string) {
	// Model source chips
	ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
		ui.Text("模型来源：").Style(style.FontSize(12), style.TextColor(pal.Muted), style.NoWrap(true))
		sources := []struct {
			id, label string
		}{
			{"global", "全局默认"},
			{"provider", "指定供应商"},
			{"custom", "自定义接口"},
		}
		for _, src := range sources {
			src := src
			chip := segmentedChip(pal, prefix+"-settings-src-"+src.id, src.label, p.settingsModelSource == src.id)
			chip.OnClick(func() {
				p.settingsModelSource = src.id
				if src.id == "provider" && p.settingsProviderIDSig.Peek() == "" && len(snap.AIProviders) > 0 {
					p.settingsProviderIDSig.Set(snap.AIProviders[0].ID)
					if p.settingsModelSig.Peek() == "" && len(snap.AIProviders[0].Models) > 0 {
						p.settingsModelSig.Set(snap.AIProviders[0].Models[0])
					}
				}
				p.bump()
			})
		}
	})

	// Global source status summary
	if p.settingsModelSource == "global" {
		ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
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
			theme.StatusDot(dotCol, 7)
			ui.Text(txt).Style(style.FontSize(12), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
			if prefix == "modal" {
				tBtn := smallGhostButton(pal, prefix+"-inline-test", "bolt", "测试").Style(style.Height(24), style.Padding(0, 8)).Disabled(snap.TestingSettings)
				tBtn.OnClick(func() {
					if !snap.TestingSettings {
						p.testMeetingSettingsAsync()
					}
				})
			}
		})
	}

	// Provider Picker + Fetch Models (1:1 MeetingModelConfigPopover.tsx:300-364)
	var selectedProvider *api.AIProviderPublic
	if p.settingsModelSource == "provider" {
		if len(snap.AIProviders) > 0 {
			curProvID := p.settingsProviderIDSig.Peek()
			for i := range snap.AIProviders {
				if snap.AIProviders[i].ID == curProvID {
					cp := snap.AIProviders[i]
					selectedProvider = &cp
					break
				}
			}
			if selectedProvider == nil {
				cp := snap.AIProviders[0]
				selectedProvider = &cp
			}
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("已启用供应商：").Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.NoWrap(true))
					for _, prov := range snap.AIProviders {
						prov := prov
						active := selectedProvider != nil && prov.ID == selectedProvider.ID
						chip := segmentedChip(pal, prefix+"-prov-"+prov.ID, providerOptionLabel(prov), active)
						chip.OnClick(func() {
							p.settingsProviderIDSig.Set(prov.ID)
							if len(prov.Models) > 0 {
								curModel := p.settingsModelSig.Peek()
								found := false
								for _, m := range prov.Models {
									if m == curModel {
										found = true
										break
									}
								}
								if !found {
									p.settingsModelSig.Set(prov.Models[0])
								}
							}
							p.bump()
						})
					}
				})

				// Available model quick chips + fetch models button
				if selectedProvider != nil {
					provID := selectedProvider.ID
					ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Align(style.Center), style.Wrap(true)).Children(func() {
						fetchLbl := "拉取模型列表"
						if snap.FetchingModels {
							fetchLbl = "拉取中…"
						}
						fetchBtn := smallGhostButton(pal, prefix+"-fetch-models", "refresh", fetchLbl).Style(style.Height(24), style.Padding(0, 8)).Disabled(snap.FetchingModels)
						fetchBtn.OnClick(func() {
							if !snap.FetchingModels {
								p.fetchProviderModelsAsync(provID)
							}
						})
						for idx, m := range selectedProvider.Models {
							m := m
							if idx >= 8 {
								break
							}
							mChip := segmentedChipReactive(pal, fmt.Sprintf("%s-prov-model-%d", prefix, idx), m, func() bool {
								return p.settingsModelSig.Get() == m
							}).Style(style.Height(22))
							mChip.OnClick(func() {
								p.settingsModelSig.Set(m)
							})
						}
					})
				}
			})
		}
	}

	// Model / BaseURL / APIKey / Owner inputs
	ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Wrap(true)).Children(func() {
		if p.settingsModelSource == "provider" && len(snap.AIProviders) == 0 {
			ui.Column().Style(style.Grow(1), style.MinWidth(180), style.Gap(4)).Children(func() {
				ui.Text("供应商 ID").Style(style.FontSize(11), style.TextColor(pal.Muted))
				ui.TextInput(p.settingsProviderIDSig).
					Placeholder("例如 openai / deepseek").
					Key(prefix+"-settings-provider-id").
					Style(style.FontSize(12), style.Height(30), style.Width(style.Fill))
			})
		}
		if p.settingsModelSource == "custom" {
			ui.Column().Style(style.Grow(2), style.MinWidth(200), style.Gap(4)).Children(func() {
				ui.Text("自定义 Base URL").Style(style.FontSize(11), style.TextColor(pal.Muted))
				ui.TextInput(p.settingsBaseURLSig).
					Placeholder("https://api.example.com/v1").
					Key(prefix+"-settings-base-url").
					Style(style.FontSize(12), style.Height(30), style.Width(style.Fill))
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(180), style.Gap(4)).Children(func() {
				lbl := "API Key"
				if snap.Settings.APIKeySet && snap.Settings.APIKeyPreview != "" {
					lbl += "（已配置 " + snap.Settings.APIKeyPreview + "）"
				}
				ui.Text(lbl).Style(style.FontSize(11), style.TextColor(pal.Muted))
				ui.TextInput(p.settingsAPIKeySig).
					Placeholder("留空保持现有密钥").
					Password(true).
					Key(prefix+"-settings-api-key").
					Style(style.FontSize(12), style.Height(30), style.Width(style.Fill))
			})
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(180), style.Gap(4)).Children(func() {
			ui.Text("指定模型名称").Style(style.FontSize(11), style.TextColor(pal.Muted))
			ui.TextInput(p.settingsModelSig).
				Placeholder(snap.Settings.GlobalModel).
				Key(prefix+"-settings-model-name").
				Style(style.FontSize(12), style.Height(30), style.Width(style.Fill))
		})
		if prefix == "tab" {
			ui.Column().Style(style.Grow(1), style.MinWidth(160), style.Gap(4)).Children(func() {
				ui.Text("本机说话人姓名（Owner）").Style(style.FontSize(11), style.TextColor(pal.Muted))
				ui.TextInput(p.settingsOwnerNameSig).
					Placeholder("例如：陆微").
					Key(prefix+"-settings-owner-name").
					Style(style.FontSize(12), style.Height(30), style.Width(style.Fill))
			})
		}
	})

	// Summary Style + Auto Summarize Toggle + 20s/30s/60s/手动 Quick Presets (1:1 MeetingModelConfigPopover.tsx:395-436)
	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Text("纪要风格：").Style(style.FontSize(12), style.TextColor(pal.Muted), style.NoWrap(true))
			styles := []struct {
				id, label string
			}{
				{"concise", "简洁汇报"},
				{"detailed", "详尽纪要"},
				{"technical", "技术评审"},
			}
			for _, st := range styles {
				st := st
				chip := segmentedChip(pal, prefix+"-settings-style-"+st.id, st.label, p.settingsSummaryStyle == st.id)
				chip.OnClick(func() {
					p.settingsSummaryStyle = st.id
					p.bump()
				})
			}
		})

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Checkbox(p.settingsAutoSummarizeSig, "边转写边总结").Key(prefix + "-settings-auto-summarize")
			for _, sec := range []int{20, 30, 60} {
				secStr := strconv.Itoa(sec)
				chip := segmentedChipReactive(pal, prefix+"-cadence-"+secStr, secStr+"s", func() bool {
					return p.settingsAutoSummarizeSig.Get() && strings.TrimSpace(p.settingsAutoIntervalSig.Get()) == secStr
				}).Style(style.Height(24))
				chip.OnClick(func() {
					p.settingsAutoSummarizeSig.Set(true)
					p.settingsAutoIntervalSig.Set(secStr)
				})
			}
			manChip := segmentedChipReactive(pal, prefix+"-cadence-manual", "手动", func() bool {
				return !p.settingsAutoSummarizeSig.Get()
			}).Style(style.Height(24))
			manChip.OnClick(func() {
				p.settingsAutoSummarizeSig.Set(false)
			})
			if prefix == "tab" {
				ui.Show(func() bool { return p.settingsAutoSummarizeSig.Get() }, func() {
					ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
						ui.Text("自定义(秒)").Style(style.FontSize(11), style.TextColor(pal.Muted), style.NoWrap(true))
						ui.TextInput(p.settingsAutoIntervalSig).
							Key(prefix+"-settings-auto-interval").
							Style(style.Font("monospace"), style.FontSize(12), style.Width(54), style.Height(26))
					})
				})
			}
		})
	})
}

func (p *Page) renderQuickVoicePluginsSection(pal theme.Palette, snap pageSnapshot, prefix string) {
	lvDesc := "离线实时 ASR 与 VAD 引擎（无需上传云端）"
	if strings.TrimSpace(snap.LocalVoicePlugin.Device) != "" {
		lvDesc = "本地加速设备：" + snap.LocalVoicePlugin.Device + " · " + lvDesc
	}
	lvRunning := strings.EqualFold(snap.LocalVoicePlugin.State, "ready") || strings.EqualFold(snap.LocalVoicePlugin.State, "running")
	var restartFn func()
	if lvRunning {
		restartFn = func() { p.restartLocalVoicePluginAsync() }
	}

	p.renderPluginToggleRow(pal, prefix+"-local-voice", "本地语音识别",
		lvDesc, snap.LocalVoicePlugin, snap.RestartingVoice, func(enable bool) {
			p.togglePluginAsync("local-voice", enable)
		}, restartFn)

	vpDesc := "按人声停顿切句并自动区分多位发言人（Silero VAD · CAM++）"
	p.renderPluginToggleRow(pal, prefix+"-voiceprint", "声纹分离插件",
		vpDesc, snap.VoiceprintPlugin, false, func(enable bool) {
			p.togglePluginAsync("voiceprint", enable)
		}, nil)
}

func (p *Page) renderPluginToggleRow(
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

	ui.Row().Key("plugin-row-"+key).
		Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(10), style.Align(style.Center), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
					badgePill(pal, pluginStateLabel(st), stBg, stFg)
					if strings.TrimSpace(st.Model) != "" {
						badgePill(pal, st.Model, pal.WellBg, pal.Muted)
					}
					if st.SystemAudioSupported {
						badgePill(pal, "支持系统声环回", pal.BlueSoft, pal.Blue)
					}
					if st.ProfileCount > 0 {
						badgePill(pal, fmt.Sprintf("%d 声纹", st.ProfileCount), pal.VioletSoft, pal.Violet)
					}
				})
				ui.Text(desc).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
				if strings.TrimSpace(st.Error) != "" {
					ui.Text("错误："+st.Error).Style(style.FontSize(11), style.TextColor(pal.Red))
				}
			})

			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if onRestart != nil {
					rLbl := "重启引擎"
					if busy {
						rLbl = "重启中…"
					}
					rBtn := smallGhostButton(pal, "plugin-restart-"+key, "refresh", rLbl).Disabled(busy)
					rBtn.OnClick(func() {
						if !busy {
							onRestart()
						}
					})
				}
				actionLabel := "启用"
				if st.Enabled {
					actionLabel = "停用"
				}
				nextEnable := !st.Enabled
				btn := smallGhostButton(pal, "plugin-toggle-"+key, "sliders", actionLabel+" "+title).Disabled(busy)
				btn.OnClick(func() {
					if !busy {
						onToggle(nextEnable)
					}
				})
			})
		})
}

func (p *Page) renderSpeakerProfileRow(pal theme.Palette, prof api.SpeakerProfile) {
	renaming := p.renamingProfileID == prof.ID
	confirmingDel := p.confirmDeleteProfID == prof.ID

	ui.Row().Key("speaker-prof-"+prof.ID).
		Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(10), style.Align(style.Center), style.Radius(8), style.Background(pal.CardActive), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			theme.StatusDot(speakerToneColor(prof.Name, p.settingsOwnerNameSig.Peek(), pal), 8)

			if renaming {
				submitRename := func() {
					newName := strings.TrimSpace(p.renameProfileDraftSig.Peek())
					if newName == "" {
						return
					}
					p.renamingProfileID = ""
					p.bump()
					p.renameSpeakerProfileAsync(prof.ID, newName)
				}
				ui.TextInput(p.renameProfileDraftSig).
					Placeholder("输入新说话人名称…").
					OnSubmit(submitRename).
					Key("speaker-rename-input-"+prof.ID).
					Style(style.FontSize(12.5), style.Height(28), style.Grow(1), style.MinWidth(120))
				saveBtn := primaryAccentButtonReactive(pal, "speaker-rename-save-"+prof.ID, "check", "保存名称", func() bool {
					return strings.TrimSpace(p.renameProfileDraftSig.Get()) == ""
				}).Style(style.Height(28))
				saveBtn.OnClick(submitRename)
				cancelBtn := smallGhostButton(pal, "speaker-rename-cancel-"+prof.ID, "", "取消").Style(style.Height(28))
				cancelBtn.OnClick(func() {
					p.renamingProfileID = ""
					p.bump()
				})
				return
			}

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(prof.Name).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
				meta := fmt.Sprintf("样本数 %d · 维度 %d", prof.SampleCount, prof.Dim)
				if prof.UpdatedAt != "" {
					meta += " · 更新于 " + prof.UpdatedAt
				}
				ui.Text(meta).Style(style.FontSize(11), style.TextColor(pal.Muted))
			})

			if confirmingDel {
				okBtn := dangerButton(pal, "speaker-del-ok-"+prof.ID, "trash", "确认删除声纹", false).Style(style.Height(26))
				okBtn.OnClick(func() {
					p.confirmDeleteProfID = ""
					p.bump()
					p.deleteSpeakerProfileAsync(prof.ID)
				})
				cancelBtn := smallGhostButton(pal, "speaker-del-cancel-"+prof.ID, "", "取消").Style(style.Height(26))
				cancelBtn.OnClick(func() {
					p.confirmDeleteProfID = ""
					p.bump()
				})
			} else {
				renBtn := smallGhostButton(pal, "speaker-rename-btn-"+prof.ID, "edit", "重命名").Style(style.Height(26))
				renBtn.OnClick(func() {
					p.renamingProfileID = prof.ID
					p.renameProfileDraftSig.Set(prof.Name)
					p.confirmDeleteProfID = ""
					p.bump()
				})
				delBtn := smallGhostButton(pal, "speaker-del-btn-"+prof.ID, "trash", "删除声纹").Style(style.Height(26))
				delBtn.OnClick(func() {
					p.confirmDeleteProfID = prof.ID
					p.bump()
				})
			}
		})
}

func (p *Page) buildSettingsPayload() api.MeetingSettings {
	p.initFormSignals()
	interval, err := strconv.Atoi(strings.TrimSpace(p.settingsAutoIntervalSig.Peek()))
	if err != nil || interval < 10 {
		interval = 30
	}
	return api.MeetingSettings{
		ModelSource:              p.settingsModelSource,
		ProviderID:               strings.TrimSpace(p.settingsProviderIDSig.Peek()),
		BaseURL:                  strings.TrimSpace(p.settingsBaseURLSig.Peek()),
		APIKey:                   strings.TrimSpace(p.settingsAPIKeySig.Peek()),
		Model:                    strings.TrimSpace(p.settingsModelSig.Peek()),
		OwnerName:                strings.TrimSpace(p.settingsOwnerNameSig.Peek()),
		SummaryStyle:             p.settingsSummaryStyle,
		AutoSummarize:            p.settingsAutoSummarizeSig.Peek(),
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
