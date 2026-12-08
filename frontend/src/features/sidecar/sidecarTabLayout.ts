import { useCallback, useEffect, useState } from 'react'

export type SidecarTabLayout = 'top' | 'left'
export type SidecarTabLayoutScope = 'popout' | 'docked'

const LAYOUT_KEY_PREFIX = 'astrorder:sidecar-tab-layout:'
const COLLAPSED_KEY_PREFIX = 'astrorder:sidecar-tab-collapsed:'
const LAYOUT_SYNC_EVENT = 'astrorder:sidecar-tab-layout-change'

function readLayout(scope: SidecarTabLayoutScope): SidecarTabLayout {
  try {
    const raw = localStorage.getItem(`${LAYOUT_KEY_PREFIX}${scope}`)
    return raw === 'left' ? 'left' : 'top'
  } catch {
    return 'top'
  }
}

function readCollapsed(scope: SidecarTabLayoutScope): boolean {
  try {
    return localStorage.getItem(`${COLLAPSED_KEY_PREFIX}${scope}`) === '1'
  } catch {
    return false
  }
}

export function useSidecarTabLayout(scope: SidecarTabLayoutScope) {
  const [layout, setLayoutState] = useState<SidecarTabLayout>(() => readLayout(scope))
  const [collapsed, setCollapsedState] = useState<boolean>(() => readCollapsed(scope))

  useEffect(() => {
    setLayoutState(readLayout(scope))
    setCollapsedState(readCollapsed(scope))
  }, [scope])

  useEffect(() => {
    const sync = () => {
      setLayoutState(readLayout(scope))
      setCollapsedState(readCollapsed(scope))
    }
    const onStorage = (event: StorageEvent) => {
      if (
        !event.key ||
        event.key === `${LAYOUT_KEY_PREFIX}${scope}` ||
        event.key === `${COLLAPSED_KEY_PREFIX}${scope}`
      ) {
        sync()
      }
    }
    window.addEventListener('storage', onStorage)
    window.addEventListener(LAYOUT_SYNC_EVENT, sync)
    return () => {
      window.removeEventListener('storage', onStorage)
      window.removeEventListener(LAYOUT_SYNC_EVENT, sync)
    }
  }, [scope])

  const setLayout = useCallback(
    (next: SidecarTabLayout) => {
      setLayoutState(next)
      try {
        localStorage.setItem(`${LAYOUT_KEY_PREFIX}${scope}`, next)
      } catch {
        // Ignore storage quota or privacy restrictions.
      }
      window.dispatchEvent(new Event(LAYOUT_SYNC_EVENT))
    },
    [scope],
  )

  const toggleLayout = useCallback(() => {
    setLayout(layout === 'left' ? 'top' : 'left')
  }, [layout, setLayout])

  const setCollapsed = useCallback(
    (next: boolean) => {
      setCollapsedState(next)
      try {
        localStorage.setItem(`${COLLAPSED_KEY_PREFIX}${scope}`, next ? '1' : '0')
      } catch {
        // Ignore storage quota or privacy restrictions.
      }
      window.dispatchEvent(new Event(LAYOUT_SYNC_EVENT))
    },
    [scope],
  )

  const toggleCollapsed = useCallback(() => {
    setCollapsed(!collapsed)
  }, [collapsed, setCollapsed])

  return {
    layout,
    setLayout,
    toggleLayout,
    collapsed,
    setCollapsed,
    toggleCollapsed,
  }
}
