package state

import (
	"strings"

	"astrorder.dev/mygo/internal/api"
)

// PickerMode indicates which composer completion palette is currently active.
type PickerMode string

const (
	PickerNone    PickerMode = ""
	PickerCommand PickerMode = "command" // triggered by leading "/"
	PickerMention PickerMode = "mention" // triggered by "@..." token
	PickerSkill   PickerMode = "skill"   // opened explicitly from toolbar skill keycap
)

// PickerItem is one selectable row in the Braun ET66 command/mention/skill palette.
type PickerItem struct {
	ID          string
	Name        string
	InsertText  string
	Description string
	Category    string // 命令 | 技能 | 系统 | 文件 | 助手
	IconName    string
	SourcePath  string
}

// PickerSources supplies dynamic backend commands, mentions, skills, Specialist Bots, and workspace files.
type PickerSources struct {
	Commands []api.AgentCommand
	Mentions []api.AgentMention
	Skills   []api.SessionSkill
	Bots     []api.BotSummary
	Files    []api.FileTreeEntry
}

var builtinSlashCommands = []PickerItem{
	{ID: "cmd:swarm", Name: "/swarm", InsertText: "/swarm ", Description: "多 Agent 协同模式：并行分工并在共享看板协作验证", Category: "命令", IconName: "orbit"},
	{ID: "cmd:plan", Name: "/plan", InsertText: "/plan ", Description: "先输出详细实施计划再进入代码改动", Category: "命令", IconName: "tasks"},
	{ID: "cmd:compact", Name: "/compact", InsertText: "/compact", Description: "压缩当前对话上下文，释放模型窗口空间", Category: "命令", IconName: "layers"},
	{ID: "cmd:goal", Name: "/goal", InsertText: "/goal ", Description: "启动持续推进的长周期目标执行模式", Category: "命令", IconName: "target"},
	{ID: "cmd:boost", Name: "/boost", InsertText: "/boost ", Description: "深度推理、多视角审查与严格校验", Category: "命令", IconName: "lightning"},
	{ID: "cmd:learn", Name: "/learn", InsertText: "/learn ", Description: "将本次规范或排障经验沉淀为长期技能", Category: "命令", IconName: "sparkle"},
}

var builtinSystemMentions = []PickerItem{
	{ID: "sys:blackboard", Name: "@黑板", InsertText: "@黑板 ", Description: "作战黑板：读取或写入共享事实、架构决策与工件（支持 @blackboard）", Category: "系统", IconName: "blackboard"},
	{ID: "sys:browser", Name: "@浏览器", InsertText: "@浏览器 ", Description: "浏览器自动化辅助浏览与网页交互（支持 @browser）", Category: "系统", IconName: "noosphere"},
	{ID: "sys:swarm", Name: "@群星", InsertText: "@群星 ", Description: "星序多 Agent 协同：激活主星调度与伴星派生模式（支持 @stars）", Category: "系统", IconName: "orbit"},
	{ID: "sys:blackboard:arch", Name: "@黑板:架构", InsertText: "@黑板 [架构规范] ", Description: "快捷模板：将架构规范决策写入黑板（ArchitectureFlow / ApiEndpointsCard）", Category: "系统", IconName: "blackboard"},
	{ID: "sys:blackboard:checklist", Name: "@黑板:清单", InsertText: "@黑板 [任务清单] ", Description: "快捷模板：将开发/任务分解清单写入黑板（Checklist / StepTimeline）", Category: "系统", IconName: "blackboard"},
	{ID: "sys:blackboard:export", Name: "@黑板:沉淀", InsertText: "@黑板 [固化沉淀] ", Description: "快捷模板：将当前黑板关键事实固化导出为本地 Markdown 文档", Category: "系统", IconName: "blackboard"},
}

var builtinSkills = []PickerItem{
	{ID: "skill:swarm", Name: "群星", InsertText: "/swarm ", Description: "多 Agent 协同模式（主星调度与伴星并行派发）", Category: "技能", IconName: "orbit"},
	{ID: "skill:boost", Name: "深度推进", InsertText: "/boost ", Description: "多视角深度分析与严格验证模式", Category: "技能", IconName: "lightning"},
	{ID: "skill:goal", Name: "长任务目标", InsertText: "/goal ", Description: "开启持续推进直到目标完全达成的自主模式", Category: "技能", IconName: "target"},
	{ID: "skill:plan", Name: "规划", InsertText: "/plan ", Description: "先制定分步架构方案再进入实现阶段", Category: "命令", IconName: "tasks"},
	{ID: "skill:compact", Name: "压缩上下文", InsertText: "/compact", Description: "压缩当前会话历史并释放上下文窗口", Category: "命令", IconName: "layers"},
	{ID: "skill:blackboard", Name: "黑板", InsertText: "@黑板 ", Description: "作战黑板：记录共享事实、架构决策与工件", Category: "系统", IconName: "blackboard"},
	{ID: "skill:browser", Name: "浏览器", InsertText: "@浏览器 ", Description: "浏览器自动化辅助浏览与网页交互", Category: "系统", IconName: "noosphere"},
}

// PickerState tracks the composer's `/` command, `@` mention, and skill palette
// plus keyboard navigation (`Up`/`Down`/`Enter`/`Esc`).
type PickerState struct {
	Mode          PickerMode
	ForcedMode    PickerMode
	Query         string
	Items         []PickerItem
	SelectedIndex int
	Open          bool
	DismissedText string // suppresses immediate reopen on Esc until input changes
}

// NewPickerState constructs a closed PickerState.
func NewPickerState() *PickerState {
	return &PickerState{}
}

// OpenSkillPicker explicitly opens the skill & system capability picker.
func (p *PickerState) OpenSkillPicker(sources PickerSources, query string) {
	p.ForcedMode = PickerSkill
	p.DismissedText = ""
	p.Mode = PickerSkill
	p.Query = strings.ToLower(strings.TrimSpace(query))
	p.Items = buildSkillItems(sources, p.Query)
	p.Open = len(p.Items) > 0
	p.clampIndex()
}

// Close closes the picker and clears forced mode.
func (p *PickerState) Close() {
	p.Mode = PickerNone
	p.ForcedMode = PickerNone
	p.Query = ""
	p.Items = nil
	p.SelectedIndex = 0
	p.Open = false
}

// UpdateFromInput re-evaluates picker mode and filtered items from the current composer input.
func (p *PickerState) UpdateFromInput(input string, sources PickerSources) {
	if p.DismissedText != "" && p.DismissedText == input {
		p.Open = false
		p.Mode = PickerNone
		p.Items = nil
		return
	}
	p.DismissedText = ""

	if p.ForcedMode == PickerSkill {
		p.Mode = PickerSkill
		p.Items = buildSkillItems(sources, p.Query)
		p.Open = len(p.Items) > 0
		p.clampIndex()
		return
	}

	// 1. Leading "/" slash command (no whitespace yet).
	if strings.HasPrefix(input, "/") && !strings.ContainsAny(input, " \t\r\n") {
		q := strings.ToLower(strings.TrimPrefix(input, "/"))
		items := buildCommandItems(sources, q)
		p.Mode = PickerCommand
		p.Query = q
		p.Items = items
		p.Open = len(items) > 0
		p.clampIndex()
		return
	}

	// 2. Trailing "@" mention token (matches ChatComposer.tsx /(?:^|[^A-Za-z0-9._%+-])(@[^\s@]*)$/;
	//    supports start-of-line, whitespace, punctuation, and CJK-adjacent "@bot" while ignoring emails).
	if idx := strings.LastIndex(input, "@"); idx >= 0 {
		prevOK := idx == 0 || !isEmailLocalByte(input[idx-1])
		tail := input[idx+1:]
		if prevOK && !strings.ContainsAny(tail, " \t\r\n") {
			q := strings.ToLower(tail)
			items := buildMentionItems(sources, q)
			p.Mode = PickerMention
			p.Query = q
			p.Items = items
			p.Open = len(items) > 0
			p.clampIndex()
			return
		}
	}

	p.Mode = PickerNone
	p.Query = ""
	p.Items = nil
	p.SelectedIndex = 0
	p.Open = false
}

// MoveUp moves selection up by one row (wrapping to the last item).
func (p *PickerState) MoveUp() {
	if !p.Open || len(p.Items) == 0 {
		return
	}
	p.SelectedIndex--
	if p.SelectedIndex < 0 {
		p.SelectedIndex = len(p.Items) - 1
	}
}

// MoveDown moves selection down by one row (wrapping to the first item).
func (p *PickerState) MoveDown() {
	if !p.Open || len(p.Items) == 0 {
		return
	}
	p.SelectedIndex = (p.SelectedIndex + 1) % len(p.Items)
}

// ActiveItem returns the currently highlighted PickerItem.
func (p *PickerState) ActiveItem() (PickerItem, bool) {
	if !p.Open || len(p.Items) == 0 {
		return PickerItem{}, false
	}
	p.clampIndex()
	return p.Items[p.SelectedIndex], true
}

// ApplyItem inserts the chosen item into input according to the active PickerMode
// and closes the picker.
func (p *PickerState) ApplyItem(input string, item PickerItem) string {
	var next string
	switch p.Mode {
	case PickerCommand:
		next = item.InsertText
	case PickerMention:
		if idx := strings.LastIndex(input, "@"); idx >= 0 {
			next = input[:idx] + item.InsertText
		} else {
			next = input + item.InsertText
		}
	default:
		if strings.TrimSpace(input) == "" {
			next = item.InsertText
		} else {
			next = strings.TrimRight(input, " ") + " " + item.InsertText
		}
	}
	p.Close()
	return next
}

// HandleKey processes keyboard navigation keys ("Up"/"ArrowUp", "Down"/"ArrowDown",
// "Enter"/"Tab", "Esc"/"Escape") while the picker is open.
func (p *PickerState) HandleKey(key string, input string) (newInput string, handled bool, selected *PickerItem) {
	if !p.Open || len(p.Items) == 0 {
		return input, false, nil
	}
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "up", "arrowup":
		p.MoveUp()
		return input, true, nil
	case "down", "arrowdown":
		p.MoveDown()
		return input, true, nil
	case "enter", "return", "tab":
		it, ok := p.ActiveItem()
		if !ok {
			return input, false, nil
		}
		cp := it
		return p.ApplyItem(input, it), true, &cp
	case "esc", "escape":
		p.Close()
		p.DismissedText = input
		return input, true, nil
	default:
		return input, false, nil
	}
}

func (p *PickerState) clampIndex() {
	if len(p.Items) == 0 {
		p.SelectedIndex = 0
		return
	}
	if p.SelectedIndex < 0 {
		p.SelectedIndex = 0
	}
	if p.SelectedIndex >= len(p.Items) {
		p.SelectedIndex = len(p.Items) - 1
	}
}

func buildCommandItems(sources PickerSources, query string) []PickerItem {
	var out []PickerItem
	seen := make(map[string]bool)

	for _, cmd := range sources.Commands {
		name := strings.TrimPrefix(strings.TrimSpace(cmd.Name), "/")
		if name == "" {
			continue
		}
		low := strings.ToLower(name)
		if seen[low] {
			continue
		}
		if !matchesQuery(query, name, cmd.Description) {
			continue
		}
		seen[low] = true
		cat := "命令"
		icon := "slash"
		if strings.EqualFold(cmd.Kind, "skill") {
			cat = "技能"
			icon = "lightning"
		}
		out = append(out, PickerItem{
			ID:          "cmd:" + low,
			Name:        "/" + name,
			InsertText:  "/" + name + " ",
			Description: cmd.Description,
			Category:    cat,
			IconName:    icon,
		})
	}

	for _, sk := range sources.Skills {
		name := strings.TrimPrefix(strings.TrimSpace(sk.Name), "/")
		if name == "" {
			continue
		}
		low := strings.ToLower(name)
		if seen[low] {
			continue
		}
		if !matchesQuery(query, name, sk.DisplayName, sk.Description) {
			continue
		}
		seen[low] = true
		out = append(out, PickerItem{
			ID:          "skill:" + low,
			Name:        "/" + name,
			InsertText:  "/" + name + " ",
			Description: sk.Description,
			Category:    "技能",
			IconName:    "lightning",
			SourcePath:  sk.Path,
		})
	}

	for _, def := range builtinSlashCommands {
		low := strings.TrimPrefix(strings.ToLower(def.Name), "/")
		if seen[low] {
			continue
		}
		if !matchesQuery(query, def.Name, def.Description) {
			continue
		}
		seen[low] = true
		out = append(out, def)
	}
	return out
}

func isEmailLocalByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
		b == '.' || b == '_' || b == '%' || b == '+' || b == '-'
}

func buildMentionItems(sources PickerSources, query string) []PickerItem {
	var out []PickerItem
	seen := make(map[string]bool)

	// 1. Specialist Bots (@Bot:<slug>) appear right at the top (1:1 AgentCommandMenu.tsx).
	for _, b := range sources.Bots {
		slug := strings.TrimSpace(b.Slug)
		if slug == "" {
			continue
		}
		lowSlug := strings.ToLower(slug)
		key := "@bot:" + lowSlug
		if seen[key] {
			continue
		}
		desc := strings.TrimSpace(b.Name)
		if d := strings.TrimSpace(b.Description); d != "" {
			if desc != "" && desc != d {
				desc += " · " + d
			} else if desc == "" {
				desc = d
			}
		}
		if query != "" &&
			!strings.Contains("bot", query) &&
			!strings.Contains("bot:"+lowSlug, query) &&
			!matchesQuery(query, slug, b.Name, b.Description) {
			continue
		}
		seen[key] = true
		out = append(out, PickerItem{
			ID:          "bot:" + lowSlug,
			Name:        "@Bot:" + slug,
			InsertText:  "@Bot:" + slug + " ",
			Description: firstNonEmptyStr(desc, "专才 Bot 派单调用"),
			Category:    "Bot",
			IconName:    "bot",
			SourcePath:  "bot:" + slug,
		})
	}

	// 2. Built-in Astrorder system mentions (@黑板 / @浏览器 / @群星 + templates).
	for _, sys := range builtinSystemMentions {
		aliasHit := false
		if query != "" {
			switch {
			case strings.HasPrefix(sys.ID, "sys:blackboard") && (strings.Contains("blackboard", query) || strings.Contains("bb", query)):
				aliasHit = true
			case sys.ID == "sys:browser" && strings.Contains("browser", query):
				aliasHit = true
			case sys.ID == "sys:swarm" && (strings.Contains("stars", query) || strings.Contains("swarm", query)):
				aliasHit = true
			}
		}
		if !aliasHit && !matchesQuery(query, sys.Name, sys.Description) {
			continue
		}
		seen[strings.ToLower(sys.Name)] = true
		out = append(out, sys)
	}

	// 3. Backend session mentions (skills, bots, files).
	for _, m := range sources.Mentions {
		name := strings.TrimPrefix(strings.TrimSpace(m.Name), "@")
		if name == "" {
			continue
		}
		cat := "文件"
		icon := "file"
		displayName := "@" + name
		insert := "@" + name + " "
		key := "@" + strings.ToLower(name)
		switch strings.ToLower(m.Kind) {
		case "skill":
			cat = "技能"
			icon = "lightning"
		case "bot":
			slug := strings.TrimPrefix(strings.TrimPrefix(name, "Bot:"), "bot:")
			displayName = "@Bot:" + slug
			insert = "@Bot:" + slug + " "
			key = "@bot:" + strings.ToLower(slug)
			cat = "Bot"
			icon = "bot"
		case "file":
			if m.Path != "" {
				insert = "@" + m.Path + " "
			}
		}
		if seen[key] {
			continue
		}
		botQueryHit := strings.EqualFold(m.Kind, "bot") && query != "" && strings.Contains("bot", query)
		if !botQueryHit && !matchesQuery(query, displayName, name, m.Description, m.Path) {
			continue
		}
		seen[key] = true
		out = append(out, PickerItem{
			ID:          "mention:" + key,
			Name:        displayName,
			InsertText:  insert,
			Description: firstNonEmptyStr(m.Description, m.Path),
			Category:    cat,
			IconName:    icon,
			SourcePath:  m.Path,
		})
	}

	var flatFiles []api.FileTreeEntry
	flattenFiles(sources.Files, &flatFiles, 128)
	fileCount := 0
	for _, f := range flatFiles {
		if f.IsDir {
			continue
		}
		if !matchesQuery(query, f.Name, f.Path) {
			continue
		}
		key := "@" + strings.ToLower(f.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, PickerItem{
			ID:          "file:" + f.Path,
			Name:        "@" + f.Name,
			InsertText:  "@" + f.Path + " ",
			Description: f.Path,
			Category:    "文件",
			IconName:    "file-code",
			SourcePath:  f.Path,
		})
		fileCount++
		if fileCount >= 16 {
			break
		}
	}
	return out
}

func buildSkillItems(sources PickerSources, query string) []PickerItem {
	var out []PickerItem
	seen := make(map[string]bool)

	for _, sk := range sources.Skills {
		name := strings.TrimSpace(sk.Name)
		if name == "" {
			continue
		}
		low := strings.ToLower(name)
		if seen[low] {
			continue
		}
		label := firstNonEmptyStr(sk.DisplayName, name)
		if !matchesQuery(query, name, label, sk.Description) {
			continue
		}
		seen[low] = true
		out = append(out, PickerItem{
			ID:          "skill:" + low,
			Name:        label,
			InsertText:  "/" + strings.TrimPrefix(name, "/") + " ",
			Description: sk.Description,
			Category:    "技能",
			IconName:    "lightning",
			SourcePath:  sk.Path,
		})
	}

	for _, def := range builtinSkills {
		key := strings.ToLower(strings.TrimSpace(def.InsertText))
		if seen[key] {
			continue
		}
		if !matchesQuery(query, def.Name, def.InsertText, def.Description) {
			continue
		}
		seen[key] = true
		out = append(out, def)
	}
	return out
}

func flattenFiles(entries []api.FileTreeEntry, dst *[]api.FileTreeEntry, limit int) {
	for _, e := range entries {
		if len(*dst) >= limit {
			return
		}
		if !e.IsDir {
			*dst = append(*dst, e)
		}
		if e.Children != nil && len(*e.Children) > 0 {
			flattenFiles(*e.Children, dst, limit)
		}
	}
}

func matchesQuery(query string, fields ...string) bool {
	if query == "" {
		return true
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), query) {
			return true
		}
	}
	return false
}
