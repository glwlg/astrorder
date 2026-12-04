import { useEffect, useId, useMemo, useRef, useState, type FormEvent } from 'react'
import { Button, Group, Switch } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  api,
  type IdleReconnectSettings,
  type IdleReconnectStatusResponse,
} from '../../api/client'

const DEFAULT_SETTINGS: IdleReconnectSettings = {
  enabled: true,
  window_start: '03:00',
  window_end: '06:00',
  min_idle_min: 10,
}

const TIME_SLOTS: string[] = Array.from({ length: 48 }, (_, index) => {
  const hour = Math.floor(index / 2)
  const minute = index % 2 === 0 ? '00' : '30'
  return `${String(hour).padStart(2, '0')}:${minute}`
})

const IDLE_MINUTE_OPTIONS = [1, 5, 10, 15, 20, 30, 60] as const

function formatLocalTimestamp(iso?: string): string {
  if (!iso) return ''
  const parsed = new Date(iso)
  if (Number.isNaN(parsed.getTime())) return iso
  return parsed.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

export function AgentIdleReconnectSetting() {
  const headingId = useId()
  const descId = useId()
  const enabledId = useId()
  const startId = useId()
  const endId = useId()
  const idleId = useId()
  const windowErrorId = useId()
  const statusId = useId()

  const endSelectRef = useRef<HTMLSelectElement | null>(null)

  const [statusData, setStatusData] = useState<IdleReconnectStatusResponse | null>(null)
  const [form, setForm] = useState<IdleReconnectSettings>(DEFAULT_SETTINGS)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [runningNow, setRunningNow] = useState(false)
  const [windowTouched, setWindowTouched] = useState(false)
  const [windowError, setWindowError] = useState('')
  const [feedbackMessage, setFeedbackMessage] = useState('')

  useEffect(() => {
    let active = true
    void api
      .getIdleReconnectSettings()
      .then((res) => {
        if (!active) return
        setStatusData(res)
        setForm(res.settings)
      })
      .catch((error) => {
        if (!active) return
        notifications.show({
          color: 'red',
          message: error instanceof Error ? error.message : '读取凌晨空闲重连设置失败',
        })
      })
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => {
      active = false
    }
  }, [])

  const isDirty = useMemo(() => {
    const saved = statusData?.settings
    if (!saved) return false
    return (
      saved.enabled !== form.enabled ||
      saved.window_start !== form.window_start ||
      saved.window_end !== form.window_end ||
      saved.min_idle_min !== form.min_idle_min
    )
  }, [statusData, form])

  const timeOptions = useMemo(() => {
    const set = new Set(TIME_SLOTS)
    if (form.window_start) set.add(form.window_start)
    if (form.window_end) set.add(form.window_end)
    return Array.from(set).sort()
  }, [form.window_start, form.window_end])

  const idleOptions = useMemo(() => {
    const set = new Set<number>(IDLE_MINUTE_OPTIONS)
    if (form.min_idle_min > 0) set.add(form.min_idle_min)
    return Array.from(set).sort((a, b) => a - b)
  }, [form.min_idle_min])

  const validateWindow = (start: string, end: string): string => {
    if (start === end) {
      return '维护窗口的开始时间与结束时间不能相同，请至少间隔 30 分钟'
    }
    return ''
  }

  const updateField = <K extends keyof IdleReconnectSettings>(
    key: K,
    value: IdleReconnectSettings[K],
  ) => {
    setForm((prev) => {
      const next = { ...prev, [key]: value }
      if (windowError && validateWindow(next.window_start, next.window_end) === '') {
        setWindowError('')
      }
      return next
    })
    setFeedbackMessage('')
  }

  const handleWindowBlur = () => {
    if (!windowTouched) return
    setWindowError(validateWindow(form.window_start, form.window_end))
  }

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (saving) return
    const err = validateWindow(form.window_start, form.window_end)
    if (err) {
      setWindowTouched(true)
      setWindowError(err)
      endSelectRef.current?.focus()
      return
    }
    setWindowError('')
    setSaving(true)
    setFeedbackMessage('')
    try {
      const updated = await api.updateIdleReconnectSettings(form)
      setStatusData(updated)
      setForm(updated.settings)
      setWindowTouched(false)
      setFeedbackMessage(
        updated.settings.enabled
          ? `已保存：每日 ${updated.settings.window_start}–${updated.settings.window_end} 无任务满 ${updated.settings.min_idle_min} 分钟后自动重连`
          : '已保存：已关闭凌晨自动重连',
      )
    } catch (error) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '保存凌晨空闲重连设置失败',
      })
    } finally {
      setSaving(false)
    }
  }

  const handleRunNow = async () => {
    if (runningNow) return
    setRunningNow(true)
    setFeedbackMessage('')
    try {
      const updated = await api.runIdleReconnectNow()
      setStatusData(updated)
      setFeedbackMessage(updated.last_run?.message || '已完成空闲 Agent 重连检查')
    } catch (error) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '执行空闲 Agent 重连失败',
      })
    } finally {
      setRunningNow(false)
    }
  }

  const lastRun = statusData?.last_run
  const statusSummaryText = useMemo(() => {
    if (feedbackMessage) return feedbackMessage
    if (loading) return '正在读取维护计划与运行状态…'
    const parts: string[] = []
    if (statusData?.busy_reason) {
      parts.push(`当前忙碌（${statusData.busy_reason}）`)
    } else if (statusData) {
      parts.push('当前无活跃任务')
    }
    if (statusData?.settings.enabled && statusData.next_window_at) {
      parts.push(`下次维护窗口：${formatLocalTimestamp(statusData.next_window_at)}`)
    }
    if (lastRun) {
      const triggerLabel = lastRun.trigger === 'scheduled' ? '定时' : '手动'
      const finished = formatLocalTimestamp(lastRun.finished_at)
      parts.push(`上次执行（${triggerLabel}${finished ? ` · ${finished}` : ''}）：${lastRun.message}`)
    }
    return parts.join(' · ')
  }, [feedbackMessage, loading, statusData, lastRun])

  return (
    <form
      className="st-idle-reconnect-form"
      aria-labelledby={headingId}
      aria-describedby={descId}
      onSubmit={(event) => void handleSubmit(event)}
      noValidate
    >
      <div className="st-idle-reconnect-header">
        <div className="st-setting-row-copy">
          <div id={headingId} className="st-setting-row-title">
            凌晨空闲自动重连 Agent
          </div>
          <div id={descId} className="st-setting-row-desc">
            每日维护窗口内检测全部会话、任务与审批均空闲后，逐个安全重连已接入 Agent（释放 AGY/Codex 等长期驻留内存），绝不中断运行中任务
          </div>
        </div>
        <Switch
          id={enabledId}
          name="enabled"
          label={form.enabled ? '已开启' : '已关闭'}
          checked={form.enabled}
          disabled={loading || saving}
          onChange={(event) => updateField('enabled', event.currentTarget.checked)}
        />
      </div>

      <fieldset className="st-idle-reconnect-fieldset" disabled={loading || saving}>
        <legend className="st-visually-hidden">凌晨空闲自动重连窗口与等待时长</legend>
        <div className="st-idle-reconnect-controls">
          <div className="st-idle-reconnect-field">
            <label htmlFor={startId} className="st-idle-reconnect-label">
              维护开始时间
            </label>
            <select
              id={startId}
              name="window_start"
              className="st-idle-reconnect-select"
              value={form.window_start}
              aria-invalid={windowError ? 'true' : undefined}
              aria-describedby={windowError ? windowErrorId : undefined}
              onChange={(event) => {
                setWindowTouched(true)
                updateField('window_start', event.currentTarget.value)
              }}
              onBlur={handleWindowBlur}
            >
              {timeOptions.map((slot) => (
                <option key={slot} value={slot}>
                  {slot}
                </option>
              ))}
            </select>
          </div>

          <div className="st-idle-reconnect-field">
            <label htmlFor={endId} className="st-idle-reconnect-label">
              维护结束时间
            </label>
            <select
              ref={endSelectRef}
              id={endId}
              name="window_end"
              className="st-idle-reconnect-select"
              value={form.window_end}
              aria-invalid={windowError ? 'true' : undefined}
              aria-describedby={windowError ? windowErrorId : undefined}
              onChange={(event) => {
                setWindowTouched(true)
                updateField('window_end', event.currentTarget.value)
              }}
              onBlur={handleWindowBlur}
            >
              {timeOptions.map((slot) => (
                <option key={slot} value={slot}>
                  {slot}
                </option>
              ))}
            </select>
          </div>

          <div className="st-idle-reconnect-field">
            <label htmlFor={idleId} className="st-idle-reconnect-label">
              无任务冷静期
            </label>
            <select
              id={idleId}
              name="min_idle_min"
              className="st-idle-reconnect-select"
              value={String(form.min_idle_min)}
              onChange={(event) => updateField('min_idle_min', Number(event.currentTarget.value))}
            >
              {idleOptions.map((mins) => (
                <option key={mins} value={String(mins)}>
                  连续空闲 {mins} 分钟
                </option>
              ))}
            </select>
          </div>
        </div>

        {windowError && (
          <div id={windowErrorId} className="st-idle-reconnect-error" role="alert">
            {windowError}
          </div>
        )}
      </fieldset>

      <div className="st-idle-reconnect-footer">
        <div
          id={statusId}
          className="st-idle-reconnect-status"
          role="status"
          aria-live="polite"
        >
          {statusSummaryText}
        </div>
        <Group gap="xs" wrap="wrap">
          <Button
            type="button"
            size="xs"
            variant="default"
            loading={runningNow || Boolean(statusData?.running)}
            disabled={loading || saving}
            onClick={() => void handleRunNow()}
          >
            立即重连空闲 Agent
          </Button>
          <Button
            type="submit"
            size="xs"
            variant={isDirty ? 'filled' : 'light'}
            loading={saving}
            disabled={loading || saving}
          >
            保存维护计划
          </Button>
        </Group>
      </div>
    </form>
  )
}
