package noosphere

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

// --- Sub-Tab 4: 私人书房 (1:1 StudyShelf.tsx) ---

var studyRunStates = map[string]string{
	"running":   "进行中",
	"completed": "已结束",
	"cancelled": "已中止",
	"failed":    "失败",
	"discarded": "未保留结果",
	"uncertain": "结果未知，未重试",
}

var studyToolNames = map[string]string{
	"search":  "公开检索",
	"latest":  "查阅成果",
	"formula": "公式试算",
	"extract": "文本提取",
	"recall":  "域内核实",
}

var selfApprovalShortLabels = map[string]string{
	"read_only":   "只读思考",
	"auto":        "工作区读写",
	"full_access": "完全访问",
}

func (p *Page) renderSelfStudySection(c *ui.Context, _ theme.Palette, ns nsPalette, snap pageSnapshot, svc ui.Services) {
	selfData := snap.selfState
	act := selfData.Activity
	busy := snap.loadingSelf || snap.busyAction != ""

	ui.Column(c.Key("ns-study-root")).FillWidth().Gap(18).Children(func() {
		if snap.selfActionErr != "" {
			nsBanner(c, ns, snap.selfActionErr, "error")
		}
		if act == nil {
			ui.Box(c).
				FillWidth().
				Padding(18, 0).
				BorderWidth(1, 0, 0, 0).
				BorderColor(ns.hairlineSoft).
				Children(func() {
					ui.Text(c, "请先在「自我认识」或「边界设置」中启用本机心室。").FontSize(13).TextColor(ns.inkSoft)
				})
			return
		}

		books := selfData.Books
		isNativeAgent := strings.TrimSpace(act.AgentID) != ""
		permLbl := selfApprovalShortLabels[act.ApprovalMode]
		if permLbl == "" {
			permLbl = "工作区读写"
		}
		studyDisabled := busy || (selfData.Paused && !act.Study)
		expDisabled := busy || (selfData.Paused && !act.Experiments)

		// Section header
		ui.Row(c).FillWidth().AlignItems(ui.Baseline).Gap(12).Wrap().Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, "STUDY").Font("monospace").FontSize(11.5).FontWeight(580).TextColor(ns.gold).SingleLine()
				ui.Text(c, "私人书房").FontSize(18).FontWeight(630).TextColor(ns.ink).SingleLine()
				nsPill(c, ns, fmt.Sprintf("%d / 32 份", len(books)), nsPillDefault, true)
			})
			ui.Box(c).Grow(1)
			ui.Text(c, "本机保存 · 关闭创作不删旧稿").Font("monospace").FontSize(11.5).TextColor(ns.inkSoft).SingleLine()
		})

		// Study / Experiments switches
		if act.Enabled {
			ui.Column(c).FillWidth().Children(func() {
				studyDesc := "沿用每日轮次预算；联网需逐课题授权，不修改项目文件。"
				if isNativeAgent {
					agName := act.AgentName
					if agName == "" {
						agName = act.AgentKind
					}
					studyDesc = fmt.Sprintf("遵循边界设置中的 Agent 平台权限（%s · %s），可在私有书房内自主调研、编写代码与运行验证；不修改无关生产项目。", agName, permLbl)
				}
				nsSwitchRow(c, ns, "ns-study-toggle", "允许自主研究和创作", studyDesc, act.Study, studyDisabled, false, func(next bool) {
					action := "stop_study"
					msg := "已关闭自主研究和创作"
					if next {
						action = "allow_study"
						msg = "已开启自主研究和创作"
					}
					p.dispatchSelfAction(map[string]any{"action": action, "revision": selfData.Revision}, msg, snap.activeRealmID, false, svc)
				})

				if act.Study && !isNativeAgent {
					nsSwitchRow(c, ns, "ns-exp-toggle", "允许受限原型实验", "仅内存试算 x、y 四则表达式或正则提取，不执行脚本或访问网络。", act.Experiments, expDisabled, true, func(next bool) {
						action := "stop_experiments"
						msg := "已关闭受限原型实验"
						if next {
							action = "allow_experiments"
							msg = "已开启受限原型实验"
						}
						p.dispatchSelfAction(map[string]any{"action": action, "revision": selfData.Revision}, msg, snap.activeRealmID, false, svc)
					})
				}
			})
		}

		// Agent runs disclosure
		if len(act.AgentRuns) > 0 {
			summary := fmt.Sprintf("私人 Agent · 最近 %d 次复核记录", len(act.AgentRuns))
			p.renderDisclosure(c, ns, "ns-study-agent-runs", summary, p.studyRunsOpen, func(next bool) {
				p.studyRunsOpen = next
			}, func() {
				topicTitles := make(map[string]string, len(act.Topics))
				for _, t := range act.Topics {
					topicTitles[t.ID] = t.Title
				}
				for _, run := range act.AgentRuns {
					tTitle := topicTitles[run.TopicID]
					if tTitle == "" {
						tTitle = "已移除课题"
					}
					stLbl := studyRunStates[run.State]
					if stLbl == "" {
						stLbl = run.State
					}
					line := fmt.Sprintf("%s · 第 %d 代 · %s · %s · 预留 %d 轮", formatSelfDateTime(run.StartedAt), run.Generation, tTitle, stLbl, run.Requests)
					if run.Tool != "" {
						tl := studyToolNames[run.Tool]
						if tl == "" {
							tl = run.Tool
						}
						line += " · " + tl
					}
					ui.Text(c, line).Font("monospace").FontSize(12).TextColor(ns.inkMuted).LineHeight(1.55)
				}
			})
		}

		// Books 2-column gallery catalog & reader
		if len(books) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(18, 0).
				BorderWidth(1, 0, 0, 0).
				BorderColor(ns.hairlineSoft).
				Children(func() {
					ui.Text(c, "书房暂无成果。开启自主研究后，识海整理的笔记与试算将陈列于此。").FontSize(13).TextColor(ns.inkSoft)
				})
			return
		}

		var activeBook *api.NoosphereSelfBook
		for i := range books {
			if books[i].ID == p.studySelectedID {
				activeBook = &books[i]
				break
			}
		}

		ui.Row(c.Key("ns-study-split")).
			FillWidth().
			MinHeight(360).
			BorderWidth(1, 0, 0, 0).
			BorderColor(ns.hairline).
			AlignItems(ui.Stretch).
			Children(func() {
				// Left catalog column (290px)
				ui.Column(c.Key("ns-study-catalog")).
					Width(290).
					Padding(0, 18, 0, 0).
					BorderWidth(0, 1, 0, 0).
					BorderColor(ns.hairline).
					Shrink(0).
					Children(func() {
						for idx, bk := range books {
							bk := bk
							isOpen := p.studySelectedID == bk.ID
							row := ui.ButtonBase(c.Key("ns-book-item-"+bk.ID)).
								FillWidth().
								Padding(13, 10).
								BorderWidth(0, 0, 1, 2).
								BorderColor(ns.hairlineSoft).
								Cursor(ui.CursorPointer).
								Role(ui.RoleButton).
								Label(bk.Title)
							if isOpen {
								row.Background(ns.subtle).BorderColor(ns.hairlineSoft)
							} else if row.Hovered() {
								row.Background(ns.subtle)
							}
							row.Children(func() {
								if isOpen {
									ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).Width(2).Background(ns.gold)
								}
								ui.Column(c).FillWidth().Gap(4).Children(func() {
									ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Baseline).Children(func() {
										ui.Text(c, fmt.Sprintf("%02d", idx+1)).Font("monospace").FontSize(11.5).FontWeight(560).TextColor(ns.gold).SingleLine()
										title := bk.Title
										if bk.Kept {
											title = "已保留 · " + title
										}
										ui.Text(c, title).Grow(1).MinWidth(0).FontSize(14).FontWeight(620).LineHeight(1.4).TextColor(ns.ink)
									})
									meta := fmt.Sprintf("%s · %s", bk.Status, formatSelfDate(bk.CreatedAt))
									ui.Text(c, meta).Font("monospace").FontSize(11).TextColor(ns.inkSoft).SingleLine()
								})
							})
							if row.Clicked() {
								if isOpen {
									p.studySelectedID = ""
								} else {
									p.studySelectedID = bk.ID
									p.studyConfirmDelID = ""
									p.studyTryInput = ""
									p.mu.Lock()
									p.selfStudyTryResult = ""
									p.selfStudyTryErr = ""
									p.mu.Unlock()
									p.ensureStudyArtifactLoaded(bk.ID, snap, svc)
								}
							}
						}
					})

				// Right reader pane
				ui.Column(c.Key("ns-study-reader")).
					Grow(1).
					MinWidth(0).
					Padding(18, 0, 8, 28).
					Gap(14).
					Children(func() {
						if activeBook == nil {
							ui.Text(c, "选择左侧目录中的任意一份书房成果，阅读完整笔记、原型代码、实测输出或来源摘录。").
								FontSize(13).LineHeight(1.6).TextColor(ns.inkMuted)
							return
						}
						p.renderStudyArtifactReader(c, ns, snap, *activeBook, busy, svc)
					})
			})
	})
}

func (p *Page) ensureStudyArtifactLoaded(bookID string, snap pageSnapshot, svc ui.Services) {
	if bookID == "" || !canFetchClient(p.client) {
		return
	}
	if _, ok := snap.selfStudyCache[bookID]; ok {
		return
	}
	if snap.selfStudyLoading[bookID] {
		return
	}
	p.mu.Lock()
	if p.selfStudyLoading == nil {
		p.selfStudyLoading = make(map[string]bool)
	}
	if p.selfStudyLoading[bookID] {
		p.mu.Unlock()
		return
	}
	p.selfStudyLoading[bookID] = true
	delete(p.selfStudyErr, bookID)
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		doc, raw, err := p.client.GetNoosphereStudyArtifact(ctx, bookID)
		p.mu.Lock()
		delete(p.selfStudyLoading, bookID)
		if err != nil {
			if p.selfStudyErr == nil {
				p.selfStudyErr = make(map[string]string)
			}
			p.selfStudyErr[bookID] = err.Error()
		} else {
			if p.selfStudyCache == nil {
				p.selfStudyCache = make(map[string]api.NoosphereStudyArtifact)
			}
			if p.selfStudyRaw == nil {
				p.selfStudyRaw = make(map[string][]byte)
			}
			p.selfStudyCache[bookID] = doc
			p.selfStudyRaw[bookID] = raw
			delete(p.selfStudyErr, bookID)
		}
		p.mu.Unlock()
		p.notifyUI(svc)
	}()
}

func (p *Page) renderStudyArtifactReader(c *ui.Context, ns nsPalette, snap pageSnapshot, book api.NoosphereSelfBook, busy bool, svc ui.Services) {
	p.ensureStudyArtifactLoaded(book.ID, snap, svc)

	if errMsg := snap.selfStudyErr[book.ID]; errMsg != "" {
		nsBanner(c, ns, "文件已变化或授权失效，无法预览。", "error")
		return
	}
	doc, ok := snap.selfStudyCache[book.ID]
	if !ok {
		ui.Text(c, "正在校验成果…").FontSize(12.5).TextColor(ns.inkMuted)
		return
	}

	selfData := snap.selfState
	act := selfData.Activity
	canTry := act != nil && act.Enabled && act.Study && (act.Experiments || strings.TrimSpace(act.AgentID) != "") &&
		!selfData.Paused && (doc.Kind == "formula" || doc.Kind == "extract")

	ui.Column(c.Key("ns-study-doc-"+book.ID)).FillWidth().Gap(14).Children(func() {
		// Title & metadata
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			ui.Text(c, doc.Title).FontSize(20).FontWeight(650).LineHeight(1.35).TextColor(ns.ink)
			srcText := "课题或合成样例"
			if doc.PublicQuery != "" {
				srcText = "公开检索：" + doc.PublicQuery
			} else if len(doc.Sources) > 0 {
				srcText = "依据：" + strings.Join(doc.Sources, "、")
			} else {
				srcText = "依据：" + srcText
			}
			ui.Text(c, fmt.Sprintf("模型：%s · %s", doc.Model, srcText)).Font("monospace").FontSize(11.5).TextColor(ns.inkSoft)
		})

		// Method body
		if strings.TrimSpace(doc.Method) != "" {
			ui.Text(c, doc.Method).FontSize(14).LineHeight(1.78).TextColor(ns.inkBody)
		}

		// Limits callout
		if strings.TrimSpace(doc.Limits) != "" {
			nsCallout(c, ns, "适用局限", "局限："+doc.Limits, false)
		}

		// Expandable references
		for i, ref := range doc.References {
			ref := ref
			refKey := fmt.Sprintf("%s-ref-%d", book.ID, i)
			sum := fmt.Sprintf("[%d] %s · %s", i+1, ref.Title, formatSelfDateTime(ref.FetchedAt))
			p.renderDisclosure(c, ns, "ns-ref-"+refKey, sum, p.studyRefOpen[refKey], func(next bool) {
				p.studyRefOpen[refKey] = next
			}, func() {
				ui.Text(c, "原文摘录："+ref.Quote).FontSize(12.5).LineHeight(1.6).TextColor(ns.inkMuted)
				ui.Text(c, ref.URL).Font("monospace").FontSize(11).TextColor(ns.inkSoft)
				ui.Text(c, "摘录 SHA-256："+ref.ExcerptSHA256).Font("monospace").FontSize(11).TextColor(ns.inkSoft)
			})
		}

		// Public page excerpt
		if strings.TrimSpace(doc.Page) != "" {
			txt := "公开资料：" + doc.Page
			if strings.TrimSpace(doc.Excerpt) != "" {
				txt += "\n" + doc.Excerpt
			}
			nsKVBox(c, ns, txt)
		}

		// Program code block
		if strings.TrimSpace(doc.Program) != "" {
			ui.Box(c).
				FillWidth().
				Padding(12, 14).
				Radius(4).
				Background(ns.subtle).
				Border(1, ns.hairline).
				Children(func() {
					ui.Text(c, doc.Program).Font("monospace").FontSize(12).LineHeight(1.6).TextColor(ns.ink)
				})
		}

		// Output block
		if strings.TrimSpace(doc.Output) != "" {
			ui.Column(c).FillWidth().Gap(5).Children(func() {
				ui.Text(c, "实测输出").FontSize(12).FontWeight(600).TextColor(ns.ink)
				ui.Box(c).
					FillWidth().
					Padding(12, 14).
					Radius(4).
					Background(ns.subtle).
					Border(1, ns.hairline).
					Children(func() {
						ui.Text(c, doc.Output).Font("monospace").FontSize(12).LineHeight(1.6).TextColor(ns.ink)
					})
			})
		}

		// Prototype cases
		if len(doc.Cases) > 0 {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for i, tc := range doc.Cases {
					actual := "未运行"
					if i < len(doc.Results) {
						if enc, err := json.Marshal(doc.Results[i]); err == nil {
							actual = string(enc)
						} else {
							actual = doc.Results[i]
						}
					}
					wantEnc := tc.Want
					if enc, err := json.Marshal(tc.Want); err == nil {
						wantEnc = string(enc)
					}
					line := fmt.Sprintf("输入 %s · 预期 %s · 实际 %s", tc.Input, wantEnc, actual)
					ui.Box(c).
						FillWidth().
						Padding(8, 0).
						BorderWidth(1, 0, 0, 0).
						BorderColor(ns.hairlineSoft).
						Children(func() {
							ui.Text(c, line).Font("monospace").FontSize(12).TextColor(ns.inkBody)
						})
				}
			})
		}

		// Interactive trial box (formula / extract)
		if canTry {
			runTrial := func() {
				if snap.selfStudyTryBusy || !canFetchClient(p.client) {
					return
				}
				val := p.studyTryInput
				p.mu.Lock()
				p.selfStudyTryBusy = true
				p.selfStudyTryErr = ""
				p.selfStudyTryResult = ""
				p.mu.Unlock()
				go func() {
					ctx, cancel := apiCtx()
					defer cancel()
					res, err := p.client.TryNoosphereStudyArtifact(ctx, book.ID, val)
					p.mu.Lock()
					p.selfStudyTryBusy = false
					if err != nil {
						p.selfStudyTryErr = "无法运行，请检查输入和实验授权。"
					} else {
						if res == "" {
							res = "未匹配"
						}
						p.selfStudyTryResult = res
					}
					p.mu.Unlock()
					p.notifyUI(svc)
				}()
			}

			ui.Column(c).
				FillWidth().
				Padding(14, 16).
				Radius(4).
				Background(ns.subtle).
				Border(1, ns.hairline).
				Gap(10).
				Children(func() {
					lbl := "待提取文本"
					if doc.Kind == "formula" {
						lbl = "试算输入（x,y）"
					}
					ui.Text(c, lbl).FontSize(12).FontWeight(600).TextColor(ns.ink)
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						inp := nsInput(c, ns, "ns-study-try-input-"+book.ID, &p.studyTryInput, lbl)
						inp.Grow(1).MinWidth(0)
						if inp.Submitted() {
							runTrial()
						}
						btnLbl := "本机试跑"
						if snap.selfStudyTryBusy {
							btnLbl = "运行中…"
						}
						tryBtn := nsButton(c, ns, "ns-study-try-run-"+book.ID, "", btnLbl, nsBtnPrimary, false, snap.selfStudyTryBusy)
						if !snap.selfStudyTryBusy && tryBtn.Clicked() {
							runTrial()
						}
					})
					if snap.selfStudyTryResult != "" {
						nsBanner(c, ns, "结果："+snap.selfStudyTryResult, "status")
					}
					if snap.selfStudyTryErr != "" {
						nsBanner(c, ns, snap.selfStudyTryErr, "error")
					}
				})
		}

		// SHA-256 chip (align-self: flex-start)
		ui.Row(c).FillWidth().Children(func() {
			ui.Row(c).
				Padding(5, 10).
				Gap(6).
				Radius(4).
				Background(ns.subtle).
				Border(1, ns.hairline).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					if ic := theme.Icon("shield-check"); ic != nil {
						ui.Icon(c, ic).FontSize(13).TextColor(ns.inkMuted).Shrink(0)
					}
					ui.Text(c, "SHA-256："+book.SHA256).Font("monospace").FontSize(11).TextColor(ns.inkMuted).SingleLine()
				})
		})

		// Footer actions: 保留/取消保留, 导出 JSON, 2-step 删除
		ui.Row(c).FillWidth().Padding(8, 0, 0, 0).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
			keepLbl := "保留"
			if book.Kept {
				keepLbl = "取消保留"
			}
			keepBtn := nsButton(c, ns, "ns-study-keep-"+book.ID, "", keepLbl, nsBtnNeutral, true, busy)
			if !busy && keepBtn.Clicked() {
				p.dispatchSelfAction(map[string]any{
					"action":      "keep_artifact",
					"revision":    selfData.Revision,
					"artifact_id": book.ID,
				}, "已更新书房保留状态", snap.activeRealmID, false, svc)
			}

			expBtn := nsButton(c, ns, "ns-study-export-"+book.ID, "", "导出 JSON", nsBtnNeutral, true, false)
			if expBtn.Clicked() {
				p.mu.RLock()
				raw := append([]byte(nil), p.selfStudyRaw[book.ID]...)
				p.mu.RUnlock()
				if len(raw) == 0 {
					raw, _ = json.MarshalIndent(doc, "", "  ")
				}
				if len(raw) > 0 {
					copyWithToast(c, p.store, string(raw), fmt.Sprintf(" study-%s.json 内容", book.ID))
				}
			}

			ui.Box(c).Grow(1)

			if !book.Kept {
				confirming := p.studyConfirmDelID == book.ID
				delLbl := "删除"
				if confirming {
					delLbl = "确认删除本机文件"
				}
				delBtn := nsButton(c, ns, "ns-study-del-"+book.ID, "", delLbl, nsBtnDanger, true, busy)
				if !busy && delBtn.Clicked() {
					if confirming {
						p.studyConfirmDelID = ""
						p.studySelectedID = ""
						p.dispatchSelfAction(map[string]any{
							"action":      "delete_artifact",
							"revision":    selfData.Revision,
							"artifact_id": book.ID,
						}, "已删除书房成果", snap.activeRealmID, false, svc)
					} else {
						p.studyConfirmDelID = book.ID
					}
				}
				if confirming {
					cancelBtn := nsButton(c, ns, "ns-study-del-cancel-"+book.ID, "", "取消删除", nsBtnGhost, true, false)
					if cancelBtn.Clicked() {
						p.studyConfirmDelID = ""
					}
				}
			}
		})
	})
}

// --- Reusable Inline ResearchTopic Widget (1:1 StudyShelf.tsx ResearchTopic) ---

func (p *Page) renderResearchTopic(
	c *ui.Context,
	ns nsPalette,
	topic api.NoosphereSelfTopic,
	revision int,
	canEnableAgent, busy bool,
	realmID string,
	svc ui.Services,
) {
	if topic.Research {
		summary := "默认允许自主复核"
		if topic.PublicQuery != "" {
			summary = "公开检索：" + topic.PublicQuery
		} else if topic.Page != "" {
			summary = topic.Page
		}
		ui.Row(c.Key("ns-res-active-"+topic.ID)).
			FillWidth().
			Padding(10, 0, 10, 14).
			BorderWidth(0, 0, 0, 2).
			BorderColor(ns.hairline).
			Gap(10).
			AlignItems(ui.Center).
			Wrap().
			Children(func() {
				nsPill(c, ns, "研究课题 · "+summary, nsPillGold, false)
				ui.Box(c).Grow(1)
				stopBtn := nsButton(c, ns, "ns-res-stop-"+topic.ID, "", "停止研究，保留惦记", nsBtnNeutral, true, busy)
				if !busy && stopBtn.Clicked() {
					payload := map[string]any{
						"action":   "stop_research",
						"topic_id": topic.ID,
						"revision": revision,
					}
					if topic.AgentSession != "" {
						payload["agent_session"] = topic.AgentSession
					}
					p.dispatchSelfAction(payload, "已停止研究并保留惦记", realmID, false, svc)
				}
			})
		return
	}

	if !p.flowResearchOpen[topic.ID] {
		openBtn := nsButton(c, ns, "ns-res-open-"+topic.ID, "flask", "设为研究课题", nsBtnNeutral, true, busy)
		if !busy && openBtn.Clicked() {
			p.flowResearchOpen[topic.ID] = true
		}
		return
	}

	terms := p.flowResearchQuery[topic.ID]
	pageURL := p.flowResearchPage[topic.ID]

	ui.Column(c.Key("ns-res-form-"+topic.ID)).
		FillWidth().
		Padding(12, 0, 12, 16).
		BorderWidth(0, 0, 0, 2).
		BorderColor(ns.hairline).
		Gap(10).
		Children(func() {
			if canEnableAgent {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, "授权公开检索词（可选）").FontSize(12).FontWeight(600).TextColor(ns.ink)
					inp := nsInput(c, ns, "ns-res-terms-"+topic.ID, &terms, "例如：HTTP Cache-Control")
					inp.FillWidth()
					p.flowResearchQuery[topic.ID] = terms
					ui.Text(c, "只填 2–64 个公开字符，不含姓名或内部项目。原样发送至 MDN / 维基百科，每站最多读一页。").FontSize(11.5).TextColor(ns.inkMuted)
				})
			}

			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "授权公开页面（可选）").FontSize(12).FontWeight(600).TextColor(ns.ink)
				inp := nsInput(c, ns, "ns-res-page-"+topic.ID, &pageURL, "https://go.dev/doc/...")
				inp.FillWidth()
				p.flowResearchPage[topic.ID] = pageURL
				ui.Text(c, "留空时不联网。仅支持白名单公开文档 HTTPS 正文页，不含查询参数。").FontSize(11.5).TextColor(ns.inkMuted)
			})

			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				cleanTerms := strings.TrimSpace(terms)
				cleanPage := strings.TrimSpace(pageURL)
				if cleanTerms != "" {
					canSearch := !busy && canEnableAgent && len([]rune(cleanTerms)) >= 2
					btn := nsButton(c, ns, "ns-res-search-"+topic.ID, "", "授权检索并对照来源", nsBtnPrimary, true, !canSearch)
					if canSearch && btn.Clicked() {
						p.flowResearchOpen[topic.ID] = false
						p.flowResearchQuery[topic.ID] = ""
						p.flowResearchPage[topic.ID] = ""
						p.dispatchSelfAction(map[string]any{
							"action":       "search",
							"topic_id":     topic.ID,
							"revision":     revision,
							"public_query": cleanTerms,
						}, "已授权公开检索并启动研究", realmID, false, svc)
					}
				} else {
					btnLbl := "仅用已有资料研究"
					if cleanPage != "" {
						btnLbl = "授权此页并开始研究"
					}
					btn := nsButton(c, ns, "ns-res-start-"+topic.ID, "", btnLbl, nsBtnPrimary, true, busy)
					if !busy && btn.Clicked() {
						p.flowResearchOpen[topic.ID] = false
						p.flowResearchQuery[topic.ID] = ""
						p.flowResearchPage[topic.ID] = ""
						p.dispatchSelfAction(map[string]any{
							"action":   "research",
							"topic_id": topic.ID,
							"revision": revision,
							"page":     cleanPage,
						}, "已设为研究课题", realmID, false, svc)
					}
				}

				cancelBtn := nsButton(c, ns, "ns-res-cancel-"+topic.ID, "", "取消", nsBtnGhost, true, false)
				if cancelBtn.Clicked() {
					p.flowResearchOpen[topic.ID] = false
					p.flowResearchQuery[topic.ID] = ""
					p.flowResearchPage[topic.ID] = ""
				}
			})
		})
}

// --- Reusable Inline TopicFeedback Widget (1:1 TopicFeedback.tsx) ---

func (p *Page) renderTopicFeedback(
	c *ui.Context,
	ns nsPalette,
	stateKey string,
	topic api.NoosphereSelfTopic,
	messageID string,
	revision int,
	busy bool,
	realmID string,
	svc ui.Services,
) {
	open := p.flowFeedbackOpen[stateKey]
	p.renderDisclosure(c, ns, "ns-fb-"+stateKey, "调整关注或纠正判断", open, func(next bool) {
		p.flowFeedbackOpen[stateKey] = next
	}, func() {
		sendFeedback := func(kind, correction string) {
			payload := map[string]any{
				"action":   "feedback",
				"feedback": kind,
				"topic_id": topic.ID,
				"revision": revision,
			}
			if messageID != "" {
				payload["message_id"] = messageID
			}
			if kind == "correct" {
				payload["correction"] = strings.TrimSpace(correction)
			}
			p.dispatchSelfAction(payload, "已更新这条惦记", realmID, false, svc)
			if kind == "correct" {
				p.flowFeedbackText[stateKey] = ""
				p.flowFeedbackOpen[stateKey] = false
			}
		}

		ui.Text(c, fmt.Sprintf("只影响「%s」的心室复看，不修改身份、原则或工具权限。可在心室撤回。", topic.Title)).
			FontSize(12).TextColor(ns.inkMuted).LineHeight(1.5)

		ui.Row(c).Gap(8).Wrap().Children(func() {
			fStyle := nsBtnNeutral
			fLbl := "长期关注"
			fAct := "follow"
			if topic.Follow {
				fStyle = nsBtnActiveGold
				fLbl = "取消长期关注"
				fAct = "unfollow"
			}
			fBtn := nsButton(c, ns, "ns-fb-follow-"+stateKey, "", fLbl, fStyle, true, busy)
			if !busy && fBtn.Clicked() {
				sendFeedback(fAct, "")
			}

			aStyle := nsBtnNeutral
			aLbl := "只在聊到时提"
			if topic.RealmID != "" {
				aLbl = "不单独提醒"
			}
			aAct := "less"
			if topic.AsideOnly {
				aStyle = nsBtnActiveGold
				aLbl = "恢复正常交流"
				aAct = "normal"
			}
			aBtn := nsButton(c, ns, "ns-fb-aside-"+stateKey, "", aLbl, aStyle, true, busy)
			if !busy && aBtn.Clicked() {
				sendFeedback(aAct, "")
			}
		})

		corrText := p.flowFeedbackText[stateKey]
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "纠正判断 · "+topic.Title).FontSize(12).FontWeight(600).TextColor(ns.ink)
			nsTextArea(c, ns, "ns-fb-text-"+stateKey, &corrText, "写下你的更正，下次复看以此为准…", 60)
			p.flowFeedbackText[stateKey] = corrText
			ui.Text(c, "保存后清除旧判断和未发草稿，下次复看以你的更正为准。不会发送聊天消息。").FontSize(11.5).TextColor(ns.inkMuted)
		})

		ui.Row(c).Gap(8).Wrap().Children(func() {
			canSave := !busy && strings.TrimSpace(corrText) != ""
			saveBtn := nsButton(c, ns, "ns-fb-save-"+stateKey, "", "保存更正", nsBtnPrimary, true, !canSave)
			if canSave && saveBtn.Clicked() {
				sendFeedback("correct", corrText)
			}
			if topic.Correction != "" {
				wdBtn := nsButton(c, ns, "ns-fb-withdraw-"+stateKey, "", "撤回更正", nsBtnNeutral, true, busy)
				if !busy && wdBtn.Clicked() {
					sendFeedback("withdraw", "")
				}
			}
		})
	})
}

func newSelfCommandID() string {
	return fmt.Sprintf("cmd-self-%d", time.Now().UnixNano())
}
