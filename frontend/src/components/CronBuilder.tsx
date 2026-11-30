import { useMemo } from 'react'
import { IconAlertCircle, IconClock, IconSparkles } from '@tabler/icons-react'
import {
  COMMON_CRON_TIMEZONES,
  CRON_PRESETS,
  DEFAULT_CRON_TIMEZONE,
  describeCronZh,
  getNextCronRuns,
  parseCron,
  resolveCronTimezone,
} from './cronParser'

export interface CronBuilderProps {
  value: string
  onChange: (nextExpr: string) => void
  timezone?: string
  onTimezoneChange?: (nextTimezone: string) => void
  showTimezoneSelect?: boolean
  disabled?: boolean
  compact?: boolean
  previewCount?: number
  referenceDate?: Date
}

const WEEKDAY_BUTTONS = [
  { dow: 1, label: '一' },
  { dow: 2, label: '二' },
  { dow: 3, label: '三' },
  { dow: 4, label: '四' },
  { dow: 5, label: '五' },
  { dow: 6, label: '六' },
  { dow: 0, label: '日' },
] as const

const FIELD_META = [
  { index: 0, key: 'minute', label: '分 (0-59)', placeholder: '0, */30' },
  { index: 1, key: 'hour', label: '时 (0-23)', placeholder: '9, 9-17' },
  { index: 2, key: 'dom', label: '日 (1-31)', placeholder: '*, 1,15' },
  { index: 3, key: 'month', label: '月 (1-12)', placeholder: '*, 1-12' },
  { index: 4, key: 'dow', label: '周 (0-6)', placeholder: '*, 1-5' },
] as const

function encodeDowList(dows: number[]): string {
  const unique = Array.from(new Set(dows.filter((d) => d >= 0 && d <= 6))).sort((a, b) => a - b)
  if (unique.length === 0 || unique.length === 7) return '*'
  if (unique.length === 5 && unique.join(',') === '1,2,3,4,5') return '1-5'
  return unique.join(',')
}

function pad2(n: number): string {
  return String(n).padStart(2, '0')
}

export function CronBuilder({
  value,
  onChange,
  timezone,
  onTimezoneChange,
  showTimezoneSelect = false,
  disabled = false,
  compact = false,
  previewCount = 5,
  referenceDate,
}: CronBuilderProps) {
  const effectiveTimezone = useMemo(
    () => resolveCronTimezone(timezone || DEFAULT_CRON_TIMEZONE),
    [timezone],
  )

  const timezoneOptions = useMemo(() => {
    const list: string[] = [...COMMON_CRON_TIMEZONES]
    if (effectiveTimezone && !list.includes(effectiveTimezone)) {
      list.unshift(effectiveTimezone)
    }
    return list
  }, [effectiveTimezone])

  const parseResult = useMemo(() => parseCron(value), [value])

  const fields = useMemo<[string, string, string, string, string]>(() => {
    if (parseResult.ok) return parseResult.parsed.fields
    const rawParts = (value || '').trim().split(/\s+/).filter(Boolean)
    return [
      rawParts[0] || '*',
      rawParts[1] || '*',
      rawParts[2] || '*',
      rawParts[3] || '*',
      rawParts[4] || '*',
    ]
  }, [parseResult, value])

  const explanation = useMemo(
    () => (parseResult.ok ? describeCronZh(parseResult.parsed) : null),
    [parseResult],
  )

  const previewResult = useMemo(() => {
    if (!parseResult.ok) return null
    return getNextCronRuns(parseResult.parsed, {
      count: previewCount,
      timezone: effectiveTimezone,
      after: referenceDate,
    })
  }, [effectiveTimezone, parseResult, previewCount, referenceDate])

  const activeTimeValue = useMemo(() => {
    if (!parseResult.ok) return ''
    const { minutes, hours } = parseResult.parsed
    if (minutes.length === 1 && hours.length === 1) {
      return `${pad2(hours[0])}:${pad2(minutes[0])}`
    }
    return ''
  }, [parseResult])

  const activeDows = useMemo<number[]>(() => {
    if (!parseResult.ok) return []
    if (!parseResult.parsed.dowRestricted) return [0, 1, 2, 3, 4, 5, 6]
    return parseResult.parsed.dows
  }, [parseResult])

  const updateField = (index: 0 | 1 | 2 | 3 | 4, nextVal: string) => {
    const nextFields: [string, string, string, string, string] = [...fields]
    nextFields[index] = nextVal.trim() || '*'
    onChange(nextFields.join(' '))
  }

  const handleTimePick = (hhmm: string) => {
    const match = hhmm.match(/^(\d{1,2}):(\d{2})$/)
    if (!match) return
    const h = Number(match[1])
    const m = Number(match[2])
    if (Number.isNaN(h) || Number.isNaN(m)) return
    const nextFields: [string, string, string, string, string] = [...fields]
    nextFields[0] = String(m)
    nextFields[1] = String(h)
    onChange(nextFields.join(' '))
  }

  const handleToggleDow = (dow: number) => {
    const current = parseResult.ok && parseResult.parsed.dowRestricted ? parseResult.parsed.dows : []
    let next: number[]
    if (current.length === 0) {
      // Switching from wildcard (*) to specific weekday
      next = [dow]
    } else if (current.includes(dow)) {
      next = current.filter((d) => d !== dow)
    } else {
      next = [...current, dow]
    }
    updateField(4, encodeDowList(next))
  }

  const normalizedCurrent = parseResult.ok ? parseResult.parsed.normalized : value.trim()

  return (
    <div
      className="cron-builder"
      data-testid="cron-builder"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: compact ? 8 : 10,
        padding: compact ? '9px 10px' : '11px 12px',
        borderRadius: 10,
        border: '1px solid var(--mantine-color-default-border, rgba(112, 89, 137, 0.2))',
        background: 'var(--mantine-color-default, rgba(117, 99, 146, 0.04))',
      }}
    >
      {/* Quick Presets */}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 5,
            fontSize: 11,
            fontWeight: 600,
            color: 'var(--mantine-color-dimmed, #71717a)',
          }}
        >
          <IconSparkles size={12} aria-hidden="true" />
          <span>快捷预设</span>
        </div>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 5 }} role="group" aria-label="Cron 快捷预设">
          {CRON_PRESETS.map((preset) => {
            const active = normalizedCurrent === preset.expr
            return (
              <button
                key={preset.id}
                type="button"
                disabled={disabled}
                aria-pressed={active}
                onClick={() => onChange(preset.expr)}
                style={{
                  padding: '3px 8px',
                  borderRadius: 6,
                  fontSize: 11,
                  fontWeight: active ? 600 : 500,
                  cursor: disabled ? 'not-allowed' : 'pointer',
                  border: active
                    ? '1px solid var(--mantine-color-violet-6, #7950f2)'
                    : '1px solid var(--mantine-color-default-border, rgba(112, 89, 137, 0.22))',
                  background: active
                    ? 'var(--mantine-color-violet-light, rgba(121, 80, 242, 0.14))'
                    : 'var(--mantine-color-body, transparent)',
                  color: active
                    ? 'var(--mantine-color-violet-light-color, #6741d9)'
                    : 'inherit',
                }}
              >
                {preset.label}
              </button>
            )
          })}
        </div>
      </div>

      {/* Quick Time + Weekday Interactive Row */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: compact ? '1fr' : 'minmax(118px, auto) 1fr',
          gap: 8,
          alignItems: 'end',
        }}
      >
        <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 11, fontWeight: 550 }}>
          <span style={{ color: 'var(--mantine-color-dimmed, #71717a)' }}>触发时刻（快捷）</span>
          <input
            type="time"
            aria-label="Cron 触发时刻"
            value={activeTimeValue}
            disabled={disabled}
            onChange={(e) => handleTimePick(e.currentTarget.value)}
            style={{
              height: 30,
              padding: '3px 8px',
              borderRadius: 7,
              border: '1px solid var(--mantine-color-default-border, rgba(112, 89, 137, 0.24))',
              background: 'var(--mantine-color-body, #fff)',
              color: 'inherit',
              fontSize: 12,
            }}
          />
        </label>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 6,
              fontSize: 11,
              fontWeight: 550,
              color: 'var(--mantine-color-dimmed, #71717a)',
            }}
          >
            <span>重复星期</span>
            <div style={{ display: 'flex', gap: 4 }}>
              {(
                [
                  ['每天', '*'],
                  ['工作日', '1-5'],
                  ['周末', '0,6'],
                ] as const
              ).map(([label, dowExpr]) => (
                <button
                  key={label}
                  type="button"
                  disabled={disabled}
                  onClick={() => updateField(4, dowExpr)}
                  style={{
                    padding: '1px 6px',
                    borderRadius: 5,
                    fontSize: 10.5,
                    cursor: disabled ? 'not-allowed' : 'pointer',
                    border: '1px solid var(--mantine-color-default-border, rgba(112, 89, 137, 0.22))',
                    background:
                      fields[4] === dowExpr
                        ? 'var(--mantine-color-violet-light, rgba(121, 80, 242, 0.14))'
                        : 'transparent',
                    color:
                      fields[4] === dowExpr
                        ? 'var(--mantine-color-violet-light-color, #6741d9)'
                        : 'inherit',
                  }}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
          <div
            role="group"
            aria-label="Cron 重复星期"
            style={{ display: 'grid', gridTemplateColumns: 'repeat(7, 1fr)', gap: 4 }}
          >
            {WEEKDAY_BUTTONS.map((btn) => {
              const active = parseResult.ok && parseResult.parsed.dowRestricted && activeDows.includes(btn.dow)
              return (
                <button
                  key={btn.dow}
                  type="button"
                  disabled={disabled}
                  aria-pressed={active}
                  aria-label={`星期${btn.label}`}
                  onClick={() => handleToggleDow(btn.dow)}
                  style={{
                    height: 28,
                    borderRadius: 6,
                    fontSize: 11.5,
                    fontWeight: active ? 600 : 500,
                    cursor: disabled ? 'not-allowed' : 'pointer',
                    border: active
                      ? '1px solid var(--mantine-color-violet-6, #7950f2)'
                      : '1px solid var(--mantine-color-default-border, rgba(112, 89, 137, 0.22))',
                    background: active
                      ? 'var(--mantine-color-violet-light, rgba(121, 80, 242, 0.16))'
                      : 'var(--mantine-color-body, transparent)',
                    color: active
                      ? 'var(--mantine-color-violet-light-color, #6741d9)'
                      : 'inherit',
                  }}
                >
                  {btn.label}
                </button>
              )
            })}
          </div>
        </div>
      </div>

      {/* 5-Field Interactive Editors */}
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(5, minmax(0, 1fr))', gap: 5 }}>
        {FIELD_META.map((meta) => (
          <label
            key={meta.key}
            style={{ display: 'flex', flexDirection: 'column', gap: 3, fontSize: 10.5 }}
          >
            <span
              style={{
                color: 'var(--mantine-color-dimmed, #71717a)',
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
            >
              {meta.label}
            </span>
            <input
              type="text"
              aria-label={meta.label}
              value={fields[meta.index]}
              placeholder={meta.placeholder}
              disabled={disabled}
              onChange={(e) => updateField(meta.index, e.currentTarget.value)}
              style={{
                width: '100%',
                boxSizing: 'border-box',
                height: 28,
                padding: '2px 6px',
                borderRadius: 6,
                border: '1px solid var(--mantine-color-default-border, rgba(112, 89, 137, 0.24))',
                background: 'var(--mantine-color-body, #fff)',
                color: 'inherit',
                fontSize: 12,
                fontFamily: 'var(--astr-session-mono-font, ui-monospace, monospace)',
                textAlign: 'center',
              }}
            />
          </label>
        ))}
      </div>

      {/* Manual Raw Cron Expression + Optional Timezone */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: showTimezoneSelect ? '1fr minmax(126px, auto)' : '1fr',
          gap: 6,
          alignItems: 'end',
        }}
      >
        <label style={{ display: 'flex', flexDirection: 'column', gap: 3, fontSize: 11 }}>
          <span style={{ color: 'var(--mantine-color-dimmed, #71717a)', fontWeight: 550 }}>
            Cron 表达式（支持 5 段或 @hourly / @daily / @weekly / @monthly）
          </span>
          <input
            type="text"
            aria-label="Cron 表达式"
            value={value}
            placeholder="40 9 * * 1-5"
            disabled={disabled}
            onChange={(e) => onChange(e.currentTarget.value)}
            style={{
              width: '100%',
              boxSizing: 'border-box',
              height: 30,
              padding: '4px 9px',
              borderRadius: 7,
              border: parseResult.ok
                ? '1px solid var(--mantine-color-default-border, rgba(112, 89, 137, 0.24))'
                : '1px solid var(--mantine-color-red-6, #fa5252)',
              background: 'var(--mantine-color-body, #fff)',
              color: 'inherit',
              fontSize: 12.5,
              fontFamily: 'var(--astr-session-mono-font, ui-monospace, monospace)',
            }}
          />
        </label>

        {showTimezoneSelect && (
          <label style={{ display: 'flex', flexDirection: 'column', gap: 3, fontSize: 11 }}>
            <span style={{ color: 'var(--mantine-color-dimmed, #71717a)', fontWeight: 550 }}>时区</span>
            <select
              aria-label="时区"
              value={effectiveTimezone}
              disabled={disabled}
              onChange={(e) => onTimezoneChange?.(e.currentTarget.value)}
              style={{
                height: 30,
                padding: '3px 7px',
                borderRadius: 7,
                border: '1px solid var(--mantine-color-default-border, rgba(112, 89, 137, 0.24))',
                background: 'var(--mantine-color-body, #fff)',
                color: 'inherit',
                fontSize: 11.5,
              }}
            >
              {timezoneOptions.map((tz) => (
                <option key={tz} value={tz}>
                  {tz}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>

      {/* Live Chinese Explanation & Next 5 Trigger Previews */}
      {!parseResult.ok ? (
        <div
          role="alert"
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 6,
            padding: '7px 9px',
            borderRadius: 8,
            border: '1px solid rgba(225, 29, 72, 0.35)',
            background: 'rgba(225, 29, 72, 0.08)',
            color: 'var(--mantine-color-red-7, #c92a2a)',
            fontSize: 11.5,
            fontWeight: 550,
          }}
        >
          <IconAlertCircle size={14} style={{ flexShrink: 0 }} aria-hidden="true" />
          <span>{parseResult.error}</span>
        </div>
      ) : (
        <div
          style={{
            display: 'flex',
            flexDirection: 'column',
            gap: 6,
            padding: '8px 10px',
            borderRadius: 8,
            border: '1px solid rgba(121, 80, 242, 0.22)',
            background: 'rgba(121, 80, 242, 0.06)',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6, flexWrap: 'wrap' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 5, fontSize: 12.5, fontWeight: 620 }}>
              <IconClock size={14} aria-hidden="true" />
              <span data-testid="cron-zh-description">{explanation}</span>
            </div>
            {parseResult.parsed.macro && (
              <code
                style={{
                  fontSize: 10.5,
                  padding: '1px 5px',
                  borderRadius: 4,
                  background: 'rgba(121, 80, 242, 0.12)',
                }}
              >
                {parseResult.parsed.normalized}
              </code>
            )}
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
            <span style={{ fontSize: 11, fontWeight: 600, color: 'var(--mantine-color-dimmed, #71717a)' }}>
              未来 {previewCount} 次触发时间（{effectiveTimezone}）
            </span>
            {previewResult && previewResult.ok ? (
              <ol
                data-testid="cron-next-runs"
                style={{
                  margin: 0,
                  paddingLeft: 18,
                  fontSize: 11.5,
                  lineHeight: 1.65,
                  fontFamily: 'var(--astr-session-mono-font, ui-monospace, monospace)',
                }}
              >
                {previewResult.runs.map((run) => (
                  <li key={run.iso}>{run.formatted}</li>
                ))}
              </ol>
            ) : (
              <span style={{ fontSize: 11.5, color: 'var(--mantine-color-red-7, #c92a2a)' }}>
                {previewResult && !previewResult.ok ? previewResult.error : '无法计算触发时间'}
              </span>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
