package noosphere

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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

func (p *Page) renderSelfStudySection(_ theme.Palette, ns nsPalette, snap pageSnapshot) {
	selfData := snap.selfState
	act := selfData.Activity
	busy := snap.loadingSelf || snap.busyAction != ""

	ui.Column().Key("ns-study-root").Style(s.Width(s.Fill), s.Gap(18)).Children(func() {
		if snap.selfActionErr != "" {
			nsBanner(ns, snap.selfActionErr, "error")
		}
		if act == nil {
			ui.Box().
				Style(s.Width(s.Fill), s.Padding(18, 0), s.BorderColor(ns.hairlineSoft), s.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					ui.Text("请先在「自我认识」或「边界设置」中启用本机心室。").Style(s.FontSize(13), s.TextColor(ns.inkSoft))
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
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Baseline)).Children(func() {
				ui.Text("STUDY").Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(580), s.TextColor(ns.gold), s.SingleLine(true))
				ui.Text("私人书房").Style(s.FontSize(18), s.FontWeight(630), s.TextColor(ns.ink), s.SingleLine(true))
				nsPill(ns, fmt.Sprintf("%d / 32 份", len(books)), nsPillDefault, true)
			})
			ui.Box().Style(s.Grow(1))
			ui.Text("本机保存 · 关闭创作不删旧稿").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkSoft), s.SingleLine(true))
		})

		// Study / Experiments switches
		if act.Enabled {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				studyDesc := "沿用每日轮次预算；联网需逐课题授权，不修改项目文件。"
				if isNativeAgent {
					agName := act.AgentName
					if agName == "" {
						agName = act.AgentKind
					}
					studyDesc = fmt.Sprintf("遵循边界设置中的 Agent 平台权限（%s · %s），可在私有书房内自主调研、编写代码与运行验证；不修改无关生产项目。", agName, permLbl)
				}
				nsSwitchRow(ns, "ns-study-toggle", "允许自主研究和创作", studyDesc, act.Study, studyDisabled, false, func(next bool) {
					action := "stop_study"
					msg := "已关闭自主研究和创作"
					if next {
						action = "allow_study"
						msg = "已开启自主研究和创作"
					}
					p.dispatchSelfAction(map[string]any{"action": action, "revision": selfData.Revision}, msg, snap.activeRealmID, false)
				})

				if act.Study && !isNativeAgent {
					nsSwitchRow(ns, "ns-exp-toggle", "允许受限原型实验", "仅内存试算 x、y 四则表达式或正则提取，不执行脚本或访问网络。", act.Experiments, expDisabled, true, func(next bool) {
						action := "stop_experiments"
						msg := "已关闭受限原型实验"
						if next {
							action = "allow_experiments"
							msg = "已开启受限原型实验"
						}
						p.dispatchSelfAction(map[string]any{"action": action, "revision": selfData.Revision}, msg, snap.activeRealmID, false)
					})
				}
			})
		}

		// Agent runs disclosure
		if len(act.AgentRuns) > 0 {
			summary := fmt.Sprintf("私人 Agent · 最近 %d 次复核记录", len(act.AgentRuns))
			p.renderDisclosure(ns, "ns-study-agent-runs", summary, p.studyRunsOpen, func(next bool) {
				p.studyRunsOpen = next
				p.bump()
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
					ui.Text(line).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(ns.inkMuted), s.LineHeight(1.55))
				}
			})
		}

		// Books 2-column gallery catalog & reader
		if len(books) == 0 {
			ui.Box().
				Style(s.Width(s.Fill), s.Padding(18, 0), s.BorderColor(ns.hairlineSoft), s.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					ui.Text("书房暂无成果。开启自主研究后，识海整理的笔记与试算将陈列于此。").Style(s.FontSize(13), s.TextColor(ns.inkSoft))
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

		ui.Row().Key("ns-study-split").
			Style(s.Width(s.Fill), s.MinHeight(360), s.BorderColor(ns.hairline), s.Align(s.Stretch), s.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				// Left catalog column (290px)
				ui.Column().Key("ns-study-catalog").
					Style(s.Width(290), s.Padding(0, 18, 0, 0), s.BorderColor(ns.hairline), s.NoShrink(true), s.BorderWidth(0, 1, 0, 0)).
					Children(func() {
						for idx, bk := range books {
							bk := bk
							isOpen := p.studySelectedID == bk.ID
							rowAttrs := []s.Attr{
								s.Width(s.Fill),
								s.Padding(13, 10),
								s.BorderColor(ns.hairlineSoft),
								s.Cursor(s.CursorPointer),
								s.BorderWidth(0, 0, 1, 2),
							}
							if isOpen {
								rowAttrs = append(rowAttrs, s.Background(ns.subtle))
							} else {
								rowAttrs = append(rowAttrs, s.Hover(s.Background(ns.subtle)))
							}
							row := ui.ButtonBase().Key("ns-book-item-" + bk.ID).
								Style(rowAttrs...).
								Role(ui.RoleButton).
								Label(bk.Title)
							row.Children(func() {
								if isOpen {
									ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(2), s.Background(ns.gold))
								}
								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
										ui.Textf("%02d", idx+1).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(560), s.TextColor(ns.gold), s.SingleLine(true))
										title := bk.Title
										if bk.Kept {
											title = "已保留 · " + title
										}
										ui.Text(title).Style(s.Grow(1), s.MinWidth(0), s.FontSize(14), s.FontWeight(620), s.LineHeight(1.4), s.TextColor(ns.ink))
									})
									meta := fmt.Sprintf("%s · %s", bk.Status, formatSelfDate(bk.CreatedAt))
									ui.Text(meta).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(ns.inkSoft), s.SingleLine(true))
								})
							})
							row.OnClick(func() {
								if isOpen {
									p.studySelectedID = ""
								} else {
									p.studySelectedID = bk.ID
									p.studyConfirmDelID = ""
									p.studyTryInput = ""
									p.setTextVal(sigStudyTryInput, "")
									p.mu.Lock()
									p.selfStudyTryResult = ""
									p.selfStudyTryErr = ""
									p.mu.Unlock()
									p.ensureStudyArtifactLoaded(bk.ID, snap)
								}
								p.bump()
							})
						}
					})

				// Right reader pane
				ui.Column().Key("ns-study-reader").
					Style(s.Grow(1), s.MinWidth(0), s.Padding(18, 0, 8, 28), s.Gap(14)).
					Children(func() {
						if activeBook == nil {
							ui.Text("选择左侧目录中的任意一份书房成果，阅读完整笔记、原型代码、实测输出或来源摘录。").
								Style(s.FontSize(13), s.LineHeight(1.6), s.TextColor(ns.inkMuted))
							return
						}
						p.renderStudyArtifactReader(ns, snap, *activeBook, busy)
					})
			})
	})
}

func (p *Page) ensureStudyArtifactLoaded(bookID string, snap pageSnapshot) {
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
		p.notifyUI()
	}()
}

func (p *Page) renderStudyArtifactReader(ns nsPalette, snap pageSnapshot, book api.NoosphereSelfBook, busy bool) {
	p.ensureStudyArtifactLoaded(book.ID, snap)

	if errMsg := snap.selfStudyErr[book.ID]; errMsg != "" {
		nsBanner(ns, "文件已变化或授权失效，无法预览。", "error")
		return
	}
	doc, ok := snap.selfStudyCache[book.ID]
	if !ok {
		ui.Text("正在校验成果…").Style(s.FontSize(12.5), s.TextColor(ns.inkMuted))
		return
	}

	selfData := snap.selfState
	act := selfData.Activity
	canTry := act != nil && act.Enabled && act.Study && (act.Experiments || strings.TrimSpace(act.AgentID) != "") &&
		!selfData.Paused && (doc.Kind == "formula" || doc.Kind == "extract")

	ui.Column().Key("ns-study-doc-"+book.ID).Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
		// Title & metadata
		ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
			ui.Text(doc.Title).Style(s.FontSize(20), s.FontWeight(650), s.LineHeight(1.35), s.TextColor(ns.ink))
			srcText := "课题或合成样例"
			if doc.PublicQuery != "" {
				srcText = "公开检索：" + doc.PublicQuery
			} else if len(doc.Sources) > 0 {
				srcText = "依据：" + strings.Join(doc.Sources, "、")
			} else {
				srcText = "依据：" + srcText
			}
			ui.Textf("模型：%s · %s", doc.Model, srcText).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(ns.inkSoft))
		})

		// Method body
		if strings.TrimSpace(doc.Method) != "" {
			ui.Text(doc.Method).Style(s.FontSize(14), s.LineHeight(1.78), s.TextColor(ns.inkBody))
		}

		// Limits callout
		if strings.TrimSpace(doc.Limits) != "" {
			nsCallout(ns, "适用局限", "局限："+doc.Limits, false)
		}

		// Expandable references
		for i, ref := range doc.References {
			ref := ref
			refKey := fmt.Sprintf("%s-ref-%d", book.ID, i)
			sum := fmt.Sprintf("[%d] %s · %s", i+1, ref.Title, formatSelfDateTime(ref.FetchedAt))
			p.renderDisclosure(ns, "ns-ref-"+refKey, sum, p.studyRefOpen[refKey], func(next bool) {
				p.studyRefOpen[refKey] = next
				p.bump()
			}, func() {
				ui.Text("原文摘录："+ref.Quote).Style(s.FontSize(12.5), s.LineHeight(1.6), s.TextColor(ns.inkMuted))
				ui.Text(ref.URL).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(ns.inkSoft))
				ui.Text("摘录 SHA-256："+ref.ExcerptSHA256).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(ns.inkSoft))
			})
		}

		// Public page excerpt
		if strings.TrimSpace(doc.Page) != "" {
			txt := "公开资料：" + doc.Page
			if strings.TrimSpace(doc.Excerpt) != "" {
				txt += "\n" + doc.Excerpt
			}
			nsKVBox(ns, txt)
		}

		// Program code block
		if strings.TrimSpace(doc.Program) != "" {
			ui.Box().
				Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(4), s.Background(ns.subtle), s.BorderWidth(1), s.BorderColor(ns.hairline)).
				Children(func() {
					ui.Text(doc.Program).Style(s.Font("monospace"), s.FontSize(12), s.LineHeight(1.6), s.TextColor(ns.ink))
				})
		}

		// Output block
		if strings.TrimSpace(doc.Output) != "" {
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				ui.Text("实测输出").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(ns.ink))
				ui.Box().
					Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(4), s.Background(ns.subtle), s.BorderWidth(1), s.BorderColor(ns.hairline)).
					Children(func() {
						ui.Text(doc.Output).Style(s.Font("monospace"), s.FontSize(12), s.LineHeight(1.6), s.TextColor(ns.ink))
					})
			})
		}

		// Prototype cases
		if len(doc.Cases) > 0 {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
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
					ui.Box().
						Style(s.Width(s.Fill), s.Padding(8, 0), s.BorderColor(ns.hairlineSoft), s.BorderWidth(1, 0, 0, 0)).
						Children(func() {
							ui.Text(line).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(ns.inkBody))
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
				val := p.textVal(sigStudyTryInput)
				p.mu.Lock()
				p.selfStudyTryBusy = true
				p.selfStudyTryErr = ""
				p.selfStudyTryResult = ""
				p.mu.Unlock()
				p.localRev().Notify()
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
					p.notifyUI()
				}()
			}

			ui.Column().
				Style(s.Width(s.Fill), s.Padding(14, 16), s.Radius(4), s.Background(ns.subtle), s.BorderWidth(1), s.BorderColor(ns.hairline), s.Gap(10)).
				Children(func() {
					lbl := "待提取文本"
					if doc.Kind == "formula" {
						lbl = "试算输入（x,y）"
					}
					ui.Text(lbl).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(ns.ink))
					ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
						inp := nsInput(ns, "ns-study-try-input-"+book.ID, p.textSig(sigStudyTryInput), lbl)
						inp.Style(s.Grow(1), s.MinWidth(0))
						inp.OnSubmit(func() {
							runTrial()
						})
						btnLbl := "本机试跑"
						if snap.selfStudyTryBusy {
							btnLbl = "运行中…"
						}
						tryBtn := nsButton(ns, "ns-study-try-run-"+book.ID, "", btnLbl, nsBtnPrimary, false, snap.selfStudyTryBusy)
						tryBtn.OnClick(func() {
							if !snap.selfStudyTryBusy {
								runTrial()
							}
						})
					})
					if snap.selfStudyTryResult != "" {
						nsBanner(ns, "结果："+snap.selfStudyTryResult, "status")
					}
					if snap.selfStudyTryErr != "" {
						nsBanner(ns, snap.selfStudyTryErr, "error")
					}
				})
		}

		// SHA-256 chip (align-self: flex-start)
		ui.Row().Style(s.Width(s.Fill)).Children(func() {
			ui.Row().
				Style(s.Padding(5, 10), s.Gap(6), s.Radius(4), s.Background(ns.subtle), s.BorderWidth(1), s.BorderColor(ns.hairline), s.Align(s.Center), s.NoShrink(true)).
				Children(func() {
					if ic := theme.Icon("shield-check"); ic != nil {
						ui.Icon(ic).Style(s.FontSize(13), s.TextColor(ns.inkMuted), s.NoShrink(true))
					}
					ui.Text("SHA-256："+book.SHA256).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(ns.inkMuted), s.SingleLine(true))
				})
		})

		// Footer actions: 保留/取消保留, 导出 JSON, 2-step 删除
		ui.Row().Style(s.Width(s.Fill), s.Padding(8, 0, 0, 0), s.Gap(10), s.Align(s.Center), s.Wrap(true)).Children(func() {
			keepLbl := "保留"
			if book.Kept {
				keepLbl = "取消保留"
			}
			keepBtn := nsButton(ns, "ns-study-keep-"+book.ID, "", keepLbl, nsBtnNeutral, true, busy)
			keepBtn.OnClick(func() {
				if busy {
					return
				}
				p.dispatchSelfAction(map[string]any{
					"action":      "keep_artifact",
					"revision":    selfData.Revision,
					"artifact_id": book.ID,
				}, "已更新书房保留状态", snap.activeRealmID, false)
			})

			expBtn := nsButton(ns, "ns-study-export-"+book.ID, "", "导出 JSON", nsBtnNeutral, true, false)
			expBtn.OnClick(func() {
				p.mu.RLock()
				raw := append([]byte(nil), p.selfStudyRaw[book.ID]...)
				p.mu.RUnlock()
				if len(raw) == 0 {
					raw, _ = json.MarshalIndent(doc, "", "  ")
				}
				if len(raw) > 0 {
					copyWithToast(p.store, string(raw), fmt.Sprintf(" study-%s.json 内容", book.ID))
				}
			})

			ui.Box().Style(s.Grow(1))

			if !book.Kept {
				confirming := p.studyConfirmDelID == book.ID
				delLbl := "删除"
				if confirming {
					delLbl = "确认删除本机文件"
				}
				delBtn := nsButton(ns, "ns-study-del-"+book.ID, "", delLbl, nsBtnDanger, true, busy)
				delBtn.OnClick(func() {
					if busy {
						return
					}
					if confirming {
						p.studyConfirmDelID = ""
						p.studySelectedID = ""
						p.bump()
						p.dispatchSelfAction(map[string]any{
							"action":      "delete_artifact",
							"revision":    selfData.Revision,
							"artifact_id": book.ID,
						}, "已删除书房成果", snap.activeRealmID, false)
					} else {
						p.studyConfirmDelID = book.ID
						p.bump()
					}
				})
				if confirming {
					cancelBtn := nsButton(ns, "ns-study-del-cancel-"+book.ID, "", "取消删除", nsBtnGhost, true, false)
					cancelBtn.OnClick(func() {
						p.studyConfirmDelID = ""
						p.bump()
					})
				}
			}
		})
	})
}

// --- Reusable Inline ResearchTopic Widget (1:1 StudyShelf.tsx ResearchTopic) ---

func (p *Page) renderResearchTopic(
	ns nsPalette,
	topic api.NoosphereSelfTopic,
	revision int,
	canEnableAgent, busy bool,
	realmID string,
) {
	if topic.Research {
		summary := "默认允许自主复核"
		if topic.PublicQuery != "" {
			summary = "公开检索：" + topic.PublicQuery
		} else if topic.Page != "" {
			summary = topic.Page
		}
		ui.Row().Key("ns-res-active-"+topic.ID).
			Style(s.Width(s.Fill), s.Padding(10, 0, 10, 14), s.BorderColor(ns.hairline), s.Gap(10), s.Align(s.Center), s.Wrap(true), s.BorderWidth(0, 0, 0, 2)).
			Children(func() {
				nsPill(ns, "研究课题 · "+summary, nsPillGold, false)
				ui.Box().Style(s.Grow(1))
				stopBtn := nsButton(ns, "ns-res-stop-"+topic.ID, "", "停止研究，保留惦记", nsBtnNeutral, true, busy)
				stopBtn.OnClick(func() {
					if busy {
						return
					}
					payload := map[string]any{
						"action":   "stop_research",
						"topic_id": topic.ID,
						"revision": revision,
					}
					if topic.AgentSession != "" {
						payload["agent_session"] = topic.AgentSession
					}
					p.dispatchSelfAction(payload, "已停止研究并保留惦记", realmID, false)
				})
			})
		return
	}

	if !p.flowResearchOpen[topic.ID] {
		openBtn := nsButton(ns, "ns-res-open-"+topic.ID, "flask", "设为研究课题", nsBtnNeutral, true, busy)
		openBtn.OnClick(func() {
			if busy {
				return
			}
			p.flowResearchOpen[topic.ID] = true
			p.bump()
		})
		return
	}

	rqKey := "flow-rq:" + topic.ID
	rpKey := "flow-rp:" + topic.ID
	termsSig := p.textSig(rqKey)
	pageSig := p.textSig(rpKey)

	ui.Column().Key("ns-res-form-"+topic.ID).
		Style(s.Width(s.Fill), s.Padding(12, 0, 12, 16), s.BorderColor(ns.hairline), s.Gap(10), s.BorderWidth(0, 0, 0, 2)).
		Children(func() {
			if canEnableAgent {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					ui.Text("授权公开检索词（可选）").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(ns.ink))
					inp := nsInput(ns, "ns-res-terms-"+topic.ID, termsSig, "例如：HTTP Cache-Control")
					inp.Style(s.Width(s.Fill))
					ui.Text("只填 2–64 个公开字符，不含姓名或内部项目。原样发送至 MDN / 维基百科，每站最多读一页。").Style(s.FontSize(11.5), s.TextColor(ns.inkMuted))
				})
			}

			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text("授权公开页面（可选）").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(ns.ink))
				inp := nsInput(ns, "ns-res-page-"+topic.ID, pageSig, "https://go.dev/doc/...")
				inp.Style(s.Width(s.Fill))
				ui.Text("留空时不联网。仅支持白名单公开文档 HTTPS 正文页，不含查询参数。").Style(s.FontSize(11.5), s.TextColor(ns.inkMuted))
			})

			type resBtnState struct {
				hasTerms  bool
				canSearch bool
				hasPage   bool
			}
			btnState := ui.NewMemo(func() resBtnState {
				ct := strings.TrimSpace(termsSig.Get())
				cp := strings.TrimSpace(pageSig.Get())
				return resBtnState{
					hasTerms:  ct != "",
					canSearch: !busy && canEnableAgent && len([]rune(ct)) >= 2,
					hasPage:   cp != "",
				}
			})

			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Dynamic(func() {
					st := btnState.Get()
					if st.hasTerms {
						btn := nsButton(ns, "ns-res-search-"+topic.ID, "", "授权检索并对照来源", nsBtnPrimary, true, !st.canSearch)
						btn.OnClick(func() {
							cleanTerms := strings.TrimSpace(p.textVal(rqKey))
							if busy || !canEnableAgent || len([]rune(cleanTerms)) < 2 {
								return
							}
							p.flowResearchOpen[topic.ID] = false
							p.flowResearchQuery[topic.ID] = ""
							p.flowResearchPage[topic.ID] = ""
							p.setTextVal(rqKey, "")
							p.setTextVal(rpKey, "")
							p.bump()
							p.dispatchSelfAction(map[string]any{
								"action":       "search",
								"topic_id":     topic.ID,
								"revision":     revision,
								"public_query": cleanTerms,
							}, "已授权公开检索并启动研究", realmID, false)
						})
					} else {
						btnLbl := "仅用已有资料研究"
						if st.hasPage {
							btnLbl = "授权此页并开始研究"
						}
						btn := nsButton(ns, "ns-res-start-"+topic.ID, "", btnLbl, nsBtnPrimary, true, busy)
						btn.OnClick(func() {
							if busy {
								return
							}
							cleanPage := strings.TrimSpace(p.textVal(rpKey))
							p.flowResearchOpen[topic.ID] = false
							p.flowResearchQuery[topic.ID] = ""
							p.flowResearchPage[topic.ID] = ""
							p.setTextVal(rqKey, "")
							p.setTextVal(rpKey, "")
							p.bump()
							p.dispatchSelfAction(map[string]any{
								"action":   "research",
								"topic_id": topic.ID,
								"revision": revision,
								"page":     cleanPage,
							}, "已设为研究课题", realmID, false)
						})
					}
				})

				cancelBtn := nsButton(ns, "ns-res-cancel-"+topic.ID, "", "取消", nsBtnGhost, true, false)
				cancelBtn.OnClick(func() {
					p.flowResearchOpen[topic.ID] = false
					p.flowResearchQuery[topic.ID] = ""
					p.flowResearchPage[topic.ID] = ""
					p.setTextVal(rqKey, "")
					p.setTextVal(rpKey, "")
					p.bump()
				})
			})
		})
}

// --- Reusable Inline TopicFeedback Widget (1:1 TopicFeedback.tsx) ---

func (p *Page) renderTopicFeedback(
	ns nsPalette,
	stateKey string,
	topic api.NoosphereSelfTopic,
	messageID string,
	revision int,
	busy bool,
	realmID string,
) {
	open := p.flowFeedbackOpen[stateKey]
	p.renderDisclosure(ns, "ns-fb-"+stateKey, "调整关注或纠正判断", open, func(next bool) {
		p.flowFeedbackOpen[stateKey] = next
		p.bump()
	}, func() {
		fbKey := "flow-fb:" + stateKey
		fbSig := p.textSig(fbKey)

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
			p.dispatchSelfAction(payload, "已更新这条惦记", realmID, false)
			if kind == "correct" {
				p.flowFeedbackText[stateKey] = ""
				p.setTextVal(fbKey, "")
				p.flowFeedbackOpen[stateKey] = false
				p.bump()
			}
		}

		ui.Textf("只影响「%s」的心室复看，不修改身份、原则或工具权限。可在心室撤回。", topic.Title).
			Style(s.FontSize(12), s.TextColor(ns.inkMuted), s.LineHeight(1.5))

		ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
			fStyle := nsBtnNeutral
			fLbl := "长期关注"
			fAct := "follow"
			if topic.Follow {
				fStyle = nsBtnActiveGold
				fLbl = "取消长期关注"
				fAct = "unfollow"
			}
			fBtn := nsButton(ns, "ns-fb-follow-"+stateKey, "", fLbl, fStyle, true, busy)
			fBtn.OnClick(func() {
				if !busy {
					sendFeedback(fAct, "")
				}
			})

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
			aBtn := nsButton(ns, "ns-fb-aside-"+stateKey, "", aLbl, aStyle, true, busy)
			aBtn.OnClick(func() {
				if !busy {
					sendFeedback(aAct, "")
				}
			})
		})

		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text("纠正判断 · "+topic.Title).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(ns.ink))
			nsTextArea(ns, "ns-fb-text-"+stateKey, fbSig, "写下你的更正，下次复看以此为准…", 60)
			ui.Text("保存后清除旧判断和未发草稿，下次复看以你的更正为准。不会发送聊天消息。").Style(s.FontSize(11.5), s.TextColor(ns.inkMuted))
		})

		hasCorr := ui.NewMemo(func() bool {
			return strings.TrimSpace(fbSig.Get()) != ""
		})

		ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Dynamic(func() {
				canSave := !busy && hasCorr.Get()
				saveBtn := nsButton(ns, "ns-fb-save-"+stateKey, "", "保存更正", nsBtnPrimary, true, !canSave)
				saveBtn.OnClick(func() {
					corr := p.textVal(fbKey)
					if !busy && strings.TrimSpace(corr) != "" {
						sendFeedback("correct", corr)
					}
				})
			})
			if topic.Correction != "" {
				wdBtn := nsButton(ns, "ns-fb-withdraw-"+stateKey, "", "撤回更正", nsBtnNeutral, true, busy)
				wdBtn.OnClick(func() {
					if !busy {
						sendFeedback("withdraw", "")
					}
				})
			}
		})
	})
}

func newSelfCommandID() string {
	return fmt.Sprintf("cmd-self-%d", time.Now().UnixNano())
}
