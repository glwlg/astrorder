package chat

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// QuickConfirmKind matches frontend/src/domain/quickConfirm.ts QuickConfirmKind.
type QuickConfirmKind string

const (
	QuickConfirmCommitPush  QuickConfirmKind = "commit_push"
	QuickConfirmCommit      QuickConfirmKind = "commit"
	QuickConfirmPush        QuickConfirmKind = "push"
	QuickConfirmDeploy      QuickConfirmKind = "deploy"
	QuickConfirmMerge       QuickConfirmKind = "merge"
	QuickConfirmDestructive QuickConfirmKind = "destructive"
	QuickConfirmExecute     QuickConfirmKind = "execute"
	QuickConfirmGeneric     QuickConfirmKind = "confirm"
)

// QuickConfirmSuggestion mirrors frontend/src/domain/quickConfirm.ts QuickConfirmSuggestion.
type QuickConfirmSuggestion struct {
	Kind        QuickConfirmKind
	ButtonLabel string
	ReplyText   string
	Excerpt     string
	Tone        string // "primary" | "caution"
}

type qcCachedDecision struct {
	Source       string // "decision_model" | "fallback"
	NeedsConfirm bool
	Kind         QuickConfirmKind
}

const (
	qcDecisionCacheLimit = 256
	qcUnconfiguredTTL    = 30 * time.Second
)

var (
	reQCHorizontalRule = regexp.MustCompile(`^\s*(?:(?:[-*_]\s*){3,}|[─━—–]{3,})\s*$`)
	reQCSwarmBoardHint = regexp.MustCompile(`(?i)^\s*run\s+/swarm\s+board\b.*$`)
	reQCFencedCode     = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~")
	reQCDetailsBlock   = regexp.MustCompile(`(?is)<details\b[^>]*>.*?</details>`)
	reQCHTMLComment    = regexp.MustCompile(`(?s)<!--.*?-->`)

	reQCPluginAppendixHeading = regexp.MustCompile(
		`(?i)^(?:(?:modern\s+)?web\s+guidance|chrome\s+extensions?(?:\s+(?:guidance|skill|notes?))?|(?:agent\s+)?(?:skills?|plugins?|hooks?|extensions?|tools?|rtk|mcp)\s+(?:used|usage|disclosure|summary|execution|output|report|notes?|applied)|(?:used|applied|executed)\s+(?:skills?|plugins?|hooks?|extensions?)|已?使用(?:的)?(?:技能|插件|扩展)|技能(?:(?:使用|执行|调用)(?:说明|摘要|披露|清单|信息)?|说明|摘要|披露|清单)|插件(?:(?:执行|输出|使用|调用)(?:摘要|说明|结果|日志|记录|清单|信息)?|摘要|说明|结果|清单)|扩展(?:(?:执行|使用|调用)(?:摘要|说明|结果|日志|记录|清单|信息)?|摘要|说明|结果|清单)|工具执行摘要|合规说明)(?:\s*[(（—–\-:：].*)?$`,
	)
	reQCGenericAppendixHeading = regexp.MustCompile(
		`(?i)^(?:references?|appendix|footnotes?|citations?|sources?|disclaimer|notes?|参考(?:资料|文档|文献|链接)?|附注|附录|免责声明|补充说明|说明)$`,
	)
	reQCTrailingPluginFootnote = regexp.MustCompile(
		`(?i)^(?:>\s*)?[*_` + "`" + `（(\[\s]*(?:(?:modern\s+)?web\s+guidance|consulted\s+` + "`" + `?modern-web-guidance` + "`" + `?` + `|skill\s+disclosure|plugin\s+(?:summary|output|execution)|已?使用技能|插件执行)\s*[:：\]]`,
	)

	reQCPastOrNoConfirm = regexp.MustCompile(
		`(?i)(?:无需(?:用户|再次|额外)?确认|不需要(?:再次|额外)?确认|不必(?:再次)?确认|不用(?:再次)?确认|已(?:经)?完成(?:提交|推送|部署|发布|合并|合入|切流|上线)|已(?:经)?确认(?:并)?(?:提交|推送|执行|完成)|already\s+(?:committed|pushed|deployed|confirmed)|no\s+confirmation\s+(?:needed|required))`,
	)
	reQCOpenChoiceOnly = regexp.MustCompile(
		`(?i)(?:请选择|请先选择|请提供|请输入|请补充|请指定|请告诉我(?:具体|哪个|哪一个|哪项|哪几种|什么)|你更倾向(?:于)?哪|想选哪|先做哪|用哪[种个]|选哪[种个]|选择\s*[A-Za-z1-9]\s*还是|选\s*[A-Za-z1-9]\s*还是|\bwhich\s+(?:option|approach|one)\b|\bplease\s+(?:provide|specify|choose)\b)`,
	)
	reQCOpenAltQuestion = regexp.MustCompile(
		`(?:需要|要|选|用|走|切到|改成|提交到|推送到|部署到|保留|偏向)[^（(）)？?\n]{1,22}还是[^（(）)？?\n]{1,22}[？?]$`,
	)
	reQCParenStrip = regexp.MustCompile(`[（(][^）)\n]{1,60}[）)]`)

	zhActionPattern = `(?:提交|推送|部署|发布|上线|切流|执行|继续|开始|实施|修改|改写|改动|修复|重构|应用|合并|合入|删除|清理|清空|移除|回滚|升级|重启|同步|构建|打包|迁移|落盘|写入|创建|生成|更新|运行|重跑|发送|处理|推进|接管|安装|卸载|启用|停用|切换|恢复|改代码|动手)`

	reQCStrongDirectConfirm = regexp.MustCompile(
		`(?i)(?:直接确认即可|确认即可|确认一下即可|确认就行|说一声(?:即可|就行|就好)|回复\s*[「“"'『]?(?:确认|可以|好|好的|继续|执行|提交|推送|同意|通过|ok|yes|proceed)[」”"'』]?\s*(?:即可|就行|就好|后|继续|开始|触发|以继续|我(?:就|立即|马上|直接|这边|再|会)?)|点(?:击|一下)?\s*[「“"'『]?确认[」”"'』]?\s*(?:即可|继续|按钮)?|给个确认(?:我就|即可|就行)?|(?:待|等|等待)(?:你|您)?(?:的)?(?:确认|回复|点头|同意|批准)|confirm\s+to\s+proceed|reply\s+["']?(?:yes|ok|okay|confirm|proceed)["']?\s+(?:to|and)\b|give\s+me\s+the\s+go-ahead)`,
	)

	qcConfirmPatterns = []*regexp.Regexp{
		reQCStrongDirectConfirm,
		regexp.MustCompile(`(?:请|是否|先|你|您)?确认(?:一下)?[^。！？?\n]{0,48}` + zhActionPattern + `[^。！？?\n]{0,36}(?:吗|么|嘛|了)?[？?]?$`),
		regexp.MustCompile(`(?:请|请你|请您)确认(?:一下)?(?:是否|要不要|需不需要|能否|可否|按(?:此|上述|该|这个)?方案|上述|这个|该)?[^。！？?\n]{0,45}[？?。]?$`),
		regexp.MustCompile(`(?:是否|请|你|您)?确认(?:一下)?(?:没问题|无误|可以|行|同意|按(?:此|上述|这个|该)方案)?(?:吗|么)?[？?]$`),
		regexp.MustCompile(`(?i)(?:如需|如果需要|如果你?需要|如果你?确认|如果你?同意|若需|若确认|若无异议|若没问题|确认无误(?:后|的话)?|无误(?:后|的话)|确认没问题(?:后|的话)?|没问题(?:的话|我就|就)|如无(?:问题|异议)|如果没(?:问题|意见|其他问题)|如果(?:可以|同意|ok|行)(?:的话)?|没意见(?:的话)?|同意(?:的话)?)[^。！？?\n]{0,80}(?:直接确认|确认即可|告诉我|回复(?:我|确认|[「“"'『])|我(?:这边|现在|立即|马上|直接|就|再|便|会)?(?:可以|会|来|帮你|为你|开始|继续)?` + zhActionPattern + `|(?:直接|立即|马上|即可|开始|继续)?` + zhActionPattern + `)`),
		regexp.MustCompile(`(?:你|您)?确认(?:无误|没问题|可以|提交|推送|部署|发布|执行|方案)?后[，,、\s]*(?:我(?:会|再|将|立即|马上|直接|就|这边)?|立即|马上|即可|再帮(?:你|您))[^。！？?\n]{0,75}` + zhActionPattern),
		regexp.MustCompile(`(?:是否(?:需要|要|可以|直接|现在|一并|继续)|(?:还|是否)?需要我|要不要(?:我|现在|直接|顺便)?|要(?:我|现在|直接)|(?:现在|直接)?(?:可以|能|可否|能否)(?:现在|直接|开始)?|现在(?:是否|要|直接)|顺便(?:帮你|为你))[^。！？?\n]{0,60}` + zhActionPattern + `[^。！？?\n]{0,40}(?:吗|么|嘛|了)?[？?]$`),
		regexp.MustCompile(`^(?:(?:现在|直接|立刻|马上|顺便|接下来|那我|我(?:现在|直接)?)?(?:一并|帮你|为你)?)?` + zhActionPattern + `[^。！？?\n]{0,32}(?:吗|么|可以吗|行吗|好吗|行不行|好不好)[？?]$`),
		regexp.MustCompile(`^(?:是否|现在|直接|立刻|马上|确认|继续|接下来)?` + zhActionPattern + `[^。！？?\n]{0,36}[？?]$`),
		regexp.MustCompile(`(?i)(?:这样|这么|按(?:此|这个|上述|上面|该)?(?:方案|思路|计划|方式|步骤|改动)?)(?:` + zhActionPattern + `|改|做|安排)?(?:可以|行|好|ok|没问题|妥当)(?:吗|么)?[？?]$`),
		regexp.MustCompile(`(?i)\b(?:let me know if (?:you(?:'d| would) like me to|i should)|would you like me to|do you want me to|want me to|shall i|should i|can i|may i)\b[^.!?\n]{0,48}\b(?:proceed|continue|go ahead|commit|push|deploy|apply|run|execute|merge|fix|implement|delete|publish|submit|start|update|restart|roll ?back)\b`),
		regexp.MustCompile(`(?i)\b(?:please\s+)?confirm\b[^.!?\n]{0,48}\b(?:proceed|continue|go ahead|commit|push|deploy|apply|run|execute|merge|fix|implement|delete|publish|start|now)\b`),
		regexp.MustCompile(`(?i)\b(?:reply|say)\s+["']?(?:yes|ok|okay|confirm|proceed|go ahead)["']?\b`),
		regexp.MustCompile(`(?i)\b(?:ready to|go ahead and)\s+(?:commit|push|deploy|proceed|apply|execute|merge|publish)\b[^.!?\n]{0,45}(?:\?|\b(?:confirm|go ahead|let me know)\b)`),
	}

	reQCFutureContext = regexp.MustCompile(`(?i)(?:准备|即将|下一步|接下来|待确认|确认后|确认提交后|我会|我将|立即|马上|可以|可直接|直接|ready to|will|going to)`)

	reQCCommitPush  = regexp.MustCompile(`(?i)(?:提交.{0,14}推送|推送.{0,14}提交|\bcommit\b.{0,16}\bpush\b|\bpush\b.{0,16}\bcommit\b)`)
	reQCCommit      = regexp.MustCompile(`(?i)(?:提交(?:代码|更改|改动|变更|到本地)?|\bcommit\b)`)
	reQCPush        = regexp.MustCompile(`(?i)(?:推送(?:到远端|到\s*origin|代码)?|\bpush\b)`)
	reQCDeploy      = regexp.MustCompile(`(?i)(?:切流|发布|部署|上线|deploy-local|\bdeploy\b|\brelease\b|\bpublish\b)`)
	reQCDestructive = regexp.MustCompile(`(?i)(?:回滚|删除|清理|清空|移除|\brollback\b|\bdelete\b)`)
	reQCMerge       = regexp.MustCompile(`(?i)(?:合并|合入|\bmerge\b)`)
	reQCExecute     = regexp.MustCompile(`(?i)(?:修复|修改|改写|改代码|这样改|这么改|实施|应用|执行|重构|迁移|升级|重启|更新|\bapply\b|\bfix\b|\bimplement\b|\bexecute\b)`)

	reQCMdLink        = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	reQCMdInlineCode  = regexp.MustCompile("`([^`]+)`")
	reQCMdBoldStar    = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	reQCMdBoldUnder   = regexp.MustCompile(`__([^_]+)__`)
	reQCMdHeadingLead = regexp.MustCompile(`^\s*#{1,6}\s+`)
	reQCMdQuoteLead   = regexp.MustCompile(`^\s*(?:>\s*)+`)
	reQCMdListLead    = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+`)
	reQCWhitespace    = regexp.MustCompile(`\s+`)
	reQCConfirmWord   = regexp.MustCompile(`(?i)(?:确认|\bconfirm\b|\bapprove\b)`)
)

func isQuickConfirmKind(raw string) (QuickConfirmKind, bool) {
	switch QuickConfirmKind(strings.TrimSpace(raw)) {
	case QuickConfirmCommitPush, QuickConfirmCommit, QuickConfirmPush,
		QuickConfirmDeploy, QuickConfirmMerge, QuickConfirmDestructive,
		QuickConfirmExecute, QuickConfirmGeneric:
		return QuickConfirmKind(strings.TrimSpace(raw)), true
	default:
		return QuickConfirmGeneric, false
	}
}

// BuildQuickConfirmSuggestion mirrors buildQuickConfirmSuggestion in quickConfirm.ts 1:1.
func BuildQuickConfirmSuggestion(kind QuickConfirmKind, excerpt string) QuickConfirmSuggestion {
	safeExcerpt := truncateQCExcerpt(excerpt, 88)
	if safeExcerpt == "" {
		safeExcerpt = "请确认是否继续执行。"
	}
	switch kind {
	case QuickConfirmCommitPush:
		return QuickConfirmSuggestion{Kind: kind, ButtonLabel: "确认提交并推送", ReplyText: "确认，请提交并推送。", Excerpt: safeExcerpt, Tone: "primary"}
	case QuickConfirmCommit:
		return QuickConfirmSuggestion{Kind: kind, ButtonLabel: "确认提交", ReplyText: "确认，请提交。", Excerpt: safeExcerpt, Tone: "primary"}
	case QuickConfirmPush:
		return QuickConfirmSuggestion{Kind: kind, ButtonLabel: "确认推送", ReplyText: "确认，请推送。", Excerpt: safeExcerpt, Tone: "primary"}
	case QuickConfirmDeploy:
		return QuickConfirmSuggestion{Kind: kind, ButtonLabel: "确认发布部署", ReplyText: "确认，请执行发布部署。", Excerpt: safeExcerpt, Tone: "caution"}
	case QuickConfirmDestructive:
		return QuickConfirmSuggestion{Kind: kind, ButtonLabel: "确认执行", ReplyText: "确认，请按上述方案执行。", Excerpt: safeExcerpt, Tone: "caution"}
	case QuickConfirmMerge:
		return QuickConfirmSuggestion{Kind: kind, ButtonLabel: "确认合并", ReplyText: "确认，请执行合并。", Excerpt: safeExcerpt, Tone: "primary"}
	case QuickConfirmExecute:
		return QuickConfirmSuggestion{Kind: kind, ButtonLabel: "确认执行", ReplyText: "确认，请按上述方案执行。", Excerpt: safeExcerpt, Tone: "primary"}
	default:
		return QuickConfirmSuggestion{Kind: QuickConfirmGeneric, ButtonLabel: "确认继续", ReplyText: "确认，请继续。", Excerpt: safeExcerpt, Tone: "primary"}
	}
}

func truncateQCExcerpt(sentence string, maxRunes int) string {
	s := strings.TrimSpace(sentence)
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

func stripQCMarkdownNoise(raw string) string {
	s := reQCMdLink.ReplaceAllString(raw, "$1")
	s = reQCMdInlineCode.ReplaceAllString(s, "$1")
	s = reQCMdBoldStar.ReplaceAllString(s, "$1")
	s = reQCMdBoldUnder.ReplaceAllString(s, "$1")
	s = reQCMdHeadingLead.ReplaceAllString(s, "")
	s = reQCMdQuoteLead.ReplaceAllString(s, "")
	s = reQCMdListLead.ReplaceAllString(s, "")
	s = reQCWhitespace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func splitQCSentences(block string) []string {
	var out []string
	for _, rawLine := range strings.Split(strings.ReplaceAll(block, "\r\n", "\n"), "\n") {
		cleaned := stripQCMarkdownNoise(rawLine)
		if cleaned == "" {
			continue
		}
		var cur strings.Builder
		for _, r := range cleaned {
			cur.WriteRune(r)
			if r == '。' || r == '！' || r == '？' || r == '!' || r == '?' {
				if part := strings.TrimSpace(cur.String()); part != "" {
					out = append(out, part)
				}
				cur.Reset()
			}
		}
		if part := strings.TrimSpace(cur.String()); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func isQCTrailingAppendixHeading(rawLine string) bool {
	trimmed := strings.TrimSpace(rawLine)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 96 {
		return false
	}
	if strings.ContainsAny(trimmed, "。！？?") || reQCConfirmWord.MatchString(trimmed) {
		return false
	}
	decorated := false
	s := trimmed
	if after := reQCMdQuoteLead.ReplaceAllString(s, ""); after != s {
		decorated = true
		s = strings.TrimSpace(after)
	}
	if after := reQCMdHeadingLead.ReplaceAllString(s, ""); after != s {
		decorated = true
		s = strings.TrimSpace(strings.TrimRight(after, "# "))
	}
	s = strings.TrimSpace(strings.TrimLeft(s, "•·▪▫▸▹►➤➜→★☆ "))
	for i := 0; i < 3; i++ {
		prev := s
		s = strings.TrimSpace(strings.Trim(s, "*_`"))
		if s != prev {
			decorated = true
		} else {
			break
		}
	}
	if after := strings.TrimRight(s, ":："); after != s {
		decorated = true
		s = strings.TrimSpace(after)
	}
	if s == "" || utf8.RuneCountInString(s) > 80 {
		return false
	}
	if reQCPluginAppendixHeading.MatchString(s) {
		return true
	}
	if reQCGenericAppendixHeading.MatchString(s) {
		return decorated || utf8.RuneCountInString(trimmed) <= 24
	}
	return false
}

func stripQCTrailingAppendicesAndNoise(raw string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	norm = reQCFencedCode.ReplaceAllString(norm, "\n")
	norm = reQCDetailsBlock.ReplaceAllString(norm, "\n")
	norm = reQCHTMLComment.ReplaceAllString(norm, "")

	rawLines := strings.Split(norm, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, ln := range rawLines {
		// Strip trailing swarm board UI hint lines so they never obscure confirmation sentences.
		if reQCSwarmBoardHint.MatchString(ln) {
			continue
		}
		lines = append(lines, ln)
	}

	trimEnd := func(end int) int {
		for end > 0 {
			tr := strings.TrimSpace(lines[end-1])
			if tr == "" || reQCHorizontalRule.MatchString(tr) {
				end--
				continue
			}
			break
		}
		return end
	}

	end := trimEnd(len(lines))
	for guard := 0; end > 0 && guard < 6; guard++ {
		scanFloor := end - 60
		if scanFloor < 0 {
			scanFloor = 0
		}
		cutIdx := -1
		isFootnote := false
		for i := end - 1; i >= scanFloor; i-- {
			if isQCTrailingAppendixHeading(lines[i]) {
				cutIdx = i
				break
			}
			if i == end-1 && !reQCConfirmWord.MatchString(lines[i]) && reQCTrailingPluginFootnote.MatchString(strings.TrimSpace(lines[i])) {
				cutIdx = i
				isFootnote = true
				break
			}
		}
		if cutIdx < 0 {
			break
		}
		hasSubstantiveBefore := false
		for i := 0; i < cutIdx; i++ {
			tr := strings.TrimSpace(lines[i])
			if tr != "" && !reQCHorizontalRule.MatchString(tr) {
				hasSubstantiveBefore = true
				break
			}
		}
		if !hasSubstantiveBefore {
			break
		}
		if isFootnote {
			end = trimEnd(cutIdx)
			continue
		}
		// Keep appendix if it actually contains a confirmation prompt.
		hasConfirmInTail := false
		for _, ln := range lines[cutIdx+1 : end] {
			for _, sent := range splitQCSentences(ln) {
				if matchQCConfirmationSentence(sent) {
					hasConfirmInTail = true
					break
				}
			}
		}
		if hasConfirmInTail {
			break
		}
		end = trimEnd(cutIdx)
	}
	return strings.Join(lines[:end], "\n")
}

func qcEffectiveProseBlocks(text string) []string {
	cleaned := stripQCTrailingAppendicesAndNoise(text)
	var blocks []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			if b := strings.TrimSpace(strings.Join(cur, "\n")); b != "" {
				blocks = append(blocks, b)
			}
			cur = nil
		}
	}
	for _, ln := range strings.Split(cleaned, "\n") {
		tr := strings.TrimSpace(ln)
		if tr == "" {
			flush()
			continue
		}
		if reQCHorizontalRule.MatchString(tr) {
			continue
		}
		cur = append(cur, ln)
	}
	flush()
	return blocks
}

func matchQCConfirmationSentence(sentence string) bool {
	n := utf8.RuneCountInString(sentence)
	if n < 3 || n > 280 {
		return false
	}
	if reQCPastOrNoConfirm.MatchString(sentence) {
		return false
	}
	hasStrong := reQCStrongDirectConfirm.MatchString(sentence)
	if !hasStrong {
		if reQCOpenChoiceOnly.MatchString(sentence) {
			return false
		}
		if reQCOpenAltQuestion.MatchString(reQCParenStrip.ReplaceAllString(sentence, "")) {
			return false
		}
	}
	for _, pat := range qcConfirmPatterns {
		if pat.MatchString(sentence) {
			return true
		}
	}
	return false
}

func classifyQCActionText(text string) (QuickConfirmKind, bool) {
	switch {
	case reQCCommitPush.MatchString(text):
		return QuickConfirmCommitPush, true
	case reQCCommit.MatchString(text):
		return QuickConfirmCommit, true
	case reQCPush.MatchString(text):
		return QuickConfirmPush, true
	case reQCDeploy.MatchString(text):
		return QuickConfirmDeploy, true
	case reQCDestructive.MatchString(text):
		return QuickConfirmDestructive, true
	case reQCMerge.MatchString(text):
		return QuickConfirmMerge, true
	case reQCExecute.MatchString(text):
		return QuickConfirmExecute, true
	default:
		return "", false
	}
}

// ExtractQuickConfirmTail extracts the cleaned trailing text (up to maxRunes, default 200).
func ExtractQuickConfirmTail(text string, maxRunes int) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = 200
	}
	blocks := qcEffectiveProseBlocks(text)
	var lines []string
	for _, b := range blocks {
		for _, ln := range strings.Split(b, "\n") {
			if c := stripQCMarkdownNoise(ln); c != "" {
				lines = append(lines, c)
			}
		}
	}
	joined := strings.TrimSpace(strings.Join(lines, "\n"))
	if joined == "" {
		return ""
	}
	runes := []rune(joined)
	if len(runes) <= maxRunes {
		return joined
	}
	return strings.TrimSpace(string(runes[len(runes)-maxRunes:]))
}

// ExtractQuickConfirmExcerpt returns the final cleaned prose sentence.
func ExtractQuickConfirmExcerpt(text string) string {
	blocks := qcEffectiveProseBlocks(text)
	for i := len(blocks) - 1; i >= 0; i-- {
		sents := splitQCSentences(blocks[i])
		if len(sents) > 0 {
			return truncateQCExcerpt(sents[len(sents)-1], 88)
		}
	}
	return ""
}

// DetectQuickConfirm inspects an assistant reply and returns a one-click confirmation
// suggestion when it explicitly asks for user go-ahead (1:1 quickConfirm.ts).
func DetectQuickConfirm(text string) *QuickConfirmSuggestion {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	blocks := qcEffectiveProseBlocks(text)
	if len(blocks) == 0 {
		return nil
	}
	lowerStart := int(float64(len(blocks)) * 0.45)
	var indices []int
	start := len(blocks) - 4
	if start < 0 {
		start = 0
	}
	for i := len(blocks) - 1; i >= start; i-- {
		indices = append(indices, i)
	}
	for i := len(blocks) - 5; i >= lowerStart; i-- {
		if strings.HasPrefix(strings.TrimSpace(blocks[i]), ">") {
			indices = append(indices, i)
		}
	}
	for _, bi := range indices {
		sents := splitQCSentences(blocks[bi])
		var prevTail string
		if bi > 0 {
			if ps := splitQCSentences(blocks[bi-1]); len(ps) > 0 {
				prevTail = ps[len(ps)-1]
			}
		}
		for i := len(sents) - 1; i >= 0; i-- {
			sent := sents[i]
			if !matchQCConfirmationSentence(sent) {
				continue
			}
			ctxSent := prevTail
			if i > 0 {
				ctxSent = sents[i-1]
			}
			if kind, ok := classifyQCActionText(sent); ok {
				s := BuildQuickConfirmSuggestion(kind, sent)
				return &s
			}
			if ctxSent != "" && !reQCPastOrNoConfirm.MatchString(ctxSent) && reQCFutureContext.MatchString(ctxSent) {
				if kind, ok := classifyQCActionText(ctxSent); ok {
					s := BuildQuickConfirmSuggestion(kind, sent)
					return &s
				}
			}
			s := BuildQuickConfirmSuggestion(QuickConfirmGeneric, sent)
			return &s
		}
	}
	return nil
}

// resolveQuickConfirmSuggestion consults the cached backend decision model verdict
// (triggering an async probe once per tail200) and falls back cleanly to local keyword detection.
func (v *View) resolveQuickConfirmSuggestion(msgText string) *QuickConfirmSuggestion {
	tail := ExtractQuickConfirmTail(msgText, 200)
	if utf8.RuneCountInString(tail) < 3 {
		return nil
	}
	kw := DetectQuickConfirm(msgText)

	// Offline / unit-test mode (no backend client): instant local keyword detection.
	if v.client == nil {
		return kw
	}

	now := time.Now()
	v.qcMu.RLock()
	cached, hasCached := v.qcCache[tail]
	inFlight := v.qcInFlight[tail]
	unconfUntil := v.qcUnconfiguredUntil
	v.qcMu.RUnlock()

	if hasCached {
		if cached.Source == "decision_model" {
			if !cached.NeedsConfirm {
				return nil
			}
			excerpt := ExtractQuickConfirmExcerpt(msgText)
			if kw != nil && kw.Excerpt != "" {
				excerpt = kw.Excerpt
			}
			if excerpt == "" {
				excerpt = tail
			}
			s := BuildQuickConfirmSuggestion(cached.Kind, excerpt)
			return &s
		}
		return kw
	}

	if now.Before(unconfUntil) {
		return kw
	}

	if !inFlight {
		v.qcMu.Lock()
		if !v.qcInFlight[tail] {
			if v.qcInFlight == nil {
				v.qcInFlight = make(map[string]bool)
			}
			v.qcInFlight[tail] = true
			go v.fetchQuickConfirmVerdict(tail)
		}
		v.qcMu.Unlock()
	}

	// Show local keyword suggestion immediately while backend verdict resolves so UI feels instant;
	// if backend decision_model returns needs_confirm=false it will dismiss cleanly on next frame.
	return kw
}

func (v *View) fetchQuickConfirmVerdict(tail string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	res, err := v.client.DetectQuickConfirm(ctx, tail)

	v.qcMu.Lock()
	delete(v.qcInFlight, tail)
	if v.qcCache == nil {
		v.qcCache = make(map[string]qcCachedDecision)
	}
	if len(v.qcCache) >= qcDecisionCacheLimit {
		for k := range v.qcCache {
			delete(v.qcCache, k)
			break
		}
	}
	if err == nil && res.Source == "decision_model" && res.Configured {
		v.qcUnconfiguredUntil = time.Time{}
		kind, ok := isQuickConfirmKind(res.Kind)
		if !ok {
			kind = QuickConfirmGeneric
		}
		v.qcCache[tail] = qcCachedDecision{
			Source:       "decision_model",
			NeedsConfirm: res.NeedsConfirm,
			Kind:         kind,
		}
	} else {
		if err == nil && (!res.Configured || res.Source == "unconfigured") {
			v.qcUnconfiguredUntil = time.Now().Add(qcUnconfiguredTTL)
		}
		v.qcCache[tail] = qcCachedDecision{Source: "fallback"}
	}
	v.qcMu.Unlock()
	v.streamRev.Notify()
}

// renderQuickConfirmBar renders the 1:1 QuickConfirmBar beneath the latest assistant message
// when the assistant explicitly asks the user for confirmation (matching QuickConfirmBar.tsx).
func (v *View) renderQuickConfirmBar(p theme.Palette, snap viewSnapshot, msg api.Message, text string) {
	if !snap.HasSession || snap.Session.ControlState == "readonly" {
		return
	}
	suggestion := v.resolveQuickConfirmSuggestion(text)
	if suggestion == nil {
		return
	}

	commandID := "quick-confirm:" + msg.ID
	sent := false
	for _, cmd := range snap.AllCommands {
		if cmd.Action == "send" && (cmd.ID == commandID || cmd.TargetID == msg.ID) {
			if cmd.State == "accepted" || cmd.State == "running" || cmd.State == "completed" {
				sent = true
				break
			}
		}
	}
	v.qcMu.RLock()
	if v.qcSent[msg.ID] {
		sent = true
	}
	busy := v.qcBusy[msg.ID]
	v.qcMu.RUnlock()

	turnRunning := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"
	isCaution := suggestion.Tone == "caution"

	barBg := p.CardBg
	barBorder := p.BorderStrong
	badgeBg := p.BlueSoft
	badgeFg := p.Blue
	primaryBg := style.Hex("#2563EB")
	primaryHover := style.Hex("#1D4ED8")
	if isCaution {
		badgeBg = p.OrangeSoft
		badgeFg = p.Orange
		primaryBg = p.Orange
		primaryHover = style.Hex("#D94E16")
		if p.Dark {
			barBg = style.RGB(36, 28, 24)
			barBorder = style.RGB(94, 56, 36)
		} else {
			barBg = style.Hex("#FFF9F5")
			barBorder = style.Hex("#F3CBB6")
		}
	}
	if sent {
		badgeBg = p.EmeraldSoft
		badgeFg = p.Emerald
		barBg = p.CardBg
		barBorder = p.Border
	}

	ui.Row().Key("quick-confirm-"+msg.ID).
		Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Gap(10), style.Align(style.Center), style.Radius(11), style.Background(barBg), style.BorderWidth(1), style.BorderColor(barBorder)).
		Children(func() {
			badgeText := "待确认"
			if sent {
				badgeText = "已确认"
			}
			ui.Box().Style(style.Padding(2, 7), style.Radius(99), style.Background(badgeBg), style.NoShrink(true)).Children(func() {
				ui.Text(badgeText).Style(style.FontSize(11), style.FontWeight(700), style.TextColor(badgeFg), style.SingleLine(true))
			})

			ui.Text(suggestion.Excerpt).
				Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0)).
				Tooltip(suggestion.Excerpt)

			if sent {
				ui.Row().Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					svgIcon("check", 13, p.Emerald)
					ui.Textf("已发送「%s」", suggestion.ReplyText).
						Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Emerald), style.SingleLine(true))
				})
				return
			}

			// Secondary: fill composer for editing
			fillAttrs := []style.Attr{
				style.Height(28), style.Padding(0, 10), style.Gap(5), style.Align(style.Center),
				style.Radius(7), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border),
				style.NoShrink(true),
			}
			if !busy {
				fillAttrs = append(fillAttrs,
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover)),
				)
			}
			fillBtn := ui.Row().Key("qc-fill-" + msg.ID).
				Style(fillAttrs...).
				Disabled(busy).
				Tooltip(fmt.Sprintf("将「%s」填入输入框以便补充说明", suggestion.ReplyText)).
				Label("修改后发")
			fillBtn.Children(func() {
				svgIcon("edit", 12, p.Muted)
				ui.Text("修改后发").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
			})
			if !busy {
				reply := suggestion.ReplyText
				fillBtn.OnClick(func() {
					v.store.Update(func(st *state.State) {
						st.Composer.Input = reply
					})
					v.focusComposerInput()
				})
			}

			// Primary / Caution one-click confirm send
			primaryLabel := suggestion.ButtonLabel
			if busy {
				primaryLabel = "发送中…"
			} else if turnRunning {
				primaryLabel = "本轮执行中…"
			}
			canSend := !busy && !turnRunning
			btnBg := primaryBg
			if !canSend {
				btnBg = p.WellBg
			}
			btnFg := style.Hex("#FFFFFF")
			if !canSend {
				btnFg = p.Muted
			}
			sendAttrs := []style.Attr{
				style.Height(28), style.Padding(0, 12), style.Gap(5), style.Align(style.Center),
				style.Radius(7), style.Background(btnBg), style.NoShrink(true),
			}
			if canSend {
				sendAttrs = append(sendAttrs,
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(primaryHover)),
				)
			}
			sendBtn := ui.Row().Key("qc-send-" + msg.ID).
				Style(sendAttrs...).
				Disabled(!canSend).
				Tooltip("直接发送：" + suggestion.ReplyText).
				Label(suggestion.ButtonLabel)
			sendBtn.Children(func() {
				if busy {
					theme.LiveSpinner(p, 12)
				} else {
					svgIcon("send", 12.5, btnFg)
				}
				ui.Text(primaryLabel).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(btnFg), style.SingleLine(true))
			})
			if canSend {
				sugg := *suggestion
				sendBtn.OnClick(func() {
					v.submitQuickConfirm(snap, msg.ID, sugg)
				})
			}
		})
}

func (v *View) submitQuickConfirm(snap viewSnapshot, messageID string, suggestion QuickConfirmSuggestion) {
	if !snap.HasSession {
		return
	}
	commandID := "quick-confirm:" + messageID
	nowISO := time.Now().UTC().Format(time.RFC3339)

	v.qcMu.Lock()
	if v.qcBusy == nil {
		v.qcBusy = make(map[string]bool)
	}
	if v.qcSent == nil {
		v.qcSent = make(map[string]bool)
	}
	v.qcBusy[messageID] = true
	v.qcMu.Unlock()

	if v.client == nil {
		v.qcMu.Lock()
		delete(v.qcBusy, messageID)
		v.qcSent[messageID] = true
		v.qcMu.Unlock()
		v.store.UpsertCommand(api.Command{
			ID:        commandID,
			AgentID:   snap.Session.AgentID,
			SessionID: snap.Session.ID,
			Action:    "send",
			State:     "accepted",
			Text:      suggestion.ReplyText,
			TargetID:  messageID,
			CreatedAt: nowISO,
		})
		v.store.Update(func(st *state.State) {
			key := snap.SessionKey
			st.Messages[key] = append(st.Messages[key], api.Message{
				ID:        "optimistic-" + commandID,
				SessionID: snap.Session.ID,
				AgentID:   snap.Session.AgentID,
				Role:      "user",
				Kind:      "message",
				Text:      suggestion.ReplyText,
				CreatedAt: nowISO,
				CommandID: commandID,
			})
		})
		v.scrollStreamToEnd()
		v.streamRev.Bump()
		return
	}

	v.scrollStreamToEnd()
	v.streamRev.Bump()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		tid := messageID
		cmd, err := v.client.CreateCommand(ctx, api.CommandPayload{
			ID:            commandID,
			AgentID:       snap.Session.AgentID,
			SessionID:     snap.Session.ID,
			Action:        "send",
			Text:          suggestion.ReplyText,
			AttachmentIDs: []string{},
			TargetID:      &tid,
		})

		v.qcMu.Lock()
		delete(v.qcBusy, messageID)
		if err == nil && cmd.State != "failed" && cmd.State != "cancelled" {
			v.qcSent[messageID] = true
		}
		v.qcMu.Unlock()

		if err != nil {
			v.store.PushToast("快捷确认发送失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else if cmd.ID != "" {
			v.store.UpsertCommand(cmd)
		}
		v.streamRev.Notify()
	}()
}
