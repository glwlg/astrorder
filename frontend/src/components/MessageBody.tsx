import { memo, useState, type ReactNode } from 'react'
import { IconFile, IconPlayerPause } from '@tabler/icons-react'
import { LazyDetails } from './LazyDetails'
import { CodeCommentsBlock, extractCodeComments } from './CodeCommentsBlock'
import './MessageBody.css'

type MessageBodyProps = {
  value: string
  user?: boolean
  onImageClick?: (url: string) => void
  onGalleryClick?: (url: string, allImages: string[]) => void
  attachmentNames?: string[]
  renderMarkdown: (value: string) => ReactNode
  sessionId?: string
  connectionId?: string
}

function longMessagePreview(value: string): string | null {
  // Only inspect a bounded prefix, even for megabytes of pasted text.
  const prefix = value.slice(0, 4001)
  if (value.length <= 4000 && prefix.split('\n', 41).length <= 40) return null
  return prefix.slice(0, 600).split('\n', 9).slice(0, 8).join('\n')
    .replace(/[\uD800-\uDBFF]$/, '').trimEnd()
}

function LongMessageBody({ preview, ...props }: MessageBodyProps & { preview: string }) {
  const [open, setOpen] = useState(false)
  return <div className="message-long">
    {!open && <div className="message-long-preview">{preview}…</div>}
    <details open={open} onToggle={event => {
      if (event.target === event.currentTarget) setOpen(event.currentTarget.open)
    }}>
      <summary onClick={event => {
        event.preventDefault()
        setOpen(value => !value)
      }}>
        {open ? '收起长消息' : '展开全文'}
        <span className="message-long-size">{props.value.length.toLocaleString()} 字符</span>
      </summary>
      {/* Do not parse markdown, file directives or review cards until opened. */}
      {open && <FullMessageBody {...props} />}
    </details>
  </div>
}

/** Presentation only: preserve native text, parse file mentions, and never turn filesystem references into arbitrary external URLs. */
export const MessageBody = memo(function MessageBody(props: MessageBodyProps) {
  // Native notices already have their own lazy disclosure.
  const notice = props.value.startsWith('[CONTEXT COMPACTION — REFERENCE ONLY]')
    || props.value.startsWith('[System: The active model for this chat has changed to ')
  const preview = props.user && !notice ? longMessagePreview(props.value) : null
  return preview === null
    ? <FullMessageBody {...props} />
    : <LongMessageBody key={props.sessionId} {...props} preview={preview} />
})

function FullMessageBody({
  value,
  user = false,
  onImageClick,
  onGalleryClick,
  attachmentNames = [],
  renderMarkdown,
  sessionId,
  connectionId,
}: MessageBodyProps) {
  const nativeSummary = value.startsWith('[CONTEXT COMPACTION — REFERENCE ONLY]')
  const modelNotice = value.startsWith('[System: The active model for this chat has changed to ')
  if (nativeSummary || modelNotice) return <LazyDetails summary={nativeSummary ? '上下文压缩摘要' : '模型已切换'}>
    {renderMarkdown(value)}
  </LazyDetails>
  if (!user && /^(正在压缩上下文|上下文压缩完成|上下文压缩失败|上下文压缩状态未确认)$/.test(value)) {
    return <div role="status" aria-live="polite">{value === '正在压缩上下文' ? '正在压缩上下文，请稍候…' : value}</div>
  }
  if (!user && value.trim() === 'Operation interrupted.') return <div className="message-interrupted">
    <span><IconPlayerPause size={16} />本轮已中断</span>
    <LazyDetails summary="查看原始记录"><code>{value}</code></LazyDetails>
  </div>
  let text = value
  const extractedImages: Array<{ name: string; path: string }> = []
  const hasAttachedImage = (name: string) => attachmentNames.some(
    (attachmentName) => attachmentName.toLowerCase() === name.toLowerCase(),
  )

  if (!user) {
    const { comments, cleanText } = extractCodeComments(value)
    let processedText = comments.length ? cleanText : value

    // 识别 Hermes/Codex 在 assistant 回复中发出的 MEDIA: 媒体标记并提取为缩略图卡片
    const mediaLines: string[] = []
    const remainingLines: string[] = []
    let isFenced = false
    for (const line of processedText.split('\n')) {
      if (/^\s*(```|~~~)/.test(line)) isFenced = !isFenced
      const mediaMatch = !isFenced && line.trim().match(/^MEDIA:\s*(.+)$/i)
      if (mediaMatch) {
        mediaLines.push(mediaMatch[1].trim())
      } else {
        remainingLines.push(line)
      }
    }

    for (const rawMedia of mediaLines) {
      const cleanPath = rawMedia.replace(/^[<`"']|[>`"']$/g, '').trim()
      const name = cleanPath.split(/[/\\]/).pop() || 'media.png'
      if (!hasAttachedImage(name) && !extractedImages.some((img) => img.path === cleanPath)) {
        extractedImages.push({ name, path: cleanPath })
      }
    }
    processedText = remainingLines.join('\n')

    return (
      <>
        {extractedImages.length > 0 && (
          <div className="message-attachments message-extracted-images">
            {extractedImages.map((img, idx) => {
              const query = new URLSearchParams({ path: img.path })
              if (sessionId) query.set('session_id', sessionId)
              if (connectionId) query.set('connection_id', connectionId)
              const rawUrl = `/api/v1/files/raw?${query.toString()}`
              const allUrls = extractedImages.map((i) => {
                const q = new URLSearchParams({ path: i.path })
                if (sessionId) q.set('session_id', sessionId)
                if (connectionId) q.set('connection_id', connectionId)
                return `/api/v1/files/raw?${q.toString()}`
              })
              return (
                <button
                  type="button"
                  className="attachment-image-link"
                  key={`${idx}:${img.path}`}
                  onClick={() => onGalleryClick ? onGalleryClick(rawUrl, allUrls) : onImageClick?.(rawUrl)}
                  aria-label={`查看图片：${img.name}`}
                >
                  <img className="attachment-image" src={rawUrl} alt={img.name} loading="lazy" />
                </button>
              )
            })}
          </div>
        )}
        {processedText.trim() && renderMarkdown(processedText)}
        {comments.length > 0 && <CodeCommentsBlock comments={comments} />}
      </>
    )
  }

  const extractedFiles: Array<{ name: string; path: string }> = []
  const hasAttachmentName = (name: string) => {
    const target = name.trim().toLowerCase()
    return target !== '' && attachmentNames.some((item) => item.trim().toLowerCase() === target)
  }

  // Parse Codex-style mentioned files wrapper
  if (text.includes('# Files mentioned by the user:')) {
    const reqIdx = text.indexOf('## My request:')
    const headerSection = reqIdx >= 0 ? text.slice(0, reqIdx) : text
    const mentionedFileMatches = [...headerSection.matchAll(/^##\s+([^\r\n:]+?):\s+([^\r\n]+)$/gm)]
    for (const m of mentionedFileMatches) {
      const fileName = m[1].trim()
      const filePath = m[2].trim()
      if (!fileName || !filePath || fileName.toLowerCase() === 'my request') continue
      if (/\.(?:png|jpe?g|gif|webp|svg)$/i.test(fileName)) {
        if (!hasAttachmentName(fileName) && !extractedImages.some((x) => x.path === filePath)) {
          extractedImages.push({ name: fileName, path: filePath })
        }
      } else if (!hasAttachmentName(fileName) && !extractedFiles.some((x) => x.path === filePath)) {
        extractedFiles.push({ name: fileName, path: filePath })
      }
    }
    const imgTagMatches = [...headerSection.matchAll(/<image\s+[^>]*path=["']([^"']+)["']/gi)]
    for (const m of imgTagMatches) {
      const p = m[1].trim()
      const n = p.split(/[/\\]/).pop() || 'image.png'
      if (!hasAttachedImage(n) && !extractedImages.some(x => x.path === p)) {
        extractedImages.push({ name: n, path: p })
      }
    }
    if (reqIdx >= 0) {
      const after = text.slice(reqIdx + '## My request:'.length).trim()
      if (after) {
        text = after
      }
    }
  }

  let fenced = false
  const references: string[] = []
  const lines: string[] = []
  for (const line of text.split('\n')) {
    if (/^\s*(```|~~~)/.test(line)) fenced = !fenced
    const nativeImage = /^\[Image attached at: ((?:[A-Za-z]:[\\/]|\/|\\\\).+?)\](?:\s*\[screenshot\])?$/.exec(line.trim())
    if (!fenced && nativeImage) {
      references.push('@image:' + nativeImage[1])
    } else if (!fenced && /^@image:(?:[A-Za-z]:[\\/]|\/|\\\\)\S.*$/.test(line.trim())) {
      references.push(line.trim())
    } else {
      lines.push(line)
    }
  }
  for (const reference of references) {
    const path = reference.replace(/^@image:/, '').trim()
    const name = path.split(/[/\\]/).pop() || 'image.png'
    if (!hasAttachedImage(name) && !extractedImages.some((img) => img.path === path)) {
      extractedImages.push({ name, path })
    }
  }

  const { comments: userComments, cleanText: userText } = extractCodeComments(lines.join('\n'))
  return (
    <>
      {extractedImages.length > 0 && (
        <div className="message-attachments message-extracted-images">
          {extractedImages.map((img, idx) => {
            const query = new URLSearchParams({ path: img.path })
            if (sessionId) query.set('session_id', sessionId)
            if (connectionId) query.set('connection_id', connectionId)
            const rawUrl = `/api/v1/files/raw?${query.toString()}`
            const allUrls = extractedImages.map((i) => {
              const q = new URLSearchParams({ path: i.path })
              if (sessionId) q.set('session_id', sessionId)
              if (connectionId) q.set('connection_id', connectionId)
              return `/api/v1/files/raw?${q.toString()}`
            })
            return (
              <button
                type="button"
                className="attachment-image-link"
                key={`${idx}:${img.path}`}
                onClick={() => onGalleryClick ? onGalleryClick(rawUrl, allUrls) : onImageClick?.(rawUrl)}
                aria-label={`查看图片：${img.name}`}
              >
                <img className="attachment-image" src={rawUrl} alt={img.name} loading="lazy" />
              </button>
            )
          })}
        </div>
      )}
      {(userComments.length ? userText : lines.join('\n')).trim() && (
        <div className="message-user-prose">
          {renderMarkdown(userComments.length ? userText : lines.join('\n'))}
        </div>
      )}
      {extractedFiles.length > 0 && (
        <div className="message-attachments message-extracted-files">
          {extractedFiles.map((file, idx) => {
            const query = new URLSearchParams({ path: file.path })
            if (sessionId) query.set('session_id', sessionId)
            if (connectionId) query.set('connection_id', connectionId)
            const rawUrl = `/api/v1/files/raw?${query.toString()}`
            return (
              <a
                key={`${idx}:${file.path}`}
                className="attachment-file"
                href={rawUrl}
                target="_blank"
                rel="noreferrer"
                title={file.path}
              >
                <IconFile size={14} aria-hidden="true" />
                <span>{file.name}</span>
              </a>
            )
          })}
        </div>
      )}
      {userComments.length > 0 && <CodeCommentsBlock comments={userComments} />}
    </>
  )
}
