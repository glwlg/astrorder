import { useCallback, useEffect, useMemo, useState } from 'react'
import { ActionIcon, Badge, Button, Group, NumberInput, Select, Stack, Switch, Text, TextInput } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { IconFolderSearch, IconPlus, IconTrash } from '@tabler/icons-react'
import { api, type WorkspaceWatchRule } from '../../api/client'
import { scopeKey } from '../../domain/semantics'
import { selectSessions, useAstrorderStore } from '../../state/store'
import { useShallow } from 'zustand/react/shallow'

export function WorkspaceWatchCard() {
  const sessions = useAstrorderStore(useShallow(selectSessions))
  const [rules, setRules] = useState<WorkspaceWatchRule[]>([])
  const [defaultSessionKey, setDefaultSessionKey] = useState('')
  const [loading, setLoading] = useState(true)
  const [submitting, setSubmitting] = useState(false)

  const [newPath, setNewPath] = useState('')
  const [newName, setNewName] = useState('')
  const [newProject, setNewProject] = useState('')
  const [newDebounce, setNewDebounce] = useState<number>(4)
  const [newRecursive, setNewRecursive] = useState(true)
  const [newTargetSession, setNewTargetSession] = useState('')

  const loadWatches = useCallback(async () => {
    if (typeof api.listWorkspaceWatches !== 'function') {
      setLoading(false)
      return
    }
    try {
      const res = await api.listWorkspaceWatches()
      setRules(Array.isArray(res?.items) ? res.items : [])
      setDefaultSessionKey(res?.default_session_key || '')
    } catch {
      // ignore transient settings load error
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadWatches()
  }, [loadWatches])

  const sessionOptions = useMemo(() => {
    const sorted = [...sessions].sort((a, b) => (b.updated_at || '').localeCompare(a.updated_at || ''))
    const items = sorted.map((s) => {
      const value = scopeKey(s.agent_id, s.id)
      const proj = s.project_name ? `[${s.project_name}] ` : ''
      const title = s.title || s.id.slice(0, 8)
      return { value, label: `${proj}${title}` }
    })
    if (newTargetSession && !items.some((i) => i.value === newTargetSession)) {
      items.unshift({ value: newTargetSession, label: newTargetSession })
    }
    return items
  }, [sessions, newTargetSession])

  const handleAdd = async () => {
    const cleanPath = newPath.trim()
    if (!cleanPath) {
      notifications.show({ color: 'red', message: '请填写需要监听的目录绝对路径（Windows 或 WSL）' })
      return
    }
    setSubmitting(true)
    try {
      await api.addWorkspaceWatch({
        path: cleanPath,
        name: newName.trim() || undefined,
        project_name: newProject.trim() || undefined,
        debounce_seconds: newDebounce || 4,
        recursive: newRecursive,
        target_session_key: newTargetSession.trim() || undefined,
      })
      setNewPath('')
      setNewName('')
      setNewProject('')
      setNewTargetSession('')
      await loadWatches()
      notifications.show({ color: 'teal', message: '已添加目录文件哨兵监听规则' })
    } catch (cause) {
      notifications.show({
        color: 'red',
        message: cause instanceof Error ? cause.message : '添加目录监听规则失败',
      })
    } finally {
      setSubmitting(false)
    }
  }

  const handleToggle = async (rule: WorkspaceWatchRule, enabled: boolean) => {
    try {
      const res = await api.updateWorkspaceWatch(rule.id, { enabled })
      setRules((prev) => prev.map((r) => (r.id === rule.id ? res.item : r)))
    } catch (cause) {
      notifications.show({
        color: 'red',
        message: cause instanceof Error ? cause.message : '更新监听状态失败',
      })
    }
  }

  const handleDelete = async (rule: WorkspaceWatchRule) => {
    try {
      await api.deleteWorkspaceWatch(rule.id)
      setRules((prev) => prev.filter((r) => r.id !== rule.id))
      notifications.show({ color: 'teal', message: `已移除监听：${rule.name || rule.path}` })
    } catch (cause) {
      notifications.show({
        color: 'red',
        message: cause instanceof Error ? cause.message : '移除监听规则失败',
      })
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
        <Group gap={8} align="flex-start" wrap="nowrap">
          <IconFolderSearch size={18} style={{ marginTop: 2, flexShrink: 0 }} />
          <div>
            <Text size="sm" fw={650}>指定目录文件哨兵（静默通知指挥中枢）</Text>
            <Text size="xs" c="dimmed">
              监听本机 Windows 或 WSL 目录中的新增/修改文件（自动忽略 ~$*.docx、*.tmp、.git 并按防抖窗口合并），静默推送结构化文件事件与高敏标记至指挥中枢会话
            </Text>
          </div>
        </Group>

        <Text size="xs" c="dimmed">
          默认推送目标：
          {defaultSessionKey ? (
            <Text span fw={600} c="var(--st-text, inherit)">
              {' '}{defaultSessionKey}（复用上方办公指挥中枢）
            </Text>
          ) : (
            ' 未配置默认办公指挥中枢（可在上方选择或在单条规则中覆盖）'
          )}
        </Text>

        {!loading && rules.length === 0 ? (
          <Text size="xs" c="dimmed" fs="italic">
            尚未配置目录哨兵。添加后将在大内核重启时自动恢复监听。
          </Text>
        ) : (
          <Stack gap={6}>
            {rules.map((rule) => (
              <div
                key={rule.id}
                style={{
                  border: '1px solid var(--st-border, var(--astr-border))',
                  borderRadius: 8,
                  padding: '8px 10px',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  gap: 10,
                }}
              >
                <div style={{ minWidth: 0, flex: 1 }}>
                  <Group gap={6} wrap="wrap">
                    <Text size="xs" fw={600} truncate>
                      {rule.name || rule.project_name || rule.path}
                    </Text>
                    {rule.project_name && (
                      <Badge size="xs" variant="light" color="blue">
                        {rule.project_name}
                      </Badge>
                    )}
                    <Badge size="xs" variant="outline" color="gray">
                      {rule.recursive ? '递归' : '仅顶层'} · 防抖 {rule.debounce_seconds}s
                    </Badge>
                    {rule.last_error && (
                      <Badge size="xs" variant="light" color="red" title={rule.last_error}>
                        读取异常
                      </Badge>
                    )}
                  </Group>
                  <Text size="xs" c="dimmed" truncate title={rule.path} mt={2}>
                    {rule.path}
                  </Text>
                  {rule.target_session_key && (
                    <Text size="xs" c="dimmed" truncate>
                      目标覆盖：{rule.target_session_key}
                    </Text>
                  )}
                </div>
                <Group gap={6} wrap="nowrap">
                  <Switch
                    size="xs"
                    aria-label={`切换目录哨兵 ${rule.name || rule.path}`}
                    checked={rule.enabled}
                    onChange={(e) => void handleToggle(rule, e.currentTarget.checked)}
                  />
                  <ActionIcon
                    size="sm"
                    variant="subtle"
                    color="red"
                    aria-label={`删除目录哨兵 ${rule.name || rule.path}`}
                    onClick={() => void handleDelete(rule)}
                  >
                    <IconTrash size={14} />
                  </ActionIcon>
                </Group>
              </div>
            ))}
          </Stack>
        )}

        <Stack gap={6} pt={4}>
          <TextInput
            size="xs"
            label="新增监听目录路径"
            placeholder="例如 C:\Users\...\4. 可信空间 或 /home/.../docs"
            value={newPath}
            onChange={(e) => setNewPath(e.currentTarget.value)}
          />
          <Group grow align="flex-end" gap="xs">
            <TextInput
              size="xs"
              label="规则名称（可选）"
              placeholder="默认取目录名"
              value={newName}
              onChange={(e) => setNewName(e.currentTarget.value)}
            />
            <TextInput
              size="xs"
              label="归属项目名（可选）"
              placeholder="例如 可信空间"
              value={newProject}
              onChange={(e) => setNewProject(e.currentTarget.value)}
            />
            <NumberInput
              size="xs"
              label="防抖窗口（秒）"
              min={1}
              max={60}
              value={newDebounce}
              onChange={(val) => setNewDebounce(typeof val === 'number' ? val : 4)}
            />
          </Group>
          <Group align="flex-end" gap="xs" wrap="wrap">
            <Select
              style={{ flex: 1, minWidth: 200 }}
              size="xs"
              label="目标会话覆盖（可选，留空复用默认指挥中枢）"
              placeholder="留空则使用默认办公指挥中枢…"
              searchable
              clearable
              data={sessionOptions}
              value={newTargetSession || null}
              onChange={(val) => setNewTargetSession(val || '')}
            />
            <Switch
              size="xs"
              mb={6}
              label="递归子目录"
              checked={newRecursive}
              onChange={(e) => setNewRecursive(e.currentTarget.checked)}
            />
            <Button
              size="xs"
              color="dark"
              leftSection={<IconPlus size={14} />}
              loading={submitting}
              disabled={!newPath.trim()}
              onClick={() => void handleAdd()}
            >
              添加监听
            </Button>
          </Group>
        </Stack>
      </Stack>
    </div>
  )
}
