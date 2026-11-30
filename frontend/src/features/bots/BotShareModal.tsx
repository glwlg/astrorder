import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Alert,
  Badge,
  Button,
  Group,
  Loader,
  Modal,
  Stack,
  Switch,
  Text,
  TextInput,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconArrowLeft,
  IconCheck,
  IconCopy,
  IconDownload,
  IconExternalLink,
  IconPlayerStop,
  IconPlus,
  IconRefresh,
  IconShare,
  IconShieldCheck,
  IconUser,
} from '@tabler/icons-react'
import {
  api,
  type BotShareSecurityMode,
  type BotShareView,
  type BotSummary,
  type TailcatStatus,
} from '../../api/client'

const TTL_OPTIONS = [
  { label: '30 分钟', value: 30 },
  { label: '2 小时', value: 120 },
  { label: '24 小时', value: 24 * 60 },
  { label: '手动关闭', value: 0 },
]

const MAX_CALLS_OPTIONS = [
  { label: '10 次', value: 10 },
  { label: '20 次', value: 20 },
  { label: '50 次', value: 50 },
  { label: '不限', value: 0 },
]

const SECURITY_OPTIONS: Array<{
  value: BotShareSecurityMode
  title: string
  desc: string
  badge?: string
}> = [
  {
    value: 'approval',
    title: '需我审批',
    badge: '推荐',
    desc: '对方触发修改文件或执行命令时，发回星序主界面等你确认',
  },
  {
    value: 'read_only',
    title: '只读分析',
    desc: '仅问答与分析资料，禁止修改文件、部署或执行高危命令',
  },
  {
    value: 'bot_default',
    title: 'Bot 默认',
    desc: '沿用该 Bot 原有审批策略，适合可信好友临时深度协作',
  },
]

function securityModeLabel(mode: BotShareSecurityMode): string {
  switch (mode) {
    case 'read_only':
      return '只读分析'
    case 'bot_default':
      return '沿用 Bot 默认'
    default:
      return '需宿主审批'
  }
}

function formatExpiryLabel(iso?: string): string {
  if (!iso) return '手动关闭前有效'
  const ts = Date.parse(iso)
  if (Number.isNaN(ts)) return iso
  const remMs = ts - Date.now()
  if (remMs <= 0) return '即将过期'
  const mins = Math.ceil(remMs / 60_000)
  if (mins < 60) return `剩余约 ${mins} 分钟`
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  return remMins > 0 ? `剩余 ${hours}h ${remMins}m` : `剩余 ${hours} 小时`
}

function shortTailcatAddr(addr: string): string {
  if (!addr || addr.length <= 18) return addr
  return `${addr.slice(0, 10)}…${addr.slice(-6)}`
}

async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // fallback below
  }
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

export interface BotShareModalProps {
  opened: boolean
  bot: BotSummary | null
  onClose: () => void
  onShareChanged?: () => void
  onOpenSession?: (agentId: string, sessionId: string) => void
}

export function BotShareModal({
  opened,
  bot,
  onClose,
  onShareChanged,
  onOpenSession,
}: BotShareModalProps) {
  const [loading, setLoading] = useState(false)
  const [tailcat, setTailcat] = useState<TailcatStatus | null>(null)
  const [shares, setShares] = useState<BotShareView[]>([])
  const [selectedShareId, setSelectedShareId] = useState<string | null>(null)
  const [viewMode, setViewMode] = useState<'list' | 'create'>('create')

  const [installing, setInstalling] = useState(false)
  const [starting, setStarting] = useState(false)
  const [stoppingShareId, setStoppingShareId] = useState<string | null>(null)
  const [stoppingAll, setStoppingAll] = useState(false)
  const [errorMsg, setErrorMsg] = useState<string | null>(null)

  const [recipient, setRecipient] = useState<string>('')
  const [ttlMinutes, setTtlMinutes] = useState<number>(120)
  const [maxCalls, setMaxCalls] = useState<number>(20)
  const [securityMode, setSecurityMode] = useState<BotShareSecurityMode>('approval')
  const [allowFiles, setAllowFiles] = useState<boolean>(false)
  const [note, setNote] = useState<string>('')
  const [copiedKey, setCopiedKey] = useState<string | null>(null)

  const selectedShare = useMemo(() => {
    if (shares.length === 0) return null
    return shares.find((s) => s.id === selectedShareId) || shares[0]
  }, [shares, selectedShareId])

  const loadState = useCallback(
    async (silent = false, initialOpen = false) => {
      if (!bot) return
      if (!silent) setLoading(true)
      try {
        const res = await api.getBotShares(bot.id)
        const nextShares = Array.isArray(res.shares)
          ? res.shares
          : res.share
            ? [res.share]
            : []
        setShares(nextShares)
        setTailcat(res.tailcat)
        setSelectedShareId((curr) => {
          if (curr && nextShares.some((item) => item.id === curr)) return curr
          return nextShares[0]?.id ?? null
        })
        if (initialOpen) {
          setViewMode(nextShares.length > 0 ? 'list' : 'create')
        } else if (nextShares.length === 0) {
          setViewMode('create')
        }
        if (!silent) setErrorMsg(null)
      } catch (err) {
        if (!silent) {
          setErrorMsg(err instanceof Error ? err.message : '加载分享状态失败')
        }
      } finally {
        if (!silent) setLoading(false)
      }
    },
    [bot],
  )

  useEffect(() => {
    if (!opened || !bot) return
    setCopiedKey(null)
    setErrorMsg(null)
    setRecipient('')
    setNote('')
    void loadState(false, true)
  }, [opened, bot, loadState])

  // Refresh live share quotas & guest jobs while modal stays open.
  useEffect(() => {
    if (!opened || !bot || shares.length === 0) return
    const timer = window.setInterval(() => {
      void loadState(true, false)
    }, 5_000)
    return () => window.clearInterval(timer)
  }, [opened, bot, shares.length, loadState])

  const markCopied = (key: string) => {
    setCopiedKey(key)
    window.setTimeout(() => {
      setCopiedKey((curr) => (curr === key ? null : curr))
    }, 2200)
  }

  const handleCopy = async (key: string, text: string, successMessage: string) => {
    const ok = await copyText(text)
    if (ok) {
      markCopied(key)
      notifications.show({ color: 'teal', message: successMessage })
    } else {
      notifications.show({ color: 'orange', message: '自动复制失败，请手动选中下方文本复制' })
    }
  }

  const handleInstallTailcat = async () => {
    setInstalling(true)
    setErrorMsg(null)
    try {
      const res = await api.installTailcat()
      setTailcat(res.tailcat)
      notifications.show({
        color: 'teal',
        message: `tailcat 已安装就绪${res.tailcat.version ? `（${res.tailcat.version}）` : ''}`,
      })
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '自动安装 tailcat 失败')
    } finally {
      setInstalling(false)
    }
  }

  const handleStartShare = async () => {
    if (!bot || starting) return
    setStarting(true)
    setErrorMsg(null)
    try {
      const res = await api.startBotShare(bot.id, {
        recipient: recipient.trim() || undefined,
        ttl_minutes: ttlMinutes,
        max_calls: maxCalls,
        security_mode: securityMode,
        allow_files: allowFiles,
        note: note.trim() || undefined,
      })
      const created = res.share
      const nextShares = Array.isArray(res.shares)
        ? res.shares
        : [created, ...shares.filter((item) => item.id !== created.id)]
      setShares(nextShares)
      setSelectedShareId(created.id)
      setViewMode('list')
      setRecipient('')
      setNote('')
      onShareChanged?.()

      const targetLabel = created.recipient || created.id
      const copied = await copyText(created.agent_prompt)
      if (copied) {
        markCopied(`prompt:${created.id}`)
        notifications.show({
          color: 'teal',
          message: `已为「${targetLabel}」创建专属点对点分享，提示词已自动复制，直接发给对方即可！`,
        })
      } else {
        notifications.show({
          color: 'teal',
          message: `已为「${targetLabel}」创建专属点对点分享，请点击「复制提示词」发给对方`,
        })
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '开启 Tailcat 分享失败')
    } finally {
      setStarting(false)
    }
  }

  const handleStopOneShare = async (target: BotShareView) => {
    if (!bot || stoppingShareId || stoppingAll) return
    setStoppingShareId(target.id)
    setErrorMsg(null)
    try {
      await api.stopBotShareItem(bot.id, target.id)
      const remaining = shares.filter((item) => item.id !== target.id)
      setShares(remaining)
      if (selectedShareId === target.id) {
        setSelectedShareId(remaining[0]?.id ?? null)
      }
      if (remaining.length === 0) {
        setViewMode('create')
      }
      onShareChanged?.()
      const targetLabel = target.recipient || target.id
      notifications.show({
        color: 'gray',
        message: `已撤销发给「${targetLabel}」的专属通道，其地址已立即失效（其他人的分享不受影响）`,
      })
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '停止分享失败')
    } finally {
      setStoppingShareId(null)
    }
  }

  const handleStopAllShares = async () => {
    if (!bot || stoppingAll || stoppingShareId) return
    setStoppingAll(true)
    setErrorMsg(null)
    try {
      await api.stopBotShare(bot.id)
      setShares([])
      setSelectedShareId(null)
      setViewMode('create')
      onShareChanged?.()
      notifications.show({
        color: 'gray',
        message: `已停止「${bot.name}」的全部点对点分享通道`,
      })
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '停止全部分享失败')
    } finally {
      setStoppingAll(false)
    }
  }

  const showCreateForm = viewMode === 'create' || shares.length === 0

  return (
    <Modal
      opened={opened}
      onClose={onClose}
      size={760}
      radius="lg"
      centered
      title={
        <Group gap={8}>
          <IconShare size={18} color="var(--astr-indigo, #4f46e5)" />
          <Text fw={700} size="md">
            点对点临时分享 · {bot?.name || 'Bot'}
          </Text>
          {shares.length > 0 && (
            <Badge size="xs" color="teal" variant="light">
              在线 {shares.length} 路
            </Badge>
          )}
        </Group>
      }
    >
      <Stack gap="md">
        <Text size="xs" c="dimmed">
          基于 Tailscale 开源的 <strong>tailcat</strong>（免账号、WireGuard 端到端加密），可同时分享给多位协作者。
          <strong>每人独立地址、独立配额、独立隔离目录，互不可见且可单独撤销</strong>，绝不暴露星序主界面或其他项目。
        </Text>

        {errorMsg && (
          <Alert color="red" variant="light" radius="md">
            <Text size="xs">{errorMsg}</Text>
          </Alert>
        )}

        {loading && !tailcat && shares.length === 0 ? (
          <Group justify="center" py="lg">
            <Loader size="sm" />
            <Text size="xs" c="dimmed">正在检测本机 tailcat 环境与在线分享通道…</Text>
          </Group>
        ) : (
          <>
            {/* Top Mode Switcher when there is at least 1 active share */}
            {shares.length > 0 && (
              <div className="bot-share-toolbar">
                <Group gap={8}>
                  <Text size="xs" fw={600}>
                    {showCreateForm
                      ? `为新协作者创建独立通道（当前已有 ${shares.length} 路在线）`
                      : `已开启的点对点通道（${shares.length}）`}
                  </Text>
                  {!showCreateForm && (
                    <button
                      type="button"
                      className="bot-icon-btn"
                      title="刷新调用次数与任务"
                      aria-label="刷新分享状态"
                      onClick={() => void loadState(false, false)}
                    >
                      <IconRefresh size={14} />
                    </button>
                  )}
                </Group>
                <Group gap={6}>
                  {showCreateForm ? (
                    <Button
                      size="xs"
                      variant="light"
                      color="gray"
                      leftSection={<IconArrowLeft size={13} />}
                      onClick={() => setViewMode('list')}
                      disabled={starting}
                    >
                      返回在线列表（{shares.length}）
                    </Button>
                  ) : (
                    <>
                      {shares.length > 1 && (
                        <Button
                          size="xs"
                          color="red"
                          variant="subtle"
                          loading={stoppingAll}
                          onClick={() => void handleStopAllShares()}
                        >
                          全部停止
                        </Button>
                      )}
                      <Button
                        size="xs"
                        color="indigo"
                        leftSection={<IconPlus size={13} />}
                        onClick={() => {
                          setErrorMsg(null)
                          setViewMode('create')
                        }}
                      >
                        分享给新的人
                      </Button>
                    </>
                  )}
                </Group>
              </div>
            )}

            {showCreateForm ? (
              /* Create New Point-to-Point Share Form */
              <Stack gap="md">
                {tailcat && !tailcat.installed && (
                  <Alert color="indigo" variant="light" radius="md">
                    <Group justify="space-between" align="center" gap="sm" wrap="wrap">
                      <div style={{ flex: 1, minWidth: 220 }}>
                        <Text size="xs" fw={600}>本机尚未检测到 tailcat</Text>
                        <Text size="xs" c="dimmed" mt={2}>
                          点击右侧一键从 Tailscale 官方 GitHub Releases 下载并安装到星序本地目录（免账号、无需管理员权限）；也可手动执行{' '}
                          <code>scoop install tailcat</code> 或 <code>brew install tailcat</code>。
                        </Text>
                      </div>
                      <Button
                        size="xs"
                        color="indigo"
                        leftSection={<IconDownload size={14} />}
                        loading={installing}
                        onClick={() => void handleInstallTailcat()}
                      >
                        自动安装 tailcat
                      </Button>
                    </Group>
                  </Alert>
                )}

                {tailcat?.installed && (
                  <Group gap={8}>
                    <Badge size="xs" color="teal" variant="light" leftSection={<IconShieldCheck size={12} />}>
                      tailcat 已就绪
                    </Badge>
                    <Text size="xs" c="dimmed" ff="monospace" truncate style={{ maxWidth: 480 }} title={tailcat.path}>
                      {tailcat.version ? `${tailcat.version} · ` : ''}{tailcat.path}
                    </Text>
                  </Group>
                )}

                <TextInput
                  size="xs"
                  label="分享给谁（接收人标识）"
                  description="每位接收人都会获得独立的 Tailcat 地址与隔离会话，互不影响"
                  placeholder="例如：张三、前端小王、产品经理（留空将自动编号为 访客 #N）"
                  leftSection={<IconUser size={14} />}
                  value={recipient}
                  onChange={(e) => setRecipient(e.currentTarget.value)}
                  disabled={starting}
                  data-autofocus
                />

                {/* Security Mode */}
                <div>
                  <Text size="xs" fw={600} mb={6}>该通道的安全与审批档位</Text>
                  <div className="bot-share-sec-grid">
                    {SECURITY_OPTIONS.map((opt) => {
                      const selected = securityMode === opt.value
                      return (
                        <button
                          key={opt.value}
                          type="button"
                          className={`bot-share-sec-card${selected ? ' is-selected' : ''}`}
                          aria-pressed={selected}
                          onClick={() => setSecurityMode(opt.value)}
                        >
                          <div className="bot-share-sec-head">
                            <span>{opt.title}</span>
                            {opt.badge && <span className="bot-badge is-blue">{opt.badge}</span>}
                          </div>
                          <div className="bot-share-sec-desc">{opt.desc}</div>
                        </button>
                      )
                    })}
                  </div>
                </div>

                {/* TTL & Max Calls */}
                <div className="bot-share-option-row">
                  <div>
                    <Text size="xs" fw={600} mb={6}>有效期</Text>
                    <div className="bot-share-chips">
                      {TTL_OPTIONS.map((opt) => (
                        <button
                          key={opt.value}
                          type="button"
                          className={`bot-share-chip${ttlMinutes === opt.value ? ' is-selected' : ''}`}
                          onClick={() => setTtlMinutes(opt.value)}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div>
                    <Text size="xs" fw={600} mb={6}>调用次数上限</Text>
                    <div className="bot-share-chips">
                      {MAX_CALLS_OPTIONS.map((opt) => (
                        <button
                          key={opt.value}
                          type="button"
                          className={`bot-share-chip${maxCalls === opt.value ? ' is-selected' : ''}`}
                          onClick={() => setMaxCalls(opt.value)}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </div>
                </div>

                <Switch
                  size="xs"
                  checked={allowFiles}
                  onChange={(e) => setAllowFiles(e.currentTarget.checked)}
                  label="允许对方 Agent 上传素材与读取本次隔离目录产物（严格限制在该通道专属 inbox/ 与任务 output/ 内）"
                />

                <TextInput
                  size="xs"
                  label="给对方看的备注（可选）"
                  placeholder="例如：仅用于本周接口联调，有问题直接找我"
                  value={note}
                  onChange={(e) => setNote(e.currentTarget.value)}
                  disabled={starting}
                />

                <Group justify="flex-end" gap="sm" mt={4}>
                  <Button
                    variant="subtle"
                    color="gray"
                    size="xs"
                    onClick={() => (shares.length > 0 ? setViewMode('list') : onClose())}
                    disabled={starting}
                  >
                    {shares.length > 0 ? '返回列表' : '取消'}
                  </Button>
                  <Button
                    size="xs"
                    color="indigo"
                    leftSection={<IconShare size={14} />}
                    loading={starting}
                    disabled={Boolean(tailcat && !tailcat.installed)}
                    onClick={() => void handleStartShare()}
                  >
                    生成专属分享并复制提示词
                  </Button>
                </Group>
              </Stack>
            ) : (
              /* Active P2P Shares List + Selected Share Details */
              <Stack gap="sm">
                <div className="bot-share-peer-list" role="list" aria-label="点对点分享对象列表">
                  {shares.map((item) => {
                    const isSelected = selectedShare?.id === item.id
                    const label = item.recipient || item.id
                    const promptKey = `prompt:${item.id}`
                    return (
                      <div
                        key={item.id}
                        role="listitem"
                        className={`bot-share-peer-card${isSelected ? ' is-selected' : ''}`}
                      >
                        <button
                          type="button"
                          className="bot-share-peer-main"
                          aria-pressed={isSelected}
                          onClick={() => setSelectedShareId(item.id)}
                        >
                          <div className="bot-share-peer-title-row">
                            <span className="bot-status-dot is-running" aria-hidden="true" />
                            <span className="bot-share-peer-name">{label}</span>
                            <code className="bot-share-peer-addr">{shortTailcatAddr(item.address)}</code>
                          </div>
                          <div className="bot-share-live-tags">
                            <Badge size="xs" variant="light" color="indigo">
                              {securityModeLabel(item.security_mode)}
                            </Badge>
                            <Badge size="xs" variant="light" color="gray">
                              已调用 {item.call_count}{item.max_calls > 0 ? ` / ${item.max_calls}` : '（不限）'}
                            </Badge>
                            <Badge size="xs" variant="light" color="teal">
                              {formatExpiryLabel(item.expires_at)}
                            </Badge>
                            {item.allow_files && (
                              <Badge size="xs" variant="outline" color="blue">
                                隔离文件
                              </Badge>
                            )}
                            {item.jobs?.length > 0 && (
                              <Badge size="xs" variant="light" color="violet">
                                {item.jobs.length} 个任务
                              </Badge>
                            )}
                          </div>
                        </button>
                        <div className="bot-share-peer-actions">
                          <Button
                            size="compact-xs"
                            variant={copiedKey === promptKey ? 'filled' : 'light'}
                            color={copiedKey === promptKey ? 'teal' : 'indigo'}
                            leftSection={copiedKey === promptKey ? <IconCheck size={12} /> : <IconCopy size={12} />}
                            onClick={() =>
                              void handleCopy(
                                promptKey,
                                item.agent_prompt,
                                `已复制发给「${label}」的专属提示词`,
                              )
                            }
                          >
                            {copiedKey === promptKey ? '已复制' : '复制提示词'}
                          </Button>
                          <Button
                            size="compact-xs"
                            variant="subtle"
                            color="red"
                            leftSection={<IconPlayerStop size={12} />}
                            loading={stoppingShareId === item.id}
                            disabled={Boolean(stoppingShareId && stoppingShareId !== item.id) || stoppingAll}
                            aria-label={`停止 ${label} 的分享`}
                            onClick={() => void handleStopOneShare(item)}
                          >
                            停止
                          </Button>
                        </div>
                      </div>
                    )
                  })}
                </div>

                {selectedShare && (
                  <Stack gap="sm">
                    <div className="bot-share-live-bar">
                      <div className="bot-share-live-meta">
                        <div className="bot-share-live-row">
                          <Badge size="xs" color="teal" variant="filled">
                            {selectedShare.recipient || selectedShare.id}
                          </Badge>
                          <code className="bot-share-addr">{selectedShare.address}</code>
                          <button
                            type="button"
                            className="bot-icon-btn"
                            title="复制 Tailcat 地址"
                            aria-label="复制 Tailcat 地址"
                            onClick={() =>
                              void handleCopy(
                                `addr:${selectedShare.id}`,
                                selectedShare.address,
                                '已复制 Tailcat 地址',
                              )
                            }
                          >
                            {copiedKey === `addr:${selectedShare.id}` ? <IconCheck size={13} /> : <IconCopy size={13} />}
                          </button>
                        </div>
                        {selectedShare.note && (
                          <Text size="xs" c="dimmed">
                            备注：{selectedShare.note}
                          </Text>
                        )}
                      </div>
                    </div>

                    {/* Hero Prompt Box for Selected Recipient */}
                    <div className="bot-share-prompt-card">
                      <div className="bot-share-prompt-head">
                        <div>
                          <Text size="sm" fw={600}>
                            发给「{selectedShare.recipient || selectedShare.id}」的专属提示词
                          </Text>
                          <Text size="xs" c="dimmed">
                            此提示词仅绑定该独立地址，对方粘贴进自己的 Agent（Claude Code / Codex / Cursor / Antigravity 等）即可接入
                          </Text>
                        </div>
                        <Button
                          size="xs"
                          color={copiedKey === `prompt:${selectedShare.id}` ? 'teal' : 'indigo'}
                          leftSection={
                            copiedKey === `prompt:${selectedShare.id}` ? <IconCheck size={14} /> : <IconCopy size={14} />
                          }
                          onClick={() =>
                            void handleCopy(
                              `prompt:${selectedShare.id}`,
                              selectedShare.agent_prompt,
                              `已复制发给「${selectedShare.recipient || selectedShare.id}」的专属提示词`,
                            )
                          }
                        >
                          {copiedKey === `prompt:${selectedShare.id}` ? '已复制提示词' : '复制提示词'}
                        </Button>
                      </div>
                      <textarea
                        readOnly
                        className="bot-share-prompt-preview"
                        rows={9}
                        value={selectedShare.agent_prompt}
                        onFocus={(e) => e.currentTarget.select()}
                        aria-label="发给别人的分享提示词"
                      />
                    </div>

                    {/* Quick CLI commands */}
                    <details className="bot-share-shortcuts">
                      <summary className="bot-share-shortcuts-toggle">查看单行 MCP / 端口转发命令</summary>
                      <Stack gap={6} mt={8}>
                        <div className="bot-share-cmd-row">
                          <span className="bot-share-cmd-label">Claude Code</span>
                          <code>{selectedShare.mcp_claude_cmd}</code>
                          <button
                            type="button"
                            className="bot-icon-btn"
                            aria-label="复制 Claude Code 命令"
                            onClick={() =>
                              void handleCopy(
                                `claude:${selectedShare.id}`,
                                selectedShare.mcp_claude_cmd,
                                '已复制 Claude Code MCP 命令',
                              )
                            }
                          >
                            {copiedKey === `claude:${selectedShare.id}` ? <IconCheck size={13} /> : <IconCopy size={13} />}
                          </button>
                        </div>
                        <div className="bot-share-cmd-row">
                          <span className="bot-share-cmd-label">Codex</span>
                          <code>{selectedShare.mcp_codex_cmd}</code>
                          <button
                            type="button"
                            className="bot-icon-btn"
                            aria-label="复制 Codex 命令"
                            onClick={() =>
                              void handleCopy(
                                `codex:${selectedShare.id}`,
                                selectedShare.mcp_codex_cmd,
                                '已复制 Codex MCP 命令',
                              )
                            }
                          >
                            {copiedKey === `codex:${selectedShare.id}` ? <IconCheck size={13} /> : <IconCopy size={13} />}
                          </button>
                        </div>
                        <div className="bot-share-cmd-row">
                          <span className="bot-share-cmd-label">HTTP 转发</span>
                          <code>{selectedShare.http_forward_cmd}</code>
                          <button
                            type="button"
                            className="bot-icon-btn"
                            aria-label="复制 HTTP 转发命令"
                            onClick={() =>
                              void handleCopy(
                                `http:${selectedShare.id}`,
                                selectedShare.http_forward_cmd,
                                '已复制 HTTP 转发命令',
                              )
                            }
                          >
                            {copiedKey === `http:${selectedShare.id}` ? <IconCheck size={13} /> : <IconCopy size={13} />}
                          </button>
                        </div>
                      </Stack>
                    </details>

                    {/* Recent guest jobs strictly belonging to this recipient's share */}
                    {selectedShare.jobs && selectedShare.jobs.length > 0 && (
                      <div className="bot-share-jobs-box">
                        <Text size="xs" fw={600} mb={6}>
                          「{selectedShare.recipient || selectedShare.id}」发来的访客任务（{selectedShare.jobs.length}）
                        </Text>
                        <Stack gap={4}>
                          {selectedShare.jobs.slice(0, 6).map((job) => (
                            <div key={job.job_id} className="bot-share-job-row">
                              <div style={{ minWidth: 0, flex: 1 }}>
                                <Text size="xs" fw={500} truncate>{job.title}</Text>
                                <Text size="xs" c="dimmed" ff="monospace">{job.job_id}</Text>
                              </div>
                              <Badge
                                size="xs"
                                variant="light"
                                color={
                                  job.status === 'waiting_approval'
                                    ? 'orange'
                                    : job.status === 'running'
                                      ? 'blue'
                                      : job.status === 'error'
                                        ? 'red'
                                        : 'teal'
                                }
                              >
                                {job.status === 'waiting_approval'
                                  ? '待你审批'
                                  : job.status === 'running'
                                    ? '运行中'
                                    : job.status === 'error'
                                      ? '出错'
                                      : '已完成'}
                              </Badge>
                              {onOpenSession && (
                                <button
                                  type="button"
                                  className="bot-icon-btn"
                                  title="打开该任务会话查看或审批"
                                  aria-label={`打开任务 ${job.job_id}`}
                                  onClick={() => {
                                    onClose()
                                    onOpenSession(job.agent_id, job.session_id)
                                  }}
                                >
                                  <IconExternalLink size={13} />
                                </button>
                              )}
                            </div>
                          ))}
                        </Stack>
                      </div>
                    )}
                  </Stack>
                )}
              </Stack>
            )}
          </>
        )}
      </Stack>
    </Modal>
  )
}
