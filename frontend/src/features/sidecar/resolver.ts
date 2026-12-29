import type { ArtifactRef } from '../../domain/artifact'
import type { Session } from '../../domain/types'
import { artifactViewerRegistry } from './registry'

function safeDecodeURIComponent(value: string): string {
  try {
    return decodeURIComponent(value.replace(/%(?![0-9a-fA-F]{2})/g, '%25'))
  } catch {
    return value
  }
}

/**
 * 分离文件路径与行号后缀，如 /path/to/file.py:123:4 -> { path: '/path/to/file.py', line: 123 }
 */
export function splitPathAndLine(raw: string): { path: string; line?: number } {
  const unquoted = raw.trim().replace(/^[<"']|[>"']$/g, '')
  let cleaned = ''
  if (/^file:\/\//i.test(unquoted)) {
    try {
      const fileUrl = new URL(unquoted)
      let pathname = fileUrl.hostname && fileUrl.hostname.toLowerCase() !== 'localhost'
        ? `//${fileUrl.hostname}${fileUrl.pathname}`
        : fileUrl.pathname
      pathname = safeDecodeURIComponent(pathname)
      if (/^\/[a-zA-Z]:[/\\]/.test(pathname)) pathname = pathname.slice(1)
      const hashLine = fileUrl.hash.match(/^#?L(\d+)/i)
      if (hashLine) {
        return { path: pathname, line: parseInt(hashLine[1], 10) }
      }
      cleaned = pathname
    } catch {
      const stripped = safeDecodeURIComponent(unquoted.replace(/^file:\/\/(?:localhost)?/i, ''))
      cleaned = /^\/[a-zA-Z]:[/\\]/.test(stripped) ? stripped.slice(1) : stripped
    }
  } else {
    cleaned = safeDecodeURIComponent(unquoted)
  }
  const hashMatch = cleaned.match(/^(.*?)#L(\d+)(?:-L?\d+)?$/i)
  if (hashMatch) {
    return { path: hashMatch[1], line: parseInt(hashMatch[2], 10) }
  }
  const match = cleaned.match(/^(.*?):(\d+)(?::\d+)?$/)
  if (match) {
    return { path: match[1], line: parseInt(match[2], 10) }
  }
  return { path: cleaned }
}

const EXTENSION_MEDIA_TYPES: Record<string, string> = {
  '.glb': 'model/gltf-binary',
  '.gltf': 'model/gltf+json',
  '.obj': 'model/obj',
  '.stl': 'model/stl',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.gif': 'image/gif',
  '.svg': 'image/svg+xml',
  '.mp4': 'video/mp4',
  '.m4v': 'video/mp4',
  '.webm': 'video/webm',
  '.mov': 'video/quicktime',
  '.mkv': 'video/x-matroska',
  '.avi': 'video/x-msvideo',
  '.ogv': 'video/ogg',
  '.3gp': 'video/3gpp',
  '.mp3': 'audio/mpeg',
  '.wav': 'audio/wav',
  '.ogg': 'audio/ogg',
  '.pdf': 'application/pdf',
  '.html': 'text/html',
  '.htm': 'text/html',
}

function inferMediaTypeFromFileName(fileName: string): string | undefined {
  const lower = fileName.trim().toLowerCase()
  const dot = lower.lastIndexOf('.')
  if (dot <= 0) return undefined
  return EXTENSION_MEDIA_TYPES[lower.slice(dot)]
}

export function resolveArtifactFromLocalPath(
  rawPath: string,
  session: Session,
  options?: { name?: string; mediaType?: string },
): ArtifactRef {
  const trimmedRaw = rawPath.trim().replace(/^[<"']|[>"']$/g, '')
  if (trimmedRaw.startsWith('/api/v1/attachments/')) {
    const fileName = options?.name
      ? safeDecodeURIComponent(options.name)
      : trimmedRaw.split(/[?#]/)[0].split('/').pop() || 'attachment'
    const inferredMediaType = options?.mediaType || inferMediaTypeFromFileName(fileName)
    const dummyArtifact: ArtifactRef = {
      id: `attachment:${session.id}:${trimmedRaw}`,
      sessionId: session.id,
      agentId: session.agent_id,
      connectionId: session.connection_id || undefined,
      name: fileName,
      kind: 'attachment',
      readUrl: trimmedRaw,
      mediaType: inferredMediaType || 'application/octet-stream',
      writable: false,
    }
    const matchedViewer = artifactViewerRegistry.findViewer(dummyArtifact)
    return {
      ...dummyArtifact,
      mediaType: inferredMediaType || matchedViewer?.mimeTypes?.[0] || 'application/octet-stream',
    }
  }

  const { path: baseCleaned, line } = splitPathAndLine(rawPath)
  let cleaned = baseCleaned

  const ws = session.workspace ? session.workspace.trim() : ''
  let fullPath = cleaned

  if (ws) {
    const isWindowsAbsolute = /^[a-zA-Z]:[\/\\]/.test(cleaned) || cleaned.startsWith('\\\\')
    const isLinuxAbsolute = /^\/(?:home|mnt|Users|tmp|var|private|opt|etc|usr|root)\b/i.test(cleaned)
    const workspaceRoot = ws.replace(/[/\\]+$/, '')
    const isWithinWorkspace = cleaned === ws || cleaned.startsWith(`${workspaceRoot}/`) || cleaned.startsWith(`${workspaceRoot}\\`)
    const isAlreadyFull = isWindowsAbsolute || isWithinWorkspace || (isLinuxAbsolute && (ws.startsWith('/') || cleaned.startsWith(ws)))

    if (!isAlreadyFull) {
      // 剥离可能存在的冗余前导斜杠 (如 AI 输出的 /backend/src/... 或 /frontend/...)
      const relativePart = cleaned.replace(/^[\/\\]+/, '')
      const sep = ws.includes('\\') ? '\\' : '/'
      fullPath = `${ws}${sep}${relativePart}`
    }
  }

  const fileName = options?.name
    ? decodeURIComponent(options.name)
    : fullPath.split(/[\/\\]/).pop() || 'file'

  const inferredMediaType = options?.mediaType || inferMediaTypeFromFileName(fileName)

  // 创建临时工件用于探测最佳 Viewer
  const dummyArtifact: ArtifactRef = {
    id: `local:${session.id}:${fullPath}`,
    sessionId: session.id,
    agentId: session.agent_id,
    connectionId: session.connection_id || undefined,
    name: fileName,
    kind: 'workspace_file',
    path: fullPath,
    readUrl: '',
    mediaType: inferredMediaType || 'text/plain',
    writable: false,
  }

  const matchedViewer = artifactViewerRegistry.findViewer(dummyArtifact)

  const queryParams = new URLSearchParams()
  queryParams.set('path', fullPath)
  queryParams.set('session_id', session.id)
  if (session.connection_id) {
    queryParams.set('connection_id', session.connection_id)
  }
  try {
    const token = localStorage.getItem('astrorder:token')
    if (token) {
      queryParams.set('token', token)
    }
  } catch {}

  let readUrl = `/api/v1/files/raw?${queryParams.toString()}`
  if (cleaned.startsWith('/api/v1/files/raw') || cleaned.startsWith('http://') || cleaned.startsWith('https://')) {
    readUrl = cleaned
  }

  return {
    id: `local:${session.id}:${fullPath}`,
    sessionId: session.id,
    agentId: session.agent_id,
    connectionId: session.connection_id || undefined,
    name: fileName,
    kind: 'workspace_file',
    path: fullPath,
    readUrl,
    mediaType: inferredMediaType || matchedViewer?.mimeTypes?.[0] || 'text/plain',
    writable: matchedViewer?.capabilities.canEdit ?? true,
    metadata: line ? { line } : undefined,
  }
}

// 别名导出
export const resolveArtifactFromPath = resolveArtifactFromLocalPath
