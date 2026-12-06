import { useRef } from 'react'
import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useMobileVisualViewport } from './useMobileVisualViewport'

function Harness() {
  const ref = useRef<HTMLDivElement>(null)
  useMobileVisualViewport(ref)
  return (
    <div ref={ref} data-testid="workspace" className="mobile-workspace">
      <textarea aria-label="输入" />
    </div>
  )
}

const originalVisualViewport = Object.getOwnPropertyDescriptor(window, 'visualViewport')
const originalInnerHeight = Object.getOwnPropertyDescriptor(window, 'innerHeight')
const originalVisibilityState = Object.getOwnPropertyDescriptor(document, 'visibilityState')
const originalMatchMedia = window.matchMedia

function setupViewportHarness(initialHeight = 844) {
  const listeners = new Map<string, Set<EventListener>>()
  const vv = {
    height: initialHeight,
    offsetTop: 0,
    scale: 1,
    addEventListener: (type: string, fn: EventListener) => {
      if (!listeners.has(type)) listeners.set(type, new Set())
      listeners.get(type)!.add(fn)
    },
    removeEventListener: (type: string, fn: EventListener) => {
      listeners.get(type)?.delete(fn)
    },
  }
  const emit = (type: string) => listeners.get(type)?.forEach(fn => fn(new Event(type)))

  Object.defineProperty(window, 'innerHeight', { configurable: true, value: initialHeight })
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: vv })
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
  vi.spyOn(window, 'requestAnimationFrame').mockImplementation(cb => {
    cb(0)
    return 1
  })
  const scrollToSpy = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})

  return { vv, emit, scrollToSpy }
}

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.restoreAllMocks()
  if (originalVisualViewport) Object.defineProperty(window, 'visualViewport', originalVisualViewport)
  else Reflect.deleteProperty(window, 'visualViewport')
  if (originalInnerHeight) Object.defineProperty(window, 'innerHeight', originalInnerHeight)
  if (originalVisibilityState) Object.defineProperty(document, 'visibilityState', originalVisibilityState)
  else Reflect.deleteProperty(document, 'visibilityState')
  window.matchMedia = originalMatchMedia
})

describe('useMobileVisualViewport', () => {
  it('syncs workspace height and offsetTop when keyboard opens and resets cleanly on dismiss', () => {
    const { vv, emit } = setupViewportHarness(844)

    render(<Harness />)
    const root = screen.getByTestId('workspace')
    const input = screen.getByLabelText('输入')

    expect(root.dataset.keyboardOpen).toBeUndefined()

    // Simulate iOS keyboard opening + visual viewport shifting
    input.focus()
    vv.height = 468
    vv.offsetTop = 24
    act(() => emit('resize'))

    expect(root.dataset.keyboardOpen).toBe('true')
    expect(root.style.getPropertyValue('--m-vv-height')).toBe('468px')
    expect(root.style.getPropertyValue('--m-vv-top')).toBe('24px')

    // Simulate keyboard dismissing back to full screen
    vv.height = 844
    vv.offsetTop = 0
    act(() => emit('resize'))

    expect(root.dataset.keyboardOpen).toBeUndefined()
    expect(root.style.getPropertyValue('--m-vv-height')).toBe('')
    expect(root.style.getPropertyValue('--m-vv-top')).toBe('')
  })

  it('blurs active input and clears half-screen lock when swiping out of PWA with keyboard open and returning', () => {
    vi.useFakeTimers()
    const { vv, emit } = setupViewportHarness(844)

    render(<Harness />)
    const root = screen.getByTestId('workspace')
    const input = screen.getByLabelText('输入')

    // Open keyboard
    act(() => {
      input.focus()
      vv.height = 468
      vv.offsetTop = 24
      emit('resize')
    })
    expect(document.activeElement).toBe(input)
    expect(root.dataset.keyboardOpen).toBe('true')

    // Swipe up to exit PWA while keyboard is open: visibilityState -> hidden,
    // while iOS WebKit keeps stale visualViewport.height = 468.
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })

    expect(document.activeElement).not.toBe(input)
    expect(root.dataset.keyboardOpen).toBeUndefined()
    expect(root.style.getPropertyValue('--m-vv-height')).toBe('')
    expect(root.style.getPropertyValue('--m-vv-top')).toBe('')

    // Re-enter PWA while iOS still reports stale vv.height = 468 and tries to resurrect focus
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
      input.focus()
      document.dispatchEvent(new FocusEvent('focusin', { bubbles: true }))
      emit('resize')
      vi.advanceTimersByTime(500)
    })

    expect(document.activeElement).not.toBe(input)
    expect(root.dataset.keyboardOpen).toBeUndefined()
    expect(root.style.getPropertyValue('--m-vv-height')).toBe('')

    // Subsequent intentional user tap re-focuses and opens keyboard normally
    act(() => {
      document.dispatchEvent(new Event('pointerdown'))
      input.focus()
      document.dispatchEvent(new FocusEvent('focusin', { bubbles: true }))
      vv.height = 468
      emit('resize')
    })

    expect(document.activeElement).toBe(input)
    expect(root.dataset.keyboardOpen).toBe('true')
    expect(root.style.getPropertyValue('--m-vv-height')).toBe('468px')
  })

  it('releases keyboard on standalone PWA window blur (iOS home-swipe resign-active) before suspension', () => {
    const { vv, emit } = setupViewportHarness(844)
    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
      matches: query === '(display-mode: standalone)',
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }))

    render(<Harness />)
    const root = screen.getByTestId('workspace')
    const input = screen.getByLabelText('输入')

    act(() => {
      input.focus()
      vv.height = 472
      emit('resize')
    })
    expect(root.dataset.keyboardOpen).toBe('true')

    // iOS fires window blur immediately during swipe-up before visibilitychange
    act(() => {
      window.dispatchEvent(new Event('blur'))
    })

    expect(document.activeElement).not.toBe(input)
    expect(root.dataset.keyboardOpen).toBeUndefined()
    expect(root.style.getPropertyValue('--m-vv-height')).toBe('')
  })

  it('ignores visualViewport shrink when no editable control is focused or while pinch-zoomed', () => {
    const { vv, emit } = setupViewportHarness(844)

    render(<Harness />)
    const root = screen.getByTestId('workspace')
    const input = screen.getByLabelText('输入')

    // Stale shrink without focus must never lock half-screen
    vv.height = 468
    act(() => emit('resize'))
    expect(root.dataset.keyboardOpen).toBeUndefined()
    expect(root.style.getPropertyValue('--m-vv-height')).toBe('')

    // Pinch-zoom while focused must not collapse workspace height
    act(() => {
      input.focus()
      vv.scale = 1.6
      vv.height = 500
      emit('resize')
    })
    expect(root.dataset.keyboardOpen).toBeUndefined()
  })
})
