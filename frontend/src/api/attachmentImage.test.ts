import { afterEach, describe, expect, it, vi } from 'vitest'
import { optimizeImageForUpload } from './attachmentImage'

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('optimizeImageForUpload', () => {
  it('leaves non-images, GIFs, and images under the threshold untouched', async () => {
    const pdf = new File([new Uint8Array(4 * 1024 * 1024)], 'doc.pdf', { type: 'application/pdf' })
    const gif = new File([new Uint8Array(4 * 1024 * 1024)], 'anim.gif', { type: 'image/gif' })
    const smallPng = new File([new Uint8Array(1024)], 'small.png', { type: 'image/png' })

    expect(await optimizeImageForUpload(pdf)).toEqual({ file: pdf, optimized: false })
    expect(await optimizeImageForUpload(gif)).toEqual({ file: gif, optimized: false })
    expect(await optimizeImageForUpload(smallPng)).toEqual({ file: smallPng, optimized: false })
  })

  it('downscales oversized screenshots to max 2560px and encodes as WebP', async () => {
    const bigPng = new File([new Uint8Array(10000)], 'iPhone截图.png', { type: 'image/png', lastModified: 12345 })
    const closeSpy = vi.fn()
    vi.stubGlobal('createImageBitmap', vi.fn(async () => ({
      width: 3840,
      height: 1920,
      close: closeSpy,
    })))

    const drawImage = vi.fn()
    const origCreate = document.createElement.bind(document)
    let createdCanvas: HTMLCanvasElement | null = null
    vi.spyOn(document, 'createElement').mockImplementation(((tag: string) => {
      if (tag === 'canvas') {
        const fakeCanvas = {
          width: 0,
          height: 0,
          getContext: () => ({ drawImage, save: vi.fn(), restore: vi.fn(), fillRect: vi.fn(), globalCompositeOperation: '', fillStyle: '' }),
          toBlob: (cb: BlobCallback, mime?: string) => {
            cb(new Blob([new Uint8Array(800)], { type: mime || 'image/webp' }))
          },
        } as unknown as HTMLCanvasElement
        createdCanvas = fakeCanvas
        return fakeCanvas
      }
      return origCreate(tag)
    }) as typeof document.createElement)

    const result = await optimizeImageForUpload(bigPng, 4096)
    expect(result.optimized).toBe(true)
    expect(result.file.name).toBe('iPhone截图.webp')
    expect(result.file.type).toBe('image/webp')
    expect(result.file.size).toBe(800)
    expect(result.file.lastModified).toBe(12345)
    expect(createdCanvas!.width).toBe(2560)
    expect(createdCanvas!.height).toBe(1280)
    expect(drawImage).toHaveBeenCalledOnce()
    expect(closeSpy).toHaveBeenCalledOnce()
  })

  it('falls back to JPEG when WebP encoding is unavailable and keeps original if not smaller', async () => {
    const bigPng = new File([new Uint8Array(10000)], 'shot.png', { type: 'image/png' })
    vi.stubGlobal('createImageBitmap', vi.fn(async () => ({
      width: 1290,
      height: 2796,
      close: vi.fn(),
    })))

    const origCreate = document.createElement.bind(document)
    const triedTypes: string[] = []
    vi.spyOn(document, 'createElement').mockImplementation(((tag: string) => {
      if (tag === 'canvas') {
        return {
          width: 0,
          height: 0,
          getContext: () => ({ drawImage: vi.fn(), save: vi.fn(), restore: vi.fn(), fillRect: vi.fn(), globalCompositeOperation: '', fillStyle: '' }),
          toBlob: (cb: BlobCallback, mime?: string) => {
            triedTypes.push(mime || '')
            if (mime === 'image/webp') {
              // Simulate Safari falling back to image/png for unsupported webp
              cb(new Blob([new Uint8Array(9900)], { type: 'image/png' }))
              return
            }
            cb(new Blob([new Uint8Array(1200)], { type: 'image/jpeg' }))
          },
        } as unknown as HTMLCanvasElement
      }
      return origCreate(tag)
    }) as typeof document.createElement)

    const result = await optimizeImageForUpload(bigPng, 4096)
    expect(triedTypes).toEqual(['image/webp', 'image/jpeg'])
    expect(result.optimized).toBe(true)
    expect(result.file.name).toBe('shot.jpg')
    expect(result.file.type).toBe('image/jpeg')
    expect(result.file.size).toBe(1200)
  })
})
