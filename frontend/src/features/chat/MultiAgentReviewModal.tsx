import {
  ActionIcon,
  Badge,
  Button,
  Checkbox,
  Divider,
  Group,
  Modal,
  Paper,
  SegmentedControl,
  Stack,
  Text,
  Textarea,
  TextInput,
  Tooltip,
} from '@mantine/core'
import {
  IconCheck,
  IconChevronDown,
  IconChevronUp,
  IconCopy,
  IconDeviceFloppy,
  IconEdit,
  IconPencil,
  IconPlus,
  IconSend,
  IconShieldSearch,
  IconTrash,
} from '@tabler/icons-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import {
  BUILTIN_MULTI_REVIEW_PRESETS,
  buildMultiReviewPrompt,
  createLensId,
  deleteCustomMultiReviewPreset,
  loadCustomMultiReviewPresets,
  type MultiReviewPreset,
  type ReviewExecutionMode,
  type ReviewLens,
  type ReviewScopeKind,
  upsertCustomMultiReviewPreset,
} from './multiReviewTemplates'

interface EditableLens extends ReviewLens {
  enabled: boolean
}

interface PresetEditorState {
  mode: 'create' | 'edit'
  id?: string
  name: string
  description: string
  lenses: Array<{ id: string; title: string; focus: string }>
  error: string | null
}

export interface MultiAgentReviewModalProps {
  opened: boolean
  onClose: () => void
  onDispatch: (prompt: string) => void | Promise<void>
  onInsertToComposer: (prompt: string) => void
  workspace?: string | null
  initialPresetId?: string | null
  canDispatch?: boolean
  dispatchDisabledReason?: string | null
  busyHint?: string | null
}

function toEditableLenses(preset: MultiReviewPreset): EditableLens[] {
  return preset.lenses.map((lens) => ({
    ...lens,
    enabled: lens.enabled !== false,
  }))
}

interface MultiAgentReviewModalBodyProps extends Omit<MultiAgentReviewModalProps, 'opened'> {
  dispatching: boolean
  onDispatchingChange: (next: boolean) => void
  onActiveLensCountChange: (count: number) => void
}

function MultiAgentReviewModalBody({
  onClose,
  onDispatch,
  onInsertToComposer,
  workspace,
  initialPresetId,
  canDispatch = true,
  dispatchDisabledReason = null,
  busyHint = null,
  dispatching,
  onDispatchingChange,
  onActiveLensCountChange,
}: MultiAgentReviewModalBodyProps) {
  const [customPresets, setCustomPresets] = useState<MultiReviewPreset[]>(() => loadCustomMultiReviewPresets())
  const allPresets = useMemo<MultiReviewPreset[]>(
    () => [...BUILTIN_MULTI_REVIEW_PRESETS, ...customPresets],
    [customPresets],
  )
  const initialPreset = useMemo(() => {
    const combined = [...BUILTIN_MULTI_REVIEW_PRESETS, ...loadCustomMultiReviewPresets()]
    return combined.find((item) => item.id === initialPresetId) || BUILTIN_MULTI_REVIEW_PRESETS[0]
  }, [initialPresetId])

  const [activePresetId, setActivePresetId] = useState<string>(initialPreset.id)
  const [lenses, setLenses] = useState<EditableLens[]>(() => toEditableLenses(initialPreset))
  const [editingLensId, setEditingLensId] = useState<string | null>(null)
  const [scopeKind, setScopeKind] = useState<ReviewScopeKind>('uncommitted')
  const [customScope, setCustomScope] = useState('')
  const [recentScope, setRecentScope] = useState('')
  const [mode, setMode] = useState<ReviewExecutionMode>('readonly')
  const [extraInstructions, setExtraInstructions] = useState('')
  const [previewExpanded, setPreviewExpanded] = useState(true)
  const [copied, setCopied] = useState(false)
  const [presetEditor, setPresetEditor] = useState<PresetEditorState | null>(null)
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    return () => {
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
    }
  }, [])

  const activePreset = useMemo(
    () => allPresets.find((item) => item.id === activePresetId) || BUILTIN_MULTI_REVIEW_PRESETS[0],
    [allPresets, activePresetId],
  )

  const activeLensCount = useMemo(
    () => lenses.filter((lens) => lens.enabled && lens.title.trim().length > 0).length,
    [lenses],
  )

  useEffect(() => {
    onActiveLensCountChange(activeLensCount)
  }, [activeLensCount, onActiveLensCountChange])

  const selectPreset = (preset: MultiReviewPreset) => {
    setActivePresetId(preset.id)
    setLenses(toEditableLenses(preset))
    setEditingLensId(null)
    setPresetEditor(null)
  }

  const generatedPrompt = useMemo(
    () =>
      buildMultiReviewPrompt({
        presetName: activePreset.name,
        lenses,
        scopeKind,
        customScope: scopeKind === 'custom_path' ? customScope : recentScope,
        mode,
        extraInstructions,
      }),
    [activePreset.name, lenses, scopeKind, customScope, recentScope, mode, extraInstructions],
  )

  const needsCustomPath = scopeKind === 'custom_path' && !customScope.trim()
  const validationError =
    activeLensCount === 0
      ? '请至少启用 1 个包含名称的审查视角'
      : needsCustomPath
        ? '请填写要审查的目标模块、目录或文件路径'
        : null
  const canSubmit = !validationError && Boolean(generatedPrompt)

  const handleToggleLens = (id: string, checked: boolean) => {
    setLenses((prev) => prev.map((lens) => (lens.id === id ? { ...lens, enabled: checked } : lens)))
  }

  const handleUpdateLens = (id: string, patch: Partial<Pick<EditableLens, 'title' | 'focus'>>) => {
    setLenses((prev) => prev.map((lens) => (lens.id === id ? { ...lens, ...patch } : lens)))
  }

  const handleAddLens = () => {
    const newId = createLensId('lens')
    setLenses((prev) => [
      ...prev,
      {
        id: newId,
        title: `自定义视角 ${prev.length + 1}`,
        focus: '明确该子代理需要重点核查的源码边界、调用链或风险模式。',
        enabled: true,
      },
    ])
    setEditingLensId(newId)
  }

  const handleRemoveLens = (id: string) => {
    setLenses((prev) => (prev.length <= 1 ? prev : prev.filter((lens) => lens.id !== id)))
    if (editingLensId === id) setEditingLensId(null)
  }

  const openCreatePresetEditor = (seedFromCurrent: boolean) => {
    const seededLenses = seedFromCurrent
      ? lenses
          .filter((lens) => lens.enabled && lens.title.trim())
          .map((lens) => ({ id: lens.id, title: lens.title, focus: lens.focus }))
      : [
          {
            id: createLensId('custom'),
            title: '核心逻辑与边界条件',
            focus: '重点核查核心业务状态流转、空值/越界与异常分支处理。',
          },
          {
            id: createLensId('custom'),
            title: '安全与资源可靠性',
            focus: '重点核查权限校验、输入校验、并发竞态与资源释放。',
          },
        ]
    setPresetEditor({
      mode: 'create',
      name: seedFromCurrent ? `${activePreset.shortLabel}（自定义）` : '',
      description: seedFromCurrent ? activePreset.description : '',
      lenses: seededLenses.length > 0
        ? seededLenses
        : [{ id: createLensId('custom'), title: '', focus: '' }],
      error: null,
    })
  }

  const openEditPresetEditor = (preset: MultiReviewPreset) => {
    if (preset.builtin) return
    setPresetEditor({
      mode: 'edit',
      id: preset.id,
      name: preset.name,
      description: preset.description,
      lenses: preset.lenses.map((lens) => ({ id: lens.id, title: lens.title, focus: lens.focus })),
      error: null,
    })
  }

  const handleSavePresetEditor = () => {
    if (!presetEditor) return
    try {
      const { saved, presets } = upsertCustomMultiReviewPreset({
        id: presetEditor.id,
        name: presetEditor.name,
        description: presetEditor.description,
        lenses: presetEditor.lenses,
      })
      setCustomPresets(presets)
      setActivePresetId(saved.id)
      setLenses(toEditableLenses(saved))
      setEditingLensId(null)
      setPresetEditor(null)
    } catch (err) {
      setPresetEditor((prev) =>
        prev
          ? { ...prev, error: err instanceof Error ? err.message : '保存自定义模板失败' }
          : null,
      )
    }
  }

  const handleDeleteCustomPreset = (presetId: string) => {
    const remaining = deleteCustomMultiReviewPreset(presetId)
    setCustomPresets(remaining)
    if (activePresetId === presetId) {
      const fallback = BUILTIN_MULTI_REVIEW_PRESETS[0]
      setActivePresetId(fallback.id)
      setLenses(toEditableLenses(fallback))
      setEditingLensId(null)
    }
    if (presetEditor?.id === presetId) {
      setPresetEditor(null)
    }
  }

  const handleCopyPreview = async () => {
    if (!generatedPrompt) return
    try {
      await navigator.clipboard?.writeText(generatedPrompt)
      setCopied(true)
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
      copyTimerRef.current = setTimeout(() => setCopied(false), 1800)
    } catch {
      // Ignore clipboard failures in restricted environments.
    }
  }

  const handleInsert = () => {
    if (!canSubmit) return
    onInsertToComposer(generatedPrompt)
    onClose()
  }

  const handleDispatch = async () => {
    if (!canSubmit || !canDispatch || dispatching) return
    onDispatchingChange(true)
    try {
      await onDispatch(generatedPrompt)
      onClose()
    } finally {
      onDispatchingChange(false)
    }
  }

  return (
    <div
      style={{
        display: 'grid',
        gridTemplateColumns: 'minmax(188px, 212px) minmax(0, 1fr)',
        gap: 16,
        alignItems: 'start',
      }}
    >
      {/* Left preset rail */}
      <div
        style={{
          borderRight: '1px solid var(--astr-border, var(--mantine-color-default-border))',
          paddingRight: 12,
          display: 'flex',
          flexDirection: 'column',
          gap: 8,
          maxHeight: '68vh',
          overflowY: 'auto',
        }}
      >
        <Group justify="space-between" gap={4} wrap="nowrap">
          <Text size="xs" fw={600} c="dimmed">内置审查模板</Text>
          <Button
            size="compact-xs"
            variant="subtle"
            color="violet"
            leftSection={<IconPlus size={12} />}
            onClick={() => openCreatePresetEditor(false)}
          >
            新建模板
          </Button>
        </Group>

        <Stack gap={4}>
          {BUILTIN_MULTI_REVIEW_PRESETS.map((preset) => {
            const selected = !presetEditor && preset.id === activePreset.id
            return (
              <button
                key={preset.id}
                type="button"
                aria-pressed={selected}
                onClick={() => selectPreset(preset)}
                style={{
                  textAlign: 'left',
                  padding: '8px 10px',
                  borderRadius: 8,
                  border: selected
                    ? '1px solid var(--mantine-color-violet-6)'
                    : '1px solid transparent',
                  cursor: 'pointer',
                  background: selected
                    ? 'color-mix(in oklab, var(--mantine-color-violet-6) 12%, transparent)'
                    : 'transparent',
                  color: 'var(--astr-text, inherit)',
                  transition: 'background-color 120ms ease',
                }}
              >
                <div style={{ fontSize: 12.5, fontWeight: selected ? 650 : 500, lineHeight: 1.35 }}>
                  {preset.name}
                </div>
                <div style={{ fontSize: 11, opacity: 0.68, marginTop: 2 }}>
                  {preset.category} · {preset.lenses.length} 视角
                </div>
              </button>
            )
          })}
        </Stack>

        <Divider my={2} />

        <Group justify="space-between" gap={4} wrap="nowrap">
          <Text size="xs" fw={600} c="dimmed">自定义模板 ({customPresets.length})</Text>
        </Group>

        {customPresets.length === 0 ? (
          <Text size="xs" c="dimmed" px={4}>
            暂无自定义模板，可点击上方「新建模板」或将当前视角配置另存为模板。
          </Text>
        ) : (
          <Stack gap={4}>
            {customPresets.map((preset) => {
              const selected = !presetEditor && preset.id === activePreset.id
              return (
                <div
                  key={preset.id}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    gap: 4,
                    padding: '6px 8px',
                    borderRadius: 8,
                    border: selected
                      ? '1px solid var(--mantine-color-violet-6)'
                      : '1px solid transparent',
                    background: selected
                      ? 'color-mix(in oklab, var(--mantine-color-violet-6) 12%, transparent)'
                      : 'transparent',
                  }}
                >
                  <button
                    type="button"
                    aria-pressed={selected}
                    onClick={() => selectPreset(preset)}
                    style={{
                      flex: 1,
                      minWidth: 0,
                      textAlign: 'left',
                      border: 'none',
                      padding: 0,
                      background: 'transparent',
                      cursor: 'pointer',
                      color: 'var(--astr-text, inherit)',
                    }}
                  >
                    <div
                      style={{
                        fontSize: 12.5,
                        fontWeight: selected ? 650 : 500,
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      {preset.name}
                    </div>
                    <div style={{ fontSize: 11, opacity: 0.68 }}>
                      {preset.lenses.length} 视角
                    </div>
                  </button>
                  <ActionIcon
                    size="xs"
                    variant="subtle"
                    color="gray"
                    aria-label={`编辑自定义模板 ${preset.name}`}
                    onClick={() => openEditPresetEditor(preset)}
                  >
                    <IconPencil size={13} />
                  </ActionIcon>
                  <ActionIcon
                    size="xs"
                    variant="subtle"
                    color="red"
                    aria-label={`删除自定义模板 ${preset.name}`}
                    onClick={() => handleDeleteCustomPreset(preset.id)}
                  >
                    <IconTrash size={13} />
                  </ActionIcon>
                </div>
              )
            })}
          </Stack>
        )}
      </div>

      {/* Right workspace */}
      <div style={{ maxHeight: '68vh', overflowY: 'auto', paddingRight: 4 }}>
        {presetEditor ? (
          <Stack gap="sm">
            <div>
              <Text size="sm" fw={650}>
                {presetEditor.mode === 'edit' ? '编辑自定义审查模板' : '新建自定义审查模板'}
              </Text>
              <Text size="xs" c="dimmed">
                自定义模板保存在本机浏览器中，下次打开可直接一键复用。
              </Text>
            </div>

            <TextInput
              size="xs"
              label="模板名称"
              placeholder="例如：Relay 网关发布前四视角审查"
              required
              value={presetEditor.name}
              onChange={(e) => {
                const val = e.currentTarget.value
                setPresetEditor((prev) => (prev ? { ...prev, name: val, error: null } : null))
              }}
            />

            <TextInput
              size="xs"
              label="模板简介（可选）"
              placeholder="简述该模板适用的业务场景与重点目标"
              value={presetEditor.description}
              onChange={(e) => {
                const val = e.currentTarget.value
                setPresetEditor((prev) => (prev ? { ...prev, description: val } : null))
              }}
            />

            <Stack gap={6}>
              <Group justify="space-between">
                <Text size="xs" fw={600}>模板视角配置（每个视角 1 个只读子代理）</Text>
                <Button
                  size="compact-xs"
                  variant="light"
                  color="violet"
                  leftSection={<IconPlus size={12} />}
                  onClick={() =>
                    setPresetEditor((prev) =>
                      prev
                        ? {
                            ...prev,
                            lenses: [
                              ...prev.lenses,
                              { id: createLensId('custom'), title: '', focus: '' },
                            ],
                          }
                        : null,
                    )
                  }
                >
                  添加模板视角
                </Button>
              </Group>

              {presetEditor.lenses.map((lens, idx) => (
                <Paper key={lens.id} withBorder radius="sm" p="xs">
                  <Stack gap={6}>
                    <Group justify="space-between" gap="xs">
                      <Text size="xs" fw={600} c="dimmed">视角 {idx + 1}</Text>
                      {presetEditor.lenses.length > 1 && (
                        <ActionIcon
                          size="xs"
                          variant="subtle"
                          color="red"
                          aria-label={`移除模板视角 ${idx + 1}`}
                          onClick={() =>
                            setPresetEditor((prev) =>
                              prev
                                ? {
                                    ...prev,
                                    lenses: prev.lenses.filter((item) => item.id !== lens.id),
                                  }
                                : null,
                            )
                          }
                        >
                          <IconTrash size={13} />
                        </ActionIcon>
                      )}
                    </Group>
                    <TextInput
                      size="xs"
                      label={`视角 ${idx + 1} 名称`}
                      placeholder="例如：鉴权与租户隔离边界"
                      value={lens.title}
                      onChange={(e) => {
                        const val = e.currentTarget.value
                        setPresetEditor((prev) =>
                          prev
                            ? {
                                ...prev,
                                error: null,
                                lenses: prev.lenses.map((item) =>
                                  item.id === lens.id ? { ...item, title: val } : item,
                                ),
                              }
                            : null,
                        )
                      }}
                    />
                    <Textarea
                      size="xs"
                      label={`视角 ${idx + 1} 审查重点`}
                      placeholder="描述该子代理应重点核查的漏洞/边界模式"
                      minRows={2}
                      autosize
                      value={lens.focus}
                      onChange={(e) => {
                        const val = e.currentTarget.value
                        setPresetEditor((prev) =>
                          prev
                            ? {
                                ...prev,
                                lenses: prev.lenses.map((item) =>
                                  item.id === lens.id ? { ...item, focus: val } : item,
                                ),
                              }
                            : null,
                        )
                      }}
                    />
                  </Stack>
                </Paper>
              ))}
            </Stack>

            {presetEditor.error && (
              <Text size="xs" c="red" role="alert">{presetEditor.error}</Text>
            )}

            <Group justify="flex-end" gap="xs">
              <Button size="xs" variant="subtle" color="gray" onClick={() => setPresetEditor(null)}>
                取消编辑
              </Button>
              <Button
                size="xs"
                color="violet"
                leftSection={<IconDeviceFloppy size={14} />}
                onClick={handleSavePresetEditor}
              >
                保存模板
              </Button>
            </Group>
          </Stack>
        ) : (
          <Stack gap="sm">
            {/* Preset Header */}
            <Group justify="space-between" align="flex-start" gap="xs" wrap="nowrap">
              <div style={{ minWidth: 0 }}>
                <Group gap={6} wrap="wrap">
                  <Text size="sm" fw={650}>{activePreset.name}</Text>
                  <Badge size="xs" variant="light" color={activePreset.builtin ? 'gray' : 'violet'}>
                    {activePreset.builtin ? activePreset.category : '自定义模板'}
                  </Badge>
                </Group>
                <Text size="xs" c="dimmed" mt={2}>{activePreset.description}</Text>
              </div>
              <Button
                size="compact-xs"
                variant="light"
                color="gray"
                leftSection={<IconDeviceFloppy size={13} />}
                style={{ flexShrink: 0 }}
                onClick={() => openCreatePresetEditor(true)}
              >
                存为自定义模板
              </Button>
            </Group>

            {/* Lenses Section */}
            <Stack gap={6}>
              <Group justify="space-between" align="center">
                <Text size="xs" fw={600}>
                  审查视角（已启用 {activeLensCount} / {lenses.length}，每个视角启动 1 个只读子代理）
                </Text>
                <Button
                  size="compact-xs"
                  variant="subtle"
                  color="violet"
                  leftSection={<IconPlus size={12} />}
                  onClick={handleAddLens}
                >
                  添加视角
                </Button>
              </Group>

              <Stack gap={6}>
                {lenses.map((lens) => {
                  const isEditing = editingLensId === lens.id
                  return (
                    <Paper
                      key={lens.id}
                      withBorder
                      radius="sm"
                      p="xs"
                      style={{ opacity: lens.enabled ? 1 : 0.6 }}
                    >
                      <Group justify="space-between" align="flex-start" gap="xs" wrap="nowrap">
                        <Checkbox
                          size="xs"
                          mt={2}
                          checked={lens.enabled}
                          aria-label={`启用视角：${lens.title || '未命名视角'}`}
                          onChange={(e) => handleToggleLens(lens.id, e.currentTarget.checked)}
                        />
                        <div style={{ flex: 1, minWidth: 0 }}>
                          {isEditing ? (
                            <Stack gap={6}>
                              <TextInput
                                size="xs"
                                label="视角名称"
                                value={lens.title}
                                onChange={(e) => handleUpdateLens(lens.id, { title: e.currentTarget.value })}
                              />
                              <Textarea
                                size="xs"
                                label="审查重点"
                                minRows={2}
                                autosize
                                value={lens.focus}
                                onChange={(e) => handleUpdateLens(lens.id, { focus: e.currentTarget.value })}
                              />
                              <Group justify="flex-end">
                                <Button
                                  size="compact-xs"
                                  variant="light"
                                  color="violet"
                                  onClick={() => setEditingLensId(null)}
                                >
                                  完成编辑
                                </Button>
                              </Group>
                            </Stack>
                          ) : (
                            <>
                              <Text size="xs" fw={600}>{lens.title || '未命名视角'}</Text>
                              <Text size="xs" c="dimmed" mt={2} style={{ lineHeight: 1.45 }}>
                                {lens.focus}
                              </Text>
                            </>
                          )}
                        </div>
                        {!isEditing && (
                          <Group gap={2} wrap="nowrap" style={{ flexShrink: 0 }}>
                            <ActionIcon
                              size="xs"
                              variant="subtle"
                              color="gray"
                              aria-label={`编辑视角：${lens.title || '未命名视角'}`}
                              onClick={() => setEditingLensId(lens.id)}
                            >
                              <IconPencil size={13} />
                            </ActionIcon>
                            {lenses.length > 1 && (
                              <ActionIcon
                                size="xs"
                                variant="subtle"
                                color="red"
                                aria-label={`移除视角：${lens.title || '未命名视角'}`}
                                onClick={() => handleRemoveLens(lens.id)}
                              >
                                <IconTrash size={13} />
                              </ActionIcon>
                            )}
                          </Group>
                        )}
                      </Group>
                    </Paper>
                  )
                })}
              </Stack>
            </Stack>

            {/* Target Scope Section */}
            <Stack gap={6}>
              <Group justify="space-between" align="center">
                <Text size="xs" fw={600}>目标审查范围</Text>
                {workspace && (
                  <Text size="xs" c="dimmed" truncate style={{ maxWidth: 280 }} title={workspace}>
                    工作区：{workspace}
                  </Text>
                )}
              </Group>
              <SegmentedControl
                size="xs"
                fullWidth
                aria-label="目标审查范围"
                value={scopeKind}
                onChange={(val) => setScopeKind(val as ReviewScopeKind)}
                data={[
                  { value: 'uncommitted', label: '当前未提交改动 (git diff)' },
                  { value: 'recent_commits', label: '最近提交' },
                  { value: 'custom_path', label: '指定模块或目录' },
                ]}
              />
              {scopeKind === 'recent_commits' && (
                <TextInput
                  size="xs"
                  label="提交范围或条数（可选，默认最近 5 次提交）"
                  placeholder="例如：HEAD~3..HEAD 或 main..HEAD"
                  value={recentScope}
                  onChange={(e) => setRecentScope(e.currentTarget.value)}
                />
              )}
              {scopeKind === 'custom_path' && (
                <TextInput
                  size="xs"
                  label="目标模块或目录"
                  required
                  placeholder="例如：app-server-go/internal/relay 或 frontend/src/features/chat"
                  value={customScope}
                  onChange={(e) => setCustomScope(e.currentTarget.value)}
                />
              )}
            </Stack>

            {/* Execution Mode Section */}
            <Stack gap={6}>
              <Text size="xs" fw={600}>执行模式</Text>
              <SegmentedControl
                size="xs"
                fullWidth
                aria-label="执行模式"
                value={mode}
                onChange={(val) => setMode(val as ReviewExecutionMode)}
                data={[
                  { value: 'readonly', label: '仅审查不改代码（推荐）' },
                  { value: 'propose_fixes', label: '审查后自动给出修复方案' },
                ]}
              />
            </Stack>

            {/* Optional extra focus */}
            <TextInput
              size="xs"
              label="补充关注点（可选）"
              placeholder="例如：重点关注租户鉴权中间件与 WebSocket 鉴权逻辑"
              value={extraInstructions}
              onChange={(e) => setExtraInstructions(e.currentTarget.value)}
            />

            {/* Prompt Preview */}
            <Paper withBorder radius="sm" p="xs">
              <Group justify="space-between" align="center" mb={previewExpanded ? 6 : 0}>
                <Text size="xs" fw={600}>提示词预览</Text>
                <Group gap={4}>
                  <Button
                    size="compact-xs"
                    variant="subtle"
                    color="gray"
                    disabled={!generatedPrompt}
                    leftSection={copied ? <IconCheck size={12} /> : <IconCopy size={12} />}
                    onClick={() => void handleCopyPreview()}
                  >
                    {copied ? '已复制' : '复制'}
                  </Button>
                  <Button
                    size="compact-xs"
                    variant="subtle"
                    color="gray"
                    rightSection={previewExpanded ? <IconChevronUp size={13} /> : <IconChevronDown size={13} />}
                    onClick={() => setPreviewExpanded((prev) => !prev)}
                  >
                    {previewExpanded ? '收起预览' : '展开预览'}
                  </Button>
                </Group>
              </Group>
              {previewExpanded && (
                <pre
                  aria-label="生成的并行审查提示词预览"
                  style={{
                    margin: 0,
                    padding: 8,
                    borderRadius: 6,
                    maxHeight: 168,
                    overflowY: 'auto',
                    whiteSpace: 'pre-wrap',
                    wordBreak: 'break-word',
                    fontSize: 11.5,
                    lineHeight: 1.5,
                    fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace',
                    background: 'var(--mantine-color-default-hover)',
                    color: 'var(--astr-text, inherit)',
                  }}
                >
                  {generatedPrompt || '请先启用至少 1 个审查视角以生成编排提示词。'}
                </pre>
              )}
            </Paper>

            {validationError && (
              <Text size="xs" c="red" role="alert">{validationError}</Text>
            )}
            {!validationError && busyHint && (
              <Text size="xs" c="dimmed">{busyHint}</Text>
            )}

            {/* Footer Actions */}
            <Group justify="flex-end" gap="xs" mt={4}>
              <Button size="xs" variant="subtle" color="gray" disabled={dispatching} onClick={onClose}>
                取消
              </Button>
              <Button
                size="xs"
                variant="default"
                disabled={!canSubmit || dispatching}
                leftSection={<IconEdit size={14} />}
                onClick={handleInsert}
              >
                填入输入框
              </Button>
              <Tooltip
                label={dispatchDisabledReason || ''}
                disabled={!dispatchDisabledReason}
                position="top"
                withArrow
              >
                <Button
                  size="xs"
                  color="violet"
                  disabled={!canSubmit || !canDispatch || dispatching}
                  loading={dispatching}
                  leftSection={<IconSend size={14} />}
                  onClick={() => void handleDispatch()}
                >
                  立即派发审查
                </Button>
              </Tooltip>
            </Group>
          </Stack>
        )}
      </div>
    </div>
  )
}

export function MultiAgentReviewModal({
  opened,
  onClose,
  ...rest
}: MultiAgentReviewModalProps) {
  const [dispatching, setDispatching] = useState(false)
  const [activeLensCount, setActiveLensCount] = useState(BUILTIN_MULTI_REVIEW_PRESETS[0].lenses.length)

  return (
    <Modal
      opened={opened}
      onClose={() => !dispatching && onClose()}
      title={
        <Group gap={8} wrap="nowrap">
          <IconShieldSearch size={18} />
          <Text fw={650} size="sm">多代理并行白盒审查</Text>
          <Badge size="xs" variant="light" color="violet">
            {activeLensCount} 个并行子代理
          </Badge>
        </Group>
      }
      size="xl"
      radius="md"
      withinPortal
    >
      {opened && (
        <MultiAgentReviewModalBody
          {...rest}
          onClose={onClose}
          dispatching={dispatching}
          onDispatchingChange={setDispatching}
          onActiveLensCountChange={setActiveLensCount}
        />
      )}
    </Modal>
  )
}
