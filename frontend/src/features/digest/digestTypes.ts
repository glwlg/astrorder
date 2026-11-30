import {
  api,
  type DigestBundle,
  type DigestCollectRequest,
  type DigestItem,
  type DigestProjectGroup,
  type DigestSummaryStats,
} from '../../api/client'

export const DEV_DAILY_DUAL_TEMPLATE_ID = 'dev_daily_dual'

export interface ExtendedDigestCollectRequest extends DigestCollectRequest {
  include_uncommitted?: boolean
  skip_ci_commits?: boolean
}

export interface ExtendedDigestProjectGroup extends DigestProjectGroup {
  connection_id?: string
  remote_kind?: 'wsl' | 'ssh' | string
  wip_count?: number
}

export interface ExtendedDigestSummaryStats extends DigestSummaryStats {
  wip_count?: number
  filtered_ci_count?: number
}

export interface ExtendedDigestBundle extends Omit<DigestBundle, 'projects' | 'stats'> {
  projects: ExtendedDigestProjectGroup[]
  stats: ExtendedDigestSummaryStats
}

export function collectDigestExtended(
  payload: ExtendedDigestCollectRequest,
): Promise<ExtendedDigestBundle> {
  return api.collectDigest(payload as DigestCollectRequest) as Promise<ExtendedDigestBundle>
}

export interface RemoteSourceBadge {
  kind: 'wsl' | 'ssh'
  label: 'WSL' | 'SSH'
  title: string
}

export function resolveRemoteSourceBadge(
  group?: Pick<ExtendedDigestProjectGroup, 'connection_id' | 'remote_kind'>,
  item?: Pick<DigestItem, 'meta'>,
): RemoteSourceBadge | null {
  const itemKind = typeof item?.meta?.remote_kind === 'string' ? item.meta.remote_kind.trim().toLowerCase() : ''
  const itemConn = typeof item?.meta?.connection_id === 'string' ? item.meta.connection_id.trim() : ''
  const groupKind = typeof group?.remote_kind === 'string' ? group.remote_kind.trim().toLowerCase() : ''
  const groupConn = typeof group?.connection_id === 'string' ? group.connection_id.trim() : ''

  const conn = itemConn || groupConn
  let kind = itemKind || groupKind
  if (!kind && conn && conn.toLowerCase() !== 'local') {
    kind = conn.toLowerCase().startsWith('wsl:') ? 'wsl' : 'ssh'
  }
  if (!kind && item?.meta?.is_remote === true) {
    kind = 'ssh'
  }

  if (kind === 'wsl') {
    const distro = conn.toLowerCase().startsWith('wsl:') ? conn.slice(4) : ''
    return {
      kind: 'wsl',
      label: 'WSL',
      title: distro ? `WSL 远端工作区 (${distro})` : 'WSL 远端工作区',
    }
  }
  if (kind === 'ssh') {
    return {
      kind: 'ssh',
      label: 'SSH',
      title: conn ? `SSH 远端工作区 (${conn})` : 'SSH 远端工作区',
    }
  }
  return null
}
