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

const TRAILING_APPENDIX_HEADING =
  /^(?:#{1,6}\s*|\*{2})?(?:modern web guidance|references?|appendix|参考(?:资料|文档)?|附注|说明)\b/i

const PAST_OR_NO_CONFIRM_PATTERN =
  /(?:无需(?:用户|再次|额外)?确认|不需要(?:再次|额外)?确认|不必(?:再次)?确认|已(?:经)?完成(?:提交|推送|部署|发布|合并)|已(?:经)?确认(?:并)?(?:提交|推送|执行|完成)|already\s+(?:committed|pushed|deployed|confirmed)|no\s+confirmation\s+(?:needed|required))/i

const OPEN_CHOICE_ONLY_PATTERN =
  /(?:请选择|请先选择|请提供|请输入|请补充|请告知|请告诉我(?:具体|哪个|哪一个|哪项|哪几种)|你更倾向(?:于)?哪|想选哪|选择\s*[A-Za-z1-9]\s*还是|选\s*[A-Za-z1-9]\s*还是)/i

const STRONG_DIRECT_CONFIRM_PATTERN =
  /(?:直接确认即可|确认即可|回复\s*[「“"'『]?确认[」”"'』]?\s*(?:即可|后|继续)|点(?:击|一下)?确认(?:即可)?|待你确认|等你确认|等待(?:你的)?确认|confirm\s+to\s+proceed|reply\s+["']?(?:yes|ok|confirm|proceed)["']?\s+to\b)/i

const CONFIRM_REQUEST_PATTERNS: RegExp[] = [
  STRONG_DIRECT_CONFIRM_PATTERN,
  /(?:如需|如果需要|如果你?需要|如果你?确认|若需|若确认|确认无误后|确认没问题后|没问题的话|如无异议|如果没问题)[^。！？?\n]{0,75}(?:直接确认|确认即可|告诉我(?:即可)?|回复我|我(?:现在|立即|马上|直接|就|再)?(?:可以|来|帮你|为你|开始|继续)?(?:提交|推送|部署|发布|执行|继续|实施|修改|修复|应用|合并|删除|切流|上线|推进|处理))/,
  /(?:确认后|你确认后|待确认后|得到确认后)\s*(?:我再?|再|立即|马上|即可|再帮您|再帮你)?\s*(?:执行|继续|开始|提交|推送|发布|部署|合并|修改|修复|处理|删除|实施|推进|切流|上线)/,
  /(?:是否需要|需要我|要不要我|要我现在|可以现在|现在是否|是否现在|是否直接)[^。！？?\n]{0,60}(?:提交|推送|部署|发布|执行|继续|实施|修改|修复|应用|合并|删除|切流|上线|开始|处理|推进)[？?]?$/,
  /请确认(?:是否)?(?:继续|执行|开始|提交|推送|部署|发布|合并|修改|修复|删除|切流|上线|推进|按(?:此|上述|该)?方案)/,
  /确认(?:要|开始|继续|执行|提交|推送|部署|发布|删除|合并|切流)吗[？?]?$/,
  /\b(?:let me know if you(?:'d| would) like me to|would you like me to|shall i|should i|want me to)\s+(?:proceed|continue|go ahead|commit|push|deploy|apply|run|execute|merge|fix|implement|delete|publish)\b/i,
  /\b(?:reply|confirm|say\s+["']?(?:yes|ok|confirm|proceed)["']?)\s+(?:to|and i(?:'ll| will))\s+(?:proceed|continue|commit|push|deploy|apply|execute|start|implement)\b/i,
  /\bready to (?:commit|push|deploy|proceed|apply|execute)[^.!?\n]{0,45}\b(?:confirm|go ahead|let me know)\b/i,
]

function stripMarkdownNoise(raw: string): string {
  return raw
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/__([^_]+)__/g, '$1')
    .replace(/^\s*(?:>\s*)+/, '')
    .replace(/^\s*(?:[-*+]|\d+[.)])\s+/, '')
    .replace(/\s+/g, ' ')
    .trim()
}

function truncateExcerpt(sentence: string, maxLen = 88): string {
  if (sentence.length <= maxLen) return sentence
  return `${sentence.slice(0, maxLen - 1).trimEnd()}…`
}

function classifyConfirmation(sentence: string): QuickConfirmSuggestion {
  const excerpt = truncateExcerpt(sentence)
  if (/(?:提交.{0,12}推送|推送.{0,12}提交|\bcommit\b.{0,14}\bpush\b|\bpush\b.{0,14}\bcommit\b)/i.test(sentence)) {
    return {
      kind: 'commit_push',
      buttonLabel: '确认提交并推送',
      replyText: '确认，请提交并推送。',
      excerpt,
      tone: 'primary',
    }
  }
  if (/(?:提交(?:代码|更改|改动|变更|到本地)?|\bcommit\b)/i.test(sentence)) {
    return {
      kind: 'commit',
      buttonLabel: '确认提交',
      replyText: '确认，请提交。',
      excerpt,
      tone: 'primary',
    }
  }
  if (/(?:推送(?:到远端|到\s*origin|代码)?|\bpush\b)/i.test(sentence)) {
    return {
      kind: 'push',
      buttonLabel: '确认推送',
      replyText: '确认，请推送。',
      excerpt,
      tone: 'primary',
    }
  }
  if (/(?:切流|发布|部署|上线|\bdeploy\b|\brelease\b|\bpublish\b)/i.test(sentence)) {
    return {
      kind: 'deploy',
      buttonLabel: '确认发布部署',
      replyText: '确认，请执行发布部署。',
      excerpt,
      tone: 'caution',
    }
  }
  if (/(?:回滚|删除|清理|清空|移除|\brollback\b|\bdelete\b)/i.test(sentence)) {
    return {
      kind: 'destructive',
      buttonLabel: '确认执行',
      replyText: '确认，请按上述方案执行。',
      excerpt,
      tone: 'caution',
    }
  }
  if (/(?:合并|\bmerge\b)/i.test(sentence)) {
    return {
      kind: 'merge',
      buttonLabel: '确认合并',
      replyText: '确认，请执行合并。',
      excerpt,
      tone: 'primary',
    }
  }
  if (/(?:修复|修改|实施|应用|执行|重构|\bapply\b|\bfix\b|\bimplement\b|\bexecute\b)/i.test(sentence)) {
    return {
      kind: 'execute',
      buttonLabel: '确认执行',
      replyText: '确认，请按上述方案执行。',
      excerpt,
      tone: 'primary',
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
  const cleaned = stripMarkdownNoise(block)
  if (!cleaned) return []
  return cleaned
    .split(/(?<=[。！？!?])\s*|\n+/)
    .map((part) => part.trim())
    .filter(Boolean)
}

function matchConfirmationSentence(sentence: string): boolean {
  if (!sentence || sentence.length < 4 || sentence.length > 220) return false
  if (PAST_OR_NO_CONFIRM_PATTERN.test(sentence)) return false
  const hasStrongDirect = STRONG_DIRECT_CONFIRM_PATTERN.test(sentence)
  if (!hasStrongDirect && OPEN_CHOICE_ONLY_PATTERN.test(sentence)) return false
  return CONFIRM_REQUEST_PATTERNS.some((pattern) => pattern.test(sentence))
}

/**
 * Inspects an assistant reply and returns a structured one-click confirmation
 * suggestion when the message explicitly asks the user for a go-ahead / confirmation.
 */
export function detectQuickConfirm(text: string | null | undefined): QuickConfirmSuggestion | null {
  if (!text || !text.trim()) return null

  // Remove fenced code blocks so code examples never trigger confirmation prompts.
  const withoutCode = text.replace(/```[\s\S]*?```/g, '\n')
  const rawBlocks = withoutCode
    .split(/\n{2,}/)
    .map((block) => block.trim())
    .filter(Boolean)

  if (rawBlocks.length === 0) return null

  // Trim trailing reference / guidance appendices (e.g. "Modern Web Guidance")
  // so a confirmation callout immediately before them is still treated as the tail.
  let endIndex = rawBlocks.length
  for (let i = rawBlocks.length - 1; i >= Math.max(0, rawBlocks.length - 4); i -= 1) {
    const firstLine = rawBlocks[i].split('\n')[0]?.trim() || ''
    if (TRAILING_APPENDIX_HEADING.test(firstLine)) {
      endIndex = i
    }
  }
  const effectiveBlocks = endIndex > 0 ? rawBlocks.slice(0, endIndex) : rawBlocks

  // Prioritize blockquotes in the lower half of the reply, then the final 3 prose blocks.
  const lowerStart = Math.max(0, Math.floor(effectiveBlocks.length * 0.45))
  const candidates: string[] = []

  // Scan from bottom up so the most recent actionable confirmation prompt wins.
  for (let i = effectiveBlocks.length - 1; i >= Math.max(0, effectiveBlocks.length - 3); i -= 1) {
    candidates.push(effectiveBlocks[i])
  }
  for (let i = effectiveBlocks.length - 4; i >= lowerStart; i -= 1) {
    if (/^\s*>/.test(effectiveBlocks[i])) {
      candidates.push(effectiveBlocks[i])
    }
  }

  for (const block of candidates) {
    const sentences = splitSentences(block)
    for (let i = sentences.length - 1; i >= 0; i -= 1) {
      const sentence = sentences[i]
      if (matchConfirmationSentence(sentence)) {
        return classifyConfirmation(sentence)
      }
    }
  }

  return null
}
