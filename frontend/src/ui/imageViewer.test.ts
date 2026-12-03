import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  MAX_ZOOM,
  clampPan,
  clampPoint,
  clampZoom,
  downloadFile,
  imageExtension,
  imageFileName,
  isMobileDevice,
  isPreviewImage,
  panLimit,
  previewImageMime,
  saveImageFile,
  zoomAt,
  zoomStep,
} from './imageViewer'

const file = (name = '截图.png', type = 'image/png') => new File([new Uint8Array([1, 2, 3])], name, { type })

afterEach(() => vi.restoreAllMocks())

describe('image viewer math', () => {
  it('keeps zoom inside its supported range', () => {
    expect(clampZoom(0)).toBe(1)
    expect(clampZoom(99)).toBe(MAX_ZOOM)
    expect(clampZoom(Number.NaN)).toBe(1)
    expect(zoomStep(1, 1)).toBe(1.5)
    expect(zoomStep(1, -1)).toBe(1)
  })

  it('only allows panning when the zoomed image is larger than the stage', () => {
    expect(panLimit(100, 200, 1)).toBe(0)
    expect(panLimit(100, 200, 2)).toBe(150)
    expect(clampPan(999, 100, 200, 2)).toBe(150)
    expect(clampPan(-999, 100, 200, 2)).toBe(-150)
    expect(clampPoint({ x: -999, y: 999 }, { width: 100, height: 80 }, { width: 200, height: 160 }, 2))
      .toEqual({ x: -150, y: 120 })
  })

  it('anchors zoom to the pointer position', () => {
    const anchor = { x: 40, y: -20 }
    const pan = zoomAt(anchor, 1, 2, { x: 0, y: 0 })
    expect(pan).toEqual({ x: -40, y: 20 })
    expect((anchor.x - pan.x) / 2).toBe(40)
    expect((anchor.y - pan.y) / 2).toBe(-20)
  })
})

describe('image file names', () => {
  it('keeps a usable extension and adds one from the mime type when missing', () => {
    expect(imageFileName('截图.png', 'image/png')).toBe('截图.png')
    expect(imageFileName('截图', 'image/jpeg')).toBe('截图.jpg')
    expect(imageFileName('a/b:c?.webp', 'image/webp')).toBe('a-b-c-.webp')
    expect(imageExtension('image/gif')).toBe('gif')
    expect(imageExtension('application/octet-stream')).toBe('png')
  })

  it('creates a fallback name when the source has no name', () => {
    expect(imageFileName('', 'image/png')).toMatch(/^图片-\d{8}T\d{6}\.png$/)
  })

  it('detects every image type supported by the file preview endpoint', () => {
    expect(previewImageMime('album/photo.PNG')).toBe('image/png')
    expect(previewImageMime('photo.jpeg')).toBe('image/jpeg')
    expect(previewImageMime('icon.ico')).toBe('image/x-icon')
    expect(previewImageMime('vector.svg')).toBe('image/svg+xml')
    expect(previewImageMime('photo.webp?raw=1')).toBe('image/webp')
    expect(previewImageMime('notes.txt')).toBeUndefined()
    expect(isPreviewImage('photo.avif')).toBe(true)
    expect(isPreviewImage('folder/photo')).toBe(false)
  })
})

describe('image saving', () => {
  it('uses the share sheet when the platform supports image files', async () => {
    const share = vi.fn().mockResolvedValue(undefined)
    const download = vi.fn()
    const result = await saveImageFile(file(), { preferShare: true, share: { canShare: () => true, share }, download })
    expect(result).toBe('shared')
    expect(share).toHaveBeenCalledWith({ files: [expect.any(File)], title: '截图.png' })
    expect(download).not.toHaveBeenCalled()
  })

  it('falls back to downloading when file sharing is unavailable', async () => {
    const download = vi.fn()
    const result = await saveImageFile(file(), { preferShare: true, share: { canShare: () => false }, download })
    expect(result).toBe('downloaded')
    expect(download).toHaveBeenCalledWith(expect.any(File))
  })

  it('treats a cancelled share sheet as a completed action', async () => {
    const share = vi.fn().mockRejectedValue(Object.assign(new Error('cancelled'), { name: 'AbortError' }))
    const download = vi.fn()
    const result = await saveImageFile(file(), { preferShare: true, share: { canShare: () => true, share }, download })
    expect(result).toBe('cancelled')
    expect(download).not.toHaveBeenCalled()
  })

  it('downloads through a temporary object URL', () => {
    vi.useFakeTimers()
    const anchor = { href: '', download: '', rel: '', style: { display: '' }, click: vi.fn(), remove: vi.fn() }
    const document = {
      createElement: vi.fn(() => anchor),
      body: { append: vi.fn() },
    } as unknown as Document
    downloadFile(file(), {
      document,
      createObjectURL: () => 'blob:image',
      revokeObjectURL: vi.fn(),
      click: element => element.click(),
    })
    expect(anchor.href).toBe('blob:image')
    expect(anchor.download).toBe('截图.png')
    expect(anchor.click).toHaveBeenCalled()
    vi.runAllTimers()
    expect(anchor.remove).toHaveBeenCalled()
    vi.useRealTimers()
  })
})

describe('mobile detection', () => {
  it('recognises phone user agents', () => {
    const original = navigator.userAgent
    Object.defineProperty(navigator, 'userAgent', { configurable: true, value: 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)' })
    expect(isMobileDevice()).toBe(true)
    Object.defineProperty(navigator, 'userAgent', { configurable: true, value: original })
  })
})
