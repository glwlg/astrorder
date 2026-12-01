import { scopeKey } from '../../domain/semantics'
import type { Agent, Session } from '../../domain/types'

export interface ProjectDraftShelfTarget {
  scope: string
  label: string
  isProjectScoped: boolean
}

function normalizeWorkspacePath(value: string | null | undefined): string | null {
  const trimmed = (value || '').trim()
  if (!trimmed) return null
  const isWindows = /^[a-zA-Z]:[\\/]/.test(trimmed) || trimmed.startsWith('\\\\') || trimmed.startsWith('//')
  if (!isWindows) return trimmed.replace(/\/+$/, '') || '/'
  let normalized = trimmed.replaceAll('\\', '/')
  if (/^\/\/\?\/UNC\//i.test(normalized)) normalized = '//' + normalized.slice(8)
  else if (/^\/\/\?\/[a-zA-Z]:\//.test(normalized)) normalized = normalized.slice(4)
  return normalized.replace(/\/+$/, '').toLowerCase()
}

function workspaceBasename(value: string | null | undefined): string {
  if (!value) return ''
  const normalized = value.replaceAll('\\', '/').replace(/\/+$/, '')
  return normalized.split('/').filter(Boolean).pop() || ''
}

/**
 * Resolves the canonical project-level draft shelf scope for a session so all
 * sessions (across agents and git worktrees) belonging to the same project share
 * one persistent draft shelf. Falls back to the session scope only when the
 * session has no workspace or project identity.
 */
export function resolveProjectDraftShelf(
  session: Pick<
    Session,
    'id' | 'agent_id' | 'workspace' | 'worktree_root_workspace' | 'connection_id' | 'project_id' | 'project_name'
  > | null | undefined,
  agent?: Pick<Agent, 'connection_id'> | null,
): ProjectDraftShelfTarget {
  if (!session) {
    return { scope: '', label: '', isProjectScoped: false }
  }
  const connection = (session.connection_id || agent?.connection_id || '').trim()
  const location = connection ? `connection:${connection}` : 'connection:local'
  const effectiveWorkspace = session.worktree_root_workspace || session.workspace
  const normalizedWorkspace = normalizeWorkspacePath(effectiveWorkspace)

  if (normalizedWorkspace) {
    return {
      scope: `project-shelf:${location}::ws:${normalizedWorkspace}`,
      label: session.project_name?.trim() || workspaceBasename(effectiveWorkspace) || normalizedWorkspace,
      isProjectScoped: true,
    }
  }

  const projectId = (session.project_id || '').trim()
  if (projectId && projectId !== '__no_project__') {
    return {
      scope: `project-shelf:${location}::pid:${projectId}`,
      label: session.project_name?.trim() || projectId,
      isProjectScoped: true,
    }
  }

  const projectName = (session.project_name || '').trim()
  if (projectName && projectName.toLowerCase() !== 'home') {
    return {
      scope: `project-shelf:${location}::name:${projectName.toLowerCase()}`,
      label: projectName,
      isProjectScoped: true,
    }
  }

  return {
    scope: scopeKey(session.agent_id, session.id),
    label: '',
    isProjectScoped: false,
  }
}
