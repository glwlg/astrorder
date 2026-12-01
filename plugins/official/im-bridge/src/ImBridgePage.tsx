import {
  Alert,
  Badge,
  Button,
  Code,
  Divider,
  Group,
  Loader,
  PasswordInput,
  SegmentedControl,
  Select,
  Stack,
  Switch,
  Text,
  Textarea,
  TextInput,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import type { AstrorderPluginContext } from '@astrorder/sdk'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ImBridgeApi } from './api'
import {
  ChannelHubIcon,
  DingTalkIcon,
  QrCodeIcon,
  RefreshIcon,
  SendIcon,
  TelegramIcon,
  WeChatIcon,
} from './icons'
import type {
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

function stateBadgeProps(state: ChannelRuntimeStatus['state']): { color: string; label: string } {
  switch (state) {
    case 'connected':
      return { color: 'teal', label: '在线' }
    case 'connecting':
      return { color: 'yellow', label: '连接中' }
    case 'auth_expired':
      return { color: 'red', label: '登录过期' }
    case 'error':
      return { color: 'red', label: '异常' }
    case 'unconfigured':
      return { color: 'gray', label: '待配置' }
    default:
      return { color: 'gray', label: '未启用' }
  }
}

function channelName(ch: string): string {
  if (ch === 'wechat') return '微信'
  if (ch === 'dingtalk') return '钉钉'
  if (ch === 'telegram') return 'Telegram'
  return ch
}

function formatTime(iso?: string): string {
  if (!iso) return ''
  try {
    return new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
  } catch {
    return iso
  }
}

function fileToBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
    reader.onerror = () => reject(new Error('读取图片失败'))
    reader.readAsDataURL(file)
  })
}

export function ImBridgePage({ api, embedded = false }: ImBridgePageProps) {
  const [overview, setOverview] = useState<OverviewResponse | null>(null)
  const [sessions, setSessions] = useState<SessionOption[]>([])
  const [loading, setLoading] = useState(true)
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [errorText, setErrorText] = useState<string | null>(null)

  // WeChat form
  const [wxEnabled, setWxEnabled] = useState(false)
  const [wxBaseURL, setWxBaseURL] = useState('https://ilinkai.weixin.qq.com')
  const [wxCDNBaseURL, setWxCDNBaseURL] = useState('https://novac2c.cdn.weixin.qq.com/c2c')
  const [wxDefaultUser, setWxDefaultUser] = useState('')
  const [wxAllowed, setWxAllowed] = useState('')
  const [wxAutoFlush, setWxAutoFlush] = useState(true)
  const [wxShowAdvanced, setWxShowAdvanced] = useState(false)
  const [qrSession, setQrSession] = useState<QRLoginSession | null>(null)

  // DingTalk form
  const [dtEnabled, setDtEnabled] = useState(false)
  const [dtClientID, setDtClientID] = useState('')
  const [dtClientSecret, setDtClientSecret] = useState('')
  const [dtRobotCode, setDtRobotCode] = useState('')
  const [dtDefaultTarget, setDtDefaultTarget] = useState('')
  const [dtAllowed, setDtAllowed] = useState('')
  const [dtShowAdvanced, setDtShowAdvanced] = useState(false)

  // Telegram form
  const [tgEnabled, setTgEnabled] = useState(false)
  const [tgBotToken, setTgBotToken] = useState('')
  const [tgProxyURL, setTgProxyURL] = useState('')
  const [tgAPIBase, setTgAPIBase] = useState('https://api.telegram.org')
  const [tgDefaultChatID, setTgDefaultChatID] = useState('')
  const [tgAllowed, setTgAllowed] = useState('')
  const [tgShowAdvanced, setTgShowAdvanced] = useState(false)

  // Settings form
  const [defaultPushChannel, setDefaultPushChannel] = useState('')
  const [defaultSessionKey, setDefaultSessionKey] = useState('')
  const [autoForwardImages, setAutoForwardImages] = useState(true)
  const [forwardApprovals, setForwardApprovals] = useState(true)
  const [forwardCompletions, setForwardCompletions] = useState(false)
  const [forwardFailures, setForwardFailures] = useState(true)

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
  const [bindSessionKey, setBindSessionKey] = useState('')

  const hydrateForms = useCallback((ov: OverviewResponse) => {
    setOverview(ov)
    setWxEnabled(ov.config.wechat.enabled)
    setWxBaseURL(ov.config.wechat.base_url || 'https://ilinkai.weixin.qq.com')
    setWxCDNBaseURL(ov.config.wechat.cdn_base_url || 'https://novac2c.cdn.weixin.qq.com/c2c')
    setWxDefaultUser(ov.config.wechat.default_user_id || '')
    setWxAllowed((ov.config.wechat.allowed_users || []).join(', '))
    setWxAutoFlush(ov.config.wechat.auto_flush_queued !== false)
    if (ov.qr_login && ov.qr_login.status !== 'idle') {
      setQrSession(ov.qr_login)
    }

    setDtEnabled(ov.config.dingtalk.enabled)
    setDtClientID(ov.config.dingtalk.client_id || '')
    setDtRobotCode(ov.config.dingtalk.robot_code || '')
    setDtDefaultTarget(ov.config.dingtalk.default_target || '')
    setDtAllowed((ov.config.dingtalk.allowed_senders || []).join(', '))

    setTgEnabled(ov.config.telegram.enabled)
    setTgProxyURL(ov.config.telegram.proxy_url || '')
    setTgAPIBase(ov.config.telegram.api_base_url || 'https://api.telegram.org')
    setTgDefaultChatID(ov.config.telegram.default_chat_id || '')
    setTgAllowed((ov.config.telegram.allowed_chat_ids || []).join(', '))

    setDefaultPushChannel(ov.config.settings.default_push_channel || '')
    setDefaultSessionKey(ov.config.settings.default_session_key || '')
    setAutoForwardImages(ov.config.settings.auto_forward_images !== false)
    setForwardApprovals(Boolean(ov.config.settings.notifications?.forward_approvals))
    setForwardCompletions(Boolean(ov.config.settings.notifications?.forward_completions))
    setForwardFailures(Boolean(ov.config.settings.notifications?.forward_failures))
  }, [])

  const reload = useCallback(async (silent = false) => {
    if (!silent) setLoading(true)
    setErrorText(null)
    try {
      const [ov, sess] = await Promise.all([api.getOverview(), api.listSessions().catch(() => [])])
      hydrateForms(ov)
      setSessions(sess)
    } catch (err) {
      setErrorText(err instanceof Error ? err.message : String(err))
    } finally {
      if (!silent) setLoading(false)
    }
  }, [api, hydrateForms])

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

  const handleStartWeChatQR = () =>
    runAction('wx-qr', async () => {
      const sess = await api.startWeChatQR(wxBaseURL)
      setQrSession(sess)
    })

  const handleSaveWeChat = () =>
    runAction('wx-save', async () => {
      const ov = await api.updateWeChat({
        enabled: wxEnabled,
        base_url: wxBaseURL,
        cdn_base_url: wxCDNBaseURL,
        default_user_id: wxDefaultUser,
        allowed_users: wxAllowed.split(',').map((s) => s.trim()).filter(Boolean),
        auto_flush_queued: wxAutoFlush,
      })
      hydrateForms(ov)
      notifications.show({ color: 'teal', title: '微信配置已保存', message: '通道状态已更新' })
    })

  const handleDisconnectWeChat = () =>
    runAction('wx-disconnect', async () => {
      const ov = await api.disconnectWeChat()
      setQrSession(null)
      hydrateForms(ov)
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
      })
      setDtClientSecret('')
      hydrateForms(ov)
      notifications.show({ color: 'teal', title: '钉钉配置已保存', message: 'Stream 长连接已重新调度' })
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
      })
      setTgBotToken('')
      hydrateForms(ov)
      notifications.show({ color: 'teal', title: 'Telegram 配置已保存', message: 'Long Polling 已重新调度' })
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
        default_session_key: defaultSessionKey,
        auto_forward_images: autoForwardImages,
        notifications: {
          forward_approvals: forwardApprovals,
          forward_completions: forwardCompletions,
          forward_failures: forwardFailures,
        },
      }
      await api.updateSettings(next)
      await reload(true)
      notifications.show({ color: 'teal', title: '路由与通知策略已保存', message: '配置已立即生效' })
    })

  const handleAddBinding = () =>
    runAction('bind-add', async () => {
      if (!bindTarget.trim() || !bindSessionKey) {
        throw new Error('请填写聊天目标 ID 并选择星序会话')
      }
      await api.upsertBinding(bindChannel, bindTarget.trim(), bindSessionKey)
      setBindTarget('')
      await reload(true)
      notifications.show({ color: 'teal', title: '会话绑定已保存', message: '后续消息将直接路由至该会话' })
    })

  const handleDeleteBinding = (key: string) =>
    runAction(`bind-del-${key}`, async () => {
      await api.deleteBinding(key)
      await reload(true)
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
        file_name: pushImageName || (pushMode === 'qr' ? 'qrcode.png' : pushMode === 'file' ? 'attachment.bin' : 'image.png'),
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

  const wxStatus = channelMap.wechat
  const dtStatus = channelMap.dingtalk
  const tgStatus = channelMap.telegram

  if (loading && !overview) {
    return (
      <div className="imb-workbench" style={{ alignItems: 'center', justifyContent: 'center', gap: 10 }}>
        <Loader size="sm" />
        <Text size="sm" c="dimmed">正在加载消息通道...</Text>
      </div>
    )
  }

  return (
    <div className={`imb-workbench${embedded ? ' imb-workbench--embedded' : ''}`}>
      {!embedded && (
        <header className="imb-header">
          <div className="imb-header-inner">
            <Group gap="sm">
              <div className="imb-brand-badge imb-brand-badge--wechat">
                <ChannelHubIcon size={20} />
              </div>
              <div>
                <Group gap={8}>
                  <Text fw={700} size="lg">消息通道</Text>
                  <Badge variant="light" color={connectedCount > 0 ? 'teal' : 'gray'} size="sm">
                    {connectedCount} / 3 在线
                  </Badge>
                </Group>
                <Text size="xs" c="dimmed">
                  直连微信（官方 iLink Bot）、钉钉（Stream 机器人）与 Telegram · 在 PWA / 桌面端长按图片、打开文件或菜单即可一键发到微信/钉钉/Telegram
                </Text>
              </div>
            </Group>
            <Group gap="xs">
              <Button
                size="xs"
                variant="default"
                leftSection={<RefreshIcon size={14} />}
                loading={loading}
                onClick={() => void reload(false)}
              >
                刷新状态
              </Button>
            </Group>
          </div>
        </header>
      )}

      <div className="imb-scroll">
        <div className="imb-container">
          {errorText && (
            <Alert color="red" variant="light" title="操作提示" withCloseButton onClose={() => setErrorText(null)}>
              {errorText}
            </Alert>
          )}

          {/* 1. Three Channel Cards */}
          <div className="imb-channel-grid">
            {/* WeChat iLink Bot */}
            <section className="imb-card">
              <div className="imb-card-head">
                <Group gap="sm">
                  <div className="imb-brand-badge imb-brand-badge--wechat">
                    <WeChatIcon size={19} />
                  </div>
                  <div>
                    <Text fw={600} size="sm">微信 · 官方 iLink Bot</Text>
                    <Text size="xs" c="dimmed">扫码即连 · 原生加密发图扫码</Text>
                  </div>
                </Group>
                <Badge size="sm" variant="light" color={stateBadgeProps(wxStatus?.state || 'disabled').color}>
                  {stateBadgeProps(wxStatus?.state || 'disabled').label}
                </Badge>
              </div>

              {wxStatus?.status_detail && (
                <Text size="xs" c={wxStatus.state === 'error' || wxStatus.state === 'auth_expired' ? 'red' : 'dimmed'}>
                  {wxStatus.status_detail}
                  {wxStatus.last_error ? ` · ${wxStatus.last_error}` : ''}
                </Text>
              )}

              {wxStatus?.configured && (
                <Group gap={6} wrap="wrap">
                  <Badge size="xs" variant="dot" color={wxStatus.context_primed ? 'teal' : 'yellow'}>
                    {wxStatus.context_primed ? '主动推送上下文已激活' : '待激活：请在微信给机器人发一条任意消息'}
                  </Badge>
                  {(wxStatus.pending_pushes || 0) > 0 && (
                    <Badge size="xs" variant="light" color="orange">
                      待补发 {wxStatus.pending_pushes} 条
                    </Badge>
                  )}
                </Group>
              )}

              {qrSession && qrSession.qr_image_url && qrSession.status !== 'confirmed' && (
                <div className="imb-qr-box">
                  <img src={qrSession.qr_image_url} alt="微信 iLink 登录二维码" className="imb-qr-img" />
                  <Text size="xs" ta="center" fw={500}>
                    {qrSession.message || '请使用微信扫描二维码'}
                  </Text>
                  {qrSession.error && (
                    <Text size="xs" c="red" ta="center">{qrSession.error}</Text>
                  )}
                </div>
              )}

              <Group gap="xs" wrap="wrap">
                <Button
                  size="xs"
                  color="teal"
                  leftSection={<QrCodeIcon size={14} />}
                  loading={busyKey === 'wx-qr'}
                  onClick={() => void handleStartWeChatQR()}
                >
                  {wxStatus?.configured ? '重新扫码登录' : '微信扫码登录'}
                </Button>
                {wxStatus?.configured && (
                  <>
                    <Button
                      size="xs"
                      variant="default"
                      loading={busyKey === 'wx-reconn'}
                      onClick={() =>
                        void runAction('wx-reconn', async () => {
                          const ov = await api.reconnectChannel('wechat')
                          hydrateForms(ov)
                        })
                      }
                    >
                      重连
                    </Button>
                    <Button
                      size="xs"
                      variant="subtle"
                      color="red"
                      loading={busyKey === 'wx-disconnect'}
                      onClick={() => void handleDisconnectWeChat()}
                    >
                      断开
                    </Button>
                  </>
                )}
              </Group>

              <Switch
                size="xs"
                label="启用微信通道"
                checked={wxEnabled}
                onChange={(e) => setWxEnabled(e.currentTarget.checked)}
              />
              <Switch
                size="xs"
                label="未激活上下文时暂存二维码，用户发消息后自动补发"
                checked={wxAutoFlush}
                onChange={(e) => setWxAutoFlush(e.currentTarget.checked)}
              />

              <TextInput
                size="xs"
                label="默认接收微信用户 ID"
                placeholder="扫码或发消息后自动记录（如 xxx@im.wechat）"
                value={wxDefaultUser}
                onChange={(e) => setWxDefaultUser(e.currentTarget.value)}
              />

              <Button
                size="compact-xs"
                variant="subtle"
                onClick={() => setWxShowAdvanced((v) => !v)}
                style={{ alignSelf: 'flex-start' }}
              >
                {wxShowAdvanced ? '收起高级项' : '展开高级项（白名单 / 自定义地址）'}
              </Button>
              {wxShowAdvanced && (
                <Stack gap="xs">
                  <TextInput
                    size="xs"
                    label="允许用户白名单（逗号分隔，留空不限制）"
                    value={wxAllowed}
                    onChange={(e) => setWxAllowed(e.currentTarget.value)}
                  />
                  <TextInput
                    size="xs"
                    label="iLink API Base URL"
                    value={wxBaseURL}
                    onChange={(e) => setWxBaseURL(e.currentTarget.value)}
                  />
                  <TextInput
                    size="xs"
                    label="WeChat CDN Base URL"
                    value={wxCDNBaseURL}
                    onChange={(e) => setWxCDNBaseURL(e.currentTarget.value)}
                  />
                </Stack>
              )}

              <Group justify="flex-end" mt="auto">
                <Button size="xs" variant="light" loading={busyKey === 'wx-save'} onClick={() => void handleSaveWeChat()}>
                  保存微信设置
                </Button>
              </Group>
            </section>

            {/* DingTalk Stream Bot */}
            <section className="imb-card">
              <div className="imb-card-head">
                <Group gap="sm">
                  <div className="imb-brand-badge imb-brand-badge--dingtalk">
                    <DingTalkIcon size={19} />
                  </div>
                  <div>
                    <Text fw={600} size="sm">钉钉 · Stream 长连接机器人</Text>
                    <Text size="xs" c="dimmed">免公网 IP · 支持私聊/群聊发图</Text>
                  </div>
                </Group>
                <Badge size="sm" variant="light" color={stateBadgeProps(dtStatus?.state || 'disabled').color}>
                  {stateBadgeProps(dtStatus?.state || 'disabled').label}
                </Badge>
              </div>

              {dtStatus?.status_detail && (
                <Text size="xs" c={dtStatus.state === 'error' ? 'red' : 'dimmed'}>
                  {dtStatus.status_detail}
                  {dtStatus.last_error ? ` · ${dtStatus.last_error}` : ''}
                </Text>
              )}

              <Switch
                size="xs"
                label="启用钉钉通道"
                checked={dtEnabled}
                onChange={(e) => setDtEnabled(e.currentTarget.checked)}
              />

              <TextInput
                size="xs"
                label="Client ID (AppKey)"
                placeholder="dingxxxxxxxx"
                value={dtClientID}
                onChange={(e) => setDtClientID(e.currentTarget.value)}
              />
              <PasswordInput
                size="xs"
                label={`Client Secret (AppSecret)${dtStatus?.secret_set ? ` · 已保存 ${dtStatus.masked_secret || ''}` : ''}`}
                placeholder={dtStatus?.secret_set ? '留空保持已保存密钥不变' : '填写企业内部应用 AppSecret'}
                value={dtClientSecret}
                onChange={(e) => setDtClientSecret(e.currentTarget.value)}
              />
              <TextInput
                size="xs"
                label="默认推送目标"
                placeholder="user:<staffId> 或 group:<openConversationId>（发消息后自动识别）"
                value={dtDefaultTarget}
                onChange={(e) => setDtDefaultTarget(e.currentTarget.value)}
              />

              <Button
                size="compact-xs"
                variant="subtle"
                onClick={() => setDtShowAdvanced((v) => !v)}
                style={{ alignSelf: 'flex-start' }}
              >
                {dtShowAdvanced ? '收起高级项' : '展开高级项（RobotCode / 白名单）'}
              </Button>
              {dtShowAdvanced && (
                <Stack gap="xs">
                  <TextInput
                    size="xs"
                    label="Robot Code（默认与 Client ID 相同）"
                    value={dtRobotCode}
                    onChange={(e) => setDtRobotCode(e.currentTarget.value)}
                  />
                  <TextInput
                    size="xs"
                    label="允许发送者白名单（逗号分隔）"
                    value={dtAllowed}
                    onChange={(e) => setDtAllowed(e.currentTarget.value)}
                  />
                </Stack>
              )}

              <Group justify="space-between" mt="auto">
                <Button size="xs" variant="default" loading={busyKey === 'dt-test'} onClick={() => void handleTestDingTalk()}>
                  测试凭证
                </Button>
                <Button size="xs" variant="light" loading={busyKey === 'dt-save'} onClick={() => void handleSaveDingTalk()}>
                  保存并连接
                </Button>
              </Group>
            </section>

            {/* Telegram Bot */}
            <section className="imb-card">
              <div className="imb-card-head">
                <Group gap="sm">
                  <div className="imb-brand-badge imb-brand-badge--telegram">
                    <TelegramIcon size={19} />
                  </div>
                  <div>
                    <Text fw={600} size="sm">Telegram Bot</Text>
                    <Text size="xs" c="dimmed">
                      {tgStatus?.account_label ? tgStatus.account_label : 'Long Polling · 支持代理与图片文件'}
                    </Text>
                  </div>
                </Group>
                <Badge size="sm" variant="light" color={stateBadgeProps(tgStatus?.state || 'disabled').color}>
                  {stateBadgeProps(tgStatus?.state || 'disabled').label}
                </Badge>
              </div>

              {tgStatus?.status_detail && (
                <Text size="xs" c={tgStatus.state === 'error' ? 'red' : 'dimmed'}>
                  {tgStatus.status_detail}
                  {tgStatus.last_error ? ` · ${tgStatus.last_error}` : ''}
                </Text>
              )}

              <Switch
                size="xs"
                label="启用 Telegram 通道"
                checked={tgEnabled}
                onChange={(e) => setTgEnabled(e.currentTarget.checked)}
              />

              <PasswordInput
                size="xs"
                label={`Bot Token${tgStatus?.secret_set ? ` · 已保存 ${tgStatus.masked_secret || ''}` : ''}`}
                placeholder={tgStatus?.secret_set ? '留空保持已保存 Token 不变' : '从 @BotFather 获取的 123456:ABC...'}
                value={tgBotToken}
                onChange={(e) => setTgBotToken(e.currentTarget.value)}
              />
              <TextInput
                size="xs"
                label="默认 Chat ID"
                placeholder="给机器人发 /start 后自动记录，也可手填"
                value={tgDefaultChatID}
                onChange={(e) => setTgDefaultChatID(e.currentTarget.value)}
              />
              <TextInput
                size="xs"
                label="代理地址（可选，支持 HTTP / SOCKS5）"
                placeholder="http://127.0.0.1:7890"
                value={tgProxyURL}
                onChange={(e) => setTgProxyURL(e.currentTarget.value)}
              />

              <Button
                size="compact-xs"
                variant="subtle"
                onClick={() => setTgShowAdvanced((v) => !v)}
                style={{ alignSelf: 'flex-start' }}
              >
                {tgShowAdvanced ? '收起高级项' : '展开高级项（反代地址 / 白名单）'}
              </Button>
              {tgShowAdvanced && (
                <Stack gap="xs">
                  <TextInput
                    size="xs"
                    label="API Base URL（可填反代地址）"
                    value={tgAPIBase}
                    onChange={(e) => setTgAPIBase(e.currentTarget.value)}
                  />
                  <TextInput
                    size="xs"
                    label="允许 Chat ID 白名单（逗号分隔）"
                    value={tgAllowed}
                    onChange={(e) => setTgAllowed(e.currentTarget.value)}
                  />
                </Stack>
              )}

              <Group justify="space-between" mt="auto">
                <Button size="xs" variant="default" loading={busyKey === 'tg-test'} onClick={() => void handleTestTelegram()}>
                  验证 Bot
                </Button>
                <Button size="xs" variant="light" loading={busyKey === 'tg-save'} onClick={() => void handleSaveTelegram()}>
                  保存并连接
                </Button>
              </Group>
            </section>
          </div>

          {/* 2. Quick QR / Image Push Studio + Routing & Notification Settings */}
          <div className="imb-split-grid">
            <section className="imb-card">
              <div className="imb-card-head">
                <div>
                  <Text fw={600} size="sm">快捷发送测试（图片 / 文件 / 文字 / 链接转二维码）</Text>
                  <Text size="xs" c="dimmed">
                    平时直接在 PWA / 桌面端长按图片、打开文件或文件树菜单点「发到微信/钉钉/Telegram」即可；这里可随时做连通性发送测试
                  </Text>
                </div>
                <Badge size="xs" variant="light" color="teal">通用转发</Badge>
              </div>

              <SegmentedControl
                size="xs"
                value={pushMode}
                onChange={(v) => setPushMode(v as 'image' | 'file' | 'text' | 'qr')}
                data={[
                  { value: 'image', label: '发图片' },
                  { value: 'file', label: '发文件' },
                  { value: 'text', label: '发文字' },
                  { value: 'qr', label: '链接转码' },
                ]}
              />

              <Group grow>
                <Select
                  size="xs"
                  label="目标通道"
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
                <TextInput
                  size="xs"
                  label="接收人 / Chat ID（留空用默认）"
                  placeholder="留空自动发送给默认目标"
                  value={pushTarget}
                  onChange={(e) => setPushTarget(e.currentTarget.value)}
                />
              </Group>

              {pushMode === 'qr' && (
                <>
                  <TextInput
                    size="xs"
                    label="二维码内容 / 链接（将自动生成 512px 高清 PNG）"
                    placeholder="https://open.weixin.qq.com/... 或任意登录/预览链接"
                    value={pushQRContent}
                    onChange={(e) => {
                      setPushQRContent(e.currentTarget.value)
                      if (e.currentTarget.value) {
                        setPushImageDataURL('')
                        setPushImageName('')
                      }
                    }}
                  />
                  <div className="imb-dropzone">
                    <Group gap="sm">
                      {pushImageDataURL && <img src={pushImageDataURL} alt="预览" className="imb-preview-thumb" />}
                      <div>
                        <Text size="xs" fw={500}>
                          {pushImageName ? `已选二维码图片：${pushImageName}` : '或直接上传现成的二维码图片（PNG/JPG）'}
                        </Text>
                        <Text size="xs" c="dimmed">若上传图片则直接推送原图，无需再填上方链接</Text>
                      </div>
                    </Group>
                    <Group gap="xs">
                      <Button size="xs" variant="default" onClick={() => fileInputRef.current?.click()}>
                        选择图片
                      </Button>
                      {pushImageDataURL && (
                        <Button size="xs" variant="subtle" color="gray" onClick={() => { setPushImageDataURL(''); setPushImageName('') }}>
                          清除
                        </Button>
                      )}
                    </Group>
                  </div>
                  <TextInput
                    size="xs"
                    label="附带说明文字（可选）"
                    value={pushCaption}
                    onChange={(e) => setPushCaption(e.currentTarget.value)}
                  />
                </>
              )}

              {(pushMode === 'image' || pushMode === 'file') && (
                <>
                  <div className="imb-dropzone">
                    <Group gap="sm">
                      {pushMode === 'image' && pushImageDataURL && <img src={pushImageDataURL} alt="预览" className="imb-preview-thumb" />}
                      <div>
                        <Text size="xs" fw={500}>
                          {pushImageName
                            ? `已选${pushMode === 'image' ? '图片' : '文件'}：${pushImageName}`
                            : `选择要发送到微信 / 钉钉 / Telegram 的本地${pushMode === 'image' ? '图片' : '文件'}`}
                        </Text>
                        <Text size="xs" c="dimmed">微信通道将自动执行 AES-128-ECB 加密上传至腾讯 CDN</Text>
                      </div>
                    </Group>
                    <Button size="xs" variant="default" onClick={() => fileInputRef.current?.click()}>
                      {pushMode === 'image' ? '选择本地图片' : '选择本地文件'}
                    </Button>
                  </div>
                  <TextInput
                    size="xs"
                    label="附带说明文字（可选）"
                    placeholder="例如：这是刚导出的文件 / 截图"
                    value={pushCaption}
                    onChange={(e) => setPushCaption(e.currentTarget.value)}
                  />
                </>
              )}

              {pushMode === 'text' && (
                <Textarea
                  size="xs"
                  label="消息内容"
                  minRows={3}
                  placeholder="输入要推送给手机的消息文本..."
                  value={pushText}
                  onChange={(e) => setPushText(e.currentTarget.value)}
                />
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

              <Group justify="space-between" align="center">
                <Text size="xs" c="dimmed">
                  Agent 命令行：<Code>astrorder-agent ext call im-bridge send_image / send_file</Code>
                </Text>
                <Button
                  size="xs"
                  color="teal"
                  leftSection={<SendIcon size={14} />}
                  loading={busyKey === 'quick-push'}
                  onClick={() => void handleQuickPush()}
                >
                  立即发送
                </Button>
              </Group>

              {lastPushResult && (
                <Alert
                  color={lastPushResult.ok ? 'teal' : lastPushResult.queued ? 'yellow' : 'red'}
                  variant="light"
                  title={lastPushResult.ok ? '已成功送达' : lastPushResult.queued ? '已加入待发队列' : '推送失败'}
                >
                  <Stack gap={4}>
                    {lastPushResult.deliveries.map((d, idx) => (
                      <Text key={idx} size="xs">
                        [{channelName(d.channel)} → {d.target || '未配置'}] {d.ok ? (d.message || '成功') : (d.error || d.message)}
                      </Text>
                    ))}
                    {lastPushResult.hint && <Text size="xs" fw={500}>{lastPushResult.hint}</Text>}
                  </Stack>
                </Alert>
              )}
            </section>

            {/* Routing & Notification Policy */}
            <section className="imb-card">
              <div className="imb-card-head">
                <div>
                  <Text fw={600} size="sm">会话路由与主动提醒策略</Text>
                  <Text size="xs" c="dimmed">在 IM 里直接发消息即可与星序会话双向对话（支持 /sessions 与 /use 切换）</Text>
                </div>
              </div>

              <Select
                size="xs"
                label="默认推送通道"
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

              <Select
                size="xs"
                label="默认接收会话（未单独绑定聊天时路由到此会话）"
                placeholder="可留空，用户可在聊天内发送 /sessions 选择"
                clearable
                searchable
                value={defaultSessionKey || null}
                onChange={(v) => setDefaultSessionKey(v || '')}
                data={sessionSelectData}
              />

              <Divider />

              <Switch
                size="xs"
                label="Agent 回复中包含本地图片时自动转推为 IM 原图"
                checked={autoForwardImages}
                onChange={(e) => setAutoForwardImages(e.currentTarget.checked)}
              />
              <Switch
                size="xs"
                label="全局推送：Agent 操作等待审批时提醒我"
                checked={forwardApprovals}
                onChange={(e) => setForwardApprovals(e.currentTarget.checked)}
              />
              <Switch
                size="xs"
                label="全局推送：任意会话任务完成时提醒我"
                checked={forwardCompletions}
                onChange={(e) => setForwardCompletions(e.currentTarget.checked)}
              />
              <Switch
                size="xs"
                label="全局推送：任意会话任务异常/失败时提醒我"
                checked={forwardFailures}
                onChange={(e) => setForwardFailures(e.currentTarget.checked)}
              />

              <Group justify="flex-end" mt="auto">
                <Button size="xs" variant="light" loading={busyKey === 'settings-save'} onClick={() => void handleSaveSettings()}>
                  保存路由与提醒策略
                </Button>
              </Group>
            </section>
          </div>

          {/* 3. Bindings + Recent Logs */}
          <div className="imb-split-grid">
            <section className="imb-card">
              <div className="imb-card-head">
                <div>
                  <Text fw={600} size="sm">IM 聊天 ↔ 星序会话绑定</Text>
                  <Text size="xs" c="dimmed">为不同聊天窗口固定绑定特定项目会话</Text>
                </div>
                <Badge size="xs" variant="light" color="gray">{overview?.bindings?.length || 0} 条</Badge>
              </div>

              <Group align="flex-end" gap="xs" wrap="wrap">
                <Select
                  size="xs"
                  label="通道"
                  style={{ width: 110 }}
                  value={bindChannel}
                  onChange={(v) => setBindChannel(v || 'wechat')}
                  data={[
                    { value: 'wechat', label: '微信' },
                    { value: 'dingtalk', label: '钉钉' },
                    { value: 'telegram', label: 'Telegram' },
                  ]}
                />
                <TextInput
                  size="xs"
                  label="聊天 / 用户 ID"
                  style={{ flex: 1, minWidth: 150 }}
                  placeholder="可从下方已识别目标复制"
                  value={bindTarget}
                  onChange={(e) => setBindTarget(e.currentTarget.value)}
                />
                <Select
                  size="xs"
                  label="绑定会话"
                  style={{ flex: 1.2, minWidth: 180 }}
                  searchable
                  value={bindSessionKey || null}
                  onChange={(v) => setBindSessionKey(v || '')}
                  data={sessionSelectData}
                />
                <Button size="xs" variant="light" loading={busyKey === 'bind-add'} onClick={() => void handleAddBinding()}>
                  绑定
                </Button>
              </Group>

              {(overview?.bindings?.length || 0) === 0 ? (
                <Text size="xs" c="dimmed">暂无独立绑定。也可直接在微信/钉钉/Telegram 发送 <Code>/sessions</Code> 和 <Code>/use 1</Code> 绑定。</Text>
              ) : (
                <Stack gap={6}>
                  {overview?.bindings.map((b) => (
                    <div key={b.key} className="imb-log-row">
                      <div>
                        <Group gap={6}>
                          <Badge size="xs" variant="light">{channelName(b.channel)}</Badge>
                          <Text size="xs" fw={600} className="imb-mono">{b.target_id}</Text>
                        </Group>
                        <Text size="xs" c="dimmed" mt={2}>
                          → {b.session_title || b.session_key}
                        </Text>
                      </div>
                      <Button
                        size="compact-xs"
                        variant="subtle"
                        color="red"
                        onClick={() => void handleDeleteBinding(b.key)}
                      >
                        解绑
                      </Button>
                    </div>
                  ))}
                </Stack>
              )}

              {(overview?.targets?.length || 0) > 0 && (
                <>
                  <Divider label="已识别的联系目标（点击自动填入）" labelPosition="left" />
                  <Group gap={6} wrap="wrap">
                    {overview?.targets.slice(0, 8).map((t) => (
                      <Badge
                        key={`${t.channel}:${t.target_id}`}
                        size="sm"
                        variant="outline"
                        style={{ cursor: 'pointer' }}
                        onClick={() => {
                          setPushChannel(t.channel as ChannelId)
                          setPushTarget(t.target_id)
                          setBindChannel(t.channel)
                          setBindTarget(t.target_id)
                        }}
                      >
                        {channelName(t.channel)}: {t.display_name || t.target_id}
                      </Badge>
                    ))}
                  </Group>
                </>
              )}
            </section>

            <section className="imb-card">
              <div className="imb-card-head">
                <div>
                  <Text fw={600} size="sm">最近收发与推送记录</Text>
                  <Text size="xs" c="dimmed">展示二维码推送、图片直推与双向会话投递状态</Text>
                </div>
                {(overview?.recent_logs?.length || 0) > 0 && (
                  <Button
                    size="compact-xs"
                    variant="subtle"
                    color="gray"
                    onClick={() =>
                      void runAction('clear-logs', async () => {
                        await api.clearLogs()
                        await reload(true)
                      })
                    }
                  >
                    清空
                  </Button>
                )}
              </div>

              {(overview?.recent_logs?.length || 0) === 0 ? (
                <Text size="xs" c="dimmed">暂无收发记录。</Text>
              ) : (
                <Stack gap={6} style={{ maxHeight: 300, overflowY: 'auto' }}>
                  {overview?.recent_logs.slice(0, 25).map((log) => (
                    <div key={log.id} className="imb-log-row">
                      <div style={{ minWidth: 0, flex: 1 }}>
                        <Group gap={6} wrap="wrap">
                          <Badge size="xs" variant="light" color={log.direction === 'outbound' ? 'teal' : 'blue'}>
                            {log.direction === 'outbound' ? '发' : '收'}
                          </Badge>
                          <Badge size="xs" variant="outline">{channelName(log.channel)}</Badge>
                          <Badge size="xs" variant="dot" color={log.status === 'ok' ? 'teal' : log.status === 'queued' ? 'yellow' : 'red'}>
                            {log.kind}
                          </Badge>
                          <Text size="xs" c="dimmed" className="imb-mono">{formatTime(log.timestamp)}</Text>
                        </Group>
                        <Text size="xs" mt={4} lineClamp={2}>{log.summary}</Text>
                        {log.error && <Text size="xs" c="red" mt={2}>{log.error}</Text>}
                      </div>
                    </div>
                  ))}
                </Stack>
              )}
            </section>
          </div>
        </div>
      </div>
    </div>
  )
}
