export type QuickConfirmKind =
  | 'commit_push'
  | 'commit'
  | 'push'
  | 'deploy'
  | 'merge'
  | 'destructive'
  | 'execute'
  | 'confirm'

export interface QuickConfirmSuggestion {
  kind: QuickConfirmKind
  buttonLabel: string
  replyText: string
  excerpt: string
  tone: 'primary' | 'caution'
}

const HORIZONTAL_RULE_LINE = /^\s*(?:(?:[-*_]\s*){3,}|[─━—–]{3,})\s*$/

const PLUGIN_APPENDIX_HEADING_PATTERN =
  /^(?:(?:modern\s+)?web\s+guidance|chrome\s+extensions?(?:\s+(?:guidance|skill|notes?))?|(?:agent\s+)?(?:skills?|plugins?|hooks?|extensions?|tools?|rtk|mcp)\s+(?:used|usage|disclosure|summary|execution|output|report|notes?|applied)|(?:used|applied|executed)\s+(?:skills?|plugins?|hooks?|extensions?)|已?使用(?:的)?(?:技能|插件|扩展)|技能(?:(?:使用|执行|调用)(?:说明|摘要|披露|清单|信息)?|说明|摘要|披露|清单)|插件(?:(?:执行|输出|使用|调用)(?:摘要|说明|结果|日志|记录|清单|信息)?|摘要|说明|结果|清单)|扩展(?:(?:执行|使用|调用)(?:摘要|说明|结果|清单|信息)?|摘要|说明|结果|清单)|工具执行摘要|合规说明)(?:\s*[(（—–\-:：].*)?$/i

const GENERIC_APPENDIX_HEADING_PATTERN =
  /^(?:references?|appendix|footnotes?|citations?|sources?|disclaimer|notes?|参考(?:资料|文档|文献|链接)?|附注|附录|免责声明|补充说明|说明)$/i

const TRAILING_PLUGIN_FOOTNOTE_PATTERN =
  /^(?:>\s*)?[*_`（(\[\s]*(?:(?:modern\s+)?web\s+guidance|consulted\s+`?modern-web-guidance`?|skill\s+disclosure|plugin\s+(?:summary|output|execution)|已?使用技能|插件执行)\s*[:：\]]/i

const TRAILING_APPENDIX_SCAN_LINES = 60

const PAST_OR_NO_CONFIRM_PATTERN =
  /(?:无需(?:用户|再次|额外)?确认|不需要(?:再次|额外)?确认|不必(?:再次)?确认|不用(?:再次)?确认|已(?:经)?完成(?:提交|推送|部署|发布|合并|合入|切流|上线)|已(?:经)?确认(?:并)?(?:提交|推送|执行|完成)|already\s+(?:committed|pushed|deployed|confirmed)|no\s+confirmation\s+(?:needed|required))/i

const OPEN_CHOICE_ONLY_PATTERN =
  /(?:请选择|请先选择|请提供|请输入|请补充|请指定|请告诉我(?:具体|哪个|哪一个|哪项|哪几种|什么)|你更倾向(?:于)?哪|想选哪|先做哪|用哪[种个]|选哪[种个]|选择\s*[A-Za-z1-9]\s*还是|选\s*[A-Za-z1-9]\s*还是|\bwhich\s+(?:option|approach|one)\b|\bplease\s+(?:provide|specify|choose)\b)/i

// Reject open-choice "A 还是 B？" questions (outside parenthetical notes) that cannot be answered by a single "确认".
const OPEN_ALTERNATIVE_QUESTION_PATTERN =
  /(?:需要|要|选|用|走|切到|改成|提交到|推送到|部署到|保留|偏向)[^（(）)？?\n]{1,22}还是[^（(）)？?\n]{1,22}[？?]$/

const ZH_ACTION =
  '(?:提交|推送|部署|发布|上线|切流|执行|继续|开始|实施|修改|改写|改动|修复|重构|应用|合并|合入|删除|清理|清空|移除|回滚|升级|重启|同步|构建|打包|迁移|落盘|写入|创建|生成|更新|运行|重跑|发送|处理|推进|接管|安装|卸载|启用|停用|切换|恢复|改代码|动手)'

const STRONG_DIRECT_CONFIRM_PATTERN =
  /(?:直接确认即可|确认即可|确认一下即可|确认就行|说一声(?:即可|就行|就好)|回复\s*[「“"'『]?(?:确认|可以|好|好的|继续|执行|提交|推送|同意|通过|ok|yes|proceed)[」”"'』]?\s*(?:即可|就行|就好|后|继续|开始|触发|以继续|我(?:就|立即|马上|直接|这边|再|会)?)|点(?:击|一下)?\s*[「“"'『]?确认[」”"'』]?\s*(?:即可|继续|按钮)?|给个确认(?:我就|即可|就行)?|(?:待|等|等待)(?:你|您)?(?:的)?(?:确认|回复|点头|同意|批准)|confirm\s+to\s+proceed|reply\s+["']?(?:yes|ok|okay|confirm|proceed)["']?\s+(?:to|and)\b|give\s+me\s+the\s+go-ahead)/i

const CONFIRM_REQUEST_PATTERNS: RegExp[] = [
  STRONG_DIRECT_CONFIRM_PATTERN,
  // 1. "确认现在提交并推送吗？" / "是否确认提交并推送？" / "确认按上述方案修复吗？"
  new RegExp(
    `(?:请|是否|先|你|您)?确认(?:一下)?[^。！？?\\n]{0,48}${ZH_ACTION}[^。！？?\\n]{0,36}(?:吗|么|嘛|了)?[？?]?$`,
  ),
  // 2. "请确认是否继续 / 请确认这个方案 / 确认没问题吗？ / 确认可以吗？"
  /(?:请|请你|请您)确认(?:一下)?(?:是否|要不要|需不需要|能否|可否|按(?:此|上述|该|这个)?方案|上述|这个|该)?[^。！？?\n]{0,45}[？?。]?$/,
  /(?:是否|请|你|您)?确认(?:一下)?(?:没问题|无误|可以|行|同意|按(?:此|上述|这个|该)方案)?(?:吗|么)?[？?]$/,
  // 3. Conditional go-ahead: "确认无误的话，我立即提交并推送" / "没问题的话直接开始" / "如需清理，告诉我即可"
  new RegExp(
    `(?:如需|如果需要|如果你?需要|如果你?确认|如果你?同意|若需|若确认|若无异议|若没问题|确认无误(?:后|的话)?|无误(?:后|的话)|确认没问题(?:后|的话)?|没问题(?:的话|我就|就)|如无(?:问题|异议)|如果没(?:问题|意见|其他问题)|如果(?:可以|同意|ok|行)(?:的话)?|没意见(?:的话)?|同意(?:的话)?)[^。！？?\\n]{0,80}(?:直接确认|确认即可|告诉我|回复(?:我|确认|[「“"'『])|我(?:这边|现在|立即|马上|直接|就|再|便|会)?(?:可以|会|来|帮你|为你|开始|继续)?${ZH_ACTION}|(?:直接|立即|马上|即可|开始|继续)?${ZH_ACTION})`,
    'i',
  ),
  // 4. "确认后，我立即提交并推送" / "确认提交后，我会在干净临时 worktree 上...再推送"
  new RegExp(
    `(?:你|您)?确认(?:无误|没问题|可以|提交|推送|部署|发布|执行|方案)?后[，,、\\s]*(?:我(?:会|再|将|立即|马上|直接|就|这边)?|立即|马上|即可|再帮(?:你|您))[^。！？?\\n]{0,75}${ZH_ACTION}`,
  ),
  // 5. Yes/no action questions: "是否需要我现在把改动提交并推送到 origin/master？" / "可以现在提交并推送吗？"
  new RegExp(
    `(?:是否(?:需要|要|可以|直接|现在|一并|继续)|(?:还|是否)?需要我|要不要(?:我|现在|直接|顺便)?|要(?:我|现在|直接)|(?:现在|直接)?(?:可以|能|可否|能否)(?:现在|直接|开始)?|现在(?:是否|要|直接)|顺便(?:帮你|为你))[^。！？?\\n]{0,60}${ZH_ACTION}[^。！？?\\n]{0,40}(?:吗|么|嘛|了)?[？?]$`,
  ),
  // 6. Short direct action question: "现在提交并推送吗？" / "继续吗？" / "直接提交并推送可以吗？"
  new RegExp(
    `^(?:(?:现在|直接|立刻|马上|顺便|接下来|那我|我(?:现在|直接)?)?(?:一并|帮你|为你)?)?${ZH_ACTION}[^。！？?\\n]{0,32}(?:吗|么|可以吗|行吗|好吗|行不行|好不好)[？?]$`,
  ),
  // 7. Concise action question: "是否继续下一阶段？" / "是否提交本次改动？" / "现在推送到 origin/master？"
  new RegExp(`^(?:是否|现在|直接|立刻|马上|确认|继续|接下来)?${ZH_ACTION}[^。！？?\\n]{0,36}[？?]$`),
  // 8. Proposal approval question: "这样改可以吗？" / "按这个方案合入可以吗？" / "按这个方案处理行吗？"
  new RegExp(
    `(?:这样|这么|按(?:此|这个|上述|上面|该)?(?:方案|思路|计划|方式|步骤|改动)?)(?:${ZH_ACTION}|改|做|安排)?(?:可以|行|好|ok|没问题|妥当)(?:吗|么)?[？?]$`,
    'i',
  ),
  // 9. English confirmation & go-ahead prompts
  /\b(?:let me know if (?:you(?:'d| would) like me to|i should)|would you like me to|do you want me to|want me to|shall i|should i|can i|may i)\b[^.!?\n]{0,48}\b(?:proceed|continue|go ahead|commit|push|deploy|apply|run|execute|merge|fix|implement|delete|publish|submit|start|update|restart|roll ?back)\b/i,
  /\b(?:please\s+)?confirm\b[^.!?\n]{0,48}\b(?:proceed|continue|go ahead|commit|push|deploy|apply|run|execute|merge|fix|implement|delete|publish|start|now)\b/i,
  /\b(?:reply|say)\s+["']?(?:yes|ok|okay|confirm|proceed|go ahead)["']?\b/i,
  /\b(?:ready to|go ahead and)\s+(?:commit|push|deploy|proceed|apply|execute|merge|publish)\b[^.!?\n]{0,45}(?:\?|\b(?:confirm|go ahead|let me know)\b)/i,
]

const FUTURE_ACTION_CONTEXT_PATTERN =
  /(?:准备|即将|下一步|接下来|待确认|确认后|确认提交后|我会|我将|立即|马上|可以|可直接|直接|ready to|will|going to)/i

function stripMarkdownNoise(raw: string): string {
  return raw
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/__([^_]+)__/g, '$1')
    .replace(/(^|\s)\*([^*\n]+)\*(?=\s|$)/g, '$1$2')
    .replace(/^\s*#{1,6}\s+/, '')
    .replace(/^\s*(?:>\s*)+/, '')
    .replace(/^\s*(?:[-*+]|\d+[.)])\s+/, '')
    .replace(/\s+/g, ' ')
    .trim()
}

function truncateExcerpt(sentence: string, maxLen = 88): string {
  if (sentence.length <= maxLen) return sentence
  return `${sentence.slice(0, maxLen - 1).trimEnd()}…`
}

function classifyActionText(text: string): Omit<QuickConfirmSuggestion, 'excerpt'> | null {
  if (/(?:提交.{0,14}推送|推送.{0,14}提交|\bcommit\b.{0,16}\bpush\b|\bpush\b.{0,16}\bcommit\b)/i.test(text)) {
    return {
      kind: 'commit_push',
      buttonLabel: '确认提交并推送',
      replyText: '确认，请提交并推送。',
      tone: 'primary',
    }
  }
  if (/(?:提交(?:代码|更改|改动|变更|到本地)?|\bcommit\b)/i.test(text)) {
    return {
      kind: 'commit',
      buttonLabel: '确认提交',
      replyText: '确认，请提交。',
      tone: 'primary',
    }
  }
  if (/(?:推送(?:到远端|到\s*origin|代码)?|\bpush\b)/i.test(text)) {
    return {
      kind: 'push',
      buttonLabel: '确认推送',
      replyText: '确认，请推送。',
      tone: 'primary',
    }
  }
  if (/(?:切流|发布|部署|上线|\bdeploy\b|\brelease\b|\bpublish\b)/i.test(text)) {
    return {
      kind: 'deploy',
      buttonLabel: '确认发布部署',
      replyText: '确认，请执行发布部署。',
      tone: 'caution',
    }
  }
  if (/(?:回滚|删除|清理|清空|移除|\brollback\b|\bdelete\b)/i.test(text)) {
    return {
      kind: 'destructive',
      buttonLabel: '确认执行',
      replyText: '确认，请按上述方案执行。',
      tone: 'caution',
    }
  }
  if (/(?:合并|合入|\bmerge\b)/i.test(text)) {
    return {
      kind: 'merge',
      buttonLabel: '确认合并',
      replyText: '确认，请执行合并。',
      tone: 'primary',
    }
  }
  if (/(?:修复|修改|改写|改代码|这样改|这么改|实施|应用|执行|重构|迁移|升级|重启|\bapply\b|\bfix\b|\bimplement\b|\bexecute\b)/i.test(text)) {
    return {
      kind: 'execute',
      buttonLabel: '确认执行',
      replyText: '确认，请按上述方案执行。',
      tone: 'primary',
    }
  }
  return null
}

function classifyConfirmation(sentence: string, contextSentence?: string): QuickConfirmSuggestion {
  const excerpt = truncateExcerpt(sentence)
  const direct = classifyActionText(sentence)
  if (direct) {
    return { ...direct, excerpt }
  }

  // If the confirmation question itself is generic (e.g. "确认继续吗？" / "回复「确认」即可"),
  // borrow the pending action from the immediately preceding future-tense sentence when unambiguous.
  if (
    contextSentence &&
    !PAST_OR_NO_CONFIRM_PATTERN.test(contextSentence) &&
    FUTURE_ACTION_CONTEXT_PATTERN.test(contextSentence)
  ) {
    const inherited = classifyActionText(contextSentence)
    if (inherited) {
      return { ...inherited, excerpt }
    }
  }

  return {
    kind: 'confirm',
    buttonLabel: '确认继续',
    replyText: '确认，请继续。',
    excerpt,
    tone: 'primary',
  }
}

function splitSentences(block: string): string[] {
  const out: string[] = []
  for (const rawLine of block.split(/\r?\n+/)) {
    const cleaned = stripMarkdownNoise(rawLine)
    if (!cleaned) continue
    for (const part of cleaned.split(/(?<=[。！？!?])\s*/)) {
      const trimmed = part.trim()
      if (trimmed) out.push(trimmed)
    }
  }
  return out
}

function stripParentheticals(text: string): string {
  return text.replace(/[（(][^）)\n]{1,60}[）)]/g, '')
}

function matchConfirmationSentence(sentence: string): boolean {
  if (!sentence || sentence.length < 3 || sentence.length > 280) return false
  if (PAST_OR_NO_CONFIRM_PATTERN.test(sentence)) return false
  const hasStrongDirect = STRONG_DIRECT_CONFIRM_PATTERN.test(sentence)
  if (!hasStrongDirect) {
    if (OPEN_CHOICE_ONLY_PATTERN.test(sentence)) return false
    if (OPEN_ALTERNATIVE_QUESTION_PATTERN.test(stripParentheticals(sentence))) return false
  }
  return CONFIRM_REQUEST_PATTERNS.some((pattern) => pattern.test(sentence))
}

export function isQuickConfirmKind(value: unknown): value is QuickConfirmKind {
  return (
    value === 'commit_push' ||
    value === 'commit' ||
    value === 'push' ||
    value === 'deploy' ||
    value === 'merge' ||
    value === 'destructive' ||
    value === 'execute' ||
    value === 'confirm'
  )
}

export function buildQuickConfirmSuggestion(
  kind: QuickConfirmKind,
  excerpt: string,
): QuickConfirmSuggestion {
  const safeExcerpt = truncateExcerpt(excerpt || '请确认是否继续执行。')
  switch (kind) {
    case 'commit_push':
      return {
        kind,
        buttonLabel: '确认提交并推送',
        replyText: '确认，请提交并推送。',
        excerpt: safeExcerpt,
        tone: 'primary',
      }
    case 'commit':
      return {
        kind,
        buttonLabel: '确认提交',
        replyText: '确认，请提交。',
        excerpt: safeExcerpt,
        tone: 'primary',
      }
    case 'push':
      return {
        kind,
        buttonLabel: '确认推送',
        replyText: '确认，请推送。',
        excerpt: safeExcerpt,
        tone: 'primary',
      }
    case 'deploy':
      return {
        kind,
        buttonLabel: '确认发布部署',
        replyText: '确认，请执行发布部署。',
        excerpt: safeExcerpt,
        tone: 'caution',
      }
    case 'destructive':
      return {
        kind,
        buttonLabel: '确认执行',
        replyText: '确认，请按上述方案执行。',
        excerpt: safeExcerpt,
        tone: 'caution',
      }
    case 'merge':
      return {
        kind,
        buttonLabel: '确认合并',
        replyText: '确认，请执行合并。',
        excerpt: safeExcerpt,
        tone: 'primary',
      }
    case 'execute':
      return {
        kind,
        buttonLabel: '确认执行',
        replyText: '确认，请按上述方案执行。',
        excerpt: safeExcerpt,
        tone: 'primary',
      }
    default:
      return {
        kind: 'confirm',
        buttonLabel: '确认继续',
        replyText: '确认，请继续。',
        excerpt: safeExcerpt,
        tone: 'primary',
      }
  }
}

function isHorizontalRuleLine(line: string): boolean {
  return HORIZONTAL_RULE_LINE.test(line)
}

function normalizeHeadingForAppendixCheck(rawLine: string): {
  text: string
  decorated: boolean
} {
  let s = rawLine.trim()
  if (!s) return { text: '', decorated: false }
  let decorated = false

  // Strip blockquote prefix(es)
  const afterQuote = s.replace(/^(?:>\s*)+/, '')
  if (afterQuote !== s) {
    decorated = true
    s = afterQuote.trim()
  }

  // Strip ATX heading prefix
  const afterHash = s.replace(/^#{1,6}\s+/, '').replace(/\s+#+$/, '')
  if (afterHash !== s) {
    decorated = true
    s = afterHash.trim()
  }

  // Strip leading emoji/symbol bullets often placed before plugin section headings
  s = s
    .replace(/^[\u2600-\u27BF\uFE0F\u200D•·▪▫▸▹►➤➜→★☆]+\s*/u, '')
    .replace(/^(?:\p{Extended_Pictographic}[\uFE0F\u200D]*)+\s*/u, '')
    .trim()

  // Unwrap repeated bold/italic/code wrappers (e.g. ### **Modern Web Guidance**)
  for (let i = 0; i < 3; i += 1) {
    const unwrapped = s
      .replace(/^\*{1,3}([\s\S]+?)\*{1,3}$/, '$1')
      .replace(/^_{1,3}([\s\S]+?)_{1,3}$/, '$1')
      .replace(/^`([^`]+)`$/, '$1')
      .trim()
    if (unwrapped === s) break
    decorated = true
    s = unwrapped
  }

  // Strip trailing colon(s)
  const afterColon = s.replace(/[:：]+$/, '').trim()
  if (afterColon !== s) {
    decorated = true
    s = afterColon
  }

  return { text: s, decorated }
}

function isTrailingAppendixHeading(rawLine: string): boolean {
  const trimmed = rawLine.trim()
  if (!trimmed || trimmed.length > 96) return false
  // Never mistake an actual confirmation sentence or question for a section heading.
  if (/[。！？?]/.test(trimmed) || /(?:确认|\bconfirm\b|\bapprove\b)/i.test(trimmed)) {
    return false
  }
  const { text, decorated } = normalizeHeadingForAppendixCheck(trimmed)
  if (!text || text.length > 80) return false
  if (PLUGIN_APPENDIX_HEADING_PATTERN.test(text)) {
    return true
  }
  if (GENERIC_APPENDIX_HEADING_PATTERN.test(text)) {
    // Allow standalone generic heading lines (short title, or decorated with # / ** / > / :).
    return decorated || trimmed.length <= 24
  }
  return false
}

function isTrailingPluginFootnote(rawLine: string): boolean {
  const trimmed = rawLine.trim()
  if (!trimmed) return false
  if (/(?:确认|\bconfirm\b|\bapprove\b)/i.test(trimmed)) return false
  return TRAILING_PLUGIN_FOOTNOTE_PATTERN.test(trimmed)
}

function isMarkdownHeadingLine(rawLine: string): boolean {
  const trimmed = rawLine.trim()
  if (!trimmed) return false
  if (/^#{1,6}\s+\S/.test(trimmed)) return true
  if (/^(?:\*{2}|__)[^*_]+(?:\*{2}|__)[:：]?$/.test(trimmed) && !/[。！？?]/.test(trimmed)) {
    return true
  }
  return false
}

function trimTrailingBlankAndRuleLines(lines: string[], end: number): number {
  let cursor = end
  while (cursor > 0) {
    const trimmed = lines[cursor - 1].trim()
    if (!trimmed || isHorizontalRuleLine(trimmed)) {
      cursor -= 1
      continue
    }
    break
  }
  return cursor
}

function hasSubstantiveLines(lines: string[], end: number): boolean {
  for (let i = 0; i < end; i += 1) {
    const trimmed = lines[i].trim()
    if (trimmed && !isHorizontalRuleLine(trimmed)) {
      return true
    }
  }
  return false
}

function linesContainConfirmation(lines: string[]): boolean {
  for (const rawLine of lines) {
    const cleaned = stripMarkdownNoise(rawLine)
    if (!cleaned) continue
    for (const part of cleaned.split(/(?<=[。！？!?])\s*/)) {
      if (matchConfirmationSentence(part.trim())) {
        return true
      }
    }
  }
  return false
}

function findAppendixSectionEnd(lines: string[], startIdx: number, endLimit: number): number {
  let cursor = startIdx + 1
  while (cursor < endLimit) {
    const trimmed = lines[cursor].trim()
    if (!trimmed) {
      cursor += 1
      continue
    }
    if (isHorizontalRuleLine(trimmed)) {
      return cursor
    }
    if (isMarkdownHeadingLine(trimmed) && !isTrailingAppendixHeading(trimmed)) {
      return cursor
    }
    // Stop before a non-list paragraph that itself asks for confirmation.
    const isListContinuation = /^(?:[-*+•]|\d+[.)])\s+/.test(trimmed) || /^\s{2,}/.test(lines[cursor])
    if (!isListContinuation && linesContainConfirmation([trimmed])) {
      return cursor
    }
    cursor += 1
  }
  return endLimit
}

function stripTrailingAppendicesAndNoise(raw: string): string {
  const normalized = raw
    .replace(/\r\n?/g, '\n')
    .replace(/```[\s\S]*?```/g, '\n')
    .replace(/~~~[\s\S]*?~~~/g, '\n')
    .replace(/<details\b[^>]*>[\s\S]*?<\/details>/gi, '\n')
    .replace(/<!--[\s\S]*?-->/g, '')

  let lines = normalized.split('\n')
  let end = trimTrailingBlankAndRuleLines(lines, lines.length)

  // Iteratively strip trailing plugin/skill disclosure appendices & standalone footnotes
  // (e.g. "### Modern Web Guidance", "**Modern Web Guidance**", "### Skills Used", "### References").
  let guard = 0
  while (end > 0 && guard < 8) {
    guard += 1
    const scanFloor = Math.max(0, end - TRAILING_APPENDIX_SCAN_LINES)
    let cutIdx = -1
    let isFootnote = false

    for (let i = end - 1; i >= scanFloor; i -= 1) {
      const line = lines[i]
      if (isTrailingAppendixHeading(line)) {
        cutIdx = i
        break
      }
      if (i === end - 1 && isTrailingPluginFootnote(line)) {
        cutIdx = i
        isFootnote = true
        break
      }
    }

    if (cutIdx < 0) break

    if (isFootnote) {
      if (!hasSubstantiveLines(lines, cutIdx)) break
      end = trimTrailingBlankAndRuleLines(lines, cutIdx)
      continue
    }

    const tailAfterHeading = lines.slice(cutIdx + 1, end)
    const sectionEnd = findAppendixSectionEnd(lines, cutIdx, end)

    if (sectionEnd < end) {
      // A real section or confirmation prompt appears AFTER the plugin appendix:
      // splice out only the plugin appendix section so the trailing confirmation stays intact.
      const before = lines.slice(0, trimTrailingBlankAndRuleLines(lines, cutIdx))
      const after = lines.slice(sectionEnd)
      const combined = [...before, '', ...after]
      if (!hasSubstantiveLines(combined, combined.length)) break
      lines = combined
      end = trimTrailingBlankAndRuleLines(lines, lines.length)
      continue
    }

    // If the appendix itself contains an explicit confirmation request (rare), do not cut it away.
    if (linesContainConfirmation(tailAfterHeading)) break
    if (!hasSubstantiveLines(lines, cutIdx)) break
    end = trimTrailingBlankAndRuleLines(lines, cutIdx)
  }

  return lines.slice(0, end).join('\n')
}

function effectiveProseBlocks(text: string): string[] {
  const cleaned = stripTrailingAppendicesAndNoise(text)
  return cleaned
    .split(/\n{2,}/)
    .map((block) =>
      block
        .split('\n')
        .filter((line) => !isHorizontalRuleLine(line))
        .join('\n')
        .trim(),
    )
    .filter(Boolean)
}

/**
 * Extracts the cleaned trailing text (up to maxChars, default 200) of an assistant
 * reply for fast decision-model classification, stripping fenced code blocks and
 * trailing reference appendices (e.g. Modern Web Guidance).
 */
export function extractQuickConfirmTail(
  text: string | null | undefined,
  maxChars = 200,
): string {
  if (!text || !text.trim()) return ''
  const blocks = effectiveProseBlocks(text)
  const joined = blocks
    .map((b) =>
      b
        .split(/\r?\n+/)
        .map((line) => stripMarkdownNoise(line))
        .filter(Boolean)
        .join('\n'),
    )
    .filter(Boolean)
    .join('\n')
    .trim()
  if (!joined) return ''
  const chars = Array.from(joined)
  if (chars.length <= maxChars) return joined
  return chars.slice(-maxChars).join('').trim()
}

export function extractQuickConfirmExcerpt(text: string | null | undefined): string {
  if (!text || !text.trim()) return ''
  const blocks = effectiveProseBlocks(text)
  for (let i = blocks.length - 1; i >= 0; i -= 1) {
    const sentences = splitSentences(blocks[i])
    if (sentences.length > 0) {
      return truncateExcerpt(sentences[sentences.length - 1])
    }
  }
  return ''
}

/**
 * Inspects an assistant reply and returns a structured one-click confirmation
 * suggestion when the message explicitly asks the user for a go-ahead / confirmation.
 */
export function detectQuickConfirm(text: string | null | undefined): QuickConfirmSuggestion | null {
  if (!text || !text.trim()) return null

  const effectiveBlocks = effectiveProseBlocks(text)
  if (effectiveBlocks.length === 0) return null

  // Scan the final 4 prose blocks (bottom-up), plus any callout blockquotes in the lower half.
  const lowerStart = Math.max(0, Math.floor(effectiveBlocks.length * 0.45))
  const candidateIndices: number[] = []

  for (let i = effectiveBlocks.length - 1; i >= Math.max(0, effectiveBlocks.length - 4); i -= 1) {
    candidateIndices.push(i)
  }
  for (let i = effectiveBlocks.length - 5; i >= lowerStart; i -= 1) {
    if (/^\s*>/.test(effectiveBlocks[i])) {
      candidateIndices.push(i)
    }
  }

  for (const blockIdx of candidateIndices) {
    const sentences = splitSentences(effectiveBlocks[blockIdx])
    const prevBlockTail =
      blockIdx > 0 ? splitSentences(effectiveBlocks[blockIdx - 1]).slice(-1)[0] : undefined
    for (let i = sentences.length - 1; i >= 0; i -= 1) {
      const sentence = sentences[i]
      if (matchConfirmationSentence(sentence)) {
        const contextSentence = i > 0 ? sentences[i - 1] : prevBlockTail
        return classifyConfirmation(sentence, contextSentence)
      }
    }
  }

  return null
}
