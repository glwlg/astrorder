import { useEffect, useMemo, useState } from 'react'
import { Badge, Button, Divider, Group, Modal, Paper, Stack, Text, TextInput } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconCheck,
  IconCopy,
  IconDeviceLaptop,
  IconDownload,
  IconMicrophone,
  IconRefresh,
  IconWifi,
} from '@tabler/icons-react'
import { api } from '../../api/client'
import {
  buildCompanionDownloadUrl,
  buildCompanionPairingCode,
  useAudioCompanionStore,
} from '../../domain/audioCompanions'

export interface AudioCompanionModalProps {
  opened: boolean
  onClose: () => void
  selectedMeetingCompanionId: string
  onSelectMeetingCompanion: (id: string) => void
}

export function AudioCompanionModal({
  opened,
  onClose,
  selectedMeetingCompanionId,
  onSelectMeetingCompanion,
}: AudioCompanionModalProps) {
  const companions = useAudioCompanionStore((s) => s.companions)
  const binaryAvailable = useAudioCompanionStore((s) => s.binaryAvailable)
  const loading = useAudioCompanionStore((s) => s.loading)
  const refresh = useAudioCompanionStore((s) => s.refresh)
  const preferredVoiceCompanionId = useAudioCompanionStore((s) => s.preferredVoiceCompanionId)
  const setPreferredVoiceCompanionId = useAudioCompanionStore((s) => s.setPreferredVoiceCompanionId)

  const [serverUrl, setServerUrl] = useState('')
  const [token, setToken] = useState('')
  const [deviceLabel, setDeviceLabel] = useState('公司笔记本')
  const [copied, setCopied] = useState(false)

  useEffect(() => {
    if (!opened) return
    void refresh()
    let cancelled = false
    void api
      .getNetworkConfig()
      .then((cfg) => {
        if (cancelled) return
        const preferredUrl =
          cfg.public_url?.trim() ||
          (cfg.local_ip?.trim() ? `http://${cfg.local_ip.trim()}:${cfg.port || 30001}` : '') ||
          window.location.origin
        setServerUrl((prev) => prev || preferredUrl)
        if (cfg.token?.trim()) {
          setToken(cfg.token.trim())
        }
      })
      .catch(() => {
        if (cancelled) return
        setServerUrl((prev) => prev || window.location.origin)
        try {
          const stored = localStorage.getItem('astrorder:token') || ''
          if (stored) setToken(stored)
        } catch {}
      })
    return () => {
      cancelled = true
    }
  }, [opened, refresh])

  const pairingCode = useMemo(
    () => buildCompanionPairingCode(serverUrl, token, deviceLabel),
    [deviceLabel, serverUrl, token],
  )
  const downloadHref = useMemo(() => buildCompanionDownloadUrl(token || undefined), [token])
  const isLoopbackUrl = /^https?:\/\/(127\.0\.0\.1|localhost|\[::1\])(?::|\/|$)/i.test(serverUrl.trim())

  const handleCopyPairing = async () => {
    if (!pairingCode) {
      notifications.show({ color: 'yellow', message: '请先填写星序服务地址与访问令牌' })
      return
    }
    try {
      await navigator.clipboard.writeText(pairingCode)
      setCopied(true)
      notifications.show({
        color: 'teal',
        message: '已复制配对口令，在公司笔记本的音频伴侣设置页粘贴即可自动连接',
      })
      window.setTimeout(() => setCopied(false), 2000)
    } catch {
      notifications.show({ color: 'red', message: '复制失败，请手动复制或检查剪贴板权限' })
    }
  }

  return (
    <Modal
      opened={opened}
      onClose={onClose}
      title="远程音频伴侣（RDP 跨机采音）"
      size="lg"
      centered
      withinPortal
    >
      <Stack gap="md">
        <Text size="xs" c="dimmed">
          在公司笔记本上开机静默运行轻量伴侣程序后，可直接在家里台式机的星序（RDP 内）一键遥控笔记本进行原生 WASAPI 双轨录音（本地麦克风 + 笔记本系统声音）及对话语音输入，无需切出远程桌面。
        </Text>

        {/* Online companions section */}
        <Stack gap="xs">
          <Group justify="space-between" align="center">
            <Text size="sm" fw={600}>
              在线设备（{companions.length}）
            </Text>
            <Button
              size="compact-xs"
              variant="subtle"
              color="gray"
              leftSection={<IconRefresh size={13} />}
              loading={loading}
              onClick={() => void refresh()}
            >
              刷新
            </Button>
          </Group>

          {companions.length === 0 ? (
            <Paper withBorder p="sm" radius="md" style={{ background: 'var(--mantine-color-gray-0)' }}>
              <Group gap="xs" align="center">
                <IconWifi size={16} color="var(--mantine-color-gray-6)" />
                <Text size="xs" c="dimmed">
                  暂无在线音频伴侣。在公司笔记本下载并运行 astrorder-companion.exe 完成配对后会自动出现在这里。
                </Text>
              </Group>
            </Paper>
          ) : (
            companions.map((comp) => {
              const isMeetingTarget = selectedMeetingCompanionId === comp.id
              const isVoiceTarget = preferredVoiceCompanionId === comp.id
              return (
                <Paper key={comp.id} withBorder p="sm" radius="md">
                  <Group justify="space-between" align="flex-start" wrap="wrap" gap="xs">
                    <Group gap="xs" align="center">
                      <IconDeviceLaptop size={18} />
                      <div>
                        <Group gap={6} align="center">
                          <Text size="sm" fw={600}>
                            {comp.name}
                          </Text>
                          <Badge size="xs" color={comp.capturing ? 'red' : 'teal'} variant="light">
                            {comp.capturing ? '采音中' : '在线待命'}
                          </Badge>
                          {comp.system_audio_supported && (
                            <Badge size="xs" color="indigo" variant="outline">
                              WASAPI 双轨
                            </Badge>
                          )}
                        </Group>
                        <Text size="xs" c="dimmed">
                          {[comp.hostname, comp.platform, comp.version ? `v${comp.version}` : '']
                            .filter(Boolean)
                            .join(' · ')}
                        </Text>
                      </div>
                    </Group>

                    <Group gap={6}>
                      <Button
                        size="compact-xs"
                        variant={isMeetingTarget ? 'filled' : 'light'}
                        color={isMeetingTarget ? 'indigo' : 'gray'}
                        onClick={() => {
                          onSelectMeetingCompanion(isMeetingTarget ? '' : comp.id)
                          notifications.show({
                            color: 'teal',
                            message: isMeetingTarget
                              ? '会议录音已切回本机设备'
                              : `会议录音默认声源已切换为「${comp.name}」`,
                          })
                        }}
                      >
                        {isMeetingTarget ? '当前会议声源 ✓' : '设为会议声源'}
                      </Button>
                      <Button
                        size="compact-xs"
                        variant={isVoiceTarget ? 'filled' : 'light'}
                        color={isVoiceTarget ? 'teal' : 'gray'}
                        leftSection={<IconMicrophone size={12} />}
                        onClick={() => {
                          setPreferredVoiceCompanionId(isVoiceTarget ? '' : comp.id)
                          notifications.show({
                            color: 'teal',
                            message: isVoiceTarget
                              ? '对话语音输入已恢复自动模式（本机无麦时自动使用在线伴侣）'
                              : `对话语音输入已指定优先使用「${comp.name}」麦克风`,
                          })
                        }}
                      >
                        {isVoiceTarget ? '语音输入优先 ✓' : '设为语音输入麦'}
                      </Button>
                    </Group>
                  </Group>
                </Paper>
              )
            })
          )}
        </Stack>

        <Divider label="在公司笔记本上安装与配对" labelPosition="left" />

        <Stack gap="xs">
          <Group justify="space-between" align="center" wrap="wrap" gap="xs">
            <Text size="xs" c="dimmed">
              1. 在公司笔记本下载并运行单文件托盘程序（支持一键开启 Windows 开机自启）：
            </Text>
            <Button
              component="a"
              href={downloadHref}
              download="astrorder-companion.exe"
              size="xs"
              variant="light"
              color="indigo"
              leftSection={<IconDownload size={14} />}
              disabled={!binaryAvailable}
            >
              {binaryAvailable ? '下载 astrorder-companion.exe' : '伴侣程序尚未随服务端构建'}
            </Button>
          </Group>

          <Text size="xs" c="dimmed">
            2. 核对公司笔记本可访问到的星序服务地址（如公网域名 / Tailscale / 局域网地址），点击复制配对口令并粘贴到伴侣设置页：
          </Text>

          <Group grow align="flex-start" gap="xs">
            <TextInput
              size="xs"
              label="星序服务地址（笔记本可访问）"
              placeholder="例如 https://astrorder.example.com"
              value={serverUrl}
              onChange={(e) => setServerUrl(e.currentTarget.value)}
            />
            <TextInput
              size="xs"
              label="设备显示名称"
              placeholder="公司笔记本"
              value={deviceLabel}
              onChange={(e) => setDeviceLabel(e.currentTarget.value)}
            />
          </Group>

          {isLoopbackUrl && (
            <Text size="xs" c="orange">
              当前地址是 127.0.0.1，仅本机可达；请改为你在公司笔记本浏览器平时打开星序的域名或 IP 地址后再复制配对口令。
            </Text>
          )}

          <Group justify="space-between" align="center" mt={4}>
            <Text size="xs" c="dimmed">
              3. 配对成功后，回到当前星序页面直接点击「开始实时录制」即可。
            </Text>
            <Button
              size="xs"
              leftSection={copied ? <IconCheck size={14} /> : <IconCopy size={14} />}
              onClick={() => void handleCopyPairing()}
              disabled={!pairingCode}
            >
              {copied ? '已复制配对口令' : '复制一键配对口令'}
            </Button>
          </Group>
        </Stack>
      </Stack>
    </Modal>
  )
}
