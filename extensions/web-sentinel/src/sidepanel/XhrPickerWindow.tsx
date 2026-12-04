import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { buildSmartXhrUrlPattern, inspectJsonForMonitor } from '../shared/api_replay'
import { extractJsonPath } from '../shared/engine'
import type {
  CapturedXhrArrayCandidate,
  CapturedXhrEntry,
  PickedXhrSelection,
  RecordedXhrRequest,
} from '../shared/types'
import { BroadcastIcon, CheckIcon, RadarIcon, RefreshIcon, SearchIcon, TrashIcon, TreeIcon } from './icons'

export const PICKED_XHR_STORAGE_KEY = 'ws_picked_xhr_v1'

type DetailTab = 'preview' | 'fields' | 'payload' | 'headers' | 'raw'
type FilterKind = 'all' | 'array' | 'POST' | 'GET'

function formatDevToolsName(rawUrl: string): { name: string; dir: string } {
  try {
    const u = new URL(rawUrl)
    const segs = u.pathname.split('/').filter(Boolean)
    const last = segs.length > 0 ? segs[segs.length - 1] : '/'
    const dir = segs.length > 1 ? '/' + segs.slice(0, -1).join('/') + '/' : '/'
    return { name: `${last}${u.search}`, dir }
  } catch {
    return { name: rawUrl, dir: '' }
  }
}

function formatHost(rawUrl: string): string {
  try {
    return new URL(rawUrl).host
  } catch {
    return ''
  }
}

function formatBytes(n?: number): string {
  if (!n || n <= 0) return '—'
  if (n < 1024) return `${n} B`
  return `${(n / 1024).toFixed(1)} KB`
}

function formatTime(ts: number): string {
  const d = new Date(ts)
  const p = (v: number) => String(v).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

function summarizeValue(val: unknown): string {
  if (val === null) return 'null'
  if (val === undefined) return 'undefined'
  if (typeof val === 'string') return `"${val.length > 60 ? val.slice(0, 60) + '…' : val}"`
  if (typeof val === 'number' || typeof val === 'boolean') return String(val)
  if (Array.isArray(val)) return `Array(${val.length})`
  if (typeof val === 'object') {
    const entries = Object.entries(val as Record<string, unknown>)
    if (entries.length === 0) return '{}'
    const preview = entries
      .slice(0, 3)
      .map(([k, v]) => {
        if (v === null) return `${k}: null`
        if (typeof v === 'string') return `${k}: "${v.length > 18 ? v.slice(0, 18) + '…' : v}"`
        if (typeof v === 'number' || typeof v === 'boolean') return `${k}: ${v}`
        if (Array.isArray(v)) return `${k}: [..${v.length}]`
        return `${k}: {…}`
      })
      .join(', ')
    return `{${preview}${entries.length > 3 ? ', …' : ''}}`
  }
  return String(val)
}

function isObjectArray(val: unknown): val is Array<Record<string, unknown>> {
  return (
    Array.isArray(val) &&
    val.length > 0 &&
    val.some((item) => item !== null && typeof item === 'object' && !Array.isArray(item))
  )
}

function computeAncestorExpandPaths(targetPath: string, includeFirstItem = true): Set<string> {
  const set = new Set<string>(['$root'])
  const clean = (targetPath || '').replace(/^\$\.?/, '').trim()
  if (!clean) return set
  const parts = clean.split('.').filter(Boolean)
  let acc = ''
  for (const part of parts) {
    acc = acc ? `${acc}.${part}` : part
    set.add(acc)
  }
  if (includeFirstItem && acc) {
    set.add(`${acc}[0]`)
  }
  return set
}

function computeDepthExpandPaths(data: unknown, maxDepth: number): Set<string> {
  const set = new Set<string>(['$root'])
  const walk = (node: unknown, path: string, depth: number) => {
    if (depth >= maxDepth || node === null || typeof node !== 'object') return
    if (Array.isArray(node)) {
      const limit = Math.min(node.length, 3)
      for (let i = 0; i < limit; i++) {
        const childPath = `${path}[${i}]`
        if (node[i] && typeof node[i] === 'object') {
          set.add(childPath)
          walk(node[i], childPath, depth + 1)
        }
      }
      return
    }
    for (const [k, v] of Object.entries(node as Record<string, unknown>)) {
      if (v && typeof v === 'object') {
        const childPath = path ? `${path}.${k}` : k
        set.add(childPath)
        walk(v, childPath, depth + 1)
      }
    }
  }
  walk(data, '', 0)
  return set
}

interface JsonTreeNodeProps {
  label?: string
  value: unknown
  nodeKeyPath: string
  enclosingArrayPath: string | null
  relFieldPath: string | null
  depth: number
  expanded: Set<string>
  onToggleExpand: (keyPath: string) => void
  pickedPathKind: 'array' | 'scalar' | 'custom'
  pickedJsonPath: string
  pickedFields: string[]
  onPickArray: (arrayPath: string) => void
  onToggleArrayField: (arrayPath: string, fieldRelPath: string) => void
  onPickScalar: (scalarPath: string, isNumeric: boolean) => void
}

function JsonTreeNode({
  label,
  value,
  nodeKeyPath,
  enclosingArrayPath,
  relFieldPath,
  depth,
  expanded,
  onToggleExpand,
  pickedPathKind,
  pickedJsonPath,
  pickedFields,
  onPickArray,
  onToggleArrayField,
  onPickScalar,
}: JsonTreeNodeProps) {
  const isObj = value !== null && typeof value === 'object'
  const isArr = Array.isArray(value)
  const isOpen = expanded.has(nodeKeyPath)
  const cleanJsonPath = nodeKeyPath === '$root' ? '$' : nodeKeyPath

  const arrSelectable = isObj && isArr && isObjectArray(value)
  const isSelectedArray = pickedPathKind === 'array' && pickedJsonPath === cleanJsonPath
  const isSelectedScalar = !isObj && pickedPathKind === 'scalar' && pickedJsonPath === cleanJsonPath
  const canPickAsArrayField = !isObj && enclosingArrayPath !== null && relFieldPath !== null && relFieldPath !== ''
  const isFieldChecked =
    canPickAsArrayField &&
    pickedPathKind === 'array' &&
    pickedJsonPath === enclosingArrayPath &&
    pickedFields.includes(relFieldPath!)

  const renderPrimitive = (v: unknown) => {
    if (v === null) return <span className="jt-null">null</span>
    if (typeof v === 'string') return <span className="jt-str">"{v}"</span>
    if (typeof v === 'number') return <span className="jt-num">{String(v)}</span>
    if (typeof v === 'boolean') return <span className="jt-bool">{String(v)}</span>
    return <span className="jt-null">{String(v)}</span>
  }

  const children = useMemo(() => {
    if (!isObj || !isOpen) return null
    if (isArr) {
      const arr = value as unknown[]
      const maxRender = 50
      const slice = arr.slice(0, maxRender)
      const parentArrPath = arrSelectable ? cleanJsonPath : enclosingArrayPath
      return (
        <>
          {slice.map((item, idx) => (
            <JsonTreeNode
              key={idx}
              label={String(idx)}
              value={item}
              nodeKeyPath={`${nodeKeyPath === '$root' ? '' : nodeKeyPath}[${idx}]`}
              enclosingArrayPath={parentArrPath}
              relFieldPath={arrSelectable ? '' : relFieldPath}
              depth={depth + 1}
              expanded={expanded}
              onToggleExpand={onToggleExpand}
              pickedPathKind={pickedPathKind}
              pickedJsonPath={pickedJsonPath}
              pickedFields={pickedFields}
              onPickArray={onPickArray}
              onToggleArrayField={onToggleArrayField}
              onPickScalar={onPickScalar}
            />
          ))}
          {arr.length > maxRender && (
            <div className="jt-row" style={{ paddingLeft: (depth + 1) * 16 + 18 }}>
              <span className="jt-summary">… 其余 {arr.length - maxRender} 条已折叠（监控时会全量处理 {arr.length} 条）</span>
            </div>
          )}
        </>
      )
    }

    const entries = Object.entries(value as Record<string, unknown>)
    return entries.map(([k, v]) => {
      const nextKeyPath = nodeKeyPath === '$root' ? k : `${nodeKeyPath}.${k}`
      const nextRel = enclosingArrayPath !== null ? (relFieldPath ? `${relFieldPath}.${k}` : k) : null
      return (
        <JsonTreeNode
          key={k}
          label={k}
          value={v}
          nodeKeyPath={nextKeyPath}
          enclosingArrayPath={enclosingArrayPath}
          relFieldPath={nextRel}
          depth={depth + 1}
          expanded={expanded}
          onToggleExpand={onToggleExpand}
          pickedPathKind={pickedPathKind}
          pickedJsonPath={pickedJsonPath}
          pickedFields={pickedFields}
          onPickArray={onPickArray}
          onToggleArrayField={onToggleArrayField}
          onPickScalar={onPickScalar}
        />
      )
    })
  }, [
    isObj,
    isOpen,
    isArr,
    value,
    arrSelectable,
    cleanJsonPath,
    enclosingArrayPath,
    relFieldPath,
    nodeKeyPath,
    depth,
    expanded,
    onToggleExpand,
    pickedPathKind,
    pickedJsonPath,
    pickedFields,
    onPickArray,
    onToggleArrayField,
    onPickScalar,
  ])

  return (
    <div>
      <div
        className={`jt-row ${isSelectedArray || isFieldChecked || isSelectedScalar ? 'is-picked' : ''}`}
        style={{ paddingLeft: depth * 16 + 6 }}
      >
        {isObj ? (
          <button
            type="button"
            className="jt-toggle"
            onClick={() => onToggleExpand(nodeKeyPath)}
            title={isOpen ? '折叠' : '展开'}
          >
            {isOpen ? '▼' : '▶'}
          </button>
        ) : (
          <span className="jt-spacer" />
        )}

        <div
          className="jt-main"
          onClick={() => {
            if (isObj) onToggleExpand(nodeKeyPath)
          }}
        >
          {label !== undefined && (
            <>
              <span className="jt-key">{label}</span>
              <span className="jt-colon">: </span>
            </>
          )}
          {isObj ? (
            <span className="jt-summary">
              {isArr ? `Array(${(value as unknown[]).length}) ` : ''}
              {!isOpen ? summarizeValue(value) : isArr ? '[' : '{'}
            </span>
          ) : (
            renderPrimitive(value)
          )}
          {isSelectedArray && <span className="jt-loop-tag">循环数据源</span>}
        </div>

        {/* Tactile Inline Picker Action Buttons */}
        <div className="jt-actions">
          {arrSelectable && (
            <button
              type="button"
              className={`jt-act-btn ${isSelectedArray ? 'is-active' : ''}`}
              onClick={() => onPickArray(cleanJsonPath)}
            >
              {isSelectedArray ? '✓ 已选监控数组' : '选此数组'}
            </button>
          )}
          {canPickAsArrayField && (
            <button
              type="button"
              className={`jt-act-btn ${isFieldChecked ? 'is-active' : ''}`}
              onClick={() => onToggleArrayField(enclosingArrayPath!, relFieldPath!)}
            >
              {isFieldChecked ? '✓ 已选字段' : '+ 选此字段'}
            </button>
          )}
          {!isObj && enclosingArrayPath === null && nodeKeyPath !== '$root' && (
            <button
              type="button"
              className={`jt-act-btn ${isSelectedScalar ? 'is-active' : ''}`}
              onClick={() =>
                onPickScalar(cleanJsonPath, typeof value === 'number' || /^-?\d+(\.\d+)?$/.test(String(value)))
              }
            >
              {isSelectedScalar ? '✓ 已选监控值' : '监控此值'}
            </button>
          )}
        </div>
      </div>
      {children}
      {isObj && isOpen && (
        <div className="jt-row" style={{ paddingLeft: depth * 16 + 22 }}>
          <span className="jt-summary">{isArr ? ']' : '}'}</span>
        </div>
      )}
    </div>
  )
}

export function XhrPickerWindow() {
  const params = useMemo(() => new URLSearchParams(window.location.search), [])
  const targetTabId = Number(params.get('tabId') || 0)
  const targetRuleId = params.get('ruleId') || ''

  const [entries, setEntries] = useState<CapturedXhrEntry[]>([])
  const [pageInfo, setPageInfo] = useState<{ url: string; title: string }>({ url: '', title: '' })
  const [loading, setLoading] = useState(false)
  const [reloading, setReloading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [search, setSearch] = useState('')
  const [filterKind, setFilterKind] = useState<FilterKind>('all')

  const [selectedId, setSelectedId] = useState<string>('')
  const [detailTab, setDetailTab] = useState<DetailTab>('preview')
  const [detailBodyText, setDetailBodyText] = useState<string>('')
  const [detailJson, setDetailJson] = useState<unknown>(null)
  const [detailLoading, setDetailLoading] = useState(false)
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(['$root']))

  const [pickedPathKind, setPickedPathKind] = useState<'array' | 'scalar' | 'custom'>('array')
  const [pickedJsonPath, setPickedJsonPath] = useState('')
  const [pickedFields, setPickedFields] = useState<string[]>([])
  const [pickedNumericScalar, setPickedNumericScalar] = useState(false)

  const searchInputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    document.title = '星序网页哨兵 · 接口抓包与字段选择器'
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault()
        searchInputRef.current?.focus()
        searchInputRef.current?.select()
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  const resolveTabId = useCallback(async (): Promise<number | null> => {
    if (targetTabId > 0) {
      try {
        const t = await chrome.tabs.get(targetTabId)
        if (t?.id && t.url && /^https?:\/\//i.test(t.url)) return t.id
      } catch {
        // fallback below
      }
    }
    const tabs = await chrome.tabs.query({ active: true })
    const httpTab = tabs.find((t) => t.id && t.url && /^https?:\/\//i.test(t.url))
    return httpTab?.id || null
  }, [targetTabId])

  const ensureContentScript = async (tabId: number) => {
    try {
      const ping = (await chrome.tabs.sendMessage(tabId, { type: 'SENTINEL_PING' }, { frameId: 0 })) as
        | { ok?: boolean; version?: number }
        | undefined
      if (ping?.ok && (ping.version || 0) >= 6) return
    } catch {
      // inject below
    }
    await chrome.scripting.executeScript({
      target: { tabId, allFrames: true },
      files: ['content/content.js'],
    })
  }

  const loadEntryDetail = useCallback(
    async (entry: CapturedXhrEntry) => {
      setSelectedId(entry.id)
      setDetailLoading(true)
      if (entry.arrayCandidates.length > 0) {
        const top = entry.arrayCandidates[0]
        setPickedPathKind('array')
        setPickedJsonPath(top.path)
        const defaults = top.fields.filter((f) => f.isPrimary).slice(0, 2).map((f) => f.key)
        setPickedFields(defaults.length > 0 ? defaults : top.fields.slice(0, 1).map((f) => f.key))
        setPickedNumericScalar(false)
        setExpanded(computeAncestorExpandPaths(top.path, true))
      } else if (entry.scalarCandidates.length > 0) {
        const sc = entry.scalarCandidates[0]
        setPickedPathKind('scalar')
        setPickedJsonPath(sc.path)
        setPickedFields([])
        setPickedNumericScalar(sc.isNumeric)
        setExpanded(computeAncestorExpandPaths(sc.path, false))
      } else {
        setPickedPathKind('custom')
        setPickedJsonPath('')
        setPickedFields([])
        setPickedNumericScalar(false)
        setExpanded(new Set(['$root']))
      }

      try {
        const tid = await resolveTabId()
        if (!tid) return
        const resp = (await chrome.tabs.sendMessage(
          tid,
          { type: 'SENTINEL_GET_XHR_DETAIL', id: entry.id },
          { frameId: 0 },
        )) as { ok?: boolean; bodyText?: string } | undefined
        const body = resp?.bodyText || entry.rawSnippet || ''
        setDetailBodyText(body)
        try {
          const parsed: unknown = JSON.parse(body)
          setDetailJson(parsed)
        } catch {
          setDetailJson(null)
        }
      } catch {
        setDetailBodyText(entry.rawSnippet || '')
        setDetailJson(null)
      } finally {
        setDetailLoading(false)
      }
    },
    [resolveTabId],
  )

  const loadEntries = useCallback(
    async (preserveSelection = false) => {
      setLoading(true)
      setError(null)
      try {
        const tid = await resolveTabId()
        if (!tid) {
          setError('未找到可抓包的网页标签页（请先打开目标 OA / 业务网页）')
          setEntries([])
          return
        }
        await ensureContentScript(tid)
        const resp = (await chrome.tabs.sendMessage(
          tid,
          { type: 'SENTINEL_GET_CAPTURED_XHRS' },
          { frameId: 0 },
        )) as
          | { ok?: boolean; entries?: CapturedXhrEntry[]; pageUrl?: string; pageTitle?: string }
          | undefined
        const list = resp?.entries || []
        setEntries(list)
        setPageInfo({ url: resp?.pageUrl || '', title: resp?.pageTitle || '' })
        if (list.length > 0 && (!preserveSelection || !list.some((e) => e.id === selectedId))) {
          const preferred = list.find((e) => e.arrayCandidates.length > 0) || list[0]
          void loadEntryDetail(preferred)
        } else if (list.length === 0) {
          setSelectedId('')
          setDetailJson(null)
          setDetailBodyText('')
        }
      } catch {
        setError('无法读取页面抓包记录，请点击右上角「重载网页抓包」重新加载目标网页')
      } finally {
        setLoading(false)
      }
    },
    [resolveTabId, selectedId, loadEntryDetail],
  )

  useEffect(() => {
    void loadEntries(false)
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  const handleReloadTargetPage = async () => {
    setReloading(true)
    setError(null)
    try {
      const tid = await resolveTabId()
      if (!tid) {
        setError('未找到可刷新的目标网页')
        return
      }
      const res = (await chrome.runtime
        .sendMessage({ type: 'SENTINEL_SILENT_RELOAD_TAB', tabId: tid })
        .catch(() => null)) as { ok?: boolean } | null
      if (!res?.ok) {
        await chrome.tabs.reload(tid)
      }
      await new Promise((r) => setTimeout(r, 3000))
      await loadEntries(false)
    } catch {
      setError('重载目标页失败，请手动刷新目标网页后再点「刷新」')
    } finally {
      setReloading(false)
    }
  }

  const handleClearEntries = async () => {
    const tid = await resolveTabId()
    if (tid) {
      await chrome.tabs.sendMessage(tid, { type: 'SENTINEL_CLEAR_CAPTURED_XHRS' }, { frameId: 0 }).catch(() => {})
    }
    setEntries([])
    setSelectedId('')
    setDetailJson(null)
    setDetailBodyText('')
  }

  const selectedEntry = useMemo(
    () => entries.find((e) => e.id === selectedId) || null,
    [entries, selectedId],
  )

  const filteredEntries = useMemo(() => {
    const q = search.trim().toLowerCase()
    return entries.filter((e) => {
      if (filterKind === 'array' && e.arrayCandidates.length === 0) return false
      if (filterKind === 'POST' && e.method !== 'POST') return false
      if (filterKind === 'GET' && e.method !== 'GET') return false
      if (q && !e.searchText.includes(q)) return false
      return true
    })
  }, [entries, filterKind, search])

  const arrayCountTotal = useMemo(() => entries.filter((e) => e.arrayCandidates.length > 0).length, [entries])

  const totalCapturedBytes = useMemo(
    () => entries.reduce((sum, e) => sum + (e.responseSize || 0), 0),
    [entries],
  )

  const inspectedLive = useMemo(() => {
    if (!detailJson) return null
    return inspectJsonForMonitor(detailJson, 8)
  }, [detailJson])

  const activeArrayCandidate: CapturedXhrArrayCandidate | null = useMemo(() => {
    if (pickedPathKind !== 'array' || !pickedJsonPath) return null
    const sourceArrs = inspectedLive?.arrayCandidates || selectedEntry?.arrayCandidates || []
    const exact = sourceArrs.find((c) => c.path === pickedJsonPath)
    if (exact) return exact
    if (detailJson) {
      const raw = extractJsonPath(detailJson, pickedJsonPath)
      if (Array.isArray(raw) && raw.length > 0) {
        const sub = inspectJsonForMonitor({ _items: raw }, 4).arrayCandidates[0]
        if (sub) return { ...sub, path: pickedJsonPath }
      }
    }
    return null
  }, [pickedPathKind, pickedJsonPath, inspectedLive, selectedEntry, detailJson])

  const firstItemPreview = useMemo(() => {
    if (pickedPathKind === 'array' && activeArrayCandidate && activeArrayCandidate.sampleItems.length > 0) {
      const row = activeArrayCandidate.sampleItems[0]
      const keys =
        pickedFields.length > 0
          ? pickedFields
          : activeArrayCandidate.fields.slice(0, 2).map((f) => f.key)
      return keys.map((k) => row[k]).filter(Boolean).join(' · ')
    }
    if (pickedPathKind === 'scalar' && pickedJsonPath && detailJson) {
      const val = extractJsonPath(detailJson, pickedJsonPath)
      if (val !== undefined && val !== null) return String(val)
    }
    return ''
  }, [pickedPathKind, activeArrayCandidate, pickedFields, pickedJsonPath, detailJson])

  const handleToggleExpand = useCallback((keyPath: string) => {
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(keyPath)) next.delete(keyPath)
      else next.add(keyPath)
      return next
    })
  }, [])

  const handlePickArrayFromTree = useCallback(
    (arrayPath: string) => {
      setPickedPathKind('array')
      setPickedJsonPath(arrayPath)
      setPickedNumericScalar(false)
      setExpanded((prev) => {
        const next = new Set(prev)
        for (const p of computeAncestorExpandPaths(arrayPath, true)) next.add(p)
        return next
      })
      const sourceArrs = inspectedLive?.arrayCandidates || selectedEntry?.arrayCandidates || []
      const match = sourceArrs.find((c) => c.path === arrayPath)
      if (match) {
        const defaults = match.fields.filter((f) => f.isPrimary).slice(0, 2).map((f) => f.key)
        setPickedFields(defaults.length > 0 ? defaults : match.fields.slice(0, 1).map((f) => f.key))
      } else {
        setPickedFields([])
      }
    },
    [inspectedLive, selectedEntry],
  )

  const handleToggleArrayFieldFromTree = useCallback((arrayPath: string, fieldRelPath: string) => {
    setPickedPathKind('array')
    setPickedNumericScalar(false)
    setPickedJsonPath((prevPath) => {
      if (prevPath !== arrayPath) {
        setPickedFields([fieldRelPath])
        return arrayPath
      }
      setPickedFields((prev) =>
        prev.includes(fieldRelPath) ? prev.filter((f) => f !== fieldRelPath) : [...prev, fieldRelPath],
      )
      return prevPath
    })
  }, [])

  const handlePickScalarFromTree = useCallback((scalarPath: string, isNumeric: boolean) => {
    setPickedPathKind('scalar')
    setPickedJsonPath(scalarPath)
    setPickedFields([])
    setPickedNumericScalar(isNumeric)
  }, [])

  const handleConfirm = async () => {
    if (!selectedEntry) return
    const smartPattern = buildSmartXhrUrlPattern(selectedEntry.url)
    const methodNorm: 'ANY' | 'GET' | 'POST' =
      selectedEntry.method === 'POST' ? 'POST' : selectedEntry.method === 'GET' ? 'GET' : 'ANY'
    const reqBlueprint: RecordedXhrRequest = {
      url: selectedEntry.url,
      method: selectedEntry.method,
      headers: selectedEntry.requestHeaders || {},
      body: selectedEntry.requestBody || '',
      capturedAt: selectedEntry.capturedAt || Date.now(),
    }
    const selection: PickedXhrSelection = {
      ruleId: targetRuleId || undefined,
      pageUrl: pageInfo.url,
      pageTitle: pageInfo.title,
      url: selectedEntry.url,
      urlPattern: smartPattern,
      method: methodNorm,
      jsonPath: pickedJsonPath.trim(),
      itemField: pickedPathKind === 'array' ? pickedFields.join(',') : '',
      pathKind: pickedPathKind,
      isNumericScalar: pickedNumericScalar,
      request: reqBlueprint,
      pickedAt: Date.now(),
    }
    await chrome.storage.local.set({ [PICKED_XHR_STORAGE_KEY]: selection })
    if (targetRuleId) {
      await chrome.runtime
        .sendMessage({
          type: 'SENTINEL_SEED_RULE_XHR',
          ruleId: targetRuleId,
          request: reqBlueprint,
        })
        .catch(() => {})
    }
    void chrome.runtime.sendMessage({ type: 'SENTINEL_XHR_PICKED', selection }).catch(() => {})
    window.close()
  }

  const prettyPayload = useMemo(() => {
    const raw = selectedEntry?.requestBody || ''
    if (!raw) return ''
    try {
      return JSON.stringify(JSON.parse(raw), null, 2)
    } catch {
      return raw
    }
  }, [selectedEntry])

  const prettyRawResponse = useMemo(() => {
    if (!detailJson) return detailBodyText.slice(0, 24000)
    try {
      return JSON.stringify(detailJson, null, 2).slice(0, 32000)
    } catch {
      return detailBodyText.slice(0, 24000)
    }
  }, [detailJson, detailBodyText])

  const pageHost = useMemo(() => formatHost(pageInfo.url), [pageInfo.url])

  return (
    <div className="xp-shell">
      {/* 1. Single-Row 48px Command Toolbar */}
      <header className="xp-topbar">
        <div className="xp-brand">
          <span className="xp-brand-icon">
            <RadarIcon size={13} />
          </span>
          <strong className="xp-brand-title">接口抓包与字段选择器</strong>
          {(pageInfo.title || pageHost) && (
            <>
              <span className="sp-vsep" />
              <span className="xp-page-pill" title={pageInfo.url}>
                <span className="sp-diode green" />
                <span>
                  {pageInfo.title ? pageInfo.title.slice(0, 14) : ''}
                  {pageInfo.title && pageHost ? ' · ' : ''}
                  {pageHost}
                </span>
              </span>
            </>
          )}
        </div>

        <div className="xp-toolbar-center">
          <div className="xp-search-wrap">
            <span className="xp-search-icon">
              <SearchIcon size={12} />
            </span>
            <input
              ref={searchInputRef}
              className="sp-input xp-search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="按接口名、字段或网页内容文字搜索…"
            />
            <kbd className="xp-kbd">⌘F</kbd>
          </div>

          <div className="xp-filters" role="group" aria-label="请求筛选">
            {(
              [
                ['all', `全部 ${entries.length}`, ''],
                ['array', `含数组 ${arrayCountTotal}`, ''],
                ['POST', 'POST', 'is-post-lbl'],
                ['GET', 'GET', 'is-get-lbl'],
              ] as Array<[FilterKind, string, string]>
            ).map(([k, lbl, cls]) => (
              <button
                key={k}
                type="button"
                className={`xp-filter-btn ${cls}${filterKind === k ? ' is-active' : ''}`}
                onClick={() => setFilterKind(k)}
              >
                {lbl}
              </button>
            ))}
          </div>
        </div>

        <div className="xp-toolbar-actions">
          <button
            type="button"
            className="sp-btn sm"
            disabled={loading || reloading}
            onClick={() => void loadEntries(true)}
          >
            <RefreshIcon size={12} /> {loading ? '读取中…' : '刷新'}
          </button>
          <button
            type="button"
            className="sp-btn orange-soft sm"
            disabled={loading || reloading}
            onClick={() => void handleReloadTargetPage()}
          >
            <BroadcastIcon size={12} /> {reloading ? '重载抓包中…' : '重载网页抓包'}
          </button>
          <button
            type="button"
            className="sp-btn sm"
            title="清空当前抓包列表"
            aria-label="清空当前抓包列表"
            onClick={() => void handleClearEntries()}
          >
            <TrashIcon size={12} />
          </button>
        </div>
      </header>

      {error && (
        <div className="sp-banner err" style={{ margin: '8px 14px 0' }}>
          {error}
        </div>
      )}

      {/* 2. Dual Split Pane */}
      <div className="xp-split">
        {/* Left Network Request List (340px) */}
        <aside className="xp-list-pane">
          <div className="xp-list-head">
            <span>接口名称 ({filteredEntries.length})</span>
            <span>结构 / 时间</span>
          </div>
          <div className="xp-list-scroll">
            {filteredEntries.length === 0 ? (
              <div className="xp-empty">
                {entries.length === 0 ? (
                  <>
                    <p style={{ margin: '0 0 6px', fontWeight: 600 }}>暂未抓到 JSON 接口</p>
                    <p className="sp-muted">
                      点击右上角「重载网页抓包」，或在原网页里点击翻页 / 切换标签触发接口后再点「刷新」。
                    </p>
                  </>
                ) : (
                  <p className="sp-muted">没有符合当前搜索或筛选条件的接口。</p>
                )}
              </div>
            ) : (
              filteredEntries.map((entry) => {
                const { name, dir } = formatDevToolsName(entry.url)
                const topArr = entry.arrayCandidates[0]
                const active = entry.id === selectedId
                return (
                  <button
                    key={entry.id}
                    type="button"
                    className={`xp-list-item ${active ? 'is-selected' : ''}`}
                    title={entry.url}
                    onClick={() => void loadEntryDetail(entry)}
                  >
                    <div className="xp-list-row1">
                      <span className={`xp-method ${entry.method === 'POST' ? 'is-post' : 'is-get'}`}>
                        {entry.method}
                      </span>
                      <span className="xp-name">{name}</span>
                      <span className="xp-time">{formatTime(entry.capturedAt)}</span>
                    </div>
                    <div className="xp-list-row2">
                      <span className="xp-dir">{dir}</span>
                      <span className="xp-meta-right">
                        {topArr ? (
                          <span className="xp-arr-badge">{topArr.count} 条数组</span>
                        ) : entry.scalarCandidates.length > 0 ? (
                          <span className="xp-scalar-badge">数值</span>
                        ) : (
                          <span>JSON 对象</span>
                        )}
                        <span>{formatBytes(entry.responseSize)}</span>
                      </span>
                    </div>
                  </button>
                )
              })
            )}
          </div>
          <div className="xp-list-foot">
            <span>抓取流量: {formatBytes(totalCapturedBytes)}</span>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
              <span className="sp-diode green" /> 自动拦截 XHR/Fetch
            </span>
          </div>
        </aside>

        {/* Right Detail Inspector */}
        <section className="xp-detail-pane">
          {!selectedEntry ? (
            <div className="xp-empty">
              <p style={{ margin: '0 0 6px', fontWeight: 600 }}>请在左侧点击任意一条接口</p>
              <p className="sp-muted">右侧将像 Chrome 控制台一样展开完整 JSON 预览树，直接点选数组与字段自动回填。</p>
            </div>
          ) : (
            <>
              <div className="xp-detail-bar">
                <div className="xp-detail-tabs" role="tablist" aria-label="响应检查面板">
                  <button
                    type="button"
                    role="tab"
                    aria-selected={detailTab === 'preview'}
                    className="xp-tab-btn"
                    onClick={() => setDetailTab('preview')}
                  >
                    <TreeIcon size={12} /> 预览 (JSON 树点选)
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={detailTab === 'fields'}
                    className="xp-tab-btn"
                    onClick={() => setDetailTab('fields')}
                  >
                    <span>快捷勾选字段</span>
                    {activeArrayCandidate && <span className="sp-count-box">{activeArrayCandidate.fields.length}</span>}
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={detailTab === 'payload'}
                    className="xp-tab-btn"
                    onClick={() => setDetailTab('payload')}
                  >
                    请求负载
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={detailTab === 'headers'}
                    className="xp-tab-btn"
                    onClick={() => setDetailTab('headers')}
                  >
                    请求标头
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={detailTab === 'raw'}
                    className="xp-tab-btn"
                    onClick={() => setDetailTab('raw')}
                  >
                    原始响应
                  </button>
                </div>

                <div className="xp-status-pill">
                  <span>状态码:</span>
                  <span className={`xp-status-code${selectedEntry.status >= 400 ? ' is-err' : ''}`}>
                    {selectedEntry.status || 200} {selectedEntry.status >= 200 && selectedEntry.status < 300 ? 'OK' : ''}
                  </span>
                </div>
              </div>

              <div className="xp-detail-body">
                {detailTab === 'preview' && (
                  <>
                    <div className="xp-tree-bar">
                      <div className="xp-tree-jumps">
                        <span className="sp-muted">候选数据区:</span>
                        {(inspectedLive?.arrayCandidates || selectedEntry.arrayCandidates).map((c) => {
                          const isAct = pickedPathKind === 'array' && pickedJsonPath === c.path
                          const shortLabel = c.path.split('.').pop() || c.path
                          return (
                            <button
                              key={c.path}
                              type="button"
                              className={`xp-jump-chip ${isAct ? 'is-active' : ''}`}
                              title={c.path}
                              onClick={() => handlePickArrayFromTree(c.path)}
                            >
                              {isAct && <span className="sp-diode orange" />}
                              <span>
                                {shortLabel} ({c.count}条)
                              </span>
                            </button>
                          )
                        })}
                        {(inspectedLive?.scalarCandidates || selectedEntry.scalarCandidates).slice(0, 3).map((s) => {
                          const isAct = pickedPathKind === 'scalar' && pickedJsonPath === s.path
                          const shortLabel = s.path.split('.').pop() || s.path
                          return (
                            <button
                              key={s.path}
                              type="button"
                              className={`xp-jump-chip ${isAct ? 'is-active' : ''}`}
                              title={s.path}
                              onClick={() => handlePickScalarFromTree(s.path, s.isNumeric)}
                            >
                              {isAct && <span className="sp-diode orange" />}
                              <span>
                                {shortLabel} = {s.value.slice(0, 14)}
                              </span>
                            </button>
                          )
                        })}
                      </div>
                      <div className="sp-row" style={{ gap: 8, flexShrink: 0 }}>
                        <button
                          type="button"
                          className="sp-flat-act"
                          onClick={() => setExpanded(computeDepthExpandPaths(detailJson, 4))}
                        >
                          展开 4 层
                        </button>
                        <span className="sp-vsep" />
                        <button
                          type="button"
                          className="sp-flat-act"
                          onClick={() => setExpanded(new Set(['$root']))}
                        >
                          折叠全部
                        </button>
                      </div>
                    </div>

                    {detailLoading ? (
                      <div className="xp-empty">正在加载完整 JSON 响应…</div>
                    ) : detailJson !== null ? (
                      <div className="jt-container">
                        <JsonTreeNode
                          value={detailJson}
                          nodeKeyPath="$root"
                          enclosingArrayPath={isObjectArray(detailJson) ? '$' : null}
                          relFieldPath={isObjectArray(detailJson) ? '' : null}
                          depth={0}
                          expanded={expanded}
                          onToggleExpand={handleToggleExpand}
                          pickedPathKind={pickedPathKind}
                          pickedJsonPath={pickedJsonPath}
                          pickedFields={pickedFields}
                          onPickArray={handlePickArrayFromTree}
                          onToggleArrayField={handleToggleArrayFieldFromTree}
                          onPickScalar={handlePickScalarFromTree}
                        />
                      </div>
                    ) : (
                      <pre className="sp-xhr-raw" style={{ maxHeight: 'none', flex: 1 }}>
                        {detailBodyText || '(空响应)'}
                      </pre>
                    )}
                  </>
                )}

                {detailTab === 'fields' && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
                    {!activeArrayCandidate ? (
                      <div className="xp-empty">
                        <p style={{ margin: '0 0 6px', fontWeight: 600 }}>当前未选中数组路径</p>
                        <p className="sp-muted">切回「预览 (JSON 树点选)」展开节点并点击「选此数组」或「监控此值」。</p>
                      </div>
                    ) : (
                      <>
                        <div className="sp-row-between">
                          <strong style={{ fontSize: 13.5 }}>
                            数组路径 <code className="sp-mono">{activeArrayCandidate.path}</code>（共 {activeArrayCandidate.count} 条）— 勾选需要监控推送的字段
                          </strong>
                          {pickedFields.length > 0 && (
                            <button type="button" className="sp-flat-act is-danger" onClick={() => setPickedFields([])}>
                              清空已选
                            </button>
                          )}
                        </div>
                        <div className="xp-field-grid">
                          {activeArrayCandidate.fields.map((f) => {
                            const checked = pickedFields.includes(f.key)
                            return (
                              <label key={f.key} className={`sp-xhr-field-chip ${checked ? 'is-checked' : ''}`}>
                                <input
                                  type="checkbox"
                                  checked={checked}
                                  onChange={() =>
                                    setPickedFields((prev) =>
                                      prev.includes(f.key) ? prev.filter((x) => x !== f.key) : [...prev, f.key],
                                    )
                                  }
                                />
                                <div style={{ minWidth: 0, flex: 1 }}>
                                  <div className="sp-row" style={{ gap: 5 }}>
                                    <strong className="sp-mono">{f.key}</strong>
                                    {f.isPrimary && <span className="sp-pill orange">推荐</span>}
                                  </div>
                                  <div
                                    className="sp-muted"
                                    style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                                    title={f.sample}
                                  >
                                    {f.sample || '(首条为空)'}
                                  </div>
                                </div>
                              </label>
                            )
                          })}
                        </div>
                        <div className="sp-xhr-preview">
                          <strong>实时摘要预览（新增条目对比与推送格式）：</strong>
                          {activeArrayCandidate.sampleItems.slice(0, 6).map((row, i) => {
                            const keys =
                              pickedFields.length > 0
                                ? pickedFields
                                : activeArrayCandidate.fields.slice(0, 2).map((f) => f.key)
                            const line = keys.map((k) => row[k]).filter(Boolean).join(' · ')
                            return (
                              <div key={i}>
                                {i + 1}. {line || '(所选字段为空)'}
                              </div>
                            )
                          })}
                        </div>
                      </>
                    )}
                  </div>
                )}

                {detailTab === 'payload' && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                    <div className="sp-action-box">
                      <strong style={{ fontSize: 13 }}>请求地址（含 Query 参数）</strong>
                      <div className="sp-xhr-url">{selectedEntry.url}</div>
                    </div>
                    <div className="sp-action-box">
                      <strong style={{ fontSize: 13 }}>请求体（Request Body / GraphQL 负载）</strong>
                      <pre className="sp-xhr-raw" style={{ maxHeight: 420 }}>
                        {prettyPayload || '(无请求体 — GET 请求或空 Body)'}
                      </pre>
                    </div>
                  </div>
                )}

                {detailTab === 'headers' && (
                  <div className="sp-action-box" style={{ gap: 6 }}>
                    <strong style={{ fontSize: 13 }}>常规信息</strong>
                    <div className="xp-kv">
                      <span>请求 URL</span>
                      <code>{selectedEntry.url}</code>
                    </div>
                    <div className="xp-kv">
                      <span>请求方法</span>
                      <code>{selectedEntry.method}</code>
                    </div>
                    <div className="xp-kv">
                      <span>状态代码</span>
                      <code>{selectedEntry.status}</code>
                    </div>
                    <div className="xp-kv">
                      <span>智能匹配规则</span>
                      <code>{buildSmartXhrUrlPattern(selectedEntry.url)}</code>
                    </div>
                    <div className="sp-divider" />
                    <strong style={{ fontSize: 13 }}>已录制的请求头（回放时自动携带）</strong>
                    {Object.entries(selectedEntry.requestHeaders || {}).length === 0 ? (
                      <span className="sp-muted">（使用浏览器默认 Cookie 与 Origin）</span>
                    ) : (
                      Object.entries(selectedEntry.requestHeaders || {}).map(([k, v]) => (
                        <div key={k} className="xp-kv">
                          <span>{k}</span>
                          <code>{v}</code>
                        </div>
                      ))
                    )}
                  </div>
                )}

                {detailTab === 'raw' && (
                  <pre className="sp-xhr-raw" style={{ maxHeight: 'none', flex: 1 }}>
                    {prettyRawResponse || '(空响应)'}
                  </pre>
                )}
              </div>
            </>
          )}
        </section>
      </div>

      {/* 3. Sticky 54px Confirmation Dock */}
      <footer className="xp-footer">
        <div className="xp-footer-summary">
          <div className="xp-footer-field">
            <span className="sp-muted">JSON 路径</span>
            <input
              className="sp-input xp-path-input"
              value={pickedJsonPath}
              onChange={(e) => setPickedJsonPath(e.target.value)}
              placeholder="点击上方 JSON 树节点自动填入"
            />
          </div>
          {pickedPathKind === 'array' && (
            <div className="xp-chip-row">
              {pickedFields.map((f) => (
                <span key={f} className="sp-pill green">
                  <span>{f}</span>
                  <button
                    type="button"
                    className="xp-chip-x"
                    aria-label={`移除字段 ${f}`}
                    onClick={() => setPickedFields((prev) => prev.filter((x) => x !== f))}
                  >
                    ×
                  </button>
                </span>
              ))}
            </div>
          )}
          {firstItemPreview && (
            <>
              <span className="sp-vsep" />
              <div className="xp-live-preview" title={firstItemPreview}>
                <span>首条预览:</span>
                <strong>{firstItemPreview}</strong>
              </div>
            </>
          )}
        </div>
        <div className="sp-row" style={{ flexShrink: 0 }}>
          <button type="button" className="sp-btn" onClick={() => window.close()}>
            取消
          </button>
          <button
            type="button"
            className="sp-btn accent"
            disabled={!selectedEntry}
            onClick={() => void handleConfirm()}
          >
            <CheckIcon size={12} /> 确认并回填到监控规则
          </button>
        </div>
      </footer>
    </div>
  )
}
