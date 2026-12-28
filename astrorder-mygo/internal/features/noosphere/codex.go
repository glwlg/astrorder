package noosphere

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderCodexTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	if p.codexSection == "" || p.codexSection == "split" {
		p.codexSection = "all"
	}

	mounts := snap.mounts
	if len(mounts) == 0 {
		mounts = snap.overview.Mounts
	}

	braunEditorialScroll(c, pal, "codex-scroll", 1160, func() {
		// 1. Editorial Header + Segmented View Mode + Search
		ui.Row(c.Key("codex-header")).FillWidth().AlignItems(ui.Center).Gap(12).Wrap().Children(func() {
			ui.Column(c).Grow(1).MinWidth(240).Gap(3).Children(func() {
				ui.Text(c, "CODEX & CHRONICLE · 准则与档案").Font("monospace").FontSize(10).FontWeight(700).TextColor(nooGold(pal)).SingleLine()
				ui.Text(c, "准则与记忆库").FontSize(19).FontWeight(720).TextColor(pal.Ink).SingleLine()
				ui.Text(c, "管理不可逾越的红线、权衡准则、记忆时间轴、经验库 (L2) 与工具挂载").FontSize(12).TextColor(pal.Muted)
			})

			braunSegmentedTabs(c, pal, "codex-view", []segTabItem{
				{ID: "all", Label: "全部"},
				{ID: "core", Label: "核心准则", Count: len(snap.overview.Principles)},
				{ID: "knowledge", Label: "记忆与知识", Count: len(snap.overview.Memories) + len(snap.knowledge)},
				{ID: "mounts", Label: "工具挂载", Count: len(mounts)},
			}, p.codexSection, func(next string) {
				p.codexSection = next
			})

			ui.Box(c).Width(220).Shrink(0).Children(func() {
				braunInput(c, pal, "codex-search", &p.codexSearch, "搜索准则、记忆、经验或工具…")
			})
		})

		q := strings.ToLower(strings.TrimSpace(p.codexSearch))

		// 2. Personal Profile Banner (in all & core)
		if p.codexSection == "all" || p.codexSection == "core" {
			p.renderCodexIdentityBanner(c, pal, snap, svc)
		}

		// 3. Body Layouts
		switch p.codexSection {
		case "core":
			p.renderCodexPrinciplesCard(c, pal, snap, q, svc)
			p.renderCodexArchiveCard(c, pal, snap, svc)
		case "knowledge":
			ui.Row(c.Key("codex-kn-grid")).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
				ui.Column(c).Grow(52).Basis(0).MinWidth(360).Children(func() {
					p.renderCodexMemoriesCard(c, pal, snap, q, svc)
				})
				ui.Column(c).Grow(48).Basis(0).MinWidth(340).Children(func() {
					p.renderCodexKnowledgeCard(c, pal, snap, q, svc)
				})
			})
		case "mounts":
			p.renderCodexMountsCard(c, pal, snap, mounts, q, svc)
		default:
			// "全部": Clean 2-col architectural split (Principles + Archive on left; Memories + L2 Knowledge + Tool Mounts on right)
			ui.Row(c.Key("codex-all-grid")).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
				ui.Column(c).Grow(52).Basis(0).MinWidth(380).Gap(14).Children(func() {
					p.renderCodexPrinciplesCard(c, pal, snap, q, svc)
					p.renderCodexKnowledgeCard(c, pal, snap, q, svc)
				})
				ui.Column(c).Grow(48).Basis(0).MinWidth(340).Gap(14).Children(func() {
					p.renderCodexMemoriesCard(c, pal, snap, q, svc)
					p.renderCodexMountsCard(c, pal, snap, mounts, q, svc)
					p.renderCodexArchiveCard(c, pal, snap, svc)
				})
			})
		}
	})
}

func (p *Page) renderCodexIdentityBanner(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	id := snap.overview.Identity
	name := firstNonEmpty(id.OwnerName, id.Name, "识海主理人")
	tagline := firstNonEmpty(id.Tagline, id.Role, "尚未填写个人定位与座右铭")

	braunCard(c, pal, "codex-identity-banner", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Wrap().Children(func() {
			braunNoosphereCrest(c, pal, 30)
			ui.Column(c).Grow(1).MinWidth(200).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "个人画像 · "+name).FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
					if id.VoiceStyle != "" {
						braunBadge(c, "语态："+truncateRunes(id.VoiceStyle, 18), nooGold(pal), nooGoldSoft(pal))
					}
				})
				ui.Text(c, tagline).FontSize(12).TextColor(pal.Muted)
			})

			capLbl := "预览上下文"
			if p.showCapsulePreview {
				capLbl = "收起预览"
			}
			if braunBtn(c, pal, "codex-preview-capsule", "eye", capLbl, toneNeutral, 28).Clicked() {
				p.showCapsulePreview = !p.showCapsulePreview
				if p.showCapsulePreview && snap.capsulePreview == nil {
					p.loadCapsulePreview(snap.activeRealmID, svc)
				}
			}
			if braunBtn(c, pal, "codex-edit-identity", "edit", "编辑画像", toneNeutral, 28).Clicked() {
				p.editingIdentity = !p.editingIdentity
				if p.editingIdentity {
					p.idNameBuf = id.Name
					p.idOwnerBuf = id.OwnerName
					p.idRoleBuf = id.Role
					p.idTaglineBuf = id.Tagline
					p.idBioBuf = id.Bio
					p.idVoiceBuf = id.VoiceStyle
				}
			}
		})

		if len(id.CoreValues) > 0 {
			ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
				for i, v := range id.CoreValues {
					if i >= 6 {
						break
					}
					braunBadge(c, v, pal.Emerald, pal.EmeraldSoft)
				}
			})
		}

		if p.editingIdentity {
			braunSubCard(c, pal, "codex-id-editor", func() {
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, "称呼").FontSize(11).TextColor(pal.Subtle)
						braunInput(c, pal, "codex-id-owner", &p.idOwnerBuf, "你的称呼")
					})
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, "表达风格").FontSize(11).TextColor(pal.Subtle)
						braunInput(c, pal, "codex-id-voice", &p.idVoiceBuf, "如：简洁直给、结论先行")
					})
				})
				braunInput(c, pal, "codex-id-tagline", &p.idTaglineBuf, "一句座右铭或长期主线…")
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if braunBtn(c, pal, "codex-id-cancel", "", "取消", toneNeutral, 26).Clicked() {
						p.editingIdentity = false
					}
					if braunBtn(c, pal, "codex-id-save", "check", "保存画像", tonePrimary, 26).Clicked() {
						updated := id
						updated.OwnerName = strings.TrimSpace(p.idOwnerBuf)
						updated.VoiceStyle = strings.TrimSpace(p.idVoiceBuf)
						updated.Tagline = strings.TrimSpace(p.idTaglineBuf)
						p.saveIdentity(updated, svc)
						p.editingIdentity = false
					}
				})
			})
		}

		if p.showCapsulePreview {
			braunSubCard(c, pal, "codex-capsule-preview", func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "认知胶囊上下文预览").FontSize(12).FontWeight(650).TextColor(nooGold(pal)).Grow(1)
					if snap.capsulePreview != nil {
						braunMonoBadge(c, fmt.Sprintf("%d 字符 · %d 原则 · %d 记忆", snap.capsulePreview.CharCount, snap.capsulePreview.PrincipleCount, snap.capsulePreview.MemoryCount), pal.Muted, pal.WellBg)
						if braunBtn(c, pal, "codex-copy-capsule", "copy", "复制上下文", toneGhost, 24).Clicked() {
							copyWithToast(c, p.store, snap.capsulePreview.Text, "认知胶囊上下文")
						}
					}
				})
				if snap.capsulePreview == nil {
					ui.Text(c, "正在装配当前领域的识海上下文胶囊…").FontSize(12).TextColor(pal.Subtle)
				} else {
					ui.Text(c, truncateRunes(snap.capsulePreview.Text, 500)).Font("monospace").FontSize(11).TextColor(pal.Ink).LineHeight(1.45)
				}
			})
		}
	})
}

func (p *Page) renderCodexPrinciplesCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, q string, svc ui.Services) {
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

	braunCard(c, pal, "codex-principles-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "核心准则").FontSize(15).FontWeight(700).TextColor(pal.Ink)
					braunMonoBadge(c, fmt.Sprintf("%d 条", len(filtered)), nooGold(pal), nooGoldSoft(pal))
				})
				ui.Text(c, "所有推演、代写与预审都会自动检视你的红线与启发式原则").FontSize(11.5).TextColor(pal.Muted)
			})
			addLbl := "新建准则"
			if p.showAddPrinciple {
				addLbl = "收起表单"
			}
			if braunBtn(c, pal, "codex-add-pr-toggle", "plus", addLbl, tonePrimary, 28).Clicked() {
				p.showAddPrinciple = !p.showAddPrinciple
				if !p.showAddPrinciple {
					p.editPrincipleID = ""
				}
			}
		})

		// Exact 5 category filter pills: 全部 / 红线 / 启发式 / 边界 / 语态 / 价值观
		ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
			for _, cat := range cats {
				if braunFilterPill(c, pal, "codex-pr-cat-"+cat.id, cat.label, p.codexPrCatFilter == cat.id).Clicked() {
					p.codexPrCatFilter = cat.id
				}
			}
		})

		// Inline Add / Edit Principle Form
		if p.showAddPrinciple {
			braunSubCard(c, pal, "codex-pr-form", func() {
				ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
					for _, cat := range cats[1:] {
						if braunFilterPill(c, pal, "codex-pr-form-cat-"+cat.id, cat.label, p.prCategoryBuf == cat.id).Clicked() {
							p.prCategoryBuf = cat.id
						}
					}
				})
				braunInput(c, pal, "codex-pr-title", &p.prTitleBuf, "准则标题（如：任何对外报价须经书面确认）")
				braunTextArea(c, pal, "codex-pr-stmt", &p.prStatementBuf, "清晰陈述这条准则的触发条件与要求…", 58)
				braunInput(c, pal, "codex-pr-rat", &p.prRationaleBuf, "背后的原因或踩坑教训（可选）")
				ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
					if braunBtn(c, pal, "codex-pr-cancel", "", "取消", toneNeutral, 26).Clicked() {
						p.showAddPrinciple = false
						p.editPrincipleID = ""
					}
					saveLbl := "保存准则"
					if p.editPrincipleID != "" {
						saveLbl = "更新准则"
					}
					if braunBtn(c, pal, "codex-pr-save", "check", saveLbl, tonePrimary, 26).Clicked() && strings.TrimSpace(p.prTitleBuf) != "" {
						p.upsertPrinciple(api.NoospherePrinciple{
							ID:         p.editPrincipleID,
							RealmID:    snap.activeRealmID,
							Category:   p.prCategoryBuf,
							Title:      strings.TrimSpace(p.prTitleBuf),
							Statement:  strings.TrimSpace(p.prStatementBuf),
							Rationale:  strings.TrimSpace(p.prRationaleBuf),
							Confidence: 0.9,
							Active:     true,
						}, svc)
					}
				})
			})
		}

		if len(filtered) == 0 {
			ui.Box(c).FillWidth().Padding(18, 12).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
				ui.Text(c, "当前分类下暂无准则，点击「新建准则」沉淀第一条原则。").FontSize(12).TextColor(pal.Subtle)
			})
			return
		}

		ui.Column(c).FillWidth().Gap(9).Children(func() {
			for _, pr := range filtered {
				pr := pr
				catLbl, catFg, catBg := principleCategoryMeta(pal, pr.Category)
				acc := catFg
				if !pr.Active {
					acc = pal.Subtle
				}
				braunAccentCard(c, pal, "codex-pr-"+pr.ID, acc, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
						braunBadge(c, catLbl, catFg, catBg)
						ui.Text(c, pr.Title).FontSize(13).FontWeight(660).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if !pr.Active {
							braunBadge(c, "已停用", pal.Subtle, pal.WellBg)
						}
						if pr.Confidence > 0 {
							braunMiniConfidenceRing(c, pal, normalizeSyncPct(pr.Confidence), catFg)
						}
					})
					if pr.Statement != "" {
						ui.Text(c, pr.Statement).FontSize(12.2).TextColor(pal.Ink).LineHeight(1.48)
					}
					if pr.Rationale != "" {
						ui.Text(c, "依据："+pr.Rationale).FontSize(11.5).TextColor(pal.Muted).LineHeight(1.4)
					}
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						if pr.RealmID != "" {
							braunMonoBadge(c, realmDisplayName(snap.overview.Realms, pr.RealmID), pal.Subtle, pal.WellBg)
						}
						ui.Box(c).Grow(1)
						togLbl := "停用"
						if !pr.Active {
							togLbl = "启用"
						}
						if braunBtn(c, pal, "pr-toggle-"+pr.ID, "", togLbl, toneGhost, 24).Clicked() {
							upd := pr
							upd.Active = !pr.Active
							p.upsertPrinciple(upd, svc)
						}
						if braunBtn(c, pal, "pr-edit-"+pr.ID, "edit", "编辑", toneGhost, 24).Label("编辑准则 " + pr.Title).Clicked() {
							p.showAddPrinciple = true
							p.editPrincipleID = pr.ID
							p.prTitleBuf = pr.Title
							p.prCategoryBuf = pr.Category
							p.prStatementBuf = pr.Statement
							p.prRationaleBuf = pr.Rationale
						}
						if braunBtn(c, pal, "pr-del-"+pr.ID, "trash", "删除", toneDanger, 24).Label("删除准则 " + pr.Title).Clicked() {
							p.deletePrinciple(pr.ID, snap.activeRealmID, svc)
						}
					})
				})
			}
		})
	})
}

func (p *Page) renderCodexMemoriesCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, q string, svc ui.Services) {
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

	braunCard(c, pal, "codex-memories-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "记忆时间轴").FontSize(15).FontWeight(700).TextColor(pal.Ink)
					braunMonoBadge(c, fmt.Sprintf("%d 条", len(filtered)), pal.Blue, pal.BlueSoft)
				})
				ui.Text(c, "按时间沉淀决策节点、洞察、事件与偏好校准").FontSize(11.5).TextColor(pal.Muted)
			})
			addLbl := "新增记忆"
			if p.showAddCodexMem {
				addLbl = "收起"
			}
			if braunBtn(c, pal, "codex-add-mem-toggle", "plus", addLbl, toneNeutral, 28).Clicked() {
				p.showAddCodexMem = !p.showAddCodexMem
				if !p.showAddCodexMem {
					p.editMemID = ""
				}
			}
		})

		ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
			for _, k := range kinds {
				if braunFilterPill(c, pal, "codex-mem-k-"+k.id, k.label, p.codexMemKindFilter == k.id).Clicked() {
					p.codexMemKindFilter = k.id
				}
			}
		})

		if p.showAddCodexMem {
			braunSubCard(c, pal, "codex-mem-form", func() {
				ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
					for _, k := range kinds[1:] {
						if braunFilterPill(c, pal, "codex-mem-fk-"+k.id, k.label, p.codexMemKindBuf == k.id).Clicked() {
							p.codexMemKindBuf = k.id
						}
					}
				})
				braunInput(c, pal, "codex-mem-title", &p.codexMemTitleBuf, "记忆标题")
				braunTextArea(c, pal, "codex-mem-content", &p.codexMemContentBuf, "完整记录事实背景、结论或洞察…", 58)
				ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
					if braunBtn(c, pal, "codex-mem-cancel", "", "取消", toneNeutral, 26).Clicked() {
						p.showAddCodexMem = false
						p.editMemID = ""
					}
					if braunBtn(c, pal, "codex-mem-save", "check", "保存记忆", tonePrimary, 26).Clicked() && strings.TrimSpace(p.codexMemContentBuf) != "" {
						title := strings.TrimSpace(p.codexMemTitleBuf)
						content := strings.TrimSpace(p.codexMemContentBuf)
						if title == "" {
							title = truncateRunes(content, 28)
						}
						req := api.NoosphereCaptureRequest{
							ID:      p.editMemID,
							RealmID: snap.activeRealmID,
							Kind:    p.codexMemKindBuf,
							Title:   title,
							Content: content,
						}
						if p.editMemID != "" {
							p.updateMemory(req, svc)
						} else {
							p.captureMemory(req, svc)
						}
					}
				})
			})
		}

		if len(filtered) == 0 {
			ui.Box(c).FillWidth().Padding(18, 12).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
				ui.Text(c, "暂无匹配的记忆条目。").FontSize(12).TextColor(pal.Subtle)
			})
			return
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i, m := range filtered {
				if i >= 12 {
					break
				}
				m := m
				braunSubCard(c, pal, "codex-mem-"+m.ID, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						braunBadge(c, memoryKindLabel(m.Kind), pal.Blue, pal.BlueSoft)
						ui.Text(c, m.Title).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if m.Pinned {
							braunBadge(c, "置顶", nooGold(pal), nooGoldSoft(pal))
						}
						if m.CreatedAt != "" {
							ui.Text(c, formatCompactTime(m.CreatedAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).Shrink(0)
						}
					})
					if m.Content != "" {
						ui.Text(c, m.Content).FontSize(12).TextColor(pal.Muted).LineHeight(1.45)
					}
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						if m.RealmID != "" {
							braunMonoBadge(c, realmDisplayName(snap.overview.Realms, m.RealmID), pal.Subtle, pal.WellBg)
						}
						ui.Box(c).Grow(1)
						if braunBtn(c, pal, "mem-edit-"+m.ID, "edit", "编辑", toneGhost, 24).Label("编辑记忆 " + m.Title).Clicked() {
							p.showAddCodexMem = true
							p.editMemID = m.ID
							p.codexMemTitleBuf = m.Title
							p.codexMemKindBuf = m.Kind
							p.codexMemContentBuf = m.Content
						}
						if braunBtn(c, pal, "mem-del-"+m.ID, "trash", "删除", toneDanger, 24).Label("删除记忆 " + m.Title).Clicked() {
							p.deleteMemory(m.ID, snap.activeRealmID, svc)
						}
					})
				})
			}
		})
	})
}

func (p *Page) renderCodexKnowledgeCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, q string, svc ui.Services) {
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

	braunCard(c, pal, "codex-knowledge-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "经验库 (L2)").FontSize(15).FontWeight(700).TextColor(pal.Ink)
					braunMonoBadge(c, fmt.Sprintf("%d 条", len(filtered)), pal.Violet, pal.VioletSoft)
				})
				ui.Text(c, "结构化排障经验、复用模式与跨项目工程规范").FontSize(11.5).TextColor(pal.Muted)
			})
			addLbl := "新建经验"
			if p.showAddKnowledge {
				addLbl = "收起"
			}
			if braunBtn(c, pal, "codex-add-kn-toggle", "plus", addLbl, toneNeutral, 28).Clicked() {
				p.showAddKnowledge = !p.showAddKnowledge
				if !p.showAddKnowledge {
					p.editKnowledgeID = ""
				}
			}
		})

		ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
			for _, k := range kinds {
				if braunFilterPill(c, pal, "codex-kn-k-"+k.id, k.label, p.codexKnKindFilter == k.id).Clicked() {
					p.codexKnKindFilter = k.id
				}
			}
		})

		if p.showAddKnowledge {
			braunSubCard(c, pal, "codex-kn-form", func() {
				ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
					for _, k := range kinds[1:] {
						if braunFilterPill(c, pal, "codex-kn-fk-"+k.id, k.label, p.knKindBuf == k.id).Clicked() {
							p.knKindBuf = k.id
						}
					}
				})
				braunInput(c, pal, "codex-kn-title", &p.knTitleBuf, "经验标题（如：WASM 构建环境变量检查清单）")
				braunInput(c, pal, "codex-kn-summary", &p.knSummaryBuf, "L0 一句话摘要")
				braunTextArea(c, pal, "codex-kn-body", &p.knContentBuf, "详细步骤、前置条件与复现结论…", 62)
				ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
					if braunBtn(c, pal, "codex-kn-cancel", "", "取消", toneNeutral, 26).Clicked() {
						p.showAddKnowledge = false
						p.editKnowledgeID = ""
					}
					if braunBtn(c, pal, "codex-kn-save", "check", "保存经验", tonePrimary, 26).Clicked() && strings.TrimSpace(p.knTitleBuf) != "" {
						p.upsertKnowledge(api.NoosphereKnowledgeItem{
							ID:        p.editKnowledgeID,
							RealmID:   snap.activeRealmID,
							Kind:      p.knKindBuf,
							Title:     strings.TrimSpace(p.knTitleBuf),
							Summary:   strings.TrimSpace(p.knSummaryBuf),
							L0Summary: strings.TrimSpace(p.knSummaryBuf),
							Content:   strings.TrimSpace(p.knContentBuf),
							Body:      strings.TrimSpace(p.knContentBuf),
							Status:    "active",
						}, svc)
					}
				})
			})
		}

		if len(filtered) == 0 {
			ui.Box(c).FillWidth().Padding(18, 12).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
				ui.Text(c, "暂无匹配的 L2 经验条目，点击「新建经验」沉淀团队与个人可复用方法。").FontSize(12).TextColor(pal.Subtle)
			})
			return
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for _, k := range filtered {
				k := k
				expanded := p.knExpandedID == k.ID
				stLbl, stFg, stBg := statusColors(pal, firstNonEmpty(k.Status, "active"))

				braunSubCard(c, pal, "codex-kn-"+k.ID, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						braunBadge(c, knowledgeKindLabel(k.Kind), pal.Violet, pal.VioletSoft)
						ui.Text(c, k.Title).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						braunBadge(c, stLbl, stFg, stBg)
					})
					if sum := knowledgeSummaryText(k); sum != "" {
						ui.Text(c, sum).FontSize(12).TextColor(pal.Muted).LineHeight(1.44)
					}
					if expanded {
						if body := knowledgeBodyText(k); body != "" {
							ui.Box(c).FillWidth().Padding(8, 10).Radius(7).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
								ui.Text(c, body).FontSize(11.8).TextColor(pal.Ink).LineHeight(1.48)
							})
						}
					}
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						expLbl := "展开正文"
						if expanded {
							expLbl = "收起正文"
						}
						if braunBtn(c, pal, "kn-exp-"+k.ID, "", expLbl, toneGhost, 24).Clicked() {
							if expanded {
								p.knExpandedID = ""
							} else {
								p.knExpandedID = k.ID
							}
						}
						ui.Box(c).Grow(1)
						if braunBtn(c, pal, "kn-edit-"+k.ID, "edit", "编辑", toneGhost, 24).Label("编辑经验 " + k.Title).Clicked() {
							p.showAddKnowledge = true
							p.editKnowledgeID = k.ID
							p.knTitleBuf = k.Title
							p.knKindBuf = firstNonEmpty(k.Kind, "experience")
							p.knSummaryBuf = knowledgeSummaryText(k)
							p.knContentBuf = knowledgeBodyText(k)
						}
						if braunBtn(c, pal, "kn-del-"+k.ID, "trash", "删除", toneDanger, 24).Label("删除经验 " + k.Title).Clicked() {
							p.deleteKnowledge(k.ID, snap.activeRealmID, svc)
						}
					})
				})
			}
		})
	})
}

func (p *Page) renderCodexMountsCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, mounts []api.NoosphereToolMount, q string, svc ui.Services) {
	filtered := make([]api.NoosphereToolMount, 0, len(mounts))
	for _, m := range mounts {
		if q != "" {
			hay := strings.ToLower(m.ResourceName + " " + m.ConnectorName + " " + m.ConnectorID + " " + m.Autonomy)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, m)
	}

	braunCard(c, pal, "codex-mounts-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "工具挂载中心").FontSize(15).FontWeight(700).TextColor(pal.Ink)
					braunMonoBadge(c, fmt.Sprintf("%d 已挂载", len(filtered)), pal.Emerald, pal.EmeraldSoft)
				})
				ui.Text(c, "把邮箱、OA、飞书、Jira 等外部系统接入识海预审与感知管道").FontSize(11.5).TextColor(pal.Muted)
			})
			addLbl := "挂载新工具"
			if p.showAddMount {
				addLbl = "收起"
			}
			if braunBtn(c, pal, "codex-add-mount-toggle", "plus", addLbl, toneNeutral, 28).Clicked() {
				p.showAddMount = !p.showAddMount
				if p.showAddMount && p.newMountConnID == "" && len(snap.connectors) > 0 {
					p.newMountConnID = snap.connectors[0].ID
					p.newMountLabelBuf = snap.connectors[0].Name
				}
			}
		})

		if p.showAddMount {
			braunSubCard(c, pal, "codex-mount-form", func() {
				if len(snap.connectors) > 0 {
					ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
						for _, cn := range snap.connectors {
							cn := cn
							if braunFilterPill(c, pal, "mount-conn-"+cn.ID, firstNonEmpty(cn.Name, cn.ID), p.newMountConnID == cn.ID).Clicked() {
								p.newMountConnID = cn.ID
								p.newMountLabelBuf = firstNonEmpty(cn.Name, cn.ID)
							}
						}
					})
				}
				braunInput(c, pal, "mount-label-in", &p.newMountLabelBuf, "挂载显示名称（如：研发工单审批）")
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "自治等级").FontSize(11.5).TextColor(pal.Muted)
					for _, lvl := range []string{"L1", "L2", "L3"} {
						if braunFilterPill(c, pal, "mount-lvl-"+lvl, lvl, p.newMountAutonomy == lvl).Clicked() {
							p.newMountAutonomy = lvl
						}
					}
					ui.Box(c).Grow(1)
					if braunBtn(c, pal, "mount-save", "check", "保存挂载", tonePrimary, 26).Clicked() && strings.TrimSpace(p.newMountLabelBuf) != "" {
						p.upsertMount(api.NoosphereToolMount{
							RealmID:       snap.activeRealmID,
							ConnectorID:   firstNonEmpty(p.newMountConnID, "custom"),
							ConnectorName: firstNonEmpty(p.newMountConnID, "custom"),
							ResourceName:  strings.TrimSpace(p.newMountLabelBuf),
							Autonomy:      firstNonEmpty(p.newMountAutonomy, "L2"),
							Enabled:       true,
						}, svc)
						p.showAddMount = false
					}
				})
			})
		}

		if len(filtered) == 0 {
			ui.Box(c).FillWidth().Padding(16, 12).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
				ui.Text(c, "当前领域尚未挂载外部工具连接器。").FontSize(12).TextColor(pal.Subtle)
			})
			return
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for _, m := range filtered {
				m := m
				acc := pal.Subtle
				if m.Enabled {
					acc = pal.Emerald
				}
				braunAccentCard(c, pal, "codex-mount-"+m.ID, acc, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, firstNonEmpty(m.ResourceName, m.ConnectorName, m.ConnectorID)).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if m.Autonomy != "" {
							braunMonoBadge(c, m.Autonomy, pal.Orange, pal.OrangeSoft)
						}
						if m.Enabled {
							braunBadge(c, "运行中", pal.Emerald, pal.EmeraldSoft)
						} else {
							braunBadge(c, "已停用", pal.Subtle, pal.WellBg)
						}
					})
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						if m.ConnectorID != "" {
							braunMonoBadge(c, m.ConnectorID, pal.Subtle, pal.WellBg)
						}
						if m.UpdatedAt != "" {
							ui.Text(c, "更新 "+formatCompactTime(m.UpdatedAt)).FontSize(11).TextColor(pal.Subtle)
						}
						ui.Box(c).Grow(1)
						togLbl := "停用"
						if !m.Enabled {
							togLbl = "启用"
						}
						if braunBtn(c, pal, "mount-tog-"+m.ID, "", togLbl, toneNeutral, 24).Label(togLbl + "挂载 " + firstNonEmpty(m.ResourceName, m.ConnectorName)).Clicked() {
							upd := m
							upd.Enabled = !m.Enabled
							p.upsertMount(upd, svc)
						}
						if braunBtn(c, pal, "mount-del-"+m.ID, "trash", "移除", toneDanger, 24).Clicked() {
							p.deleteMount(m.ID, snap.activeRealmID, svc)
						}
					})
				})
			}
		})
	})
}

func (p *Page) renderCodexArchiveCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	braunCard(c, pal, "codex-archive-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			ui.Column(c).Grow(1).MinWidth(200).Gap(2).Children(func() {
				ui.Text(c, "档案与备份").FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
				ui.Text(c, fmt.Sprintf("全本地存储 · %d 节点 · %d 原则 · %d 记忆 · %d 经验", max(snap.overview.Stats.EntityCount, len(snap.overview.Entities)), max(snap.overview.Stats.PrincipleCount, len(snap.overview.Principles)), max(snap.overview.Stats.MemoryCount, len(snap.overview.Memories)), len(snap.knowledge))).FontSize(11.5).TextColor(pal.Muted)
			})
			if braunBtn(c, pal, "codex-export-json", "download", "导出 JSON", toneNeutral, 28).Clicked() {
				p.exportVault(c, "json", svc)
			}
			if braunBtn(c, pal, "codex-export-md", "file-text", "导出传记 MD", toneNeutral, 28).Clicked() {
				p.exportVault(c, "markdown", svc)
			}
		})
	})
}

// --- Async Codex Actions ---

func (p *Page) loadCapsulePreview(realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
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
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		cp := capResp
		p.capsulePreview = &cp
		p.mu.Unlock()
		p.notifyUI(svc)
	}()
}

func (p *Page) exportVault(c *ui.Context, format string, svc ui.Services) {
	if !canFetchClient(p.client) {
		raw, _ := json.MarshalIndent(p.snapshot().overview, "", "  ")
		copyWithToast(c, p.store, string(raw), "识海档案备份")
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
			svc.Invalidate()
			return
		}
		out := res.Markdown
		if out == "" && res.Vault != nil {
			b, _ := json.MarshalIndent(res.Vault, "", "  ")
			out = string(b)
		}
		if out != "" {
			svc.WriteClipboard(out)
		}
		if p.store != nil {
			p.store.PushToast("已导出识海档案并复制到剪贴板", state.ToastSuccess, 3*time.Second)
		}
		svc.Invalidate()
	}()
}

func (p *Page) upsertPrinciple(pr api.NoospherePrinciple, svc ui.Services) {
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
		p.notifyUI(svc)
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
			svc.Invalidate()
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
		p.loadOverview(pr.RealmID, svc)
	}()
}

func (p *Page) deletePrinciple(id, realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoospherePrinciple(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除准则失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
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
		p.loadOverview(realmID, svc)
	}()
}

func (p *Page) updateMemory(req api.NoosphereCaptureRequest, svc ui.Services) {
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
		p.notifyUI(svc)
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
			svc.Invalidate()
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
		p.loadOverview(req.RealmID, svc)
	}()
}

func (p *Page) deleteMemory(id, realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoosphereMemory(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除记忆失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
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
		p.loadOverview(realmID, svc)
	}()
}

func (p *Page) upsertKnowledge(item api.NoosphereKnowledgeItem, svc ui.Services) {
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
		p.notifyUI(svc)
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
			svc.Invalidate()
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
		p.loadCodex(item.RealmID, svc)
	}()
}

func (p *Page) deleteKnowledge(id, realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoosphereKnowledge(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除经验失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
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
		p.loadCodex(realmID, svc)
	}()
}

func (p *Page) upsertMount(mount api.NoosphereToolMount, svc ui.Services) {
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
		p.notifyUI(svc)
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
			svc.Invalidate()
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
		p.notifyUI(svc)
	}()
}

func (p *Page) deleteMount(id, realmID string, svc ui.Services) {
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
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoosphereToolMount(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("移除挂载失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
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
		p.loadCodex(realmID, svc)
	}()
}
