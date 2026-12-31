package state

import (
	"regexp"
	"strings"
)

var (
	reSwarmMention      = regexp.MustCompile(`(?i)(^|\s)@(群星|stars)($|\s)`)
	reBrowserMention    = regexp.MustCompile(`(?i)(^|\s)@(浏览器|browser)($|\s)`)
	reBlackboardMention = regexp.MustCompile(`(?i)(^|\s)@(黑板|blackboard)($|\s)`)
	reBotMention        = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9._%+-])@Bot:([a-z0-9][a-z0-9_-]*)`)
)

func hasMentionBoundaryAfter(s string, end int) bool {
	if end >= len(s) {
		return true
	}
	b := s[end]
	isWord := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
	return !isWord
}

// ExtractBotMentionSlugs returns deduplicated @Bot:<slug> targets in order of appearance,
// matching BOT_MENTION in frontend/src/features/chat/systemMentions.ts (including CJK-adjacent @Bot:slug).
func ExtractBotMentionSlugs(text string) []string {
	locs := reBotMention.FindAllStringSubmatchIndex(text, -1)
	if len(locs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(locs))
	out := make([]string, 0, len(locs))
	for _, loc := range locs {
		if len(loc) < 6 {
			continue
		}
		slugStart, slugEnd := loc[4], loc[5]
		if !hasMentionBoundaryAfter(text, slugEnd) {
			continue
		}
		slug := strings.TrimSpace(text[slugStart:slugEnd])
		low := strings.ToLower(slug)
		if slug == "" || seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, slug)
	}
	return out
}

func replaceWordBoundaryMention(text string, re *regexp.Regexp, replacement string) (string, bool) {
	if !re.MatchString(text) {
		return text, false
	}
	// Run twice to handle consecutive space-separated mentions like "@浏览器 @黑板".
	cur := text
	for pass := 0; pass < 2; pass++ {
		next := re.ReplaceAllStringFunc(cur, func(match string) string {
			sub := re.FindStringSubmatch(match)
			if len(sub) < 4 {
				return match
			}
			return sub[1] + replacement + sub[3]
		})
		if next == cur {
			break
		}
		cur = next
	}
	return cur, true
}

// ExpandSystemMentions expands @Bot:<slug>, @群星/@stars, @黑板/@blackboard, and @浏览器/@browser
// into structured Astrorder CLI directives, matching frontend/src/features/chat/systemMentions.ts 1:1.
func ExpandSystemMentions(text, sessionKey string) string {
	botSlugs := ExtractBotMentionSlugs(text)
	prompt, swarm := replaceWordBoundaryMention(text, reSwarmMention, "【星序 · 群星多 Agent 协同作战指令】")
	prompt, browser := replaceWordBoundaryMention(prompt, reBrowserMention, "【星序 · 浏览器自动执行指令】")
	prompt, blackboard := replaceWordBoundaryMention(prompt, reBlackboardMention, "【星序 · 作战黑板同步指令】")
	if !swarm && !browser && !blackboard && len(botSlugs) == 0 {
		return text
	}
	prompt = strings.TrimSpace(prompt)

	var directives []string
	if len(botSlugs) > 0 {
		slugList := strings.Join(botSlugs, ", ")
		directives = append(directives,
			"【星序 · Bot 派单指令（目标 Bot："+slugList+"）】",
			"1. 加载 astrorder-sessions 技能，使用技能目录内的 aoa CLI 派单，不手填或猜测当前会话身份：",
			"   aoa bots invoke --bot "+botSlugs[0]+" --operation-id <唯一操作ID> --title \"<任务标题>\" --prompt \"<自包含任务简报>\" [--attach \"<参考文件1>,<参考文件2>\"]",
			"2. 请先把当前项目中的关键需求、核心卖点/参数整理为自包含简报，必要时通过 --attach 推送参考素材到目标 Bot 的 inbox 目录，这样 Bot 默认无需跨项目翻找；星序同时会附带当前会话上下文，如 Bot 执行中确需补充信息也可按需读取或回问。",
			"3. 派单会派生干净的新任务会话；随后请使用 aoa sessions read --key <返回的session.key> 持续跟进直至拿到最终交付结果并向用户汇报。",
		)
	}
	if swarm {
		directives = append(directives,
			"【星序 · 群星多 Agent 协同作战指令】",
			"你当前担任本次任务的“主星 (Lead Star)”。请遵循星序协同规范执行：",
			"1. 加载已安装的 astrorder-sessions 与 astrorder-swarm 技能，通过技能目录内的 aoa CLI 调度星序。",
			"2. 使用 sessions spawn --operation-id 创建真正的委派伴星；CLI 从当前运行时读取自身会话身份，服务端建立上下级关系，不手填或猜测自身 sessionid。",
			"3. 按任务需要创建伴星并读取其实际最终结果；创建请求已受理不代表任务完成。跨机器任务使用目标机器上的工作区路径。",
			"4. 共享契约与状态通过 invoke blackboard.set 发布；阶段依赖通过 invoke swarm.milestone.declare / swarm.milestone.resolve 协调。复杂 JSON 写入 UTF-8 文件并使用 --input-file 传入。",
		)
	}
	if blackboard {
		isArch := strings.Contains(text, "[架构规范]")
		isChecklist := strings.Contains(text, "[任务清单]")
		isExport := strings.Contains(text, "[固化沉淀]")

		scopeLine := "个人会话身份由 CLI 自动解析，不以最近或唯一活跃会话推断归属。"
		if sessionKey != "" {
			scopeLine = "当前黑板作用域为“" + sessionKey + "”；个人会话身份由 CLI 自动解析，群聊或星图作用域通过 session_key 显式传入。"
		}
		templateLine := "黑板内容请提供有语义的 key（如 task_spec, api_design, test_report 等），并在 value 中显式声明 component 属性（如 StepTimeline, Checklist, DataTable, MetricGrid），以便呈现精美的 Generative UI。"
		if isArch {
			templateLine = `请在 value 中明确包含 {"component": "ArchitectureFlow", ...} 或 {"component": "ApiEndpointsCard", ...}，将技术架构规范化发布到黑板。`
		} else if isChecklist {
			templateLine = `请在 value 中明确包含 {"component": "StepTimeline", "title": "任务名称", "steps": [{"title": "步骤1", "status": "completed"|"pending"}]} 或 {"component": "Checklist", "items": [{"label": "检查项", "checked": true|false}]} 规范化发布到黑板。`
		} else if isExport {
			templateLine = "请调用 invoke blackboard.get 读取当前会话或群聊黑板的核心数据，并将其以标准 Markdown 报告格式固化沉淀为工作区文档（如 docs/specs/blackboard_summary.md）。"
		}
		directives = append(directives,
			"【星序 · 作战黑板同步指令】",
			"加载 astrorder-blackboard 技能，使用技能目录内的 aoa CLI：invoke blackboard.set（写入）或 invoke blackboard.get（读取）。",
			scopeLine,
			"复杂 JSON 通过 --input-file 传入 UTF-8 文件；直接使用 CLI，不通过读写源码或数据库模拟黑板操作。",
			templateLine,
		)
	}
	if browser {
		scopeLine := "浏览器 session_key 由 CLI 从运行时精确身份自动绑定，不猜测其他活跃会话。"
		if strings.HasPrefix(sessionKey, "group::") || strings.HasPrefix(sessionKey, "swarm::") {
			scopeLine = "浏览器操作归属当前共享作用域“" + sessionKey + "”；在任务和 CDP 请求 JSON 中显式传入 session_key，browser eval / screenshot 使用 --session-key 指定该作用域。"
		} else if sessionKey != "" {
			scopeLine = "浏览器操作归属当前会话“" + sessionKey + "”，CLI 从运行时精确身份自动绑定 session_key。"
		}
		directives = append(directives,
			"【星序 · 浏览器自动执行指令】",
			"加载 astrorder-browser 技能，使用技能目录内的 aoa CLI：invoke browser.run --input-file <任务.json> 完成浏览器任务。",
			"需要检查 DOM、控制台、网络、性能或调试页面时，使用 invoke browser.cdp --input-file <请求.json>；复杂多行 JavaScript 使用 browser eval --script-file <脚本.js>。",
			"若 browser.run 提示未配置 OpenAI 兼容 HTTP 模型（例如仅配置了「Agent 免 Key 直连」），直接自动改用 browser eval、browser.cdp 与 browser.screenshot 完成页面操作，无需停下要求用户配置网关或 API Key。",
			scopeLine,
			"通过星序 CLI 操作当前会话的浏览器标签页。",
			"从用户要求中整理 url、goal、需要填写的 inputs 和必要的 max_steps；以页面中可见的完成结果作为 goal 的停止条件。",
			"如需调用多个网站，必须比较所有成功结果并说明来源与差异，不得直接用最后一次结果覆盖更早的有效结果。",
		)
	}

	parts := make([]string, 0, len(directives)+2)
	parts = append(parts, directives...)
	parts = append(parts, "----------------------------------------", prompt)
	return strings.Join(parts, "\n")
}
