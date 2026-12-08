import { useEffect, useMemo, useState } from 'react'
import { Button, Group, Select, Stack, Switch, Text } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { IconCheck, IconRoute } from '@tabler/icons-react'
import { api, type OfficeCommandCenterSettings } from '../../api/client'
import { scopeKey } from '../../domain/semantics'
import { selectSessions, useAstrorderStore } from '../../state/store'
import { useShallow } from 'zustand/react/shallow'

const DEFAULT_OFFICE_ROUTING: OfficeCommandCenterSettings = {
  enabled: false,
  session_key: '',
  silent: true,
  oa_only: true,
  prompt_template: '',
}

export function OfficeCommandCenterCard() {
  const sessions = useAstrorderStore(useShallow(selectSessions))
  const [draft, setDraft] = useState<OfficeCommandCenterSettings>(DEFAULT_OFFICE_ROUTING)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let active = true
    if (typeof api.getOfficeRouting !== 'function') {
      setLoading(false)
      return
    }
    void api
      .getOfficeRouting()
      .then((res) => {
        if (!active || !res) return
        setDraft({ ...DEFAULT_OFFICE_ROUTING, ...res })
      })
      .catch(() => {})
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => {
      active = false
    }
  }, [])

  const sessionOptions = useMemo(() => {
    const sorted = [...sessions].sort((a, b) => (b.updated_at || '').localeCompare(a.updated_at || ''))
    const items = sorted.map((s) => {
      const value = scopeKey(s.agent_id, s.id)
      const proj = s.project_name ? `[${s.project_name}] ` : ''
      const title = s.title || s.id.slice(0, 8)
      return { value, label: `${proj}${title}` }
    })
    if (draft.session_key && !items.some((item) => item.value === draft.session_key)) {
      items.unshift({ value: draft.session_key, label: `${draft.session_key}（已配置）` })
    }
    return items
  }, [sessions, draft.session_key])

  const handleSave = async () => {
    setSaving(true)
    try {
      const saved = await api.saveOfficeRouting(draft)
      setDraft({ ...DEFAULT_OFFICE_ROUTING, ...saved })
      notifications.show({ color: 'teal', message: '已保存办公收件箱自动路由配置' })
    } catch (cause) {
      notifications.show({
        color: 'red',
        message: cause instanceof Error ? cause.message : '保存办公自动路由配置失败',
      })
    } finally {
      setSaving(false)
    }
  }

  return (
    <div
      style={{
        border: '1px solid var(--st-border, var(--astr-border))',
        borderRadius: 12,
        padding: '16px 18px',
        background: 'var(--st-surface, var(--astr-surface))',
      }}
    >
      <Stack gap="sm">
        <Group justify="space-between" align="flex-start" wrap="nowrap">
          <Group gap={8} align="flex-start" wrap="nowrap">
            <IconRoute size={18} style={{ marginTop: 2, flexShrink: 0 }} />
            <div>
              <Text size="sm" fw={650}>办公收件箱自动路由（网页哨兵 OA 审批）</Text>
              <Text size="xs" c="dimmed">
                指定一个默认办公指挥中枢会话，当网页哨兵捕获新增 OA 待审批事件时自动静默转发，由中枢分诊并创建待办
              </Text>
            </div>
          </Group>
          <Switch
            aria-label="启用办公收件箱自动路由"
            checked={draft.enabled}
            disabled={loading}
            onChange={(e) => setDraft((prev) => ({ ...prev, enabled: e.currentTarget.checked }))}
          />
        </Group>

        <Select
          size="xs"
          label="默认办公指挥中枢会话"
          placeholder="选择用于分诊 OA 待审批与建待办的会话…"
          searchable
          clearable
          disabled={loading}
          data={sessionOptions}
          value={draft.session_key || null}
          onChange={(val) => setDraft((prev) => ({ ...prev, session_key: val || '' }))}
        />

        <Group gap="lg" wrap="wrap">
          <Switch
            size="xs"
            label="仅转发 OA / 待审批类事件"
            checked={draft.oa_only}
            disabled={loading}
            onChange={(e) => setDraft((prev) => ({ ...prev, oa_only: e.currentTarget.checked }))}
          />
          <Switch
            size="xs"
            label="静默转发（交由中枢静默建待办）"
            checked={draft.silent}
            disabled={loading}
            onChange={(e) => setDraft((prev) => ({ ...prev, silent: e.currentTarget.checked }))}
          />
        </Group>

        <Group justify="flex-end">
          <Button
            size="xs"
            color="dark"
            leftSection={<IconCheck size={14} />}
            loading={saving}
            disabled={loading || (draft.enabled && !draft.session_key.trim())}
            onClick={() => void handleSave()}
          >
            保存路由配置
          </Button>
        </Group>
      </Stack>
    </div>
  )
}
