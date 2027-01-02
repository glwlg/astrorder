package noosphere

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderCodexTab(pal theme.Palette, snap pageSnapshot) {
	if p.codexSection == "" || p.codexSection == "split" {
		p.codexSection = "all"
	}

	mounts := snap.mounts
	if len(mounts) == 0 {
		mounts = snap.overview.Mounts
	}

	searchSig := p.textSigInit(sigCodexSearch, p.codexSearch)

	braunEditorialScroll(pal, "codex-scroll", 1160, func() {
		// 1. Editorial Header + Segmented View Mode + Search
		ui.Row().Key("codex-header").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(240), s.Gap(3)).Children(func() {
				ui.Text("CODEX & CHRONICLE · 准则与档案").Style(s.Font("monospace"), s.FontSize(10), s.FontWeight(700), s.TextColor(nooGold(pal)), s.SingleLine(true))
				ui.Text("准则与记忆库").Style(s.FontSize(19), s.FontWeight(720), s.TextColor(pal.Ink), s.SingleLine(true))
				ui.Text("管理不可逾越的红线、权衡准则、记忆时间轴、经验库 (L2) 与工具挂载").Style(s.FontSize(12), s.TextColor(pal.Muted))
			})

			braunSegmentedTabs(pal, "codex-view", []segTabItem{
				{ID: "all", Label: "全部"},
				{ID: "core", Label: "核心准则", Count: len(snap.overview.Principles)},
				{ID: "knowledge", Label: "记忆与知识", Count: len(snap.overview.Memories) + len(snap.knowledge)},
				{ID: "mounts", Label: "工具挂载", Count: len(mounts)},
			}, p.codexSection, func(next string) {
				p.codexSection = next
				p.bump()
			})

			ui.Box().Style(s.Width(220), s.NoShrink(true)).Children(func() {
				braunInput(pal, "codex-search", searchSig, "搜索准则、记忆、经验或工具…").OnChange(func() {
					p.codexSearch = searchSig.Peek()
				})
			})
		})

		// 2. Personal Profile Banner (in all & core)
		if p.codexSection == "all" || p.codexSection == "core" {
			p.renderCodexIdentityBanner(pal, snap)
		}

		// 3. Body Layouts — wrapped in ui.Dynamic tracking searchSig so live filtering never steals input focus
		ui.Dynamic(func() {
			q := strings.ToLower(strings.TrimSpace(searchSig.Get()))
			switch p.codexSection {
			case "core":
				p.renderCodexPrinciplesCard(pal, snap, q)
				p.renderCodexArchiveCard(pal, snap)
			case "knowledge":
				ui.Row().Key("codex-kn-grid").Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Start)).Children(func() {
					ui.Column().Style(s.Grow(52), s.Basis(0), s.MinWidth(360)).Children(func() {
						p.renderCodexMemoriesCard(pal, snap, q)
					})
					ui.Column().Style(s.Grow(48), s.Basis(0), s.MinWidth(340)).Children(func() {
						p.renderCodexKnowledgeCard(pal, snap, q)
					})
				})
			case "mounts":
				p.renderCodexMountsCard(pal, snap, mounts, q)
			default:
				// "全部": Clean 2-col architectural split (Principles + Archive on left; Memories + L2 Knowledge + Tool Mounts on right)
				ui.Row().Key("codex-all-grid").Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Start)).Children(func() {
					ui.Column().Style(s.Grow(52), s.Basis(0), s.MinWidth(380), s.Gap(14)).Children(func() {
						p.renderCodexPrinciplesCard(pal, snap, q)
						p.renderCodexKnowledgeCard(pal, snap, q)
					})
					ui.Column().Style(s.Grow(48), s.Basis(0), s.MinWidth(340), s.Gap(14)).Children(func() {
						p.renderCodexMemoriesCard(pal, snap, q)
						p.renderCodexMountsCard(pal, snap, mounts, q)
						p.renderCodexArchiveCard(pal, snap)
					})
				})
			}
		})
	})
}

func (p *Page) renderCodexIdentityBanner(pal theme.Palette, snap pageSnapshot) {
	id := snap.overview.Identity
	name := firstNonEmpty(id.OwnerName, id.Name, "识海主理人")
	tagline := firstNonEmpty(id.Tagline, id.Role, "尚未填写个人定位与座右铭")

	braunCard(pal, "codex-identity-banner", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
			braunNoosphereCrest(pal, 30)
			ui.Column().Style(s.Grow(1), s.MinWidth(200), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.Text("个人画像 · "+name).Style(s.FontSize(14.5), s.FontWeight(700), s.TextColor(pal.Ink))
					if id.VoiceStyle != "" {
						braunBadge("语态："+truncateRunes(id.VoiceStyle, 18), nooGold(pal), nooGoldSoft(pal))
					}
				})
				ui.Text(tagline).Style(s.FontSize(12), s.TextColor(pal.Muted))
			})

			capLbl := "预览上下文"
			if p.showCapsulePreview {
				capLbl = "收起预览"
			}
			braunBtn(pal, "codex-preview-capsule", "eye", capLbl, toneNeutral, 28).OnClick(func() {
				p.showCapsulePreview = !p.showCapsulePreview
				if p.showCapsulePreview && snap.capsulePreview == nil {
					p.loadCapsulePreview(snap.activeRealmID)
				}
				p.bump()
			})
			braunBtn(pal, "codex-edit-identity", "edit", "编辑画像", toneNeutral, 28).OnClick(func() {
				p.editingIdentity = !p.editingIdentity
				if p.editingIdentity {
					p.idNameBuf = id.Name
					p.idOwnerBuf = id.OwnerName
					p.idRoleBuf = id.Role
					p.idTaglineBuf = id.Tagline
					p.idBioBuf = id.Bio
					p.idVoiceBuf = id.VoiceStyle
					p.setTextVal(sigIDName, id.Name)
					p.setTextVal(sigIDOwner, id.OwnerName)
					p.setTextVal(sigIDRole, id.Role)
					p.setTextVal(sigIDTagline, id.Tagline)
					p.setTextVal(sigIDBio, id.Bio)
					p.setTextVal(sigIDVoice, id.VoiceStyle)
				}
				p.bump()
			})
		})

		if len(id.CoreValues) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
				for i, v := range id.CoreValues {
					if i >= 6 {
						break
					}
					braunBadge(v, pal.Emerald, pal.EmeraldSoft)
				}
			})
		}

		if p.editingIdentity {
			braunSubCard(pal, "codex-id-editor", func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
						ui.Text("称呼").Style(s.FontSize(11), s.TextColor(pal.Subtle))
						braunInput(pal, "codex-id-owner", p.textSig(sigIDOwner), "你的称呼")
					})
					ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
						ui.Text("表达风格").Style(s.FontSize(11), s.TextColor(pal.Subtle))
						braunInput(pal, "codex-id-voice", p.textSig(sigIDVoice), "如：简洁直给、结论先行")
					})
				})
				braunInput(pal, "codex-id-tagline", p.textSig(sigIDTagline), "一句座右铭或长期主线…")
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					braunBtn(pal, "codex-id-cancel", "", "取消", toneNeutral, 26).OnClick(func() {
						p.editingIdentity = false
						p.bump()
					})
					braunBtn(pal, "codex-id-save", "check", "保存画像", tonePrimary, 26).OnClick(func() {
						updated := id
						updated.OwnerName = strings.TrimSpace(p.textVal(sigIDOwner))
						updated.VoiceStyle = strings.TrimSpace(p.textVal(sigIDVoice))
						updated.Tagline = strings.TrimSpace(p.textVal(sigIDTagline))
						p.saveIdentity(updated)
						p.editingIdentity = false
						p.bump()
					})
				})
			})
		}

		if p.showCapsulePreview {
			braunSubCard(pal, "codex-capsule-preview", func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text("认知胶囊上下文预览").Style(s.FontSize(12), s.FontWeight(650), s.TextColor(nooGold(pal)), s.Grow(1))
					if snap.capsulePreview != nil {
						braunMonoBadge(fmt.Sprintf("%d 字符 · %d 原则 · %d 记忆", snap.capsulePreview.CharCount, snap.capsulePreview.PrincipleCount, snap.capsulePreview.MemoryCount), pal.Muted, pal.WellBg)
						braunBtn(pal, "codex-copy-capsule", "copy", "复制上下文", toneGhost, 24).OnClick(func() {
							copyWithToast(p.store, snap.capsulePreview.Text, "认知胶囊上下文")
						})
					}
				})
				if snap.capsulePreview == nil {
					ui.Text("正在装配当前领域的识海上下文胶囊…").Style(s.FontSize(12), s.TextColor(pal.Subtle))
				} else {
					ui.Text(truncateRunes(snap.capsulePreview.Text, 500)).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Ink), s.LineHeight(1.45))
				}
			})
		}
	})
}

func (p *Page) renderCodexPrinciplesCard(pal theme.Palette, snap pageSnapshot, q string) {
	cats := []struct{ id, label string }{
		{"all", "全部"},
		{"redline", "红线"},
		{"heuristic", "启发式"},
		{"boundary", "边界"},
		{"voice", "语态"},
		{"value", "价值观"},
	}

	filtered := make([]api.NoospherePrinciple, 0, len(snap.overview.Principles))
	for _, pr := range snap.overview.Principles {
		if p.codexPrCatFilter != "" && p.codexPrCatFilter != "all" && !strings.EqualFold(pr.Category, p.codexPrCatFilter) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(pr.Title + " " + pr.Statement + " " + pr.Rationale + " " + pr.Category)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, pr)
	}

	braunCard(pal, "codex-principles-card", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text("核心准则").Style(s.FontSize(15), s.FontWeight(700), s.TextColor(pal.Ink))
					braunMonoBadge(fmt.Sprintf("%d 条", len(filtered)), nooGold(pal), nooGoldSoft(pal))
				})
				ui.Text("所有推演、代写与预审都会自动检视你的红线与启发式原则").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
			})
			addLbl := "新建准则"
			if p.showAddPrinciple {
				addLbl = "收起表单"
			}
			braunBtn(pal, "codex-add-pr-toggle", "plus", addLbl, tonePrimary, 28).OnClick(func() {
				p.showAddPrinciple = !p.showAddPrinciple
				if !p.showAddPrinciple {
					p.editPrincipleID = ""
					p.editPrincipleOrig = nil
					p.prScopeUniversal = false
				} else {
					p.editPrincipleID = ""
					p.editPrincipleOrig = nil
					p.prScopeUniversal = (snap.activeRealmID == "")
				}
				p.bump()
			})
		})

		// Exact 5 category filter pills: 全部 / 红线 / 启发式 / 边界 / 语态 / 价值观
		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true)).Children(func() {
			for _, cat := range cats {
				cat := cat
				braunFilterPill(pal, "codex-pr-cat-"+cat.id, cat.label, p.codexPrCatFilter == cat.id).OnClick(func() {
					p.codexPrCatFilter = cat.id
					p.bump()
				})
			}
		})

		// Inline Add / Edit Principle Form
		if p.showAddPrinciple {
			braunSubCard(pal, "codex-pr-form", func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true), s.Align(s.Center)).Children(func() {
					for _, cat := range cats[1:] {
						cat := cat
						braunFilterPill(pal, "codex-pr-form-cat-"+cat.id, cat.label, p.prCategoryBuf == cat.id).OnClick(func() {
							p.prCategoryBuf = cat.id
							p.bump()
						})
					}
					ui.Box().Style(s.Grow(1))
					braunFilterPill(pal, "codex-pr-scope-universal", "全域通用", p.prScopeUniversal).OnClick(func() {
						p.prScopeUniversal = true
						p.bump()
					})
					if snap.activeRealmID != "" || (p.editPrincipleOrig != nil && p.editPrincipleOrig.RealmID != "") {
						realmScopeID := snap.activeRealmID
						if p.editPrincipleOrig != nil && p.editPrincipleOrig.RealmID != "" {
							realmScopeID = p.editPrincipleOrig.RealmID
						}
						braunFilterPill(pal, "codex-pr-scope-realm", realmDisplayName(snap.overview.Realms, realmScopeID), !p.prScopeUniversal).OnClick(func() {
							p.prScopeUniversal = false
							p.bump()
						})
					}
				})
				braunInput(pal, "codex-pr-title", p.textSig(sigPrTitle), "准则标题（如：任何对外报价须经书面确认）")
				braunTextArea(pal, "codex-pr-stmt", p.textSig(sigPrStatement), "清晰陈述这条准则的触发条件与要求…", 58)
				braunInput(pal, "codex-pr-rat", p.textSig(sigPrRationale), "背后的原因或踩坑教训（可选）")
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
					braunBtn(pal, "codex-pr-cancel", "", "取消", toneNeutral, 26).OnClick(func() {
						p.showAddPrinciple = false
						p.editPrincipleID = ""
						p.editPrincipleOrig = nil
						p.prScopeUniversal = false
						p.bump()
					})
					saveLbl := "保存准则"
					if p.editPrincipleID != "" {
						saveLbl = "更新准则"
					}
					braunBtn(pal, "codex-pr-save", "check", saveLbl, tonePrimary, 26).OnClick(func() {
						title := strings.TrimSpace(p.textVal(sigPrTitle))
						if title == "" {
							return
						}
						var next api.NoospherePrinciple
						if p.editPrincipleID != "" && p.editPrincipleOrig != nil && p.editPrincipleOrig.ID == p.editPrincipleID {
							// NS-08: Preserve original Confidence, Active, Tags, EvidenceCount and scope on edit.
							next = *p.editPrincipleOrig
							if p.prScopeUniversal {
								next.RealmID = ""
							} else if next.RealmID == "" {
								next.RealmID = snap.activeRealmID
							}
						} else {
							realmID := snap.activeRealmID
							if p.prScopeUniversal {
								realmID = ""
							}
							next = api.NoospherePrinciple{
								ID:         p.editPrincipleID,
								RealmID:    realmID,
								Confidence: 0.9,
								Active:     true,
							}
						}
						next.Category = p.prCategoryBuf
						next.Title = title
						next.Statement = strings.TrimSpace(p.textVal(sigPrStatement))
						next.Rationale = strings.TrimSpace(p.textVal(sigPrRationale))
						p.upsertPrinciple(next)
					})
				})
			})
		}

		if len(filtered) == 0 {
			ui.Box().Style(s.Width(s.Fill), s.Padding(18, 12), s.Radius(9), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text("当前分类下暂无准则，点击「新建准则」沉淀第一条原则。").Style(s.FontSize(12), s.TextColor(pal.Subtle))
			})
			return
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
			for _, pr := range filtered {
				pr := pr
				catLbl, catFg, catBg := principleCategoryMeta(pal, pr.Category)
				acc := catFg
				if !pr.Active {
					acc = pal.Subtle
				}
				braunAccentCard(pal, "codex-pr-"+pr.ID, acc, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
						braunBadge(catLbl, catFg, catBg)
						ui.Text(pr.Title).Style(s.FontSize(13), s.FontWeight(660), s.TextColor(pal.Ink), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
						if !pr.Active {
							braunBadge("已停用", pal.Subtle, pal.WellBg)
						}
						if pr.Confidence > 0 {
							braunMiniConfidenceRing(pal, normalizeSyncPct(pr.Confidence), catFg)
						}
					})
					if pr.Statement != "" {
						ui.Text(pr.Statement).Style(s.FontSize(12.2), s.TextColor(pal.Ink), s.LineHeight(1.48))
					}
					if pr.Rationale != "" {
						ui.Text("依据："+pr.Rationale).Style(s.FontSize(11.5), s.TextColor(pal.Muted), s.LineHeight(1.4))
					}
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						if pr.RealmID != "" {
							braunMonoBadge(realmDisplayName(snap.overview.Realms, pr.RealmID), pal.Subtle, pal.WellBg)
						}
						ui.Box().Style(s.Grow(1))
						togLbl := "停用"
						if !pr.Active {
							togLbl = "启用"
						}
						braunBtn(pal, "pr-toggle-"+pr.ID, "", togLbl, toneGhost, 24).OnClick(func() {
							upd := pr
							upd.Active = !pr.Active
							p.upsertPrinciple(upd)
						})
						braunBtn(pal, "pr-edit-"+pr.ID, "edit", "编辑", toneGhost, 24).Label("编辑准则 " + pr.Title).OnClick(func() {
							cp := pr
							p.showAddPrinciple = true
							p.editPrincipleID = pr.ID
							p.editPrincipleOrig = &cp
							p.prScopeUniversal = (strings.TrimSpace(pr.RealmID) == "")
							p.prTitleBuf = pr.Title
							p.prCategoryBuf = pr.Category
							p.prStatementBuf = pr.Statement
							p.prRationaleBuf = pr.Rationale
							p.setTextVal(sigPrTitle, pr.Title)
							p.setTextVal(sigPrStatement, pr.Statement)
							p.setTextVal(sigPrRationale, pr.Rationale)
							p.bump()
						})
						braunBtn(pal, "pr-del-"+pr.ID, "trash", "删除", toneDanger, 24).Label("删除准则 " + pr.Title).OnClick(func() {
							p.deletePrinciple(pr.ID, snap.activeRealmID)
						})
					})
				})
			}
		})
	})
}

func (p *Page) renderCodexMemoriesCard(pal theme.Palette, snap pageSnapshot, q string) {
	kinds := []struct{ id, label string }{
		{"all", "全部"},
		{"decision", "决策"},
		{"insight", "洞察"},
		{"event", "事件"},
		{"milestone", "里程碑"},
		{"commitment", "承诺"},
		{"preference", "偏好校准"},
	}

	filtered := make([]api.NoosphereMemory, 0, len(snap.overview.Memories))
	for _, m := range snap.overview.Memories {
		if p.codexMemKindFilter != "" && p.codexMemKindFilter != "all" && !strings.EqualFold(m.Kind, p.codexMemKindFilter) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(m.Title + " " + m.Content + " " + m.Kind + " " + strings.Join(m.Tags, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, m)
	}

	braunCard(pal, "codex-memories-card", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text("记忆时间轴").Style(s.FontSize(15), s.FontWeight(700), s.TextColor(pal.Ink))
					braunMonoBadge(fmt.Sprintf("%d 条", len(filtered)), pal.Blue, pal.BlueSoft)
				})
				ui.Text("按时间沉淀决策节点、洞察、事件与偏好校准").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
			})
			addLbl := "新增记忆"
			if p.showAddCodexMem {
				addLbl = "收起"
			}
			braunBtn(pal, "codex-add-mem-toggle", "plus", addLbl, toneNeutral, 28).OnClick(func() {
				p.showAddCodexMem = !p.showAddCodexMem
				if !p.showAddCodexMem {
					p.editMemID = ""
				}
				p.bump()
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true)).Children(func() {
			for _, k := range kinds {
				k := k
				braunFilterPill(pal, "codex-mem-k-"+k.id, k.label, p.codexMemKindFilter == k.id).OnClick(func() {
					p.codexMemKindFilter = k.id
					p.bump()
				})
			}
		})

		if p.showAddCodexMem {
			braunSubCard(pal, "codex-mem-form", func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true)).Children(func() {
					for _, k := range kinds[1:] {
						k := k
						braunFilterPill(pal, "codex-mem-fk-"+k.id, k.label, p.codexMemKindBuf == k.id).OnClick(func() {
							p.codexMemKindBuf = k.id
							p.bump()
						})
					}
				})
				braunInput(pal, "codex-mem-title", p.textSig(sigCodexMemTitle), "记忆标题")
				braunTextArea(pal, "codex-mem-content", p.textSig(sigCodexMemContent), "完整记录事实背景、结论或洞察…", 58)
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
					braunBtn(pal, "codex-mem-cancel", "", "取消", toneNeutral, 26).OnClick(func() {
						p.showAddCodexMem = false
						p.editMemID = ""
						p.editMemOrig = nil
						p.bump()
					})
					braunBtn(pal, "codex-mem-save", "check", "保存记忆", tonePrimary, 26).OnClick(func() {
						content := strings.TrimSpace(p.textVal(sigCodexMemContent))
						if content == "" {
							return
						}
						title := strings.TrimSpace(p.textVal(sigCodexMemTitle))
						if title == "" {
							title = truncateRunes(content, 28)
						}
						realmID := snap.activeRealmID
						req := api.NoosphereCaptureRequest{
							ID:      p.editMemID,
							RealmID: realmID,
							Kind:    p.codexMemKindBuf,
							Title:   title,
							Content: content,
						}
						if p.editMemID != "" && p.editMemOrig != nil && p.editMemOrig.ID == p.editMemID {
							if p.editMemOrig.RealmID != "" {
								req.RealmID = p.editMemOrig.RealmID
							}
							req.Impact = p.editMemOrig.Impact
							req.Status = p.editMemOrig.Status
							req.OccurredAt = p.editMemOrig.OccurredAt
							req.ScheduledDate = p.editMemOrig.ScheduledDate
							req.TimeRange = p.editMemOrig.TimeRange
							req.TimeBlocking = p.editMemOrig.TimeBlocking
							req.Tags = append([]string(nil), p.editMemOrig.Tags...)
							req.EntityIDs = append([]string(nil), p.editMemOrig.EntityIDs...)
							req.Pinned = p.editMemOrig.Pinned
						}
						if p.editMemID != "" {
							p.updateMemory(req)
						} else {
							p.captureMemory(req)
						}
					})
				})
			})
		}

		if len(filtered) == 0 {
			ui.Box().Style(s.Width(s.Fill), s.Padding(18, 12), s.Radius(9), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text("暂无匹配的记忆条目。").Style(s.FontSize(12), s.TextColor(pal.Subtle))
			})
			return
		}

		memLimit := p.codexMemLimit
		if memLimit <= 0 {
			memLimit = 12
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			for i, m := range filtered {
				if i >= memLimit {
					break
				}
				m := m
				braunSubCard(pal, "codex-mem-"+m.ID, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						braunBadge(memoryKindLabel(m.Kind), pal.Blue, pal.BlueSoft)
						ui.Text(m.Title).Style(s.FontSize(13), s.FontWeight(650), s.TextColor(pal.Ink), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
						if m.Pinned {
							braunBadge("置顶", nooGold(pal), nooGoldSoft(pal))
						}
						if m.CreatedAt != "" {
							ui.Text(formatCompactTime(m.CreatedAt)).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle), s.NoShrink(true))
						}
					})
					if m.Content != "" {
						ui.Text(m.Content).Style(s.FontSize(12), s.TextColor(pal.Muted), s.LineHeight(1.45))
					}
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						if m.RealmID != "" {
							braunMonoBadge(realmDisplayName(snap.overview.Realms, m.RealmID), pal.Subtle, pal.WellBg)
						}
						ui.Box().Style(s.Grow(1))
						braunBtn(pal, "mem-edit-"+m.ID, "edit", "编辑", toneGhost, 24).Label("编辑记忆 " + m.Title).OnClick(func() {
							cp := m
							p.showAddCodexMem = true
							p.editMemID = m.ID
							p.editMemOrig = &cp
							p.codexMemTitleBuf = m.Title
							p.codexMemKindBuf = m.Kind
							p.codexMemContentBuf = m.Content
							p.setTextVal(sigCodexMemTitle, m.Title)
							p.setTextVal(sigCodexMemContent, m.Content)
							p.bump()
						})
						braunBtn(pal, "mem-del-"+m.ID, "trash", "删除", toneDanger, 24).Label("删除记忆 " + m.Title).OnClick(func() {
							p.deleteMemory(m.ID, snap.activeRealmID)
						})
					})
				})
			}
			if len(filtered) > memLimit || memLimit > 12 {
				ui.Row().Key("codex-mem-pagination").Style(s.Width(s.Fill), s.Justify(s.Center), s.Align(s.Center), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
					if len(filtered) > memLimit {
						rem := len(filtered) - memLimit
						braunBtn(pal, "codex-mem-load-more", "chevron-down", fmt.Sprintf("加载更多（剩余 %d 条）", rem), toneNeutral, 28).OnClick(func() {
							p.codexMemLimit = memLimit + 20
							p.bump()
						})
						if rem > 20 {
							braunBtn(pal, "codex-mem-show-all", "", fmt.Sprintf("展开全部 (%d)", len(filtered)), toneGhost, 28).OnClick(func() {
								p.codexMemLimit = len(filtered)
								p.bump()
							})
						}
					}
					if memLimit > 12 {
						braunBtn(pal, "codex-mem-collapse", "", "收起", toneGhost, 28).OnClick(func() {
							p.codexMemLimit = 12
							p.bump()
						})
					}
				})
			}
		})
	})
}

func (p *Page) renderCodexKnowledgeCard(pal theme.Palette, snap pageSnapshot, q string) {
	kinds := []struct{ id, label string }{
		{"all", "全部"},
		{"experience", "排障经验"},
		{"pattern", "复用模式"},
		{"guide", "操作指南"},
		{"project_rule", "项目规范"},
		{"reference", "技术参考"},
	}

	filtered := make([]api.NoosphereKnowledgeItem, 0, len(snap.knowledge))
	for _, k := range snap.knowledge {
		if p.codexKnKindFilter != "" && p.codexKnKindFilter != "all" {
			kLow := strings.ToLower(k.Kind)
			if kLow != p.codexKnKindFilter && !(p.codexKnKindFilter == "guide" && kLow == "sop") {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(k.Title + " " + knowledgeSummaryText(k) + " " + knowledgeBodyText(k) + " " + k.Kind)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, k)
	}

	braunCard(pal, "codex-knowledge-card", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text("经验库 (L2)").Style(s.FontSize(15), s.FontWeight(700), s.TextColor(pal.Ink))
					braunMonoBadge(fmt.Sprintf("%d 条", len(filtered)), pal.Violet, pal.VioletSoft)
				})
				ui.Text("结构化排障经验、复用模式与跨项目工程规范").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
			})
			addLbl := "新建经验"
			if p.showAddKnowledge {
				addLbl = "收起"
			}
			braunBtn(pal, "codex-add-kn-toggle", "plus", addLbl, toneNeutral, 28).OnClick(func() {
				p.showAddKnowledge = !p.showAddKnowledge
				if !p.showAddKnowledge {
					p.editKnowledgeID = ""
				}
				p.bump()
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true)).Children(func() {
			for _, k := range kinds {
				k := k
				braunFilterPill(pal, "codex-kn-k-"+k.id, k.label, p.codexKnKindFilter == k.id).OnClick(func() {
					p.codexKnKindFilter = k.id
					p.bump()
				})
			}
		})

		if p.showAddKnowledge {
			braunSubCard(pal, "codex-kn-form", func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true)).Children(func() {
					for _, k := range kinds[1:] {
						k := k
						braunFilterPill(pal, "codex-kn-fk-"+k.id, k.label, p.knKindBuf == k.id).OnClick(func() {
							p.knKindBuf = k.id
							p.bump()
						})
					}
				})
				braunInput(pal, "codex-kn-title", p.textSig(sigKnTitle), "经验标题（如：WASM 构建环境变量检查清单）")
				braunInput(pal, "codex-kn-summary", p.textSig(sigKnSummary), "L0 一句话摘要")
				braunTextArea(pal, "codex-kn-body", p.textSig(sigKnContent), "详细步骤、前置条件与复现结论…", 62)
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
					braunBtn(pal, "codex-kn-cancel", "", "取消", toneNeutral, 26).OnClick(func() {
						p.showAddKnowledge = false
						p.editKnowledgeID = ""
						p.editKnowledgeOrig = nil
						p.bump()
					})
					braunBtn(pal, "codex-kn-save", "check", "保存经验", tonePrimary, 26).OnClick(func() {
						title := strings.TrimSpace(p.textVal(sigKnTitle))
						if title == "" {
							return
						}
						sum := strings.TrimSpace(p.textVal(sigKnSummary))
						body := strings.TrimSpace(p.textVal(sigKnContent))
						var next api.NoosphereKnowledgeItem
						if p.editKnowledgeID != "" && p.editKnowledgeOrig != nil && p.editKnowledgeOrig.ID == p.editKnowledgeID {
							// NS-08: Preserve original RealmID, Status (e.g. stale/superseded), Tags and provenance on edit.
							next = *p.editKnowledgeOrig
						} else {
							next = api.NoosphereKnowledgeItem{
								ID:      p.editKnowledgeID,
								RealmID: snap.activeRealmID,
								Status:  "active",
							}
						}
						next.Kind = p.knKindBuf
						next.Title = title
						next.Summary = sum
						next.L0Summary = sum
						next.Content = body
						next.Body = body
						p.upsertKnowledge(next)
					})
				})
			})
		}

		if len(filtered) == 0 {
			ui.Box().Style(s.Width(s.Fill), s.Padding(18, 12), s.Radius(9), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text("暂无匹配的 L2 经验条目，点击「新建经验」沉淀团队与个人可复用方法。").Style(s.FontSize(12), s.TextColor(pal.Subtle))
			})
			return
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			for _, k := range filtered {
				k := k
				expanded := p.knExpandedID == k.ID
				stLbl, stFg, stBg := statusColors(pal, firstNonEmpty(k.Status, "active"))

				braunSubCard(pal, "codex-kn-"+k.ID, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						braunBadge(knowledgeKindLabel(k.Kind), pal.Violet, pal.VioletSoft)
						ui.Text(k.Title).Style(s.FontSize(13), s.FontWeight(650), s.TextColor(pal.Ink), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
						braunBadge(stLbl, stFg, stBg)
					})
					if sum := knowledgeSummaryText(k); sum != "" {
						ui.Text(sum).Style(s.FontSize(12), s.TextColor(pal.Muted), s.LineHeight(1.44))
					}
					if expanded {
						if body := knowledgeBodyText(k); body != "" {
							ui.Box().Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(7), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.Border)).Children(func() {
								ui.Text(body).Style(s.FontSize(11.8), s.TextColor(pal.Ink), s.LineHeight(1.48))
							})
						}
					}
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						expLbl := "展开正文"
						if expanded {
							expLbl = "收起正文"
						}
						braunBtn(pal, "kn-exp-"+k.ID, "", expLbl, toneGhost, 24).OnClick(func() {
							if expanded {
								p.knExpandedID = ""
							} else {
								p.knExpandedID = k.ID
							}
							p.bump()
						})
						ui.Box().Style(s.Grow(1))
						braunBtn(pal, "kn-edit-"+k.ID, "edit", "编辑", toneGhost, 24).Label("编辑经验 " + k.Title).OnClick(func() {
							cp := k
							p.showAddKnowledge = true
							p.editKnowledgeID = k.ID
							p.editKnowledgeOrig = &cp
							p.knTitleBuf = k.Title
							p.knKindBuf = firstNonEmpty(k.Kind, "experience")
							p.knSummaryBuf = knowledgeSummaryText(k)
							p.knContentBuf = knowledgeBodyText(k)
							p.setTextVal(sigKnTitle, k.Title)
							p.setTextVal(sigKnSummary, p.knSummaryBuf)
							p.setTextVal(sigKnContent, p.knContentBuf)
							p.bump()
						})
						braunBtn(pal, "kn-del-"+k.ID, "trash", "删除", toneDanger, 24).Label("删除经验 " + k.Title).OnClick(func() {
							p.deleteKnowledge(k.ID, snap.activeRealmID)
						})
					})
				})
			}
		})
	})
}

func (p *Page) renderCodexMountsCard(pal theme.Palette, snap pageSnapshot, mounts []api.NoosphereToolMount, q string) {
	p.renderToolMountCenterCard(pal, snap, mounts, q, "codex-tmc")
}

func (p *Page) renderCodexArchiveCard(pal theme.Palette, snap pageSnapshot) {
	braunCard(pal, "codex-archive-card", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(200), s.Gap(2)).Children(func() {
				ui.Text("档案与备份").Style(s.FontSize(14.5), s.FontWeight(700), s.TextColor(pal.Ink))
				ui.Textf("全本地存储 · %d 节点 · %d 原则 · %d 记忆 · %d 经验", max(snap.overview.Stats.EntityCount, len(snap.overview.Entities)), max(snap.overview.Stats.PrincipleCount, len(snap.overview.Principles)), max(snap.overview.Stats.MemoryCount, len(snap.overview.Memories)), len(snap.knowledge)).Style(s.FontSize(11.5), s.TextColor(pal.Muted))
			})
			braunBtn(pal, "codex-export-json", "download", "导出 JSON", toneNeutral, 28).OnClick(func() {
				p.exportVault("json")
			})
			braunBtn(pal, "codex-export-md", "file-text", "导出传记 MD", toneNeutral, 28).OnClick(func() {
				p.exportVault("markdown")
			})
		})
	})
}

// --- Async Codex Actions ---

func (p *Page) loadCapsulePreview(realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.capsulePreview = &api.NoosphereCapsuleResponse{
			OK:             true,
			CharCount:      128,
			PrincipleCount: len(p.overview.Principles),
			MemoryCount:    len(p.overview.Memories),
			Text:           "# 识海认知胶囊（本地预览）\n已载入当前领域的个人画像、核心红线与高权重记忆摘要。",
		}
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		capResp, err := p.client.GetNoosphereCapsule(ctx, realmID, "", "", 4000)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("读取上下文胶囊失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		cp := capResp
		p.capsulePreview = &cp
		p.mu.Unlock()
		p.notifyUI()
	}()
}

func (p *Page) exportVault(format string) {
	c := ui.Current()
	if !canFetchClient(p.client) {
		raw, _ := json.MarshalIndent(p.snapshot().overview, "", "  ")
		copyWithToastCtx(c, p.store, string(raw), "识海档案备份")
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.ExportNoosphereVault(ctx, format)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("导出识海档案失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		out := res.Markdown
		if out == "" && res.Vault != nil {
			b, _ := json.MarshalIndent(res.Vault, "", "  ")
			out = string(b)
		}
		if out != "" && c != nil {
			c.Post(func() {
				c.WriteClipboard(out)
			})
		}
		if p.store != nil {
			p.store.PushToast("已导出识海档案并复制到剪贴板", state.ToastSuccess, 3*time.Second)
		}
		p.notifyUI()
	}()
}

func (p *Page) upsertPrinciple(pr api.NoospherePrinciple) {
	if !canFetchClient(p.client) {
		if pr.ID == "" {
			pr.ID = fmt.Sprintf("pr-local-%d", time.Now().UnixNano())
		}
		p.mu.Lock()
		replaced := false
		for i := range p.overview.Principles {
			if p.overview.Principles[i].ID == pr.ID {
				p.overview.Principles[i] = pr
				replaced = true
				break
			}
		}
		if !replaced {
			p.overview.Principles = append([]api.NoospherePrinciple{pr}, p.overview.Principles...)
		}
		p.clearPrincipleForm = true
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		saved, err := p.client.UpsertNoospherePrinciple(ctx, pr)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("保存准则失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		replaced := false
		for i := range p.overview.Principles {
			if p.overview.Principles[i].ID == saved.ID {
				p.overview.Principles[i] = saved
				replaced = true
				break
			}
		}
		if !replaced {
			p.overview.Principles = append([]api.NoospherePrinciple{saved}, p.overview.Principles...)
		}
		p.clearPrincipleForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已保存准则", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) deletePrinciple(id, realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.NoospherePrinciple, 0, len(p.overview.Principles))
		for _, pr := range p.overview.Principles {
			if pr.ID != id {
				next = append(next, pr)
			}
		}
		p.overview.Principles = next
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoospherePrinciple(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除准则失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		next := make([]api.NoospherePrinciple, 0, len(p.overview.Principles))
		for _, pr := range p.overview.Principles {
			if pr.ID != id {
				next = append(next, pr)
			}
		}
		p.overview.Principles = next
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已删除准则", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) updateMemory(req api.NoosphereCaptureRequest) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.overview.Memories {
			if p.overview.Memories[i].ID == req.ID {
				p.overview.Memories[i].Title = req.Title
				p.overview.Memories[i].Content = req.Content
				p.overview.Memories[i].Kind = req.Kind
			}
		}
		p.clearCaptureForm = true
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.UpdateNoosphereMemory(ctx, req)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("更新记忆失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		for i := range p.overview.Memories {
			if p.overview.Memories[i].ID == updated.ID {
				p.overview.Memories[i] = updated
			}
		}
		p.clearCaptureForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已更新记忆", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) deleteMemory(id, realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.NoosphereMemory, 0, len(p.overview.Memories))
		for _, m := range p.overview.Memories {
			if m.ID != id {
				next = append(next, m)
			}
		}
		p.overview.Memories = next
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoosphereMemory(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除记忆失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		next := make([]api.NoosphereMemory, 0, len(p.overview.Memories))
		for _, m := range p.overview.Memories {
			if m.ID != id {
				next = append(next, m)
			}
		}
		p.overview.Memories = next
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已删除记忆", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) upsertKnowledge(item api.NoosphereKnowledgeItem) {
	if !canFetchClient(p.client) {
		if item.ID == "" {
			item.ID = fmt.Sprintf("kn-local-%d", time.Now().UnixNano())
		}
		p.mu.Lock()
		replaced := false
		for i := range p.knowledge {
			if p.knowledge[i].ID == item.ID {
				p.knowledge[i] = item
				replaced = true
				break
			}
		}
		if !replaced {
			p.knowledge = append([]api.NoosphereKnowledgeItem{item}, p.knowledge...)
		}
		p.clearKnowledgeForm = true
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		saved, err := p.client.UpsertNoosphereKnowledge(ctx, item)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("保存经验失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		replaced := false
		for i := range p.knowledge {
			if p.knowledge[i].ID == saved.ID {
				p.knowledge[i] = saved
				replaced = true
				break
			}
		}
		if !replaced {
			p.knowledge = append([]api.NoosphereKnowledgeItem{saved}, p.knowledge...)
		}
		p.clearKnowledgeForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已保存经验条目", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadCodex(p.currentActiveRealmID())
	}()
}

func (p *Page) deleteKnowledge(id, realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.NoosphereKnowledgeItem, 0, len(p.knowledge))
		for _, k := range p.knowledge {
			if k.ID != id {
				next = append(next, k)
			}
		}
		p.knowledge = next
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoosphereKnowledge(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除经验失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		next := make([]api.NoosphereKnowledgeItem, 0, len(p.knowledge))
		for _, k := range p.knowledge {
			if k.ID != id {
				next = append(next, k)
			}
		}
		p.knowledge = next
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已删除经验条目", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadCodex(p.currentActiveRealmID())
	}()
}

func (p *Page) upsertMount(mount api.NoosphereToolMount) {
	if !canFetchClient(p.client) {
		if mount.ID == "" {
			mount.ID = fmt.Sprintf("mount-local-%d", time.Now().UnixNano())
		}
		p.mu.Lock()
		replaced := false
		for i := range p.mounts {
			if p.mounts[i].ID == mount.ID {
				p.mounts[i] = mount
				replaced = true
				break
			}
		}
		if !replaced {
			p.mounts = append([]api.NoosphereToolMount{mount}, p.mounts...)
		}
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		saved, err := p.client.UpsertNoosphereToolMount(ctx, mount)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("更新挂载失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		replaced := false
		for i := range p.mounts {
			if p.mounts[i].ID == saved.ID {
				p.mounts[i] = saved
				replaced = true
				break
			}
		}
		if !replaced {
			p.mounts = append([]api.NoosphereToolMount{saved}, p.mounts...)
		}
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已保存工具挂载", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
	}()
}

func (p *Page) deleteMount(id, realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.NoosphereToolMount, 0, len(p.mounts))
		for _, m := range p.mounts {
			if m.ID != id {
				next = append(next, m)
			}
		}
		p.mounts = next
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoosphereToolMount(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("移除挂载失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		next := make([]api.NoosphereToolMount, 0, len(p.mounts))
		for _, m := range p.mounts {
			if m.ID != id {
				next = append(next, m)
			}
		}
		p.mounts = next
		p.mu.Unlock()
		p.notifyUI()
		p.loadCodex(p.currentActiveRealmID())
	}()
}
