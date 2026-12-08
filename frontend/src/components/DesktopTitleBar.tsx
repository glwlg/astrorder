import { useCallback, useEffect, useState } from 'react'
import { useLocation } from 'react-router-dom'
import { getDesktopPlatform } from '../desktop/platform'

interface DesktopWindowBridge {
  platform?: string
  minimize?: () => Promise<void> | void
  maximize?: () => Promise<boolean> | boolean
  close?: () => Promise<void> | void
  isMaximized?: () => Promise<boolean> | boolean
}

function getDesktopWindowBridge(): DesktopWindowBridge | null {
  if (typeof window === 'undefined') return null
  const bridge = (window as unknown as { astrorderDesktop?: DesktopWindowBridge }).astrorderDesktop
  if (!bridge || typeof bridge.minimize !== 'function' || typeof bridge.maximize !== 'function' || typeof bridge.close !== 'function') {
    return null
  }
  return bridge
}

export function DesktopTitleBar() {
  const location = useLocation()
  const bridge = getDesktopWindowBridge()
  const [maximized, setMaximized] = useState(false)
  const platform = bridge?.platform ? bridge.platform.toLowerCase() : getDesktopPlatform()
  const isMac = platform === 'darwin'

  const isSettingsWindow = location.pathname === '/settings' || location.pathname.startsWith('/settings/')
  const isPopoutWindow = location.pathname === '/popout'
  const queryPopoutTitle = isPopoutWindow
    ? (new URLSearchParams(location.search).get('title') || '').trim()
    : ''
  const [popoutTitle, setPopoutTitle] = useState(queryPopoutTitle)

  useEffect(() => {
    setPopoutTitle(queryPopoutTitle)
  }, [queryPopoutTitle])

  useEffect(() => {
    if (!isPopoutWindow) return
    const onPopoutTitle = (event: Event) => {
      const next = (event as CustomEvent<{ title?: unknown }>).detail?.title
      if (typeof next === 'string') {
        setPopoutTitle(next.trim())
      }
    }
    window.addEventListener('astrorder:popout-title', onPopoutTitle)
    return () => window.removeEventListener('astrorder:popout-title', onPopoutTitle)
  }, [isPopoutWindow])

  const syncMaximized = useCallback(() => {
    if (!bridge?.isMaximized) return
    void Promise.resolve(bridge.isMaximized())
      .then((state) => {
        if (typeof state === 'boolean') setMaximized(state)
      })
      .catch(() => {})
  }, [bridge])

  useEffect(() => {
    if (!bridge || typeof document === 'undefined') return
    document.documentElement.classList.add('has-custom-titlebar')
    if (isMac) {
      document.documentElement.classList.add('platform-darwin')
    }
    syncMaximized()

    const onWindowState = (event: Event) => {
      const next = (event as CustomEvent<{ maximized?: unknown }>).detail?.maximized
      if (typeof next === 'boolean') {
        setMaximized(next)
      }
    }

    let resizeTimer: number | null = null
    const onResize = () => {
      if (resizeTimer !== null) window.clearTimeout(resizeTimer)
      resizeTimer = window.setTimeout(() => {
        resizeTimer = null
        syncMaximized()
      }, 120)
    }

    window.addEventListener('astrorder:window-state', onWindowState)
    window.addEventListener('resize', onResize)
    return () => {
      window.removeEventListener('astrorder:window-state', onWindowState)
      window.removeEventListener('resize', onResize)
      if (resizeTimer !== null) window.clearTimeout(resizeTimer)
      document.documentElement.classList.remove('has-custom-titlebar')
      if (isMac) {
        document.documentElement.classList.remove('platform-darwin')
      }
    }
  }, [bridge, isMac, syncMaximized])

  if (!bridge) return null

  const handleMinimize = () => {
    void Promise.resolve(bridge.minimize?.()).catch(() => {})
  }

  const handleToggleMaximize = () => {
    void Promise.resolve(bridge.maximize?.())
      .then((next) => {
        if (typeof next === 'boolean') setMaximized(next)
        else syncMaximized()
      })
      .catch(() => {})
  }

  const handleClose = () => {
    void Promise.resolve(bridge.close?.()).catch(() => {})
  }

  return (
    <header
      className="desktop-titlebar"
      data-maximized={maximized ? 'true' : 'false'}
      data-platform={platform}
      aria-label="窗口标题栏"
    >
      <div
        className="desktop-titlebar-drag"
        onDoubleClick={handleToggleMaximize}
      >
        <div className="desktop-titlebar-brand">
          <img
            className="desktop-titlebar-logo"
            src="/logo.png"
            alt=""
            width={16}
            height={16}
            aria-hidden="true"
            draggable={false}
          />
          <span className="desktop-titlebar-name">星序</span>
          <span className="desktop-titlebar-sep" aria-hidden="true" />
          <span
            className={`desktop-titlebar-tag${isPopoutWindow ? ' is-document' : ''}`}
            title={isPopoutWindow ? popoutTitle || '独立窗口' : undefined}
          >
            {isSettingsWindow
              ? 'SETTINGS · 设置'
              : isPopoutWindow
                ? popoutTitle || '独立窗口'
                : 'ASTRORDER'}
          </span>
        </div>
      </div>

      {!isMac && (
      <div className="desktop-titlebar-controls" role="group" aria-label="窗口控制">
        <button
          type="button"
          className="desktop-titlebar-btn"
          onClick={handleMinimize}
          aria-label="最小化"
          title="最小化"
        >
          <svg viewBox="0 0 12 12" width="11" height="11" aria-hidden="true">
            <path d="M2 6.5h8" fill="none" stroke="currentColor" strokeWidth="1.35" strokeLinecap="round" />
          </svg>
        </button>

        <button
          type="button"
          className="desktop-titlebar-btn"
          onClick={handleToggleMaximize}
          aria-label={maximized ? '还原窗口' : '最大化'}
          title={maximized ? '还原窗口' : '最大化'}
        >
          {maximized ? (
            <svg viewBox="0 0 12 12" width="11" height="11" aria-hidden="true">
              <path
                d="M4 3.5V2.4c0-.22.18-.4.4-.4h5.2c.22 0 .4.18.4.4v5.2c0 .22-.18.4-.4.4H8.5"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.2"
                strokeLinecap="round"
              />
              <rect
                x="2"
                y="4"
                width="6"
                height="6"
                rx="1"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.2"
              />
            </svg>
          ) : (
            <svg viewBox="0 0 12 12" width="11" height="11" aria-hidden="true">
              <rect
                x="2.2"
                y="2.2"
                width="7.6"
                height="7.6"
                rx="1.2"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.25"
              />
            </svg>
          )}
        </button>

        <button
          type="button"
          className="desktop-titlebar-btn is-close"
          onClick={handleClose}
          aria-label={isSettingsWindow ? '关闭设置窗口' : isPopoutWindow ? '关闭独立窗口' : '关闭窗口'}
          title={isSettingsWindow ? '关闭设置窗口' : isPopoutWindow ? '关闭窗口' : '最小化到托盘'}
        >
          <svg viewBox="0 0 12 12" width="11" height="11" aria-hidden="true">
            <path
              d="M2.6 2.6l6.8 6.8M9.4 2.6l-6.8 6.8"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.35"
              strokeLinecap="round"
            />
          </svg>
        </button>
      </div>
      )}
    </header>
  )
}
