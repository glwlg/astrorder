import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { BotSummary } from '../../api/client'
import type { Session } from '../../domain/types'
import {
  botDeliverablesApi,
  type BotDeliverableItem,
  type BotJobDeliverablesResponse,
} from './botDeliverablesApi'
import { BotDeliverablesCard } from './BotDeliverablesCard'

const videoBot: BotSummary = {
  id: 'bot_video1',
  slug: 'video-studio',
  name: '视频制作师',
  description: '2K 宣传片制作 Bot',
  icon: 'video',
  workspace: '/home/user/workspace/video',
  connection_id: 'ssh-remote-1',
  default_agent_id: 'ssh-antigravity-ssh-remote-1',
  created_at: '2026-11-30T00:00:00Z',
  updated_at: '2026-11-30T00:00:00Z',
  has_agents_md: true,
  skills: [],
  session_count: 1,
  running_count: 0,
}

const publisherBot: BotSummary = {
  ...videoBot,
  id: 'bot_pub1',
  slug: 'social-publisher',
  name: '自媒体双平台发布专员',
  description: '负责抖音与小红书双平台发布与查重',
  workspace: '/home/user/workspace/social',
}

const sampleSession: Session = {
  id: 'sess-video-1',
  agent_id: 'ssh-antigravity-ssh-remote-1',
  title: 'four-way-mobile-ai-video',
  workspace: '/home/user/workspace/video',
  connection_id: 'ssh-remote-1',
  status: 'idle',
  updated_at: '2026-11-30T10:00:00Z',
} as Session

const sampleDeliverables: BotDeliverableItem[] = [
  {
    name: 'four-way-final.mp4',
    path: '/home/user/workspace/video/output/job-1/four-way-final.mp4',
    relative_path: 'output/job-1/four-way-final.mp4',
    size: 42_000_000,
    kind: 'video',
    mime: 'video/mp4',
    raw_url:
      '/api/v1/files/raw?connection_id=ssh-remote-1&path=%2Fhome%2Fuser%2Fworkspace%2Fvideo%2Foutput%2Fjob-1%2Ffour-way-final.mp4',
  },
  {
    name: 'poster.jpg',
    path: '/home/user/workspace/video/output/job-1/poster.jpg',
    relative_path: 'output/job-1/poster.jpg',
    size: 380_000,
    kind: 'image',
    mime: 'image/jpeg',
    raw_url:
      '/api/v1/files/raw?connection_id=ssh-remote-1&path=%2Fhome%2Fuser%2Fworkspace%2Fvideo%2Foutput%2Fjob-1%2Fposter.jpg',
  },
  {
    name: 'captions.srt',
    path: '/home/user/workspace/video/output/job-1/captions.srt',
    relative_path: 'output/job-1/captions.srt',
    size: 4_200,
    kind: 'subtitle',
    mime: 'application/x-subrip',
    raw_url:
      '/api/v1/files/raw?connection_id=ssh-remote-1&path=%2Fhome%2Fuser%2Fworkspace%2Fvideo%2Foutput%2Fjob-1%2Fcaptions.srt',
  },
  {
    name: 'TREATMENT.md',
    path: '/home/user/workspace/video/output/job-1/TREATMENT.md',
    relative_path: 'output/job-1/TREATMENT.md',
    size: 8_192,
    kind: 'document',
    mime: 'text/markdown; charset=utf-8',
    raw_url:
      '/api/v1/files/raw?connection_id=ssh-remote-1&path=%2Fhome%2Fuser%2Fworkspace%2Fvideo%2Foutput%2Fjob-1%2FTREATMENT.md',
  },
  {
    name: 'CREDITS.txt',
    path: '/home/user/workspace/video/output/job-1/CREDITS.txt',
    relative_path: 'output/job-1/CREDITS.txt',
    size: 512,
    kind: 'document',
    mime: 'text/plain; charset=utf-8',
    raw_url:
      '/api/v1/files/raw?connection_id=ssh-remote-1&path=%2Fhome%2Fuser%2Fworkspace%2Fvideo%2Foutput%2Fjob-1%2FCREDITS.txt',
  },
]

function renderCard(props?: Partial<React.ComponentProps<typeof BotDeliverablesCard>>) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <MantineProvider>
        <BotDeliverablesCard
          bot={videoBot}
          jobId="job-1"
          session={sampleSession}
          otherBots={[publisherBot]}
          {...props}
        />
      </MantineProvider>
    </QueryClientProvider>,
  )
}

describe('BotDeliverablesCard', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  afterEach(() => {
    cleanup()
  })

  it('renders inline video preview with poster, image thumbnails, docs, copy-path, sidecar open, and Bot relay dropdown', async () => {
    const resp: BotJobDeliverablesResponse = {
      job_id: 'job-1',
      output_dir: '/home/user/workspace/video/output/job-1',
      items: sampleDeliverables,
    }
    const listSpy = vi.spyOn(botDeliverablesApi, 'listJobDeliverables').mockResolvedValue(resp)
    const writeTextSpy = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextSpy },
      configurable: true,
    })

    const onOpenInSidecar = vi.fn()
    const onRelayToBot = vi.fn()

    renderCard({ onOpenInSidecar, onRelayToBot })

    await waitFor(() => {
      expect(listSpy).toHaveBeenCalledWith('bot_video1', 'job-1', {
        sessionId: 'sess-video-1',
        agentId: 'ssh-antigravity-ssh-remote-1',
      })
    })

    // 1. Inline HTML5 <video controls> with remote connection_id raw_url and matched poster
    const videoEl = (await screen.findByLabelText('视频预览 four-way-final.mp4')) as HTMLVideoElement
    expect(videoEl.tagName).toBe('VIDEO')
    expect(videoEl.controls).toBe(true)
    expect(videoEl.getAttribute('src')).toContain('/api/v1/files/raw')
    expect(videoEl.getAttribute('src')).toContain('connection_id=ssh-remote-1')
    expect(videoEl.getAttribute('poster')).toContain('poster.jpg')

    // 2. Poster image thumbnail & document/subtitle rows
    const posterImg = screen.getByAltText('poster.jpg') as HTMLImageElement
    expect(posterImg.getAttribute('src')).toContain('poster.jpg')
    expect(screen.getByText('captions.srt')).toBeInTheDocument()
    expect(screen.getByText('TREATMENT.md')).toBeInTheDocument()
    expect(screen.getByText('CREDITS.txt')).toBeInTheDocument()

    // 3. Copy path action
    fireEvent.click(screen.getByRole('button', { name: '复制路径 TREATMENT.md' }))
    await waitFor(() => {
      expect(writeTextSpy).toHaveBeenCalledWith(
        '/home/user/workspace/video/output/job-1/TREATMENT.md',
      )
    })

    // 4. Open in sidecar action
    fireEvent.click(screen.getByRole('button', { name: '在侧边栏打开 four-way-final.mp4' }))
    expect(onOpenInSidecar).toHaveBeenCalledWith(sampleDeliverables[0])

    // 5. One-click "接力给其他 Bot" dropdown
    fireEvent.click(screen.getByRole('button', { name: /接力给其他 Bot/ }))
    const relayMenuItem = await screen.findByRole('menuitem', { name: /自媒体双平台发布专员/ })
    fireEvent.click(relayMenuItem)

    expect(onRelayToBot).toHaveBeenCalledWith(
      publisherBot,
      sampleDeliverables,
      '/home/user/workspace/video/output/job-1',
    )
  })

  it('shows a clean empty state when no deliverables exist yet', async () => {
    vi.spyOn(botDeliverablesApi, 'listJobDeliverables').mockResolvedValue({
      job_id: 'job-empty',
      output_dir: '/home/user/workspace/video/output/job-empty',
      items: [],
    })

    renderCard({ jobId: 'job-empty' })

    expect(await screen.findByText(/当前任务目录暂无已发现的交付产物/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /接力给其他 Bot/ })).not.toBeInTheDocument()
  })
})
