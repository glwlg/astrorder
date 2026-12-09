import { useCallback, useEffect, useId, useRef, useState } from 'react'
import { notifications } from '@mantine/notifications'
import { IconRefresh, IconX } from '@tabler/icons-react'
import { ApiError, api, type NoosphereRealm, type NoosphereRealmWorkspaceStatus } from '../../api/client'
import './RealmAgentsModal.css'

export interface RealmAgentsModalProps {
  opened: boolean
  realms: NoosphereRealm[]
  initialRealmId?: string
  connectionId?: string
  hintWorkspace?: string
  onClose: () => void
  onUpdated?: (status: NoosphereRealmWorkspaceStatus) => void
}

function errorMessage(error: unknown): string {
  if (error instanceof ApiError) return error.detail
  if (error instanceof Error) return error.message
  return '操作失败，请重试'
}

export function RealmAgentsModal({
  opened,
  realms,
  initialRealmId,
  connectionId,
  hintWorkspace,
  onClose,
  onUpdated,
}: RealmAgentsModalProps) {
  const titleId = useId()
  const textareaId = useId()
  const dirtyNoticeId = useId()
  const dialogRef = useRef<HTMLDialogElement>(null)
  const discardBtnRef = useRef<HTMLButtonElement>(null)

  const [activeRealmId, setActiveRealmId] = useState('')
  const [draft, setDraft] = useState('')
  const [savedContent, setSavedContent] = useState('')
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [confirmReset, setConfirmReset] = useState(false)
  const [confirmDiscard, setConfirmDiscard] = useState(false)
  const [pendingSwitchRealmId, setPendingSwitchRealmId] = useState<string | null>(null)

  const isDirty = draft !== savedContent
  const activeRealm = realms.find((r) => r.id === activeRealmId) || realms[0] || null
  const pendingTargetRealm = pendingSwitchRealmId
    ? realms.find((r) => r.id === pendingSwitchRealmId) || null
    : null

  // Sync selected realm when opening
  useEffect(() => {
    if (!opened) return
    const nextId =
      (initialRealmId && realms.some((r) => r.id === initialRealmId) ? initialRealmId : realms[0]?.id) || ''
    setActiveRealmId(nextId)
    setConfirmReset(false)
    setConfirmDiscard(false)
    setPendingSwitchRealmId(null)
    setError(null)
  }, [initialRealmId, opened, realms])

  // Load managed workspace & AGENTS.md for active realm
  const loadWorkspace = useCallback(
    async (realmId: string) => {
      if (!realmId || typeof api.getNoosphereRealmWorkspace !== 'function') return
      setLoading(true)
      setError(null)
      setConfirmReset(false)
      setConfirmDiscard(false)
      try {
        const res = await api.getNoosphereRealmWorkspace(realmId, {
          connection_id: connectionId || undefined,
          hint_workspace: hintWorkspace || undefined,
        })
        const content = res.workspace?.agents_md ?? ''
        setDraft(content)
        setSavedContent(content)
      } catch (err) {
        setError(errorMessage(err))
      } finally {
        setLoading(false)
      }
    },
    [connectionId, hintWorkspace],
  )

  useEffect(() => {
    if (!opened || !activeRealmId) return
    void loadWorkspace(activeRealmId)
  }, [activeRealmId, loadWorkspace, opened])

  // Open / close native <dialog> via showModal() / close()
  useEffect(() => {
    const dialog = dialogRef.current
    if (!dialog) return
    if (opened) {
      if (!dialog.open) {
        if (typeof dialog.showModal === 'function') {
          dialog.showModal()
        } else {
          dialog.setAttribute('open', '')
        }
      }
    } else if (dialog.open) {
      if (typeof dialog.close === 'function') {
        dialog.close()
      } else {
        dialog.removeAttribute('open')
      }
    }
  }, [opened])

  // Handle native close + Esc/requestClose dirty guard + Safari light-dismiss fallback
  useEffect(() => {
    const dialog = dialogRef.current
    if (!dialog) return

    const handleCancel = (event: Event) => {
      if (isDirty) {
        event.preventDefault()
        setPendingSwitchRealmId(null)
        setConfirmDiscard(true)
        requestAnimationFrame(() => {
          discardBtnRef.current?.focus()
        })
      }
    }

    const handleClose = () => {
      // Always reset returnValue so stale values never leak across re-opens
      dialog.returnValue = ''
      setConfirmDiscard(false)
      setConfirmReset(false)
      setPendingSwitchRealmId(null)
      onClose()
    }

    dialog.addEventListener('cancel', handleCancel)
    dialog.addEventListener('close', handleClose)

    // Progressive fallback for browsers without <dialog closedby> (e.g. Safari)
    const supportsClosedBy = typeof HTMLDialogElement !== 'undefined' && 'closedBy' in HTMLDialogElement.prototype
    let pressedOutside = false
    const isOutside = (e: PointerEvent) => {
      const r = dialog.getBoundingClientRect()
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
    }
    const handlePointerDown = (e: PointerEvent) => {
      if (!supportsClosedBy && !isDirty) {
        pressedOutside = isOutside(e)
      }
    }
    const handlePointerUp = (e: PointerEvent) => {
      if (!supportsClosedBy && !isDirty && pressedOutside && isOutside(e)) {
        dialog.close()
      }
      pressedOutside = false
    }
    dialog.addEventListener('pointerdown', handlePointerDown)
    dialog.addEventListener('pointerup', handlePointerUp)

    return () => {
      dialog.removeEventListener('cancel', handleCancel)
      dialog.removeEventListener('close', handleClose)
      dialog.removeEventListener('pointerdown', handlePointerDown)
      dialog.removeEventListener('pointerup', handlePointerUp)
    }
  }, [isDirty, onClose])

  const requestCloseDialog = useCallback(() => {
    const dialog = dialogRef.current
    if (!dialog) {
      onClose()
      return
    }
    if (isDirty) {
      setPendingSwitchRealmId(null)
      setConfirmDiscard(true)
      requestAnimationFrame(() => {
        discardBtnRef.current?.focus()
      })
      return
    }
    if (typeof dialog.close === 'function') {
      dialog.close()
    } else {
      onClose()
    }
  }, [isDirty, onClose])

  const handleConfirmDiscard = useCallback(() => {
    if (pendingSwitchRealmId) {
      const targetId = pendingSwitchRealmId
      setPendingSwitchRealmId(null)
      setConfirmDiscard(false)
      setDraft(savedContent)
      setActiveRealmId(targetId)
      return
    }
    setDraft(savedContent)
    setConfirmDiscard(false)
    const dialog = dialogRef.current
    if (dialog && typeof dialog.close === 'function') {
      dialog.close()
    } else {
      onClose()
    }
  }, [onClose, pendingSwitchRealmId, savedContent])

  const handleSave = useCallback(async () => {
    if (!activeRealmId || saving || typeof api.saveNoosphereRealmAgentsMD !== 'function') return
    setSaving(true)
    setError(null)
    try {
      const res = await api.saveNoosphereRealmAgentsMD(activeRealmId, {
        content: draft,
        connection_id: connectionId || undefined,
        hint_workspace: hintWorkspace || undefined,
      })
      const next = res.workspace?.agents_md ?? draft
      setDraft(next)
      setSavedContent(next)
      setConfirmDiscard(false)
      setPendingSwitchRealmId(null)
      onUpdated?.(res.workspace)
      notifications.show({
        color: 'teal',
        message: `已保存「${activeRealm?.name || activeRealmId}」识海指引`,
      })
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setSaving(false)
    }
  }, [activeRealm?.name, activeRealmId, connectionId, draft, hintWorkspace, onUpdated, saving])

  const handleRebuildDefault = useCallback(async () => {
    if (!activeRealmId || saving || typeof api.saveNoosphereRealmAgentsMD !== 'function') return
    if (!confirmReset) {
      setConfirmReset(true)
      return
    }
    setSaving(true)
    setError(null)
    try {
      const res = await api.saveNoosphereRealmAgentsMD(activeRealmId, {
        rebuild: true,
        connection_id: connectionId || undefined,
        hint_workspace: hintWorkspace || undefined,
      })
      const next = res.workspace?.agents_md ?? ''
      setDraft(next)
      setSavedContent(next)
      setConfirmReset(false)
      setConfirmDiscard(false)
      onUpdated?.(res.workspace)
      notifications.show({
        color: 'teal',
        message: `已恢复「${activeRealm?.name || activeRealmId}」默认指引`,
      })
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setSaving(false)
    }
  }, [activeRealm?.name, activeRealmId, confirmReset, connectionId, hintWorkspace, onUpdated, saving])

  return (
    <dialog
      ref={dialogRef}
      className="realm-agents-dialog"
      aria-labelledby={titleId}
      data-testid="realm-agents-dialog"
      {...({ closedby: isDirty ? 'none' : 'any' } as Record<string, unknown>)}
    >
      <header className="ram-header">
        <div className="ram-header-main">
          <h1 id={titleId} className="ram-title">
            {activeRealm ? `${activeRealm.name} · 识海指引` : '识海指引'}
          </h1>
          <p className="ram-subtitle">
            告诉识海在这个领域里如何理解你、如何回应、哪些边界不能碰，新对话会自动遵循。
          </p>
        </div>
        <button
          type="button"
          className="ram-close-btn"
          aria-label="关闭窗口"
          onClick={requestCloseDialog}
        >
          <IconX size={16} />
        </button>
      </header>

      <div className="ram-body">
        {realms.length > 1 && (
          <div className="ram-realm-tabs" role="tablist" aria-label="切换领域">
            {realms.map((rm) => {
              const selected = rm.id === activeRealmId
              return (
                <button
                  key={rm.id}
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  className={`ram-realm-tab${selected ? ' is-active' : ''}`}
                  disabled={saving}
                  onClick={() => {
                    if (rm.id === activeRealmId) {
                      if (pendingSwitchRealmId) {
                        setPendingSwitchRealmId(null)
                        setConfirmDiscard(false)
                      }
                      return
                    }
                    if (isDirty) {
                      setPendingSwitchRealmId(rm.id)
                      setConfirmDiscard(true)
                      requestAnimationFrame(() => {
                        discardBtnRef.current?.focus()
                      })
                      return
                    }
                    setActiveRealmId(rm.id)
                  }}
                >
                  {rm.name}
                </button>
              )
            })}
          </div>
        )}

        {error && (
          <div className="ram-error" role="alert">
            {error}
          </div>
        )}

        <div className="ram-editor-field">
          <div className="ram-editor-label-row">
            <label htmlFor={textareaId} className="ram-editor-label">
              指引正文
            </label>
            <span>{loading ? '读取中…' : isDirty ? '未保存修改' : '已同步'}</span>
          </div>
          <textarea
            id={textareaId}
            className="ram-textarea"
            value={draft}
            onChange={(e) => {
              setDraft(e.currentTarget.value)
              if (confirmDiscard) setConfirmDiscard(false)
              if (pendingSwitchRealmId) setPendingSwitchRealmId(null)
            }}
            disabled={loading || saving}
            spellCheck={false}
            autoFocus
            placeholder="正在加载本域指引…"
          />
        </div>
      </div>

      <footer className="ram-footer">
        <p
          id={dirtyNoticeId}
          className={`ram-dirty-notice${confirmDiscard ? ' is-visible' : ''}`}
          aria-live="polite"
        >
          {pendingTargetRealm
            ? `当前指引还有未保存的修改。点击「放弃并切换」将丢弃更改并切换到「${pendingTargetRealm.name}」。`
            : '当前指引还有未保存的修改。点击「放弃修改」将丢弃更改并关闭。'}
        </p>
        <div className="ram-footer-row">
          <div className="ram-footer-left">
            <button
              type="button"
              className={`ram-btn${confirmReset ? ' ram-btn-danger' : ''}`}
              disabled={loading || saving}
              onClick={() => void handleRebuildDefault()}
            >
              <IconRefresh size={14} />
              <span>{confirmReset ? '确认恢复默认' : '恢复默认'}</span>
            </button>
            {confirmReset && (
              <button
                type="button"
                className="ram-btn"
                disabled={saving}
                onClick={() => setConfirmReset(false)}
              >
                保留当前
              </button>
            )}
          </div>

          <div className="ram-footer-right">
            {confirmDiscard && (
              <button
                ref={discardBtnRef}
                type="button"
                className="ram-btn ram-btn-danger"
                aria-describedby={dirtyNoticeId}
                onClick={handleConfirmDiscard}
              >
                {pendingSwitchRealmId ? '放弃并切换' : '放弃修改'}
              </button>
            )}
            <button
              type="button"
              className="ram-btn"
              disabled={saving}
              onClick={requestCloseDialog}
            >
              取消
            </button>
            <button
              type="button"
              className="ram-btn ram-btn-primary"
              disabled={loading || saving || !isDirty}
              onClick={() => void handleSave()}
            >
              {saving ? '保存中…' : '保存指引'}
            </button>
          </div>
        </div>
      </footer>
    </dialog>
  )
}
