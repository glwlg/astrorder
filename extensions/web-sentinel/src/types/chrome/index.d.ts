// Minimal Manifest V3 Chrome Extension API ambient declarations
// Used as a fallback when @types/chrome is not installed in node_modules.

declare namespace chrome {
  namespace runtime {
    interface MessageSender {
      tab?: tabs.Tab
      frameId?: number
      id?: string
      url?: string
      origin?: string
    }

    interface Manifest {
      version: string
      name: string
      manifest_version: number
      [key: string]: unknown
    }

    const enum ContextType {
      TAB = 'TAB',
      POPUP = 'POPUP',
      BACKGROUND = 'BACKGROUND',
      OFFSCREEN_DOCUMENT = 'OFFSCREEN_DOCUMENT',
      SIDE_PANEL = 'SIDE_PANEL',
    }

    interface ExtensionContext {
      contextType: ContextType
      documentUrl?: string
      tabId?: number
      windowId?: number
    }

    function getURL(path: string): string
    function getManifest(): Manifest
    function sendMessage<M = any, R = any>(message: M): Promise<R>
    function getContexts(filter: {
      contextTypes?: ContextType[]
      documentUrls?: string[]
    }): Promise<ExtensionContext[]>

    const onInstalled: {
      addListener(callback: (details: { reason: string; previousVersion?: string }) => void): void
    }
    const onStartup: {
      addListener(callback: () => void): void
    }
    const onMessage: {
      addListener(
        callback: (
          message: any,
          sender: MessageSender,
          sendResponse: (response?: any) => void,
        ) => boolean | void,
      ): void
      removeListener(
        callback: (
          message: any,
          sender: MessageSender,
          sendResponse: (response?: any) => void,
        ) => boolean | void,
      ): void
    }
  }

  namespace storage {
    interface StorageChange {
      oldValue?: unknown
      newValue?: unknown
    }

    interface StorageArea {
      get(keys?: string | string[] | Record<string, unknown> | null): Promise<Record<string, unknown>>
      set(items: Record<string, unknown>): Promise<void>
      remove(keys: string | string[]): Promise<void>
      clear(): Promise<void>
    }

    const local: StorageArea
    const session: StorageArea
    const sync: StorageArea

    const onChanged: {
      addListener(callback: (changes: Record<string, StorageChange>, areaName: string) => void): void
      removeListener(callback: (changes: Record<string, StorageChange>, areaName: string) => void): void
    }
  }

  namespace alarms {
    interface Alarm {
      name: string
      scheduledTime: number
      periodInMinutes?: number
    }

    interface AlarmCreateInfo {
      when?: number
      delayInMinutes?: number
      periodInMinutes?: number
    }

    function create(name: string, alarmInfo: AlarmCreateInfo): Promise<void>
    function get(name?: string): Promise<Alarm | undefined>
    function clear(name?: string): Promise<boolean>

    const onAlarm: {
      addListener(callback: (alarm: Alarm) => void): void
    }
  }

  namespace tabs {
    interface Tab {
      id?: number
      index: number
      windowId: number
      active: boolean
      pinned?: boolean
      url?: string
      title?: string
      status?: string
      discarded?: boolean
      autoDiscardable?: boolean
    }

    interface TabChangeInfo {
      status?: string
      url?: string
      title?: string
    }

    interface QueryInfo {
      active?: boolean
      currentWindow?: boolean
      lastFocusedWindow?: boolean
      windowId?: number
      url?: string | string[]
    }

    interface CreateProperties {
      url?: string
      active?: boolean
      windowId?: number
      index?: number
      openerTabId?: number
    }

    interface UpdateProperties {
      url?: string
      active?: boolean
      autoDiscardable?: boolean
      pinned?: boolean
    }

    interface CaptureVisibleTabOptions {
      format?: 'jpeg' | 'png'
      quality?: number
    }

    interface MessageSendOptions {
      frameId?: number
    }

    function query(queryInfo: QueryInfo): Promise<Tab[]>
    function get(tabId: number): Promise<Tab>
    function create(createProperties: CreateProperties): Promise<Tab>
    function update(tabId: number, updateProperties: UpdateProperties): Promise<Tab>
    function reload(tabId?: number): Promise<void>
    function remove(tabIds: number | number[]): Promise<void>
    function goBack(tabId?: number): Promise<void>
    function sendMessage<M = any, R = any>(
      tabId: number,
      message: M,
      options?: MessageSendOptions,
    ): Promise<R>
    function captureVisibleTab(
      windowId?: number,
      options?: CaptureVisibleTabOptions,
    ): Promise<string>

    const onUpdated: {
      addListener(callback: (tabId: number, changeInfo: TabChangeInfo, tab: Tab) => void): void
      removeListener(callback: (tabId: number, changeInfo: TabChangeInfo, tab: Tab) => void): void
    }
    const onCreated: {
      addListener(callback: (tab: Tab) => void): void
      removeListener(callback: (tab: Tab) => void): void
    }
    const onRemoved: {
      addListener(callback: (tabId: number, removeInfo?: { windowId?: number; isWindowClosing?: boolean }) => void): void
      removeListener(callback: (tabId: number, removeInfo?: { windowId?: number; isWindowClosing?: boolean }) => void): void
    }
    const onActivated: {
      addListener(callback: (activeInfo: { tabId: number; windowId: number }) => void): void
    }
  }

  namespace windows {
    const WINDOW_ID_CURRENT: number
    const WINDOW_ID_NONE: number

    interface Window {
      id?: number
      focused: boolean
      tabs?: tabs.Tab[]
    }

    interface CreateData {
      url?: string | string[]
      type?: 'normal' | 'popup' | 'panel'
      width?: number
      height?: number
      focused?: boolean
    }

    interface UpdateInfo {
      focused?: boolean
    }

    function getLastFocused(getInfo?: { populate?: boolean }): Promise<Window>
    function getCurrent(getInfo?: { populate?: boolean }): Promise<Window>
    function getAll(getInfo?: { populate?: boolean }): Promise<Window[]>
    function create(createData?: CreateData): Promise<Window | undefined>
    function update(windowId: number, updateInfo: UpdateInfo): Promise<Window>

    const onFocusChanged: {
      addListener(callback: (windowId: number) => void): void
    }
  }

  namespace action {
    function setBadgeText(details: { text?: string; tabId?: number }): Promise<void>
    function setBadgeBackgroundColor(details: { color: string; tabId?: number }): Promise<void>

    const onClicked: {
      addListener(callback: (tab: tabs.Tab) => void): void
    }
  }

  namespace sidePanel {
    function open(options: { windowId?: number; tabId?: number }): Promise<void>
    function setPanelBehavior(behavior: { openPanelOnActionClick?: boolean }): Promise<void>
  }

  namespace notifications {
    interface NotificationOptions {
      type: 'basic' | 'image' | 'list' | 'progress'
      iconUrl: string
      title: string
      message: string
      priority?: number
    }

    function create(notificationId: string, options: NotificationOptions): Promise<string>
    function clear(notificationId: string): Promise<boolean>

    const onClicked: {
      addListener(callback: (notificationId: string) => void): void
    }
  }

  namespace contextMenus {
    interface CreateProperties {
      id?: string
      parentId?: string | number
      title?: string
      contexts?: string[]
    }

    interface OnClickData {
      menuItemId: string | number
      selectionText?: string
      linkUrl?: string
      pageUrl?: string
    }

    function create(createProperties: CreateProperties, callback?: () => void): string | number
    function removeAll(): Promise<void>

    const onClicked: {
      addListener(callback: (info: OnClickData, tab?: tabs.Tab) => void): void
    }
  }

  namespace scripting {
    interface InjectionTarget {
      tabId: number
      allFrames?: boolean
      frameIds?: number[]
    }

    interface ScriptInjection<Args extends unknown[] = unknown[], Result = unknown> {
      target: InjectionTarget
      files?: string[]
      func?: (...args: Args) => Result
      args?: Args
      world?: 'ISOLATED' | 'MAIN'
    }

    function executeScript<Args extends unknown[] = unknown[], Result = unknown>(
      injection: ScriptInjection<Args, Result>,
    ): Promise<Array<{ frameId: number; result?: Result }>>
  }

  namespace offscreen {
    const enum Reason {
      DOM_PARSER = 'DOM_PARSER',
      BLOBS = 'BLOBS',
      CLIPBOARD = 'CLIPBOARD',
    }

    interface CreateParameters {
      url: string
      reasons: Reason[]
      justification: string
    }

    function createDocument(parameters: CreateParameters): Promise<void>
    const hasDocument: (() => Promise<boolean>) | undefined
    function closeDocument(): Promise<void>
  }
}

declare module '*.css' {}
