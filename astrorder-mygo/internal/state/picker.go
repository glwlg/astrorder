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

// PickerSources supplies dynamic backend commands, mentions, skills, and workspace files.
type PickerSources struct {
	Commands []api.AgentCommand
	Mentions []api.AgentMention
	Skills   []api.SessionSkill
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
	{ID: "sys:blackboard", Name: "@黑板", InsertText: "@黑板 ", Description: "作战黑板：读取或写入共享事实、架构决策与工件", Category: "系统", IconName: "blackboard"},
	{ID: "sys:browser", Name: "@浏览器", InsertText: "@浏览器 ", Description: "浏览器自动化辅助浏览与网页交互", Category: "系统", IconName: "noosphere"},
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

	// 2. Trailing "@" mention token (must be at start or preceded by whitespace).
	if idx := strings.LastIndex(input, "@"); idx >= 0 {
		prevOK := idx == 0 || strings.ContainsRune(" \t\r\n([", rune(input[idx-1]))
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

func buildMentionItems(sources PickerSources, query string) []PickerItem {
	var out []PickerItem
	seen := make(map[string]bool)

	for _, sys := range builtinSystemMentions {
		if !matchesQuery(query, sys.Name, sys.Description) {
			continue
		}
		seen[strings.ToLower(sys.Name)] = true
		out = append(out, sys)
	}

	for _, m := range sources.Mentions {
		name := strings.TrimPrefix(strings.TrimSpace(m.Name), "@")
		if name == "" {
			continue
		}
		key := "@" + strings.ToLower(name)
		if seen[key] {
			continue
		}
		if !matchesQuery(query, name, m.Description, m.Path) {
			continue
		}
		seen[key] = true
		cat := "文件"
		icon := "file"
		insert := "@" + name + " "
		switch strings.ToLower(m.Kind) {
		case "skill":
			cat = "技能"
			icon = "lightning"
		case "bot":
			cat = "助手"
			icon = "bot"
		case "file":
			if m.Path != "" {
				insert = "@" + m.Path + " "
			}
		}
		out = append(out, PickerItem{
			ID:          "mention:" + key,
			Name:        "@" + name,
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
