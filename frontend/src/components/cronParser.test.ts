import { describe, expect, it } from 'vitest'
import {
  CRON_PRESETS,
  DEFAULT_CRON_TIMEZONE,
  describeCronZh,
  getNextCronRuns,
  isValidCron,
  parseCron,
} from './cronParser'

describe('cronParser', () => {
  it('parses wildcards, steps, ranges, lists, weekday/month names, and macros', () => {
    const weekday = parseCron('40 9 * * mon-fri')
    expect(weekday.ok).toBe(true)
    if (weekday.ok) {
      expect(weekday.parsed.minutes).toEqual([40])
      expect(weekday.parsed.hours).toEqual([9])
      expect(weekday.parsed.dows).toEqual([1, 2, 3, 4, 5])
      expect(weekday.parsed.domRestricted).toBe(false)
      expect(weekday.parsed.dowRestricted).toBe(true)
    }

    const stepList = parseCron('*/15 9-17 * jan,jul 1,3,5,7')
    expect(stepList.ok).toBe(true)
    if (stepList.ok) {
      expect(stepList.parsed.minutes).toEqual([0, 15, 30, 45])
      expect(stepList.parsed.hours).toEqual([9, 10, 11, 12, 13, 14, 15, 16, 17])
      expect(stepList.parsed.months).toEqual([1, 7])
      // 7 normalizes to 0 (Sunday)
      expect(stepList.parsed.dows).toEqual([0, 1, 3, 5])
    }

    for (const [macro, expectedNorm] of [
      ['@hourly', '0 * * * *'],
      ['@daily', '0 0 * * *'],
      ['@weekly', '0 0 * * 0'],
      ['@monthly', '0 0 1 * *'],
    ] as const) {
      const res = parseCron(macro)
      expect(res.ok).toBe(true)
      if (res.ok) {
        expect(res.parsed.macro).toBe(macro)
        expect(res.parsed.normalized).toBe(expectedNorm)
      }
    }
  })

  it('rejects malformed or out-of-range cron expressions with Chinese error messages', () => {
    expect(isValidCron('')).toBe(false)
    expect(isValidCron('0 9 * *')).toBe(false)
    expect(isValidCron('0 9 * * * *')).toBe(false)
    expect(isValidCron('60 9 * * *')).toBe(false)
    expect(isValidCron('0 24 * * *')).toBe(false)
    expect(isValidCron('0 9 32 * *')).toBe(false)
    expect(isValidCron('0 9 * 13 *')).toBe(false)
    expect(isValidCron('0 9 * * 8')).toBe(false)
    expect(isValidCron('*/0 * * * *')).toBe(false)
    expect(isValidCron('0 17-9 * * *')).toBe(false)
    expect(isValidCron('@every5m')).toBe(false)

    const bad = parseCron('0 25 * * *')
    expect(bad.ok).toBe(false)
    if (!bad.ok) {
      expect(bad.error).toContain('小时')
    }
  })

  it('generates clear Chinese natural-language explanations', () => {
    expect(describeCronZh('40 9 * * 1-5')).toBe('每个工作日 09:40')
    expect(describeCronZh('40 9 * * mon-fri')).toBe('每个工作日 09:40')
    expect(describeCronZh('0 17 * * *')).toBe('每天 17:00')
    expect(describeCronZh('*/30 * * * *')).toBe('每 30 分钟一次')
    expect(describeCronZh('* * * * *')).toBe('每分钟一次')
    expect(describeCronZh('@hourly')).toBe('每小时整点（00 分）')
    expect(describeCronZh('@daily')).toBe('每天 00:00')
    expect(describeCronZh('@weekly')).toBe('每周日 00:00')
    expect(describeCronZh('@monthly')).toBe('每月 1 日 00:00')
    expect(describeCronZh('0 9 * * 1')).toBe('每周一 09:00')
    expect(describeCronZh('0 9 * * 0,6')).toBe('每周末 09:00')
    expect(describeCronZh('0 9 * * 1,3,5')).toBe('每周一、周三、周五 09:00')
    expect(describeCronZh('*/15 9-17 * * 1-5')).toBe('每个工作日 09:00-17:59 每 15 分钟')
    expect(describeCronZh('30 9,15 * * 1-5')).toBe('每个工作日 09:30、15:30')
    expect(describeCronZh('0 9 1,15 * *')).toBe('每月 1、15 日 09:00')
  })

  it('computes the next 5 trigger timestamps accurately in Asia/Shanghai and UTC', () => {
    // 2026-11-30 is Monday. 01:00:00Z == 09:00 Asia/Shanghai.
    const after = new Date('2026-11-30T01:00:00Z')
    const shanghai = getNextCronRuns('40 9 * * 1-5', {
      count: 5,
      timezone: DEFAULT_CRON_TIMEZONE,
      after,
    })
    expect(shanghai.ok).toBe(true)
    if (shanghai.ok) {
      expect(shanghai.timezone).toBe('Asia/Shanghai')
      expect(shanghai.runs).toHaveLength(5)
      expect(shanghai.runs.map((r) => r.formatted)).toEqual([
        '2026-11-30 09:40 (周一)',
        '2026-12-01 09:40 (周二)',
        '2026-12-02 09:40 (周三)',
        '2026-12-03 09:40 (周四)',
        '2026-12-04 09:40 (周五)',
      ])
      // 09:40 CST == 01:40 UTC
      expect(shanghai.runs[0].iso).toBe('2026-11-30T01:40:00.000Z')
    }

    // Friday after 09:40 CST skips Sat & Sun to Monday
    const friAfter = new Date('2026-12-04T01:40:00Z') // 2026-12-04 09:40 CST
    const skipWeekend = getNextCronRuns('40 9 * * 1-5', {
      count: 5,
      timezone: 'Asia/Shanghai',
      after: friAfter,
    })
    expect(skipWeekend.ok).toBe(true)
    if (skipWeekend.ok) {
      expect(skipWeekend.runs[0].formatted).toBe('2026-12-07 09:40 (周一)')
    }

    // UTC every 30 min
    const utc30 = getNextCronRuns('*/30 * * * *', {
      count: 5,
      timezone: 'UTC',
      after: new Date('2026-11-30T10:05:00Z'),
    })
    expect(utc30.ok).toBe(true)
    if (utc30.ok) {
      expect(utc30.runs.map((r) => r.iso)).toEqual([
        '2026-11-30T10:30:00.000Z',
        '2026-11-30T11:00:00.000Z',
        '2026-11-30T11:30:00.000Z',
        '2026-11-30T12:00:00.000Z',
        '2026-11-30T12:30:00.000Z',
      ])
    }
  })

  it('validates all built-in presets and rejects invalid IANA timezones', () => {
    for (const preset of CRON_PRESETS) {
      expect(isValidCron(preset.expr)).toBe(true)
      const preview = getNextCronRuns(preset.expr, { count: 5, timezone: 'Asia/Shanghai' })
      expect(preview.ok).toBe(true)
      if (preview.ok) {
        expect(preview.runs).toHaveLength(5)
      }
    }

    const badTz = getNextCronRuns('0 9 * * *', { timezone: 'Invalid/Zone' })
    expect(badTz.ok).toBe(false)
  })

  it('handles DST fall-back repeated hours (negative & non-negative UTC offsets) and spring-forward gaps accurately', () => {
    // 1. America/New_York fall-back: 2026-11-01 01:30 EDT (05:30Z) -> repeated 01:00/01:30 EST (06:00Z/06:30Z)
    const nyRepeat = getNextCronRuns('*/30 * * * *', {
      count: 4,
      timezone: 'America/New_York',
      after: new Date('2026-11-01T05:30:00Z'),
    })
    expect(nyRepeat.ok).toBe(true)
    if (nyRepeat.ok) {
      expect(nyRepeat.runs.map((r) => r.iso)).toEqual([
        '2026-11-01T06:00:00.000Z', // 01:00 EST
        '2026-11-01T06:30:00.000Z', // 01:30 EST
        '2026-11-01T07:00:00.000Z', // 02:00 EST
        '2026-11-01T07:30:00.000Z', // 02:30 EST
      ])
    }

    // 2. America/New_York inside second (EST) repeated hour: after 01:15 EST (06:15Z) -> 01:30 EST (06:30Z)
    const nySecondPass = getNextCronRuns('30 1 * * *', {
      count: 2,
      timezone: 'America/New_York',
      after: new Date('2026-11-01T06:15:00Z'),
    })
    expect(nySecondPass.ok).toBe(true)
    if (nySecondPass.ok) {
      expect(nySecondPass.runs.map((r) => r.iso)).toEqual([
        '2026-11-01T06:30:00.000Z', // 2026-11-01 01:30 EST
        '2026-11-02T06:30:00.000Z', // 2026-11-02 01:30 EST
      ])
    }

    // 3. Europe/London (UTC+1 -> UTC+0) fall-back: emits both 00:30Z (01:30 BST) and 01:30Z (01:30 GMT)
    const londonFallback = getNextCronRuns('30 1 * * *', {
      count: 3,
      timezone: 'Europe/London',
      after: new Date('2026-10-25T00:15:00Z'),
    })
    expect(londonFallback.ok).toBe(true)
    if (londonFallback.ok) {
      expect(londonFallback.runs.map((r) => r.iso)).toEqual([
        '2026-10-25T00:30:00.000Z', // 01:30 BST
        '2026-10-25T01:30:00.000Z', // 01:30 GMT
        '2026-10-26T01:30:00.000Z', // next day 01:30 GMT
      ])
    }

    // 4. Australia/Sydney (UTC+11 -> UTC+10) fall-back: emits both 15:30Z (02:30 AEDT) and 16:30Z (02:30 AEST)
    const sydneyFallback = getNextCronRuns('30 2 * * *', {
      count: 3,
      timezone: 'Australia/Sydney',
      after: new Date('2026-04-04T15:00:00Z'),
    })
    expect(sydneyFallback.ok).toBe(true)
    if (sydneyFallback.ok) {
      expect(sydneyFallback.runs.map((r) => r.iso)).toEqual([
        '2026-04-04T15:30:00.000Z', // 2026-04-05 02:30 AEDT
        '2026-04-04T16:30:00.000Z', // 2026-04-05 02:30 AEST
        '2026-04-05T16:30:00.000Z', // 2026-04-06 02:30 AEST
      ])
    }

    // 5. America/New_York spring-forward: 2026-03-08 02:30 does not exist -> skips to 2026-03-09 02:30 EDT
    const nySpring = getNextCronRuns('30 2 * * *', {
      count: 2,
      timezone: 'America/New_York',
      after: new Date('2026-03-08T06:00:00Z'), // 01:00 EST
    })
    expect(nySpring.ok).toBe(true)
    if (nySpring.ok) {
      expect(nySpring.runs.map((r) => r.iso)).toEqual([
        '2026-03-09T06:30:00.000Z', // 2026-03-09 02:30 EDT
        '2026-03-10T06:30:00.000Z', // 2026-03-10 02:30 EDT
      ])
    }
  })
})
