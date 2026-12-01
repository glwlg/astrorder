import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { DraftShelfControl } from './DraftShelfControl'
import { draftShelfStorage, draftStorage } from './draftStorage'
import type { DraftState } from '../../domain/types'

afterEach(() => { cleanup(); vi.restoreAllMocks() })
it('keeps the shelf open after deletion and clears only after confirmation', async () => {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ x: 10, y: 300, width: 32, height: 32, top: 300, left: 10, right: 42, bottom: 332, toJSON: () => ({}) })
  const rows = ['第一份', '第二份'].map((text, i) => ({ id: String(i), savedAt: new Date().toISOString(), draft: { text, attachments: [] } }))
  vi.spyOn(draftShelfStorage, 'load').mockResolvedValue(rows)
  const save = vi.spyOn(draftShelfStorage, 'save').mockResolvedValue(undefined)
  const replace = vi.fn(() => true)
  render(<MantineProvider><DraftShelfControl scope="test" draft={{ text: '正在编辑', attachments: [] }} disabled={false} onReplace={replace} onError={vi.fn()} /></MantineProvider>)
  const button = screen.getByRole('button', { name: '草稿箱' })
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.contextMenu(button)
  fireEvent.click((await screen.findAllByRole('button', { name: '删除暂存草稿' }))[0])
  fireEvent.click(screen.getByRole('button', { name: '确认删除', hidden: true }))
  await waitFor(() => expect(save).toHaveBeenCalledWith('test', [rows[1]]))
  expect(button).toHaveAttribute('aria-expanded', 'true')
  fireEvent.click(screen.getByRole('button', { name: '清空草稿箱', hidden: true }))
  expect(save).toHaveBeenCalledTimes(1)
  fireEvent.click(screen.getByRole('button', { name: '取消清空', hidden: true }))
  expect(save).toHaveBeenCalledTimes(1)
  fireEvent.click(screen.getByRole('button', { name: '清空草稿箱', hidden: true }))
  fireEvent.click(screen.getByRole('button', { name: '确认清空', hidden: true }))
  await waitFor(() => expect(save).toHaveBeenLastCalledWith('test', []))
  await waitFor(() => expect(button).toBeEnabled())
  expect(button).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByText('草稿箱为空')).toBeInTheDocument()
  const emptyIcon = button.querySelector('img[data-skeuo-icon="draft-shelf"]')
  expect(emptyIcon).not.toBeNull()
  expect(emptyIcon).not.toHaveAttribute('data-active-weight', 'true')
  expect(screen.queryByRole('button', { name: '清空草稿箱', hidden: true })).not.toBeInTheDocument()
  expect(replace).not.toHaveBeenCalled()
})
it('moves a restored draft out of the shelf while saving occupied input', async () => {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ x: 10, y: 300, width: 32, height: 32, top: 300, left: 10, right: 42, bottom: 332, toJSON: () => ({}) })
  const original = { id: 'saved', savedAt: new Date().toISOString(), draft: { text: '要恢复的草稿', attachments: [] } }
  vi.spyOn(draftShelfStorage, 'load').mockResolvedValue([original])
  const save = vi.spyOn(draftShelfStorage, 'save').mockResolvedValue(undefined)
  const replace = vi.fn(() => true)
  const occupied = { text: '正在编辑', attachments: [] }
  render(<MantineProvider><DraftShelfControl scope="test" draft={occupied} disabled={false} onReplace={replace} onError={vi.fn()} /></MantineProvider>)
  const button = screen.getByRole('button', { name: '草稿箱' })
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.contextMenu(button)
  fireEvent.doubleClick(await screen.findByText('要恢复的草稿'))
  await waitFor(() => expect(replace).toHaveBeenCalledWith(occupied, original.draft))
  await waitFor(() => expect(save).toHaveBeenLastCalledWith('test', [expect.objectContaining({ draft: occupied })]))
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.contextMenu(button)
  expect(screen.queryByText('要恢复的草稿')).not.toBeInTheDocument()
  expect(screen.getByText('正在编辑')).toBeInTheDocument()
})
it('uses one icon: left click stashes content, empty click opens, right click opens without stashing', async () => {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ x: 10, y: 300, width: 32, height: 32, top: 300, left: 10, right: 42, bottom: 332, toJSON: () => ({}) })
  vi.spyOn(draftShelfStorage, 'load').mockResolvedValue([])
  const save = vi.spyOn(draftShelfStorage, 'save').mockResolvedValue(undefined)
  const replace = vi.fn(() => true)
  const empty: DraftState = { text: '', attachments: [], sessionRefs: [] }
  const occupied = { ...empty, text: '保存这段' }
  const wrap = (draft: DraftState) => <MantineProvider><DraftShelfControl scope="test" draft={draft} disabled={false} onReplace={replace} onError={vi.fn()} /></MantineProvider>
  const view = render(wrap(empty))
  const button = await screen.findByRole('button', { name: '草稿箱' })
  await waitFor(() => expect(button).toBeEnabled())
  expect(screen.getAllByRole('button')).toHaveLength(1)
  expect(button.textContent).toBe('')
  const initialIcon = button.querySelector('img[data-skeuo-icon="draft-shelf"]')
  expect(initialIcon).not.toBeNull()
  expect(initialIcon).not.toHaveAttribute('data-active-weight', 'true')
  fireEvent.click(button)
  expect(button).toHaveAttribute('aria-expanded', 'true')
  fireEvent.keyDown(document, { key: 'Escape' })
  view.rerender(wrap(occupied))
  fireEvent.contextMenu(button)
  expect(button).toHaveAttribute('aria-expanded', 'true')
  expect(save).not.toHaveBeenCalled()
  fireEvent.keyDown(document, { key: 'Escape' })
  fireEvent.click(button)
  await waitFor(() => expect(save).toHaveBeenCalledOnce())
  expect(replace).toHaveBeenCalledWith(occupied, empty)
  const activeIcon = button.querySelector('img[data-skeuo-icon="draft-shelf-filled"]')
  expect(activeIcon).not.toBeNull()
  expect(activeIcon).toHaveAttribute('data-active-weight', 'true')
  expect(button.textContent).toBe('')
  view.rerender(wrap(empty))
  fireEvent.click(button)
  expect(button).toHaveAttribute('aria-expanded', 'true')
  expect(save).toHaveBeenCalledOnce()
})

it.each(['button', 'double click'])('removes the source after %s restore into empty input and persists the active draft first', async gesture => {
  const row = { id: 'source', savedAt: new Date().toISOString(), draft: { text: '恢复内容', attachments: [] } }
  vi.spyOn(draftShelfStorage, 'load').mockResolvedValue([row])
  let persisted = false
  vi.spyOn(draftStorage, 'save').mockImplementation(async () => { persisted = true })
  const save = vi.spyOn(draftShelfStorage, 'save').mockImplementation(async (_, rows) => {
    if (!rows.length) expect(persisted).toBe(true)
  })
  render(<MantineProvider><DraftShelfControl scope="empty" draft={{ text: '', attachments: [] }} disabled={false} onReplace={() => true} onError={vi.fn()} /></MantineProvider>)
  const button = screen.getByRole('button', { name: '草稿箱' })
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.click(button)
  if (gesture === 'button') fireEvent.click(await screen.findByRole('button', { name: '恢复草稿' }))
  else fireEvent.doubleClick(await screen.findByText('恢复内容'))
  await waitFor(() => expect(save).toHaveBeenLastCalledWith('empty', []))
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.click(button)
  expect(screen.getByText('草稿箱为空')).toBeInTheDocument()
})

it.each(['shelf', 'active', 'changed', 'remove'])('retains the source when restore cannot finish: %s', async failure => {
  const row = { id: 'source', savedAt: new Date().toISOString(), draft: { text: '保留内容', attachments: [] } }
  vi.spyOn(draftShelfStorage, 'load').mockResolvedValue([row])
  const save = vi.spyOn(draftShelfStorage, 'save').mockImplementation(async (_, rows) => {
    if (failure === 'shelf' || failure === 'remove' && !rows.length) throw new Error('数据库不可用')
  })
  vi.spyOn(draftStorage, 'save').mockImplementation(async () => { if (failure === 'active') throw new Error('本地保存失败') })
  const replace = vi.fn(() => failure !== 'changed')
  const onError = vi.fn()
  render(<MantineProvider><DraftShelfControl scope="failure" draft={{ text: '', attachments: [] }} disabled={false} onReplace={replace} onError={onError} /></MantineProvider>)
  const button = screen.getByRole('button', { name: '草稿箱' })
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.click(button)
  fireEvent.click(await screen.findByRole('button', { name: '恢复草稿' }))
  await waitFor(() => expect(onError).toHaveBeenCalled())
  expect(screen.getByText('保留内容')).toBeInTheDocument()
  if (failure === 'shelf') expect(replace).not.toHaveBeenCalled()
  if (failure === 'changed' || failure === 'active') expect(save).toHaveBeenCalledTimes(1)
})

it('uses project scope for shelf storage, passes legacyScope for migration, and persists restored drafts to draftStorageKey', async () => {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ x: 10, y: 300, width: 32, height: 32, top: 300, left: 10, right: 42, bottom: 332, toJSON: () => ({}) })
  const row = {
    id: 'proj-1',
    savedAt: new Date().toISOString(),
    draft: { text: '跨会话项目草稿', attachments: [] },
    sourceSessionTitle: '告警中心',
  }
  const load = vi.spyOn(draftShelfStorage, 'load').mockResolvedValue([row])
  const saveShelf = vi.spyOn(draftShelfStorage, 'save').mockResolvedValue(undefined)
  const saveDraft = vi.spyOn(draftStorage, 'save').mockResolvedValue(undefined)
  render(
    <MantineProvider>
      <DraftShelfControl
        scope="project-shelf:connection:local::ws:/workspace/opscore"
        draftStorageKey="antigravity-local::sess-2"
        legacyScope="antigravity-local::sess-2"
        projectLabel="OpsCore"
        sourceSessionTitle="性能优化"
        draft={{ text: '', attachments: [] }}
        disabled={false}
        onReplace={() => true}
        onError={vi.fn()}
      />
    </MantineProvider>,
  )
  const button = screen.getByRole('button', { name: '草稿箱' })
  await waitFor(() => expect(button).toBeEnabled())
  expect(load).toHaveBeenCalledWith('project-shelf:connection:local::ws:/workspace/opscore', ['antigravity-local::sess-2'])
  fireEvent.click(button)
  expect(await screen.findByText('项目草稿箱 · OpsCore')).toBeInTheDocument()
  expect(screen.getByText(/来自 告警中心/)).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: '恢复草稿', hidden: true }))
  await waitFor(() => expect(saveDraft).toHaveBeenCalledWith('antigravity-local::sess-2', row.draft))
  await waitFor(() => expect(saveShelf).toHaveBeenLastCalledWith('project-shelf:connection:local::ws:/workspace/opscore', []))
})
