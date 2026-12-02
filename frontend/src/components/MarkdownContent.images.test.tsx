import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import type { GroupFileReference, Session } from '../domain/types'
import { FileSourceContext } from '../features/sidecar/FileSourceContext'
import { MarkdownContent } from './MarkdownContent'

const generatedImage = '/home/fixture/.codex/generated_images/fixture-session/exec-fixture-image.png'
const session: Session = {
  id: 'image thread &1',
  agent_id: 'remote-codex',
  title: '图片测试',
  workspace: '/home/fixture/project',
  connection_id: 'wsl:Ubuntu',
  status: 'idle',
  updated_at: '2026-10-20T00:00:00Z',
}

beforeEach(() => {
  vi.spyOn(api, 'getWorkspaceRootFiles').mockResolvedValue({ root: session.workspace!, items: [] })
  vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({ existing: [] })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('Markdown filesystem images', () => {
  it.each([
    ['WSL generated image outside the project', generatedImage, session, generatedImage],
    ['SSH generated image outside the project', generatedImage, { ...session, connection_id: 'ssh:image-host' }, generatedImage],
    ['Windows absolute image', 'C:/Users/fixture/output/design.png', { ...session, connection_id: 'local', workspace: 'C:/project' }, 'C:/Users/fixture/output/design.png'],
    ['relative image', 'output/design.png', session, '/home/fixture/project/output/design.png'],
    ['image with spaces and Unicode', '/home/fixture/output/小妖 设计 #1.png', session, '/home/fixture/output/小妖 设计 #1.png'],
  ])('routes %s through the owning filesystem', (_name, path, owner, expectedPath) => {
    const onImageClick = vi.fn()
    render(<MantineProvider><MarkdownContent value={`![游戏设计图](<${path}>)`} session={owner} onImageClick={onImageClick} /></MantineProvider>)

    const src = screen.getByAltText('游戏设计图').getAttribute('src')!
    const url = new URL(src, 'http://localhost')
    expect(url.pathname).toBe('/api/v1/files/raw')
    expect(url.searchParams.get('path')).toBe(expectedPath)
    expect(url.searchParams.get('session_id')).toBe(owner.id)
    expect(url.searchParams.get('connection_id')).toBe(owner.connection_id)
    fireEvent.click(screen.getByRole('button', { name: '放大图片：游戏设计图' }))
    expect(onImageClick).toHaveBeenCalledWith(src)
  })

  it.each([
    'https://example.test/design.png',
    '/api/v1/attachments/design.png',
    '/api/v1/files/raw?path=%2Fhome%2Fimage.png&session_id=other',
  ])('preserves image URL %s', src => {
    render(<MantineProvider><MarkdownContent value={`![图片](${src})`} session={session} /></MantineProvider>)
    expect(screen.getByAltText('图片')).toHaveAttribute('src', src)
  })

  it('does not render executable or protocol-relative image URLs', () => {
    const { container } = render(<MantineProvider><MarkdownContent value={'![脚本](javascript:alert%281%29) ![外站](//example.test/design.png)'} session={session} /></MantineProvider>)
    expect(container.querySelector('img')).toBeNull()
  })

  it('renders fenced carousel blocks with local images, auth token, navigation, and gallery lightbox', () => {
    localStorage.setItem('astrorder:token', 'tok-carousel-123')
    try {
      const onGalleryClick = vi.fn()
      const carouselMd = [
        '````carousel',
        '![视图 1：Colab 算力台独立主控台](/home/luwei/.gemini/antigravity-cli/brain/d560cfff-ab30-401f-a21a-739315714ccc/stitch_01_colab_dashboard.png)',
        '<!-- slide -->',
        '![视图 2：新建 Agent 算力任务抽屉](/home/luwei/.gemini/antigravity-cli/brain/d560cfff-ab30-401f-a21a-739315714ccc/stitch_02_task_drawer_auth.png)',
        '<!-- slide -->',
        '![视图 3：星序对话工作台集成](/home/luwei/.gemini/antigravity-cli/brain/d560cfff-ab30-401f-a21a-739315714ccc/stitch_03_chat_sidecar.png)',
        '````',
      ].join('\n')

      const { container } = render(
        <MantineProvider>
          <MarkdownContent value={carouselMd} session={session} onGalleryClick={onGalleryClick} />
        </MantineProvider>,
      )

      // Must render as a carousel region rather than a raw CAROUSEL code block
      expect(container.querySelector('.md-carousel')).toBeTruthy()
      expect(container.querySelector('.markdown-code-card')).toBeNull()

      const imgs = container.querySelectorAll('.md-carousel img')
      expect(imgs).toHaveLength(3)
      const urls = Array.from(imgs).map((img) => img.getAttribute('src')!)
      for (const [idx, rawSrc] of urls.entries()) {
        const parsed = new URL(rawSrc, 'http://localhost')
        expect(parsed.pathname).toBe('/api/v1/files/raw')
        expect(parsed.searchParams.get('session_id')).toBe(session.id)
        expect(parsed.searchParams.get('connection_id')).toBe(session.connection_id)
        expect(parsed.searchParams.get('token')).toBe('tok-carousel-123')
        expect(parsed.searchParams.get('path')).toContain(`stitch_0${idx + 1}_`)
      }

      // Captions and counter
      expect(screen.getByText('1 / 3')).toBeTruthy()
      expect(screen.getByText('视图 1：Colab 算力台独立主控台')).toBeTruthy()
      expect(screen.getByText('视图 3：星序对话工作台集成')).toBeTruthy()

      // Prev/Next navigation and markers
      const prevBtn = screen.getByRole('button', { name: '上一张' })
      const nextBtn = screen.getByRole('button', { name: '下一张' })
      expect(prevBtn).toBeDisabled()
      fireEvent.click(nextBtn)
      expect(screen.getByText('2 / 3')).toBeTruthy()
      expect(prevBtn).not.toBeDisabled()

      fireEvent.click(screen.getByRole('button', { name: '跳转到第 3 张' }))
      expect(screen.getByText('3 / 3')).toBeTruthy()
      expect(nextBtn).toBeDisabled()

      // Clicking a carousel image opens the full 3-image gallery
      fireEvent.click(screen.getByRole('button', { name: '放大图片：视图 2：新建 Agent 算力任务抽屉' }))
      expect(onGalleryClick).toHaveBeenCalledWith(urls[1], urls)
    } finally {
      localStorage.removeItem('astrorder:token')
    }
  })

  it('renders an inline preview card for a single local image link while preserving the link button and download action', async () => {
    const saveDownload = vi.fn().mockResolvedValue(true)
    ;(window as unknown as { astrorderDesktop?: unknown }).astrorderDesktop = { saveDownload }
    const winSession: Session = {
      ...session,
      id: 'win-img-1',
      workspace: 'C:\\Users\\aoka\\Desktop\\images',
      connection_id: 'local',
    }
    const onImageClick = vi.fn()
    try {
      const { container } = render(
        <MantineProvider>
          <MarkdownContent
            value={'已调整为精确的 1500×1500 像素。\n\n[下载1500×1500版本](C:\\Users\\aoka\\Desktop\\images\\square_1500.png)'}
            session={winSession}
            onImageClick={onImageClick}
          />
        </MantineProvider>,
      )

      expect(container.querySelector('.markdown-image-link')).not.toBeNull()
      expect(container.querySelector('.markdown-linked-images.is-single')).not.toBeNull()

      const img = screen.getByRole('img', { name: '下载1500×1500版本' })
      const src = img.getAttribute('src')!
      const parsed = new URL(src, 'http://localhost')
      expect(parsed.pathname).toBe('/api/v1/files/raw')
      expect(parsed.searchParams.get('path')).toBe('C:\\Users\\aoka\\Desktop\\images\\square_1500.png')
      expect(parsed.searchParams.get('session_id')).toBe('win-img-1')

      fireEvent.click(screen.getByRole('button', { name: '放大查看图片' }))
      expect(onImageClick).toHaveBeenCalledWith(src)

      fireEvent.click(screen.getByRole('button', { name: '下载原图' }))
      await waitFor(() => {
        expect(saveDownload).toHaveBeenCalledWith(
          expect.stringContaining('/api/v1/files/raw?path=C%3A%5CUsers%5Caoka%5CDesktop%5Cimages%5Csquare_1500.png&download=1'),
          'square_1500.png',
        )
      })
    } finally {
      delete (window as unknown as { astrorderDesktop?: unknown }).astrorderDesktop
    }
  })

  it('renders a multi-image inline preview grid for bullet-list image links and opens gallery lightbox', () => {
    const winSession: Session = {
      ...session,
      id: 'win-img-2',
      workspace: 'C:/Users/aoka/Desktop/images',
      connection_id: 'local',
    }
    const onGalleryClick = vi.fn()
    const md = [
      '前面两张也已调整为 1500×1500：',
      '- [光线调节图](file:///C:/Users/aoka/Desktop/images/light_1500.png)',
      '- [材质对比图](file:///C:/Users/aoka/Desktop/images/material_1500.png)',
    ].join('\n')

    const { container } = render(
      <MantineProvider>
        <MarkdownContent value={md} session={winSession} onGalleryClick={onGalleryClick} />
      </MantineProvider>,
    )

    expect(container.querySelector('.markdown-linked-images.is-grid')).not.toBeNull()
    const lightImg = screen.getByRole('img', { name: '光线调节图' })
    const materialImg = screen.getByRole('img', { name: '材质对比图' })
    const lightUrl = lightImg.getAttribute('src')!
    const materialUrl = materialImg.getAttribute('src')!
    expect(lightUrl).toContain('light_1500.png')
    expect(materialUrl).toContain('material_1500.png')

    const triggers = screen.getAllByRole('button', { name: '放大查看图片' })
    expect(triggers).toHaveLength(2)
    fireEvent.click(triggers[1])
    expect(onGalleryClick).toHaveBeenCalledWith(materialUrl, [lightUrl, materialUrl])
  })

  it('deduplicates linked images that are already embedded via markdown image syntax', () => {
    const winSession: Session = {
      ...session,
      id: 'win-img-dedup',
      workspace: 'C:/Users/aoka/Desktop/images',
      connection_id: 'local',
    }
    const md = [
      '![成图预览](C:/Users/aoka/Desktop/images/final.png)',
      '',
      '[下载原图](C:\\Users\\aoka\\Desktop\\images\\final.png)',
    ].join('\n')

    const { container } = render(
      <MantineProvider>
        <MarkdownContent value={md} session={winSession} />
      </MantineProvider>,
    )

    expect(container.querySelectorAll('img')).toHaveLength(1)
    expect(container.querySelector('.markdown-linked-images')).toBeNull()
  })

  it('gracefully hides broken linked image previews on error without removing the text link', () => {
    const { container } = render(
      <MantineProvider>
        <MarkdownContent value={'[丢失图片](/home/fixture/project/missing.png)'} session={session} />
      </MantineProvider>,
    )

    const img = screen.getByRole('img', { name: '丢失图片' })
    fireEvent.error(img)

    expect(container.querySelector('.markdown-linked-images')).toBeNull()
    expect(container.querySelector('img')).toBeNull()
    expect(container.querySelector('.markdown-image-link')).not.toBeNull()
  })

  it('does not render linked image previews for fenced code, inline code, unsafe URLs, or drawio.svg diagrams', () => {
    const md = [
      '```markdown',
      '[代码里示例](C:/Users/aoka/code.png)',
      '```',
      '',
      '行内示例 `[行内示例](C:/Users/aoka/inline.png)`',
      '',
      '[脚本](javascript:alert.png) [外站](//evil.example/a.png) [架构图](/home/fixture/project/arch.drawio.svg)',
    ].join('\n')

    const { container } = render(
      <MantineProvider>
        <MarkdownContent value={md} session={session} />
      </MantineProvider>,
    )

    expect(container.querySelector('.markdown-linked-images')).toBeNull()
    expect(container.querySelector('img')).toBeNull()
  })

  it('respects FileSourceContext verification in group chat for linked image previews', () => {
    const verifiedImg: GroupFileReference = {
      id: 'file-img-1',
      group_id: 'group-img',
      member_id: 'designer',
      member_name: '设计师',
      agent_id: 'agent-designer',
      session_id: 'designer-sess',
      connection_id: 'ssh-designer',
      workspace: '/home/designer/work',
      path: '/home/designer/work/out/poster.png',
      aliases: ['out/poster.png'],
      name: 'poster.png',
      content_key: 'artifacts.file-img-1',
      created_at: '',
    }
    render(
      <MantineProvider>
        <FileSourceContext value={{ groupId: 'group-img', files: [verifiedImg], load: vi.fn().mockResolvedValue([verifiedImg]) }}>
          <MarkdownContent
            value={'[海报](out/poster.png) [未核验](/etc/secret.png)'}
            session={session}
          />
        </FileSourceContext>
      </MantineProvider>,
    )

    const imgs = screen.getAllByRole('img')
    expect(imgs).toHaveLength(1)
    expect(imgs[0]).toHaveAttribute('alt', '海报')
    const url = new URL(imgs[0].getAttribute('src')!, 'http://localhost')
    expect(url.searchParams.get('path')).toBe('/home/designer/work/out/poster.png')
    expect(url.searchParams.get('session_id')).toBe('designer-sess')
    expect(url.searchParams.get('connection_id')).toBe('ssh-designer')
  })
})
