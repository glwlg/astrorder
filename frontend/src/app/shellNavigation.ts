import type { ExtensionPageRegistration } from '../features/extensions/types'
import { resolveExtensionPagePath } from '../features/extensions/types'

/**
 * Positive route predicate for chat routes that own the 352px secondary session rail.
 * All other routes default to the 64px compact icon rail unless an extension page
 * explicitly declares `hasSecondaryPanel: true`.
 */
export function isPrimaryChatRoute(pathname: string): boolean {
  if (pathname === '/' || pathname === '/chat') return true
  return pathname.startsWith('/chat/') && !pathname.startsWith('/chat/group-')
}

export function matchesPathPrefix(pathname: string, target: string): boolean {
  return pathname === target || pathname.startsWith(`${target}/`)
}

export function findActiveExtensionPage(
  pathname: string,
  pages: readonly ExtensionPageRegistration[],
): ExtensionPageRegistration | undefined {
  return pages.find((page) => {
    if (page.id === 'groups' && pathname.startsWith('/chat/group-')) return true
    const pagePath = resolveExtensionPagePath(page)
    return matchesPathPrefix(pathname, pagePath)
  })
}

export function hasSecondarySidebarPanel(
  pathname: string,
  activeExtensionPage?: Pick<ExtensionPageRegistration, 'hasSecondaryPanel'> | null,
): boolean {
  return isPrimaryChatRoute(pathname) || Boolean(activeExtensionPage?.hasSecondaryPanel)
}
