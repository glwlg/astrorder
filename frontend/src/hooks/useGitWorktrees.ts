import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import type { GitWorktreesResponse } from '../domain/types'

function normalizeProjectWorkspace(raw?: string | null): string {
  const trimmed = (raw || '').trim().replace(/\\/g, '/')
  if (!trimmed) return ''
  const stripped = trimmed.length > 1 ? trimmed.replace(/\/+$/, '') : trimmed
  return /^[a-zA-Z]:\//.test(stripped) ? stripped.toLowerCase() : stripped
}

function normalizeCandidatePaths(paths?: string[]): string[] {
  if (!paths?.length) return []
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of paths) {
    const trimmed = (raw || '').trim()
    if (!trimmed) continue
    const norm = normalizeProjectWorkspace(trimmed)
    if (!norm || seen.has(norm)) continue
    seen.add(norm)
    out.push(trimmed)
  }
  return out
}

export function gitWorktreesQueryKey(
  workspace?: string | null,
  connectionId?: string | null,
  _sessionId?: string | null,
  includeStatuses = true,
  candidatePaths?: string[],
) {
  const candidates = normalizeCandidatePaths(candidatePaths)
  if (candidates.length > 0) {
    const keyPart = candidates.map((p) => normalizeProjectWorkspace(p)).sort().join('\u0000')
    return ['astrorder', 'git-worktrees', normalizeProjectWorkspace(workspace), (connectionId || '').trim(), includeStatuses, keyPart] as const
  }
  return ['astrorder', 'git-worktrees', normalizeProjectWorkspace(workspace), (connectionId || '').trim(), includeStatuses] as const
}

export function useGitWorktrees(
  params: {
    workspace?: string | null
    connectionId?: string | null
    sessionId?: string | null
    includeStatuses?: boolean
    candidatePaths?: string[]
    enabled?: boolean
  },
) {
  const includeStatuses = params.includeStatuses ?? true
  const enabled = (params.enabled ?? true) && Boolean(params.workspace?.trim())
  const candidatePaths = normalizeCandidatePaths(params.candidatePaths)
  return useQuery<GitWorktreesResponse>({
    queryKey: gitWorktreesQueryKey(params.workspace, params.connectionId, params.sessionId, includeStatuses, candidatePaths),
    queryFn: ({ signal }) => api.listGitWorktrees({
      workspace: params.workspace?.trim() || undefined,
      connection_id: params.connectionId || undefined,
      session_id: params.sessionId || undefined,
      include_statuses: includeStatuses,
      candidate_paths: candidatePaths.length > 0 ? candidatePaths : undefined,
    }, signal),
    enabled,
    retry: false,
    staleTime: 60_000,
    placeholderData: (previous) => previous,
    refetchIntervalInBackground: false,
  })
}
