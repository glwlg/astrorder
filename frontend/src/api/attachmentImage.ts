const AUTO_OPTIMIZE_IMAGE_BYTES = Math.round(2.5 * 1024 * 1024)
const MAX_OPTIMIZED_IMAGE_EDGE = 2560
const OPTIMIZED_IMAGE_QUALITY = 0.86

const OPTIMIZABLE_IMAGE_TYPES = new Set([
  'image/png',
  'image/jpeg',
  'image/jpg',
  'image/webp',
])

export type OptimizedImageResult = {
  file: File
  optimized: boolean
}

function normalizedImageType(file: File): string {
  const raw = (file.type || '').split(';')[0].trim().toLowerCase()
  if (raw === 'image/jpg') return 'image/jpeg'
  if (raw) return raw
  const lower = file.name.toLowerCase()
  if (lower.endsWith('.png')) return 'image/png'
  if (lower.endsWith('.jpg') || lower.endsWith('.jpeg')) return 'image/jpeg'
  if (lower.endsWith('.webp')) return 'image/webp'
  return ''
}

function replaceImageExtension(name: string, targetType: string): string {
  const ext = targetType === 'image/webp' ? '.webp' : '.jpg'
  const dot = name.lastIndexOf('.')
  if (dot <= 0) return `${name}${ext}`
  const currentExt = name.slice(dot).toLowerCase()
  if (currentExt === '.png' || currentExt === '.jpg' || currentExt === '.jpeg' || currentExt === '.webp') {
    return `${name.slice(0, dot)}${ext}`
  }
  return `${name}${ext}`
}

function encodeCanvasBlob(canvas: HTMLCanvasElement, mimeType: string, quality: number): Promise<Blob | null> {
  return new Promise(resolve => {
    if (typeof canvas.toBlob !== 'function') {
      resolve(null)
      return
    }
    try {
      canvas.toBlob(blob => resolve(blob), mimeType, quality)
    } catch {
      resolve(null)
    }
  })
}

async function decodeImageSource(file: File): Promise<{
  source: CanvasImageSource
  width: number
  height: number
  cleanup: () => void
} | null> {
  if (typeof createImageBitmap === 'function') {
    try {
      const bitmap = await createImageBitmap(file)
      return {
        source: bitmap,
        width: bitmap.width,
        height: bitmap.height,
        cleanup: () => bitmap.close(),
      }
    } catch {
      // Fall through to HTMLImageElement decoding if createImageBitmap fails.
    }
  }
  if (typeof Image === 'undefined' || typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') {
    return null
  }
  const objectUrl = URL.createObjectURL(file)
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image()
      el.onload = () => resolve(el)
      el.onerror = () => reject(new Error('image decode failed'))
      el.src = objectUrl
    })
    return {
      source: img,
      width: img.naturalWidth || img.width,
      height: img.naturalHeight || img.height,
      cleanup: () => URL.revokeObjectURL(objectUrl),
    }
  } catch {
    URL.revokeObjectURL(objectUrl)
    return null
  }
}

/**
 * Automatically shrinks oversized raster screenshots/photos (> 2.5 MiB) before
 * upload so mobile Retina screenshots upload rapidly and stay within inline
 * vision limits across Antigravity, Codex, and Hermes.
 *
 * Non-images, animated GIFs, SVGs, and normal images <= 2.5 MiB are returned
 * untouched. Any decoding/encoding failure transparently falls back to the
 * original File.
 */
export async function optimizeImageForUpload(
  file: File,
  thresholdBytes: number = AUTO_OPTIMIZE_IMAGE_BYTES,
): Promise<OptimizedImageResult> {
  const mediaType = normalizedImageType(file)
  if (!OPTIMIZABLE_IMAGE_TYPES.has(mediaType) || file.size <= thresholdBytes) {
    return { file, optimized: false }
  }
  if (typeof document === 'undefined') {
    return { file, optimized: false }
  }

  const decoded = await decodeImageSource(file)
  if (!decoded || decoded.width <= 0 || decoded.height <= 0) {
    return { file, optimized: false }
  }

  try {
    const maxEdge = Math.max(decoded.width, decoded.height)
    const scale = maxEdge > MAX_OPTIMIZED_IMAGE_EDGE ? MAX_OPTIMIZED_IMAGE_EDGE / maxEdge : 1
    const targetWidth = Math.max(1, Math.round(decoded.width * scale))
    const targetHeight = Math.max(1, Math.round(decoded.height * scale))

    const canvas = document.createElement('canvas')
    canvas.width = targetWidth
    canvas.height = targetHeight
    const ctx = canvas.getContext('2d')
    if (!ctx) {
      return { file, optimized: false }
    }
    ctx.drawImage(decoded.source, 0, 0, targetWidth, targetHeight)

    // Prefer WebP (preserves alpha & compresses Retina screenshots ~10-25x),
    // falling back to JPEG if WebP encoding is unsupported in the browser.
    let encoded = await encodeCanvasBlob(canvas, 'image/webp', OPTIMIZED_IMAGE_QUALITY)
    if (!encoded || encoded.type !== 'image/webp') {
      ctx.save()
      ctx.globalCompositeOperation = 'destination-over'
      ctx.fillStyle = '#ffffff'
      ctx.fillRect(0, 0, targetWidth, targetHeight)
      ctx.restore()
      encoded = await encodeCanvasBlob(canvas, 'image/jpeg', OPTIMIZED_IMAGE_QUALITY)
    }

    if (!encoded || encoded.size === 0 || encoded.size >= file.size * 0.92) {
      return { file, optimized: false }
    }

    const outType = encoded.type === 'image/webp' ? 'image/webp' : 'image/jpeg'
    const outName = replaceImageExtension(file.name, outType)
    return {
      file: new File([encoded], outName, { type: outType, lastModified: file.lastModified }),
      optimized: true,
    }
  } catch {
    return { file, optimized: false }
  } finally {
    decoded.cleanup()
  }
}
