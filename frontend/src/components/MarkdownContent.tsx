import {
  IconAlertCircle,
  IconAlertTriangle,
  IconBraces,
  IconBulb,
  IconCheck,
  IconCopy,
  IconDatabase,
  IconDownload,
  IconExternalLink,
  IconFile,
  IconFileCode,
  IconFileDescription,
  IconFlame,
  IconInfoCircle,
  IconLayoutSidebarRight,
  IconLoader2,
  IconMaximize,
  IconPhoto,
  IconPlayerPlay,
  IconTextWrap,
} from '@tabler/icons-react'
import { Anchor } from '@mantine/core'
import { createContext, isValidElement, lazy, memo, Suspense, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import type { Session } from '../domain/types'
import { api } from '../api/client'
import { extensionRegistry, useExtensionRegistryVersion } from '../features/extensions/extensionRegistry'
import { PluginErrorBoundary } from '../features/extensions/PluginErrorBoundary'
import { artifactViewerRegistry, isNonPreviewableFile, useViewerRegistryVersion } from '../features/sidecar/registry'
import {
  hasActiveDatabaseTool,
  isSqlFilePath,
  isSqlLanguage,
  openSqlFileInDatabaseTool,
  openSqlSnippetInDatabaseTool,
  stripSqlLocationSuffix,
  useHasDatabaseTool,
} from '../features/sidecar/databaseTool'
import { InlineSqlActionBar } from '../features/dbxExec/InlineSqlActionBar'
import { formatTargetLabel } from '../features/dbxExec/projectDbStore'
import { extractSqlRunbookSteps, hashSqlSnippet } from '../features/dbxExec/runbookExtractor'
import {
  buildSqlFileMtimeKey,
  buildSqlFileStatusEntryKey,
  EMPTY_SQL_FILE_MTIMES,
  EMPTY_SQL_FILE_STATUSES,
  evaluateSqlFileStatus,
  formatSqlFileMtimeLabel,
  resolveCanonicalSqlFileKey,
  useSqlFileStatusStore,
} from '../features/dbxExec/sqlFileStatusStore'
import { useInlineSqlExecutor } from '../features/dbxExec/useInlineSqlExecutor'
import { videoMediaType } from '../features/sidecar/viewers/video/formats'
import { resolveArtifactFromPath } from '../features/sidecar/resolver'
import { useSidecarStore } from '../features/sidecar/sidecarStore'
import { useIsOfficeExperience } from '../features/office/appProfile'
import { useAstrorderStore } from '../state/store'
import { renderMermaid } from './renderMermaid'
import { MarkdownCarousel } from './MarkdownCarousel'
import { CodexVisualization, extractVisualizations } from './CodexVisualization'
import { MarkdownLinkMenu, type MarkdownLinkMenuTarget } from './MarkdownLinkMenu'
import { FileSourceContext } from '../features/sidecar/FileSourceContext'
import { GroupFileLink, groupFileSession } from './GroupFileLink'
import { findGroupFile } from '../features/chat/groupFileSources'
import { highlightCode, parseCalloutBlockquote, type CalloutKind } from './markdownHighlight'
import { FileLinkHoverPreview, type FileHoverTarget } from './FileLinkHoverPreview'
import { copyFilesToClipboard, downloadFile } from '../features/sidecar/fileTransfer'
import { ShadowWorktreesContext, reportSessionResolvedPaths } from '../features/chat/useSessionActiveWorktree'

const hashSnippet = hashSqlSnippet

const InlineSqlResultCard = lazy(() =>
  import('../features/dbxExec/InlineSqlResultCard').then((m) => ({ default: m.InlineSqlResultCard })),
)
const DiagramLightboxModal = lazy(() =>
  import('./DiagramLightboxModal').then((m) => ({ default: m.DiagramLightboxModal })),
)
const SqlRunbookCard = lazy(() =>
  import('../features/dbxExec/SqlRunbookCard').then((m) => ({ default: m.SqlRunbookCard })),
)
const SqlExecuteConfirmModal = lazy(() =>
  import('../features/dbxExec/SqlExecuteConfirmModal').then((m) => ({ default: m.SqlExecuteConfirmModal })),
)
const ProjectDatabaseModal = lazy(() =>
  import('../features/dbxExec/ProjectDatabaseModal').then((m) => ({ default: m.ProjectDatabaseModal })),
)
const ImageLightbox = lazy(() =>
  import('./ImageLightbox').then((m) => ({ default: m.ImageLightbox })),
)

function MermaidDiagram({ code }: { code: string }) {
  const [svg, setSvg] = useState('')
  const [failed, setFailed] = useState(false)
  const [lightboxOpen, setLightboxOpen] = useState(false)
  const openArtifact = useSidecarStore((state) => state.openArtifact)

  useEffect(() => {
    let active = true
    setSvg('')
    setFailed(false)
    void renderMermaid(code).then((result) => {
      if (active) setSvg(result.svg)
    }).catch(() => {
      if (active) setFailed(true)
    })
    return () => { active = false }
  }, [code])

  const openInSidecar = () => {
    const id = `inline-mermaid:${hashSnippet(code)}`
    openArtifact(
      {
        id,
        sessionId: 'inline',
        agentId: '',
        name: 'Mermaid 图表.mmd',
        kind: 'workspace_file',
        readUrl: '',
        mediaType: 'text/vnd.mermaid',
        writable: false,
        metadata: { inlineContent: code },
      },
      'mermaid-viewer',
    )
  }

  if (failed) return <MarkdownCodeBlock><code>{code}</code></MarkdownCodeBlock>
  return (
    <>
      <div className="markdown-mermaid" aria-label="Mermaid 图表">
        <div className="markdown-mermaid-toolbar" role="toolbar" aria-label="图表操作">
          <button
            type="button"
            className="markdown-mermaid-action-btn"
            disabled={!svg}
            onClick={(e) => {
              e.stopPropagation()
              if (svg) setLightboxOpen(true)
            }}
            aria-label="弹窗放大查看 Mermaid 图表"
            title="弹窗放大查看（支持滚轮缩放与拖拽）"
          >
            <IconMaximize size={13} aria-hidden="true" />
            <span>放大</span>
          </button>
          <span className="markdown-mermaid-toolbar-sep" aria-hidden="true" />
          <button
            type="button"
            className="markdown-canvas-btn markdown-mermaid-canvas-btn"
            onClick={(e) => {
              e.stopPropagation()
              openInSidecar()
            }}
            aria-label="在侧边画布查看 Mermaid 图表"
            title="在右侧画布展开编辑与缩放"
          >
            <IconLayoutSidebarRight size={13} aria-hidden="true" />
            <span>侧栏打开</span>
          </button>
        </div>
        {svg ? (
          <div
            className="markdown-mermaid-stage"
            role="button"
            tabIndex={0}
            aria-label="点击放大查看 Mermaid 图表"
            title="点击弹窗放大查看（支持滚轮缩放与拖拽）"
            onClick={() => setLightboxOpen(true)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault()
                setLightboxOpen(true)
              }
            }}
            dangerouslySetInnerHTML={{ __html: svg }}
          />
        ) : (
          <span>正在渲染图表…</span>
        )}
      </div>

      {lightboxOpen && (
        <Suspense fallback={null}>
          <DiagramLightboxModal
            opened={lightboxOpen}
            onClose={() => setLightboxOpen(false)}
            title="Mermaid 架构图"
            svg={svg}
            onOpenInSidecar={openInSidecar}
          />
        </Suspense>
      )}
    </>
  )
}

const MarkdownSessionContext = createContext<Session | null>(null)
const MarkdownSqlExecContext = createContext<ReturnType<typeof useInlineSqlExecutor> | null>(null)
const MarkdownCarouselContext = createContext<{
  insideCarousel: boolean
  renderSlide: (slideMarkdown: string) => ReactNode
} | null>(null)

function appendAuthToken(query: URLSearchParams) {
  try {
    const token = localStorage.getItem('astrorder:token')
    if (token) query.set('token', token)
  } catch {
    // ignore storage access errors
  }
}

function advanceFenceState(
  line: string,
  state: { char: '`' | '~' | null; len: number },
): boolean {
  const trimmed = line.trim()
  if (!state.char) {
    const openMatch = trimmed.match(/^(`{3,}|~{3,})/)
    if (openMatch) {
      state.char = openMatch[1][0] as '`' | '~'
      state.len = openMatch[1].length
      return true
    }
    return false
  }
  const closeRe = new RegExp(`^${state.char}{${state.len},}\\s*$`)
  if (closeRe.test(trimmed)) {
    state.char = null
    state.len = 0
    return true
  }
  return false
}

function MarkdownCodeBlock({ children }: { children?: ReactNode }) {
  const [copied, setCopied] = useState(false)
  const [wrap, setWrap] = useState(false)
  const codeRef = useRef<HTMLElement>(null)
  const session = useContext(MarkdownSessionContext)
  const sqlExec = useContext(MarkdownSqlExecContext)
  const isOfficeMode = useIsOfficeExperience(session)
  const hasDatabaseTool = useHasDatabaseTool() && !isOfficeMode
  const extVersion = useExtensionRegistryVersion()

  let language = ''
  let rawText = ''
  if (isValidElement<{ className?: string; children?: ReactNode }>(children)) {
    const match = (children.props.className || '').match(/language-([a-zA-Z0-9_-]+)/)
    if (match) language = match[1]
    if (typeof children.props.children === 'string') rawText = children.props.children
  }
  const isSqlBlock = Boolean(language && isSqlLanguage(language))
  const snippetRunKey = useMemo(
    () => (isSqlBlock && rawText.trim() ? `snippet:${hashSnippet(rawText.trim())}` : ''),
    [isSqlBlock, rawText],
  )
  const snippetRun = snippetRunKey && sqlExec ? sqlExec.runs[snippetRunKey] : undefined

  const handleOpenInDatabaseTool = (e: React.MouseEvent) => {
    e.stopPropagation()
    const text = codeRef.current?.innerText || codeRef.current?.textContent || rawText
    if (!text.trim()) return
    openSqlSnippetInDatabaseTool({ sql: text, session })
  }

  const handleRunSqlInline = () => {
    if (!sqlExec) return
    const text = (codeRef.current?.innerText || codeRef.current?.textContent || rawText).trim()
    if (!text) return
    const runKey = snippetRunKey || `snippet:${hashSnippet(text)}`
    sqlExec.triggerRun({
      runKey,
      sql: text,
      sourceKind: 'snippet',
    })
  }

  const handleCopy = (e: React.MouseEvent) => {
    e.stopPropagation()
    const text = codeRef.current?.innerText || codeRef.current?.textContent || rawText
    if (!text) return
    void navigator.clipboard.writeText(text)
    setCopied(true)
    setTimeout(() => setCopied(false), 1600)
  }

  const renderedCode = useMemo(
    () => (rawText && language ? highlightCode(rawText, language) : null),
    [rawText, language],
  )
  const codeBlockActions = useMemo(() => {
    void extVersion
    return extensionRegistry.getActiveCodeBlockActions(language || '')
  }, [extVersion, language])

  return (
    <div className={`markdown-code-wrapper${wrap ? ' is-wrapped' : ''}`}>
      <div className="markdown-code-header">
        <span className="markdown-code-lang">{(language || 'code').toUpperCase()}</span>
        <div className="markdown-code-actions">
          {codeBlockActions.map((action) => {
            const HeaderComp = action.headerComponent
            if (!HeaderComp) return null
            return (
              <PluginErrorBoundary key={`${action.pluginId}:${action.id}:hdr`} pluginId={action.pluginId}>
                <HeaderComp code={rawText} language={language} session={session} />
              </PluginErrorBoundary>
            )
          })}
          {isSqlBlock && hasDatabaseTool && sqlExec?.enabled && session && (
            <InlineSqlActionBar
              targets={sqlExec.targets}
              activeTarget={sqlExec.activeTarget}
              running={Boolean(snippetRun?.running)}
              onSelectTarget={sqlExec.selectTarget}
              onOpenBindModal={() => sqlExec.setBindModalOpened(true)}
              onRun={handleRunSqlInline}
              onCancel={() => {
                if (snippetRunKey) sqlExec.cancelRun(snippetRunKey)
              }}
            />
          )}
          {isSqlBlock && hasDatabaseTool && (
            <button
              type="button"
              className="markdown-code-copy-btn markdown-db-tool-btn"
              onClick={handleOpenInDatabaseTool}
              aria-label="在数据库工具中打开此 SQL"
              title="载入右侧数据库工具查询标签页（不自动执行）"
            >
              <IconDatabase size={12} aria-hidden="true" />
              <span>数据库打开</span>
            </button>
          )}
          <button
            type="button"
            className={`markdown-code-copy-btn${wrap ? ' is-active' : ''}`}
            onClick={(e) => {
              e.stopPropagation()
              setWrap((v) => !v)
            }}
            aria-label={wrap ? '关闭自动换行' : '开启自动换行'}
            title={wrap ? '切换为横向滚动' : '切换为自动换行'}
          >
            <IconTextWrap size={12} aria-hidden="true" />
            <span>{wrap ? '滚动' : '换行'}</span>
          </button>
          <button
            type="button"
            className="markdown-code-copy-btn"
            onClick={handleCopy}
            aria-label={copied ? '已复制代码' : '复制代码'}
          >
            {copied ? <IconCheck size={12} color="var(--astr-teal, #12b886)" /> : <IconCopy size={12} />}
            <span>{copied ? '已复制' : '复制'}</span>
          </button>
        </div>
      </div>
      <pre className="markdown-code-block">
        {isValidElement<{ children?: ReactNode }>(children) ? (
          <code {...children.props} ref={codeRef}>
            {renderedCode ?? children.props.children}
          </code>
        ) : (
          <code ref={codeRef}>{children}</code>
        )}
      </pre>
      {codeBlockActions.map((action) => {
        const FooterComp = action.footerComponent
        if (!FooterComp) return null
        return (
          <PluginErrorBoundary key={`${action.pluginId}:${action.id}:ftr`} pluginId={action.pluginId}>
            <FooterComp code={rawText} language={language} session={session} />
          </PluginErrorBoundary>
        )
      })}
      {snippetRun && sqlExec && (
        <Suspense fallback={null}>
          <InlineSqlResultCard
            record={snippetRun}
            session={session}
            onCancel={() => sqlExec.cancelRun(snippetRun.id)}
            onClose={() => sqlExec.closeRun(snippetRun.id)}
            onOpenInDbx={
              hasDatabaseTool
                ? () => openSqlSnippetInDatabaseTool({ sql: snippetRun.sql, session })
                : undefined
            }
          />
        </Suspense>
      )}
    </div>
  )
}

function mermaidSource(children: ReactNode): string | null {
  const child = isValidElement<{ className?: string; children?: ReactNode }>(children) ? children : null
  if (!child) return null
  const code = String(child.props.children || '').replace(/\n$/, '').trim()
  const language = child.props.className || ''
  const looksLikeMermaid = /^(?:flowchart|graph|sequenceDiagram|classDiagram|stateDiagram(?:-v2)?|erDiagram|gantt|pie|mindmap|timeline|gitGraph|journey)\b/.test(code)
  return /(?:^|\s)language-mermaid(?:\s|$)/.test(language) || looksLikeMermaid ? code : null
}

function extractFencedCodeBlock(children: ReactNode): { language: string; code: string } | null {
  const child = isValidElement<{ className?: string; children?: ReactNode }>(children) ? children : null
  if (!child) return null
  const className = child.props.className || ''
  const match = className.match(/(?:^|\s)language-([a-zA-Z0-9_+-]+)(?:\s|$)/)
  const language = match ? match[1].toLowerCase() : ''
  const code = String(child.props.children || '').replace(/\n$/, '')
  return { language, code }
}

function CustomMarkdownBlockWrapper({
  pluginId,
  title,
  language,
  code,
  children,
  rendererComponent: RendererComponent,
}: {
  pluginId: string
  title?: string
  language: string
  code: string
  children?: ReactNode
  rendererComponent: import('react').ComponentType<import('../features/extensions/types').MarkdownBlockRendererProps>
}) {
  const session = useContext(MarkdownSessionContext)
  const [showSource, setShowSource] = useState(false)
  if (showSource) {
    return (
      <div className="markdown-plugin-block is-source">
        <div style={{ display: 'flex', justifyContent: 'flex-end', marginBottom: 4 }}>
          <button
            type="button"
            className="markdown-code-copy-btn"
            onClick={() => setShowSource(false)}
          >
            <span>切回{title || language}视图</span>
          </button>
        </div>
        <MarkdownCodeBlock>{children}</MarkdownCodeBlock>
      </div>
    )
  }
  return (
    <div className="markdown-plugin-block" data-plugin-id={pluginId} data-language={language}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 4 }}>
        <span style={{ fontSize: 11, color: 'var(--astr-muted)' }}>
          {title || language.toUpperCase()}
        </span>
        <button
          type="button"
          className="markdown-code-copy-btn"
          onClick={() => setShowSource(true)}
        >
          <span>查看源码</span>
        </button>
      </div>
      <PluginErrorBoundary pluginId={pluginId} pluginName={title || pluginId} resetKey={`${language}:${code.length}`}>
        <RendererComponent code={code} language={language} session={session} />
      </PluginErrorBoundary>
    </div>
  )
}

function MarkdownPre({ children }: { children?: ReactNode }) {
  const extVersion = useExtensionRegistryVersion()
  void extVersion
  const carouselCtx = useContext(MarkdownCarouselContext)
  const fenced = extractFencedCodeBlock(children)
  if (fenced?.language === 'carousel' && carouselCtx && !carouselCtx.insideCarousel) {
    return (
      <MarkdownCarousel
        raw={fenced.code}
        renderSlide={(slide) => carouselCtx.renderSlide(slide)}
      />
    )
  }
  if (fenced?.language) {
    const customRenderer = extensionRegistry.findMarkdownBlockRenderer(fenced.language)
    if (customRenderer) {
      return (
        <CustomMarkdownBlockWrapper
          pluginId={customRenderer.pluginId}
          title={customRenderer.title}
          language={fenced.language}
          code={fenced.code}
          rendererComponent={customRenderer.component}
        >
          {children}
        </CustomMarkdownBlockWrapper>
      )
    }
  }
  const code = mermaidSource(children)
  return code ? <MermaidDiagram code={code} /> : <MarkdownCodeBlock>{children}</MarkdownCodeBlock>
}

interface ParsedFileHref {
  path: string
  line?: number
  endLine?: number
}

function extractLineRange(hash: string): { line?: number; endLine?: number } {
  const match = hash.match(/^#?L(\d+)(?:-L?(\d+))?$/i)
  if (!match) return {}
  const line = Number(match[1])
  const endLine = match[2] ? Number(match[2]) : undefined
  if (!Number.isFinite(line) || line <= 0) return {}
  return { line, endLine: endLine && endLine >= line ? endLine : undefined }
}

function parseFileHref(raw: string | undefined): ParsedFileHref {
  if (!raw) return { path: '' }
  let cleaned = raw.trim()
  if (cleaned.startsWith('<') && cleaned.endsWith('>')) {
    cleaned = cleaned.slice(1, -1).trim()
  }
  if (/^file:\/\//i.test(cleaned)) {
    try {
      const fileUrl = new URL(cleaned)
      let pathname = fileUrl.hostname && fileUrl.hostname !== 'localhost'
        ? `//${fileUrl.hostname}${fileUrl.pathname}`
        : fileUrl.pathname
      if (/^\/[a-zA-Z]:[/\\]/.test(pathname)) pathname = pathname.slice(1)
      return { path: pathname, ...extractLineRange(fileUrl.hash) }
    } catch {
      return { path: cleaned }
    }
  }
  // Handle relative / local paths with trailing `#L10-L20`
  const hashIdx = cleaned.indexOf('#')
  if (hashIdx > 0 && !/^(?:https?|mailto):/i.test(cleaned)) {
    const lineInfo = extractLineRange(cleaned.slice(hashIdx))
    if (lineInfo.line) {
      return { path: cleaned.slice(0, hashIdx), ...lineInfo }
    }
  }
  return { path: cleaned }
}

function cleanHref(raw: string | undefined): string {
  return parseFileHref(raw).path
}

const IMAGE_EXTENSIONS = new Set(['.png', '.jpg', '.jpeg', '.webp', '.svg', '.gif', '.bmp', '.ico', '.avif', '.apng'])
const DOC_EXTENSIONS = new Set(['.md', '.markdown', '.txt', '.log', '.pdf', '.docx', '.xlsx', '.pptx', '.csv', '.tsv'])
const CONFIG_EXTENSIONS = new Set(['.json', '.yaml', '.yml', '.toml', '.ini', '.env', '.conf', '.cfg', '.properties', '.xml'])

function fileExtension(path: string): string {
  const clean = path.toLowerCase().split(/[?#]/)[0]
  const base = clean.split(/[\\/]/).pop() || clean
  if (base === '.env' || base.startsWith('.env.')) return '.env'
  const dot = base.lastIndexOf('.')
  return dot === -1 ? '' : base.slice(dot)
}

function isImagePath(path: string): boolean {
  const clean = path.toLowerCase().split(/[?#]/)[0]
  if (clean.endsWith('.drawio.svg') || clean.endsWith('.excalidraw.svg')) return false
  return IMAGE_EXTENSIONS.has(fileExtension(path))
}

function isApiImageUrl(url: string): boolean {
  if (!/^\/api\/v1\//i.test(url)) return false
  try {
    const parsed = new URL(url, 'http://localhost')
    if (/^\/api\/v1\/files\/raw$/i.test(parsed.pathname)) {
      const pathParam = parsed.searchParams.get('path') || ''
      return Boolean(pathParam && isImagePath(pathParam))
    }
    return isImagePath(parsed.pathname)
  } catch {
    return false
  }
}

function formatLinkedImageLabel(rawLabel: string, fallbackPath: string): { label: string; filename: string } {
  let filename = fallbackPath.split(/[?#]/)[0].split(/[\\/]/).filter(Boolean).pop() || 'image.png'
  if (/^\/api\/v1\/files\/raw\?/i.test(fallbackPath)) {
    try {
      const parsed = new URL(fallbackPath, 'http://localhost')
      const pathParam = parsed.searchParams.get('path') || ''
      const fromParam = pathParam.split(/[\\/]/).filter(Boolean).pop()
      if (fromParam) filename = fromParam
    } catch {
      // keep default filename
    }
  }
  const stripped = rawLabel.replace(/^[`*_~\s]+|[`*_~\s]+$/g, '').trim()
  if (!stripped) return { label: filename, filename }
  if (isAbsoluteLocalPath(stripped)) {
    return { label: filename, filename }
  }
  if (/[\\/]/.test(stripped)) {
    const normStripped = normalizeComparablePath(stripped)
    const normFallback = normalizeComparablePath(fallbackPath)
    if (normFallback === normStripped || normFallback.endsWith(`/${normStripped}`)) {
      return { label: filename, filename }
    }
  }
  return { label: stripped, filename }
}

interface ScannedMarkdownLink {
  isImg: boolean
  label: string
  rawTarget: string
}

const BALANCED_MD_LINK_RE = /(!?)\[([^\]\r\n]*)\]\((<[^>\r\n]+>|(?:[^()\s\r\n]|\([^()\s\r\n]*\))+)(?:\s+"[^"]*")?\)/g
const INLINE_CODE_SPLIT_RE = /(`+[^`\r\n]*`+)/g

function scanMarkdownLinks(
  text: string,
  options: { includeCarouselFence?: boolean } = {},
): ScannedMarkdownLink[] {
  const results: ScannedMarkdownLink[] = []
  const lines = text.split('\n')
  const fence: { char: '`' | '~' | null; len: number; isCarousel: boolean } = {
    char: null,
    len: 0,
    isCarousel: false,
  }

  for (const line of lines) {
    const trimmed = line.trim()
    if (!fence.char) {
      const openMatch = trimmed.match(/^(`{3,}|~{3,})(.*)$/)
      if (openMatch) {
        fence.char = openMatch[1][0] as '`' | '~'
        fence.len = openMatch[1].length
        fence.isCarousel = /^\s*carousel(?:\s|$)/i.test(openMatch[2] || '')
        continue
      }
    } else {
      const closeRe = new RegExp(`^${fence.char}{${fence.len},}\\s*$`)
      if (closeRe.test(trimmed)) {
        fence.char = null
        fence.len = 0
        fence.isCarousel = false
        continue
      }
      if (!options.includeCarouselFence || !fence.isCarousel) continue
    }

    const segments = line.split(INLINE_CODE_SPLIT_RE)
    for (let i = 0; i < segments.length; i += 2) {
      const segment = segments[i]
      if (!segment || !segment.includes('](')) continue
      for (const match of segment.matchAll(BALANCED_MD_LINK_RE)) {
        const rawTarget = (match[3] || '').trim()
        if (!rawTarget) continue
        results.push({
          isImg: match[1] === '!',
          label: match[2] || '',
          rawTarget,
        })
      }
    }
  }

  return results
}

function pickFilePillStyle(path: string, matchedViewer: ReturnType<typeof artifactViewerRegistry.findViewer>) {
  const ext = fileExtension(path)
  if (matchedViewer && matchedViewer.id !== 'monaco-viewer') {
    return { Icon: matchedViewer.icon, tone: 'accent' as const }
  }
  if (DOC_EXTENSIONS.has(ext)) {
    return { Icon: IconFileDescription, tone: 'doc' as const }
  }
  if (CONFIG_EXTENSIONS.has(ext)) {
    return { Icon: IconBraces, tone: 'config' as const }
  }
  if (matchedViewer?.id === 'monaco-viewer') {
    return { Icon: IconFileCode, tone: 'code' as const }
  }
  return { Icon: IconFile, tone: 'file' as const }
}

function isLocalPath(path: string): boolean {
  if (/^[a-zA-Z]:[/\\\\]/.test(path)) return true
  if (path.startsWith('file://')) return true
  if (/^\/(?:Users|home|tmp|var|private|opt|etc|mnt)\b/i.test(path)) return true
  // 委托注册表：只要是任何已注册插件声明支持的后缀，统一视为工件路径
  return artifactViewerRegistry.isSupportedExtension(path) || isNonPreviewableFile(path)
}

function isFileLink(raw: string | undefined, cleaned: string): boolean {
  if (!raw || !cleaned) return false
  if (/^file:\/\//i.test(raw) || /^[a-zA-Z]:(?:[/\\]|%2f|%5c)/i.test(cleaned)) return true
  if (/^(?:[a-z][a-z\d+.-]*:|\/\/|\/api\/|#)/i.test(cleaned)) return false
  return true
}

function safeUrl(value: string | undefined): string | undefined {
  if (!value) return undefined
  const cleaned = cleanHref(value)
  if (/^(?:https?:|mailto:)/i.test(cleaned)) return cleaned
  if (cleaned.startsWith('//')) return undefined
  if (cleaned.startsWith('/') || cleaned.startsWith('#')) return cleaned
  return undefined
}

const SHELL_COMMAND_PREFIX_RE = /^(?:bash|sh|zsh|fish|python3?|node|npm|npx|pnpm|yarn|uv|go|git|docker|kubectl|helm|kustomize|curl|wget|rm|cp|mv|cat|head|tail|grep|rg|find|ls|cd|chmod|chown|sudo|env|powershell|pwsh|cmd|make|cargo|pytest|vitest)\s+/i
const SHELL_SYNTAX_RE = /(?:&&|\|\||[|;`$<>]|\s--?[a-zA-Z0-9])/

function looksLikeBacktickedFilePath(
  raw: string,
  rootFiles: Set<string> | null,
  knownArtifact?: (path: string) => boolean,
): boolean {
  const trimmed = raw.trim()
  if (!trimmed) return false
  if (SHELL_COMMAND_PREFIX_RE.test(trimmed) || SHELL_SYNTAX_RE.test(trimmed)) return false
  if (!artifactViewerRegistry.isSupportedExtension(trimmed) && !isNonPreviewableFile(trimmed)) {
    return false
  }
  const hasSlash = /[\\/]/.test(trimmed)
  if (hasSlash) {
    // Allow spaces inside Windows drive paths (e.g. `P:\...\Astrorder Setup 0.1.0.exe`) or POSIX absolute paths,
    // or inside the filename after a slash, but reject `cmd arg/file.sh` where whitespace precedes the first slash.
    const firstSlash = trimmed.search(/[\\/]/)
    const firstSpace = trimmed.search(/\s/)
    if (firstSpace !== -1 && firstSpace < firstSlash) return false
    return true
  }
  return Boolean(rootFiles?.has(trimmed) || knownArtifact?.(trimmed))
}

// Protected spans that bare-filename auto-linking must NEVER rewrite inside.
const PROTECTED_SPAN_RE = /(\[[^\]\r\n]*\]\((?:<[^>\r\n]*>|[^)\s\r\n]+)\)|`[^`\r\n]+`|(?:https?|file):\/\/[^\s)\]>\r\n]+)/gi
const EXPLICIT_MD_LINK_RE = /\[([^\]\r\n]*)\]\((<[^>\r\n]+>|[^)\s\r\n]+)(?:\s+"[^"]*")?\)/g
const BACKTICK_SPAN_RE = /`([^`\r\n]+)`/g
const GENERIC_ACTION_LINK_RE = /^(?:查看|打开|查看文件|源文件|打开文件|view|open|link)$/i

function isAbsoluteLocalPath(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed || /^\/api\//i.test(trimmed)) return false
  return /^[a-zA-Z]:[/\\]/.test(trimmed) || trimmed.startsWith('/') || trimmed.startsWith('\\\\')
}

function normalizeComparablePath(raw: string): string {
  const slash = raw.trim().replace(/\\/g, '/').replace(/\/+$/, '')
  return /^[a-zA-Z]:\//.test(slash) ? slash.toLowerCase() : slash
}

function splitRelativeSuffix(raw: string): { path: string; suffix: string } {
  const hashMatch = raw.match(/^(.*?)(#L\d+(?:-L?\d+)?)$/i)
  if (hashMatch) return { path: hashMatch[1], suffix: hashMatch[2] }
  const colonMatch = raw.match(/^(.*?)(:\d+(?::\d+)?)$/)
  if (colonMatch) return { path: colonMatch[1], suffix: colonMatch[2] }
  return { path: raw, suffix: '' }
}

interface ExplicitMessageLinks {
  lineAbsPaths: Map<number, string[]>
  allAbsPaths: string[]
}

function extractExplicitMessageLinks(text: string): ExplicitMessageLinks {
  const lineAbsPaths = new Map<number, string[]>()
  const allAbsPaths: string[] = []
  const seenAll = new Set<string>()
  const lines = text.split('\n')
  const fence = { char: null as '`' | '~' | null, len: 0 }

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i]
    if (advanceFenceState(line, fence)) continue
    if (fence.char) continue

    for (const match of line.matchAll(EXPLICIT_MD_LINK_RE)) {
      const rawTarget = (match[2] || '').trim()
      if (!rawTarget) continue
      const parsed = parseFileHref(rawTarget)
      const cleaned = parsed.path
      if (!cleaned || /^https?:\/\//i.test(cleaned) || !isAbsoluteLocalPath(cleaned)) continue
      let decoded = cleaned
      try {
        decoded = decodeURIComponent(cleaned.replace(/%(?![\da-f]{2})/gi, '%25'))
      } catch {
        // keep cleaned
      }
      const cleanAbs = splitRelativeSuffix(decoded).path
      if (!isAbsoluteLocalPath(cleanAbs)) continue
      const list = lineAbsPaths.get(i)
      if (list) list.push(cleanAbs)
      else lineAbsPaths.set(i, [cleanAbs])

      const norm = normalizeComparablePath(cleanAbs)
      if (!seenAll.has(norm)) {
        seenAll.add(norm)
        allAbsPaths.push(cleanAbs)
      }
    }
  }

  return { lineAbsPaths, allAbsPaths }
}

function matchExplicitAbsolutePath(relativePath: string, candidates?: string[]): string | null {
  if (!candidates?.length) return null
  const { path: baseRel, suffix } = splitRelativeSuffix(relativePath.trim())
  if (!baseRel || isAbsoluteLocalPath(baseRel)) return null
  const cleanRel = baseRel.replace(/\\/g, '/').replace(/^\.\//, '').replace(/^\/+/, '')
  if (!cleanRel) return null

  const matched: string[] = []
  const seen = new Set<string>()
  for (const absPath of candidates) {
    const normAbs = normalizeComparablePath(absPath)
    const isWin = /^[a-zA-Z]:\//.test(normAbs)
    const suffixNeedle = `/${isWin ? cleanRel.toLowerCase() : cleanRel}`
    if (normAbs.endsWith(suffixNeedle)) {
      if (!seen.has(normAbs)) {
        seen.add(normAbs)
        matched.push(absPath)
      }
    }
  }
  if (matched.length === 1) {
    return `${matched[0]}${suffix}`
  }
  return null
}

/**
 * 自动感知纯文本中属于已注册插件的工件文件名，并转译为 Markdown 链接
 */
function artifactSuffixes(match: string): string[] {
  return [match, ...Array.from(match.matchAll(/ +/g), (space) => match.slice(space.index! + space[0].length))]
}

function autoLinkArtifacts(
  text: string,
  rootFiles: Set<string> | null,
  checkedPaths: Set<string> | null,
  knownArtifact?: (path: string) => boolean,
  explicitLinks?: ExplicitMessageLinks,
): string {
  const extRegex = artifactViewerRegistry.getExtensionPattern()
  const lines = text.split('\n')
  const fence = { char: null as '`' | '~' | null, len: 0 }

  const processed = lines.map((line, lineIndex) => {
    if (advanceFenceState(line, fence)) {
      return line
    }
    if (fence.char) return line

    const lineCandidates = explicitLinks?.lineAbsPaths.get(lineIndex)
    const allCandidates = explicitLinks?.allAbsPaths

    // Split line into protected spans (existing markdown links, inline code, URLs) and plain prose.
    const parts = line.split(PROTECTED_SPAN_RE)
    return parts.map((segment, index) => {
      if (!segment) return segment
      // Odd indices are captured protected spans.
      if (index % 2 === 1) {
        // Only upgrade standalone backticked file paths (never shell commands or existing links).
        if (segment.startsWith('`') && segment.endsWith('`')) {
          const inner = segment.slice(1, -1)
          if (looksLikeBacktickedFilePath(inner, rootFiles, knownArtifact)) {
            const trimmed = inner.trim()
            const matchedAbs = !isAbsoluteLocalPath(trimmed)
              ? (matchExplicitAbsolutePath(trimmed, lineCandidates) ?? matchExplicitAbsolutePath(trimmed, allCandidates))
              : null
            return `[${trimmed}](<${matchedAbs || trimmed}>)`
          }
        }
        return segment
      }

      // Plain prose: auto-link verified workspace filenames / relative paths.
      return segment.replace(extRegex, (match, fileName) => {
        const target = artifactSuffixes(fileName).find((candidate) =>
          knownArtifact?.(candidate) || (/[\\/]/.test(candidate) ? checkedPaths?.has(candidate) : rootFiles?.has(candidate)),
        )
        if (!target) return match
        const matchedAbs = !isAbsoluteLocalPath(target)
          ? (matchExplicitAbsolutePath(target, lineCandidates) ?? matchExplicitAbsolutePath(target, allCandidates))
          : null
        return `${fileName.slice(0, fileName.length - target.length)}[${target}](<${matchedAbs || target}>)`
      })
    }).join('')
  })

  return processed.join('\n')
}

function extractPlainProseForPathCheck(value: string): string {
  const lines = value.split('\n')
  const fence = { char: null as '`' | '~' | null, len: 0 }
  const prose: string[] = []
  for (const line of lines) {
    if (advanceFenceState(line, fence)) continue
    if (fence.char) continue
    const parts = line.split(PROTECTED_SPAN_RE)
    for (let i = 0; i < parts.length; i += 2) {
      if (parts[i]) prose.push(parts[i])
    }
  }
  return prose.join('\n')
}

/**
 * Extracts relative file paths inside backticks or markdown links so `/api/v1/files/exists`
 * can return real worktree / isolated-clone fallback targets via `resolved_paths`.
 */
function extractReferencedRelativePaths(value: string, explicitAbsPaths: string[]): string[] {
  const out: string[] = []
  const seen = new Set<string>()
  const pushRel = (raw: string) => {
    const clean = splitRelativeSuffix(raw.trim()).path
    if (!clean || isAbsoluteLocalPath(clean) || /^(?:https?|mailto|file):/i.test(clean)) return
    if (!/[\\/]/.test(clean)) return
    if (matchExplicitAbsolutePath(clean, explicitAbsPaths)) return
    if (!seen.has(clean)) {
      seen.add(clean)
      out.push(clean)
    }
  }
  const lines = value.split('\n')
  const fence = { char: null as '`' | '~' | null, len: 0 }
  for (const line of lines) {
    if (advanceFenceState(line, fence)) continue
    if (fence.char) continue
    for (const match of line.matchAll(BACKTICK_SPAN_RE)) {
      const inner = (match[1] || '').trim()
      if (looksLikeBacktickedFilePath(inner, null)) {
        pushRel(inner)
      }
    }
    for (const match of line.matchAll(EXPLICIT_MD_LINK_RE)) {
      const target = (match[2] || '').trim()
      if (!target) continue
      const parsed = parseFileHref(target).path
      if (parsed && isFileLink(target, parsed) && !isAbsoluteLocalPath(parsed)) {
        pushRel(parsed)
      }
    }
  }
  return out
}

function childrenPlainText(node: ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(childrenPlainText).join('')
  if (isValidElement<{ children?: ReactNode }>(node)) return childrenPlainText(node.props.children)
  return ''
}

const CALLOUT_ICONS: Record<CalloutKind, typeof IconInfoCircle> = {
  note: IconInfoCircle,
  tip: IconBulb,
  important: IconAlertCircle,
  warning: IconAlertTriangle,
  caution: IconFlame,
}

interface PathCheckResult {
  existing: Set<string>
  resolved: Record<string, string>
  mtimes: Record<string, number>
}

const rootFileCache = new Map<string, { expires: number; promise: Promise<Set<string>> }>()
const pathCheckCache = new Map<string, { expires: number; promise: Promise<PathCheckResult> }>()

export const MarkdownContent = memo(function MarkdownContent({
  value,
  onImageClick,
  onGalleryClick,
  session,
  messageId,
}: {
  value: string
  onImageClick?: (url: string) => void
  onGalleryClick?: (url: string, allUrls: string[]) => void
  session?: Session | null
  messageId?: string
}) {
  const fileSourceScope = useContext(FileSourceContext)
  const shadowWorktreePaths = useContext(ShadowWorktreesContext)
  const defaultSession = useAstrorderStore((state) => {
    if (session !== undefined) return undefined
    for (const key in state.sessions) return state.sessions[key]
    return undefined
  })
  const currentSession = session === undefined ? defaultSession : session
  const isOfficeMode = useIsOfficeExperience(currentSession)
  const hasDatabaseTool = useHasDatabaseTool() && !isOfficeMode
  const hasSqlCandidate = useMemo(
    () => !isOfficeMode && /(?:```|~~~)\s*(?:sql|postgres(?:ql)?|pgsql|plpgsql|mysql|mariadb|sqlite|tsql|mssql|plsql|oracle|ddl|dml|clickhouse|duckdb|snowflake|bigquery|hql|hive)\b|\.(?:sql|ddl|psql|plpgsql|plsql|tsql)\b/i.test(value),
    [isOfficeMode, value],
  )
  const openArtifact = useSidecarStore((state) => state.openArtifact)
  const rootKey = !fileSourceScope && session?.workspace ? JSON.stringify([session.id, session.workspace, session.connection_id]) : ''
  const shadowWorktreeKey = useMemo(
    () => (shadowWorktreePaths.length > 0 ? shadowWorktreePaths.slice().sort().join('\u0000') : ''),
    [shadowWorktreePaths],
  )
  const [rootFiles, setRootFiles] = useState<{ key: string; names: Set<string> } | null>(null)
  const [checkedPaths, setCheckedPaths] = useState<{
    key: string
    names: Set<string>
    resolved: Record<string, string>
    mtimes: Record<string, number>
  } | null>(null)
  const [linkMenu, setLinkMenu] = useState<(MarkdownLinkMenuTarget & { displayPath?: string; session?: Session | null }) | null>(null)
  const [fallbackLightbox, setFallbackLightbox] = useState<{ src: string; images?: string[] } | null>(null)
  const [failedLinkedImages, setFailedLinkedImages] = useState<Set<string>>(() => new Set())
  const parentCarouselCtx = useContext(MarkdownCarouselContext)
  const [hoverTarget, setHoverTarget] = useState<(FileHoverTarget & { onOpen: () => void }) | null>(null)
  const hoverOpenTimer = useRef<number | null>(null)
  const hoverCloseTimer = useRef<number | null>(null)

  const clearHoverTimers = () => {
    if (hoverOpenTimer.current !== null) {
      window.clearTimeout(hoverOpenTimer.current)
      hoverOpenTimer.current = null
    }
    if (hoverCloseTimer.current !== null) {
      window.clearTimeout(hoverCloseTimer.current)
      hoverCloseTimer.current = null
    }
  }

  useEffect(() => () => clearHoverTimers(), [])

  const closeHoverNow = () => {
    clearHoverTimers()
    setHoverTarget(null)
  }

  const scheduleHoverOpen = (
    element: HTMLElement,
    info: Omit<FileHoverTarget, 'rect'> & { onOpen: () => void },
  ) => {
    if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
      if (window.matchMedia('(hover: none)').matches) return
    }
    clearHoverTimers()
    const rect = element.getBoundingClientRect()
    const snapshot = {
      left: rect.left,
      right: rect.right,
      top: rect.top,
      bottom: rect.bottom,
      width: rect.width,
      height: rect.height,
    }
    hoverOpenTimer.current = window.setTimeout(() => {
      hoverOpenTimer.current = null
      setHoverTarget({ ...info, rect: snapshot })
    }, 320)
  }

  const scheduleHoverClose = () => {
    if (hoverOpenTimer.current !== null) {
      window.clearTimeout(hoverOpenTimer.current)
      hoverOpenTimer.current = null
    }
    if (hoverCloseTimer.current !== null) {
      window.clearTimeout(hoverCloseTimer.current)
    }
    hoverCloseTimer.current = window.setTimeout(() => {
      hoverCloseTimer.current = null
      setHoverTarget(null)
    }, 180)
  }

  const buildRawPreviewUrl = (fullPath: string, httpUrl: boolean): string => {
    if (httpUrl) return fullPath
    if (currentSession) {
      return resolveArtifactFromPath(fullPath.replace(/%/g, '%25'), currentSession).readUrl
    }
    const query = new URLSearchParams({ path: fullPath })
    appendAuthToken(query)
    return `/api/v1/files/raw?${query.toString()}`
  }
  const viewerRegistryVersion = useViewerRegistryVersion()
  const visualizations = useMemo(() => extractVisualizations(value), [value])
  const explicitLinks = useMemo(() => extractExplicitMessageLinks(visualizations.text), [visualizations.text])
  const pathKey = useMemo(() => {
    void viewerRegistryVersion
    const extRegex = artifactViewerRegistry.getExtensionPattern()
    const proseCandidates = Array.from(extractPlainProseForPathCheck(value).matchAll(new RegExp(extRegex.source, 'gi')))
      .flatMap((match) => artifactSuffixes(match[1]).filter((candidate) => /[\\/]/.test(candidate)))
    const referencedCandidates = extractReferencedRelativePaths(visualizations.text, explicitLinks.allAbsPaths)
    return JSON.stringify([...new Set([...proseCandidates, ...referencedCandidates])].slice(0, 100))
  }, [explicitLinks.allAbsPaths, value, viewerRegistryVersion, visualizations.text])
  const checkKey = `${rootKey}:${shadowWorktreeKey}:${pathKey}`

  useEffect(() => {
    if (!rootKey || !session?.workspace) return
    let active = true
    let cached = rootFileCache.get(rootKey)
    if (!cached || cached.expires < Date.now()) {
      const promise = api.getWorkspaceRootFiles(session.id, session.workspace, session.connection_id)
        .then(({ root, items }) => {
          const normalize = (path: string) => {
            const normalized = path.replace(/\\/g, '/').replace(/\/+$/, '')
            return /^[a-z]:\//i.test(normalized) ? normalized.toLowerCase() : normalized
          }
          if (normalize(root) !== normalize(session.workspace!)) return new Set<string>()
          return new Set(items.filter((item) => !item.is_dir).map((item) => item.name))
        })
        .catch(() => {
          rootFileCache.delete(rootKey)
          return new Set<string>()
        })
      cached = { expires: Date.now() + 60_000, promise }
      rootFileCache.set(rootKey, cached)
    }
    void cached.promise.then((names) => { if (active) setRootFiles({ key: rootKey, names }) })
    return () => { active = false }
  }, [rootKey, session?.id, session?.workspace, session?.connection_id])

  useEffect(() => {
    if (!rootKey || !session?.workspace || pathKey === '[]') return
    let active = true
    let cached = hasSqlCandidate ? undefined : pathCheckCache.get(checkKey)
    if (!cached || cached.expires < Date.now()) {
      const promise = api
        .checkWorkspaceFiles(
          session.workspace,
          JSON.parse(pathKey) as string[],
          session.connection_id,
          session.id,
          hasSqlCandidate ? { fresh: true } : undefined,
        )
        .then((res) => ({
          existing: new Set(res?.existing || []),
          resolved: res?.resolved_paths || {},
          mtimes: res?.mtimes || {},
        }))
        .catch(() => {
          pathCheckCache.delete(checkKey)
          return { existing: new Set<string>(), resolved: {}, mtimes: {} }
        })
      cached = { expires: Date.now() + 60_000, promise }
      pathCheckCache.set(checkKey, cached)
    }
    void cached.promise.then(({ existing, resolved, mtimes }) => {
      if (!active) return
      setCheckedPaths({ key: checkKey, names: existing, resolved, mtimes })
      const resolvedTargets = Object.values(resolved)
      if (resolvedTargets.length > 0 && session?.agent_id && session?.id) {
        reportSessionResolvedPaths(session.agent_id, session.id, resolvedTargets)
      }
    })
    return () => { active = false }
  }, [checkKey, hasSqlCandidate, pathKey, rootKey, session?.agent_id, session?.id, session?.workspace, session?.connection_id])

  const effectiveRootFiles = rootFiles?.key === rootKey && rootKey ? rootFiles.names : null
  const effectiveCheckedPaths = checkedPaths?.key === checkKey && rootKey ? checkedPaths.names : null
  const effectiveResolvedPaths = checkedPaths?.key === checkKey && rootKey ? checkedPaths.resolved : null
  const effectiveCheckedMtimes = checkedPaths?.key === checkKey && rootKey ? checkedPaths.mtimes : null
  const sqlExec = useInlineSqlExecutor(currentSession, hasSqlCandidate, {
    shadowWorktreePaths,
    resolvedPaths: effectiveResolvedPaths,
  })
  const sqlFileStatuses = useSqlFileStatusStore(
    useCallback(
      (s) => (hasSqlCandidate && sqlExec.enabled ? s.entries : EMPTY_SQL_FILE_STATUSES),
      [hasSqlCandidate, sqlExec.enabled],
    ),
  )
  const sqlFileObservedMtimes = useSqlFileStatusStore(
    useCallback(
      (s) => (hasSqlCandidate && sqlExec.enabled ? s.observedMtimes : EMPTY_SQL_FILE_MTIMES),
      [hasSqlCandidate, sqlExec.enabled],
    ),
  )

  // Publish observed SQL file mtimes returned by checkWorkspaceFiles into sqlFileStatusStore.
  useEffect(() => {
    if (!hasSqlCandidate || !sqlExec.enabled || !effectiveCheckedMtimes) return
    const mapped: Record<string, number> = {}
    for (const [rawPath, mtime] of Object.entries(effectiveCheckedMtimes)) {
      if (!isSqlFilePath(rawPath) || typeof mtime !== 'number' || mtime <= 0) continue
      const resolvedTarget = effectiveResolvedPaths?.[rawPath] || rawPath
      const canonical = resolveCanonicalSqlFileKey({
        sourcePath: resolvedTarget,
        displayPath: rawPath,
        workspaceRoots: sqlExec.workspaceRoots,
        resolvedPaths: effectiveResolvedPaths,
      })
      if (canonical) mapped[canonical] = mtime
    }
    if (Object.keys(mapped).length > 0) {
      useSqlFileStatusStore.getState().setObservedFileMtimes(sqlExec.fileStatusScopeKey, mapped)
    }
  }, [
    effectiveCheckedMtimes,
    effectiveResolvedPaths,
    hasSqlCandidate,
    sqlExec.enabled,
    sqlExec.fileStatusScopeKey,
    sqlExec.workspaceRoots,
  ])

  // Also probe fresh mtimes for explicit absolute SQL file links (e.g. file:///.../record-applied.sql)
  // so inline single-SQL buttons detect edits immediately even without a multi-step runbook card.
  const explicitAbsSqlPathsKey = useMemo(() => {
    if (!hasSqlCandidate || !sqlExec.enabled || !currentSession) return ''
    const seen = new Set<string>()
    const out: string[] = []
    for (const absPath of explicitLinks.allAbsPaths) {
      const clean = stripSqlLocationSuffix(absPath)
      if (!clean || !isSqlFilePath(clean) || seen.has(clean)) continue
      seen.add(clean)
      out.push(clean)
    }
    return JSON.stringify(out.slice(0, 30))
  }, [currentSession, explicitLinks.allAbsPaths, hasSqlCandidate, sqlExec.enabled])

  useEffect(() => {
    if (!explicitAbsSqlPathsKey || explicitAbsSqlPathsKey === '[]') return
    if (!currentSession?.workspace && !currentSession?.id) return
    let cancelled = false
    const paths = JSON.parse(explicitAbsSqlPathsKey) as string[]
    void api
      .checkWorkspaceFiles(
        currentSession.workspace || '',
        paths,
        currentSession.connection_id,
        currentSession.id,
        { fresh: true },
      )
      .then((res) => {
        if (cancelled || !res?.mtimes) return
        const mapped: Record<string, number> = {}
        for (const [rawPath, mtime] of Object.entries(res.mtimes)) {
          if (typeof mtime !== 'number' || mtime <= 0) continue
          const canonical = resolveCanonicalSqlFileKey({
            sourcePath: res.resolved_paths?.[rawPath] || rawPath,
            workspaceRoots: sqlExec.workspaceRoots,
            resolvedPaths: res.resolved_paths || effectiveResolvedPaths,
          })
          if (canonical) mapped[canonical] = mtime
        }
        if (Object.keys(mapped).length > 0) {
          useSqlFileStatusStore.getState().setObservedFileMtimes(sqlExec.fileStatusScopeKey, mapped)
        }
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [
    currentSession?.connection_id,
    currentSession?.id,
    currentSession?.workspace,
    effectiveResolvedPaths,
    explicitAbsSqlPathsKey,
    sqlExec.fileStatusScopeKey,
    sqlExec.workspaceRoots,
  ])
  const normalizedValue = useMemo(() => {
    void viewerRegistryVersion
    return autoLinkArtifacts(
      visualizations.text,
      effectiveRootFiles,
      effectiveCheckedPaths,
      fileSourceScope ? (path) => Boolean(findGroupFile(fileSourceScope.files, path)) : undefined,
      explicitLinks,
    )
  }, [effectiveCheckedPaths, effectiveRootFiles, explicitLinks, fileSourceScope, viewerRegistryVersion, visualizations.text])

  const resolvePathWithWorkspace = (raw: string): string => {
    const unquoted = raw.trim().replace(/^<|>$/g, '')
    if (/^https?:\/\//i.test(unquoted)) {
      try {
        const u = new URL(unquoted)
        return decodeURIComponent(u.pathname.replace(/^\/abs\/path\//, ''))
      } catch {
        return unquoted
      }
    }
    const decoded = decodeURIComponent(unquoted.replace(/%(?![\da-f]{2})/gi, '%25'))
    if (!isAbsoluteLocalPath(decoded)) {
      const explicitAbs = matchExplicitAbsolutePath(decoded, explicitLinks.allAbsPaths)
      if (explicitAbs) return explicitAbs
      if (effectiveResolvedPaths) {
        const { path: baseRel, suffix } = splitRelativeSuffix(decoded)
        const directResolved = effectiveResolvedPaths[decoded] || effectiveResolvedPaths[baseRel]
        if (directResolved) {
          return suffix && !directResolved.endsWith(suffix) ? `${directResolved}${suffix}` : directResolved
        }
      }
      if (currentSession?.workspace) {
        const sep = currentSession.workspace.includes('\\') ? '\\' : '/'
        return `${currentSession.workspace}${sep}${decoded}`
      }
    }
    return decoded
  }

  // Track SQL paths that already have a filename-bearing link in this message so an adjacent
  // generic "[查看](file:///.../foo.sql)" link does not render a redundant second "[执行]" button.
  const sqlPathsWithFilenameLink = useMemo(() => {
    const set = new Set<string>()
    if (!hasSqlCandidate) return set
    for (const match of normalizedValue.matchAll(EXPLICIT_MD_LINK_RE)) {
      const label = (match[1] || '').trim()
      const target = (match[2] || '').trim()
      if (!label || !target || GENERIC_ACTION_LINK_RE.test(label)) continue
      const parsed = parseFileHref(target).path
      if (!parsed || /^https?:\/\//i.test(parsed)) continue
      if (!isSqlFilePath(label) && !isSqlFilePath(parsed)) continue
      const resolved = stripSqlLocationSuffix(resolvePathWithWorkspace(parsed))
      if (resolved) set.add(normalizeComparablePath(resolved))
    }
    return set
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hasSqlCandidate, normalizedValue, effectiveResolvedPaths, explicitLinks, currentSession?.workspace])

  const openLinkMenu = (
    event: React.MouseEvent,
    kind: 'url' | 'file',
    value: string,
    displayPath?: string,
    menuSession?: Session | null,
  ) => {
    event.preventDefault()
    event.stopPropagation()
    setLinkMenu({ x: event.clientX, y: event.clientY, kind, value, displayPath, session: menuSession })
  }

  const handleOpenLocalFile = async (path: string, line?: number, endLine?: number) => {
    const fullPath = resolvePathWithWorkspace(path)
    if (currentSession) {
      if (hasActiveDatabaseTool() && isSqlFilePath(fullPath)) {
        await openSqlFileInDatabaseTool({ path: fullPath, session: currentSession, line })
        return
      }
      const artifact = resolveArtifactFromPath(fullPath.replace(/%/g, '%25'), currentSession)
      if (line) {
        artifact.metadata = { ...(artifact.metadata || {}), line, ...(endLine ? { endLine } : {}) }
      }
      const viewer = artifactViewerRegistry.findViewer(artifact)
      if (viewer) {
        openArtifact(artifact, viewer.id)
        return
      }
      useSidecarStore.getState().revealFileInTree(
        currentSession.id,
        currentSession.agent_id,
        fullPath,
        currentSession.workspace || undefined,
        currentSession.project_name || currentSession.title,
        currentSession.connection_id || undefined,
      )
      return
    }
    window.open(`/api/v1/files/raw?path=${encodeURIComponent(fullPath)}&download=1`, '_blank')
  }

  const runbookSteps = useMemo(() => {
    if (!hasSqlCandidate || !sqlExec.enabled || !currentSession || isOfficeMode || fileSourceScope) return []
    return extractSqlRunbookSteps(normalizedValue, {
      workspace: currentSession.workspace,
      resolvedPaths: effectiveResolvedPaths,
      rootFiles: effectiveRootFiles,
      resolvePath: resolvePathWithWorkspace,
      onlyLinkedFiles: true,
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    hasSqlCandidate,
    sqlExec.enabled,
    currentSession,
    isOfficeMode,
    fileSourceScope,
    normalizedValue,
    effectiveResolvedPaths,
    effectiveRootFiles,
    explicitLinks,
  ])

  const showRunbookCard = runbookSteps.length >= 2 && sqlExec.enabled && Boolean(currentSession) && !isOfficeMode
  const runbookMessageKey = useMemo(
    () => messageId || `msg:${hashSqlSnippet(value)}`,
    [messageId, value],
  )
  const runbookRunKeySet = useMemo(() => {
    const set = new Set<string>()
    if (showRunbookCard) {
      for (const step of runbookSteps) {
        set.add(step.runKey)
      }
    }
    return set
  }, [runbookSteps, showRunbookCard])

  const fileRuns = Object.values(sqlExec.runs).filter(
    (r) => r.sourceKind === 'file' && !runbookRunKeySet.has(r.id),
  )

  useEffect(() => {
    setFailedLinkedImages((prev) => (prev.size > 0 ? new Set() : prev))
  }, [normalizedValue, currentSession?.id, currentSession?.connection_id])

  const markLinkedImageFailed = useCallback((src: string) => {
    setFailedLinkedImages((prev) => {
      if (prev.has(src)) return prev
      const next = new Set(prev)
      next.add(src)
      return next
    })
  }, [])

  interface ResolvedMarkdownImage {
    src: string
    downloadUrl?: string
    fullPath: string
    dedupKey: string
    menuKind?: 'url' | 'file'
    menuTarget?: string
    menuSession?: Session | null
  }

  const resolveMarkdownImageTarget = (rawTarget: string, isImg: boolean): ResolvedMarkdownImage | null => {
    const parsed = parseFileHref(rawTarget).path
    if (!parsed) return null
    const isHttp = /^https?:\/\//i.test(parsed)
    if (fileSourceScope && !isHttp && isFileLink(rawTarget, parsed)) {
      const registered = findGroupFile(fileSourceScope.files, parsed)
      if (!registered) return null
      if (!isImg && !isImagePath(registered.path)) return null
      const groupSession = groupFileSession(registered)
      const ref = resolveArtifactFromPath(registered.path.replace(/%/g, '%25'), groupSession, {
        name: registered.name.replace(/%/g, '%25'),
      })
      const dlQuery = new URLSearchParams({ path: registered.path, download: '1' })
      if (groupSession.id) dlQuery.set('session_id', groupSession.id)
      if (groupSession.connection_id) dlQuery.set('connection_id', groupSession.connection_id)
      appendAuthToken(dlQuery)
      return {
        src: ref.readUrl,
        downloadUrl: `/api/v1/files/raw?${dlQuery.toString()}`,
        fullPath: registered.path,
        dedupKey: normalizeComparablePath(registered.path),
        menuKind: 'file',
        menuTarget: registered.path,
        menuSession: groupSession,
      }
    }
    if ((!isHttp && isFileLink(rawTarget, parsed) && (isImg || isImagePath(parsed))) || (isHttp && isLocalPath(parsed) && (isImg || isImagePath(parsed)))) {
      const fp = resolvePathWithWorkspace(parsed)
      const q = new URLSearchParams({ path: fp })
      if (currentSession?.id) q.set('session_id', currentSession.id)
      if (currentSession?.connection_id) q.set('connection_id', currentSession.connection_id)
      appendAuthToken(q)
      const src = `/api/v1/files/raw?${q.toString()}`
      const dlQuery = new URLSearchParams({ path: fp, download: '1' })
      if (currentSession?.id) dlQuery.set('session_id', currentSession.id)
      if (currentSession?.connection_id) dlQuery.set('connection_id', currentSession.connection_id)
      appendAuthToken(dlQuery)
      return {
        src,
        downloadUrl: `/api/v1/files/raw?${dlQuery.toString()}`,
        fullPath: fp,
        dedupKey: isAbsoluteLocalPath(fp) ? normalizeComparablePath(fp) : src,
        menuKind: isHttp ? 'url' : 'file',
        menuTarget: isHttp ? parsed : fp,
      }
    }
    if (isImg && /^(?:https?:\/\/|\/api\/v1\/)/i.test(parsed)) {
      return {
        src: parsed,
        fullPath: parsed,
        dedupKey: parsed,
        menuKind: /^https?:\/\//i.test(parsed) ? 'url' : undefined,
        menuTarget: /^https?:\/\//i.test(parsed) ? parsed : undefined,
      }
    }
    if (!isImg && isApiImageUrl(parsed)) {
      return {
        src: parsed,
        fullPath: parsed,
        dedupKey: parsed,
      }
    }
    return null
  }

  interface LinkedImagePreview extends ResolvedMarkdownImage {
    label: string
    filename: string
  }

  const linkedImagePreviews = useMemo<LinkedImagePreview[]>(() => {
    const scanned = scanMarkdownLinks(normalizedValue)
    if (scanned.length === 0) return []
    const embeddedKeys = new Set<string>()
    for (const item of scanned) {
      if (!item.isImg) continue
      const resolved = resolveMarkdownImageTarget(item.rawTarget, true)
      if (!resolved) continue
      embeddedKeys.add(resolved.src)
      embeddedKeys.add(resolved.dedupKey)
    }

    const previews: LinkedImagePreview[] = []
    const seenKeys = new Set<string>()
    for (const item of scanned) {
      if (item.isImg) continue
      if (previews.length >= 24) break
      const resolved = resolveMarkdownImageTarget(item.rawTarget, false)
      if (!resolved) continue
      if (
        embeddedKeys.has(resolved.src)
        || embeddedKeys.has(resolved.dedupKey)
        || seenKeys.has(resolved.src)
        || seenKeys.has(resolved.dedupKey)
      ) {
        continue
      }
      seenKeys.add(resolved.src)
      seenKeys.add(resolved.dedupKey)
      const { label, filename } = formatLinkedImageLabel(item.label, resolved.fullPath)
      previews.push({ ...resolved, label, filename })
    }
    return previews
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    normalizedValue,
    fileSourceScope,
    currentSession?.id,
    currentSession?.connection_id,
    currentSession?.workspace,
    effectiveResolvedPaths,
    explicitLinks,
  ])

  const visibleLinkedImages = useMemo(
    () => linkedImagePreviews.filter((item) => !failedLinkedImages.has(item.src)),
    [linkedImagePreviews, failedLinkedImages],
  )

  const collectMarkdownImageUrls = (): string[] => {
    const allUrls: string[] = []
    const seen = new Set<string>()
    for (const item of scanMarkdownLinks(normalizedValue, { includeCarouselFence: true })) {
      const resolved = resolveMarkdownImageTarget(item.rawTarget, item.isImg)
      if (!resolved) continue
      if (failedLinkedImages.has(resolved.src)) continue
      if (!seen.has(resolved.src) && !seen.has(resolved.dedupKey)) {
        seen.add(resolved.src)
        seen.add(resolved.dedupKey)
        allUrls.push(resolved.src)
      }
    }
    return allUrls
  }

  const openImageWithGallery = (targetSrc: string) => {
    const allUrls = collectMarkdownImageUrls()
    const gallery = allUrls.length > 1
      ? (allUrls.includes(targetSrc) ? allUrls : [targetSrc, ...allUrls])
      : undefined
    if (gallery && onGalleryClick) {
      onGalleryClick(targetSrc, gallery)
      return
    }
    if (onImageClick) {
      onImageClick(targetSrc)
      return
    }
    setFallbackLightbox({ src: targetSrc, images: gallery })
  }

  const carouselContextValue = {
    insideCarousel: Boolean(parentCarouselCtx?.insideCarousel),
    renderSlide: (slideMarkdown: string) => (
      <MarkdownCarouselContext.Provider value={{ insideCarousel: true, renderSlide: () => null }}>
        <MarkdownContent
          value={slideMarkdown}
          session={session}
          onImageClick={openImageWithGallery}
          onGalleryClick={(src) => openImageWithGallery(src)}
        />
      </MarkdownCarouselContext.Provider>
    ),
  }

  return (
    <MarkdownSessionContext.Provider value={currentSession ?? null}>
    <MarkdownSqlExecContext.Provider value={sqlExec}>
    <MarkdownCarouselContext.Provider value={carouselContextValue}>
    <div className="markdown-content">
      <ReactMarkdown
        remarkPlugins={[[remarkGfm, { singleTilde: false }]]}
        skipHtml
        urlTransform={(url) => url}
        components={{
          a: (props) => {
            const { href, children, ...rest } = props
            const parsedHref = parseFileHref(href)
            const cleaned = parsedHref.path
            const httpUrl = /^https?:\/\//i.test(cleaned)
            if (fileSourceScope && !httpUrl && isFileLink(href, cleaned)) {
              return findGroupFile(fileSourceScope.files, cleaned)
                ? <GroupFileLink href={cleaned} onImageClick={onImageClick}>{children}</GroupFileLink>
                : <span title={fileSourceScope.checking ? '文件正在核验' : '文件来源尚未核验'}>{children}</span>
            }

            if ((httpUrl && isLocalPath(cleaned)) || isFileLink(href, cleaned)) {
              const fullPath = resolvePathWithWorkspace(cleaned)
              const menuTarget = httpUrl ? cleaned : fullPath
              const menuKind = httpUrl ? 'url' : 'file'
              if (isImagePath(cleaned)) {
                const query = new URLSearchParams({ path: fullPath })
                if (currentSession?.id) query.set('session_id', currentSession.id)
                if (currentSession?.connection_id) query.set('connection_id', currentSession.connection_id)
                appendAuthToken(query)
                const rawUrl = `/api/v1/files/raw?${query.toString()}`
                const openImage = () => {
                  closeHoverNow()
                  openImageWithGallery(rawUrl)
                }
                const displayName = childrenPlainText(children).trim() || cleaned.split(/[\\/]/).pop() || cleaned
                return (
                  <button
                    type="button"
                    className="markdown-local-link markdown-image-link is-tone-image"
                    onClick={openImage}
                    onMouseEnter={(e) => scheduleHoverOpen(e.currentTarget, {
                      path: fullPath,
                      displayName,
                      readUrl: rawUrl,
                      isImage: true,
                      isNonPreviewable: false,
                      onOpen: openImage,
                    })}
                    onMouseLeave={scheduleHoverClose}
                    onContextMenu={(event) => {
                      closeHoverNow()
                      openLinkMenu(event, menuKind, menuTarget)
                    }}
                  >
                    <IconPhoto size={13} aria-hidden="true" />
                    <span className="markdown-local-link-label">{children}</span>
                  </button>
                )
              }

              const dummyArtifact = currentSession ? resolveArtifactFromPath(fullPath.replace(/%/g, '%25'), currentSession) : null
              const matchedViewer = dummyArtifact ? artifactViewerRegistry.findViewer(dummyArtifact) : null
              const { Icon, tone } = pickFilePillStyle(cleaned, matchedViewer)
              const lineLabel = parsedHref.line
                ? parsedHref.endLine && parsedHref.endLine !== parsedHref.line
                  ? `:${parsedHref.line}-${parsedHref.endLine}`
                  : `:${parsedHref.line}`
                : ''
              const labelAlreadyHasLine = lineLabel && /:\d+/.test(childrenPlainText(children))
              const linkClass = matchedViewer
                ? `markdown-local-link markdown-file-link markdown-${matchedViewer.id.replace('-viewer', '')}-link is-tone-${tone}`
                : `markdown-local-link markdown-file-link is-tone-${tone}`
              const displayName = childrenPlainText(children).trim() || cleaned.split(/[\\/]/).pop() || cleaned
              const previewUrl = buildRawPreviewUrl(httpUrl ? cleaned : fullPath, httpUrl)
              const openFile = () => {
                closeHoverNow()
                void handleOpenLocalFile(cleaned, parsedHref.line, parsedHref.endLine)
              }

              const sqlDisplayPathHint =
                isSqlFilePath(fullPath)
                  ? !isAbsoluteLocalPath(cleaned) && !httpUrl
                    ? stripSqlLocationSuffix(cleaned)
                    : !isAbsoluteLocalPath(displayName) && /[\\/]/.test(displayName) && isSqlFilePath(displayName)
                      ? stripSqlLocationSuffix(displayName)
                      : undefined
                  : undefined

              const filePillButton = (
                <button
                  type="button"
                  className={linkClass}
                  onClick={openFile}
                  onMouseEnter={(e) => scheduleHoverOpen(e.currentTarget, {
                    path: fullPath,
                    displayName,
                    readUrl: previewUrl,
                    isImage: false,
                    isVideo: Boolean(videoMediaType(cleaned)),
                    isNonPreviewable: isNonPreviewableFile(cleaned),
                    line: parsedHref.line,
                    endLine: parsedHref.endLine,
                    onOpen: openFile,
                  })}
                  onMouseLeave={scheduleHoverClose}
                  onContextMenu={(event) => {
                    closeHoverNow()
                    openLinkMenu(event, menuKind, menuTarget, sqlDisplayPathHint)
                  }}
                >
                  <Icon size={13} aria-hidden="true" />
                  <span className="markdown-local-link-label">{children}</span>
                  {lineLabel && !labelAlreadyHasLine && (
                    <span className="markdown-local-link-line">{lineLabel}</span>
                  )}
                </button>
              )

              const cleanSqlPathForCheck = isSqlFilePath(fullPath) ? stripSqlLocationSuffix(fullPath) : ''
              const suppressDuplicateSqlRun =
                Boolean(cleanSqlPathForCheck) &&
                GENERIC_ACTION_LINK_RE.test(displayName) &&
                sqlPathsWithFilenameLink.has(normalizeComparablePath(cleanSqlPathForCheck))

              if (sqlExec.enabled && currentSession && isSqlFilePath(fullPath) && !suppressDuplicateSqlRun) {
                const cleanSqlPath = cleanSqlPathForCheck
                const fileRunKey = `file:${cleanSqlPath}`
                const fileRun = sqlExec.runs[fileRunKey]
                const canonicalFileKey = resolveCanonicalSqlFileKey({
                  sourcePath: cleanSqlPath,
                  displayPath: sqlDisplayPathHint,
                  workspaceRoots: sqlExec.workspaceRoots,
                  resolvedPaths: effectiveResolvedPaths,
                })
                const rawPersistedFileStatus = canonicalFileKey
                  ? sqlFileStatuses[
                      buildSqlFileStatusEntryKey(
                        sqlExec.fileStatusScopeKey,
                        sqlExec.activeTarget?.id,
                        canonicalFileKey,
                      )
                    ]
                  : undefined
                const currentSqlMtimeMs = canonicalFileKey
                  ? sqlFileObservedMtimes[buildSqlFileMtimeKey(sqlExec.fileStatusScopeKey, canonicalFileKey)]
                  : undefined
                const { effectiveRecord: persistedFileStatus, isStale: fileStale } = evaluateSqlFileStatus(
                  rawPersistedFileStatus,
                  currentSqlMtimeMs,
                )
                const fileBusy = sqlExec.loadingFileKey === fileRunKey || Boolean(fileRun?.running)
                const fileOk = !fileBusy && persistedFileStatus?.status === 'succeeded'
                const fileFailed = !fileBusy && persistedFileStatus?.status === 'failed'
                const isProdTarget = Boolean(sqlExec.activeTarget?.is_prod)
                const targetTitle = sqlExec.activeTarget
                  ? `${formatTargetLabel(sqlExec.activeTarget)}${isProdTarget ? ' [PROD]' : ''}`
                  : '先关联项目数据库'
                const btnStateClass = fileOk ? ' is-ok' : fileFailed ? ' is-error' : isProdTarget ? ' is-prod' : ''
                const mtimeLabel = formatSqlFileMtimeLabel(currentSqlMtimeMs)
                const btnTitle = fileOk
                  ? `已执行 ${displayName}（目标：${targetTitle}${persistedFileStatus?.summaryText ? ` · ${persistedFileStatus.summaryText}` : ''}）· 点击重新执行`
                  : fileFailed
                    ? `上次执行失败（目标：${targetTitle}${persistedFileStatus?.error ? ` · ${persistedFileStatus.error}` : ''}）· 点击重新执行`
                    : fileStale
                      ? `${displayName} 已更新${mtimeLabel ? `（${mtimeLabel}）` : ''}，与上次执行版本不同 · 点击执行最新 SQL（目标：${targetTitle}）`
                      : `原地执行 ${displayName}（目标：${targetTitle}）`

                return (
                  <span className="markdown-sql-file-group">
                    {filePillButton}
                    <button
                      type="button"
                      className={`markdown-sql-file-run-btn${btnStateClass}`}
                      disabled={fileBusy}
                      aria-label={`原地执行 SQL 文件 ${displayName}`}
                      title={btnTitle}
                      onClick={(event) => {
                        event.stopPropagation()
                        closeHoverNow()
                        void sqlExec.triggerFileRun(fullPath, sqlDisplayPathHint)
                      }}
                    >
                      {fileBusy ? (
                        <IconLoader2 size={11} className="astrorder-spin" aria-hidden="true" />
                      ) : fileOk ? (
                        <IconCheck size={11} aria-hidden="true" />
                      ) : fileFailed ? (
                        <IconAlertCircle size={11} aria-hidden="true" />
                      ) : (
                        <IconPlayerPlay size={10} aria-hidden="true" />
                      )}
                      <span>{fileOk ? '已执行' : fileFailed ? '重跑' : '执行'}</span>
                    </button>
                  </span>
                )
              }

              return filePillButton
            }

            const safe = safeUrl(href)
            if (!safe) return <>{children}</>

            const isArtifactUrl = httpUrl && artifactViewerRegistry.isSupportedExtension(safe)
            if (isArtifactUrl && currentSession) {
              const dummy = resolveArtifactFromPath(safe, currentSession)
              const matched = artifactViewerRegistry.findViewer(dummy)
              const { Icon, tone } = pickFilePillStyle(safe, matched)

              return (
                <button
                  type="button"
                  className={`markdown-local-link markdown-file-link is-tone-${tone}`}
                  onClick={() => void handleOpenLocalFile(safe)}
                  onContextMenu={(event) => openLinkMenu(event, 'url', safe)}
                  title={`在工作台打开：${safe}`}
                >
                  <Icon size={13} aria-hidden="true" />
                  <span className="markdown-local-link-label">{children}</span>
                </button>
              )
            }

            const external = /^(?:https?:|mailto:)/i.test(safe)
            return (
              <Anchor
                {...rest}
                href={safe}
                target={external ? '_blank' : undefined}
                rel={external ? 'noreferrer' : undefined}
                onContextMenu={httpUrl ? (event) => openLinkMenu(event, 'url', cleaned) : undefined}
              >
                {children}
                {external && <IconExternalLink className="markdown-external-icon" size={13} aria-hidden="true" />}
              </Anchor>
            )
          },
          blockquote: ({ children }) => {
            const callout = parseCalloutBlockquote(children)
            if (callout) {
              const Icon = CALLOUT_ICONS[callout.kind]
              return (
                <aside className={`markdown-callout is-${callout.kind}`} role="note">
                  <div className="markdown-callout-title">
                    <Icon size={15} aria-hidden="true" />
                    <span>{callout.label}</span>
                  </div>
                  <div className="markdown-callout-body">{callout.children}</div>
                </aside>
              )
            }
            return <blockquote>{children}</blockquote>
          },
          img: (props) => {
            const cleaned = cleanHref(props.src)
            const isFile = /^file:\/\//i.test(props.src || '') || /^[a-zA-Z]:[/\\]/.test(cleaned) || (
              !/^(?:[a-z][a-z\d+.-]*:|\/\/|\/api\/|#)/i.test(cleaned) && (isLocalPath(cleaned) || isImagePath(cleaned))
            )
            if (fileSourceScope && isFile) {
              return findGroupFile(fileSourceScope.files, cleaned)
                ? <GroupFileLink href={cleaned} image={props.alt || '图片'} onImageClick={onImageClick} />
                : <span title={fileSourceScope.checking ? '图片正在核验' : '图片来源尚未核验'}>{props.alt || '图片'}</span>
            }
            let src = safeUrl(cleaned)
            let filePath = ''
            if (isFile) {
              const fullPath = resolvePathWithWorkspace(cleaned)
              filePath = fullPath
              const query = new URLSearchParams({ path: fullPath })
              if (currentSession?.id) query.set('session_id', currentSession.id)
              if (currentSession?.connection_id) query.set('connection_id', currentSession.connection_id)
              appendAuthToken(query)
              src = `/api/v1/files/raw?${query.toString()}`
            }
            if (!src) return null
            const menuKind = isFile ? 'file' : /^https?:\/\//i.test(cleaned) ? 'url' : null
            const onContextMenu = menuKind ? (event: React.MouseEvent) => openLinkMenu(event, menuKind, isFile ? filePath : cleaned) : undefined
            return (
              <button
                type="button"
                className="markdown-image-button"
                onClick={() => openImageWithGallery(src)}
                onContextMenu={onContextMenu}
                aria-label={`放大图片：${props.alt || ''}`}
              >
                <img src={src} alt={props.alt || ''} loading="lazy" />
              </button>
            )
          },
          table: (props) => <div className="markdown-table-wrap"><table>{props.children}</table></div>,
          pre: MarkdownPre,
        }}
      >
        {normalizedValue}
      </ReactMarkdown>
      {visibleLinkedImages.length > 0 && (
        <div
          className={`markdown-linked-images${visibleLinkedImages.length === 1 ? ' is-single' : ' is-grid'}`}
          role="group"
          aria-label="回复图片预览"
        >
          {visibleLinkedImages.map((item) => (
            <figure key={item.src} className="markdown-linked-image-card">
              <button
                type="button"
                className="markdown-linked-image-trigger"
                onClick={() => openImageWithGallery(item.src)}
                onContextMenu={
                  item.menuKind && item.menuTarget
                    ? (event) => openLinkMenu(event, item.menuKind!, item.menuTarget!, undefined, item.menuSession)
                    : undefined
                }
                aria-label="放大查看图片"
                title={`点击放大查看：${item.label}`}
              >
                <img
                  src={item.src}
                  alt={item.label}
                  loading="lazy"
                  onError={() => markLinkedImageFailed(item.src)}
                />
              </button>
              <figcaption className="markdown-linked-image-footer">
                <span className="markdown-linked-image-caption" title={item.fullPath || item.label}>
                  {item.label}
                </span>
                {item.downloadUrl && (
                  <button
                    type="button"
                    className="markdown-linked-image-download"
                    aria-label="下载原图"
                    title={`下载 ${item.filename}`}
                    onClick={(event) => {
                      event.stopPropagation()
                      void downloadFile(item.downloadUrl!, item.filename)
                    }}
                  >
                    <IconDownload size={13} aria-hidden="true" />
                  </button>
                )}
              </figcaption>
            </figure>
          ))}
        </div>
      )}
      {showRunbookCard && (
        <Suspense fallback={null}>
          <SqlRunbookCard
            steps={runbookSteps}
            sqlExec={sqlExec}
            session={currentSession}
            messageKey={runbookMessageKey}
            hasDatabaseTool={hasDatabaseTool}
            resolvedPaths={effectiveResolvedPaths}
          />
        </Suspense>
      )}
      {fileRuns.length > 0 && (
        <div className="markdown-sql-file-results">
          <Suspense fallback={null}>
            {fileRuns.map((run) => (
              <InlineSqlResultCard
                key={run.id}
                record={run}
                session={currentSession}
                onCancel={() => sqlExec.cancelRun(run.id)}
                onClose={() => sqlExec.closeRun(run.id)}
                onOpenInDbx={
                  hasActiveDatabaseTool() && currentSession
                    ? () => {
                        const path = run.id.replace(/^file:/, '')
                        void openSqlFileInDatabaseTool({ path, session: currentSession })
                      }
                    : undefined
                }
              />
            ))}
          </Suspense>
        </div>
      )}
      {linkMenu && (
        <MarkdownLinkMenu
          target={linkMenu}
          session={linkMenu.session ?? currentSession}
          onExecuteSqlFile={
            sqlExec.enabled && currentSession
              ? (path) => void sqlExec.triggerFileRun(path, linkMenu.displayPath)
              : undefined
          }
          onClose={() => setLinkMenu(null)}
        />
      )}
      {hoverTarget && (
        <FileLinkHoverPreview
          target={hoverTarget}
          officeMode={isOfficeMode}
          onMouseEnter={clearHoverTimers}
          onMouseLeave={scheduleHoverClose}
          onCopyFile={currentSession ? (resolvedPath) => copyFilesToClipboard([resolvedPath || hoverTarget.path], {
            sessionId: currentSession.id,
            connectionId: currentSession.connection_id || null,
          }) : undefined}
          onOpen={(resolvedPath) => {
            if (resolvedPath) {
              void handleOpenLocalFile(resolvedPath, hoverTarget.line, hoverTarget.endLine)
              return
            }
            hoverTarget.onOpen()
          }}
          onClose={closeHoverNow}
        />
      )}
      {visualizations.paths.map(path => <CodexVisualization key={path} path={path} session={currentSession} />)}
      {sqlExec.confirmState && (
        <Suspense fallback={null}>
          <SqlExecuteConfirmModal
            request={sqlExec.confirmState.request}
            targets={sqlExec.targets}
            onChangeTarget={sqlExec.changeConfirmTarget}
            onOpenInDbx={
              hasActiveDatabaseTool() && currentSession
                ? () => {
                    const req = sqlExec.confirmState?.request
                    if (!req) return
                    if (req.sourceKind === 'file' && req.sourcePath) {
                      void openSqlFileInDatabaseTool({ path: req.sourcePath, session: currentSession })
                    } else {
                      openSqlSnippetInDatabaseTool({ sql: req.sql, session: currentSession })
                    }
                  }
                : undefined
            }
            onCancel={() => sqlExec.setConfirmState(null)}
            onConfirm={sqlExec.confirmAndRun}
          />
        </Suspense>
      )}
      {sqlExec.bindModalOpened && sqlExec.identity && (
        <Suspense fallback={null}>
          <ProjectDatabaseModal
            opened={sqlExec.bindModalOpened}
            onClose={() => sqlExec.setBindModalOpened(false)}
            projectKey={sqlExec.identity.projectKey}
            workspaceKey={sqlExec.identity.workspaceKey}
            projectLabel={sqlExec.identity.projectLabel}
            onSaved={sqlExec.handleBindModalSaved}
          />
        </Suspense>
      )}
      {fallbackLightbox && (
        <Suspense fallback={null}>
          <ImageLightbox
            src={fallbackLightbox.src}
            images={fallbackLightbox.images}
            onClose={() => setFallbackLightbox(null)}
          />
        </Suspense>
      )}
    </div>
    </MarkdownCarouselContext.Provider>
    </MarkdownSqlExecContext.Provider>
    </MarkdownSessionContext.Provider>
  )
})
