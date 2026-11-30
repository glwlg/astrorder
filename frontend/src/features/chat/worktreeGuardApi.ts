export interface ManagedWorktreeCreateRequest {
  workspace: string
  session_id?: string
  connection_id?: string | null
  name?: string
  branch?: string
  base_branch?: string
  copy_files?: string[]
}

export interface ManagedWorktreeResult {
  path: string
  branch: string
  base_branch: string
  main_workspace: string
  head?: string
  created: boolean
  copied_files?: string[]
  skipped_files?: string[]
}

export interface ManagedWorktreeDeleteRequest {
  workspace: string
  session_id?: string
  connection_id?: string | null
  target_path?: string
  name?: string
  force?: boolean
  delete_branch?: boolean
}

export interface ManagedWorktreeDeleteResult {
  removed: boolean
  path: string
  branch?: string
  branch_deleted: boolean
  branch_delete_error?: string
}

export interface MainSyncStatusResponse {
  main_workspace: string
  branch: string
  remote: string
  remote_ref: string
  has_remote: boolean
  behind_count: number
  ahead_count: number
  dirty_count: number
  dirty_files: string[]
  current_sha: string
  remote_sha: string
  can_fast_forward: boolean
  requires_stash: boolean
  up_to_date: boolean
  diverged: boolean
  detached_head: boolean
  incoming_files: string[]
  conflict_files: string[]
  fetch_warning?: string
}

export interface MainSyncRequest {
  workspace: string
  session_id?: string
  connection_id?: string | null
  branch?: string
  remote?: string
  dry_run?: boolean
  preserve_dirty?: boolean
}

export interface MainSyncResponse {
  status: 'synced' | 'up_to_date' | 'dry_run' | 'blocked' | 'conflicted' | string
  synced: boolean
  dry_run: boolean
  main_workspace: string
  branch: string
  remote: string
  remote_ref: string
  before_sha: string
  after_sha: string
  remote_sha: string
  commit_count: number
  behind_count: number
  ahead_count: number
  dirty_count: number
  dirty_files: string[]
  incoming_files: string[]
  conflict_files: string[]
  can_fast_forward: boolean
  requires_stash: boolean
  stashed: boolean
  stash_restored: boolean
  message: string
  detail?: string
}

export class WorktreeGuardApiError extends Error {
  readonly status: number
  readonly detail: string

  constructor(status: number, detail: string) {
    super(detail)
    this.name = 'WorktreeGuardApiError'
    this.status = status
    this.detail = detail
  }
}

function buildAuthHeaders(hasJsonBody: boolean): Record<string, string> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
  }
  if (hasJsonBody) {
    headers['Content-Type'] = 'application/json'
  }
  try {
    if (typeof localStorage !== 'undefined' && typeof localStorage.getItem === 'function') {
      const token = localStorage.getItem('astrorder:token')
      if (token) {
        headers['Authorization'] = `Bearer ${token}`
      }
    }
  } catch {
    // ignore storage access errors in restricted environments
  }
  return headers
}

async function parseJsonSafe(response: Response): Promise<unknown> {
  try {
    const raw = await response.text()
    if (!raw) return null
    return JSON.parse(raw) as unknown
  } catch {
    return null
  }
}

function extractErrorDetail(payload: unknown, status: number): string {
  if (payload && typeof payload === 'object') {
    const rec = payload as Record<string, unknown>
    if (typeof rec.detail === 'string' && rec.detail.trim()) return rec.detail
    if (typeof rec.message === 'string' && rec.message.trim()) return rec.message
  }
  return `请求失败（${status}）`
}

export async function createManagedWorktree(
  payload: ManagedWorktreeCreateRequest,
): Promise<ManagedWorktreeResult> {
  const body: Record<string, unknown> = {
    workspace: payload.workspace,
  }
  if (payload.session_id) body.session_id = payload.session_id
  if (payload.connection_id) body.connection_id = payload.connection_id
  if (payload.name) body.name = payload.name
  if (payload.branch) body.branch = payload.branch
  if (payload.base_branch) body.base_branch = payload.base_branch
  if (payload.copy_files?.length) body.copy_files = payload.copy_files

  const response = await fetch('/api/v1/git/worktrees/managed', {
    method: 'POST',
    credentials: 'include',
    headers: buildAuthHeaders(true),
    body: JSON.stringify(body),
  })
  const data = await parseJsonSafe(response)
  if (!response.ok) {
    throw new WorktreeGuardApiError(response.status, extractErrorDetail(data, response.status))
  }
  return data as ManagedWorktreeResult
}

export async function deleteManagedWorktree(
  payload: ManagedWorktreeDeleteRequest,
): Promise<ManagedWorktreeDeleteResult> {
  const body: Record<string, unknown> = {
    workspace: payload.workspace,
  }
  if (payload.session_id) body.session_id = payload.session_id
  if (payload.connection_id) body.connection_id = payload.connection_id
  if (payload.target_path) body.target_path = payload.target_path
  if (payload.name) body.name = payload.name
  if (payload.force !== undefined) body.force = payload.force
  if (payload.delete_branch !== undefined) body.delete_branch = payload.delete_branch

  const response = await fetch('/api/v1/git/worktrees/managed', {
    method: 'DELETE',
    credentials: 'include',
    headers: buildAuthHeaders(true),
    body: JSON.stringify(body),
  })
  const data = await parseJsonSafe(response)
  if (!response.ok) {
    throw new WorktreeGuardApiError(response.status, extractErrorDetail(data, response.status))
  }
  return data as ManagedWorktreeDeleteResult
}

export async function fetchMainSyncStatus(
  params: {
    workspace: string
    session_id?: string
    connection_id?: string | null
    branch?: string
    remote?: string
    fetch?: boolean
  },
  signal?: AbortSignal,
): Promise<MainSyncStatusResponse> {
  const query = new URLSearchParams()
  query.set('workspace', params.workspace)
  if (params.session_id) query.set('session_id', params.session_id)
  if (params.connection_id) query.set('connection_id', params.connection_id)
  if (params.branch) query.set('branch', params.branch)
  if (params.remote) query.set('remote', params.remote)
  if (params.fetch) query.set('fetch', '1')

  const response = await fetch(`/api/v1/git/worktrees/sync-status?${query.toString()}`, {
    method: 'GET',
    credentials: 'include',
    headers: buildAuthHeaders(false),
    signal,
  })
  const data = await parseJsonSafe(response)
  if (!response.ok) {
    throw new WorktreeGuardApiError(response.status, extractErrorDetail(data, response.status))
  }
  return data as MainSyncStatusResponse
}

export async function syncMainWorkspace(payload: MainSyncRequest): Promise<MainSyncResponse> {
  const body: Record<string, unknown> = {
    workspace: payload.workspace,
    dry_run: Boolean(payload.dry_run),
    preserve_dirty: Boolean(payload.preserve_dirty),
  }
  if (payload.session_id) body.session_id = payload.session_id
  if (payload.connection_id) body.connection_id = payload.connection_id
  if (payload.branch) body.branch = payload.branch
  if (payload.remote) body.remote = payload.remote

  const response = await fetch('/api/v1/git/worktrees/sync-main', {
    method: 'POST',
    credentials: 'include',
    headers: buildAuthHeaders(true),
    body: JSON.stringify(body),
  })
  const data = await parseJsonSafe(response)
  if (
    response.status === 409 &&
    data &&
    typeof data === 'object' &&
    typeof (data as Record<string, unknown>).status === 'string'
  ) {
    return data as MainSyncResponse
  }
  if (!response.ok) {
    throw new WorktreeGuardApiError(response.status, extractErrorDetail(data, response.status))
  }
  return data as MainSyncResponse
}
