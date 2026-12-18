import { useCallback, useMemo, type ReactNode } from 'react'
import { useInRouterContext, useLocation, useSearchParams } from 'react-router-dom'

export type QueryParamPatch = Record<string, string | null | undefined>

export interface RouteQueryHandle {
  enabled: boolean
  pathname: string
  searchParams: URLSearchParams
  patchParams: (patch: QueryParamPatch) => void
}

const EMPTY_PARAMS = new URLSearchParams()
const NOOP_PATCH = () => {}

export const DISABLED_ROUTE_QUERY_HANDLE: RouteQueryHandle = {
  enabled: false,
  pathname: '',
  searchParams: EMPTY_PARAMS,
  patchParams: NOOP_PATCH,
}

export function applyQueryParamPatch(
  prev: URLSearchParams,
  patch: QueryParamPatch,
): { next: URLSearchParams; changed: boolean } {
  const next = new URLSearchParams(prev)
  let changed = false
  for (const [key, value] of Object.entries(patch)) {
    const clean = value == null ? '' : String(value).trim()
    const current = next.get(key)
    if (!clean) {
      if (current !== null) {
        next.delete(key)
        changed = true
      }
    } else if (current !== clean) {
      next.set(key, clean)
      changed = true
    }
  }
  return { next, changed }
}

function matchesRoutePrefix(
  pathname: string,
  routePrefix?: string | readonly string[],
): boolean {
  if (!routePrefix) return true
  const prefixes = typeof routePrefix === 'string' ? [routePrefix] : routePrefix
  return prefixes.some((prefix) => pathname === prefix || pathname.startsWith(`${prefix}/`))
}

export function useRouteQuerySync(options?: {
  enabled?: boolean
  routePrefix?: string | readonly string[]
}): RouteQueryHandle {
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const active =
    (options?.enabled ?? true) && matchesRoutePrefix(location.pathname, options?.routePrefix)

  const patchParams = useCallback(
    (patch: QueryParamPatch) => {
      if (!active) return
      setSearchParams(
        (prev) => {
          const { next, changed } = applyQueryParamPatch(prev, patch)
          return changed ? next : prev
        },
        { replace: true },
      )
    },
    [active, setSearchParams],
  )

  return useMemo(
    () => ({
      enabled: active,
      pathname: location.pathname,
      searchParams: active ? searchParams : EMPTY_PARAMS,
      patchParams,
    }),
    [active, location.pathname, patchParams, searchParams],
  )
}

function RouterQueryProvider({
  enabled,
  routePrefix,
  children,
}: {
  enabled?: boolean
  routePrefix?: string | readonly string[]
  children: (handle: RouteQueryHandle) => ReactNode
}) {
  const handle = useRouteQuerySync({ enabled, routePrefix })
  return <>{children(handle)}</>
}

export function OptionalRouteQuery({
  enabled = true,
  routePrefix,
  children,
}: {
  enabled?: boolean
  routePrefix?: string | readonly string[]
  children: (handle: RouteQueryHandle) => ReactNode
}) {
  const inRouter = useInRouterContext()
  if (!inRouter || !enabled) {
    return <>{children(DISABLED_ROUTE_QUERY_HANDLE)}</>
  }
  return (
    <RouterQueryProvider enabled={enabled} routePrefix={routePrefix}>
      {children}
    </RouterQueryProvider>
  )
}
