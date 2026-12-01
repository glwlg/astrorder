import { ApiError, authenticatedApiFetch, markFormDataMaterialized, materializeUploadBlob } from '../../api/client'

export type DeliverableKind = 'video' | 'image' | 'subtitle' | 'document' | 'other'
export type InboxMaterialKind = DeliverableKind | 'archive'

export interface BotInboxUploadItem {
  batch_id: string
  relative_path: string
  abs_path: string
  name: string
  size: number
  kind: InboxMaterialKind
}

export interface BotInboxUploadResponse extends BotInboxUploadItem {
  ok?: boolean
  items?: BotInboxUploadItem[]
}

export interface BotInboxFileEntry {
  batch_id: string
  name: string
  relative_path: string
  abs_path: string
  size: number
  kind: InboxMaterialKind
  mime: string
  raw_url: string
  mod_time?: string
}

export interface BotInboxBatch {
  batch_id: string
  relative_path: string
  abs_path: string
  file_count: number
  total_size: number
  mod_time?: string
  files: BotInboxFileEntry[]
}

export interface BotInboxListResponse {
  bot_id: string
  inbox_dir: string
  batches: BotInboxBatch[]
  items: BotInboxFileEntry[]
}

export interface BotDeliverableItem {
  name: string
  path: string
  relative_path: string
  size: number
  kind: DeliverableKind
  mime: string
  raw_url: string
}

export interface BotJobDeliverablesResponse {
  job_id: string
  output_dir: string
  items: BotDeliverableItem[]
}

async function parseErrorDetail(response: Response, fallback: string): Promise<never> {
  let detail = `${fallback} (${response.status})`
  try {
    const parsed = (await response.json()) as { detail?: string }
    if (typeof parsed?.detail === 'string' && parsed.detail.trim()) {
      detail = parsed.detail
    }
  } catch {
    // ignore JSON parse failure
  }
  throw new ApiError(response.status, detail)
}

export const botDeliverablesApi = {
  uploadInboxMaterial: async (
    botId: string,
    file: File,
    batchId?: string,
  ): Promise<BotInboxUploadResponse> => {
    const form = new FormData()
    const upload = await materializeUploadBlob(file)
    form.append('file', upload, file.name)
    markFormDataMaterialized(form)
    if (batchId && batchId.trim()) {
      form.append('batch_id', batchId.trim())
    }
    const response = await authenticatedApiFetch(
      `/api/v1/bots/${encodeURIComponent(botId)}/inbox/upload`,
      {
        method: 'POST',
        body: form,
      },
    )
    if (!response.ok) {
      await parseErrorDetail(response, '投递素材到 Inbox 失败')
    }
    return (await response.json()) as BotInboxUploadResponse
  },

  listInbox: async (botId: string, limit?: number): Promise<BotInboxListResponse> => {
    const qs = limit && limit > 0 ? `?limit=${encodeURIComponent(String(limit))}` : ''
    const response = await authenticatedApiFetch(
      `/api/v1/bots/${encodeURIComponent(botId)}/inbox${qs}`,
      { method: 'GET' },
    )
    if (!response.ok) {
      await parseErrorDetail(response, '读取 Bot Inbox 素材失败')
    }
    return (await response.json()) as BotInboxListResponse
  },

  listJobDeliverables: async (
    botId: string,
    jobId: string,
    options?: { sessionId?: string; agentId?: string },
  ): Promise<BotJobDeliverablesResponse> => {
    const params = new URLSearchParams()
    if (options?.sessionId?.trim()) {
      params.set('session_id', options.sessionId.trim())
    }
    if (options?.agentId?.trim()) {
      params.set('agent_id', options.agentId.trim())
    }
    const qs = params.toString() ? `?${params.toString()}` : ''
    const response = await authenticatedApiFetch(
      `/api/v1/bots/${encodeURIComponent(botId)}/jobs/${encodeURIComponent(jobId)}/deliverables${qs}`,
      { method: 'GET' },
    )
    if (!response.ok) {
      await parseErrorDetail(response, '扫描任务交付产物失败')
    }
    return (await response.json()) as BotJobDeliverablesResponse
  },
}

/**
 * Appends the local auth token to `/api/v1/files/raw` URLs used directly in `<video>` / `<img>` tags
 * when Astrorder is running in token-auth mode (e.g. LAN/mobile). Leaves URL untouched when no token is stored.
 */
export function withRawAuthToken(rawUrl: string): string {
  if (!rawUrl || !rawUrl.startsWith('/api/v1/files/raw')) {
    return rawUrl
  }
  try {
    const token =
      typeof localStorage !== 'undefined' && typeof localStorage.getItem === 'function'
        ? localStorage.getItem('astrorder:token')
        : null
    if (!token || rawUrl.includes('token=')) {
      return rawUrl
    }
    const sep = rawUrl.includes('?') ? '&' : '?'
    return `${rawUrl}${sep}token=${encodeURIComponent(token)}`
  } catch {
    return rawUrl
  }
}

export function formatDeliverableSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

export function deliverableKindLabel(kind: InboxMaterialKind): string {
  switch (kind) {
    case 'video':
      return '视频'
    case 'image':
      return '图片'
    case 'subtitle':
      return '字幕'
    case 'document':
      return '文档'
    case 'archive':
      return '素材包'
    default:
      return '文件'
  }
}
