package chat

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// [CHAT-P1-04] Multi-Agent Parallel Review Modal (1:1 MultiAgentReviewModal.tsx & multiReviewTemplates.ts).
// Supports checking/unchecking multiple review lenses/agents, adding custom review focuses,
// selecting scope (uncommitted / recent commits / custom path) and execution mode (readonly / propose_fixes),
// previewing the structured prompt, and dispatching directly via submitDirectText WITHOUT EVER overwriting
// or destroying the user's current composer draft!

type multiReviewLens struct {
	ID      string
	Title   string
	Focus   string
	Enabled bool
}

type multiReviewPreset struct {
	ID          string
	Name        string
	ShortLabel  string
	Category    string
	Description string
	Lenses      []multiReviewLens
}

var builtinMultiReviewPresets = []multiReviewPreset{
	{
		ID:          "security-whitebox",
		Name:        "安全白盒三视角审查",
		ShortLabel:  "安全白盒",
		Category:    "安全审计",
		Description: "并发启动 3 个只读子代理，围绕鉴权隔离、注入泄漏与并发 DoS 开展源码级白盒安全审计",
		Lenses: []multiReviewLens{
			{
				ID:      "sec-auth-tenant",
				Title:   "鉴权/越权与租户隔离边界",
				Focus:   "排查认证绕过、横向/纵向越权（IDOR/BOLA）、RBAC/ACL 权限校验缺失、Token/Session 生命周期与伪造风险，以及多租户/工作区/连接维度的数据与路径隔离边界。",
				Enabled: true,
			},
			{
				ID:      "sec-injection-secrets-ssrf",
				Title:   "注入/凭据泄漏/SSRF/反序列化",
				Focus:   "排查 SQL/命令/模板/路径穿越/XSS 注入、硬编码或日志泄漏的密钥与 Token、SSRF 与开放重定向，以及不安全反序列化、原型污染和危险动态执行。",
				Enabled: true,
			},
			{
				ID:      "sec-concurrency-dos",
				Title:   "并发竞态/资源耗尽与 DoS 防护",
				Focus:   "排查 TOCTOU 竞态与锁竞争、无界内存/连接/协程/文件句柄增长、请求体与循环无上限、缺少限流/超时/背压保护，以及 ReDoS 或算法复杂度放大导致的拒绝服务风险。",
				Enabled: true,
			},
		},
	},
	{
		ID:          "architecture-consistency",
		Name:        "架构与数据一致性三视角审查",
		ShortLabel:  "架构与一致性",
		Category:    "架构可靠性",
		Description: "并发审视数据库事务幂等、模块契约兼容性及异常回滚路径，提前拦截隐蔽数据损坏",
		Lenses: []multiReviewLens{
			{
				ID:      "arch-tx-idempotency",
				Title:   "数据库事务/锁与幂等性",
				Focus:   "审查事务边界与隔离级别、跨表/跨状态写入的原子性、锁顺序与潜在死锁、并发更新丢失，以及消息重试与重复提交场景下的幂等键和状态机守卫。",
				Enabled: true,
			},
			{
				ID:      "arch-contract-compat",
				Title:   "模块边界/接口契约与向后兼容",
				Focus:   "审查模块职责边界与循环依赖、API/RPC/持久化 Schema 的向后兼容性、字段空值与默认值演进风险，以及跨层不变量和错误码语义是否一致。",
				Enabled: true,
			},
			{
				ID:      "arch-error-rollback",
				Title:   "异常路径/超时重试与回滚安全",
				Focus:   "审查被吞掉的错误、缺失的超时与 Context 取消传递、无退避的重试风暴、部分失败后的补偿与回滚安全性，以及进程崩溃重启后的恢复一致性。",
				Enabled: true,
			},
		},
	},
	{
		ID:          "frontend-ux-perf",
		Name:        "前端体验与性能三视角审查",
		ShortLabel:  "前端性能体验",
		Category:    "前端工程",
		Description: "并发排查渲染重绘与内存泄漏、交互边界与响应式体验、以及异步状态竞态和安全校验",
		Lenses: []multiReviewLens{
			{
				ID:      "fe-render-memory",
				Title:   "渲染性能/重渲染与内存泄漏",
				Focus:   "排查高频无效重渲染、不稳定的回调/Selector/依赖数组、长列表未虚拟化或主线程长任务，以及事件监听、定时器、订阅未清理导致的内存泄漏。",
				Enabled: true,
			},
			{
				ID:      "fe-ux-edge-responsive",
				Title:   "交互边界/空态错误态与响应式",
				Focus:   "排查加载态/空态/错误态/断网态缺失、表单重复提交防护、键盘导航与焦点管理（含中文 IME）、极端文案溢出及窄屏响应式布局错位。",
				Enabled: true,
			},
			{
				ID:      "fe-state-race-security",
				Title:   "状态同步/竞态与安全校验",
				Focus:   "排查切换会话/页签时的异步竞态与过期响应覆盖新状态、乐观更新失败回滚不一致、XSS/危险链接校验，以及本地存储异常容错。",
				Enabled: true,
			},
		},
	},
}

func findMultiReviewPreset(id string) multiReviewPreset {
	for _, pr := range builtinMultiReviewPresets {
		if pr.ID == id {
			return pr
		}
	}
	return builtinMultiReviewPresets[0]
}

func cloneReviewLenses(src []multiReviewLens) []multiReviewLens {
	out := make([]multiReviewLens, len(src))
	copy(out, src)
	return out
}

func buildMultiReviewPrompt(presetName string, lenses []multiReviewLens, scopeKind, customScope, mode, extra string) string {
	var active []multiReviewLens
	for _, l := range lenses {
		if l.Enabled && strings.TrimSpace(l.Title) != "" {
			focus := strings.TrimSpace(l.Focus)
			if focus == "" {
				focus = fmt.Sprintf("围绕「%s」开展深度源码级白盒排查，定位真实可触发缺陷。", strings.TrimSpace(l.Title))
			}
			active = append(active, multiReviewLens{
				ID:      l.ID,
				Title:   strings.TrimSpace(l.Title),
				Focus:   focus,
				Enabled: true,
			})
		}
	}
	if len(active) == 0 {
		return ""
	}
	if strings.TrimSpace(presetName) == "" {
		presetName = "多视角并行白盒审查"
	}

	var scopeLine string
	cs := strings.TrimSpace(customScope)
	switch scopeKind {
	case "recent_commits":
		if cs != "" {
			scopeLine = fmt.Sprintf("- **最近提交（范围：`%s`）**：请优先通过 `git log -p` / `git diff` 审查上述提交范围的改动，并追踪受影响的上下游调用链源码进行白盒验证。", cs)
		} else {
			scopeLine = "- **最近提交（最近 5 次提交）**：请优先检查 `git log -n 5 -p` 涉及的全部变更，并沿调用链读取受影响的上下文源码进行完整白盒审查。"
		}
	case "custom_path":
		target := cs
		if target == "" {
			target = "（未指定具体路径，请先确认目标模块或目录）"
		}
		scopeLine = fmt.Sprintf("- **指定模块或目录**：`%s`。请对该范围下的入口文件、核心实现、状态流转与外部边界开展完整源码级白盒审查。", target)
	default:
		scopeLine = "- **当前未提交改动（git diff）**：请优先结合 `git status`、`git diff` 与 `git diff --cached` 定位全部变更，并沿调用链向上下游读取相关真实源码做完整白盒审查。"
	}

	var execConstraint, detailNote string
	if mode == "propose_fixes" {
		execConstraint = "- **审查后自动给出修复方案（子代理严格只读）**：所有并行子代理均保持只读独立审查，禁止改动任何源码或配置；主代理在完成真代码交叉核验、去重与风险定级后，暂不直接修改工作区文件，而是为每条已证实风险给出可直接落地的修复方案（建议修改的 `file:line`、核心改动代码片段与回归测试命令）。"
		detailNote = "并逐项附带可直接落地的修复方案（核心改动片段、边界注意点与回归测试验证步骤）。"
	} else {
		execConstraint = "- **仅审查不改代码（严格只读，推荐）**：主代理与全部并行子代理均严格只读，禁止修改任何源码、配置文件或执行写入/破坏性命令；本轮仅输出完整白盒审查报告，待我确认编号后再按需开展修复。"
		detailNote = "给出清晰复现路径与修复方向建议（暂不改代码）。"
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "【多代理并行白盒审查任务 · %s】\n\n", presetName)
	sb.WriteString("一、审查范围\n")
	sb.WriteString(scopeLine + "\n")
	if strings.TrimSpace(extra) != "" {
		sb.WriteString("- **补充关注点**：" + strings.TrimSpace(extra) + "\n")
	}
	fmt.Fprintf(&sb, "\n二、并行子代理编排（并发启动 %d 个只读审查子代理）\n", len(active))
	fmt.Fprintf(&sb, "请立即并发启动 **%d 个独立的只读白盒审查子代理**（每个视角分配 1 个子代理，并发执行、互不干扰），各自专注以下审查维度：\n", len(active))
	for i, l := range active {
		fmt.Fprintf(&sb, "%d. **子代理 %d｜%s**：%s\n", i+1, i+1, l.Title, l.Focus)
	}
	sb.WriteString("\n三、执行模式与边界约束\n")
	sb.WriteString(execConstraint + "\n")
	sb.WriteString("\n四、源码证据与交叉核验要求\n")
	sb.WriteString("1. **精确 `file:line` 源码证据**：每条结论必须附带确切的 `file:line` 文件路径与行号（以及关键函数/符号与触发条件），严禁凭空猜测或仅复述通用检查清单。\n")
	sb.WriteString("2. **逐条真代码交叉核验**：汇总前主代理必须对照真实源码逐条核验每个子代理的发现；剔除不可达或前提不成立的误报。\n")
	sb.WriteString("3. **根因去重与归并**：对多个子代理命中的同一根因去重合并，保留最完整的触发链与影响面评估。\n")
	sb.WriteString("\n五、输出格式（按严重级别排序）\n")
	sb.WriteString("1. **风险分级汇总表**（按 `Critical / High / Medium / Low` 从高到低排序）\n")
	sb.WriteString("2. **逐项证据详情**：按严重级别顺序展开源码证据、触发路径与边界分析，" + detailNote + "\n")
	sb.WriteString("3. **一键跟进修复清单**：在报告末尾按编号列出可立即执行的修复项。\n")
	return sb.String()
}

func (v *View) openMultiReviewModal() {
	v.reviewMu.Lock()
	if v.reviewPresetID == "" || len(v.reviewLenses) == 0 {
		pr := builtinMultiReviewPresets[0]
		v.reviewPresetID = pr.ID
		v.reviewLenses = cloneReviewLenses(pr.Lenses)
	}
	if v.reviewScopeKind == "" {
		v.reviewScopeKind = "uncommitted"
	}
	if v.reviewMode == "" {
		v.reviewMode = "readonly"
	}
	v.reviewModalOpen = true
	v.reviewAddingLens = false
	v.reviewMu.Unlock()
	v.store.Update(func(st *state.State) {
		st.Composer.ActivePopover = ""
		if st.Picker != nil {
			st.Picker.Close()
		}
	})
	v.overlaysRev.Bump()
}

func (v *View) closeMultiReviewModal() {
	v.reviewMu.Lock()
	wasOpen := v.reviewModalOpen
	v.reviewModalOpen = false
	v.reviewAddingLens = false
	v.reviewMu.Unlock()
	if wasOpen {
		v.overlaysRev.Bump()
	}
}

func (v *View) renderMultiReviewModal(p theme.Palette, snap viewSnapshot) {
	v.reviewMu.Lock()
	open := v.reviewModalOpen
	presetID := v.reviewPresetID
	lenses := cloneReviewLenses(v.reviewLenses)
	scopeKind := v.reviewScopeKind
	mode := v.reviewMode
	showPreview := v.reviewShowPreview
	addingLens := v.reviewAddingLens
	v.reviewMu.Unlock()
	if !open {
		return
	}

	preset := findMultiReviewPreset(presetID)
	enabledCount := 0
	for _, l := range lenses {
		if l.Enabled && strings.TrimSpace(l.Title) != "" {
			enabledCount++
		}
	}
	customScope := v.reviewCustomScopeSig.Peek()
	extraInst := v.reviewExtraInstSig.Peek()
	promptPreview := buildMultiReviewPrompt(preset.Name, lenses, scopeKind, customScope, mode, extraInst)
	isBusy := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"
	blockReason := v.composerSendBlockReason(&snap)

	ui.Overlay(func() {
		scrim := ui.Box().Key("multi-review-scrim").
			Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Padding(20),
				style.Background(style.RGBA(12, 13, 18, 0.48)),
				style.Align(style.Center),
				style.Justify(style.Center),
			).
			Modal().
			OverlayShortcut(0, ui.KeyEscape, v.closeMultiReviewModal)

		scrim.Children(func() {
			card := ui.Column().Key("multi-review-card").
				Style(
					style.Width(680),
					style.MaxWidth(style.Percent(94)),
					style.MaxHeight(style.Percent(88)),
					style.Radius(14),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.BorderStrong),
					style.Shadow(style.BoxShadow{X: 0, Y: 20, Blur: 44, Spread: -6, Color: style.RGBA(0, 0, 0, 0.36)}),
					style.Overflow(style.Clip),
				).
				Role(ui.RoleDialog).
				Label("多代理并行白盒审查")

			card.Children(func() {
				// Modal header
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(13, 16), style.Gap(8), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0), style.NoShrink(true)).
					Children(func() {
						svgIcon("shield", 16, p.Orange)
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
							ui.Text("多代理并行白盒审查").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(p.Ink))
							ui.Text("并发派发多个只读子代理交叉核验源码，绝不覆盖当前输入框草稿").Style(style.FontSize(11), style.TextColor(p.Muted))
						})
						closeBtn := ui.Box().Key("multi-review-close").
							Style(style.Width(26), style.Height(26), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
							Label("关闭并行审查弹窗")
						closeBtn.Children(func() { svgIcon("x", 13.5, p.Muted) })
						closeBtn.OnClick(v.closeMultiReviewModal)
					})

				// Scrollable modal body
				ui.ScrollView().Style(style.Width(style.Percent(100)), style.Grow(1), style.MinHeight(0)).Children(func() {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(14, 16), style.Gap(12)).Children(func() {
						// 1. Preset template switcher
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
							ui.Text("审查模板").Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(p.Muted))
							ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(7)).Children(func() {
								for _, pr := range builtinMultiReviewPresets {
									pr := pr
									active := pr.ID == preset.ID
									bg := p.WellBg
									bd := p.Border
									fg := p.Ink
									if active {
										bg = p.OrangeSoft
										bd = p.Orange
										fg = p.Orange
									}
									chip := ui.Row().Key("mr-preset-"+pr.ID).
										Style(style.Height(30), style.Padding(0, 11), style.Gap(5), style.Align(style.Center), style.Radius(8), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Cursor(style.CursorPointer)).
										Label("模板 " + pr.ShortLabel)
									chip.Children(func() {
										ui.Text(pr.ShortLabel).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
									})
									chip.OnClick(func() {
										v.reviewMu.Lock()
										v.reviewPresetID = pr.ID
										v.reviewLenses = cloneReviewLenses(pr.Lenses)
										v.reviewMu.Unlock()
										v.overlaysRev.Bump()
									})
								}
							})
							ui.Text(preset.Description).Style(style.FontSize(11.5), style.TextColor(p.Subtle))
						})

						// 2. Checkable Parallel Review Agents / Lenses
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
							ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
								ui.Textf("并行审查代理视角（已勾选 %d / %d）", enabledCount, len(lenses)).
									Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(p.Muted), style.Grow(1))
								addBtn := ui.Row().Key("mr-add-lens-toggle").
									Style(style.Height(24), style.Padding(0, 8), style.Gap(4), style.Align(style.Center), style.Radius(6), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
									Label("添加自定义视角")
								addBtn.Children(func() {
									svgIcon("plus", 11.5, p.Orange)
									ui.Text("自定义视角").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
								})
								addBtn.OnClick(func() {
									v.reviewMu.Lock()
									v.reviewAddingLens = !v.reviewAddingLens
									v.reviewMu.Unlock()
									v.overlaysRev.Bump()
								})
							})

							for idx, l := range lenses {
								idx := idx
								l := l
								rowBg := p.WellBg
								rowBd := p.Border
								if l.Enabled {
									rowBg = p.CardActive
									rowBd = p.Orange.Alpha(0.45)
								}
								lensRow := ui.Row().Key("mr-lens-"+l.ID).
									Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(9), style.Align(style.Start), style.Radius(9), style.Background(rowBg), style.BorderWidth(1), style.BorderColor(rowBd))
								lensRow.Children(func() {
									cbBg := p.CardBg
									cbBd := p.BorderStrong
									if l.Enabled {
										cbBg = p.Orange
										cbBd = p.Orange
									}
									checkEl := ui.Box().Key("mr-lens-check-"+l.ID).
										Style(style.Width(17), style.Height(17), style.Margin(2, 0, 0, 0), style.Radius(4), style.Background(cbBg), style.BorderWidth(1), style.BorderColor(cbBd), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
										Label("切换视角 " + l.Title)
									checkEl.Children(func() {
										if l.Enabled {
											svgIcon("check", 11, p.SubmitInk)
										}
									})
									checkEl.OnClick(func() {
										v.reviewMu.Lock()
										if idx < len(v.reviewLenses) {
											v.reviewLenses[idx].Enabled = !v.reviewLenses[idx].Enabled
										}
										v.reviewMu.Unlock()
										v.overlaysRev.Bump()
									})

									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
										ui.Text(l.Title).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink))
										ui.Text(l.Focus).Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Muted))
									})

									if len(lenses) > 1 {
										delBtn := ui.Box().Key("mr-lens-del-"+l.ID).
											Style(style.Width(22), style.Height(22), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.RedSoft)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
											Label("移除视角 " + l.Title)
										delBtn.Children(func() { svgIcon("trash", 11.5, p.Subtle) })
										delBtn.OnClick(func() {
											v.reviewMu.Lock()
											if idx < len(v.reviewLenses) {
												v.reviewLenses = append(v.reviewLenses[:idx], v.reviewLenses[idx+1:]...)
											}
											v.reviewMu.Unlock()
											v.overlaysRev.Bump()
										})
									}
								})
							}

							if addingLens {
								ui.Column().Key("mr-new-lens-form").
									Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(7), style.Radius(9), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong)).
									Children(func() {
										ui.TextInput(v.reviewNewLensTitleSig).
											Placeholder("新审查视角名称（例如：SQL 注入与事务锁）").
											Key("mr-new-lens-title").
											Style(style.Width(style.Percent(100)), style.Height(30), style.FontSize(12))
										ui.TextInput(v.reviewNewLensFocusSig).
											Placeholder("审查重点说明（可选，留空自动生成）").
											Key("mr-new-lens-focus").
											Style(style.Width(style.Percent(100)), style.Height(30), style.FontSize(12))
										ui.Row().Style(style.Justify(style.End), style.Gap(6)).Children(func() {
											cBtn := ui.Row().Style(style.Height(26), style.Padding(0, 9), style.Align(style.Center), style.Radius(6), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Cursor(style.CursorPointer)).Label("取消添加视角")
											cBtn.Children(func() { ui.Text("取消").Style(style.FontSize(11.5), style.TextColor(p.Muted)) })
											cBtn.OnClick(func() {
												v.reviewMu.Lock()
												v.reviewAddingLens = false
												v.reviewMu.Unlock()
												v.overlaysRev.Bump()
											})

											okBtn := ui.Row().Key("mr-new-lens-confirm").
												Style(style.Height(26), style.Padding(0, 10), style.Align(style.Center), style.Radius(6), style.Background(p.Orange), style.Cursor(style.CursorPointer)).
												Label("确认添加视角")
											okBtn.Children(func() { ui.Text("添加视角").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.SubmitInk)) })
											okBtn.OnClick(func() {
												t := strings.TrimSpace(v.reviewNewLensTitleSig.Peek())
												if t == "" {
													v.store.PushToast("请填写审查视角名称", state.ToastWarning, 2200*time.Millisecond)
													return
												}
												f := strings.TrimSpace(v.reviewNewLensFocusSig.Peek())
												if f == "" {
													f = fmt.Sprintf("围绕「%s」开展源码级白盒审查，提供精确 file:line 证据。", t)
												}
												v.reviewMu.Lock()
												v.reviewLenses = append(v.reviewLenses, multiReviewLens{
													ID:      fmt.Sprintf("custom-%d", time.Now().UnixNano()),
													Title:   t,
													Focus:   f,
													Enabled: true,
												})
												v.reviewAddingLens = false
												v.reviewMu.Unlock()
												v.reviewNewLensTitleSig.Set("")
												v.reviewNewLensFocusSig.Set("")
												v.overlaysRev.Bump()
											})
										})
									})
							}
						})

						// 3. Scope Selector
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
							ui.Text("目标范围").Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(p.Muted))
							ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
								scopes := []struct{ id, label string }{
									{"uncommitted", "未提交改动 (git diff)"},
									{"recent_commits", "最近提交"},
									{"custom_path", "指定目录 / 模块"},
								}
								for _, sc := range scopes {
									sc := sc
									active := scopeKind == sc.id
									bg := p.WellBg
									bd := p.Border
									fg := p.Ink
									if active {
										bg = p.BlueSoft
										bd = p.Blue
										fg = p.Blue
									}
									b := ui.Row().Key("mr-scope-"+sc.id).
										Style(style.Height(28), style.Padding(0, 10), style.Align(style.Center), style.Radius(7), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Cursor(style.CursorPointer)).
										Label(sc.label)
									b.Children(func() { ui.Text(sc.label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true)) })
									b.OnClick(func() {
										v.reviewMu.Lock()
										v.reviewScopeKind = sc.id
										v.reviewMu.Unlock()
										v.overlaysRev.Bump()
									})
								}
							})
							if scopeKind == "recent_commits" || scopeKind == "custom_path" {
								ph := "输入目录或文件路径，例如：internal/features/chat"
								if scopeKind == "recent_commits" {
									ph = "可选提交范围（如 HEAD~3..HEAD，留空默认最近 5 次提交）"
								}
								ui.TextInput(v.reviewCustomScopeSig).
									Placeholder(ph).
									Key("mr-custom-scope-input").
									Style(style.Width(style.Percent(100)), style.Height(30), style.Font("monospace"), style.FontSize(12))
							}
						})

						// 4. Execution Mode & Extra Focus
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
							ui.Text("执行模式与补充要求").Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(p.Muted))
							ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
								modes := []struct{ id, label string }{
									{"readonly", "仅审查不改代码（严格只读）"},
									{"propose_fixes", "审查并输出修复方案"},
								}
								for _, md := range modes {
									md := md
									active := mode == md.id
									bg := p.WellBg
									bd := p.Border
									fg := p.Ink
									if active {
										bg = p.EmeraldSoft
										bd = p.Emerald
										fg = p.Emerald
									}
									b := ui.Row().Key("mr-mode-"+md.id).
										Style(style.Height(28), style.Padding(0, 10), style.Align(style.Center), style.Radius(7), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Cursor(style.CursorPointer)).
										Label(md.label)
									b.Children(func() { ui.Text(md.label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true)) })
									b.OnClick(func() {
										v.reviewMu.Lock()
										v.reviewMode = md.id
										v.reviewMu.Unlock()
										v.overlaysRev.Bump()
									})
								}
							})
							ui.TextInput(v.reviewExtraInstSig).
								Placeholder("补充自定义审查重点（可选，例如：重点关注 WASM 兼容性与锁顺序）").
								Key("mr-extra-input").
								Style(style.Width(style.Percent(100)), style.Height(30), style.FontSize(12))
						})

						// 5. Collapsible prompt preview
						prevToggle := ui.Row().Key("mr-preview-toggle").
							Style(style.Gap(5), style.Align(style.Center), style.Cursor(style.CursorPointer)).
							Label("预览派发提示词")
						prevToggle.Children(func() {
							chev := "chevron-right"
							if showPreview {
								chev = "chevron-down"
							}
							svgIcon(chev, 12, p.Muted)
							ui.Text("预览生成的并行审查提示词").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
						})
						prevToggle.OnClick(func() {
							v.reviewMu.Lock()
							v.reviewShowPreview = !v.reviewShowPreview
							v.reviewMu.Unlock()
							v.overlaysRev.Bump()
						})
						if showPreview && promptPreview != "" {
							ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 11), style.Radius(8), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).Children(func() {
								ui.Text(promptPreview).Style(style.Font("monospace"), style.FontSize(11), style.LineHeight(1.48), style.TextColor(p.Muted)).Selectable()
							})
						}
					})
				})

				// Modal footer actions
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(11, 16), style.Gap(8), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0), style.NoShrink(true)).
					Children(func() {
						if blockReason != "" {
							ui.Text(blockReason).Style(style.FontSize(11), style.TextColor(p.Amber), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						} else {
							ui.Text("直接派发不会覆写或清空当前草稿").Style(style.FontSize(11), style.TextColor(p.Subtle), style.Grow(1), style.MinWidth(0))
						}

						cancelBtn := ui.Row().Key("mr-cancel-btn").
							Style(style.Height(30), style.Padding(0, 12), style.Align(style.Center), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Label("取消")
						cancelBtn.Children(func() { ui.Text("取消").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true)) })
						cancelBtn.OnClick(v.closeMultiReviewModal)

						appendBtn := ui.Row().Key("mr-append-btn").
							Style(style.Height(30), style.Padding(0, 12), style.Gap(4), style.Align(style.Center), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Disabled(enabledCount == 0).
							Label("追加到输入框")
						appendBtn.Children(func() {
							ui.Text("追加到输入框").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
						})
						if enabledCount > 0 {
							appendBtn.OnClick(func() {
								prompt := buildMultiReviewPrompt(preset.Name, lenses, scopeKind, v.reviewCustomScopeSig.Peek(), mode, v.reviewExtraInstSig.Peek())
								if prompt == "" {
									return
								}
								var next string
								v.store.Update(func(st *state.State) {
									if strings.TrimSpace(st.Composer.Input) == "" {
										st.Composer.Input = prompt
									} else {
										// Strictly preserve existing user draft by appending!
										st.Composer.Input = strings.TrimRight(st.Composer.Input, "\n") + "\n\n" + prompt
									}
									next = st.Composer.Input
								})
								v.setComposerInputText(next)
								v.closeMultiReviewModal()
								v.focusComposerInput()
								v.store.PushToast("已将并行审查任务追加到输入框（原草稿已保留）", state.ToastSuccess, 2800*time.Millisecond)
							})
						}

						canDispatch := enabledCount > 0 && blockReason == "" && snap.HasSession
						dispatchLbl := fmt.Sprintf("立即派发 (%d 代理)", enabledCount)
						if isBusy {
							dispatchLbl = fmt.Sprintf("排队派发 (%d 代理)", enabledCount)
						}
						dispatchBg := p.Orange
						if !canDispatch {
							dispatchBg = p.Orange.Alpha(0.45)
						}
						dispatchBtn := ui.Row().Key("mr-dispatch-btn").
							Style(style.Height(30), style.Padding(0, 14), style.Gap(5), style.Align(style.Center), style.Radius(8), style.Background(dispatchBg), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Disabled(!canDispatch).
							Label("派发并行审查")
						dispatchBtn.Children(func() {
							svgIcon("send", 12.5, p.SubmitInk)
							ui.Text(dispatchLbl).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
						})
						if canDispatch {
							dispatchBtn.OnClick(func() {
								prompt := buildMultiReviewPrompt(preset.Name, lenses, scopeKind, v.reviewCustomScopeSig.Peek(), mode, v.reviewExtraInstSig.Peek())
								if prompt == "" {
									return
								}
								v.closeMultiReviewModal()
								// Dispatch directly via submitDirectText — NEVER touches Composer.Input / Attachments / SessionRefs!
								v.submitDirectText(prompt)
								v.store.PushToast(fmt.Sprintf("已并发派发 %d 视角白盒审查任务（当前草稿未受影响）", enabledCount), state.ToastSuccess, 3000*time.Millisecond)
							})
						}
					})
			})
		})
	})
}
