import { useEffect, type RefObject } from 'react'

const FOCUSED_SHRINK_THRESHOLD = 60
const MAX_UNZOOMED_SCALE = 1.05
const NON_TEXT_INPUT_TYPES = new Set([
  'button',
  'checkbox',
  'color',
  'file',
  'hidden',
  'image',
  'radio',
  'range',
  'reset',
  'submit',
])

function getDeepActiveElement(): HTMLElement | null {
  let active: Element | null = document.activeElement
  while (active instanceof HTMLElement && active.shadowRoot?.activeElement) {
    active = active.shadowRoot.activeElement
  }
  return active instanceof HTMLElement ? active : null
}

function isKeyboardEditable(el: EventTarget | null): el is HTMLElement {
  if (!(el instanceof HTMLElement)) return false
  if (el.isContentEditable) return true
  if (el.tagName === 'TEXTAREA') {
    const textarea = el as HTMLTextAreaElement
    return !textarea.disabled && !textarea.readOnly
  }
  if (el.tagName === 'INPUT') {
    const input = el as HTMLInputElement
    if (input.disabled || input.readOnly) return false
    return !NON_TEXT_INPUT_TYPES.has((input.type || 'text').toLowerCase())
  }
  return false
}

function isTouchOrStandaloneMobile(): boolean {
  const nav = navigator as Navigator & { standalone?: boolean }
  if (nav.standalone === true) return true
  if (typeof window.matchMedia === 'function') {
    if (window.matchMedia('(display-mode: standalone)').matches) return true
    if (window.matchMedia('(pointer: coarse)').matches) return true
  }
  return (navigator.maxTouchPoints || 0) > 0
}

/**
 * Keeps the fixed mobile workspace aligned to window.visualViewport when the iOS/Android
 * virtual keyboard opens, and cleanly releases focus + viewport overrides across PWA
 * background/foreground transitions so iOS WebKit does not resume with a half-screen gap
 * or an orphaned form accessory bar.
 */
export function useMobileVisualViewport(rootRef: RefObject<HTMLElement | null>): void {
  useEffect(() => {
    const vv = window.visualViewport
    if (!vv) return

    let rafId: number | null = null
    let timers: number[] = []
    let resumeGuardTimer: number | null = null
    let wasKeyboardOpen = false
    let needsResumeReset = false
    let suppressStaleResumeFocus = false

    const clearResumeGuard = () => {
      suppressStaleResumeFocus = false
      if (resumeGuardTimer !== null) {
        window.clearTimeout(resumeGuardTimer)
        resumeGuardTimer = null
      }
    }

    const clearTimers = () => {
      if (rafId !== null) {
        window.cancelAnimationFrame(rafId)
        rafId = null
      }
      for (const timer of timers) window.clearTimeout(timer)
      timers = []
    }

    const resetWindowScroll = () => {
      if (window.scrollY !== 0 || document.documentElement.scrollTop !== 0) {
        window.scrollTo(0, 0)
      }
    }

    const resetKeyboardLayout = (root: HTMLElement) => {
      wasKeyboardOpen = false
      root.style.removeProperty('--m-vv-height')
      root.style.removeProperty('--m-vv-top')
      delete root.dataset.keyboardOpen
      resetWindowScroll()
    }

    const blurActiveEditable = () => {
      const active = getDeepActiveElement()
      if (isKeyboardEditable(active)) {
        active.blur()
      }
    }

    const sync = () => {
      const root = rootRef.current
      if (!root) return
      if (document.visibilityState === 'hidden') {
        if (wasKeyboardOpen || root.dataset.keyboardOpen) {
          resetKeyboardLayout(root)
        }
        return
      }
      if (suppressStaleResumeFocus) {
        blurActiveEditable()
      }

      const active = getDeepActiveElement()
      const editing = isKeyboardEditable(active)
      const scale = typeof vv.scale === 'number' && vv.scale > 0 ? vv.scale : 1
      const vvHeight = Math.round(vv.height)
      const vvTop = Math.max(0, Math.round(vv.offsetTop))
      const shrink = Math.round(window.innerHeight - vv.height)
      const keyboardOpen =
        editing &&
        scale <= MAX_UNZOOMED_SCALE &&
        vvHeight > 0 &&
        shrink > FOCUSED_SHRINK_THRESHOLD

      if (keyboardOpen) {
        const scrollEl = !wasKeyboardOpen
          ? root.querySelector<HTMLElement>('.m-transcript, .bot-group-chat-messages')
          : null
        const nearBottom = scrollEl
          ? scrollEl.scrollHeight - scrollEl.scrollTop - scrollEl.clientHeight < 160
          : false

        root.style.setProperty('--m-vv-height', `${vvHeight}px`)
        root.style.setProperty('--m-vv-top', `${vvTop}px`)
        root.dataset.keyboardOpen = 'true'

        resetWindowScroll()
        if (!wasKeyboardOpen) {
          wasKeyboardOpen = true
          if (scrollEl && nearBottom) {
            window.requestAnimationFrame(() => {
              scrollEl.scrollTop = scrollEl.scrollHeight
            })
          }
        }
      } else if (wasKeyboardOpen || root.dataset.keyboardOpen) {
        resetKeyboardLayout(root)
      } else {
        resetWindowScroll()
      }
    }

    const scheduleSync = () => {
      if (rafId !== null) window.cancelAnimationFrame(rafId)
      rafId = window.requestAnimationFrame(() => {
        rafId = null
        sync()
      })
    }

    const scheduleSettledSync = (delays: number[] = [80, 220, 400], immediate = true) => {
      if (immediate) sync()
      scheduleSync()
      for (const timer of timers) window.clearTimeout(timer)
      timers = delays.map(delay => window.setTimeout(sync, delay))
    }

    const handleUserInteraction = () => {
      needsResumeReset = false
      clearResumeGuard()
    }

    const handleBackground = () => {
      const active = getDeepActiveElement()
      const editing = isKeyboardEditable(active)
      if (wasKeyboardOpen || editing || rootRef.current?.dataset.keyboardOpen) {
        needsResumeReset = true
        if (editing && active) {
          active.blur()
        }
      }
      clearTimers()
      const root = rootRef.current
      if (root) {
        resetKeyboardLayout(root)
      } else {
        resetWindowScroll()
      }
    }

    const handleForeground = () => {
      if (document.visibilityState === 'hidden') return
      if (needsResumeReset) {
        needsResumeReset = false
        suppressStaleResumeFocus = true
        if (resumeGuardTimer !== null) window.clearTimeout(resumeGuardTimer)
        resumeGuardTimer = window.setTimeout(clearResumeGuard, 450)
        blurActiveEditable()
        const root = rootRef.current
        if (root) {
          resetKeyboardLayout(root)
        } else {
          resetWindowScroll()
        }
        scheduleSettledSync([80, 220, 450, 800], false)
        return
      }
      scheduleSettledSync([80, 220, 450], true)
    }

    const handleWindowBlur = () => {
      if (!isTouchOrStandaloneMobile()) return
      const active = getDeepActiveElement()
      if (!wasKeyboardOpen && !isKeyboardEditable(active) && !rootRef.current?.dataset.keyboardOpen) {
        return
      }
      handleBackground()
    }

    const handleVisibilityChange = () => {
      if (document.visibilityState === 'hidden') {
        handleBackground()
      } else {
        handleForeground()
      }
    }

    const handleOrientationChange = () => {
      scheduleSettledSync()
    }

    const handleFocusIn = () => {
      if (suppressStaleResumeFocus) {
        blurActiveEditable()
        const root = rootRef.current
        if (root) resetKeyboardLayout(root)
        return
      }
      scheduleSettledSync()
    }

    const handleFocusOut = () => {
      scheduleSettledSync([80, 220, 400], false)
    }

    vv.addEventListener('resize', scheduleSync)
    vv.addEventListener('scroll', scheduleSync)
    window.addEventListener('resize', scheduleSync)
    window.addEventListener('orientationchange', handleOrientationChange)
    window.addEventListener('pagehide', handleBackground)
    window.addEventListener('pageshow', handleForeground)
    window.addEventListener('blur', handleWindowBlur)
    window.addEventListener('focus', handleForeground)
    document.addEventListener('visibilitychange', handleVisibilityChange)
    document.addEventListener('pointerdown', handleUserInteraction, { capture: true, passive: true })
    document.addEventListener('touchstart', handleUserInteraction, { capture: true, passive: true })
    document.addEventListener('keydown', handleUserInteraction, { capture: true, passive: true })
    document.addEventListener('focusin', handleFocusIn)
    document.addEventListener('focusout', handleFocusOut)

    sync()

    return () => {
      clearTimers()
      clearResumeGuard()
      vv.removeEventListener('resize', scheduleSync)
      vv.removeEventListener('scroll', scheduleSync)
      window.removeEventListener('resize', scheduleSync)
      window.removeEventListener('orientationchange', handleOrientationChange)
      window.removeEventListener('pagehide', handleBackground)
      window.removeEventListener('pageshow', handleForeground)
      window.removeEventListener('blur', handleWindowBlur)
      window.removeEventListener('focus', handleForeground)
      document.removeEventListener('visibilitychange', handleVisibilityChange)
      document.removeEventListener('pointerdown', handleUserInteraction, true)
      document.removeEventListener('touchstart', handleUserInteraction, true)
      document.removeEventListener('keydown', handleUserInteraction, true)
      document.removeEventListener('focusin', handleFocusIn)
      document.removeEventListener('focusout', handleFocusOut)
      const root = rootRef.current
      if (root) {
        root.style.removeProperty('--m-vv-height')
        root.style.removeProperty('--m-vv-top')
        delete root.dataset.keyboardOpen
      }
    }
  }, [rootRef])
}
