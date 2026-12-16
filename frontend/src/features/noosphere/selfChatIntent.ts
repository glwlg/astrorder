export type NoosphereChatIntent =
  | { kind: 'remember'; topic: string; hours: number; raw: string }
  | { kind: 'snooze'; query: string; hours: number; raw: string }
  | { kind: 'release'; query: string; raw: string }
  | { kind: 'artifact'; query: string; raw: string }

// Deterministic reminder expressions ("周一 10 点提醒我...") must stay on the
// deterministic schedule path and never be absorbed by probabilistic Mindstream topics.
const DETERMINISTIC_REMINDER_RE = /(?:^|[\s，,])(?:今天|明天|后天|周[一二三四五六日天]|星期[一二三四五六日天]|每月|每天|\d{1,2}\s*[点时:：]).*提醒我|提醒我(?:去|开|做|买|发|打)/

const TIME_HINTS: Array<[RegExp, number]> = [
  [/(?:1|一)\s*小时后|一会儿|待会儿/, 1],
  [/(?:3|三)\s*小时后/, 3],
  [/明天/, 24],
  [/后天/, 48],
  [/(?:3|三)\s*天后/, 72],
  [/下周|一周后|(?:7|七)\s*天后/, 168],
]

function extractHours(text: string, fallback = 24): { hours: number; cleaned: string } {
  for (const [re, hours] of TIME_HINTS) {
    if (re.test(text)) {
      const cleaned = text.replace(re, ' ').replace(/\s+/g, ' ').trim()
      return { hours, cleaned }
    }
  }
  return { hours: fallback, cleaned: text }
}

function cleanPhrase(text: string): string {
  return text
    .replace(/^[：:，,、\s"「『《]+/, '')
    .replace(/[。！!？?，,；;\s"」』》]+$/, '')
    .trim()
}

export function parseNoosphereChatIntent(rawInput: string): NoosphereChatIntent | null {
  const raw = rawInput.trim()
  if (!raw || raw.length > 180 || raw.includes('\n')) return null
  if (DETERMINISTIC_REMINDER_RE.test(raw)) return null

  // 1. Artifact / prototype lookup ("上次那个原型怎么样了", "看看书房的报价试算")
  const artifactPrefix = raw.match(
    /^(?:上次那个|最近那个|看看书房(?:里)?(?:的)?|书房(?:里)?(?:的)?)(.*?)(?:原型|试算|实验|研究成果|成果|研究笔记|笔记)(?:怎么样了|好了吗|在哪|看看|给我看下)?[？?。！!]*$/,
  )
  if (artifactPrefix) {
    return { kind: 'artifact', query: cleanPhrase(artifactPrefix[1] || ''), raw }
  }
  if (/^(?:查一下|看看|打开)(?:我的)?书房(?:成果|笔记|原型)?[？?。！!]*$/.test(raw)) {
    return { kind: 'artifact', query: '', raw }
  }

  // 2. Remember ("帮我惦记着...", "惦记一下...", "记着关注...")
  const rememberMatch =
    raw.match(/^(?:请|你)?帮我惦记(?:着|一下|下)?[：:，,\s]*(.+)$/) ||
    raw.match(/^(?:请|你)?记着关注(?:一下|下)?[：:，,\s]*(.+)$/) ||
    raw.match(/^惦记(?:着|一下|下)?[：:，,\s]+(.+)$/)
  if (rememberMatch) {
    const body = cleanPhrase(rememberMatch[1])
    if (!body) return null
    const { hours, cleaned } = extractHours(body, 24)
    const topic = cleanPhrase(cleaned || body)
    if (!topic || topic.length > 120) return null
    return { kind: 'remember', topic, hours, raw }
  }

  // 3. Release ("不用再惦记...", "...别再提了", "放下话题...")
  // Note: "忘掉" is intentionally excluded — deletion requires explicit scope confirmation.
  const releaseMatch =
    raw.match(/^(?:不用再惦记|别再惦记|不再惦记|别再提|放下话题)[：:，,\s]*(.+)$/) ||
    raw.match(/^放下[：:，,\s]+(.+)$/) ||
    raw.match(/^(?:关于)?(.+?)(?:不用再惦记了?|别再惦记了?|不再惦记了?|别再提了?|放下这个话题)[。！!？?]*$/)
  if (releaseMatch) {
    const query = cleanPhrase(releaseMatch[1]).replace(/了+$/, '').trim()
    if (query && !/^(?:这个|那个|它|这件事|这事)$/.test(query)) {
      return { kind: 'release', query, raw }
    }
  }

  // 4. Snooze ("暂时放放...", "...先放放", "稍后再想...")
  const snoozeMatch =
    raw.match(/^(?:暂时放放|先放放|稍后再想|改天再看|先?搁置(?:一天)?)[：:，,\s]+(.+)$/) ||
    raw.match(/^(?:关于)?(.+?)(?:先)?(?:暂时放放|先放放|稍后再想|改天再看|先搁置(?:一天)?)[。！!？?]*$/)
  if (snoozeMatch) {
    const body = cleanPhrase(snoozeMatch[1])
    if (body && !/^(?:这个|那个|它|这件事|这事)$/.test(body)) {
      const { hours, cleaned } = extractHours(body, 24)
      const query = cleanPhrase(cleaned || body)
      if (query) return { kind: 'snooze', query, hours, raw }
    }
  }

  return null
}

function norm(value: string): string {
  return value.trim().toLowerCase().replace(/\s+/g, '')
}

export function matchSelfTopics<T extends { title: string; realm_id?: string }>(topics: T[], query: string, realmId: string): T[] {
  const scoped = realmId ? topics.filter((t) => t.realm_id === realmId) : topics
  const needle = norm(query)
  if (!needle) return []
  const exact = scoped.filter((t) => norm(t.title) === needle)
  if (exact.length > 0) return exact
  return scoped.filter((t) => {
    const hay = norm(t.title)
    return hay.includes(needle) || needle.includes(hay)
  })
}

export function matchStudyBooks<T extends { title: string }>(books: T[], query: string): T[] {
  const needle = norm(query)
  if (!needle) return books
  const exact = books.filter((b) => norm(b.title) === needle)
  if (exact.length > 0) return exact
  return books.filter((b) => {
    const hay = norm(b.title)
    return hay.includes(needle) || needle.includes(hay)
  })
}
