export const MIN_ZOOM = 1
export const MAX_ZOOM = 6
export const ZOOM_STEP = 1.5
export const DOUBLE_TAP_ZOOM = 2.5

export interface ImageViewerItem { src: string; alt?: string; filename?: string; mime?: string; file?: File | null }
export interface Point { x: number; y: number }
export interface Size { width: number; height: number }

export function clampZoom(value: number) {
  if (!Number.isFinite(value)) return MIN_ZOOM
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, value))
}

export function zoomStep(current: number, direction: 1 | -1) {
  return clampZoom(direction > 0 ? current * ZOOM_STEP : current / ZOOM_STEP)
}

export function panLimit(viewport: number, content: number, zoom: number) {
  if (zoom <= MIN_ZOOM + 0.001) return 0
  return Math.max(0, (content * zoom - viewport) / 2)
}

export function clampPan(value: number, viewport: number, content: number, zoom: number) {
  const limit = panLimit(viewport, content, zoom)
  if (!Number.isFinite(value)) return 0
  return Math.min(limit, Math.max(-limit, value))
}

export function clampPoint(point: Point, viewport: Size, content: Size, zoom: number): Point {
  return {
    x: clampPan(point.x, viewport.width, content.width, zoom),
    y: clampPan(point.y, viewport.height, content.height, zoom),
  }
}

// Point and pan are both relative to the centre of the stage. Keeping the
// image point under the anchor stable makes wheel, double-click and pinch zoom
// feel attached to the gesture instead of jumping towards the middle.
export function zoomAt(point: Point, currentZoom: number, nextZoom: number, pan: Point): Point {
  if (currentZoom <= 0 || nextZoom === currentZoom) return { ...pan }
  const imageX = (point.x - pan.x) / currentZoom
  const imageY = (point.y - pan.y) / currentZoom
  return { x: point.x - imageX * nextZoom, y: point.y - imageY * nextZoom }
}

export function distance(a: Point, b: Point) {
  return Math.hypot(a.x - b.x, a.y - b.y)
}

export function midpoint(a: Point, b: Point): Point {
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
}

const MIME_EXTENSIONS: Record<string, string> = {
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/gif': 'gif',
  'image/webp': 'webp',
  'image/bmp': 'bmp',
  'image/avif': 'avif',
  'image/heic': 'heic',
  'image/heif': 'heif',
  'image/svg+xml': 'svg',
  'image/x-icon': 'ico',
}

const PREVIEW_IMAGE_TYPES: Record<string, string> = {
  avif: 'image/avif',
  bmp: 'image/bmp',
  gif: 'image/gif',
  ico: 'image/x-icon',
  jpeg: 'image/jpeg',
  jpg: 'image/jpeg',
  png: 'image/png',
  svg: 'image/svg+xml',
  webp: 'image/webp',
}

export function previewImageMime(name: string) {
  const path = (name || '').split(/[?#]/)[0]
  const extension = /\.([a-z0-9]+)$/i.exec(path)?.[1]?.toLowerCase()
  return extension ? PREVIEW_IMAGE_TYPES[extension] : undefined
}

export function isPreviewImage(name: string) {
  return Boolean(previewImageMime(name))
}

export function imageExtension(mime?: string) {
  return MIME_EXTENSIONS[(mime || '').toLowerCase()] || 'png'
}

export function imageFileName(name?: string, mime?: string) {
  const fallback = `图片-${new Date().toISOString().replace(/[-:]/g, '').replace(/\..+$/, '')}`
  const cleaned = (name || '').replace(/[\\/:*?"<>|\u0000-\u001f]/g, '-').trim()
  const base = cleaned || fallback
  return /\.[a-z0-9]{1,8}$/i.test(base) ? base : `${base}.${imageExtension(mime)}`
}

export interface ShareNavigator {
  canShare?: (data: { files?: File[] }) => boolean
  share?: (data: { files?: File[]; title?: string }) => Promise<void>
}

export function canShareImage(file: File, nav?: ShareNavigator | null) {
  if (!nav?.share || !nav.canShare) return false
  try { return nav.canShare({ files: [file] }) } catch { return false }
}

export function isMobileDevice() {
  if (typeof navigator === 'undefined') return false
  if (/Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent || '')) return true
  return typeof window !== 'undefined' && Boolean(window.matchMedia?.('(pointer: coarse)').matches)
}

function isAbortError(error: unknown) {
  return error instanceof Error && error.name === 'AbortError'
}

export interface DownloadOptions {
  document?: Document
  createObjectURL?: (blob: Blob) => string
  revokeObjectURL?: (url: string) => void
  click?: (anchor: HTMLAnchorElement) => void
}

export function downloadFile(file: File, options: DownloadOptions = {}) {
  const doc = options.document ?? document
  const create = options.createObjectURL ?? ((blob: Blob) => URL.createObjectURL(blob))
  const revoke = options.revokeObjectURL ?? ((url: string) => URL.revokeObjectURL(url))
  const url = create(file)
  const anchor = doc.createElement('a')
  anchor.href = url
  anchor.download = file.name
  anchor.rel = 'noopener'
  anchor.style.display = 'none'
  doc.body.append(anchor)
  ;(options.click ?? (element => element.click()))(anchor)
  // iOS Safari may cancel a download when the anchor is removed in the same task.
  setTimeout(() => anchor.remove(), 0)
  // Give the browser a moment to start reading the blob before releasing it.
  setTimeout(() => revoke(url), 30000)
}

export type SaveImageResult = 'shared' | 'downloaded' | 'cancelled'

export interface SaveImageOptions {
  preferShare?: boolean
  share?: ShareNavigator | null
  download?: (file: File) => void
}

export async function saveImageFile(file: File, options: SaveImageOptions = {}): Promise<SaveImageResult> {
  const nav = options.share === undefined
    ? (typeof navigator === 'undefined' ? null : navigator as ShareNavigator)
    : options.share
  if (options.preferShare && canShareImage(file, nav)) {
    try {
      await nav!.share!({ files: [file], title: file.name })
      return 'shared'
    } catch (error) {
      if (isAbortError(error)) return 'cancelled'
    }
  }
  ;(options.download ?? (item => downloadFile(item)))(file)
  return 'downloaded'
}
