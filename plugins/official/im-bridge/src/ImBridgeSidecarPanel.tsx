import { Alert, Badge, Button, Group, SegmentedControl, Select, Stack, Text, Textarea, TextInput } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import type { AstrorderPluginContext, Session } from '@astrorder/sdk'
import { useCallback, useEffect, useState } from 'react'
import type { ImBridgeApi } from './api'
import { ChannelHubIcon, RefreshIcon, SendIcon } from './icons'
import type { OverviewResponse } from './types'

interface SidecarProps {
  ctx: AstrorderPluginContext
  api: ImBridgeApi
  session?: Session | null
}

export function ImBridgeSidecarPanel({ api, session }: SidecarProps) {
  const [overview, setOverview] = useState<OverviewResponse | null>(null)
  const [mode, setMode] = useState<'auto' | 'text'>('auto')
  const [channel, setChannel] = useState('')
  const [filePath, setFilePath] = useState('')
  const [text, setText] = useState('')
  const [caption, setCaption] = useState('')
  const [sending, setSending] = useState(false)
  const [hint, setHint] = useState<string | null>(null)

  const refresh = useCallback(async () => {
    try {
      setOverview(await api.getOverview())
    } catch {
      // ignore
    }
  }, [api])

  useEffect(() => {
    void refresh()
  }, [refresh])

  const handleSend = async () => {
    setSending(true)
    setHint(null)
    try {
      const res = await api.send({
        channel: channel || undefined,
        kind: mode === 'text' ? 'text' : 'auto',
        file_path: mode === 'auto' ? filePath.trim() || undefined : undefined,
        text: mode === 'text' ? text.trim() || undefined : undefined,
        caption: mode === 'auto' ? caption.trim() || undefined : undefined,
        workspace: session?.workspace || undefined,
        connection_id: session?.connection_id || undefined,
        session_id: session?.id || undefined,
        agent_id: session?.agent_id || undefined,
        queue_on_miss: true,
      })
      if (res.ok) {
        notifications.show({ color: 'teal', title: '已发送到手机', message: '消息/文件已送达目标通道' })
      } else if (res.queued) {
        setHint(res.hint || '已加入微信待发队列，在微信给机器人发一条消息后立即自动补发。')
      } else {
        setHint(res.deliveries.find((d) => d.error)?.error || '发送失败')
      }
      void refresh()
    } catch (err) {
      setHint(err instanceof Error ? err.message : String(err))
    } finally {
      setSending(false)
    }
  }

  return (
    <div className="imb-sidecar">
      <Group justify="space-between">
        <Group gap={6}>
          <ChannelHubIcon size={16} />
          <Text fw={600} size="sm">消息通道快捷发送</Text>
        </Group>
        <Button size="compact-xs" variant="default" leftSection={<RefreshIcon size={12} />} onClick={() => void refresh()}>
          刷新
        </Button>
      </Group>

      <Group gap={6} wrap="wrap">
        {(overview?.channels || []).map((ch) => (
          <Badge key={ch.channel} size="xs" variant="light" color={ch.state === 'connected' ? 'teal' : ch.state === 'error' ? 'red' : 'gray'}>
            {ch.channel === 'wechat' ? '微信' : ch.channel === 'dingtalk' ? '钉钉' : 'TG'}: {ch.state === 'connected' ? '在线' : ch.state}
          </Badge>
        ))}
      </Group>

      <Text size="xs" c="dimmed">
        提示：打开任意图片/文件时也可直接点击顶部「发送」图标，或在聊天中长按图片/文件一键发到微信/钉钉/Telegram。
      </Text>

      <SegmentedControl
        size="xs"
        value={mode}
        onChange={(v) => setMode(v as 'auto' | 'text')}
        data={[
          { value: 'auto', label: '发图片 / 文件' },
          { value: 'text', label: '发文字消息' },
        ]}
      />

      <Stack gap="xs">
        <Select
          size="xs"
          label="目标通道"
          value={channel}
          onChange={(v) => setChannel(v || '')}
          data={[
            { value: '', label: '默认通道' },
            { value: 'wechat', label: '微信（iLink Bot）' },
            { value: 'dingtalk', label: '钉钉' },
            { value: 'telegram', label: 'Telegram' },
            { value: 'all', label: '全部已连通道' },
          ]}
        />
        {mode === 'auto' ? (
          <>
            <TextInput
              size="xs"
              label="工作区文件路径（自动识别图片或文件）"
              placeholder="如 dist/preview.png 或 docs/report.pdf"
              value={filePath}
              onChange={(e) => setFilePath(e.currentTarget.value)}
            />
            <TextInput
              size="xs"
              label="附带说明（可选）"
              value={caption}
              onChange={(e) => setCaption(e.currentTarget.value)}
            />
          </>
        ) : (
          <Textarea
            size="xs"
            label="消息内容"
            minRows={3}
            placeholder="输入要发送到手机的文字..."
            value={text}
            onChange={(e) => setText(e.currentTarget.value)}
          />
        )}
        <Button size="xs" color="teal" leftSection={<SendIcon size={13} />} loading={sending} onClick={() => void handleSend()}>
          立即发送
        </Button>
      </Stack>

      {hint && (
        <Alert color="yellow" variant="light" title="提示">
          <Text size="xs">{hint}</Text>
        </Alert>
      )}
    </div>
  )
}
