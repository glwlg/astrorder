import { useEffect, useRef, useState } from 'react'
import { Button, Group, Paper, Popover, Stack, Text } from '@mantine/core'
import { IconArchiveOff } from '@tabler/icons-react'
import { DraftShelfFilledIcon, DraftShelfIcon } from '../../components/workbenchIcons'
import type { DraftState } from '../../domain/types'
import { newCommandId } from '../../domain/semantics'
import { ApiError } from '../../api/client'
import { draftShelfStorage, draftStorage, type StashedDraft } from './draftStorage'

const emptyDraft = (): DraftState => ({ text: '', attachments: [], sessionRefs: [] })
const hasContent = (draft: DraftState) => Boolean(draft.text || draft.attachments.length || draft.sessionRefs?.length)
const entry = (draft: DraftState, sourceSessionTitle?: string): StashedDraft => ({
  id: newCommandId(),
  savedAt: new Date().toISOString(),
  draft,
  ...(sourceSessionTitle?.trim() ? { sourceSessionTitle: sourceSessionTitle.trim() } : {}),
})

export function DraftShelfControl({
  scope,
  draftStorageKey,
  legacyScope,
  projectLabel,
  sourceSessionTitle,
  draft,
  hasDraftContent,
  getDraft,
  disabled,
  onReplace,
  onError,
}: {
  scope: string
  draftStorageKey?: string
  legacyScope?: string
  projectLabel?: string
  sourceSessionTitle?: string
  draft?: DraftState
  hasDraftContent?: boolean
  getDraft?: () => DraftState
  disabled: boolean
  onReplace: (expected: DraftState, replacement: DraftState) => boolean
  onError: (message: string) => void
}) {
  const activeDraftKey = draftStorageKey || scope
  const resolveDraft = () => (getDraft ? getDraft() : (draft ?? emptyDraft()))
  const draftOccupied = hasDraftContent !== undefined ? hasDraftContent : hasContent(draft ?? emptyDraft())
  const [entries, setEntries] = useState<StashedDraft[]>([])
  const [ready, setReady] = useState(false)
  const [busy, setBusy] = useState(false)
  const [opened, setOpened] = useState(false)
  const [deleting, setDeleting] = useState<string | null>(null)
  const [clearing, setClearing] = useState(false)
  const locked = useRef(false)
  const mounted = useRef(true)
  const lastSyncedAt = useRef(0)
  const onErrorRef = useRef(onError)
  useEffect(() => {
    onErrorRef.current = onError
  }, [onError])

  useEffect(() => {
    mounted.current = true
    let active = true
    const legacyKeys = legacyScope && legacyScope !== scope ? [legacyScope] : undefined
    void draftShelfStorage.load(scope, legacyKeys).then(rows => {
      if (active) {
        lastSyncedAt.current = Date.now()
        setEntries(rows)
        setReady(true)
      }
    }).catch(error => { if (active) onErrorRef.current(`无法读取暂存草稿：${error instanceof Error ? error.message : '数据库不可用'}`) })

    const onShelfChanged = (event: Event) => {
      const detail = (event as CustomEvent<{ scope?: string; entries?: StashedDraft[] }>).detail
      if (active && detail?.scope === scope && Array.isArray(detail.entries)) {
        lastSyncedAt.current = Date.now()
        setEntries(detail.entries)
        setReady(true)
      }
    }
    window.addEventListener('astrorder:draft-shelf-changed', onShelfChanged)
    return () => {
      active = false
      mounted.current = false
      window.removeEventListener('astrorder:draft-shelf-changed', onShelfChanged)
    }
  }, [legacyScope, scope])

  useEffect(() => {
    if (!opened || !ready || locked.current) return
    if (Date.now() - lastSyncedAt.current < 10_000) return
    let active = true
    void draftShelfStorage.load(scope).then((rows) => {
      if (active) {
        lastSyncedAt.current = Date.now()
        setEntries(rows)
      }
    }).catch(() => { /* Keep existing list if background refresh fails. */ })
    return () => { active = false }
  }, [opened, ready, scope])

  const save = async (next: StashedDraft[], expectedDraft?: DraftState, replace?: DraftState, restoredId?: string) => {
    if (locked.current || disabled || !ready) return
    locked.current = true
    setBusy(true)
    try {
      await draftShelfStorage.save(scope, next)
      if (!mounted.current) return
      lastSyncedAt.current = Date.now()
      setEntries(next)
      if (replace && !onReplace(expectedDraft ?? resolveDraft(), replace)) {
        onError('输入内容已变化，暂存已保存，请再次恢复草稿。')
      } else if (replace) {
        if (restoredId) {
          // Retain the source until the restored draft and displaced input are durable.
          await draftStorage.save(activeDraftKey, replace)
          const remaining = next.filter(item => item.id !== restoredId)
          await draftShelfStorage.save(scope, remaining)
          if (mounted.current) setEntries(remaining)
        }
        setOpened(false)
      }
      setDeleting(null)
      setClearing(false)
    } catch (error) {
      if (mounted.current) onError(error instanceof Error ? error.message : '草稿暂存失败，输入内容已保留。')
      if (error instanceof ApiError && error.status === 409) {
        try {
          const rows = await draftShelfStorage.load(scope)
          if (mounted.current) setEntries(rows)
        } catch { /* Keep the input and the existing list if reload fails. */ }
      }
    } finally {
      locked.current = false
      if (mounted.current) setBusy(false)
    }
  }

  const restore = (row: StashedDraft) => {
    const currentDraft = resolveDraft()
    void save(hasContent(currentDraft) ? [entry(currentDraft, sourceSessionTitle), ...entries] : entries, currentDraft, {
      ...row.draft, attachments: row.draft.attachments.map(item => ({ ...item, key: newCommandId() })),
    }, row.id)
  }

  const shelfTitle = projectLabel ? `项目草稿箱 · ${projectLabel}` : '草稿箱'
  const buttonTitle = projectLabel
    ? draftOccupied
      ? `左键暂存到「${projectLabel}」项目草稿箱，右键打开`
      : `打开「${projectLabel}」项目草稿箱`
    : draftOccupied
      ? '左键暂存当前内容，右键打开草稿箱'
      : '打开草稿箱'

  return <Popover opened={opened} onChange={setOpened} position="top-start" width="min(440px, calc(100vw - 32px))" shadow="md" withinPortal>
    <Popover.Target>
      <Button className="attachment-button" variant="subtle" color="gray" aria-label="草稿箱" title={buttonTitle} aria-expanded={opened} disabled={disabled || busy || !ready}
        onClick={() => {
          const currentDraft = resolveDraft()
          if (hasContent(currentDraft)) void save([entry(currentDraft, sourceSessionTitle), ...entries], currentDraft, emptyDraft())
          else setOpened(value => !value)
        }}
        onContextMenu={event => { event.preventDefault(); if (!disabled && !busy && ready) setOpened(true) }}>
        {entries.length > 0 ? <DraftShelfFilledIcon size={20} weight="fill" /> : <DraftShelfIcon size={20} />}
      </Button>
    </Popover.Target>
    <Popover.Dropdown className="composer-draft-shelf" p="xs" role="region" aria-label="暂存草稿列表" style={{ maxHeight: 'min(320px, 50dvh)', overflowY: 'auto' }}>
      <Stack gap="xs">
        {projectLabel ? (
          <Stack gap={2}>
            <Text size="xs" fw={600}>{shelfTitle}</Text>
            <Text size="xs" c="dimmed">同项目所有会话共享，已保存到数据库，双击内容可移回当前输入框。</Text>
          </Stack>
        ) : (
          <Text size="xs" c="dimmed">已保存到数据库，双击内容可移回输入框。</Text>
        )}
        {entries.length > 0 && <Group justify="flex-end" gap={4}>
          {clearing ? <>
            <Button size="compact-xs" variant="default" disabled={disabled || busy} onClick={() => void save([])}>确认清空</Button>
            <Button size="compact-xs" variant="subtle" color="gray" aria-label="取消清空" disabled={busy} onClick={() => setClearing(false)}>取消</Button>
          </> : <Button size="compact-xs" variant="subtle" color="gray" disabled={disabled || busy} onClick={() => { setDeleting(null); setClearing(true) }}>清空草稿箱</Button>}
        </Group>}
        {entries.length === 0 && <Text size="sm" c="dimmed">{projectLabel ? `「${projectLabel}」项目草稿箱为空` : '草稿箱为空'}</Text>}
        {entries.map(row => <Paper key={row.id} withBorder radius="sm" p="xs">
          <Text size="sm" lineClamp={2} onDoubleClick={() => restore(row)} title="双击恢复草稿" style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', cursor: 'pointer' }}>{row.draft.text || row.draft.attachments.map(item => item.file.name).join('、') || '会话引用'}</Text>
          <Group justify="space-between" gap="xs" mt={4}>
            <Text size="xs" c="dimmed">
              {new Date(row.savedAt).toLocaleString([], { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })}
              {row.draft.attachments.length ? ` · ${row.draft.attachments.length} 个附件` : ''}
              {row.sourceSessionTitle ? ` · 来自 ${row.sourceSessionTitle}` : ''}
            </Text>
            <Group gap={4}>
              <Button size="compact-xs" variant="default" aria-label="恢复草稿" disabled={disabled || busy} onClick={() => restore(row)}>恢复</Button>
              {deleting === row.id ? <>
                <Button size="compact-xs" variant="default" disabled={busy} onClick={() => void save(entries.filter(item => item.id !== row.id))}>确认删除</Button>
                <Button size="compact-xs" variant="subtle" color="gray" disabled={busy} onClick={() => setDeleting(null)}>取消</Button>
              </> : <Button size="compact-xs" variant="subtle" color="gray" aria-label="删除暂存草稿" disabled={busy} onClick={() => { setClearing(false); setDeleting(row.id) }}><IconArchiveOff size={14} /></Button>}
            </Group>
          </Group>
        </Paper>)}
      </Stack>
    </Popover.Dropdown>
  </Popover>
}
