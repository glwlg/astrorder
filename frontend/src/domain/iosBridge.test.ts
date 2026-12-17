import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  getIOSBridge,
  getIOSClipboardImageState,
  isIOSNativeShell,
  readClipboardImageFileViaIOS,
  saveImageViaIOS,
  setIOSAudioKeepAlive,
  setIOSIdleTimerDisabled,
  shareViaIOS,
  signalIOSReady,
  syncIOSBadge,
  triggerIOSHaptic,
  type AstrorderIOSBridge,
} from './iosBridge'
import {
  deliverBrowserNotification,
  disableSystemNotifications,
  notificationPermission,
  requestNotificationPermission,
  testSystemNotification,
} from './notifications'
import { hapticFeedback } from '../features/mobile/mobileGestures'
import { OLED_DARK_STORAGE_KEY, applyOledDarkMode, readStoredOledDarkMode } from '../themeAccent'

function setMockBridge(bridge?: AstrorderIOSBridge) {
  const win = window as unknown as { astrorderIOS?: AstrorderIOSBridge }
  if (bridge) {
    win.astrorderIOS = bridge
  } else {
    delete win.astrorderIOS
  }
}

afterEach(() => {
  setMockBridge(undefined)
  delete document.documentElement.dataset.astrorderIosShell
  delete document.documentElement.dataset.astrorderOled
  localStorage.clear()
  vi.restoreAllMocks()
})

describe('iOS native bridge integration', () => {
  it('detects native shell and safely forwards haptic, idle timer, badge, share, and saveImage', async () => {
    expect(isIOSNativeShell()).toBe(false)
    expect(getIOSBridge()).toBeUndefined()

    const haptic = vi.fn()
    const setAudioKeepAlive = vi.fn()
    const setIdleTimerDisabled = vi.fn()
    const setBadge = vi.fn()
    const signalReady = vi.fn()
    const share = vi.fn().mockResolvedValue(true)
    const saveImage = vi.fn().mockResolvedValue(true)

    setMockBridge({
      version: '0.1.27',
      isNativeShell: true,
      haptic,
      setAudioKeepAlive,
      setIdleTimerDisabled,
      setBadge,
      signalReady,
      share,
      saveImage,
    })

    expect(isIOSNativeShell()).toBe(true)
    signalIOSReady()
    expect(signalReady).toHaveBeenCalledTimes(1)
    expect(document.documentElement.dataset.astrorderIosShell).toBe('1')

    setIOSAudioKeepAlive(true)
    expect(setAudioKeepAlive).toHaveBeenCalledWith(true)
    setIOSAudioKeepAlive(true, { title: '星序 · 识海语音', subtitle: '实时语音聆听中', paused: false })
    expect(setAudioKeepAlive).toHaveBeenLastCalledWith(true, { title: '星序 · 识海语音', subtitle: '实时语音聆听中', paused: false })
    setIOSAudioKeepAlive(false)
    expect(setAudioKeepAlive).toHaveBeenLastCalledWith(false)

    triggerIOSHaptic('success')
    expect(haptic).toHaveBeenCalledWith('success')

    hapticFeedback(10)
    expect(haptic).toHaveBeenLastCalledWith('selection')
    hapticFeedback([12, 30, 18])
    expect(haptic).toHaveBeenLastCalledWith('success')

    setIOSIdleTimerDisabled(true)
    expect(setIdleTimerDisabled).toHaveBeenCalledWith(true)

    syncIOSBadge(5.9)
    expect(setBadge).toHaveBeenCalledWith(5)
    syncIOSBadge(-2)
    expect(setBadge).toHaveBeenCalledWith(0)

    await expect(shareViaIOS({ title: '图片', url: 'https://example.com/a.png' })).resolves.toBe(true)
    expect(share).toHaveBeenCalledWith({ title: '图片', url: 'https://example.com/a.png' })

    await expect(saveImageViaIOS('/api/v1/files/1', 'a.png')).resolves.toBe(true)
    expect(saveImage).toHaveBeenCalledWith('/api/v1/files/1', 'a.png')
  })

  it('routes notification permission, test, delivery, and disable through iOS native shell', async () => {
    const requestNotificationPermissionMock = vi.fn().mockResolvedValue('granted')
    const notifyMock = vi.fn().mockResolvedValue(true)
    const setBadgeMock = vi.fn()

    const bridge: AstrorderIOSBridge = {
      version: '0.1.27',
      isNativeShell: true,
      notificationPermission: 'default',
      isForeground: false,
      requestNotificationPermission: requestNotificationPermissionMock,
      notify: notifyMock,
      setBadge: setBadgeMock,
    }
    setMockBridge(bridge)

    expect(notificationPermission()).toBe('default')

    const next = await requestNotificationPermission()
    expect(next).toBe('granted')
    expect(requestNotificationPermissionMock).toHaveBeenCalledTimes(1)

    bridge.notificationPermission = 'granted'
    expect(notificationPermission()).toBe('granted')

    await testSystemNotification()
    expect(notifyMock).toHaveBeenCalledWith(
      expect.objectContaining({
        title: '星序 · 测试通知',
        force: true,
      }),
    )

    notifyMock.mockClear()
    const delivered = await deliverBrowserNotification({
      key: 'approval-1',
      kind: 'approval_pending',
      title: '需要审批',
      message: 'Codex 请求执行命令',
      agent_id: 'codex-1',
      session_id: 's1',
      created_at: '2026-12-16T14:00:00Z',
    })
    expect(delivered).toBe(true)
    expect(notifyMock).toHaveBeenCalledWith({
      title: '需要审批',
      body: 'Codex 请求执行命令',
      tag: 'approval-1',
      url: '/mobile/chat/s1?agent_id=codex-1',
      force: false,
    })

    await disableSystemNotifications()
    expect(setBadgeMock).toHaveBeenCalledWith(0)
    expect(notificationPermission()).toBe('default')
  })

  it('reads clipboard image state and converts base64 payload into a File', async () => {
    const readClipboardImage = vi.fn().mockResolvedValue({
      dataUrl: 'data:image/jpeg;base64,/9j/4AAQ',
      mimeType: 'image/jpeg',
      fileName: 'clipboard-123.jpg',
    })
    setMockBridge({
      version: '0.1.27',
      isNativeShell: true,
      hasClipboardImage: true,
      clipboardChangeCount: 7,
      readClipboardImage,
    })

    expect(getIOSClipboardImageState()).toEqual({ hasImage: true, changeCount: 7 })
    const file = await readClipboardImageFileViaIOS()
    expect(file).toBeInstanceOf(File)
    expect(file?.name).toBe('clipboard-123.jpg')
    expect(file?.type).toBe('image/jpeg')
    expect((file?.size ?? 0) > 0).toBe(true)
  })

  it('attaches approvalMeta only for actionable approval.upsert notifications and toggles OLED dark mode', async () => {
    const notifyMock = vi.fn().mockResolvedValue(true)
    setMockBridge({
      version: '0.1.27',
      isNativeShell: true,
      notificationPermission: 'granted',
      isForeground: false,
      notify: notifyMock,
    })

    await deliverBrowserNotification({
      key: 'appr-cmd-1',
      kind: 'approval_pending',
      title: '操作等待审批',
      message: '会话 A · 操作等待审批',
      agent_id: 'codex-1',
      session_id: 's-42',
      target_id: 'codex:9001',
      source: 'approval.upsert',
      created_at: '2026-12-17T08:00:00Z',
    })
    expect(notifyMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        approvalMeta: {
          agentId: 'codex-1',
          sessionId: 's-42',
          targetId: 'codex:9001',
        },
      }),
    )

    // User-input questions must NOT get inline approve/reject actions
    notifyMock.mockClear()
    await deliverBrowserNotification({
      key: 'appr-q-1',
      kind: 'approval_pending',
      title: 'Codex 等待你的回答',
      message: '会话 A · Codex 等待你的回答',
      agent_id: 'codex-1',
      session_id: 's-42',
      target_id: 'codex:9002',
      source: 'approval.upsert',
      created_at: '2026-12-17T08:00:00Z',
    })
    expect(notifyMock.mock.calls[0][0].approvalMeta).toBeUndefined()

    // OLED pure-black dark mode toggle persists and sets root attribute
    expect(readStoredOledDarkMode()).toBe(false)
    applyOledDarkMode(true)
    expect(localStorage.getItem(OLED_DARK_STORAGE_KEY)).toBe('1')
    expect(document.documentElement.dataset.astrorderOled).toBe('1')
    applyOledDarkMode(false)
    expect(localStorage.getItem(OLED_DARK_STORAGE_KEY)).toBeNull()
    expect(document.documentElement.dataset.astrorderOled).toBeUndefined()
  })
})
