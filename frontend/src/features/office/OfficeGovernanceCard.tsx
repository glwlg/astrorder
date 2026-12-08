import { useEffect, useState } from 'react'
import { ActionIcon, Badge, Button, Group, NumberInput, Stack, Text, TextInput, Textarea } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { IconCheck, IconPlus, IconShieldLock, IconTrash } from '@tabler/icons-react'
import { api, type ProjectGovernanceConfig } from '../../api/client'

const DEFAULT_GOVERNANCE: ProjectGovernanceConfig = {
  sensitivity_rules: ['*09_账号与凭证*', '*保密协议*', '*密码*', '*漏洞*'],
  project_sensitivity: {},
  project_shared_profiles: {},
  tag_shared_profiles: {},
  shared_profile_max_chars: 6000,
}

export function OfficeGovernanceCard() {
  const [cfg, setCfg] = useState<ProjectGovernanceConfig>(DEFAULT_GOVERNANCE)
  const [rulesText, setRulesText] = useState(DEFAULT_GOVERNANCE.sensitivity_rules.join('\n'))
  const [newTag, setNewTag] = useState('公司')
  const [newProfilePath, setNewProfilePath] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let active = true
    if (typeof api.getOfficeGovernance !== 'function') {
      setLoading(false)
      return
    }
    void api
      .getOfficeGovernance()
      .then((res) => {
        if (!active || !res) return
        const next: ProjectGovernanceConfig = {
          sensitivity_rules: Array.isArray(res.sensitivity_rules) ? res.sensitivity_rules : [],
          project_sensitivity: res.project_sensitivity || {},
          project_shared_profiles: res.project_shared_profiles || {},
          tag_shared_profiles: res.tag_shared_profiles || {},
          shared_profile_max_chars: res.shared_profile_max_chars || 6000,
        }
        setCfg(next)
        setRulesText(next.sensitivity_rules.join('\n'))
      })
      .catch(() => {})
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => {
      active = false
    }
  }, [])

  const handleAddTagProfile = () => {
    const tag = newTag.trim()
    const path = newProfilePath.trim()
    if (!tag || !path) return
    setCfg((prev) => {
      const existing = prev.tag_shared_profiles[tag] || []
      if (existing.includes(path)) return prev
      return {
        ...prev,
        tag_shared_profiles: {
          ...prev.tag_shared_profiles,
          [tag]: [...existing, path],
        },
      }
    })
    setNewProfilePath('')
  }

  const handleRemoveTagProfile = (tag: string, targetPath: string) => {
    setCfg((prev) => {
      const nextPaths = (prev.tag_shared_profiles[tag] || []).filter((p) => p !== targetPath)
      const nextMap = { ...prev.tag_shared_profiles }
      if (nextPaths.length === 0) {
        delete nextMap[tag]
      } else {
        nextMap[tag] = nextPaths
      }
      return { ...prev, tag_shared_profiles: nextMap }
    })
  }

  const handleSave = async () => {
    setSaving(true)
    try {
      const parsedRules = rulesText
        .split('\n')
        .map((line) => line.trim())
        .filter(Boolean)
      const saved = await api.saveOfficeGovernance({
        ...cfg,
        sensitivity_rules: parsedRules,
      })
      setCfg(saved)
      setRulesText((saved.sensitivity_rules || []).join('\n'))
      notifications.show({ color: 'teal', message: '已保存共享偏好包与高敏脱敏护栏配置' })
    } catch (cause) {
      notifications.show({
        color: 'red',
        message: cause instanceof Error ? cause.message : '保存项目治理配置失败',
      })
    } finally {
      setSaving(false)
    }
  }

  const tagEntries = Object.entries(cfg.tag_shared_profiles || {})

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
          <IconShieldLock size={18} style={{ marginTop: 2, flexShrink: 0 }} />
          <div>
            <Text size="sm" fw={650}>跨 Agent 共享工作偏好包 &amp; 高敏脱敏网关护栏</Text>
            <Text size="xs" c="dimmed">
              按自定义业务标签（如「公司」，区别于工作台形态「办公」）绑定共享 Markdown 偏好包，跨 Agy / Codex 派发时自动注入首轮判断尺度；命中高敏规则时优先自动路由至走脱敏网关的 Codex 并阻断误发非脱敏通道
            </Text>
          </div>
        </Group>

        <Stack gap={6}>
          <Text size="xs" fw={600}>标签组共享偏好包绑定（tag → Markdown 文件路径）</Text>
          {tagEntries.length === 0 ? (
            <Text size="xs" c="dimmed" fs="italic">
              暂未绑定标签共享偏好包（例如为标签「公司」绑定决策偏好 Markdown 文档）
            </Text>
          ) : (
            <Stack gap={4}>
              {tagEntries.map(([tag, paths]) =>
                paths.map((p) => (
                  <Group
                    key={`${tag}::${p}`}
                    justify="space-between"
                    wrap="nowrap"
                    style={{
                      border: '1px solid var(--st-border, var(--astr-border))',
                      borderRadius: 7,
                      padding: '5px 8px',
                    }}
                  >
                    <Group gap={6} wrap="nowrap" style={{ minWidth: 0 }}>
                      <Badge size="xs" variant="light" color="indigo">
                        {tag}
                      </Badge>
                      <Text size="xs" truncate title={p}>
                        {p}
                      </Text>
                    </Group>
                    <ActionIcon
                      size="xs"
                      variant="subtle"
                      color="red"
                      aria-label={`移除偏好包 ${tag} ${p}`}
                      onClick={() => handleRemoveTagProfile(tag, p)}
                    >
                      <IconTrash size={13} />
                    </ActionIcon>
                  </Group>
                )),
              )}
            </Stack>
          )}
          <Group align="flex-end" gap="xs" wrap="wrap">
            <TextInput
              size="xs"
              style={{ width: 110 }}
              label="业务标签"
              placeholder="例如 公司"
              disabled={loading}
              value={newTag}
              onChange={(e) => setNewTag(e.currentTarget.value)}
            />
            <TextInput
              size="xs"
              style={{ flex: 1, minWidth: 220 }}
              label="Markdown 偏好文件路径（Windows 或 WSL）"
              placeholder="/home/.../决策偏好与磨合规则.md"
              disabled={loading}
              value={newProfilePath}
              onChange={(e) => setNewProfilePath(e.currentTarget.value)}
            />
            <Button
              size="xs"
              variant="default"
              leftSection={<IconPlus size={13} />}
              disabled={loading || !newTag.trim() || !newProfilePath.trim()}
              onClick={handleAddTagProfile}
            >
              添加绑定
            </Button>
          </Group>
        </Stack>

        <Textarea
          size="xs"
          label="全局高敏目录/文件/关键词通配规则（每行一条）"
          description="派发子会话（workspace / prompt / 附件路径）或目录哨兵事件命中任意规则时自动打标 sensitivity: high"
          autosize
          minRows={3}
          maxRows={6}
          disabled={loading}
          value={rulesText}
          onChange={(e) => setRulesText(e.currentTarget.value)}
        />

        <Group justify="space-between" align="flex-end" wrap="wrap">
          <NumberInput
            size="xs"
            style={{ width: 180 }}
            label="偏好包最大注入字符数"
            min={500}
            max={24000}
            step={500}
            disabled={loading}
            value={cfg.shared_profile_max_chars}
            onChange={(val) =>
              setCfg((prev) => ({
                ...prev,
                shared_profile_max_chars: typeof val === 'number' ? val : 6000,
              }))
            }
          />
          <Button
            size="xs"
            color="dark"
            leftSection={<IconCheck size={14} />}
            loading={saving}
            disabled={loading}
            onClick={() => void handleSave()}
          >
            保存治理与护栏配置
          </Button>
        </Group>
      </Stack>
    </div>
  )
}
