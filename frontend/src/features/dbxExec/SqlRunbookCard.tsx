import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Menu } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconAlertCircle,
  IconCheck,
  IconChevronDown,
  IconChevronRight,
  IconCode,
  IconDatabase,
  IconFileCode,
  IconListCheck,
  IconLoader2,
  IconMessageForward,
  IconPlayerPlay,
  IconPlayerSkipForward,
  IconPlayerStop,
  IconRotateClockwise,
  IconSend,
  IconSettings,
} from '@tabler/icons-react'
import { api, type DbxSqlClassification, type ProjectDatabaseTarget } from '../../api/client'
import type { Session } from '../../domain/types'
import {
  getLastReadSqlFileMtime,
  openSqlFileInDatabaseTool,
  openSqlSnippetInDatabaseTool,
  readSqlText,
  stripSqlLocationSuffix,
} from '../sidecar/databaseTool'
import { dispatchQuoteToComposer, dispatchSendToComposer } from '../chat/composerEvents'
import { InlineSqlResultCard, type InlineSqlRunRecord } from './InlineSqlResultCard'
import { formatTargetLabel } from './projectDbStore'
import {
  buildRunbookStorageKey,
  formatRunbookSummaryMarkdown,
  loadPersistedRunbookState,
  normalizeComparableSqlPath,
  recordToPersistedState,
  savePersistedRunbookState,
  truncateSingleLine,
  type PersistedRunbookStepState,
  type RunbookPersistedMap,
  type RunbookStepStatus,
  type RunbookSummaryStepInput,
  type SqlRunbookStep,
  type SqlStepRiskHint,
} from './runbookExtractor'
import {
  SqlBatchConfirmModal,
  type SqlBatchConfirmRequest,
  type SqlBatchConfirmStep,
} from './SqlExecuteConfirmModal'
import {
  buildSqlFileMtimeKey,
  buildSqlFileStatusEntryKey,
  collectSqlWorkspaceRoots,
  evaluateSqlFileStatus,
  formatSqlFileMtimeLabel,
  resolveCanonicalSqlFileKey,
  resolveSqlFileScopeKey,
  useSqlFileStatusStore,
} from './sqlFileStatusStore'
import { classifySql } from './sqlSafety'
import type { useInlineSqlExecutor } from './useInlineSqlExecutor'
import './inlineSql.css'

function findLiveRunForStep(
  step: SqlRunbookStep,
  runs: Record<string, InlineSqlRunRecord>,
  targetId?: string,
): InlineSqlRunRecord | undefined {
  const matchesTarget = (rec: InlineSqlRunRecord) =>
    rec.running || !targetId || targetId === '__unbound__' || rec.target.id === targetId
  const direct = runs[step.runKey]
  if (direct && matchesTarget(direct)) return direct
  if (step.kind === 'file' && step.sourcePath) {
    const want = `file:${normalizeComparableSqlPath(step.sourcePath)}`
    for (const [key, rec] of Object.entries(runs)) {
      if (key.startsWith('file:')) {
        const norm = `file:${normalizeComparableSqlPath(key.slice(5))}`
        if (norm === want && matchesTarget(rec)) return rec
      }
    }
  }
  return undefined
}

interface PreparedPipelineStep {
  step: SqlRunbookStep
  sql: string
  classification: DbxSqlClassification
  fileMtimeMs?: number
}

export interface SqlRunbookCardProps {
  steps: SqlRunbookStep[]
  sqlExec: ReturnType<typeof useInlineSqlExecutor>
  session?: Session | null
  messageKey: string
  hasDatabaseTool?: boolean
  resolvedPaths?: Record<string, string> | null
}

export function SqlRunbookCard({
  steps,
  sqlExec,
  session,
  messageKey,
  hasDatabaseTool = true,
  resolvedPaths,
}: SqlRunbookCardProps) {
  const storageKey = useMemo(
    () => buildRunbookStorageKey(session?.id, messageKey),
    [session?.id, messageKey],
  )

  const sqlFileStatuses = useSqlFileStatusStore((s) => s.entries)
  const observedFileMtimes = useSqlFileStatusStore((s) => s.observedMtimes)
  const setSqlFileStatus = useSqlFileStatusStore((s) => s.setFileStatus)
  const setObservedFileMtimes = useSqlFileStatusStore((s) => s.setObservedFileMtimes)
  const clearSqlFileStatus = useSqlFileStatusStore((s) => s.clearFileStatus)
  const clearSqlFileStatuses = useSqlFileStatusStore((s) => s.clearFileStatuses)

  const fileStatusScopeKey = useMemo(
    () => sqlExec.fileStatusScopeKey || resolveSqlFileScopeKey(sqlExec.identity, session),
    [sqlExec.fileStatusScopeKey, sqlExec.identity, session],
  )
  const workspaceRoots = useMemo(
    () => sqlExec.workspaceRoots || collectSqlWorkspaceRoots(session),
    [sqlExec.workspaceRoots, session],
  )
  const stepFileKeys = useMemo(() => {
    const map = new Map<string, string>()
    for (const step of steps) {
      if (step.kind !== 'file') continue
      const key = resolveCanonicalSqlFileKey({
        sourcePath: step.sourcePath,
        displayPath: step.displayPath,
        workspaceRoots,
        resolvedPaths,
      })
      if (key) map.set(step.persistKey, key)
    }
    return map
  }, [resolvedPaths, steps, workspaceRoots])

  const [collapsed, setCollapsed] = useState(false)
  const [stepStates, setStepStates] = useState<RunbookPersistedMap>(() =>
    loadPersistedRunbookState(storageKey),
  )
  const [expandedSteps, setExpandedSteps] = useState<Record<string, boolean>>({})
  const [loadedSqlMap, setLoadedSqlMap] = useState<
    Record<string, { sql: string; classification: DbxSqlClassification }>
  >({})
  const [preparingPipeline, setPreparingPipeline] = useState(false)
  const [pipelineRunning, setPipelineRunning] = useState(false)
  const [lockedPipelineTarget, setLockedPipelineTarget] = useState<ProjectDatabaseTarget | null>(null)
  const [batchConfirmState, setBatchConfirmState] = useState<{
    target: ProjectDatabaseTarget
    prepared: PreparedPipelineStep[]
  } | null>(null)
  const [sentNotice, setSentNotice] = useState(false)

  const activeTarget = sqlExec.activeTarget
  const targetLocked = preparingPipeline || pipelineRunning
  const displayTarget = targetLocked && lockedPipelineTarget ? lockedPipelineTarget : activeTarget
  const effectiveTargetId = displayTarget?.id || '__unbound__'
  const isProd = Boolean(displayTarget?.is_prod)
  const targetLabel = displayTarget ? formatTargetLabel(displayTarget) : '关联数据库'

  const lastSyncedSigRef = useRef<Record<string, string>>({})
  const pipelineAbortedRef = useRef(false)
  const activePipelineRunKeyRef = useRef<string | null>(null)
  const sentNoticeTimerRef = useRef<number | null>(null)
  const prevStorageKeyRef = useRef(storageKey)

  useEffect(() => {
    return () => {
      if (sentNoticeTimerRef.current !== null) {
        window.clearTimeout(sentNoticeTimerRef.current)
        sentNoticeTimerRef.current = null
      }
    }
  }, [])

  useEffect(() => {
    if (prevStorageKeyRef.current !== storageKey) {
      prevStorageKeyRef.current = storageKey
      lastSyncedSigRef.current = {}
      setStepStates(loadPersistedRunbookState(storageKey))
      setExpandedSteps({})
      setBatchConfirmState(null)
    }
  }, [storageKey])

  const updateStepStates = useCallback(
    (updater: (prev: RunbookPersistedMap) => RunbookPersistedMap) => {
      setStepStates((prev) => {
        const next = updater(prev)
        savePersistedRunbookState(storageKey, next)
        return next
      })
    },
    [storageKey],
  )

  // Sync live inline or single-step snippet runs into message-scoped sessionStorage.
  // File step executions are persisted directly by canonical path + target DB in sqlFileStatusStore.
  useEffect(() => {
    let changed = false
    const updates: RunbookPersistedMap = {}

    for (const step of steps) {
      if (step.kind !== 'snippet') continue
      const liveRun = findLiveRunForStep(step, sqlExec.runs, displayTarget?.id)
      if (!liveRun || liveRun.running) continue
      const sig = `${liveRun.queryId || liveRun.startedAt}:${liveRun.error || ''}:${liveRun.result?.ok ?? ''}:${liveRun.result?.total_elapsed_ms ?? ''}`
      if (lastSyncedSigRef.current[step.persistKey] === sig) continue
      lastSyncedSigRef.current[step.persistKey] = sig
      updates[step.persistKey] = recordToPersistedState(liveRun)
      changed = true
    }

    if (changed) {
      updateStepStates((prev) => ({ ...prev, ...updates }))
    }
  }, [displayTarget?.id, sqlExec.runs, steps, updateStepStates])

  // Probe fresh disk mtimes for all SQL file steps on mount and when the window regains focus
  // so updated SQL files sharing the same path (e.g. record-applied.sql) are never misreported as done.
  const fileStepProbeTargets = useMemo(() => {
    const seen = new Set<string>()
    const list: Array<{ rawPath: string; canonicalKey: string; displayPath?: string }> = []
    for (const step of steps) {
      if (step.kind !== 'file') continue
      const rawPath = stripSqlLocationSuffix(step.sourcePath || step.displayPath || '')
      const canonicalKey = stepFileKeys.get(step.persistKey)
      if (!rawPath || !canonicalKey || seen.has(rawPath)) continue
      seen.add(rawPath)
      list.push({ rawPath, canonicalKey, displayPath: step.displayPath })
    }
    return list
  }, [stepFileKeys, steps])

  const fileStepProbeKey = useMemo(
    () => fileStepProbeTargets.map((t) => `${t.rawPath}\u0000${t.canonicalKey}`).join('\u0001'),
    [fileStepProbeTargets],
  )

  useEffect(() => {
    if (fileStepProbeTargets.length === 0) return
    if (!session?.workspace && !session?.id) return
    let cancelled = false

    const probeMtimes = () => {
      const paths = fileStepProbeTargets.map((item) => item.rawPath)
      void api
        .checkWorkspaceFiles(
          session.workspace || '',
          paths,
          session.connection_id,
          session.id,
          { fresh: true },
        )
        .then((res) => {
          if (cancelled || !res?.mtimes) return
          const mapped: Record<string, number> = {}
          for (const item of fileStepProbeTargets) {
            const mtime = res.mtimes[item.rawPath]
            if (typeof mtime === 'number' && Number.isFinite(mtime) && mtime > 0) {
              mapped[item.canonicalKey] = mtime
            }
          }
          if (Object.keys(mapped).length > 0) {
            setObservedFileMtimes(fileStatusScopeKey, mapped)
          }
        })
        .catch(() => {})
    }

    probeMtimes()
    const handleFocus = () => probeMtimes()
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener('focus', handleFocus)
      return () => {
        cancelled = true
        window.removeEventListener('focus', handleFocus)
      }
    }
    return () => {
      cancelled = true
    }
  }, [
    fileStatusScopeKey,
    fileStepProbeKey,
    fileStepProbeTargets,
    session?.connection_id,
    session?.id,
    session?.workspace,
    setObservedFileMtimes,
  ])

  const getStepFileEvaluation = useCallback(
    (step: SqlRunbookStep) => {
      if (step.kind !== 'file') {
        return {
          effectiveRecord: undefined,
          isStale: false,
          currentMtimeMs: undefined as number | undefined,
        }
      }
      const canonicalKey = stepFileKeys.get(step.persistKey)
      const rawFileState = canonicalKey
        ? sqlFileStatuses[buildSqlFileStatusEntryKey(fileStatusScopeKey, effectiveTargetId, canonicalKey)]
        : undefined
      const currentMtimeMs = canonicalKey
        ? observedFileMtimes[buildSqlFileMtimeKey(fileStatusScopeKey, canonicalKey)]
        : undefined
      const evaluation = evaluateSqlFileStatus(rawFileState, currentMtimeMs)
      return {
        ...evaluation,
        currentMtimeMs,
      }
    },
    [effectiveTargetId, fileStatusScopeKey, observedFileMtimes, sqlFileStatuses, stepFileKeys],
  )

  const getStepPersistedState = useCallback(
    (step: SqlRunbookStep): PersistedRunbookStepState | undefined => {
      const localState = stepStates[step.persistKey]
      if (step.kind !== 'file') {
        return localState
      }
      const { effectiveRecord: fileState, isStale, currentMtimeMs } = getStepFileEvaluation(step)
      if (fileState?.status === 'succeeded') {
        return fileState
      }
      if (isStale) {
        // Ignore stale pre-edit message-local state too, except explicit skip/halted set after the edit.
        if (
          localState &&
          (localState.status === 'skipped' || localState.status === 'halted') &&
          (currentMtimeMs === undefined || (localState.completedAt ?? 0) >= currentMtimeMs)
        ) {
          return localState
        }
        return undefined
      }
      if (fileState && localState) {
        const localTs = localState.completedAt ?? 0
        const fileTs = fileState.updatedAt ?? fileState.completedAt ?? 0
        return localTs >= fileTs ? localState : fileState
      }
      return fileState || localState
    },
    [getStepFileEvaluation, stepStates],
  )

  const getStepStatus = useCallback(
    (step: SqlRunbookStep): RunbookStepStatus => {
      const liveRun = findLiveRunForStep(step, sqlExec.runs, displayTarget?.id)
      if (liveRun?.running || sqlExec.loadingFileKey === step.runKey) {
        return 'running'
      }
      const persisted = getStepPersistedState(step)
      if (persisted?.status) {
        return persisted.status
      }
      return 'pending'
    },
    [displayTarget?.id, getStepPersistedState, sqlExec.loadingFileKey, sqlExec.runs],
  )

  const getStepRisk = useCallback(
    (step: SqlRunbookStep): { risk: SqlStepRiskHint; estimated: boolean } => {
      const liveRun = findLiveRunForStep(step, sqlExec.runs, displayTarget?.id)
      if (liveRun?.result?.classification) {
        return {
          risk: liveRun.result.classification.read_only_allowed
            ? 'read_only'
            : liveRun.result.classification.risk_level,
          estimated: false,
        }
      }
      const loaded = loadedSqlMap[step.runKey]
      if (loaded) {
        return {
          risk: loaded.classification.read_only_allowed
            ? 'read_only'
            : loaded.classification.risk_level,
          estimated: false,
        }
      }
      const persisted = getStepPersistedState(step)
      if (persisted?.riskLevel) {
        return { risk: persisted.riskLevel, estimated: false }
      }
      return { risk: step.riskHint, estimated: Boolean(step.riskEstimated) }
    },
    [displayTarget?.id, getStepPersistedState, loadedSqlMap, sqlExec.runs],
  )

  const summaryItems = useMemo<
    Array<RunbookSummaryStepInput & { isStale: boolean; currentFileMtimeMs?: number }>
  >(
    () =>
      steps.map((step) => {
        const fileEval = getStepFileEvaluation(step)
        return {
          step,
          status: getStepStatus(step),
          persisted: getStepPersistedState(step),
          liveRun: findLiveRunForStep(step, sqlExec.runs, displayTarget?.id),
          isStale: fileEval.isStale,
          currentFileMtimeMs: fileEval.currentMtimeMs,
        }
      }),
    [displayTarget?.id, getStepFileEvaluation, getStepPersistedState, getStepStatus, sqlExec.runs, steps],
  )

  const succeededCount = summaryItems.filter((it) => it.status === 'succeeded').length
  const failedCount = summaryItems.filter((it) => it.status === 'failed').length
  const skippedCount = summaryItems.filter((it) => it.status === 'skipped').length
  const haltedCount = summaryItems.filter((it) => it.status === 'halted').length
  const anyRunning = pipelineRunning || summaryItems.some((it) => it.status === 'running')
  const runnableSteps = useMemo(
    () =>
      summaryItems
        .filter((it) => it.status !== 'succeeded' && it.status !== 'skipped')
        .map((it) => it.step),
    [summaryItems],
  )
  const executedOrSkippedCount = succeededCount + failedCount + skippedCount

  const toggleCheckbox = (step: SqlRunbookStep, currentStatus: RunbookStepStatus) => {
    if (currentStatus === 'running' || pipelineRunning) return
    if (step.kind === 'file') {
      const canonicalKey = stepFileKeys.get(step.persistKey)
      if (currentStatus === 'succeeded') {
        if (canonicalKey) {
          clearSqlFileStatus(fileStatusScopeKey, effectiveTargetId, canonicalKey)
        }
      } else if (canonicalKey) {
        const existing = getStepPersistedState(step)
        const currentMtimeMs = observedFileMtimes[buildSqlFileMtimeKey(fileStatusScopeKey, canonicalKey)]
        setSqlFileStatus(fileStatusScopeKey, effectiveTargetId, canonicalKey, {
          ...existing,
          status: 'succeeded',
          summaryText:
            existing?.status === 'succeeded' && existing.summaryText
              ? existing.summaryText
              : '手动勾选已完成',
          error: undefined,
          targetLabel: displayTarget ? formatTargetLabel(displayTarget) : existing?.targetLabel,
          targetIsProd: displayTarget ? displayTarget.is_prod : existing?.targetIsProd,
          manual: !existing?.elapsedMs,
          completedAt: Date.now(),
          sourcePath: step.sourcePath,
          fileMtimeMs: currentMtimeMs,
        })
      }
      updateStepStates((prev) => {
        if (!(step.persistKey in prev)) return prev
        const next = { ...prev }
        delete next[step.persistKey]
        return next
      })
      return
    }
    updateStepStates((prev) => {
      const next = { ...prev }
      if (currentStatus === 'succeeded') {
        delete next[step.persistKey]
      } else {
        const existing = prev[step.persistKey]
        next[step.persistKey] = {
          ...existing,
          status: 'succeeded',
          summaryText: existing?.summaryText || '手动勾选已完成',
          error: undefined,
          manual: !existing?.elapsedMs,
          completedAt: Date.now(),
        }
      }
      return next
    })
  }

  const toggleSkip = (step: SqlRunbookStep, currentStatus: RunbookStepStatus) => {
    if (currentStatus === 'running' || currentStatus === 'succeeded' || pipelineRunning) return
    updateStepStates((prev) => {
      const next = { ...prev }
      if (currentStatus === 'skipped') {
        delete next[step.persistKey]
      } else {
        next[step.persistKey] = {
          status: 'skipped',
          summaryText: '已跳过',
          completedAt: Date.now(),
        }
      }
      return next
    })
  }

  const resetProgress = () => {
    if (anyRunning) return
    updateStepStates(() => ({}))
    const fileKeys = Array.from(stepFileKeys.values())
    if (fileKeys.length > 0) {
      clearSqlFileStatuses(fileStatusScopeKey, effectiveTargetId, fileKeys)
    }
    setExpandedSteps({})
  }

  const handleRunSingleStep = (step: SqlRunbookStep) => {
    if (pipelineRunning) return
    if (step.kind === 'file' && step.sourcePath) {
      void sqlExec.triggerFileRun(step.sourcePath, step.displayPath)
      return
    }
    if (step.kind === 'snippet' && step.sql) {
      sqlExec.triggerRun({
        runKey: step.runKey,
        sql: step.sql,
        sourceKind: 'snippet',
      })
    }
  }

  const executePreparedPipeline = useCallback(
    async (
      target: ProjectDatabaseTarget,
      prepared: PreparedPipelineStep[],
      confirmed: boolean,
    ) => {
      if (prepared.length === 0) return
      pipelineAbortedRef.current = false
      setLockedPipelineTarget(target)
      setPipelineRunning(true)

      try {
        for (let i = 0; i < prepared.length; i += 1) {
          const item = prepared[i]
          if (pipelineAbortedRef.current) {
            const haltedAt = Date.now()
            const haltedUpdates: RunbookPersistedMap = {}
            for (let j = i; j < prepared.length; j += 1) {
              haltedUpdates[prepared[j].step.persistKey] = {
                status: 'halted',
                summaryText: '未执行',
                completedAt: haltedAt,
              }
            }
            updateStepStates((prev) => ({ ...prev, ...haltedUpdates }))
            break
          }

          activePipelineRunKeyRef.current = item.step.runKey
          const outcome = await sqlExec.executeConfirmed(item.step.runKey, {
            sql: item.sql,
            sourceKind: item.step.kind,
            sourceLabel: item.step.kind === 'file' ? item.step.label : undefined,
            sourcePath: item.step.sourcePath,
            displayPath: item.step.displayPath,
            fileMtimeMs: item.fileMtimeMs,
            target,
            confirmed,
            suppressConfirmModalOn428: true,
          })
          activePipelineRunKeyRef.current = null

          if (outcome.status === 'needs_confirm') {
            setBatchConfirmState({
              target: { ...target, is_prod: true },
              prepared: prepared.slice(i),
            })
            return
          }

          if (outcome.record) {
            const sig = `${outcome.record.queryId || outcome.record.startedAt}:${outcome.record.error || ''}:${outcome.record.result?.ok ?? ''}:${outcome.record.result?.total_elapsed_ms ?? ''}`
            lastSyncedSigRef.current[item.step.persistKey] = sig
          }

          if (outcome.status === 'ok') {
            if (item.step.kind === 'file') {
              const canonicalKey = stepFileKeys.get(item.step.persistKey)
              if (canonicalKey && !outcome.record) {
                setSqlFileStatus(fileStatusScopeKey, target.id, canonicalKey, {
                  status: 'succeeded',
                  summaryText: '执行完成',
                  targetLabel: formatTargetLabel(target),
                  targetIsProd: target.is_prod,
                  completedAt: Date.now(),
                  riskLevel: item.classification.risk_level,
                  sourcePath: item.step.sourcePath,
                  fileMtimeMs: item.fileMtimeMs,
                })
              }
              updateStepStates((prev) => {
                if (!(item.step.persistKey in prev)) return prev
                const next = { ...prev }
                delete next[item.step.persistKey]
                return next
              })
            } else {
              const nextState: PersistedRunbookStepState = outcome.record
                ? recordToPersistedState(outcome.record)
                : {
                    status: 'succeeded',
                    summaryText: '执行完成',
                    targetLabel: formatTargetLabel(target),
                    targetIsProd: target.is_prod,
                    completedAt: Date.now(),
                    riskLevel: item.classification.risk_level,
                  }
              updateStepStates((prev) => ({
                ...prev,
                [item.step.persistKey]: nextState,
              }))
            }
            continue
          }

          // Failure or cancellation: mark this step failed and immediately halt subsequent steps.
          const errMessage =
            outcome.status === 'cancelled'
              ? '已取消执行'
              : outcome.error || outcome.record?.error || '执行 SQL 失败'
          const failedAt = Date.now()
          const failedState: PersistedRunbookStepState = outcome.record
            ? { ...recordToPersistedState(outcome.record), status: 'failed', error: errMessage }
            : {
                status: 'failed',
                summaryText: errMessage,
                error: errMessage,
                targetLabel: formatTargetLabel(target),
                targetIsProd: target.is_prod,
                completedAt: failedAt,
                riskLevel: item.classification.risk_level,
              }
          const haltUpdates: RunbookPersistedMap = {}
          if (item.step.kind === 'file' && outcome.status !== 'cancelled') {
            const canonicalKey = stepFileKeys.get(item.step.persistKey)
            if (canonicalKey && !outcome.record) {
              setSqlFileStatus(fileStatusScopeKey, target.id, canonicalKey, {
                ...failedState,
                status: 'failed',
                sourcePath: item.step.sourcePath,
                fileMtimeMs: item.fileMtimeMs,
              })
            }
          } else {
            haltUpdates[item.step.persistKey] = failedState
          }
          for (let j = i + 1; j < prepared.length; j += 1) {
            haltUpdates[prepared[j].step.persistKey] = {
              status: 'halted',
              summaryText: '未执行',
              completedAt: failedAt,
            }
          }
          updateStepStates((prev) => {
            const next = { ...prev, ...haltUpdates }
            if (item.step.kind === 'file' && outcome.status !== 'cancelled') {
              delete next[item.step.persistKey]
            }
            return next
          })
          setExpandedSteps((prev) => ({ ...prev, [item.step.persistKey]: true }))
          break
        }
      } finally {
        activePipelineRunKeyRef.current = null
        setPipelineRunning(false)
        setLockedPipelineTarget(null)
      }
    },
    [fileStatusScopeKey, setSqlFileStatus, sqlExec, stepFileKeys, updateStepStates],
  )

  const handleStartPipeline = async () => {
    if (pipelineRunning || preparingPipeline) return
    if (runnableSteps.length === 0) return

    if (!activeTarget) {
      sqlExec.setBindModalOpened(true)
      notifications.show({
        color: 'yellow',
        message: '请先为当前项目关联目标数据库，完成后即可按序执行 SQL 清单',
      })
      return
    }

    setLockedPipelineTarget(activeTarget)
    setPreparingPipeline(true)
    const prepared: PreparedPipelineStep[] = []
    const newlyLoaded: Record<string, { sql: string; classification: DbxSqlClassification }> = {}
    let preflightFailed = false

    try {
      for (let i = 0; i < runnableSteps.length; i += 1) {
        const step = runnableSteps[i]
        let sqlText = ''
        let stepFileMtimeMs: number | undefined
        if (step.kind === 'snippet') {
          sqlText = (step.sql || '').replace(/\r\n/g, '\n').trim()
        } else if (step.sourcePath) {
          try {
            sqlText = (
              await readSqlText(step.sourcePath, session?.id, session?.connection_id || undefined)
            )
              .replace(/\r\n/g, '\n')
              .trim()
            const canonicalKey = stepFileKeys.get(step.persistKey)
            stepFileMtimeMs =
              getLastReadSqlFileMtime(step.sourcePath) ??
              (canonicalKey
                ? useSqlFileStatusStore.getState().observedMtimes[
                    buildSqlFileMtimeKey(fileStatusScopeKey, canonicalKey)
                  ]
                : undefined)
          } catch (err) {
            const errMsg = `读取 ${step.label} 失败：${
              err instanceof Error ? err.message : '请确认文件存在且有权限读取'
            }`
            const failedAt = Date.now()
            const canonicalKey = stepFileKeys.get(step.persistKey)
            if (canonicalKey) {
              setSqlFileStatus(fileStatusScopeKey, activeTarget.id, canonicalKey, {
                status: 'failed',
                summaryText: errMsg,
                error: errMsg,
                targetLabel: formatTargetLabel(activeTarget),
                targetIsProd: activeTarget.is_prod,
                completedAt: failedAt,
                sourcePath: step.sourcePath,
              })
            }
            const haltUpdates: RunbookPersistedMap = {}
            for (let j = i + 1; j < runnableSteps.length; j += 1) {
              haltUpdates[runnableSteps[j].persistKey] = {
                status: 'halted',
                summaryText: '未执行',
                completedAt: failedAt,
              }
            }
            updateStepStates((prev) => {
              const next = { ...prev, ...haltUpdates }
              delete next[step.persistKey]
              return next
            })
            setExpandedSteps((prev) => ({ ...prev, [step.persistKey]: true }))
            notifications.show({ color: 'red', title: `读取 ${step.label} 失败`, message: errMsg })
            preflightFailed = true
            return
          }
        }

        if (!sqlText) {
          const errMsg = `${step.label} 内容为空`
          const failedAt = Date.now()
          const haltUpdates: RunbookPersistedMap = {}
          if (step.kind === 'file') {
            const canonicalKey = stepFileKeys.get(step.persistKey)
            if (canonicalKey) {
              setSqlFileStatus(fileStatusScopeKey, activeTarget.id, canonicalKey, {
                status: 'failed',
                summaryText: errMsg,
                error: errMsg,
                targetLabel: formatTargetLabel(activeTarget),
                targetIsProd: activeTarget.is_prod,
                completedAt: failedAt,
                sourcePath: step.sourcePath,
              })
            }
          } else {
            haltUpdates[step.persistKey] = {
              status: 'failed',
              summaryText: errMsg,
              error: errMsg,
              completedAt: failedAt,
            }
          }
          for (let j = i + 1; j < runnableSteps.length; j += 1) {
            haltUpdates[runnableSteps[j].persistKey] = {
              status: 'halted',
              summaryText: '未执行',
              completedAt: failedAt,
            }
          }
          updateStepStates((prev) => {
            const next = { ...prev, ...haltUpdates }
            if (step.kind === 'file') delete next[step.persistKey]
            return next
          })
          preflightFailed = true
          return
        }

        const classification = classifySql(sqlText)
        newlyLoaded[step.runKey] = { sql: sqlText, classification }
        prepared.push({ step, sql: sqlText, classification, fileMtimeMs: stepFileMtimeMs })
      }

      if (Object.keys(newlyLoaded).length > 0) {
        setLoadedSqlMap((prev) => ({ ...prev, ...newlyLoaded }))
      }
    } finally {
      setPreparingPipeline(false)
      if (preflightFailed) {
        setLockedPipelineTarget(null)
      }
    }

    const hasWriteOrDdl = prepared.some((p) => !p.classification.read_only_allowed)
    if (activeTarget.is_prod || hasWriteOrDdl) {
      setLockedPipelineTarget(null)
      setBatchConfirmState({ target: activeTarget, prepared })
      return
    }

    await executePreparedPipeline(activeTarget, prepared, false)
  }

  const handleStopPipeline = () => {
    pipelineAbortedRef.current = true
    const currentRunKey = activePipelineRunKeyRef.current
    if (currentRunKey) {
      sqlExec.cancelRun(currentRunKey)
    }
  }

  const handleConfirmBatch = () => {
    if (!batchConfirmState) return
    const { target, prepared } = batchConfirmState
    setBatchConfirmState(null)
    void executePreparedPipeline(target, prepared, true)
  }

  const handleChangeBatchTarget = (targetId: string) => {
    const nextTarget = sqlExec.targets.find((t) => t.id === targetId)
    if (!nextTarget) return
    sqlExec.selectTarget(targetId)
    setBatchConfirmState((curr) => (curr ? { ...curr, target: nextTarget } : null))
  }

  const buildSummaryText = () =>
    formatRunbookSummaryMarkdown({
      items: summaryItems,
      activeTarget,
    })

  const handleSendSummary = () => {
    if (!session || executedOrSkippedCount === 0) return
    const handled = dispatchSendToComposer({
      agentId: session.agent_id,
      sessionId: session.id,
      text: buildSummaryText(),
    })
    if (!handled) return
    setSentNotice(true)
    if (sentNoticeTimerRef.current !== null) {
      window.clearTimeout(sentNoticeTimerRef.current)
    }
    sentNoticeTimerRef.current = window.setTimeout(() => {
      sentNoticeTimerRef.current = null
      setSentNotice(false)
    }, 2000)
  }

  const handleQuoteSummary = () => {
    if (!session || executedOrSkippedCount === 0) return
    dispatchQuoteToComposer({
      agentId: session.agent_id,
      sessionId: session.id,
      text: buildSummaryText(),
    })
  }

  const batchConfirmRequest: SqlBatchConfirmRequest | null = useMemo(() => {
    if (!batchConfirmState) return null
    const confirmSteps: SqlBatchConfirmStep[] = batchConfirmState.prepared.map((item) => ({
      order: item.step.order,
      runKey: item.step.runKey,
      label: item.step.label,
      sourceKind: item.step.kind,
      sourcePath: item.step.sourcePath,
      sql: item.sql,
      classification: item.classification,
    }))
    return {
      target: batchConfirmState.target,
      steps: confirmSteps,
    }
  }, [batchConfirmState])

  const progressTone =
    failedCount > 0
      ? 'is-error'
      : anyRunning
        ? 'is-running'
        : succeededCount === steps.length
          ? 'is-ok'
          : 'is-idle'

  return (
    <section
      className={`sql-runbook-card${collapsed ? ' is-collapsed' : ''}`}
      aria-label={`交付执行清单 · ${steps.length} 步 SQL`}
    >
      <div className="sql-runbook-header">
        <div className="sql-runbook-header-left">
          <button
            type="button"
            className="sql-runbook-collapse-btn"
            onClick={() => setCollapsed((v) => !v)}
            aria-expanded={!collapsed}
            aria-label={collapsed ? '展开交付执行清单' : '收起交付执行清单'}
          >
            {collapsed ? (
              <IconChevronRight size={14} aria-hidden="true" />
            ) : (
              <IconChevronDown size={14} aria-hidden="true" />
            )}
            <IconListCheck size={14} aria-hidden="true" className="sql-runbook-title-icon" />
            <span className="sql-runbook-title">交付执行清单 · {steps.length} 步 SQL</span>
          </button>

          <span className={`sql-runbook-progress-pill ${progressTone}`}>
            已完成 {succeededCount}/{steps.length}
          </span>
        </div>

        <div className="sql-runbook-header-right">
          {sqlExec.targets.length > 0 ? (
            <Menu position="bottom-end" shadow="md" width={260} withinPortal disabled={targetLocked}>
              <Menu.Target>
                <button
                  type="button"
                  className={`inline-sql-target-btn${isProd ? ' is-prod' : ''}`}
                  disabled={targetLocked}
                  onClick={(e) => e.stopPropagation()}
                  aria-label={`清单目标数据库：${targetLabel}${isProd ? '（生产环境）' : ''}`}
                  title={
                    targetLocked
                      ? `流水线执行中，目标已锁定为 ${targetLabel}${isProd ? ' [PROD]' : ''}`
                      : `目标数据库：${targetLabel}${isProd ? ' [PROD]' : ''}\n点击切换或管理本项目数据库`
                  }
                >
                  <IconDatabase size={12} aria-hidden="true" style={{ flexShrink: 0 }} />
                  <span className="inline-sql-target-label">{targetLabel}</span>
                  {isProd && <span className="inline-sql-prod-badge">PROD</span>}
                  <IconChevronDown size={11} aria-hidden="true" style={{ flexShrink: 0, opacity: 0.7 }} />
                </button>
              </Menu.Target>
              <Menu.Dropdown onClick={(e) => e.stopPropagation()}>
                <Menu.Label>本项目已关联数据库</Menu.Label>
                {sqlExec.targets.map((target) => {
                  const selected = displayTarget?.id === target.id
                  return (
                    <Menu.Item
                      key={target.id}
                      disabled={targetLocked}
                      leftSection={selected ? <IconCheck size={14} /> : <IconDatabase size={14} />}
                      rightSection={target.is_prod ? <span className="inline-sql-prod-badge">PROD</span> : undefined}
                      onClick={() => {
                        if (!targetLocked) sqlExec.selectTarget(target.id)
                      }}
                    >
                      {formatTargetLabel(target)}
                    </Menu.Item>
                  )
                })}
                <Menu.Divider />
                <Menu.Item
                  disabled={targetLocked}
                  leftSection={<IconSettings size={14} />}
                  onClick={() => {
                    if (!targetLocked) sqlExec.setBindModalOpened(true)
                  }}
                >
                  管理项目数据库关联…
                </Menu.Item>
              </Menu.Dropdown>
            </Menu>
          ) : (
            <button
              type="button"
              className="inline-sql-target-btn"
              disabled={targetLocked}
              onClick={() => {
                if (!targetLocked) sqlExec.setBindModalOpened(true)
              }}
              aria-label="关联项目数据库"
            >
              <IconDatabase size={12} aria-hidden="true" />
              <span className="inline-sql-target-label">关联数据库</span>
            </button>
          )}

          {pipelineRunning ? (
            <button
              type="button"
              className="sql-runbook-pipeline-btn is-running"
              onClick={handleStopPipeline}
            >
              <IconLoader2 size={12} className="astrorder-spin" aria-hidden="true" />
              <IconPlayerStop size={11} aria-hidden="true" />
              <span>停止流水线</span>
            </button>
          ) : (
            <button
              type="button"
              className={`sql-runbook-pipeline-btn${isProd ? ' is-prod' : ''}`}
              disabled={preparingPipeline || runnableSteps.length === 0}
              onClick={() => void handleStartPipeline()}
              title={
                runnableSteps.length === 0
                  ? '所有步骤均已完成或跳过'
                  : `按顺序依次执行剩余 ${runnableSteps.length} 步 SQL（遇错立即中止）`
              }
            >
              {preparingPipeline ? (
                <IconLoader2 size={12} className="astrorder-spin" aria-hidden="true" />
              ) : (
                <IconPlayerPlay size={11} aria-hidden="true" />
              )}
              <span>
                {preparingPipeline
                  ? '读取 SQL…'
                  : runnableSteps.length === 0
                    ? '全部已完成'
                    : '按序串行执行'}
              </span>
            </button>
          )}
        </div>
      </div>

      {!collapsed && (
        <>
          <div className="sql-runbook-steps" role="list" aria-label="SQL 执行步骤清单">
            {summaryItems.map(({ step, status, persisted, liveRun, isStale, currentFileMtimeMs }) => {
              const { risk, estimated } = getStepRisk(step)
              const isReadOnly = risk === 'read_only'
              const isDestructive = risk === 'destructive'
              const isExpanded = Boolean(expandedSteps[step.persistKey])
              const loaded = loadedSqlMap[step.runKey]
              const previewSql = liveRun?.sql || loaded?.sql || step.sql
              const canExpand = Boolean(liveRun || persisted?.error || previewSql)
              const showStaleBadge = status === 'pending' && isStale
              const mtimeLabel = formatSqlFileMtimeLabel(currentFileMtimeMs)

              return (
                <div
                  key={step.persistKey}
                  className={`sql-runbook-step is-${status}${showStaleBadge ? ' is-stale' : ''}`}
                  role="listitem"
                  data-step-order={step.order}
                  data-step-status={status}
                  data-step-stale={showStaleBadge ? 'true' : undefined}
                >
                  <div className="sql-runbook-step-row">
                    <label className="sql-runbook-check-wrap">
                      <input
                        type="checkbox"
                        className="sql-runbook-checkbox"
                        checked={status === 'succeeded'}
                        disabled={status === 'running' || pipelineRunning}
                        aria-label={`标记步骤 ${step.order} ${step.label} 为已完成`}
                        onChange={() => toggleCheckbox(step, status)}
                      />
                    </label>

                    <span className="sql-runbook-step-index">{step.order}.</span>

                    <span
                      className={`sql-runbook-status-badge is-${showStaleBadge ? 'stale' : status}`}
                      title={
                        showStaleBadge
                          ? `SQL 文件已更新${mtimeLabel ? `（${mtimeLabel}）` : ''}，与上次执行版本不同，需重新执行`
                          : undefined
                      }
                    >
                      {status === 'running' && (
                        <IconLoader2 size={11} className="astrorder-spin" aria-hidden="true" />
                      )}
                      {status === 'succeeded' && <IconCheck size={11} aria-hidden="true" />}
                      {status === 'failed' && <IconAlertCircle size={11} aria-hidden="true" />}
                      {showStaleBadge && <IconRotateClockwise size={11} aria-hidden="true" />}
                      <span>
                        {showStaleBadge
                          ? '已更新'
                          : status === 'pending'
                            ? '待执行'
                            : status === 'running'
                              ? '执行中'
                              : status === 'succeeded'
                                ? '已通过'
                                : status === 'failed'
                                  ? '失败'
                                  : status === 'skipped'
                                    ? '已跳过'
                                    : '未执行'}
                      </span>
                    </span>

                    <div
                      className="sql-runbook-step-main"
                      title={
                        step.kind === 'file'
                          ? step.sourcePath || step.displayPath || step.label
                          : step.sql || step.label
                      }
                    >
                      {step.kind === 'file' ? (
                        <IconFileCode size={13} aria-hidden="true" className="sql-runbook-step-kind-icon" />
                      ) : (
                        <IconCode size={13} aria-hidden="true" className="sql-runbook-step-kind-icon" />
                      )}
                      <span className="sql-runbook-step-label">{step.label}</span>
                      {step.subtitle && (
                        <span className="sql-runbook-step-subtitle">{step.subtitle}</span>
                      )}
                    </div>

                    <span
                      className={`sql-runbook-safety-badge ${
                        isReadOnly
                          ? 'is-readonly'
                          : isDestructive
                            ? 'is-destructive'
                            : 'is-write'
                      }`}
                      title={
                        estimated
                          ? '基于文件名预估，执行前将读取完整 SQL 进行安全校验'
                          : isReadOnly
                            ? '纯只读 SQL'
                            : '包含写入、事务或 DDL 语句，执行前需确认'
                      }
                    >
                      {isReadOnly ? '只读' : '写/DDL'}
                    </span>

                    {persisted?.summaryText &&
                      status !== 'pending' &&
                      status !== 'running' &&
                      status !== 'halted' &&
                      status !== 'skipped' && (
                      <span
                        className={`sql-runbook-step-metric${status === 'failed' ? ' is-error' : ''}`}
                        title={persisted.error || persisted.summaryText}
                      >
                        {truncateSingleLine(persisted.error || persisted.summaryText, 48)}
                      </span>
                    )}

                    <div className="sql-runbook-step-actions">
                      {status !== 'running' && status !== 'succeeded' && (
                        <button
                          type="button"
                          className="sql-runbook-mini-btn"
                          disabled={pipelineRunning}
                          onClick={() => toggleSkip(step, status)}
                          aria-label={
                            status === 'skipped'
                              ? `恢复步骤 ${step.order}：${step.label}`
                              : `跳过步骤 ${step.order}：${step.label}`
                          }
                          title={status === 'skipped' ? '恢复到待执行队列' : '跳过此步骤'}
                        >
                          <IconPlayerSkipForward size={11} aria-hidden="true" />
                          <span>{status === 'skipped' ? '恢复' : '跳过'}</span>
                        </button>
                      )}

                      {canExpand && (
                        <button
                          type="button"
                          className={`sql-runbook-mini-btn${isExpanded ? ' is-active' : ''}`}
                          onClick={() =>
                            setExpandedSteps((prev) => ({
                              ...prev,
                              [step.persistKey]: !prev[step.persistKey],
                            }))
                          }
                          aria-expanded={isExpanded}
                          aria-label={`${isExpanded ? '收起' : '展开'}步骤 ${step.order} 详情`}
                        >
                          {isExpanded ? (
                            <IconChevronDown size={11} aria-hidden="true" />
                          ) : (
                            <IconChevronRight size={11} aria-hidden="true" />
                          )}
                          <span>详情</span>
                        </button>
                      )}

                      {status === 'running' ? (
                        <button
                          type="button"
                          className="sql-runbook-mini-btn is-running"
                          onClick={() => sqlExec.cancelRun(step.runKey)}
                          aria-label={`取消步骤 ${step.order}：${step.label}`}
                        >
                          <IconPlayerStop size={11} aria-hidden="true" />
                          <span>取消</span>
                        </button>
                      ) : (
                        <button
                          type="button"
                          className={`sql-runbook-mini-btn is-run${isProd ? ' is-prod' : ''}`}
                          disabled={pipelineRunning || preparingPipeline}
                          onClick={() => handleRunSingleStep(step)}
                          aria-label={`执行步骤 ${step.order}：${step.label}`}
                          title={`单独执行步骤 ${step.order}：${step.label}`}
                        >
                          <IconPlayerPlay size={10} aria-hidden="true" />
                          <span>{status === 'succeeded' || status === 'failed' ? '重跑' : '执行'}</span>
                        </button>
                      )}
                    </div>
                  </div>

                  {isExpanded && (
                    <div className="sql-runbook-step-detail">
                      {liveRun ? (
                        <InlineSqlResultCard
                          record={liveRun}
                          session={session}
                          onCancel={() => sqlExec.cancelRun(liveRun.id)}
                          onClose={() =>
                            setExpandedSteps((prev) => ({ ...prev, [step.persistKey]: false }))
                          }
                          onOpenInDbx={
                            hasDatabaseTool && session
                              ? () => {
                                  if (step.kind === 'file' && step.sourcePath) {
                                    void openSqlFileInDatabaseTool({
                                      path: step.sourcePath,
                                      session,
                                    })
                                  } else if (liveRun.sql) {
                                    openSqlSnippetInDatabaseTool({ sql: liveRun.sql, session })
                                  }
                                }
                              : undefined
                          }
                        />
                      ) : persisted?.error ? (
                        <div className="inline-sql-error-box">{persisted.error}</div>
                      ) : previewSql ? (
                        <pre className="sql-runbook-sql-preview">
                          <code>{previewSql}</code>
                        </pre>
                      ) : null}
                    </div>
                  )}
                </div>
              )
            })}
          </div>

          <div className="sql-runbook-footer">
            <div className="sql-runbook-footer-hint">
              {haltedCount > 0 ? (
                <span className="sql-runbook-hint-error">
                  前置步骤失败，已中止后续 {haltedCount} 步
                </span>
              ) : preparingPipeline ? (
                <span>正在读取并校验待执行 SQL 文件…</span>
              ) : pipelineRunning ? (
                <span>正在按序串行执行，遇错将自动中止…</span>
              ) : (
                <span>串行执行，任一步骤失败立即中止</span>
              )}
              {executedOrSkippedCount > 0 && !anyRunning && (
                <button
                  type="button"
                  className="sql-runbook-reset-btn"
                  onClick={resetProgress}
                  title="清空当前清单的执行勾选记录"
                >
                  <IconRotateClockwise size={11} aria-hidden="true" />
                  <span>重置进度</span>
                </button>
              )}
            </div>

            {session && (
              <div className="sql-runbook-footer-actions">
                <button
                  type="button"
                  className="inline-sql-action-btn"
                  disabled={executedOrSkippedCount === 0}
                  onClick={handleQuoteSummary}
                  title={
                    executedOrSkippedCount === 0
                      ? '请先执行或勾选至少 1 步 SQL'
                      : '将已执行结果汇总填入输入框，便于补充说明后再发送'
                  }
                >
                  <IconMessageForward size={12} aria-hidden="true" />
                  <span>填入输入框</span>
                </button>
                <button
                  type="button"
                  className="inline-sql-action-btn is-primary"
                  disabled={executedOrSkippedCount === 0}
                  onClick={handleSendSummary}
                  title={
                    executedOrSkippedCount === 0
                      ? '请先执行或勾选至少 1 步 SQL'
                      : '一键将已执行的 SQL 结果汇总发回当前会话'
                  }
                >
                  {sentNotice ? (
                    <IconCheck size={12} aria-hidden="true" />
                  ) : (
                    <IconSend size={12} aria-hidden="true" />
                  )}
                  <span>{sentNotice ? '已回告会话' : '汇总已执行结果回告会话'}</span>
                </button>
              </div>
            )}
          </div>
        </>
      )}

      {batchConfirmRequest && (
        <SqlBatchConfirmModal
          request={batchConfirmRequest}
          targets={sqlExec.targets}
          executing={pipelineRunning}
          onChangeTarget={handleChangeBatchTarget}
          onCancel={() => setBatchConfirmState(null)}
          onConfirm={handleConfirmBatch}
        />
      )}
    </section>
  )
}
