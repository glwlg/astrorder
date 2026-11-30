export const DEFAULT_CRON_TIMEZONE = 'Asia/Shanghai'

export const COMMON_CRON_TIMEZONES = [
  'Asia/Shanghai',
  'UTC',
  'Asia/Hong_Kong',
  'Asia/Tokyo',
  'Asia/Singapore',
  'America/New_York',
  'Europe/London',
] as const

export const CRON_MACROS: Record<string, string> = {
  '@hourly': '0 * * * *',
  '@daily': '0 0 * * *',
  '@midnight': '0 0 * * *',
  '@weekly': '0 0 * * 0',
  '@monthly': '0 0 1 * *',
  '@yearly': '0 0 1 1 *',
  '@annually': '0 0 1 1 *',
}

export interface CronPreset {
  id: string
  label: string
  expr: string
  description: string
}

export const CRON_PRESETS: readonly CronPreset[] = [
  { id: 'weekday-morning', label: '每个工作日早盘 09:40', expr: '40 9 * * 1-5', description: '周一至周五 09:40' },
  { id: 'daily-post-close', label: '每日盘后 17:00', expr: '0 17 * * *', description: '每天 17:00' },
  { id: 'weekday-post-close', label: '工作日盘后 17:00', expr: '0 17 * * 1-5', description: '周一至周五 17:00' },
  { id: 'every-30m', label: '每 30 分钟', expr: '*/30 * * * *', description: '每 30 分钟一次' },
  { id: 'hourly', label: '每小时整点', expr: '0 * * * *', description: '每小时 00 分' },
  { id: 'weekly-mon', label: '每周一 09:00', expr: '0 9 * * 1', description: '每周一 09:00' },
  { id: 'monthly-1st', label: '每月 1 日 09:00', expr: '0 9 1 * *', description: '每月 1 日 09:00' },
] as const

export interface ParsedCron {
  raw: string
  normalized: string
  macro?: string
  fields: [string, string, string, string, string]
  minutes: number[]
  hours: number[]
  doms: number[]
  months: number[]
  dows: number[]
  domRestricted: boolean
  dowRestricted: boolean
}

export type CronParseResult =
  | { ok: true; parsed: ParsedCron }
  | { ok: false; error: string }

export interface CronTriggerPreview {
  date: Date
  iso: string
  formatted: string
  weekdayLabel: string
}

export type CronNextRunsResult =
  | { ok: true; timezone: string; runs: CronTriggerPreview[] }
  | { ok: false; error: string }

const MONTH_NAMES: Record<string, number> = {
  JAN: 1,
  FEB: 2,
  MAR: 3,
  APR: 4,
  MAY: 5,
  JUN: 6,
  JUL: 7,
  AUG: 8,
  SEP: 9,
  OCT: 10,
  NOV: 11,
  DEC: 12,
}

const DOW_NAMES: Record<string, number> = {
  SUN: 0,
  MON: 1,
  TUE: 2,
  WED: 3,
  THU: 4,
  FRI: 5,
  SAT: 6,
}

const WEEKDAY_ZH = ['周日', '周一', '周二', '周三', '周四', '周五', '周六'] as const

const SHORT_WEEKDAY_TO_INDEX: Record<string, number> = {
  Sun: 0,
  Mon: 1,
  Tue: 2,
  Wed: 3,
  Thu: 4,
  Fri: 5,
  Sat: 6,
}

function pad2(n: number): string {
  return String(n).padStart(2, '0')
}

function parseAtom(
  raw: string,
  minVal: number,
  maxVal: number,
  names?: Record<string, number>,
): { ok: true; value: number } | { ok: false; error: string } {
  const token = raw.trim().toUpperCase()
  if (!token) {
    return { ok: false, error: '字段存在空值' }
  }
  if (names && Object.prototype.hasOwnProperty.call(names, token)) {
    return { ok: true, value: names[token] }
  }
  if (!/^\d+$/.test(token)) {
    return { ok: false, error: `无法识别的值 "${raw}"` }
  }
  const value = Number(token)
  if (!Number.isInteger(value) || value < minVal || value > maxVal) {
    return { ok: false, error: `数值 ${raw} 超出范围 [${minVal}..${maxVal}]` }
  }
  return { ok: true, value }
}

function parseField(
  field: string,
  fieldLabel: string,
  minVal: number,
  maxVal: number,
  names?: Record<string, number>,
  isDow = false,
): { ok: true; values: number[]; isWildcard: boolean } | { ok: false; error: string } {
  const trimmed = field.trim()
  if (!trimmed) {
    return { ok: false, error: `${fieldLabel}字段为空` }
  }
  const isWildcard = trimmed === '*'
  const valueSet = new Set<number>()

  for (const rawPart of trimmed.split(',')) {
    const part = rawPart.trim()
    if (!part) {
      return { ok: false, error: `${fieldLabel}字段存在空的列表项` }
    }

    let step = 1
    let rangePart = part
    const hasSlash = part.includes('/')
    if (hasSlash) {
      const pieces = part.split('/')
      if (pieces.length !== 2 || !pieces[1].trim() || !/^\d+$/.test(pieces[1].trim())) {
        return { ok: false, error: `${fieldLabel}步长语法无效："${part}"` }
      }
      step = Number(pieces[1].trim())
      if (!Number.isInteger(step) || step <= 0) {
        return { ok: false, error: `${fieldLabel}步长必须为正整数："${pieces[1]}"` }
      }
      rangePart = pieces[0].trim()
    }

    let start: number
    let end: number

    if (rangePart === '*') {
      start = minVal
      end = isDow ? 6 : maxVal
    } else if (rangePart.includes('-')) {
      const bounds = rangePart.split('-')
      if (bounds.length !== 2) {
        return { ok: false, error: `${fieldLabel}范围语法无效："${rangePart}"` }
      }
      const startRes = parseAtom(bounds[0], minVal, maxVal, names)
      if (!startRes.ok) {
        return { ok: false, error: `${fieldLabel}${startRes.error}` }
      }
      const endRes = parseAtom(bounds[1], minVal, maxVal, names)
      if (!endRes.ok) {
        return { ok: false, error: `${fieldLabel}${endRes.error}` }
      }
      if (startRes.value > endRes.value) {
        return { ok: false, error: `${fieldLabel}范围起始值 ${startRes.value} 大于结束值 ${endRes.value}` }
      }
      start = startRes.value
      end = endRes.value
    } else {
      const atomRes = parseAtom(rangePart, minVal, maxVal, names)
      if (!atomRes.ok) {
        return { ok: false, error: `${fieldLabel}${atomRes.error}` }
      }
      start = atomRes.value
      end = hasSlash ? (isDow ? 6 : maxVal) : atomRes.value
    }

    for (let v = start; v <= end; v += step) {
      valueSet.add(isDow && v === 7 ? 0 : v)
    }
  }

  if (valueSet.size === 0) {
    return { ok: false, error: `${fieldLabel}未匹配任何有效时间` }
  }

  const values = Array.from(valueSet).sort((a, b) => a - b)
  return { ok: true, values, isWildcard }
}

/**
 * Parses and validates a 5-field Cron expression (`min hour dom month dow`)
 * or standard Cron macro (`@hourly`, `@daily`, `@weekly`, `@monthly`, `@yearly`).
 */
export function parseCron(raw: string): CronParseResult {
  const trimmed = (raw || '').trim()
  if (!trimmed) {
    return { ok: false, error: '请输入 Cron 表达式' }
  }

  let macro: string | undefined
  let working = trimmed
  const lower = trimmed.toLowerCase()
  if (lower.startsWith('@')) {
    const expanded = CRON_MACROS[lower]
    if (!expanded) {
      return {
        ok: false,
        error: `不支持的宏 "${trimmed}"，可用：@hourly、@daily、@weekly、@monthly、@yearly`,
      }
    }
    macro = lower
    working = expanded
  }

  const parts = working.split(/\s+/)
  if (parts.length !== 5) {
    return {
      ok: false,
      error: `Cron 表达式必须包含 5 段（分 时 日 月 周），当前为 ${parts.length} 段`,
    }
  }

  const [minField, hourField, domField, monField, dowField] = parts as [
    string,
    string,
    string,
    string,
    string,
  ]

  const minRes = parseField(minField, '分钟', 0, 59)
  if (!minRes.ok) return minRes

  const hourRes = parseField(hourField, '小时', 0, 23)
  if (!hourRes.ok) return hourRes

  const domRes = parseField(domField, '日期', 1, 31)
  if (!domRes.ok) return domRes

  const monRes = parseField(monField, '月份', 1, 12, MONTH_NAMES)
  if (!monRes.ok) return monRes

  const dowRes = parseField(dowField, '星期', 0, 7, DOW_NAMES, true)
  if (!dowRes.ok) return dowRes

  return {
    ok: true,
    parsed: {
      raw: trimmed,
      normalized: `${minField} ${hourField} ${domField} ${monField} ${dowField}`,
      macro,
      fields: [minField, hourField, domField, monField, dowField],
      minutes: minRes.values,
      hours: hourRes.values,
      doms: domRes.values,
      months: monRes.values,
      dows: dowRes.values,
      domRestricted: !domRes.isWildcard,
      dowRestricted: !dowRes.isWildcard,
    },
  }
}

export function isValidCron(raw: string): boolean {
  return parseCron(raw).ok
}

function detectStep(field: string): number | null {
  const m = field.trim().match(/^\*\/(\d+)$/)
  if (!m) return null
  const step = Number(m[1])
  return Number.isInteger(step) && step > 0 ? step : null
}

function detectSimpleRange(field: string): { start: number; end: number } | null {
  const m = field.trim().match(/^(\d+)-(\d+)$/)
  if (!m) return null
  return { start: Number(m[1]), end: Number(m[2]) }
}

function formatDowListZh(dows: number[]): string {
  const sorted = [...dows].sort((a, b) => a - b)
  if (sorted.length === 7) return '每天'
  if (sorted.length === 5 && sorted.join(',') === '1,2,3,4,5') return '每个工作日'
  if (sorted.length === 2 && sorted[0] === 0 && sorted[1] === 6) return '每周末'
  // Order Mon..Sat, Sun for natural Chinese reading when mixed (or Sun if alone)
  const displayOrder = sorted.length === 1
    ? sorted
    : [...sorted.filter((d) => d !== 0), ...(sorted.includes(0) ? [0] : [])]
  return `每${displayOrder.map((d) => WEEKDAY_ZH[d]).join('、')}`
}

function formatDayClauseZh(parsed: ParsedCron): string {
  const [, , domField, , dowField] = parsed.fields
  const allMonths = parsed.months.length === 12
  const monthPrefix = allMonths
    ? ''
    : parsed.months.length === 1
      ? `每年 ${parsed.months[0]} 月`
      : `每年 ${parsed.months.join('、')} 月`

  const domStep = detectStep(domField)
  const domDesc = parsed.domRestricted
    ? domStep
      ? `每 ${domStep} 天`
      : `${parsed.doms.join('、')} 日`
    : ''

  const dowDesc = parsed.dowRestricted ? formatDowListZh(parsed.dows) : ''

  if (parsed.domRestricted && parsed.dowRestricted) {
    const domPart = domStep ? domDesc : `每月 ${domDesc}`
    const combined = `${domPart}或${dowDesc}`
    return monthPrefix ? `${monthPrefix}（${combined}）` : combined
  }

  if (parsed.domRestricted) {
    if (monthPrefix) {
      return domStep ? `${monthPrefix}${domDesc}` : `${monthPrefix} ${domDesc}`
    }
    return domStep ? domDesc : `每月 ${domDesc}`
  }

  if (parsed.dowRestricted) {
    if (dowField === '*') return monthPrefix ? `${monthPrefix}每天` : '每天'
    return monthPrefix ? `${monthPrefix}${dowDesc}` : dowDesc
  }

  return monthPrefix ? `${monthPrefix}每天` : '每天'
}

function formatTimeClauseZh(parsed: ParsedCron): { text: string; standalone: boolean } {
  const [minField, hourField] = parsed.fields
  const minStep = detectStep(minField)
  const hourStep = detectStep(hourField)
  const hourRange = detectSimpleRange(hourField)
  const isEveryDay =
    parsed.months.length === 12 && !parsed.domRestricted && !parsed.dowRestricted

  // Every minute
  if (minField === '*' && hourField === '*') {
    return { text: '每分钟一次', standalone: isEveryDay }
  }

  // Every N minutes across all hours
  if (minStep && hourField === '*') {
    return { text: `每 ${minStep} 分钟一次`, standalone: isEveryDay }
  }

  // Specific minute every hour
  if (hourField === '*' && parsed.minutes.length === 1) {
    const mm = pad2(parsed.minutes[0])
    if (parsed.minutes[0] === 0) {
      return { text: '每小时整点（00 分）', standalone: isEveryDay }
    }
    return { text: `每小时第 ${mm} 分`, standalone: isEveryDay }
  }

  // Every N hours
  if (hourStep) {
    if (parsed.minutes.length === 1) {
      const mm = pad2(parsed.minutes[0])
      const text = parsed.minutes[0] === 0 ? `每 ${hourStep} 小时整点` : `每 ${hourStep} 小时的第 ${mm} 分`
      return { text, standalone: isEveryDay }
    }
    if (minStep) {
      return { text: `每 ${hourStep} 小时内每 ${minStep} 分钟`, standalone: isEveryDay }
    }
    return {
      text: `每 ${hourStep} 小时的 ${parsed.minutes.map(pad2).join('、')} 分`,
      standalone: isEveryDay,
    }
  }

  // Specific hours & minutes (e.g. 40 9, or 30 9,15)
  if (parsed.hours.length <= 4 && parsed.minutes.length === 1) {
    const mm = pad2(parsed.minutes[0])
    const times = parsed.hours.map((h) => `${pad2(h)}:${mm}`).join('、')
    return { text: times, standalone: false }
  }

  // Single hour with multiple minutes
  if (parsed.hours.length === 1 && parsed.minutes.length <= 6 && !minStep) {
    const hh = pad2(parsed.hours[0])
    const times = parsed.minutes.map((m) => `${hh}:${pad2(m)}`).join('、')
    return { text: times, standalone: false }
  }

  // Hour range with minute step (e.g. */15 9-17 * * 1-5)
  if (hourRange && minStep) {
    return {
      text: `${pad2(hourRange.start)}:00-${pad2(hourRange.end)}:59 每 ${minStep} 分钟`,
      standalone: false,
    }
  }

  if (hourRange && minField === '*') {
    return {
      text: `${pad2(hourRange.start)}:00-${pad2(hourRange.end)}:59 每分钟`,
      standalone: false,
    }
  }

  if (hourRange && parsed.minutes.length === 1) {
    return {
      text: `${pad2(hourRange.start)}:00-${pad2(hourRange.end)}:59 每小时第 ${pad2(parsed.minutes[0])} 分`,
      standalone: false,
    }
  }

  const hourDesc =
    hourField === '*'
      ? '每小时'
      : hourRange
        ? `${pad2(hourRange.start)}-${pad2(hourRange.end)} 点`
        : `${parsed.hours.map(pad2).join('、')} 点`

  const minDesc =
    minField === '*'
      ? '每分钟'
      : minStep
        ? `每 ${minStep} 分钟`
        : `第 ${parsed.minutes.map(pad2).join('、')} 分`

  return { text: `${hourDesc} ${minDesc}`, standalone: false }
}

/**
 * Generates a clear Chinese natural-language explanation for a 5-field Cron expression.
 */
export function describeCronZh(rawOrParsed: string | ParsedCron): string {
  const parsed = typeof rawOrParsed === 'string' ? parseCron(rawOrParsed) : { ok: true as const, parsed: rawOrParsed }
  if (!parsed.ok) {
    return parsed.error
  }
  const p = parsed.parsed
  const timeInfo = formatTimeClauseZh(p)
  if (timeInfo.standalone) {
    return timeInfo.text
  }
  const dayClause = formatDayClauseZh(p)
  return `${dayClause} ${timeInfo.text}`
}

export function isValidTimezone(tz: string): boolean {
  const trimmed = (tz || '').trim()
  if (!trimmed) return false
  try {
    new Intl.DateTimeFormat('en-US', { timeZone: trimmed })
    return true
  } catch {
    return false
  }
}

export function resolveCronTimezone(tz?: string): string {
  const trimmed = (tz || '').trim()
  if (!trimmed) return DEFAULT_CRON_TIMEZONE
  if (trimmed.toLowerCase() === 'local') {
    try {
      const localTz = Intl.DateTimeFormat().resolvedOptions().timeZone
      if (localTz && isValidTimezone(localTz)) return localTz
    } catch {
      // fall through
    }
    return DEFAULT_CRON_TIMEZONE
  }
  return trimmed
}

const dtfCache = new Map<string, Intl.DateTimeFormat>()

function getZonedFormatter(timeZone: string): Intl.DateTimeFormat {
  let cached = dtfCache.get(timeZone)
  if (!cached) {
    cached = new Intl.DateTimeFormat('en-US', {
      timeZone,
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      weekday: 'short',
      hourCycle: 'h23',
    })
    dtfCache.set(timeZone, cached)
  }
  return cached
}

interface ZonedParts {
  year: number
  month: number
  day: number
  hour: number
  minute: number
  dow: number
}

function getZonedParts(date: Date, dtf: Intl.DateTimeFormat): ZonedParts {
  const parts = dtf.formatToParts(date)
  let year = 0
  let month = 1
  let day = 1
  let hour = 0
  let minute = 0
  let dow = 0
  for (const part of parts) {
    switch (part.type) {
      case 'year':
        year = Number(part.value)
        break
      case 'month':
        month = Number(part.value)
        break
      case 'day':
        day = Number(part.value)
        break
      case 'hour':
        hour = Number(part.value)
        if (hour === 24) hour = 0
        break
      case 'minute':
        minute = Number(part.value)
        break
      case 'weekday':
        dow = SHORT_WEEKDAY_TO_INDEX[part.value] ?? 0
        break
    }
  }
  return { year, month, day, hour, minute, dow }
}

function daysInMonth(year: number, month: number): number {
  return new Date(Date.UTC(year, month, 0)).getUTCDate()
}

function findNextAtOrAfter(sorted: number[], target: number): number | null {
  for (let i = 0; i < sorted.length; i++) {
    if (sorted[i] >= target) return sorted[i]
  }
  return null
}

function matchesDay(parsed: ParsedCron, day: number, dow: number): boolean {
  const domHit = parsed.doms.includes(day)
  const dowHit = parsed.dows.includes(dow)
  if (parsed.domRestricted && parsed.dowRestricted) {
    return domHit || dowHit
  }
  return domHit && dowHit
}

export function formatZonedTrigger(date: Date, timeZone: string): { formatted: string; weekdayLabel: string } {
  const dtf = getZonedFormatter(timeZone)
  const p = getZonedParts(date, dtf)
  const weekdayLabel = WEEKDAY_ZH[p.dow] ?? ''
  return {
    formatted: `${p.year}-${pad2(p.month)}-${pad2(p.day)} ${pad2(p.hour)}:${pad2(p.minute)} (${weekdayLabel})`,
    weekdayLabel,
  }
}

const MINUTE_MS = 60_000
const DST_SAFETY_MARGIN_MS = 2 * 60 * MINUTE_MS

/**
 * Computes the next `count` (default 5) trigger timestamps strictly after `after`
 * in the selected IANA timezone (default `Asia/Shanghai`).
 *
 * Advances monotonically in UTC epoch minutes (mirroring Go's time.Time progression)
 * with DST-safe coarse skips (>= 2h safety margin) so fall-back repeated hours emit
 * every matching UTC instant in chronological order and spring-forward gaps are skipped.
 */
export function getNextCronRuns(
  rawOrParsed: string | ParsedCron,
  options?: { count?: number; timezone?: string; after?: Date },
): CronNextRunsResult {
  const parseRes =
    typeof rawOrParsed === 'string'
      ? parseCron(rawOrParsed)
      : { ok: true as const, parsed: rawOrParsed }
  if (!parseRes.ok) {
    return { ok: false, error: parseRes.error }
  }
  const parsed = parseRes.parsed
  const timezone = resolveCronTimezone(options?.timezone)
  if (!isValidTimezone(timezone)) {
    return { ok: false, error: `无效的 IANA 时区："${timezone}"` }
  }
  const count = Math.max(1, Math.min(20, options?.count ?? 5))
  const after = options?.after ?? new Date()
  const afterMs = after.getTime()
  const dtf = getZonedFormatter(timezone)

  // Start at the next whole UTC minute strictly after `after`.
  let tMs = Math.floor(afterMs / MINUTE_MS) * MINUTE_MS + MINUTE_MS
  const initial = getZonedParts(new Date(tMs), dtf)
  const maxYear = initial.year + 4

  const runs: CronTriggerPreview[] = []
  let guard = 0
  const maxIterations = 250_000

  const advanceTowardWall = (wallNow: number, wallTarget: number) => {
    const wallDiff = wallTarget - wallNow
    if (wallDiff > DST_SAFETY_MARGIN_MS) {
      const safeJump = Math.floor((wallDiff - DST_SAFETY_MARGIN_MS) / MINUTE_MS) * MINUTE_MS
      tMs += Math.max(MINUTE_MS, safeJump)
    } else {
      tMs += MINUTE_MS
    }
  }

  while (runs.length < count && guard < maxIterations) {
    guard += 1
    const p = getZonedParts(new Date(tMs), dtf)
    if (p.year > maxYear) break

    const wallNow = Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute)

    // 1. Month check
    if (!parsed.months.includes(p.month)) {
      const nextMonth = findNextAtOrAfter(parsed.months, p.month + 1)
      const targetYear = nextMonth === null ? p.year + 1 : p.year
      const targetMonth = nextMonth === null ? parsed.months[0] : nextMonth
      advanceTowardWall(wallNow, Date.UTC(targetYear, targetMonth - 1, 1, 0, 0))
      continue
    }

    // 2. Day (DOM / DOW) check
    if (!matchesDay(parsed, p.day, p.dow)) {
      const maxDay = daysInMonth(p.year, p.month)
      let nextDay = p.day + 1
      while (nextDay <= maxDay) {
        const candidateDow = new Date(Date.UTC(p.year, p.month - 1, nextDay)).getUTCDay()
        if (matchesDay(parsed, nextDay, candidateDow)) break
        nextDay += 1
      }
      advanceTowardWall(wallNow, Date.UTC(p.year, p.month - 1, nextDay, 0, 0))
      continue
    }

    // 3. Hour check
    if (!parsed.hours.includes(p.hour)) {
      const nextHour = findNextAtOrAfter(parsed.hours, p.hour + 1)
      const wallTarget =
        nextHour !== null
          ? Date.UTC(p.year, p.month - 1, p.day, nextHour, 0)
          : Date.UTC(p.year, p.month - 1, p.day + 1, parsed.hours[0], 0)
      advanceTowardWall(wallNow, wallTarget)
      continue
    }

    // 4. Minute check (step 1 UTC minute at a time inside matching hours so
    // even 30-min DST fall-backs never overshoot a repeated minute).
    if (!parsed.minutes.includes(p.minute)) {
      tMs += MINUTE_MS
      continue
    }

    const utcDate = new Date(tMs)
    const { formatted, weekdayLabel } = formatZonedTrigger(utcDate, timezone)
    runs.push({
      date: utcDate,
      iso: utcDate.toISOString(),
      formatted,
      weekdayLabel,
    })
    tMs += MINUTE_MS
  }

  if (runs.length === 0) {
    return { ok: false, error: '该 Cron 表达式在未来 4 年内没有匹配的触发时间' }
  }

  return { ok: true, timezone, runs }
}
