import { createPortal } from 'react-dom'
import { Menu } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { IconCode, IconCopy, IconDatabase, IconDownload, IconExternalLink, IconFileText, IconFiles, IconPlayerPlay } from '@tabler/icons-react'
import { request } from '../api/client'
import type { Session } from '../domain/types'
import { copyFilesToClipboard, downloadFile, fileDesktop } from '../features/sidecar/fileTransfer'
import { resolveArtifactFromPath } from '../features/sidecar/resolver'
import { useSidecarStore } from '../features/sidecar/sidecarStore'
import {
  extractSqlLine,
  isSqlFilePath,
  openSqlFileInDatabaseTool,
  stripSqlLocationSuffix,
  useHasDatabaseTool,
} from '../features/sidecar/databaseTool'
import { useIsOfficeExperience } from '../features/office/appProfile'

export type MarkdownLinkMenuTarget = {
  x: number
  y: number
  kind: 'url' | 'file'
  value: string
}

const MOBILE_UA_RE = /Android|iPhone|iPad|iPod|Mobile|HarmonyOS|MicroMessenger/i

function isMobileBrowserWithoutDesktop(): boolean {
  if (fileDesktop()) return false
  if (typeof navigator === 'undefined') return false
  return MOBILE_UA_RE.test(navigator.userAgent || '')
}

async function openFile(path: string, session: Session | null | undefined) {
  if (isMobileBrowserWithoutDesktop()) throw new Error('请在桌面端浏览器或星序桌面端打开文件')
  if (!session) throw new Error('无法确定文件所在的会话')

  let localPath = path.replace(/:\d+(?::\d+)?$/, '')
  if (!/^(?:[a-zA-Z]:[/\\]|\/|\\\\)/.test(localPath)) throw new Error('无法确定文件的绝对路径')
  if (session.connection_id && session.connection_id !== 'local') {
    const staged = await request<{ local_paths: string[] }>('/files/stage', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        paths: [localPath],
        session_id: session.id,
        connection_id: session.connection_id,
        copy_to_clipboard: false,
      }),
    })
    if (!staged.local_paths?.[0]) throw new Error('未获取到暂存文件路径')
    localPath = staged.local_paths[0]
  }

  await request('/system/open-file', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ path: localPath, action: 'open' }),
  })
}

function rawDownloadTarget(path: string, session: Session | null | undefined): { url: string; filename: string } {
  const cleanPath = path.replace(/:\d+(?::\d+)?$/, '')
  const filename = cleanPath.split(/[/\\]/).filter(Boolean).pop() || 'download'
  const query = new URLSearchParams({ path: cleanPath, download: '1' })
  if (session?.id) query.set('session_id', session.id)
  if (session?.connection_id) query.set('connection_id', session.connection_id)
  return { url: `/api/v1/files/raw?${query.toString()}`, filename }
}

export function MarkdownLinkMenu({
  target,
  session,
  onExecuteSqlFile,
  onClose,
}: {
  target: MarkdownLinkMenuTarget | null
  session?: Session | null
  onExecuteSqlFile?: (path: string) => void
  onClose: () => void
}) {
  const isOfficeMode = useIsOfficeExperience(session)
  const hasDatabaseTool = useHasDatabaseTool() && !isOfficeMode
  const canOpenInDatabaseTool = Boolean(target && target.kind === 'file' && hasDatabaseTool && isSqlFilePath(target.value))

  const showError = (error: unknown) => notifications.show({
    color: 'red',
    title: '打开失败',
    message: error instanceof Error ? error.message : '请稍后重试',
  })

  const handleFile = () => {
    if (!target) return
    const id = notifications.show({ loading: true, title: '正在打开文件', message: target.value, autoClose: false })
    void openFile(target.value, session)
      .then(() => notifications.hide(id))
      .catch((error: unknown) => notifications.update({
        id,
        loading: false,
        color: 'red',
        title: '打开文件失败',
        message: error instanceof Error ? error.message : '请稍后重试',
        autoClose: 5000,
      }))
  }

  const handleCopyFile = () => {
    if (!target) return
    if (!session) {
      notifications.show({ color: 'red', title: '复制文件失败', message: '无法确定文件所在的会话' })
      return
    }
    void copyFilesToClipboard([target.value], {
      sessionId: session.id,
      connectionId: session.connection_id || null,
    })
  }

  if (!target) return null

  const menu = (
    <Menu
      key={`${target.x}:${target.y}`}
      opened
      onChange={(opened) => { if (!opened) onClose() }}
      position="bottom-start"
      withinPortal
      shadow="md"
      middlewares={{ flip: true, shift: true }}
    >
      <Menu.Target>
        <span
          data-testid="markdown-link-menu-anchor"
          style={{
            position: 'fixed',
            left: target.x,
            top: target.y,
            width: 1,
            height: 1,
            visibility: 'hidden',
            pointerEvents: 'none',
          }}
        />
      </Menu.Target>
      <Menu.Dropdown>
        {target.kind === 'url' ? (
          <Menu.Item
            component="a"
            href={target.value}
            target="_blank"
            rel="noopener noreferrer"
            leftSection={<IconExternalLink size={14} />}
            onClick={(event) => {
              const desktop = fileDesktop()
              if (!desktop?.openExternal) return
              event.preventDefault()
              void desktop.openExternal(target.value).catch(showError)
            }}
          >
            在默认浏览器中打开
          </Menu.Item>
        ) : (
          <>
            {canOpenInDatabaseTool && (
              <>
                {onExecuteSqlFile && (
                  <Menu.Item
                    leftSection={<IconPlayerPlay size={14} />}
                    onClick={() => {
                      onExecuteSqlFile(target.value)
                    }}
                  >
                    原地执行 SQL
                  </Menu.Item>
                )}
                <Menu.Item
                  leftSection={<IconDatabase size={14} />}
                  onClick={() => {
                    void openSqlFileInDatabaseTool({ path: target.value, session })
                  }}
                >
                  在数据库工具中打开
                </Menu.Item>
                {session && (
                  <Menu.Item
                    leftSection={<IconCode size={14} />}
                    onClick={() => {
                      const cleanPath = stripSqlLocationSuffix(target.value)
                      const line = extractSqlLine(target.value)
                      const artifact = resolveArtifactFromPath(cleanPath.replace(/%/g, '%25'), session)
                      if (line) artifact.metadata = { ...(artifact.metadata || {}), line }
                      useSidecarStore.getState().openArtifact(artifact, 'monaco-viewer')
                    }}
                  >
                    在代码编辑器中打开
                  </Menu.Item>
                )}
              </>
            )}
            <Menu.Item leftSection={<IconFiles size={14} />} onClick={handleCopyFile}>
              复制文件
            </Menu.Item>
            <Menu.Item leftSection={<IconFileText size={14} />} onClick={handleFile}>
              用系统默认应用打开
            </Menu.Item>
            <Menu.Item
              leftSection={<IconDownload size={14} />}
              onClick={() => {
                const { url, filename } = rawDownloadTarget(target.value, session)
                void downloadFile(url, filename)
              }}
            >
              下载到本地
            </Menu.Item>
          </>
        )}
        <Menu.Item leftSection={<IconCopy size={14} />} onClick={() => {
          if (!navigator.clipboard?.writeText) {
            showError(new Error('当前环境无法访问剪贴板'))
            return
          }
          void navigator.clipboard.writeText(target.value)
            .then(() => notifications.show({ color: 'teal', message: target.kind === 'url' ? '链接已复制' : '路径已复制' }))
            .catch(showError)
        }}>
          {target.kind === 'url' ? '复制链接' : '复制路径'}
        </Menu.Item>
      </Menu.Dropdown>
    </Menu>
  )

  return typeof document !== 'undefined' ? createPortal(menu, document.body) : menu
}
