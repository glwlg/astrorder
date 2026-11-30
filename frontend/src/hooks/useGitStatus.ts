import { useQuery } from '@tanstack/react-query'
import { request } from '../api/client'
import type { Session } from '../domain/types'
import { useUserIdle } from './useUserIdle'

export interface GitStatus {
  branch: string
  branches: string[]
  ahead?: number
  behind?: number
  changed_files: number
  insertions: number
  deletions: number
  files: { path: string; status: string; staged: boolean }[]
}

function normalizeProjectWorkspace(raw?: string | null): string {
  const trimmed = (raw || '').trim().replace(/\\/g, '/')
  if (!trimmed) return ''
  const stripped = trimmed.length > 1 ? trimmed.replace(/\/+$/, '') : trimmed
  return /^[a-zA-Z]:\//.test(stripped) ? stripped.toLowerCase() : stripped
}

export function useGitStatus(session: Session) {
  const idle = useUserIdle()
  const projectWorkspace = normalizeProjectWorkspace(session.workspace)
  const connectionKey = (session.connection_id || '').trim()
  return useQuery({
    // Project-scoped key: all sessions sharing the same (workspace, connection_id)
    // reuse one cached Git status & one polling loop instead of polling per session.
    queryKey: ['astrorder', 'git-status', projectWorkspace, connectionKey],
    queryFn: ({ signal }) => {
      const params = new URLSearchParams({ workspace: session.workspace || '', session_id: session.id })
      if (session.connection_id) params.set('connection_id', session.connection_id)
      return request<GitStatus>(`/git/status?${params.toString()}`, { signal })
    },
    enabled: Boolean(projectWorkspace),
    retry: false,
    staleTime: 45_000,
    refetchIntervalInBackground: false,
    refetchInterval: idle ? false : () => (typeof document !== 'undefined' && document.visibilityState === 'hidden' ? false : 90_000),
  })
}
