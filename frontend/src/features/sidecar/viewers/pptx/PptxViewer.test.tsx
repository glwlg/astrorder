import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import JSZip from 'jszip'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as apiClient from '../../../../api/client'
import { artifactViewerRegistry } from '../../registry'
import { PptxViewer } from './PptxViewer'

async function buildMinimalPptxBuffer(): Promise<ArrayBuffer> {
  const zip = new JSZip()
  zip.file(
    '[Content_Types].xml',
    `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/>
  <Override PartName="/ppt/slides/slide1.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slide+xml"/>
  <Override PartName="/ppt/slides/slide2.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slide+xml"/>
</Types>`,
  )
  zip.file(
    '_rels/.rels',
    `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="ppt/presentation.xml"/>
</Relationships>`,
  )
  zip.file(
    'ppt/presentation.xml',
    `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:presentation xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">
  <p:sldIdLst>
    <p:sldId id="256" r:id="rId1"/>
    <p:sldId id="257" r:id="rId2"/>
  </p:sldIdLst>
  <p:sldSz cx="12192000" cy="6858000"/>
</p:presentation>`,
  )
  zip.file(
    'ppt/_rels/presentation.xml.rels',
    `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide2.xml"/>
</Relationships>`,
  )
  const makeSlideXml = (title: string, bgHex: string) => `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:sld xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">
  <p:cSld>
    <p:bg><p:bgPr><a:solidFill><a:srgbClr val="${bgHex}"/></a:solidFill></p:bgPr></p:bg>
    <p:spTree>
      <p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr>
      <p:grpSpPr/>
      <p:sp>
        <p:nvSpPr><p:cNvPr id="2" name="CardBox"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr>
        <p:spPr>
          <a:xfrm><a:off x="914400" y="914400"/><a:ext cx="8000000" cy="2400000"/></a:xfrm>
          <a:prstGeom prst="roundRect"><a:avLst/></a:prstGeom>
          <a:solidFill><a:srgbClr val="1E3A8A"/></a:solidFill>
        </p:spPr>
        <p:txBody>
          <a:bodyPr/>
          <a:lstStyle/>
          <a:p><a:r><a:rPr lang="zh-CN" sz="2800" b="1"><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill></a:rPr><a:t>${title}</a:t></a:r></a:p>
        </p:txBody>
      </p:sp>
    </p:spTree>
  </p:cSld>
</p:sld>`
  zip.file('ppt/slides/slide1.xml', makeSlideXml('数据中台架构总览', 'F8FAFC'))
  zip.file('ppt/slides/slide2.xml', makeSlideXml('核心治理路线图', 'EFF6FF'))
  return zip.generateAsync({ type: 'arraybuffer' })
}

describe('PptxViewer & registry integration', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('registers pptx-viewer for .pptx files', () => {
    const viewer = artifactViewerRegistry.findViewer({
      id: 'deck-1',
      sessionId: 's-1',
      agentId: 'codex',
      name: 'Q4汇报.pptx',
      path: '/docs/Q4汇报.pptx',
      kind: 'workspace_file',
      readUrl: '/api/v1/files/raw?path=%2Fdocs%2FQ4.pptx',
      mediaType: 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
      writable: false,
    })
    expect(viewer?.id).toBe('pptx-viewer')
  })

  it('renders visual OOXML slides natively, navigates pages, allows switching to outline, and opens remote files with system app', async () => {
    const pptxBuf = await buildMinimalPptxBuffer()
    vi.spyOn(apiClient, 'authenticatedApiFetch').mockResolvedValue(
      new Response(pptxBuf, {
        status: 200,
        headers: { 'Content-Type': 'application/vnd.openxmlformats-officedocument.presentationml.presentation' },
      }),
    )
    vi.spyOn(apiClient.api, 'previewPptx').mockResolvedValue({
      path: '/home/dev/数据中台.pptx',
      name: '数据中台.pptx',
      title: '数据中台架构汇报',
      slide_count: 2,
      stats: { slide_count: 2, words: 40, tables: 0, images: 0 },
      slides: [
        {
          index: 1,
          title: '数据中台架构总览',
          paragraphs: [{ text: '源头枢纽与标准治理' }],
          notes: '开场介绍数据中台定位',
        },
        {
          index: 2,
          title: '核心治理路线图',
          paragraphs: [{ text: '三阶段推进计划' }],
          notes: '重点讲清时间节点',
        },
      ],
    })
    const openSpy = vi.spyOn(apiClient.api, 'openFile').mockResolvedValue({
      status: 'ok',
      opened: 'C:\\Temp\\数据中台.pptx',
      staged: true,
    })

    render(
      <MantineProvider>
        <PptxViewer
          artifact={{
            id: 'deck-remote',
            sessionId: 'sess-remote',
            agentId: 'codex',
            connectionId: 'ssh:prod',
            name: '数据中台.pptx',
            path: '/home/dev/数据中台.pptx',
            kind: 'workspace_file',
            readUrl: '/api/v1/files/raw?path=%2Fhome%2Fdev%2F%E6%95%B0%E6%8D%AE%E4%B8%AD%E5%8F%B0.pptx&connection_id=ssh%3Aprod',
            mediaType: 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
            writable: false,
          }}
        />
      </MantineProvider>,
    )

    // Visual renderer mounts slide 1 DOM with actual OOXML shapes & text
    await waitFor(() => {
      const host = screen.getByTestId('pptx-visual-host')
      expect(host.textContent).toContain('数据中台架构总览')
    })
    expect(screen.getByText('开场介绍数据中台定位')).toBeTruthy()

    // Navigate to slide 2 updates visual slide and notes
    fireEvent.click(screen.getByRole('button', { name: '下一页' }))
    await waitFor(() => {
      const host = screen.getByTestId('pptx-visual-host')
      expect(host.textContent).toContain('核心治理路线图')
    })
    expect(screen.getByText('重点讲清时间节点')).toBeTruthy()

    // Remote file STILL shows "外部打开" (system default app) button and passes connectionId + sessionId
    fireEvent.click(screen.getByRole('button', { name: '外部打开' }))
    await waitFor(() => {
      expect(openSpy).toHaveBeenCalledWith('/home/dev/数据中台.pptx', 'open', {
        sessionId: 'sess-remote',
        connectionId: 'ssh:prod',
      })
    })
  })

  it('falls back cleanly to structured outline view when raw visual fetch fails, and quotes current slide to chat', async () => {
    vi.spyOn(apiClient, 'authenticatedApiFetch').mockResolvedValue(new Response('', { status: 404 }))
    vi.spyOn(apiClient.api, 'previewPptx').mockResolvedValue({
      path: '/docs/Q4汇报.pptx',
      name: 'Q4汇报.pptx',
      title: 'Q4 季度总结',
      slide_count: 2,
      stats: { slide_count: 2, words: 45, tables: 1, images: 0 },
      slides: [
        {
          index: 1,
          title: 'Q4 季度总结',
          paragraphs: [{ text: '2026 年第四季度汇报' }],
          notes: '开场致谢并介绍背景',
        },
        {
          index: 2,
          title: '核心交付指标',
          paragraphs: [{ text: '办公套件三期上线' }],
          tables: [{ rows: [['模块', '状态'], ['PPT 导出', '已完成']] }],
          notes: '重点展示 PPT 与会议闭环',
        },
      ],
    })

    const quoted: string[] = []
    const onQuote = (e: Event) => {
      quoted.push((e as CustomEvent<{ text: string }>).detail.text)
    }
    window.addEventListener('astrorder:quote-to-composer', onQuote)

    render(
      <MantineProvider>
        <PptxViewer
          artifact={{
            id: 'deck-1',
            sessionId: 's-1',
            agentId: 'codex',
            name: 'Q4汇报.pptx',
            path: '/docs/Q4汇报.pptx',
            kind: 'workspace_file',
            readUrl: '/api/v1/files/read?path=%2Fdocs%2FQ4.pptx',
            mediaType: 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
            writable: false,
          }}
        />
      </MantineProvider>,
    )

    await waitFor(() => {
      expect(screen.getByText('2026 年第四季度汇报')).toBeTruthy()
    })
    expect(screen.getByText('开场致谢并介绍背景')).toBeTruthy()

    // Switch to slide 2
    fireEvent.click(screen.getByRole('button', { name: '下一页' }))
    await waitFor(() => {
      expect(screen.getByText('办公套件三期上线')).toBeTruthy()
    })
    expect(screen.getByText('PPT 导出')).toBeTruthy()
    expect(screen.getByText('重点展示 PPT 与会议闭环')).toBeTruthy()

    // Quote slide 2 to chat
    fireEvent.click(screen.getByRole('button', { name: '引用当前页' }))
    expect(quoted.length).toBe(1)
    expect(quoted[0]).toContain('第 2 页')
    expect(quoted[0]).toContain('办公套件三期上线')

    window.removeEventListener('astrorder:quote-to-composer', onQuote)
  })
})
