import { Loader, Select } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import type { AstrorderPluginContext } from '@astrorder/sdk'
import { type ReactNode, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { useInRouterContext, useLocation, useSearchParams } from 'react-router-dom'
import type { ImBridgeApi } from './api'
import {
  ChevronRightIcon,
  DingTalkIcon,
  EyeIcon,
  EyeOffIcon,
  InfoCircleIcon,
  QrCodeIcon,
  RefreshIcon,
  SendIcon,
  TelegramIcon,
  WeChatIcon,
} from './icons'
import type {
  BotOption,
  BridgeSettings,
  ChannelId,
  ChannelRuntimeStatus,
  OverviewResponse,
  QRLoginSession,
  SendResponse,
  SessionOption,
} from './types'

interface ImBridgePageProps {
  ctx: AstrorderPluginContext
  api: ImBridgeApi
  embedded?: boolean
}

type WorkbenchTab = 'channels' | 'routing' | 'activity'

interface PillMeta {
  tone: 'online' | 'warn' | 'error' | 'muted'
  label: string
}

function statusPillMeta(state?: ChannelRuntimeStatus['state']): PillMeta {
  switch (state) {
    case 'connected':
      return { tone: 'online', label: '在线' }
    case 'connecting':
      return { tone: 'warn', label: '连接中' }
    case 'auth_expired':
      return { tone: 'error', label: '登录过期' }
    case 'error':
      return { tone: 'error', label: '异常' }
    case 'unconfigured':
      return { tone: 'muted', label: '待配置' }
    default:
      return { tone: 'muted', label: '未启用' }
  }
}

function channelName(ch: string): string {
  if (ch === 'wechat') return '微信'
  if (ch === 'dingtalk') return '钉钉'
  if (ch === 'telegram') return 'Telegram'
  return ch
}

function channelTagClass(ch: string): string {
  if (ch === 'wechat') return 'imb-channel-tag imb-channel-tag--wechat'
  if (ch === 'dingtalk') return 'imb-channel-tag imb-channel-tag--dingtalk'
  if (ch === 'telegram') return 'imb-channel-tag imb-channel-tag--telegram'
  return 'imb-channel-tag'
}

function formatTime(iso?: string): string {
  if (!iso) return ''
  try {
    return new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
  } catch {
    return iso
  }
}

function shortenId(raw?: string, max = 26): string {
  if (!raw) return ''
  if (raw.length <= max) return raw
  const head = Math.max(8, Math.floor((max - 3) * 0.52))
  const tail = Math.max(6, max - 3 - head)
  return `${raw.slice(0, head)}...${raw.slice(-tail)}`
}

function fileToBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
    reader.onerror = () => reject(new Error('读取文件失败'))
    reader.readAsDataURL(file)
  })
}

function StatusPill({ state, compact = false }: { state?: ChannelRuntimeStatus['state']; compact?: boolean }) {
  const meta = statusPillMeta(state)
  const pillClass =
    meta.tone === 'online'
      ? 'imb-pill imb-pill--online'
      : meta.tone === 'warn'
        ? 'imb-pill imb-pill--warn'
        : meta.tone === 'error'
          ? 'imb-pill imb-pill--error'
          : 'imb-pill'
  const showDot = meta.tone !== 'muted' || !compact
  const dotClass =
    meta.tone === 'online'
      ? 'imb-dot imb-dot--online'
      : meta.tone === 'warn'
        ? 'imb-dot imb-dot--warn'
        : meta.tone === 'error'
          ? 'imb-dot imb-dot--error'
          : 'imb-dot'
  return (
    <span className={pillClass}>
      {showDot && <span className={dotClass} aria-hidden="true" />}
      <span>{meta.label}</span>
    </span>
  )
}

function BraunSwitch({
  id,
  checked,
  disabled = false,
  describedBy,
  ariaLabel,
  onChange,
}: {
  id: string
  checked: boolean
  disabled?: boolean
  describedBy?: string
  ariaLabel?: string
  onChange: (next: boolean) => void
}) {
  return (
    <input
      id={id}
      type="checkbox"
      role="switch"
      {...({ switch: '' } as Record<string, string>)}
      checked={checked}
      disabled={disabled}
      aria-describedby={describedBy}
      aria-label={ariaLabel}
      className="imb-switch"
      onChange={(e) => onChange(e.target.checked)}
    />
  )
}

function SecretInput({
  id,
  value,
  placeholder,
  onChange,
}: {
  id: string
  value: string
  placeholder: string
  onChange: (next: string) => void
}) {
  const [visible, setVisible] = useState(false)
  return (
    <div className="imb-input-wrap">
      <input
        id={id}
        type={visible ? 'text' : 'password'}
        className="imb-input imb-input--mono imb-input--with-action"
        placeholder={placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoComplete="off"
      />
      <button
        type="button"
        className="imb-input-eye"
        aria-label={visible ? '隐藏密钥' : '显示密钥'}
        onClick={() => setVisible((v) => !v)}
      >
        {visible ? <EyeOffIcon size={14} /> : <EyeIcon size={14} />}
      </button>
    </div>
  )
}

const QUICK_COMMANDS = [
  { cmd: '/new', desc: '在当前 Bot 下开启新会话' },
  { cmd: '/bots', desc: '列出可用 Bot 并锁定编号' },
  { cmd: '/bind 1', desc: '绑定聊天到指定 Bot' },
  { cmd: '/status', desc: '查看当前 Bot 与活跃会话' },
  { cmd: '/sessions', desc: '查看并切换历史会话' },
  { cmd: '/get ', desc: '取回图片或工作区文件' },
]

interface ImBridgeRouteQuery {
  enabled: boolean
  searchParams: URLSearchParams
  patchParams: (patch: Record<string, string | null | undefined>) => void
}

const IM_DISABLED_QUERY: ImBridgeRouteQuery = {
  enabled: false,
  searchParams: new URLSearchParams(),
  patchParams: () => {},
}

function ImBridgeRouterBoundPage(props: ImBridgePageProps) {
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const enabled =
    !props.embedded &&
    (location.pathname === '/im-bridge' ||
      location.pathname.startsWith('/im-bridge/') ||
      location.pathname === '/mobile/im-bridge' ||
      location.pathname.startsWith('/mobile/im-bridge/'))

  const patchParams = useCallback(
    (patch: Record<string, string | null | undefined>) => {
      if (!enabled) return
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          let changed = false
          for (const [k, v] of Object.entries(patch)) {
            const clean = v == null ? '' : v.trim()
            const cur = next.get(k)
            if (!clean) {
              if (cur !== null) {
                next.delete(k)
                changed = true
              }
            } else if (cur !== clean) {
              next.set(k, clean)
              changed = true
            }
          }
          return changed ? next : prev
        },
        { replace: true },
      )
    },
    [enabled, setSearchParams],
  )

  const routeQuery = useMemo<ImBridgeRouteQuery>(
    () => ({ enabled, searchParams: enabled ? searchParams : IM_DISABLED_QUERY.searchParams, patchParams }),
    [enabled, patchParams, searchParams],
  )
  return <ImBridgePageContent {...props} routeQuery={routeQuery} />
}

export function ImBridgePage(props: ImBridgePageProps) {
  const inRouter = useInRouterContext()
  if (!inRouter || props.embedded) {
    return <ImBridgePageContent {...props} routeQuery={IM_DISABLED_QUERY} />
  }
  return <ImBridgeRouterBoundPage {...props} />
}

function ImBridgePageContent({
  api,
  embedded = false,
  routeQuery,
}: ImBridgePageProps & { routeQuery: ImBridgeRouteQuery }) {
  const uid = useId()
  const [overview, setOverview] = useState<OverviewResponse | null>(null)
  const [bots, setBots] = useState<BotOption[]>([])
  const [sessions, setSessions] = useState<SessionOption[]>([])
  const [loading, setLoading] = useState(true)
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [errorText, setErrorText] = useState<string | null>(null)

  // View navigation state
  const urlTabParam = routeQuery.searchParams.get('tab')
  const urlChannelParam = routeQuery.searchParams.get('channel')
  const [activeTab, setActiveTabState] = useState<WorkbenchTab>(
    urlTabParam === 'routing' || urlTabParam === 'activity' ? urlTabParam : 'channels',
  )
  const [selectedChannel, setSelectedChannel] = useState<ChannelId>(
    urlChannelParam === 'dingtalk' || urlChannelParam === 'telegram' ? urlChannelParam : 'wechat',
  )
  const userSelectedChannelRef = useRef(
    urlChannelParam === 'wechat' || urlChannelParam === 'dingtalk' || urlChannelParam === 'telegram',
  )
  const setActiveTab = useCallback(
    (next: WorkbenchTab) => {
      setActiveTabState(next)
      routeQuery.patchParams({ tab: next === 'channels' ? null : next })
    },
    [routeQuery],
  )

  // WeChat form
  const [wxEnabled, setWxEnabled] = useState(false)
  const [wxMuteNotifications, setWxMuteNotifications] = useState(false)
  const [wxBaseURL, setWxBaseURL] = useState('https://ilinkai.weixin.qq.com')
  const [wxCDNBaseURL, setWxCDNBaseURL] = useState('https://novac2c.cdn.weixin.qq.com/c2c')
  const [wxDefaultUser, setWxDefaultUser] = useState('')
  const [wxAllowed, setWxAllowed] = useState('')
  const [wxAutoFlush, setWxAutoFlush] = useState(true)
  const [wxShowAdvanced, setWxShowAdvanced] = useState(false)
  const [qrSession, setQrSession] = useState<QRLoginSession | null>(null)

  // DingTalk form
  const [dtEnabled, setDtEnabled] = useState(false)
  const [dtMuteNotifications, setDtMuteNotifications] = useState(false)
  const [dtClientID, setDtClientID] = useState('')
  const [dtClientSecret, setDtClientSecret] = useState('')
  const [dtRobotCode, setDtRobotCode] = useState('')
  const [dtDefaultTarget, setDtDefaultTarget] = useState('')
  const [dtAllowed, setDtAllowed] = useState('')
  const [dtShowAdvanced, setDtShowAdvanced] = useState(false)

  // Telegram form
  const [tgEnabled, setTgEnabled] = useState(false)
  const [tgMuteNotifications, setTgMuteNotifications] = useState(false)
  const [tgBotToken, setTgBotToken] = useState('')
  const [tgProxyURL, setTgProxyURL] = useState('')
  const [tgAPIBase, setTgAPIBase] = useState('https://api.telegram.org')
  const [tgDefaultChatID, setTgDefaultChatID] = useState('')
  const [tgAllowed, setTgAllowed] = useState('')
  const [tgShowAdvanced, setTgShowAdvanced] = useState(false)

  // Routing & Alert settings
  const [defaultPushChannel, setDefaultPushChannel] = useState('')
  const [defaultBotId, setDefaultBotId] = useState('')
  const [defaultSessionKey, setDefaultSessionKey] = useState('')
  const [showLegacyDefaultSession, setShowLegacyDefaultSession] = useState(false)
  const [autoForwardImages, setAutoForwardImages] = useState(true)
  const [notificationsEnabled, setNotificationsEnabled] = useState(true)
  const [forwardApprovals, setForwardApprovals] = useState(true)
  const [forwardCompletions, setForwardCompletions] = useState(false)
  const [forwardFailures, setForwardFailures] = useState(true)
  const [quickNotifyStatus, setQuickNotifyStatus] = useState('')

  // Quick Push Lab
  const [pushMode, setPushMode] = useState<'image' | 'file' | 'text' | 'qr'>('image')
  const [pushChannel, setPushChannel] = useState<string>('')
  const [pushTarget, setPushTarget] = useState<string>('')
  const [pushText, setPushText] = useState('')
  const [pushQRContent, setPushQRContent] = useState('')
  const [pushCaption, setPushCaption] = useState('')
  const [pushImageDataURL, setPushImageDataURL] = useState('')
  const [pushImageName, setPushImageName] = useState('')
  const [lastPushResult, setLastPushResult] = useState<SendResponse | null>(null)
  const fileInputRef = useRef<HTMLInputElement | null>(null)

  // New binding form
  const [bindChannel, setBindChannel] = useState<string>('wechat')
  const [bindTarget, setBindTarget] = useState('')
  const [bindMode, setBindMode] = useState<'bot' | 'session'>('bot')
  const [bindBotId, setBindBotId] = useState('')
  const [bindSessionKey, setBindSessionKey] = useState('')

  const hydrateForms = useCallback((ov: OverviewResponse) => {
    setOverview(ov)
    setWxEnabled(ov.config.wechat.enabled)
    setWxMuteNotifications(Boolean(ov.config.wechat.mute_notifications))
    setWxBaseURL(ov.config.wechat.base_url || 'https://ilinkai.weixin.qq.com')
    setWxCDNBaseURL(ov.config.wechat.cdn_base_url || 'https://novac2c.cdn.weixin.qq.com/c2c')
    setWxDefaultUser(ov.config.wechat.default_user_id || '')
    setWxAllowed((ov.config.wechat.allowed_users || []).join(', '))
    setWxAutoFlush(ov.config.wechat.auto_flush_queued !== false)
    if (ov.qr_login && ov.qr_login.status !== 'idle') {
      setQrSession(ov.qr_login)
    }

    setDtEnabled(ov.config.dingtalk.enabled)
    setDtMuteNotifications(Boolean(ov.config.dingtalk.mute_notifications))
    setDtClientID(ov.config.dingtalk.client_id || '')
    setDtRobotCode(ov.config.dingtalk.robot_code || '')
    setDtDefaultTarget(ov.config.dingtalk.default_target || '')
    setDtAllowed((ov.config.dingtalk.allowed_senders || []).join(', '))

    setTgEnabled(ov.config.telegram.enabled)
    setTgMuteNotifications(Boolean(ov.config.telegram.mute_notifications))
    setTgProxyURL(ov.config.telegram.proxy_url || '')
    setTgAPIBase(ov.config.telegram.api_base_url || 'https://api.telegram.org')
    setTgDefaultChatID(ov.config.telegram.default_chat_id || '')
    setTgAllowed((ov.config.telegram.allowed_chat_ids || []).join(', '))

    setDefaultPushChannel(ov.config.settings.default_push_channel || '')
    setDefaultBotId(ov.config.settings.default_bot_id || '')
    setDefaultSessionKey(ov.config.settings.default_session_key || '')
    if (ov.config.settings.default_session_key && !ov.config.settings.default_bot_id) {
      setShowLegacyDefaultSession(true)
    }
    setAutoForwardImages(ov.config.settings.auto_forward_images !== false)
    setNotificationsEnabled(ov.config.settings.notifications?.enabled !== false)
    setForwardApprovals(Boolean(ov.config.settings.notifications?.forward_approvals))
    setForwardCompletions(Boolean(ov.config.settings.notifications?.forward_completions))
    setForwardFailures(Boolean(ov.config.settings.notifications?.forward_failures))

    if (!userSelectedChannelRef.current) {
      const online = ov.channels.find((c) => c.state === 'connected')
      if (online) {
        setSelectedChannel(online.channel)
      }
    }
  }, [])

  const reload = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true)
      setErrorText(null)
      try {
        const [ov, botList, sess] = await Promise.all([
          api.getOverview(),
          api.listBots().catch(() => []),
          api.listSessions().catch(() => []),
        ])
        hydrateForms(ov)
        setBots(botList)
        setSessions(sess)
      } catch (err) {
        setErrorText(err instanceof Error ? err.message : String(err))
      } finally {
        if (!silent) setLoading(false)
      }
    },
    [api, hydrateForms],
  )

  useEffect(() => {
    void reload(false)
  }, [reload])

  // Poll QR login status while waiting / scanned.
  useEffect(() => {
    if (!qrSession || (qrSession.status !== 'wait' && qrSession.status !== 'scaned')) {
      return
    }
    const timer = window.setInterval(async () => {
      try {
        const next = await api.getWeChatQRStatus()
        setQrSession(next)
        if (next.status === 'confirmed') {
          notifications.show({
            color: 'teal',
            title: '微信 iLink Bot 已连接',
            message: next.message || '请在微信内向机器人发一条任意消息以激活主动推送上下文。',
          })
          void reload(true)
        } else if (next.status === 'expired' || next.status === 'error') {
          void reload(true)
        }
      } catch {
        // Ignore transient poll glitches.
      }
    }, 1500)
    return () => window.clearInterval(timer)
  }, [api, qrSession, reload])

  const channelMap = useMemo(() => {
    const map: Record<string, ChannelRuntimeStatus> = {}
    for (const ch of overview?.channels || []) {
      map[ch.channel] = ch
    }
    return map
  }, [overview])

  const connectedCount = useMemo(
    () => (overview?.channels || []).filter((c) => c.state === 'connected').length,
    [overview],
  )

  const botSelectData = useMemo(
    () =>
      bots.map((b) => {
        const wsName = (b.workspace || '').replace(/\\/g, '/').replace(/\/+$/, '').split('/').pop()
        return {
          value: b.id,
          label: wsName ? `${b.name} (${wsName})` : b.name,
        }
      }),
    [bots],
  )

  const sessionSelectData = useMemo(
    () =>
      sessions.map((s) => ({
        value: s.key,
        label: `${s.title} (${s.agent_id})`,
      })),
    [sessions],
  )

  const runAction = async (key: string, fn: () => Promise<void>) => {
    setBusyKey(key)
    setErrorText(null)
    try {
      await fn()
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err)
      setErrorText(msg)
      notifications.show({ color: 'red', title: '操作失败', message: msg })
    } finally {
      setBusyKey(null)
    }
  }

  const handleSelectChannel = (ch: ChannelId) => {
    userSelectedChannelRef.current = true
    setSelectedChannel(ch)
    routeQuery.patchParams({ channel: ch })
  }

  const handleStartWeChatQR = () =>
    runAction('wx-qr', async () => {
      const sess = await api.startWeChatQR(wxBaseURL)
      setQrSession(sess)
    })

  const notifyBindingsChanged = () => {
    if (typeof window !== 'undefined') {
      window.dispatchEvent(new Event('astrorder:im-bindings-changed'))
    }
  }

  const handleSaveWeChat = () =>
    runAction('wx-save', async () => {
      const ov = await api.updateWeChat({
        enabled: wxEnabled,
        base_url: wxBaseURL,
        cdn_base_url: wxCDNBaseURL,
        default_user_id: wxDefaultUser,
        allowed_users: wxAllowed.split(',').map((s) => s.trim()).filter(Boolean),
        auto_flush_queued: wxAutoFlush,
        mute_notifications: wxMuteNotifications,
      })
      hydrateForms(ov)
      notifyBindingsChanged()
      notifications.show({ color: 'teal', title: '微信配置已保存', message: '通道状态与通知设置已更新' })
    })

  const handleDisconnectWeChat = () =>
    runAction('wx-disconnect', async () => {
      const ov = await api.disconnectWeChat()
      setQrSession(null)
      hydrateForms(ov)
      notifyBindingsChanged()
      notifications.show({ color: 'gray', title: '已断开微信 iLink Bot', message: '凭据已清除' })
    })

  const handleSaveDingTalk = () =>
    runAction('dt-save', async () => {
      const ov = await api.updateDingTalk({
        enabled: dtEnabled,
        client_id: dtClientID,
        client_secret: dtClientSecret || undefined,
        robot_code: dtRobotCode,
        default_target: dtDefaultTarget,
        allowed_senders: dtAllowed.split(',').map((s) => s.trim()).filter(Boolean),
        mute_notifications: dtMuteNotifications,
      })
      setDtClientSecret('')
      hydrateForms(ov)
      notifyBindingsChanged()
      notifications.show({ color: 'teal', title: '钉钉配置已保存', message: 'Stream 长连接与通知设置已更新' })
    })

  const handleTestDingTalk = () =>
    runAction('dt-test', async () => {
      const res = await api.testDingTalk()
      notifications.show({ color: 'teal', title: '钉钉连接校验通过', message: res.message || res.endpoint || 'OK' })
    })

  const handleSaveTelegram = () =>
    runAction('tg-save', async () => {
      const ov = await api.updateTelegram({
        enabled: tgEnabled,
        bot_token: tgBotToken || undefined,
        proxy_url: tgProxyURL,
        api_base_url: tgAPIBase,
        default_chat_id: tgDefaultChatID,
        allowed_chat_ids: tgAllowed.split(',').map((s) => s.trim()).filter(Boolean),
        mute_notifications: tgMuteNotifications,
      })
      setTgBotToken('')
      hydrateForms(ov)
      notifyBindingsChanged()
      notifications.show({ color: 'teal', title: 'Telegram 配置已保存', message: 'Long Polling 与通知设置已更新' })
    })

  const handleTestTelegram = () =>
    runAction('tg-test', async () => {
      const res = await api.testTelegram()
      notifications.show({ color: 'teal', title: 'Telegram 验证通过', message: res.message || 'OK' })
      void reload(true)
    })

  const handleSaveSettings = () =>
    runAction('settings-save', async () => {
      const next: BridgeSettings = {
        default_push_channel: defaultPushChannel,
        default_bot_id: defaultBotId,
        default_session_key: defaultSessionKey,
        auto_forward_images: autoForwardImages,
        notifications: {
          enabled: notificationsEnabled,
          forward_approvals: forwardApprovals,
          forward_completions: forwardCompletions,
          forward_failures: forwardFailures,
        },
      }
      await api.updateSettings(next)
      await reload(true)
      notifyBindingsChanged()
      notifications.show({ color: 'teal', title: '路由与通知策略已保存', message: '配置已立即生效' })
    })

  const handleToggleGlobalNotifications = (nextEnabled: boolean) =>
    runAction('settings-quick', async () => {
      const base = overview?.config.settings
      const next: BridgeSettings = {
        default_push_channel: base?.default_push_channel ?? defaultPushChannel,
        default_bot_id: base?.default_bot_id ?? defaultBotId,
        default_session_key: base?.default_session_key ?? defaultSessionKey,
        auto_forward_images: base?.auto_forward_images ?? autoForwardImages,
        notifications: {
          enabled: nextEnabled,
          forward_approvals: base?.notifications?.forward_approvals ?? forwardApprovals,
          forward_completions: base?.notifications?.forward_completions ?? forwardCompletions,
          forward_failures: base?.notifications?.forward_failures ?? forwardFailures,
        },
      }
      setNotificationsEnabled(nextEnabled)
      await api.updateSettings(next)
      await reload(true)
      const msg = nextEnabled ? '已开启全局主动通知' : '已关闭全局主动通知，双向对话与手动发图不受影响'
      setQuickNotifyStatus(msg)
      notifications.show({
        color: nextEnabled ? 'teal' : 'gray',
        title: nextEnabled ? '全局主动通知已开启' : '全局主动通知已关闭',
        message: nextEnabled ? '将按策略转发至未静音的在线通道' : '不再自动转发待审批/完成/异常提醒',
      })
    })

  const handleAddBinding = () =>
    runAction('bind-add', async () => {
      if (!bindTarget.trim()) {
        throw new Error('请填写聊天 / 用户 ID（可从下方已识别目标一键填入）')
      }
      if (bindMode === 'bot') {
        if (!bindBotId) {
          throw new Error('请选择要绑定的目标 Bot（项目）')
        }
        await api.upsertBinding({
          channel: bindChannel,
          target_id: bindTarget.trim(),
          bot_id: bindBotId,
        })
        setBindTarget('')
        await reload(true)
        notifyBindingsChanged()
        notifications.show({
          color: 'teal',
          title: 'Bot 绑定已保存',
          message: '后续消息将自动在该 Bot 下创建会话，可随时发 /new 开启新会话',
        })
        return
      }
      if (!bindSessionKey) {
        throw new Error('请选择要绑定的星序会话')
      }
      await api.upsertBinding({
        channel: bindChannel,
        target_id: bindTarget.trim(),
        session_key: bindSessionKey,
      })
      setBindTarget('')
      await reload(true)
      notifyBindingsChanged()
      notifications.show({ color: 'teal', title: '会话绑定已保存', message: '后续消息将直接路由至该会话' })
    })

  const handleResetBindingSession = (key: string, label: string) =>
    runAction(`bind-reset-${key}`, async () => {
      await api.resetBindingSession(key)
      await reload(true)
      notifyBindingsChanged()
      notifications.show({
        color: 'teal',
        title: '已切换为新会话模式',
        message: `「${label}」下一条消息将自动开启全新会话`,
      })
    })

  const handleDeleteBinding = (key: string) =>
    runAction(`bind-del-${key}`, async () => {
      await api.deleteBinding(key)
      await reload(true)
      notifyBindingsChanged()
    })

  const handlePickImage = async (file: File | null) => {
    if (!file) return
    try {
      const dataUrl = await fileToBase64(file)
      setPushImageDataURL(dataUrl)
      setPushImageName(file.name)
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '读取文件失败',
        message: err instanceof Error ? err.message : String(err),
      })
    }
  }

  const handleQuickPush = () =>
    runAction('quick-push', async () => {
      setLastPushResult(null)
      const res = await api.send({
        channel: pushChannel || undefined,
        target: pushTarget.trim() || undefined,
        kind: pushMode,
        text: pushMode === 'text' ? pushText : undefined,
        content: pushMode === 'qr' && !pushImageDataURL ? pushQRContent : undefined,
        data_base64: pushImageDataURL || undefined,
        file_name:
          pushImageName ||
          (pushMode === 'qr' ? 'qrcode.png' : pushMode === 'file' ? 'attachment.bin' : 'image.png'),
        caption: pushMode !== 'text' ? pushCaption : undefined,
        queue_on_miss: true,
      })
      setLastPushResult(res)
      if (res.ok) {
        notifications.show({ color: 'teal', title: '推送成功', message: '已发送到目标聊天窗口' })
      } else if (res.queued) {
        notifications.show({
          color: 'yellow',
          title: '已加入微信待发队列',
          message: res.hint || '在微信中给机器人发送任意消息后会自动补发。',
        })
      } else {
        const firstErr = res.deliveries.find((d) => d.error)?.error || '发送失败'
        notifications.show({ color: 'red', title: '推送未成功', message: firstErr })
      }
      void reload(true)
    })

  const handleCopyCommand = (cmd: string) => {
    const text = cmd.trim()
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(text).then(() => {
        notifications.show({ color: 'teal', title: '已复制指令', message: text })
      })
    }
  }

  const wxStatus = channelMap.wechat
  const dtStatus = channelMap.dingtalk
  const tgStatus = channelMap.telegram

  const bindings = overview?.bindings || []
  const targets = overview?.targets || []
  const logs = overview?.recent_logs || []

  const wxAdvancedCount = useMemo(() => {
    let n = 0
    if (wxAllowed.trim()) n += 1
    if (wxBaseURL.trim() && wxBaseURL.trim() !== 'https://ilinkai.weixin.qq.com') n += 1
    if (wxCDNBaseURL.trim() && wxCDNBaseURL.trim() !== 'https://novac2c.cdn.weixin.qq.com/c2c') n += 1
    return n
  }, [wxAllowed, wxBaseURL, wxCDNBaseURL])

  const dtAdvancedCount = useMemo(() => {
    let n = 0
    if (dtRobotCode.trim()) n += 1
    if (dtAllowed.trim()) n += 1
    return n
  }, [dtRobotCode, dtAllowed])

  const tgAdvancedCount = useMemo(() => {
    let n = 0
    if (tgAPIBase.trim() && tgAPIBase.trim() !== 'https://api.telegram.org') n += 1
    if (tgAllowed.trim()) n += 1
    return n
  }, [tgAPIBase, tgAllowed])

  if (loading && !overview) {
    return (
      <div className={`imb-workbench imb-workbench--loading${embedded ? ' imb-workbench--embedded' : ''}`}>
        <Loader size="sm" />
        <span style={{ fontSize: 13, color: 'var(--imb-graphite)' }}>正在加载消息通道...</span>
      </div>
    )
  }

  const wxMutePersisted = Boolean(overview?.config.wechat.mute_notifications)
  const dtMutePersisted = Boolean(overview?.config.dingtalk.mute_notifications)
  const tgMutePersisted = Boolean(overview?.config.telegram.mute_notifications)
  const globalNotifyPersisted = overview?.config.settings.notifications?.enabled !== false

  const wxNotifyDirty = wxMuteNotifications !== wxMutePersisted
  const dtNotifyDirty = dtMuteNotifications !== dtMutePersisted
  const tgNotifyDirty = tgMuteNotifications !== tgMutePersisted

  const selectorCards: Array<{
    id: ChannelId
    name: string
    sub: string
    foot: string
    status?: ChannelRuntimeStatus
    icon: ReactNode
  }> = [
    {
      id: 'wechat',
      name: '微信 · 官方 iLink Bot',
      sub: wxStatus?.account_label
        ? wxStatus.account_label.replace(/@im\.bot$/i, '')
        : wxStatus?.configured
          ? '已登录'
          : '扫码即连',
      foot:
        wxStatus?.state === 'connected'
          ? wxMutePersisted
            ? '长轮询在线 · 主动通知已关'
            : wxStatus.context_primed
              ? '长轮询在线 · 主动推送已激活'
              : '长轮询在线 · 等待微信首条消息激活'
          : wxStatus?.status_detail || '官方加密发图与双向控制',
      status: wxStatus,
      icon: <WeChatIcon size={16} />,
    },
    {
      id: 'dingtalk',
      name: '钉钉 · Stream 机器人',
      sub: dtClientID.trim() ? shortenId(dtClientID.trim(), 18) : 'Client-ID 待填',
      foot:
        dtStatus?.state === 'connected'
          ? dtMutePersisted
            ? 'Stream 在线 · 主动通知已关'
            : dtStatus.status_detail || 'Stream 长连接在线'
          : '免公网 IP · 支持私聊与群聊发图',
      status: dtStatus,
      icon: <DingTalkIcon size={16} />,
    },
    {
      id: 'telegram',
      name: 'Telegram Bot',
      sub: tgStatus?.account_label
        ? tgStatus.account_label
        : tgStatus?.secret_set
          ? 'Token 已保存'
          : 'Token 待填',
      foot:
        tgStatus?.state === 'connected'
          ? tgMutePersisted
            ? 'Long Polling 在线 · 主动通知已关'
            : tgStatus.status_detail || 'Long Polling 在线'
          : 'Long Polling · 支持代理与原图文件',
      status: tgStatus,
      icon: <TelegramIcon size={16} />,
    },
  ]

  return (
    <div className={`imb-workbench${embedded ? ' imb-workbench--embedded' : ''}`}>
      <div className="imb-scroll">
        <div className="imb-container">
          {/* ==================== 1. EDITORIAL MASTHEAD (starts cleanly below Dynamic Island) ==================== */}
          <header className={`imb-masthead${embedded ? ' imb-masthead--embedded' : ''}`}>
            <div className="imb-title-group">
              <div className="imb-title-row">
                {!embedded && <h1 className="imb-title">消息通道</h1>}
                <span className={`imb-pill imb-pill--mono${connectedCount > 0 ? ' imb-pill--online' : ''}`}>
                  <span className={`imb-dot${connectedCount > 0 ? ' imb-dot--online' : ''}`} aria-hidden="true" />
                  <span>{connectedCount} / 3 在线</span>
                </span>
              </div>
              {!embedded && (
                <p className="imb-subtitle">
                  微信官方 iLink Bot · 钉钉 Stream · Telegram 统一消息桥接，支持图片文件一键转发与远程会话控制
                </p>
              )}
            </div>

            <div className="imb-masthead-actions">
              <nav className="imb-tabs" role="tablist" aria-label="消息通道视图切换">
                <button
                  type="button"
                  role="tab"
                  aria-selected={activeTab === 'channels'}
                  className={`imb-tab${activeTab === 'channels' ? ' is-active' : ''}`}
                  onClick={() => setActiveTab('channels')}
                >
                  <span>通道管理</span>
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={activeTab === 'routing'}
                  className={`imb-tab${activeTab === 'routing' ? ' is-active' : ''}`}
                  onClick={() => setActiveTab('routing')}
                >
                  <span>路由与通知</span>
                  {bindings.length > 0 && <span className="imb-tab-count">{bindings.length}</span>}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={activeTab === 'activity'}
                  className={`imb-tab${activeTab === 'activity' ? ' is-active' : ''}`}
                  onClick={() => setActiveTab('activity')}
                >
                  <span>发送与日志</span>
                  {logs.length > 0 && <span className="imb-tab-count">{logs.length}</span>}
                </button>
              </nav>

              <button
                type="button"
                className="imb-btn imb-btn--keycap"
                disabled={loading}
                onClick={() => void reload(false)}
              >
                <RefreshIcon size={13} className={loading ? 'imb-spin' : undefined} />
                <span>刷新</span>
              </button>
            </div>
          </header>

          {errorText && (
            <div className="imb-error-banner" role="alert">
              <span>{errorText}</span>
              <button type="button" className="imb-link-btn" onClick={() => setErrorText(null)}>
                关闭
              </button>
            </div>
          )}

          {/* ==================== TAB 1: CHANNELS MASTER-DETAIL ==================== */}
          {activeTab === 'channels' && (
            <>
              {/* 3-Column Compact Channel Selector Strip */}
              <div className="imb-selector-strip" role="listbox" aria-label="选择消息通道">
                {selectorCards.map((card) => {
                  const isSelected = selectedChannel === card.id
                  const isOnline = card.status?.state === 'connected'
                  return (
                    <button
                      key={card.id}
                      type="button"
                      role="option"
                      aria-selected={isSelected}
                      className={`imb-selector-card${isSelected ? ' is-selected' : ''}`}
                      onClick={() => handleSelectChannel(card.id)}
                    >
                      <div className="imb-selector-top">
                        <div className="imb-selector-brand">
                          <span className={`imb-emblem imb-emblem--${card.id}${isOnline ? ' is-lit' : ''}`}>
                            {card.icon}
                          </span>
                          <div className="imb-selector-meta">
                            <div className="imb-selector-name">{card.name}</div>
                            <div className="imb-selector-sub">{card.sub}</div>
                          </div>
                        </div>
                        <StatusPill state={card.status?.state} compact />
                      </div>
                      <div className="imb-selector-foot">
                        <span className="imb-selector-foot-text">{card.foot}</span>
                        <span className="imb-selector-cta">{isSelected ? '当前查看' : '配置 →'}</span>
                      </div>
                    </button>
                  )
                })}
              </div>

              {/* Main Asymmetric 2-Column Workspace */}
              <div className="imb-main-grid">
                {/* LEFT: Focused Channel Inspector */}
                {selectedChannel === 'wechat' && (
                  <section className="imb-card" aria-label="微信官方 iLink Bot 详情配置">
                    <div className="imb-card-header">
                      <div className="imb-card-header-left">
                        <span className="imb-emblem imb-emblem--lg imb-emblem--wechat is-lit">
                          <WeChatIcon size={18} />
                        </span>
                        <div>
                          <h2 className="imb-card-title">微信 · 官方 iLink Bot</h2>
                          <p className="imb-card-desc">腾讯官方 iLink 协议常驻长轮询 · 原生 AES-128-ECB 加密发图与扫码</p>
                        </div>
                      </div>
                      <StatusPill state={wxStatus?.state} />
                    </div>

                    {/* Recessed Telemetry Well */}
                    <div className="imb-well">
                      <div className="imb-well-info">
                        <div className="imb-well-headline">
                          <span
                            className={`imb-dot${
                              wxStatus?.state === 'connected'
                                ? ' imb-dot--online'
                                : wxStatus?.state === 'error' || wxStatus?.state === 'auth_expired'
                                  ? ' imb-dot--error'
                                  : wxStatus?.state === 'connecting'
                                    ? ' imb-dot--warn'
                                    : ''
                            }`}
                          />
                          <span>{wxStatus?.status_detail || (wxStatus?.configured ? '已配置微信 iLink Bot' : '尚未扫码连接')}</span>
                          {wxStatus?.last_error && (
                            <span style={{ color: 'var(--imb-danger)', fontWeight: 500 }}>· {wxStatus.last_error}</span>
                          )}
                        </div>
                        <div className="imb-well-sub">
                          {wxStatus?.account_label && (
                            <>
                              <span style={{ fontFamily: 'var(--imb-mono)', fontSize: 11.5 }}>Bot ID:</span>
                              <span className="imb-mono-chip">{wxStatus.account_label}</span>
                            </>
                          )}
                          {wxStatus?.configured && (
                            <span className={`imb-pill${wxStatus.context_primed ? ' imb-pill--online' : ' imb-pill--warn'}`}>
                              {wxStatus.context_primed ? '主动推送上下文已激活' : '待激活：请在微信发任意消息'}
                            </span>
                          )}
                          {wxStatus?.configured && wxMutePersisted && (
                            <span className="imb-pill">主动通知已静音</span>
                          )}
                          {(wxStatus?.pending_pushes || 0) > 0 && (
                            <span className="imb-pill imb-pill--warn">待补发 {wxStatus?.pending_pushes} 条</span>
                          )}
                        </div>
                      </div>

                      <div className="imb-well-actions">
                        <button
                          type="button"
                          className="imb-btn imb-btn--primary"
                          disabled={busyKey === 'wx-qr'}
                          onClick={() => void handleStartWeChatQR()}
                        >
                          <QrCodeIcon size={14} />
                          <span>{busyKey === 'wx-qr' ? '获取二维码...' : wxStatus?.configured ? '重新扫码登录' : '微信扫码登录'}</span>
                        </button>
                        {wxStatus?.configured && (
                          <>
                            <button
                              type="button"
                              className="imb-btn imb-btn--keycap"
                              disabled={busyKey === 'wx-reconn'}
                              onClick={() =>
                                void runAction('wx-reconn', async () => {
                                  const ov = await api.reconnectChannel('wechat')
                                  hydrateForms(ov)
                                })
                              }
                            >
                              {busyKey === 'wx-reconn' ? '重连中...' : '重连'}
                            </button>
                            <button
                              type="button"
                              className="imb-btn imb-btn--danger-ghost"
                              disabled={busyKey === 'wx-disconnect'}
                              onClick={() => void handleDisconnectWeChat()}
                            >
                              断开
                            </button>
                          </>
                        )}
                      </div>
                    </div>

                    {/* Active QR Login Studio */}
                    {qrSession && qrSession.qr_image_url && qrSession.status !== 'confirmed' && (
                      <div className="imb-qr-panel">
                        <img src={qrSession.qr_image_url} alt="微信 iLink 登录二维码" className="imb-qr-img" />
                        <div style={{ fontSize: 13, fontWeight: 550, color: 'var(--imb-ink)', textAlign: 'center' }}>
                          {qrSession.message || '请使用微信扫描二维码确认登录'}
                        </div>
                        {qrSession.error && (
                          <div style={{ fontSize: 12, color: 'var(--imb-danger)', textAlign: 'center' }}>
                            {qrSession.error}
                          </div>
                        )}
                      </div>
                    )}

                    {/* Structured Settings List */}
                    <div className="imb-settings-list">
                      <div className="imb-setting-row">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-wx-en`} className="imb-setting-label">
                            启用微信通道
                          </label>
                          <span id={`${uid}-wx-en-hint`} className="imb-setting-hint">
                            保持官方 iLink Bot 长轮询常驻连接，接收微信消息与指令
                          </span>
                        </div>
                        <BraunSwitch
                          id={`${uid}-wx-en`}
                          checked={wxEnabled}
                          describedBy={`${uid}-wx-en-hint`}
                          onChange={setWxEnabled}
                        />
                      </div>

                      <div className="imb-setting-row">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-wx-notify`} className="imb-setting-label">
                            接收全局主动通知
                          </label>
                          <span id={`${uid}-wx-notify-hint`} className="imb-setting-hint">
                            关闭后仅用于双向对话与手动发图/发文件，不接收星序全局提醒（推荐关闭，避免消耗微信 iLink 推送额度）
                          </span>
                        </div>
                        <BraunSwitch
                          id={`${uid}-wx-notify`}
                          checked={!wxMuteNotifications}
                          describedBy={`${uid}-wx-notify-hint`}
                          onChange={(allow) => setWxMuteNotifications(!allow)}
                        />
                      </div>

                      <div className="imb-setting-row">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-wx-flush`} className="imb-setting-label">
                            上下文未激活时暂存推送
                          </label>
                          <span id={`${uid}-wx-flush-hint`} className="imb-setting-hint">
                            暂存待发图片与二维码，收到微信任意消息后自动补发
                          </span>
                        </div>
                        <BraunSwitch
                          id={`${uid}-wx-flush`}
                          checked={wxAutoFlush}
                          describedBy={`${uid}-wx-flush-hint`}
                          onChange={setWxAutoFlush}
                        />
                      </div>

                      <div className="imb-setting-row imb-setting-row--field">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-wx-user`} className="imb-setting-label">
                            默认接收微信用户 ID
                          </label>
                          <span className="imb-setting-hint">扫码或发消息后自动记录，用于默认图片转发与通知投递</span>
                        </div>
                        <div className="imb-setting-control">
                          <input
                            id={`${uid}-wx-user`}
                            type="text"
                            className="imb-input imb-input--mono"
                            placeholder="如 xxx@im.wechat（发消息后自动识别）"
                            value={wxDefaultUser}
                            onChange={(e) => setWxDefaultUser(e.target.value)}
                          />
                        </div>
                      </div>

                      <div>
                        <button
                          type="button"
                          className="imb-disclosure-btn"
                          aria-expanded={wxShowAdvanced}
                          onClick={() => setWxShowAdvanced((v) => !v)}
                        >
                          <span className="imb-disclosure-left">
                            <ChevronRightIcon size={14} className={`imb-chevron${wxShowAdvanced ? ' is-open' : ''}`} />
                            <span>高级配置（允许用户白名单 / 自定义 iLink 与 CDN 地址）</span>
                          </span>
                          {wxAdvancedCount > 0 && <span className="imb-pill imb-pill--mono">已设 {wxAdvancedCount} 项</span>}
                        </button>
                        {wxShowAdvanced && (
                          <div className="imb-disclosure-body">
                            <div className="imb-field-block">
                              <label htmlFor={`${uid}-wx-allow`} className="imb-field-label">
                                允许用户白名单（逗号分隔，留空不限制）
                              </label>
                              <input
                                id={`${uid}-wx-allow`}
                                type="text"
                                className="imb-input imb-input--mono"
                                placeholder="留空表示允许全部联系用户"
                                value={wxAllowed}
                                onChange={(e) => setWxAllowed(e.target.value)}
                              />
                            </div>
                            <div className="imb-field-block">
                              <label htmlFor={`${uid}-wx-base`} className="imb-field-label">
                                iLink API Base URL
                              </label>
                              <input
                                id={`${uid}-wx-base`}
                                type="text"
                                className="imb-input imb-input--mono"
                                value={wxBaseURL}
                                onChange={(e) => setWxBaseURL(e.target.value)}
                              />
                            </div>
                            <div className="imb-field-block">
                              <label htmlFor={`${uid}-wx-cdn`} className="imb-field-label">
                                WeChat CDN Base URL
                              </label>
                              <input
                                id={`${uid}-wx-cdn`}
                                type="text"
                                className="imb-input imb-input--mono"
                                value={wxCDNBaseURL}
                                onChange={(e) => setWxCDNBaseURL(e.target.value)}
                              />
                            </div>
                          </div>
                        )}
                      </div>
                    </div>

                    <div className="imb-card-footer">
                      <span className="imb-footer-hint">
                        <InfoCircleIcon size={14} />
                        {wxNotifyDirty ? (
                          <span className="imb-dirty-hint">通知设置已修改，请点击「保存微信设置」生效</span>
                        ) : (
                          <span>修改后将自动重新调度长轮询连接</span>
                        )}
                      </span>
                      <div className="imb-footer-actions">
                        <button
                          type="button"
                          className="imb-btn imb-btn--primary"
                          disabled={busyKey === 'wx-save'}
                          onClick={() => void handleSaveWeChat()}
                        >
                          {busyKey === 'wx-save' ? '保存中...' : '保存微信设置'}
                        </button>
                      </div>
                    </div>
                  </section>
                )}

                {selectedChannel === 'dingtalk' && (
                  <section className="imb-card" aria-label="钉钉 Stream 机器人详情配置">
                    <div className="imb-card-header">
                      <div className="imb-card-header-left">
                        <span className="imb-emblem imb-emblem--lg imb-emblem--dingtalk is-lit">
                          <DingTalkIcon size={18} />
                        </span>
                        <div>
                          <h2 className="imb-card-title">钉钉 · Stream 长连接机器人</h2>
                          <p className="imb-card-desc">企业内部应用 Stream WebSocket 长连接 · 免公网 IP 支持私聊/群聊发图</p>
                        </div>
                      </div>
                      <StatusPill state={dtStatus?.state} />
                    </div>

                    <div className="imb-well">
                      <div className="imb-well-info">
                        <div className="imb-well-headline">
                          <span
                            className={`imb-dot${
                              dtStatus?.state === 'connected'
                                ? ' imb-dot--online'
                                : dtStatus?.state === 'error'
                                  ? ' imb-dot--error'
                                  : dtStatus?.state === 'connecting'
                                    ? ' imb-dot--warn'
                                    : ''
                            }`}
                          />
                          <span>{dtStatus?.status_detail || '未配置钉钉应用凭证'}</span>
                          {dtStatus?.last_error && (
                            <span style={{ color: 'var(--imb-danger)', fontWeight: 500 }}>· {dtStatus.last_error}</span>
                          )}
                        </div>
                        <div className="imb-well-sub">
                          {dtStatus?.secret_set ? (
                            <span className="imb-pill imb-pill--mono">AppSecret 已保存 {dtStatus.masked_secret || ''}</span>
                          ) : (
                            <span>请在钉钉开放平台创建企业内部应用并开启「机器人 → Stream 模式」</span>
                          )}
                          {dtStatus?.configured && dtMutePersisted && (
                            <span className="imb-pill">主动通知已静音</span>
                          )}
                        </div>
                      </div>

                      <div className="imb-well-actions">
                        <button
                          type="button"
                          className="imb-btn imb-btn--keycap"
                          disabled={busyKey === 'dt-test'}
                          onClick={() => void handleTestDingTalk()}
                        >
                          {busyKey === 'dt-test' ? '校验中...' : '测试凭证'}
                        </button>
                        {dtStatus?.configured && (
                          <button
                            type="button"
                            className="imb-btn imb-btn--keycap"
                            disabled={busyKey === 'dt-reconn'}
                            onClick={() =>
                              void runAction('dt-reconn', async () => {
                                const ov = await api.reconnectChannel('dingtalk')
                                hydrateForms(ov)
                              })
                            }
                          >
                            {busyKey === 'dt-reconn' ? '重连中...' : '重连'}
                          </button>
                        )}
                      </div>
                    </div>

                    <div className="imb-settings-list">
                      <div className="imb-setting-row">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-dt-en`} className="imb-setting-label">
                            启用钉钉通道
                          </label>
                          <span id={`${uid}-dt-en-hint`} className="imb-setting-hint">
                            开启后自动维持钉钉 Stream WebSocket 长连接
                          </span>
                        </div>
                        <BraunSwitch
                          id={`${uid}-dt-en`}
                          checked={dtEnabled}
                          describedBy={`${uid}-dt-en-hint`}
                          onChange={setDtEnabled}
                        />
                      </div>

                      <div className="imb-setting-row">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-dt-notify`} className="imb-setting-label">
                            接收全局主动通知
                          </label>
                          <span id={`${uid}-dt-notify-hint`} className="imb-setting-hint">
                            关闭后仅用于双向对话与手动发图/发文件，不再推送星序全局的审批/完成/异常提醒
                          </span>
                        </div>
                        <BraunSwitch
                          id={`${uid}-dt-notify`}
                          checked={!dtMuteNotifications}
                          describedBy={`${uid}-dt-notify-hint`}
                          onChange={(allow) => setDtMuteNotifications(!allow)}
                        />
                      </div>

                      <div className="imb-setting-row imb-setting-row--field">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-dt-id`} className="imb-setting-label">
                            Client ID (AppKey)
                          </label>
                          <span className="imb-setting-hint">钉钉企业内部应用凭证中的 Client ID</span>
                        </div>
                        <div className="imb-setting-control">
                          <input
                            id={`${uid}-dt-id`}
                            type="text"
                            className="imb-input imb-input--mono"
                            placeholder="dingxxxxxxxx"
                            value={dtClientID}
                            onChange={(e) => setDtClientID(e.target.value)}
                          />
                        </div>
                      </div>

                      <div className="imb-setting-row imb-setting-row--field">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-dt-sec`} className="imb-setting-label">
                            Client Secret (AppSecret)
                          </label>
                          <span className="imb-setting-hint">
                            {dtStatus?.secret_set
                              ? `已安全保存（${dtStatus.masked_secret || '****'}），留空保持不变`
                              : '填写企业内部应用 AppSecret'}
                          </span>
                        </div>
                        <div className="imb-setting-control">
                          <SecretInput
                            id={`${uid}-dt-sec`}
                            value={dtClientSecret}
                            placeholder={dtStatus?.secret_set ? '留空保持已保存密钥不变' : '填写 AppSecret'}
                            onChange={setDtClientSecret}
                          />
                        </div>
                      </div>

                      <div className="imb-setting-row imb-setting-row--field">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-dt-target`} className="imb-setting-label">
                            默认推送目标
                          </label>
                          <span className="imb-setting-hint">给机器人发消息后自动识别，或手填 user: / group: 前缀</span>
                        </div>
                        <div className="imb-setting-control">
                          <input
                            id={`${uid}-dt-target`}
                            type="text"
                            className="imb-input imb-input--mono"
                            placeholder="user:<staffId> 或 group:<openConversationId>"
                            value={dtDefaultTarget}
                            onChange={(e) => setDtDefaultTarget(e.target.value)}
                          />
                        </div>
                      </div>

                      <div>
                        <button
                          type="button"
                          className="imb-disclosure-btn"
                          aria-expanded={dtShowAdvanced}
                          onClick={() => setDtShowAdvanced((v) => !v)}
                        >
                          <span className="imb-disclosure-left">
                            <ChevronRightIcon size={14} className={`imb-chevron${dtShowAdvanced ? ' is-open' : ''}`} />
                            <span>高级配置（RobotCode / 允许发送者白名单）</span>
                          </span>
                          {dtAdvancedCount > 0 && <span className="imb-pill imb-pill--mono">已设 {dtAdvancedCount} 项</span>}
                        </button>
                        {dtShowAdvanced && (
                          <div className="imb-disclosure-body">
                            <div className="imb-field-block">
                              <label htmlFor={`${uid}-dt-rc`} className="imb-field-label">
                                Robot Code（默认与 Client ID 相同）
                              </label>
                              <input
                                id={`${uid}-dt-rc`}
                                type="text"
                                className="imb-input imb-input--mono"
                                value={dtRobotCode}
                                onChange={(e) => setDtRobotCode(e.target.value)}
                              />
                            </div>
                            <div className="imb-field-block">
                              <label htmlFor={`${uid}-dt-allow`} className="imb-field-label">
                                允许发送者白名单（逗号分隔，留空不限制）
                              </label>
                              <input
                                id={`${uid}-dt-allow`}
                                type="text"
                                className="imb-input imb-input--mono"
                                value={dtAllowed}
                                onChange={(e) => setDtAllowed(e.target.value)}
                              />
                            </div>
                          </div>
                        )}
                      </div>
                    </div>

                    <div className="imb-card-footer">
                      <span className="imb-footer-hint">
                        <InfoCircleIcon size={14} />
                        {dtNotifyDirty ? (
                          <span className="imb-dirty-hint">通知设置已修改，请点击「保存并连接」生效</span>
                        ) : (
                          <span>保存后将自动重新调度钉钉 Stream 长连接</span>
                        )}
                      </span>
                      <div className="imb-footer-actions">
                        <button
                          type="button"
                          className="imb-btn imb-btn--keycap"
                          disabled={busyKey === 'dt-test'}
                          onClick={() => void handleTestDingTalk()}
                        >
                          测试凭证
                        </button>
                        <button
                          type="button"
                          className="imb-btn imb-btn--primary"
                          disabled={busyKey === 'dt-save'}
                          onClick={() => void handleSaveDingTalk()}
                        >
                          {busyKey === 'dt-save' ? '保存中...' : '保存并连接'}
                        </button>
                      </div>
                    </div>
                  </section>
                )}

                {selectedChannel === 'telegram' && (
                  <section className="imb-card" aria-label="Telegram Bot 详情配置">
                    <div className="imb-card-header">
                      <div className="imb-card-header-left">
                        <span className="imb-emblem imb-emblem--lg imb-emblem--telegram is-lit">
                          <TelegramIcon size={18} />
                        </span>
                        <div>
                          <h2 className="imb-card-title">Telegram Bot</h2>
                          <p className="imb-card-desc">Bot API Long Polling 常驻轮询 · 支持 HTTP/SOCKS5 代理、原图与文档</p>
                        </div>
                      </div>
                      <StatusPill state={tgStatus?.state} />
                    </div>

                    <div className="imb-well">
                      <div className="imb-well-info">
                        <div className="imb-well-headline">
                          <span
                            className={`imb-dot${
                              tgStatus?.state === 'connected'
                                ? ' imb-dot--online'
                                : tgStatus?.state === 'error'
                                  ? ' imb-dot--error'
                                  : tgStatus?.state === 'connecting'
                                    ? ' imb-dot--warn'
                                    : ''
                            }`}
                          />
                          <span>{tgStatus?.status_detail || '未配置 Telegram Bot Token'}</span>
                          {tgStatus?.last_error && (
                            <span style={{ color: 'var(--imb-danger)', fontWeight: 500 }}>· {tgStatus.last_error}</span>
                          )}
                        </div>
                        <div className="imb-well-sub">
                          {tgStatus?.account_label && <span className="imb-mono-chip">{tgStatus.account_label}</span>}
                          {tgStatus?.secret_set ? (
                            <span className="imb-pill imb-pill--mono">Token 已保存 {tgStatus.masked_secret || ''}</span>
                          ) : (
                            <span>通过 @BotFather 获取 Token 后填入下方即可连接</span>
                          )}
                          {tgStatus?.configured && tgMutePersisted && (
                            <span className="imb-pill">主动通知已静音</span>
                          )}
                        </div>
                      </div>

                      <div className="imb-well-actions">
                        <button
                          type="button"
                          className="imb-btn imb-btn--keycap"
                          disabled={busyKey === 'tg-test'}
                          onClick={() => void handleTestTelegram()}
                        >
                          {busyKey === 'tg-test' ? '验证中...' : '验证 Bot'}
                        </button>
                        {tgStatus?.configured && (
                          <button
                            type="button"
                            className="imb-btn imb-btn--keycap"
                            disabled={busyKey === 'tg-reconn'}
                            onClick={() =>
                              void runAction('tg-reconn', async () => {
                                const ov = await api.reconnectChannel('telegram')
                                hydrateForms(ov)
                              })
                            }
                          >
                            {busyKey === 'tg-reconn' ? '重连中...' : '重连'}
                          </button>
                        )}
                      </div>
                    </div>

                    <div className="imb-settings-list">
                      <div className="imb-setting-row">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-tg-en`} className="imb-setting-label">
                            启用 Telegram 通道
                          </label>
                          <span id={`${uid}-tg-en-hint`} className="imb-setting-hint">
                            开启后通过 Long Polling 持续接收并回复 Bot 消息
                          </span>
                        </div>
                        <BraunSwitch
                          id={`${uid}-tg-en`}
                          checked={tgEnabled}
                          describedBy={`${uid}-tg-en-hint`}
                          onChange={setTgEnabled}
                        />
                      </div>

                      <div className="imb-setting-row">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-tg-notify`} className="imb-setting-label">
                            接收全局主动通知
                          </label>
                          <span id={`${uid}-tg-notify-hint`} className="imb-setting-hint">
                            关闭后仅用于双向对话与手动发图/发文件，不再推送星序全局的审批/完成/异常提醒
                          </span>
                        </div>
                        <BraunSwitch
                          id={`${uid}-tg-notify`}
                          checked={!tgMuteNotifications}
                          describedBy={`${uid}-tg-notify-hint`}
                          onChange={(allow) => setTgMuteNotifications(!allow)}
                        />
                      </div>

                      <div className="imb-setting-row imb-setting-row--field">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-tg-tok`} className="imb-setting-label">
                            Bot Token
                          </label>
                          <span className="imb-setting-hint">
                            {tgStatus?.secret_set
                              ? `已安全保存（${tgStatus.masked_secret || '****'}），留空保持不变`
                              : '从 @BotFather 获取的 123456:ABC...'}
                          </span>
                        </div>
                        <div className="imb-setting-control">
                          <SecretInput
                            id={`${uid}-tg-tok`}
                            value={tgBotToken}
                            placeholder={tgStatus?.secret_set ? '留空保持已保存 Token 不变' : '123456789:AAH...'}
                            onChange={setTgBotToken}
                          />
                        </div>
                      </div>

                      <div className="imb-setting-row imb-setting-row--field">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-tg-chat`} className="imb-setting-label">
                            默认 Chat ID
                          </label>
                          <span className="imb-setting-hint">给机器人发送 /start 后自动记录，也可手动填写</span>
                        </div>
                        <div className="imb-setting-control">
                          <input
                            id={`${uid}-tg-chat`}
                            type="text"
                            className="imb-input imb-input--mono"
                            placeholder="例如 123456789"
                            value={tgDefaultChatID}
                            onChange={(e) => setTgDefaultChatID(e.target.value)}
                          />
                        </div>
                      </div>

                      <div className="imb-setting-row imb-setting-row--field">
                        <div className="imb-setting-copy">
                          <label htmlFor={`${uid}-tg-proxy`} className="imb-setting-label">
                            代理地址（可选）
                          </label>
                          <span className="imb-setting-hint">支持 HTTP / SOCKS5 代理，如本机 Clash / Surge 端口</span>
                        </div>
                        <div className="imb-setting-control">
                          <input
                            id={`${uid}-tg-proxy`}
                            type="text"
                            className="imb-input imb-input--mono"
                            placeholder="http://127.0.0.1:7890"
                            value={tgProxyURL}
                            onChange={(e) => setTgProxyURL(e.target.value)}
                          />
                        </div>
                      </div>

                      <div>
                        <button
                          type="button"
                          className="imb-disclosure-btn"
                          aria-expanded={tgShowAdvanced}
                          onClick={() => setTgShowAdvanced((v) => !v)}
                        >
                          <span className="imb-disclosure-left">
                            <ChevronRightIcon size={14} className={`imb-chevron${tgShowAdvanced ? ' is-open' : ''}`} />
                            <span>高级配置（自定义反代 API Base URL / Chat ID 白名单）</span>
                          </span>
                          {tgAdvancedCount > 0 && <span className="imb-pill imb-pill--mono">已设 {tgAdvancedCount} 项</span>}
                        </button>
                        {tgShowAdvanced && (
                          <div className="imb-disclosure-body">
                            <div className="imb-field-block">
                              <label htmlFor={`${uid}-tg-base`} className="imb-field-label">
                                API Base URL（可填反代地址）
                              </label>
                              <input
                                id={`${uid}-tg-base`}
                                type="text"
                                className="imb-input imb-input--mono"
                                value={tgAPIBase}
                                onChange={(e) => setTgAPIBase(e.target.value)}
                              />
                            </div>
                            <div className="imb-field-block">
                              <label htmlFor={`${uid}-tg-allow`} className="imb-field-label">
                                允许 Chat ID 白名单（逗号分隔，留空不限制）
                              </label>
                              <input
                                id={`${uid}-tg-allow`}
                                type="text"
                                className="imb-input imb-input--mono"
                                value={tgAllowed}
                                onChange={(e) => setTgAllowed(e.target.value)}
                              />
                            </div>
                          </div>
                        )}
                      </div>
                    </div>

                    <div className="imb-card-footer">
                      <span className="imb-footer-hint">
                        <InfoCircleIcon size={14} />
                        {tgNotifyDirty ? (
                          <span className="imb-dirty-hint">通知设置已修改，请点击「保存并连接」生效</span>
                        ) : (
                          <span>保存后将自动重启 Long Polling 轮询</span>
                        )}
                      </span>
                      <div className="imb-footer-actions">
                        <button
                          type="button"
                          className="imb-btn imb-btn--keycap"
                          disabled={busyKey === 'tg-test'}
                          onClick={() => void handleTestTelegram()}
                        >
                          验证 Bot
                        </button>
                        <button
                          type="button"
                          className="imb-btn imb-btn--primary"
                          disabled={busyKey === 'tg-save'}
                          onClick={() => void handleSaveTelegram()}
                        >
                          {busyKey === 'tg-save' ? '保存中...' : '保存并连接'}
                        </button>
                      </div>
                    </div>
                  </section>
                )}

                {/* RIGHT: Live Context & Quick Reference Stack */}
                <aside className="imb-rail-stack">
                  {/* Card 0: Quick Global Notification Control */}
                  <section className="imb-card imb-card--compact" aria-label="全局主动通知快捷开关">
                    <div className="imb-card-header">
                      <div className="imb-card-header-left">
                        <span
                          className={`imb-accent-bar${globalNotifyPersisted ? ' imb-accent-bar--sage' : ' imb-accent-bar--amber'}`}
                          aria-hidden="true"
                        />
                        <h3 className="imb-card-title imb-card-title--sm">全局主动通知</h3>
                        <span className={`imb-pill${globalNotifyPersisted ? ' imb-pill--online' : ''}`}>
                          {globalNotifyPersisted ? '已开启' : '已关闭'}
                        </span>
                      </div>
                      <button type="button" className="imb-link-btn" onClick={() => setActiveTab('routing')}>
                        详细策略 →
                      </button>
                    </div>

                    <div className="imb-quick-notify-row">
                      <div className="imb-setting-copy">
                        <label htmlFor={`${uid}-quick-global-notify`} className="imb-setting-label">
                          全局推送总开关
                        </label>
                        <span id={`${uid}-quick-global-notify-hint`} className="imb-setting-hint">
                          关闭后不再向任何 IM 通道推送审批 / 完成 / 异常提醒；双向对话与手动发图不受影响
                        </span>
                      </div>
                      <BraunSwitch
                        id={`${uid}-quick-global-notify`}
                        checked={notificationsEnabled}
                        disabled={busyKey === 'settings-quick'}
                        describedBy={`${uid}-quick-global-notify-hint`}
                        onChange={(next) => void handleToggleGlobalNotifications(next)}
                      />
                    </div>

                    <div className="imb-notify-summary">
                      {notificationsEnabled ? (
                        <>
                          <div className="imb-notify-pills">
                            {forwardApprovals && <span className="imb-pill imb-pill--online">等待审批</span>}
                            {forwardCompletions && <span className="imb-pill imb-pill--online">任务完成</span>}
                            {forwardFailures && <span className="imb-pill imb-pill--warn">任务异常</span>}
                            {!forwardApprovals && !forwardCompletions && !forwardFailures && (
                              <span className="imb-pill">未勾选提醒类型</span>
                            )}
                            {wxStatus?.enabled && wxMutePersisted && <span className="imb-pill">微信已静音</span>}
                            {dtStatus?.enabled && dtMutePersisted && <span className="imb-pill">钉钉已静音</span>}
                            {tgStatus?.enabled && tgMutePersisted && <span className="imb-pill">Telegram 已静音</span>}
                          </div>
                          {wxStatus?.state === 'connected' && !wxMutePersisted && (
                            <span>
                              提示：微信 iLink 频繁主动推送易触发额度限制，可一键关闭上方总开关，或在左侧关闭微信「接收全局主动通知」。
                            </span>
                          )}
                        </>
                      ) : (
                        <span>已关闭全部全局主动推送，不会消耗微信 iLink 主动推送额度。</span>
                      )}
                    </div>
                    <div className="imb-sr-only" role="status" aria-live="polite">
                      {quickNotifyStatus}
                    </div>
                  </section>

                  {/* Card A: Active Bot / Session Bindings & Quick Commands */}
                  <section className="imb-card imb-card--compact">
                    <div className="imb-card-header">
                      <div className="imb-card-header-left">
                        <span className="imb-accent-bar" aria-hidden="true" />
                        <h3 className="imb-card-title imb-card-title--sm">当前通道绑定</h3>
                      </div>
                      <button type="button" className="imb-link-btn" onClick={() => setActiveTab('routing')}>
                        管理全部 →
                      </button>
                    </div>

                    {bindings.length === 0 ? (
                      <div className="imb-empty-note">
                        暂无固定绑定。在微信 / 钉钉 / Telegram 中发送 <span className="imb-cli-code">/bots</span> 和{' '}
                        <span className="imb-cli-code">/bind 1</span> 即可绑定 Bot（项目），之后随时发{' '}
                        <span className="imb-cli-code">/new</span> 开启新会话。
                      </div>
                    ) : (
                      bindings.slice(0, 3).map((b) => (
                        <div key={b.key} className="imb-binding-tile">
                          <div className="imb-binding-top">
                            <div className="imb-binding-target">
                              <span className={channelTagClass(b.channel)}>{channelName(b.channel)}</span>
                              <span className="imb-binding-id" title={b.target_id}>
                                {shortenId(b.target_id, 24)}
                              </span>
                            </div>
                          </div>
                          {b.bot_id ? (
                            <>
                              <div className="imb-binding-session">
                                <span className="imb-binding-arrow">→</span>
                                <span className="imb-kind-badge imb-kind-badge--bot">Bot</span>
                                <span className="imb-binding-session-name" title={b.bot_workspace || b.bot_name || b.bot_id}>
                                  {b.bot_name || b.bot_slug || b.bot_id}
                                </span>
                              </div>
                              <div className="imb-binding-sub">
                                {b.session_key
                                  ? `活跃会话：${b.session_title || b.session_key}`
                                  : '待新建会话（下条消息自动创建 · 支持 /new）'}
                              </div>
                            </>
                          ) : (
                            <div className="imb-binding-session">
                              <span className="imb-binding-arrow">→</span>
                              <span className="imb-kind-badge">会话</span>
                              <span className="imb-binding-session-name" title={b.session_title || b.session_key}>
                                {b.session_title || b.session_key}
                              </span>
                            </div>
                          )}
                        </div>
                      ))
                    )}

                    <div className="imb-cmd-section">
                      <div className="imb-cmd-header">
                        <span className="imb-cmd-title">IM 快捷指令</span>
                        <span className="imb-cmd-hint">点击复制 · 微信/钉钉/TG</span>
                      </div>
                      <div className="imb-cmd-grid">
                        {QUICK_COMMANDS.map((item) => (
                          <button
                            key={item.cmd}
                            type="button"
                            className="imb-cmd-chip"
                            onClick={() => handleCopyCommand(item.cmd)}
                          >
                            <div className="imb-cmd-code">{item.cmd.trim()}</div>
                            <div className="imb-cmd-desc">{item.desc}</div>
                          </button>
                        ))}
                      </div>
                    </div>
                  </section>

                  {/* Card B: Recent Activity Stream */}
                  <section className="imb-card imb-card--compact">
                    <div className="imb-card-header">
                      <div className="imb-card-header-left">
                        <span className="imb-accent-bar imb-accent-bar--sage" aria-hidden="true" />
                        <h3 className="imb-card-title imb-card-title--sm">最近收发动态</h3>
                      </div>
                      <button type="button" className="imb-link-btn" onClick={() => setActiveTab('activity')}>
                        全部记录 →
                      </button>
                    </div>

                    {logs.length === 0 ? (
                      <div className="imb-empty-note">暂无收发记录。发送消息、图片或测试推送后会实时展示于此。</div>
                    ) : (
                      <div className="imb-timeline">
                        {logs.slice(0, 4).map((log) => (
                          <div key={log.id} className="imb-activity-row">
                            <span
                              className={`imb-dir-badge ${
                                log.direction === 'outbound' ? 'imb-dir-badge--out' : 'imb-dir-badge--in'
                              }`}
                            >
                              {log.direction === 'outbound' ? '发' : '收'}
                            </span>
                            <div className="imb-activity-body">
                              <div className="imb-activity-meta">
                                <span className="imb-activity-channel">
                                  <span
                                    className={`imb-dot ${
                                      log.status === 'ok'
                                        ? 'imb-dot--online'
                                        : log.status === 'queued'
                                          ? 'imb-dot--warn'
                                          : 'imb-dot--error'
                                    }`}
                                  />
                                  <span>
                                    {channelName(log.channel)} · {log.kind}
                                  </span>
                                </span>
                                <span className="imb-activity-time">{formatTime(log.timestamp)}</span>
                              </div>
                              <p className="imb-activity-summary imb-activity-summary--single" title={log.summary}>
                                {log.summary}
                              </p>
                              {log.error && <p className="imb-activity-error">{log.error}</p>}
                            </div>
                          </div>
                        ))}
                      </div>
                    )}
                  </section>
                </aside>
              </div>
            </>
          )}

          {/* ==================== TAB 2: ROUTING & BINDINGS ==================== */}
          {activeTab === 'routing' && (
            <div className="imb-two-col">
              {/* Left: Routing & Proactive Alerts */}
              <section className="imb-card">
                <div className="imb-card-header">
                  <div className="imb-card-header-left">
                    <span className="imb-accent-bar" aria-hidden="true" />
                    <div>
                      <h2 className="imb-card-title">默认路由与主动提醒策略</h2>
                      <p className="imb-card-desc">推荐直接绑定默认 Bot（项目），在 IM 中随时发送 /new 开启独立新会话</p>
                    </div>
                  </div>
                </div>

                <div className="imb-settings-list">
                  <div className="imb-setting-row imb-setting-row--field">
                    <div className="imb-setting-copy">
                      <span className="imb-setting-label">默认推送通道</span>
                      <span className="imb-setting-hint">未指定通道时，主动通知与转发优先走此通道</span>
                    </div>
                    <div className="imb-setting-control">
                      <Select
                        size="xs"
                        value={defaultPushChannel}
                        onChange={(v) => setDefaultPushChannel(v || '')}
                        data={[
                          { value: '', label: '自动选择首个在线通道' },
                          { value: 'wechat', label: '微信（官方 iLink Bot）' },
                          { value: 'dingtalk', label: '钉钉（Stream 机器人）' },
                          { value: 'telegram', label: 'Telegram Bot' },
                          { value: 'all', label: '广播到全部已连接通道' },
                        ]}
                      />
                    </div>
                  </div>

                  <div className="imb-setting-row imb-setting-row--field">
                    <div className="imb-setting-copy">
                      <span className="imb-setting-label">默认接收 Bot（推荐）</span>
                      <span className="imb-setting-hint">
                        未单独绑定聊天窗口时的默认 Bot（项目）；首条消息自动创建新会话，支持随时 /new 开新会话
                      </span>
                    </div>
                    <div className="imb-setting-control">
                      <Select
                        size="xs"
                        placeholder={bots.length > 0 ? '选择默认 Bot（留空由聊天内 /bots 选择）' : '暂无已创建的 Bot'}
                        clearable
                        searchable
                        value={defaultBotId || null}
                        onChange={(v) => {
                          setDefaultBotId(v || '')
                          if (v) setDefaultSessionKey('')
                        }}
                        data={botSelectData}
                      />
                    </div>
                  </div>

                  <div>
                    <button
                      type="button"
                      className="imb-disclosure-btn"
                      aria-expanded={showLegacyDefaultSession}
                      onClick={() => setShowLegacyDefaultSession((v) => !v)}
                    >
                      <span className="imb-disclosure-left">
                        <ChevronRightIcon size={14} className={`imb-chevron${showLegacyDefaultSession ? ' is-open' : ''}`} />
                        <span>兼容模式：兜底固定会话（未选默认 Bot 时生效）</span>
                      </span>
                      {defaultSessionKey && <span className="imb-pill imb-pill--mono">已设</span>}
                    </button>
                    {showLegacyDefaultSession && (
                      <div className="imb-disclosure-body">
                        <div className="imb-field-block">
                          <span className="imb-field-label">默认接收会话（旧模式兜底）</span>
                          <Select
                            size="xs"
                            placeholder="留空即可（推荐改用上方默认 Bot）"
                            clearable
                            searchable
                            value={defaultSessionKey || null}
                            onChange={(v) => setDefaultSessionKey(v || '')}
                            data={sessionSelectData}
                          />
                        </div>
                      </div>
                    )}
                  </div>

                  <div className="imb-setting-row">
                    <div className="imb-setting-copy">
                      <label htmlFor={`${uid}-set-img`} className="imb-setting-label">
                        Agent 回复原图自动转推
                      </label>
                      <span id={`${uid}-set-img-hint`} className="imb-setting-hint">
                        Agent 回复中包含本地图片时自动发送原图到 IM
                      </span>
                    </div>
                    <BraunSwitch
                      id={`${uid}-set-img`}
                      checked={autoForwardImages}
                      describedBy={`${uid}-set-img-hint`}
                      onChange={setAutoForwardImages}
                    />
                  </div>

                  <div className="imb-setting-row">
                    <div className="imb-setting-copy">
                      <label htmlFor={`${uid}-set-global-notify`} className="imb-setting-label">
                        开启全局主动通知
                      </label>
                      <span id={`${uid}-set-global-notify-hint`} className="imb-setting-hint">
                        关闭后停止所有通道的全局主动推送（保留下方分项配置，且不影响双向对话与手动发图）
                      </span>
                    </div>
                    <BraunSwitch
                      id={`${uid}-set-global-notify`}
                      checked={notificationsEnabled}
                      describedBy={`${uid}-set-global-notify-hint`}
                      onChange={setNotificationsEnabled}
                    />
                  </div>

                  <fieldset className={`imb-sub-fieldset${!notificationsEnabled ? ' is-muted' : ''}`}>
                    <legend className="imb-sr-only">全局主动通知事件分项</legend>
                    <div className="imb-setting-row">
                      <div className="imb-setting-copy">
                        <label htmlFor={`${uid}-set-appr`} className="imb-setting-label">
                          全局推送：等待审批提醒
                        </label>
                        <span id={`${uid}-set-appr-hint`} className="imb-setting-hint">
                          任意会话中 Agent 操作等待确认时主动通知（支持 /ok /no 审批）
                        </span>
                      </div>
                      <BraunSwitch
                        id={`${uid}-set-appr`}
                        checked={forwardApprovals}
                        disabled={!notificationsEnabled}
                        describedBy={`${uid}-set-appr-hint`}
                        onChange={setForwardApprovals}
                      />
                    </div>

                    <div className="imb-setting-row">
                      <div className="imb-setting-copy">
                        <label htmlFor={`${uid}-set-done`} className="imb-setting-label">
                          全局推送：任务完成提醒
                        </label>
                        <span id={`${uid}-set-done-hint`} className="imb-setting-hint">
                          任意星序会话任务执行完成时主动推送摘要
                        </span>
                      </div>
                      <BraunSwitch
                        id={`${uid}-set-done`}
                        checked={forwardCompletions}
                        disabled={!notificationsEnabled}
                        describedBy={`${uid}-set-done-hint`}
                        onChange={setForwardCompletions}
                      />
                    </div>

                    <div className="imb-setting-row">
                      <div className="imb-setting-copy">
                        <label htmlFor={`${uid}-set-fail`} className="imb-setting-label">
                          全局推送：任务异常 / 失败提醒
                        </label>
                        <span id={`${uid}-set-fail-hint`} className="imb-setting-hint">
                          任意会话任务执行异常或报错时及时推送提醒
                        </span>
                      </div>
                      <BraunSwitch
                        id={`${uid}-set-fail`}
                        checked={forwardFailures}
                        disabled={!notificationsEnabled}
                        describedBy={`${uid}-set-fail-hint`}
                        onChange={setForwardFailures}
                      />
                    </div>
                  </fieldset>
                </div>

                <div className="imb-card-footer">
                  <span className="imb-footer-hint">
                    <InfoCircleIcon size={14} />
                    <span>保存后策略立即生效</span>
                  </span>
                  <button
                    type="button"
                    className="imb-btn imb-btn--primary"
                    disabled={busyKey === 'settings-save'}
                    onClick={() => void handleSaveSettings()}
                  >
                    {busyKey === 'settings-save' ? '保存中...' : '保存路由与提醒策略'}
                  </button>
                </div>
              </section>

              {/* Right: Chat <-> Bot (Project) Bindings */}
              <section className="imb-card">
                <div className="imb-card-header">
                  <div className="imb-card-header-left">
                    <span className="imb-accent-bar imb-accent-bar--sage" aria-hidden="true" />
                    <div>
                      <h2 className="imb-card-title">IM 聊天 ↔ Bot（项目）绑定</h2>
                      <p className="imb-card-desc">为不同聊天窗口绑定指定 Bot，在通道内随时发 /new 开启全新会话</p>
                    </div>
                  </div>
                  <span className="imb-pill imb-pill--mono">{bindings.length} 条</span>
                </div>

                <div className="imb-bind-form">
                  <div className="imb-bind-form-row">
                    <div className="imb-field-block">
                      <span className="imb-field-label">通道</span>
                      <Select
                        size="xs"
                        value={bindChannel}
                        onChange={(v) => setBindChannel(v || 'wechat')}
                        data={[
                          { value: 'wechat', label: '微信' },
                          { value: 'dingtalk', label: '钉钉' },
                          { value: 'telegram', label: 'Telegram' },
                        ]}
                      />
                    </div>
                    <div className="imb-field-block">
                      <label htmlFor={`${uid}-bind-target`} className="imb-field-label">
                        聊天 / 用户 ID
                      </label>
                      <input
                        id={`${uid}-bind-target`}
                        type="text"
                        className="imb-input imb-input--mono"
                        placeholder="可从下方已识别目标一键填入"
                        value={bindTarget}
                        onChange={(e) => setBindTarget(e.target.value)}
                      />
                    </div>
                  </div>

                  <fieldset className="imb-bind-mode-fieldset">
                    <legend className="imb-field-label">绑定方式</legend>
                    <div className="imb-bind-mode-radios">
                      <label className={`imb-radio-pill${bindMode === 'bot' ? ' is-selected' : ''}`}>
                        <input
                          type="radio"
                          name={`${uid}-bind-mode`}
                          value="bot"
                          checked={bindMode === 'bot'}
                          onChange={() => setBindMode('bot')}
                        />
                        <span>绑定 Bot（推荐 · 支持 /new）</span>
                      </label>
                      <label className={`imb-radio-pill${bindMode === 'session' ? ' is-selected' : ''}`}>
                        <input
                          type="radio"
                          name={`${uid}-bind-mode`}
                          value="session"
                          checked={bindMode === 'session'}
                          onChange={() => setBindMode('session')}
                        />
                        <span>固定单个会话（旧模式）</span>
                      </label>
                    </div>
                  </fieldset>

                  <div className="imb-bind-form-foot">
                    <div className="imb-field-block">
                      <span className="imb-field-label">
                        {bindMode === 'bot' ? '绑定目标 Bot（项目）' : '绑定目标会话'}
                      </span>
                      {bindMode === 'bot' ? (
                        <Select
                          size="xs"
                          placeholder={bots.length > 0 ? '搜索并选择星序 Bot' : '请先在 Bot 页面创建一个 Bot'}
                          searchable
                          value={bindBotId || null}
                          onChange={(v) => setBindBotId(v || '')}
                          data={botSelectData}
                        />
                      ) : (
                        <Select
                          size="xs"
                          placeholder="搜索并选择星序会话"
                          searchable
                          value={bindSessionKey || null}
                          onChange={(v) => setBindSessionKey(v || '')}
                          data={sessionSelectData}
                        />
                      )}
                    </div>
                    <button
                      type="button"
                      className="imb-btn imb-btn--primary"
                      style={{ height: 34 }}
                      disabled={busyKey === 'bind-add'}
                      onClick={() => void handleAddBinding()}
                    >
                      {busyKey === 'bind-add' ? '绑定中...' : '绑定'}
                    </button>
                  </div>
                </div>

                {bindings.length === 0 ? (
                  <div className="imb-empty-note">
                    暂无独立绑定。也可直接在微信 / 钉钉 / Telegram 发送 <span className="imb-cli-code">/bots</span> 和{' '}
                    <span className="imb-cli-code">/bind 1</span> 绑定 Bot，之后随时发 <span className="imb-cli-code">/new</span>{' '}
                    开启新会话。
                  </div>
                ) : (
                  <div style={{ marginTop: 14 }}>
                    {bindings.map((b) => {
                      const botDisplay = b.bot_name || b.bot_slug || b.bot_id || ''
                      return (
                        <div key={b.key} className="imb-binding-tile">
                          <div className="imb-binding-top">
                            <div className="imb-binding-target">
                              <span className={channelTagClass(b.channel)}>{channelName(b.channel)}</span>
                              <span className="imb-binding-id" title={b.target_id}>
                                {b.target_id}
                              </span>
                            </div>
                            <div className="imb-binding-actions">
                              {b.bot_id && b.session_key && (
                                <button
                                  type="button"
                                  className="imb-btn imb-btn--keycap imb-btn--sm"
                                  aria-label={`开启新会话 ${botDisplay} (${b.target_id})`}
                                  disabled={busyKey === `bind-reset-${b.key}`}
                                  onClick={() => void handleResetBindingSession(b.key, botDisplay)}
                                >
                                  开启新会话
                                </button>
                              )}
                              <button
                                type="button"
                                className="imb-btn imb-btn--danger-ghost imb-btn--sm"
                                aria-label={`解绑 ${channelName(b.channel)} ${b.target_id}`}
                                disabled={busyKey === `bind-del-${b.key}`}
                                onClick={() => void handleDeleteBinding(b.key)}
                              >
                                解绑
                              </button>
                            </div>
                          </div>
                          {b.bot_id ? (
                            <>
                              <div className="imb-binding-session">
                                <span className="imb-binding-arrow">→</span>
                                <span className="imb-kind-badge imb-kind-badge--bot">Bot</span>
                                <span className="imb-binding-session-name" title={b.bot_workspace || botDisplay}>
                                  {botDisplay}
                                </span>
                              </div>
                              <div className="imb-binding-sub">
                                {b.session_key
                                  ? `当前活跃会话：${b.session_title || b.session_key}`
                                  : '新会话就绪：下条消息将自动创建干净会话（也支持通道内 /new）'}
                              </div>
                            </>
                          ) : (
                            <div className="imb-binding-session">
                              <span className="imb-binding-arrow">→</span>
                              <span className="imb-kind-badge">会话</span>
                              <span className="imb-binding-session-name">{b.session_title || b.session_key}</span>
                            </div>
                          )}
                        </div>
                      )
                    })}
                  </div>
                )}

                {targets.length > 0 && (
                  <div className="imb-cmd-section">
                    <div className="imb-cmd-header">
                      <span className="imb-cmd-title">已识别的联系目标</span>
                      <span className="imb-cmd-hint">点击自动填入绑定与发送目标</span>
                    </div>
                    <div className="imb-target-chips">
                      {targets.slice(0, 8).map((t) => (
                        <button
                          key={`${t.channel}:${t.target_id}`}
                          type="button"
                          className="imb-target-chip"
                          onClick={() => {
                            setPushChannel(t.channel as ChannelId)
                            setPushTarget(t.target_id)
                            setBindChannel(t.channel)
                            setBindTarget(t.target_id)
                            notifications.show({
                              color: 'teal',
                              title: '已填入目标 ID',
                              message: `${channelName(t.channel)}: ${t.display_name || t.target_id}`,
                            })
                          }}
                        >
                          <span className={channelTagClass(t.channel)}>{channelName(t.channel)}</span>
                          <span>{t.display_name || shortenId(t.target_id, 28)}</span>
                        </button>
                      ))}
                    </div>
                  </div>
                )}
              </section>
            </div>
          )}

          {/* ==================== TAB 3: PUSH TEST LAB & FULL ACTIVITY LOG ==================== */}
          {activeTab === 'activity' && (
            <div className="imb-two-col">
              {/* Left: Quick Send Test Lab */}
              <section className="imb-card">
                <div className="imb-card-header">
                  <div className="imb-card-header-left">
                    <span className="imb-accent-bar" aria-hidden="true" />
                    <div>
                      <h2 className="imb-card-title">快捷发送测试</h2>
                      <p className="imb-card-desc">
                        日常可在 PWA / 桌面端长按图片、打开文件或文件树菜单直发；这里随时测试通道连通性
                      </p>
                    </div>
                  </div>
                  <span className="imb-pill imb-pill--online">通用转发</span>
                </div>

                <div className="imb-mode-track" role="tablist" aria-label="发送类型">
                  {(
                    [
                      { value: 'image', label: '发图片' },
                      { value: 'file', label: '发文件' },
                      { value: 'text', label: '发文字' },
                      { value: 'qr', label: '链接转码' },
                    ] as const
                  ).map((m) => (
                    <button
                      key={m.value}
                      type="button"
                      role="tab"
                      aria-selected={pushMode === m.value}
                      className={`imb-mode-btn${pushMode === m.value ? ' is-active' : ''}`}
                      onClick={() => setPushMode(m.value)}
                    >
                      {m.label}
                    </button>
                  ))}
                </div>

                <div className="imb-form-grid-2">
                  <div className="imb-field-block">
                    <span className="imb-field-label">目标通道</span>
                    <Select
                      size="xs"
                      value={pushChannel}
                      onChange={(v) => setPushChannel(v || '')}
                      data={[
                        { value: '', label: '默认通道' },
                        { value: 'wechat', label: '微信（iLink Bot）' },
                        { value: 'dingtalk', label: '钉钉（Stream）' },
                        { value: 'telegram', label: 'Telegram' },
                        { value: 'all', label: '全部已连通道' },
                      ]}
                    />
                  </div>
                  <div className="imb-field-block">
                    <label htmlFor={`${uid}-push-target`} className="imb-field-label">
                      接收人 / Chat ID（留空用默认）
                    </label>
                    <input
                      id={`${uid}-push-target`}
                      type="text"
                      className="imb-input imb-input--mono"
                      placeholder="留空自动发送给默认目标"
                      value={pushTarget}
                      onChange={(e) => setPushTarget(e.target.value)}
                    />
                  </div>
                </div>

                {pushMode === 'qr' && (
                  <>
                    <div className="imb-field-block" style={{ marginTop: 14 }}>
                      <label htmlFor={`${uid}-push-qr`} className="imb-field-label">
                        二维码内容 / 链接（自动生成 512px 高清 PNG）
                      </label>
                      <input
                        id={`${uid}-push-qr`}
                        type="text"
                        className="imb-input imb-input--mono"
                        placeholder="https://open.weixin.qq.com/... 或任意预览链接"
                        value={pushQRContent}
                        onChange={(e) => {
                          setPushQRContent(e.target.value)
                          if (e.target.value) {
                            setPushImageDataURL('')
                            setPushImageName('')
                          }
                        }}
                      />
                    </div>
                    <div className="imb-dropzone">
                      <div className="imb-dropzone-left">
                        {pushImageDataURL && <img src={pushImageDataURL} alt="预览" className="imb-preview-thumb" />}
                        <div style={{ minWidth: 0 }}>
                          <div style={{ fontSize: 12.5, fontWeight: 550, color: 'var(--imb-ink)' }}>
                            {pushImageName ? `已选二维码图片：${pushImageName}` : '或直接上传现成的二维码图片（PNG / JPG）'}
                          </div>
                          <div style={{ fontSize: 11.5, color: 'var(--imb-graphite)', marginTop: 2 }}>
                            若上传图片则直接推送原图，无需填写上方链接
                          </div>
                        </div>
                      </div>
                      <div style={{ display: 'flex', gap: 6 }}>
                        <button
                          type="button"
                          className="imb-btn imb-btn--keycap imb-btn--sm"
                          onClick={() => fileInputRef.current?.click()}
                        >
                          选择图片
                        </button>
                        {pushImageDataURL && (
                          <button
                            type="button"
                            className="imb-btn imb-btn--danger-ghost imb-btn--sm"
                            onClick={() => {
                              setPushImageDataURL('')
                              setPushImageName('')
                            }}
                          >
                            清除
                          </button>
                        )}
                      </div>
                    </div>
                    <div className="imb-field-block" style={{ marginTop: 12 }}>
                      <label htmlFor={`${uid}-push-cap-qr`} className="imb-field-label">
                        附带说明文字（可选）
                      </label>
                      <input
                        id={`${uid}-push-cap-qr`}
                        type="text"
                        className="imb-input"
                        placeholder="例如：微信小游戏发布预览二维码"
                        value={pushCaption}
                        onChange={(e) => setPushCaption(e.target.value)}
                      />
                    </div>
                  </>
                )}

                {(pushMode === 'image' || pushMode === 'file') && (
                  <>
                    <div className="imb-dropzone">
                      <div className="imb-dropzone-left">
                        {pushMode === 'image' && pushImageDataURL && (
                          <img src={pushImageDataURL} alt="预览" className="imb-preview-thumb" />
                        )}
                        <div style={{ minWidth: 0 }}>
                          <div style={{ fontSize: 12.5, fontWeight: 550, color: 'var(--imb-ink)' }}>
                            {pushImageName
                              ? `已选${pushMode === 'image' ? '图片' : '文件'}：${pushImageName}`
                              : `选择要发送到微信 / 钉钉 / Telegram 的本地${pushMode === 'image' ? '图片' : '文件'}`}
                          </div>
                          <div style={{ fontSize: 11.5, color: 'var(--imb-graphite)', marginTop: 2 }}>
                            微信通道自动执行 AES-128-ECB 加密上传至腾讯 CDN
                          </div>
                        </div>
                      </div>
                      <div style={{ display: 'flex', gap: 6 }}>
                        <button
                          type="button"
                          className="imb-btn imb-btn--keycap imb-btn--sm"
                          onClick={() => fileInputRef.current?.click()}
                        >
                          {pushMode === 'image' ? '选择本地图片' : '选择本地文件'}
                        </button>
                        {pushImageName && (
                          <button
                            type="button"
                            className="imb-btn imb-btn--danger-ghost imb-btn--sm"
                            onClick={() => {
                              setPushImageDataURL('')
                              setPushImageName('')
                            }}
                          >
                            清除
                          </button>
                        )}
                      </div>
                    </div>
                    <div className="imb-field-block" style={{ marginTop: 12 }}>
                      <label htmlFor={`${uid}-push-cap`} className="imb-field-label">
                        附带说明文字（可选）
                      </label>
                      <input
                        id={`${uid}-push-cap`}
                        type="text"
                        className="imb-input"
                        placeholder="例如：这是刚导出的文件 / 截图"
                        value={pushCaption}
                        onChange={(e) => setPushCaption(e.target.value)}
                      />
                    </div>
                  </>
                )}

                {pushMode === 'text' && (
                  <div className="imb-field-block" style={{ marginTop: 14 }}>
                    <label htmlFor={`${uid}-push-text`} className="imb-field-label">
                      消息内容
                    </label>
                    <textarea
                      id={`${uid}-push-text`}
                      rows={4}
                      className="imb-textarea"
                      placeholder="输入要推送给手机的消息文本..."
                      value={pushText}
                      onChange={(e) => setPushText(e.target.value)}
                    />
                  </div>
                )}

                <input
                  ref={fileInputRef}
                  type="file"
                  accept={pushMode === 'file' ? undefined : 'image/*'}
                  style={{ display: 'none' }}
                  onChange={(e) => {
                    void handlePickImage(e.currentTarget.files?.[0] || null)
                    e.currentTarget.value = ''
                  }}
                />

                <div className="imb-card-footer">
                  <span className="imb-footer-hint">
                    <span>Agent 命令：</span>
                    <code className="imb-cli-code">astrorder-agent ext call im-bridge send_image / send_file</code>
                  </span>
                  <button
                    type="button"
                    className="imb-btn imb-btn--primary"
                    disabled={busyKey === 'quick-push'}
                    onClick={() => void handleQuickPush()}
                  >
                    <SendIcon size={13} />
                    <span>{busyKey === 'quick-push' ? '发送中...' : '立即发送'}</span>
                  </button>
                </div>

                {lastPushResult && (
                  <div
                    className={`imb-result-box ${
                      lastPushResult.ok
                        ? 'imb-result-box--ok'
                        : lastPushResult.queued
                          ? 'imb-result-box--warn'
                          : 'imb-result-box--error'
                    }`}
                  >
                    <div style={{ fontWeight: 600 }}>
                      {lastPushResult.ok ? '已成功送达' : lastPushResult.queued ? '已加入待发队列' : '推送失败'}
                    </div>
                    {lastPushResult.deliveries.map((d, idx) => (
                      <div key={idx}>
                        [{channelName(d.channel)} → {d.target || '未配置'}]{' '}
                        {d.ok ? d.message || '成功' : d.error || d.message}
                      </div>
                    ))}
                    {lastPushResult.hint && <div style={{ fontWeight: 500 }}>{lastPushResult.hint}</div>}
                  </div>
                )}
              </section>

              {/* Right: Full Recent Logs */}
              <section className="imb-card">
                <div className="imb-card-header">
                  <div className="imb-card-header-left">
                    <span className="imb-accent-bar imb-accent-bar--sage" aria-hidden="true" />
                    <div>
                      <h2 className="imb-card-title">最近收发与推送记录</h2>
                      <p className="imb-card-desc">展示二维码推送、图片文件直推与双向会话投递状态</p>
                    </div>
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                    <span className="imb-pill imb-pill--mono">{logs.length} 条</span>
                    {logs.length > 0 && (
                      <button
                        type="button"
                        className="imb-btn imb-btn--keycap imb-btn--sm"
                        disabled={busyKey === 'clear-logs'}
                        onClick={() =>
                          void runAction('clear-logs', async () => {
                            await api.clearLogs()
                            await reload(true)
                          })
                        }
                      >
                        清空
                      </button>
                    )}
                  </div>
                </div>

                {logs.length === 0 ? (
                  <div className="imb-empty-note">暂无收发记录。</div>
                ) : (
                  <div className="imb-timeline imb-timeline--scroll">
                    {logs.slice(0, 25).map((log) => (
                      <div key={log.id} className="imb-activity-row">
                        <span
                          className={`imb-dir-badge ${
                            log.direction === 'outbound' ? 'imb-dir-badge--out' : 'imb-dir-badge--in'
                          }`}
                        >
                          {log.direction === 'outbound' ? '发' : '收'}
                        </span>
                        <div className="imb-activity-body">
                          <div className="imb-activity-meta">
                            <span className="imb-activity-channel">
                              <span
                                className={`imb-dot ${
                                  log.status === 'ok'
                                    ? 'imb-dot--online'
                                    : log.status === 'queued'
                                      ? 'imb-dot--warn'
                                      : 'imb-dot--error'
                                }`}
                              />
                              <span className={channelTagClass(log.channel)}>{channelName(log.channel)}</span>
                              <span style={{ fontFamily: 'var(--imb-mono)' }}>{log.kind}</span>
                            </span>
                            <span className="imb-activity-time">{formatTime(log.timestamp)}</span>
                          </div>
                          <p className="imb-activity-summary">{log.summary}</p>
                          {log.error && <p className="imb-activity-error">{log.error}</p>}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </section>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
