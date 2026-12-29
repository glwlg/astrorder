import { useCallback, useEffect, useRef, useState } from 'react'
import { ActionIcon, Button, Group, LoadingOverlay, Menu, Paper, SegmentedControl, Select, Stack, Text, Tooltip } from '@mantine/core'
import { IconBook2, IconCode, IconDatabase, IconDeviceFloppy, IconDots, IconDownload, IconExternalLink, IconFileText, IconFolderSearch, IconQuote, IconRefresh, IconSparkles } from '@tabler/icons-react'
import { BlackboardItemRenderer } from '../../../monitor/BlackboardJsonRender'
import Editor from '@monaco-editor/react'
import { downloadFile, openFileWithSystemApp } from '../../fileTransfer'
import type { ViewerContext } from '../../types'
import { authenticatedApiFetch } from '../../../../api/client'
import { scopeKey } from '../../../../domain/semantics'
import { useAstrorderStore } from '../../../../state/store'
import { isSqlFilePath, openSqlFileInDatabaseTool, useHasDatabaseTool } from '../../databaseTool'
import { ExportMenu } from '../../../office/export/ExportMenu'
import { useIsOfficeExperience } from '../../../office/appProfile'
import { useSidecarStore } from '../../sidecarStore'
import { dispatchQuoteToComposer } from '../../../chat/composerEvents'
import { MarkdownPreviewView } from './MarkdownPreviewView'
import { MarkdownRefineView } from './MarkdownRefineView'
import { RichDocumentEditor } from './RichDocumentEditor'

const LEGACY_OFFICE_EXT_RE = /\.(?:doc|xls|ppt|wps|et|dps)$/i

const EXT_TO_LANG: Record<string, string> = {
  ts: 'typescript',
  tsx: 'typescript',
  js: 'javascript',
  jsx: 'javascript',
  py: 'python',
  json: 'json',
  rs: 'rust',
  go: 'go',
  c: 'c',
  cpp: 'cpp',
  h: 'c',
  css: 'css',
  scss: 'scss',
  less: 'less',
  html: 'html',
  xml: 'xml',
  sql: 'sql',
  yaml: 'yaml',
  yml: 'yaml',
  sh: 'shell',
  bash: 'shell',
  bat: 'bat',
  ps1: 'powershell',
  md: 'markdown',
  dockerfile: 'dockerfile',
}

function detectLanguage(fileName: string): string {
  const lower = fileName.toLowerCase()
  if (lower.endsWith('dockerfile')) return 'dockerfile'
  const dot = lower.lastIndexOf('.')
  if (dot === -1) return 'plaintext'
  const ext = lower.slice(dot + 1)
  return EXT_TO_LANG[ext] || 'plaintext'
}

function decodeText(bytes: Uint8Array): { text: string; readOnly: boolean } {
  const utf16 = bytes[0] === 255 && bytes[1] === 254 ? 'utf-16le' : bytes[0] === 254 && bytes[1] === 255 ? 'utf-16be' : null
  const text = new TextDecoder(utf16 || 'utf-8', { fatal: true }).decode(bytes)
  if (/[\x00-\x08\x0e-\x1f]/.test(text)) throw new Error('此文件包含二进制内容，无法作为文本打开')
  return { text, readOnly: Boolean(utf16) }
}

export function MonacoViewer({ artifact, session: sourceSession, onSave, onDirtyChange, toolbarAction, isActive = true, surface = 'desktop' }: ViewerContext) {
  const isMobileSurface = surface === 'mobile'
  const storedSession = useAstrorderStore((state) => state.sessions[scopeKey(artifact.agentId, artifact.sessionId)])
  const session = sourceSession === undefined ? storedSession || null : sourceSession
  const onDirtyChangeRef = useRef(onDirtyChange)
  onDirtyChangeRef.current = onDirtyChange

  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [content, setContent] = useState('')
  const [language, setLanguage] = useState(() => detectLanguage(artifact.name))
  const isMarkdown = /\.(?:md|markdown)$/i.test(artifact.name)
  const isLegacyOfficeBinary = LEGACY_OFFICE_EXT_RE.test(artifact.name)
  const isOfficeMode = useIsOfficeExperience(session)
  const hasDatabaseTool = useHasDatabaseTool() && !isOfficeMode
  const isSqlDocument = language === 'sql' || isSqlFilePath(artifact.path || artifact.name)
  const targetLine = typeof (artifact.metadata as { line?: unknown } | undefined)?.line === 'number'
    ? (artifact.metadata as { line: number }).line
    : undefined
  const targetEndLine = typeof (artifact.metadata as { endLine?: unknown } | undefined)?.endLine === 'number'
    ? (artifact.metadata as { endLine: number }).endLine
    : undefined
  const preferRichStudio = Boolean((artifact.metadata as { preferRich?: unknown } | undefined)?.preferRich)
  const inlineEditable = Boolean((artifact.metadata as { inlineEditable?: unknown } | undefined)?.inlineEditable)
  const [mdMode, setMdMode] = useState<'preview' | 'rich' | 'refine' | 'source'>(() => {
    if (!isMarkdown) return 'source'
    if (targetLine) return 'source'
    if (preferRichStudio) return 'rich'
    return 'preview'
  })
  const isReadingMode = mdMode !== 'source'
  const [dirty, setDirty] = useState(false)
  const [saving, setSaving] = useState(false)
  const [encodingReadOnly, setEncodingReadOnly] = useState(false)
  const [visualRendered, setVisualRendered] = useState<any>(null)
  const [visualizing, setVisualizing] = useState(false)
  const [isVisualMode, setIsVisualMode] = useState(false)

  const handleVisualize = async () => {
    if (visualRendered) {
      setIsVisualMode(!isVisualMode)
      return
    }
    if (!content.trim() || visualizing) return
    setVisualizing(true)
    try {
      const res = await authenticatedApiFetch('/api/v1/agent/invoke', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          capability: 'blackboard.auto_render',
          input: {
            key: 'temp_preview',
            content: content.slice(0, 3500),
            title: artifact.name || '工件智能视觉化',
          }
        })
      })
      if (res.ok) {
        const data = await res.json()
        setVisualRendered(data.rendered)
        setIsVisualMode(true)
      }
    } catch {
      // fallback
    } finally {
      setVisualizing(false)
    }
  }
  const initialContentRef = useRef('')

  const inlineContent = typeof artifact.metadata?.inlineContent === 'string' ? artifact.metadata.inlineContent : null

  const fetchContent = useCallback(async () => {
    if (isLegacyOfficeBinary) {
      setLoading(false)
      setError(null)
      return
    }
    setLoading(true)
    setError(null)
    try {
      if (inlineContent !== null) {
        setEncodingReadOnly(!inlineEditable)
        setContent(inlineContent)
        initialContentRef.current = inlineContent
        setDirty(false)
        onDirtyChangeRef.current?.(false)
        return
      }
      const res = await authenticatedApiFetch(artifact.readUrl)
      if (!res.ok) throw new Error(`读取失败 (${res.status})`)
      let decoded: ReturnType<typeof decodeText>
      try {
        decoded = decodeText(new Uint8Array(await res.arrayBuffer()))
      } catch (reason) {
        if (reason instanceof TypeError) throw new Error('文件编码不受支持，无法作为文本打开')
        throw reason
      }
      const { text, readOnly } = decoded
      setEncodingReadOnly(readOnly)
      setContent(text)
      initialContentRef.current = text
      setDirty(false)
      onDirtyChangeRef.current?.(false)
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : '文件读取失败'
      setError(msg)
    } finally {
      setLoading(false)
    }
  }, [artifact.readUrl, inlineContent, isLegacyOfficeBinary])

  useEffect(() => {
    void fetchContent()
  }, [fetchContent])

  const editorRef = useRef<any>(null)
  const revealTargetLine = useCallback((editor: any, line?: number, endLine?: number) => {
    if (!editor || typeof line !== 'number' || line <= 0) return
    setTimeout(() => {
      try {
        editor.revealLineInCenter(line)
        if (typeof endLine === 'number' && endLine >= line) {
          editor.setSelection({
            startLineNumber: line,
            startColumn: 1,
            endLineNumber: endLine,
            endColumn: 1000,
          })
        } else {
          editor.setPosition({ lineNumber: line, column: 1 })
        }
      } catch {}
    }, 80)
  }, [])

  const handleEditorMount = (editor: any) => {
    editorRef.current = editor
    revealTargetLine(editor, targetLine, targetEndLine)
  }

  useEffect(() => {
    if (targetLine) {
      if (isMarkdown) setMdMode('source')
      revealTargetLine(editorRef.current, targetLine, targetEndLine)
    }
  }, [isMarkdown, revealTargetLine, targetEndLine, targetLine])

  const handleEditorChange = (value: string | undefined) => {
    const val = value ?? ''
    setContent(val)
    const isNowDirty = val !== initialContentRef.current
    setDirty(isNowDirty)
    onDirtyChangeRef.current?.(isNowDirty)
  }

  const handleSave = useCallback(async () => {
    if (!onSave || !artifact.writable || encodingReadOnly || loading || error) return
    setSaving(true)
    try {
      const ok = await onSave(content)
      if (ok) {
        initialContentRef.current = content
        setDirty(false)
        onDirtyChangeRef.current?.(false)
      }
    } finally {
      setSaving(false)
    }
  }, [artifact.writable, content, onSave, encodingReadOnly, loading, error])

  // 监听键盘快捷键 (Ctrl+S / Cmd+S)
  useEffect(() => {
    if (!isActive) return
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && (e.key === 's' || e.key === 'S')) {
        e.preventDefault()
        e.stopPropagation()
        if (dirty && !saving) {
          void handleSave()
        }
      }
    }
    window.addEventListener('keydown', onKeyDown, { capture: true })
    return () => {
      window.removeEventListener('keydown', onKeyDown, { capture: true })
    }
  }, [dirty, saving, handleSave, isActive])

  const handleQuoteMobile = () => {
    const selected = typeof window !== 'undefined' ? window.getSelection()?.toString().trim() || '' : ''
    const refLabel = artifact.path || artifact.name
    const quotedSelection = selected
      ? isOfficeMode
        ? selected.slice(0, 1200).split('\n').map((line) => `> ${line}`).join('\n')
        : `\`\`\`\n${selected.slice(0, 1200)}\n\`\`\``
      : ''
    const text = selected
      ? `参考 ${artifact.name || refLabel}：\n${quotedSelection}\n`
      : `参考 \`${refLabel}\` `
    dispatchQuoteToComposer({
      agentId: session?.agent_id || artifact.agentId,
      sessionId: session?.id || artifact.sessionId,
      text,
    })
  }

  return (
    <div className={`monaco-viewer-pane${isMobileSurface ? ' is-mobile-surface' : ''}`} style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      {isMobileSurface ? (
        <div className="monaco-mobile-toolbar">
          <div className="monaco-mobile-toolbar-main">
            {isMarkdown ? (
              <SegmentedControl
                size="xs"
                aria-label="文档视图模式"
                value={mdMode}
                onChange={(val) => setMdMode(val as 'preview' | 'rich' | 'refine' | 'source')}
                data={[
                  { value: 'preview', label: '阅读' },
                  { value: 'rich', label: '写作' },
                  { value: 'refine', label: '精修' },
                  { value: 'source', label: '源码' },
                ]}
              />
            ) : (
              <Text size="xs" fw={600} truncate title={artifact.name} style={{ minWidth: 0 }}>
                {artifact.name}
              </Text>
            )}
            {dirty && (
              <Text size="xs" c="yellow" fw={600} style={{ flexShrink: 0 }}>
                ●
              </Text>
            )}
          </div>
          <div className="monaco-mobile-toolbar-actions">
            {artifact.writable && !encodingReadOnly && onSave && dirty && (
              <Button
                size="compact-xs"
                variant="filled"
                color="blue"
                leftSection={<IconDeviceFloppy size={13} />}
                loading={saving}
                onClick={() => void handleSave()}
              >
                保存
              </Button>
            )}
            {isMarkdown && (
              <ExportMenu
                markdown={content}
                title={artifact.name.replace(/\.(md|markdown)$/i, '')}
                fileName={artifact.name.replace(/\.(md|markdown)$/i, '')}
                variant="button"
                buttonLabel="导出"
                workspace={session?.workspace || undefined}
                sessionId={artifact.sessionId}
                connectionId={artifact.connectionId}
              />
            )}
            <Menu shadow="md" position="bottom-end" withinPortal>
              <Menu.Target>
                <ActionIcon variant="subtle" size="sm" aria-label="更多操作">
                  <IconDots size={16} />
                </ActionIcon>
              </Menu.Target>
              <Menu.Dropdown>
                <Menu.Item leftSection={<IconQuote size={14} />} onClick={handleQuoteMobile}>
                  引用到对话输入框
                </Menu.Item>
                {artifact.path && artifact.mediaType !== 'application/x-directory' && (
                  <Menu.Item
                    leftSection={<IconFolderSearch size={14} />}
                    onClick={() =>
                      useSidecarStore.getState().revealFileInTree(
                        artifact.sessionId,
                        artifact.agentId,
                        artifact.path!,
                        session?.workspace || undefined,
                        session?.project_name || session?.title,
                        artifact.connectionId,
                      )
                    }
                  >
                    在文件树中定位
                  </Menu.Item>
                )}
                {isSqlDocument && hasDatabaseTool && (
                  <Menu.Item
                    leftSection={<IconDatabase size={14} />}
                    onClick={() => {
                      void openSqlFileInDatabaseTool({
                        path: artifact.path || artifact.name,
                        session,
                        sessionId: artifact.sessionId,
                        agentId: artifact.agentId,
                        connectionId: artifact.connectionId,
                        content,
                      })
                    }}
                  >
                    在数据库工具打开
                  </Menu.Item>
                )}
                {!isOfficeMode && !isLegacyOfficeBinary && (
                  <Menu.Item
                    leftSection={isVisualMode ? <IconCode size={14} /> : <IconSparkles size={14} />}
                    onClick={() => void handleVisualize()}
                  >
                    {isVisualMode ? '切回代码视图' : '视觉化卡片'}
                  </Menu.Item>
                )}
                <Menu.Divider />
                <Menu.Item leftSection={<IconRefresh size={14} />} onClick={() => void fetchContent()}>
                  重新加载
                </Menu.Item>
                {artifact.readUrl && (
                  <Menu.Item
                    leftSection={<IconDownload size={14} />}
                    onClick={() => void downloadFile(`${artifact.readUrl}&download=1`, artifact.name)}
                  >
                    下载原文件
                  </Menu.Item>
                )}
              </Menu.Dropdown>
            </Menu>
          </div>
        </div>
      ) : (
      <Paper p="xs" withBorder style={{ borderBottom: '1px solid var(--astr-border)', borderRadius: 0 }}>
        <Group justify="space-between" wrap="nowrap">
          <Group gap="xs" wrap="nowrap" style={{ minWidth: 0 }}>
            <Text size="xs" fw={600} truncate title={artifact.name}>
              {artifact.name}
            </Text>
            {!isOfficeMode && !isLegacyOfficeBinary && (!isMarkdown || mdMode === 'source') && (
              <Select
                size="xs"
                data={[
                  { value: 'typescript', label: 'TypeScript' },
                  { value: 'javascript', label: 'JavaScript' },
                  { value: 'python', label: 'Python' },
                  { value: 'json', label: 'JSON' },
                  { value: 'rust', label: 'Rust' },
                  { value: 'go', label: 'Go' },
                  { value: 'sql', label: 'SQL' },
                  { value: 'yaml', label: 'YAML' },
                  { value: 'shell', label: 'Shell' },
                  { value: 'markdown', label: 'Markdown' },
                  { value: 'plaintext', label: '纯文本' },
                ]}
                value={language}
                onChange={(val) => val && setLanguage(val)}
                style={{ width: 110 }}
              />
            )}
            {dirty && (
              <Text size="xs" c="yellow" fw={500}>
                ● 未保存
              </Text>
            )}
          </Group>
          <Group gap={6} wrap="nowrap">
            {toolbarAction}
            {isMarkdown && (
              <>
                <SegmentedControl
                  size="xs"
                  aria-label="文档视图模式"
                  value={mdMode}
                  onChange={(val) => setMdMode(val as 'preview' | 'rich' | 'refine' | 'source')}
                  data={[
                    { value: 'preview', label: '阅读' },
                    { value: 'rich', label: '富文本' },
                    { value: 'refine', label: '精修' },
                    { value: 'source', label: '源码' },
                  ]}
                />
                <Tooltip label={isReadingMode ? '编辑 Markdown' : '阅读 Markdown'}>
                  <ActionIcon
                    variant="subtle"
                    size="sm"
                    aria-label={isReadingMode ? '编辑 Markdown' : '阅读 Markdown'}
                    onClick={() => setMdMode((cur) => (cur === 'source' ? 'preview' : 'source'))}
                  >
                    {isReadingMode ? <IconCode size={14} /> : <IconBook2 size={14} />}
                  </ActionIcon>
                </Tooltip>
                <ExportMenu
                  markdown={content}
                  title={artifact.name.replace(/\.(md|markdown)$/i, '')}
                  fileName={artifact.name.replace(/\.(md|markdown)$/i, '')}
                  variant="button"
                  buttonLabel="导出"
                  workspace={session?.workspace || undefined}
                  sessionId={artifact.sessionId}
                  connectionId={artifact.connectionId}
                />
              </>
            )}
            {isSqlDocument && hasDatabaseTool && (
              <Tooltip label="将当前 SQL 载入右侧数据库工具查询标签页（不自动执行）">
                <Button
                  size="compact-xs"
                  variant="light"
                  color="teal"
                  leftSection={<IconDatabase size={13} />}
                  onClick={() => {
                    void openSqlFileInDatabaseTool({
                      path: artifact.path || artifact.name,
                      session,
                      sessionId: artifact.sessionId,
                      agentId: artifact.agentId,
                      connectionId: artifact.connectionId,
                      content,
                    })
                  }}
                >
                  数据库打开
                </Button>
              </Tooltip>
            )}
            {encodingReadOnly && <Text size="xs" c="dimmed">UTF-16 只读</Text>}
            {artifact.writable && !encodingReadOnly && onSave && (
              <Tooltip label="保存修改 (Ctrl+S)">
                <Button
                  size="compact-xs"
                  variant="filled"
                  color="blue"
                  leftSection={<IconDeviceFloppy size={13} />}
                  disabled={!dirty || saving}
                  loading={saving}
                  onClick={() => void handleSave()}
                >
                  保存
                </Button>
              </Tooltip>
            )}
            {!isLegacyOfficeBinary && (
              <Button
                size="compact-xs"
                variant="light"
                color="teal"
                leftSection={isVisualMode ? <IconCode size={13} /> : <IconSparkles size={13} />}
                loading={visualizing}
                onClick={handleVisualize}
                title={isVisualMode ? (isOfficeMode ? '切换回文档编辑' : '切换回代码编辑器') : '自动转换为可视化卡片'}
              >
                {isVisualMode ? (isOfficeMode ? '文档视图' : '代码视图') : '视觉化'}
              </Button>
            )}
            <ActionIcon
              variant="subtle"
              size="sm"
              title="重新加载"
              onClick={() => void fetchContent()}
            >
              <IconRefresh size={14} />
            </ActionIcon>
            {artifact.path && (
              <Tooltip label="用系统默认应用打开">
                <ActionIcon
                  variant="subtle"
                  size="sm"
                  aria-label="系统应用打开"
                  onClick={() =>
                    void openFileWithSystemApp(artifact.path!, {
                      action: 'open',
                      sessionId: session?.id || artifact.sessionId,
                      connectionId: session?.connection_id || artifact.connectionId,
                    })
                  }
                >
                  <IconExternalLink size={14} />
                </ActionIcon>
              </Tooltip>
            )}
            <ActionIcon
              variant="subtle"
              size="sm"
              title="下载文件"
              onClick={() => void downloadFile(`${artifact.readUrl}&download=1`, artifact.name)}
            >
              <IconDownload size={14} />
            </ActionIcon>
          </Group>
        </Group>
      </Paper>
      )}

      <div style={{ flex: 1, position: 'relative', minHeight: 0 }}>
        <LoadingOverlay visible={loading} />
        {isLegacyOfficeBinary ? (
          <Stack align="center" justify="center" gap="sm" p="xl" h="100%">
            <IconFileText size={36} stroke={1.4} color="var(--astr-muted)" />
            <Text fw={650} size="sm">{artifact.name}</Text>
            <Text size="xs" c="dimmed" ta="center" maw={340}>
              传统二进制 Office/WPS 格式（.doc / .xls / .ppt / .wps）暂不支持直接内嵌预览，可使用本机已安装的办公软件打开，或下载后查看。
            </Text>
            <Group gap="xs" mt={4}>
              {artifact.path && (
                <Button
                  size="xs"
                  color="dark"
                  leftSection={<IconExternalLink size={14} />}
                  onClick={() =>
                    void openFileWithSystemApp(artifact.path!, {
                      action: 'open',
                      sessionId: session?.id || artifact.sessionId,
                      connectionId: session?.connection_id || artifact.connectionId,
                    })
                  }
                >
                  用本机默认应用打开
                </Button>
              )}
              <Button
                size="xs"
                variant="default"
                leftSection={<IconDownload size={14} />}
                onClick={() => void downloadFile(`${artifact.readUrl}&download=1`, artifact.name)}
              >
                下载文件
              </Button>
            </Group>
          </Stack>
        ) : error ? (
          <div style={{ padding: 24, textAlign: 'center', color: 'var(--astr-muted)' }}>
            <Text size="sm">{error}</Text>
            <Button size="xs" mt="md" variant="light" onClick={() => void fetchContent()}>
              重试
            </Button>
          </div>
        ) : isMarkdown && mdMode === 'preview' ? (
          <MarkdownPreviewView
            markdown={content}
            session={session}
            compact={isMobileSurface}
          />
        ) : isMarkdown && mdMode === 'rich' ? (
          <RichDocumentEditor
            markdown={content}
            documentTitle={artifact.name.replace(/\.(md|markdown)$/i, '')}
            session={session}
            writable={Boolean((artifact.writable || inlineEditable) && !encodingReadOnly)}
            onChange={(nextMarkdown) => handleEditorChange(nextMarkdown)}
            onSaveNow={onSave && artifact.writable && !encodingReadOnly ? async (nextMarkdown) => {
              handleEditorChange(nextMarkdown)
              const ok = await onSave(nextMarkdown)
              if (ok) {
                initialContentRef.current = nextMarkdown
                setDirty(false)
                onDirtyChangeRef.current?.(false)
              }
              return ok
            } : undefined}
          />
        ) : isMarkdown && mdMode === 'refine' ? (
          <MarkdownRefineView
            markdown={content}
            documentTitle={artifact.name.replace(/\.(md|markdown)$/i, '')}
            session={session}
            writable={Boolean(artifact.writable && !encodingReadOnly)}
            compact={isMobileSurface}
            onApplyChange={(nextMarkdown) => handleEditorChange(nextMarkdown)}
            onSaveNow={onSave && artifact.writable && !encodingReadOnly ? async (nextMarkdown) => {
              handleEditorChange(nextMarkdown)
              const ok = await onSave(nextMarkdown)
              if (ok) {
                initialContentRef.current = nextMarkdown
                setDirty(false)
                onDirtyChangeRef.current?.(false)
              }
              return ok
            } : undefined}
          />
        ) : isVisualMode && visualRendered ? (
          <div style={{ padding: 16, height: '100%', overflowY: 'auto', background: 'var(--astr-surface)' }}>
            <BlackboardItemRenderer itemKey="visual_preview" itemValue={visualRendered} />
          </div>
        ) : (
          <Editor
            onMount={handleEditorMount}
            height="100%"
            language={language}
            value={content}
            theme={isOfficeMode ? 'light' : 'vs-dark'}
            onChange={handleEditorChange}
            options={{
              minimap: { enabled: !isOfficeMode },
              readOnly: !artifact.writable || encodingReadOnly,
              fontSize: 13,
              scrollBeyondLastLine: false,
              wordWrap: 'on',
              automaticLayout: true,
              tabSize: 2,
            }}
          />
        )}
      </div>
    </div>
  )
}
