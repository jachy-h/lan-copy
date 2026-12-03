<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  MAX_ZOOM,
  DOUBLE_TAP_ZOOM,
  clampPoint,
  clampZoom,
  distance,
  imageFileName,
  isMobileDevice,
  midpoint,
  saveImageFile,
  zoomAt,
  zoomStep,
  type Point,
} from '../ui/imageViewer'

const props = withDefaults(defineProps<{
  src: string
  alt?: string
  filename?: string
  mime?: string
  file?: File | null
  showHeader?: boolean
  showClose?: boolean
  hasPrev?: boolean
  hasNext?: boolean
  headingId?: string
}>(), { alt: '', filename: '', mime: '', file: null, showHeader: true, showClose: false, hasPrev: false, hasNext: false, headingId: 'fragmentImagePreviewTitle' })
const emit = defineEmits<{ close: []; prev: []; next: [] }>()

const stage = ref<HTMLElement | null>(null)
const image = ref<HTMLImageElement | null>(null)
const scale = ref(1)
const offset = ref<Point>({ x: 0, y: 0 })
const dragging = ref(false)
const loaded = ref(false)
const failed = ref(false)
const saving = ref(false)
const saveStatus = ref('')
const saveStatusError = ref(false)
const prepared = ref<File | null>(null)
let prepareTask: Promise<File | null> | null = null
let prepareToken = 0
let statusTimer: ReturnType<typeof setTimeout> | undefined

const pointers = new Map<number, Point>()
let panStart: { x: number; y: number; offset: Point } | null = null
let pinchStart: { distance: number; scale: number; offset: Point; anchor: Point } | null = null
let tapStart: { x: number; y: number; time: number } | null = null
let lastTap: { x: number; y: number; time: number } | null = null
let suppressDoubleClickUntil = 0
let dragged = false

const zoomed = computed(() => scale.value > 1.001)
const zoomLabel = computed(() => zoomed.value ? `${scale.value.toFixed(1)}×` : '适应')
const imageStyle = computed(() => ({
  transform: `translate3d(${offset.value.x}px, ${offset.value.y}px, 0) scale(${scale.value})`,
}))
const imageAlt = computed(() => props.alt || props.filename || '图片预览')

function relativePoint(clientX: number, clientY: number): Point {
  const element = stage.value
  if (!element) return { x: 0, y: 0 }
  const rect = element.getBoundingClientRect()
  return { x: clientX - rect.left - rect.width / 2, y: clientY - rect.top - rect.height / 2 }
}

function bounds() {
  const element = stage.value
  const picture = image.value
  if (!element || !picture) return null
  return {
    viewport: { width: element.clientWidth, height: element.clientHeight },
    content: { width: picture.clientWidth || picture.naturalWidth, height: picture.clientHeight || picture.naturalHeight },
  }
}

function bounded(point: Point, zoom: number) {
  const size = bounds()
  if (!size) return point
  return clampPoint(point, size.viewport, size.content, zoom)
}

function clampOffsets() {
  if (!zoomed.value) { offset.value = { x: 0, y: 0 }; return }
  offset.value = bounded(offset.value, scale.value)
}

function resetView() {
  scale.value = 1
  offset.value = { x: 0, y: 0 }
}

function setZoom(next: number, anchor: Point = { x: 0, y: 0 }) {
  const value = clampZoom(next)
  if (value <= 1.001) { resetView(); return }
  const nextPan = zoomAt(anchor, scale.value, value, offset.value)
  scale.value = value
  offset.value = bounded(nextPan, value)
}

function zoomIn() { setZoom(zoomStep(scale.value, 1)) }
function zoomOut() { setZoom(zoomStep(scale.value, -1)) }
function toggleZoomAt(point: Point) { zoomed.value ? resetView() : setZoom(DOUBLE_TAP_ZOOM, point) }

function onWheel(event: WheelEvent) {
  if (!event.deltaY) return
  const factor = Math.min(2, Math.max(0.5, Math.exp(-event.deltaY * 0.0015)))
  setZoom(scale.value * factor, relativePoint(event.clientX, event.clientY))
}

function pinchSnapshot(a: Point, b: Point) {
  const span = distance(a, b)
  if (span < 1) return null
  const center = midpoint(a, b)
  return { distance: span, anchor: relativePoint(center.x, center.y) }
}

function beginPinch() {
  const points = [...pointers.values()]
  if (points.length < 2) return
  const start = pinchSnapshot(points[0], points[1])
  if (!start) return
  pinchStart = { ...start, scale: scale.value, offset: { ...offset.value } }
}

function onPointerDown(event: PointerEvent) {
  if (!stage.value || (event.pointerType === 'mouse' && event.button !== 0)) return
  if (pointers.size >= 2) return
  // Capturing a single touch at fit size would get in the way of the native
  // long-press image menu, so only capture once there is something to pan.
  if (event.pointerType === 'mouse' || scale.value > 1.001 || pointers.size > 0) {
    stage.value.setPointerCapture?.(event.pointerId)
  }
  pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
  dragged = false
  if (pointers.size === 1) {
    panStart = { x: event.clientX, y: event.clientY, offset: { ...offset.value } }
    tapStart = { x: event.clientX, y: event.clientY, time: Date.now() }
  } else {
    beginPinch()
    panStart = null
    tapStart = null
  }
}

function onPointerMove(event: PointerEvent) {
  if (!pointers.has(event.pointerId)) return
  pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
  if (pointers.size >= 2 && pinchStart) {
    const points = [...pointers.values()]
    const center = midpoint(points[0], points[1])
    const current = relativePoint(center.x, center.y)
    const nextScale = clampZoom(pinchStart.scale * distance(points[0], points[1]) / pinchStart.distance)
    const imagePoint = {
      x: (pinchStart.anchor.x - pinchStart.offset.x) / pinchStart.scale,
      y: (pinchStart.anchor.y - pinchStart.offset.y) / pinchStart.scale,
    }
    scale.value = nextScale
    offset.value = bounded({
      x: current.x - imagePoint.x * nextScale,
      y: current.y - imagePoint.y * nextScale,
    }, nextScale)
    event.preventDefault()
    return
  }
  if (pointers.size === 1 && panStart && zoomed.value) {
    const dx = event.clientX - panStart.x
    const dy = event.clientY - panStart.y
    if (!dragged && Math.hypot(dx, dy) > 3) {
      dragged = true
      dragging.value = true
    }
    offset.value = bounded({ x: panStart.offset.x + dx, y: panStart.offset.y + dy }, scale.value)
    event.preventDefault()
  }
}

function onPointerUp(event: PointerEvent) {
  if (!pointers.delete(event.pointerId)) return
  if (!dragged && tapStart && event.pointerType !== 'mouse' && scale.value <= 1.001) {
    const dx = event.clientX - tapStart.x, dy = event.clientY - tapStart.y
    const elapsed = Date.now() - tapStart.time
    if (dy > 90 && Math.abs(dx) < 60 && elapsed < 900) { tapStart = null; pointers.clear(); emit('close'); return }
    if (elapsed < 700 && Math.abs(dx) > 80 && Math.abs(dx) > Math.abs(dy) * 1.5) {
      tapStart = null; pointers.clear()
      if (dx > 0 && props.hasPrev) emit('prev')
      else if (dx < 0 && props.hasNext) emit('next')
      return
    }
  }
  if (pointers.size === 1) {
    const remaining = [...pointers.values()][0]
    panStart = { x: remaining.x, y: remaining.y, offset: { ...offset.value } }
    pinchStart = null
    return
  }
  if (pointers.size > 0) return
  pinchStart = null
  panStart = null
  dragging.value = false
  if (!dragged && tapStart && event.pointerType !== 'mouse') {
    const now = Date.now()
    const point = relativePoint(event.clientX, event.clientY)
    if (now - tapStart.time < 320 && Math.hypot(event.clientX - tapStart.x, event.clientY - tapStart.y) < 16) {
      if (lastTap && now - lastTap.time < 320 && Math.hypot(event.clientX - lastTap.x, event.clientY - lastTap.y) < 32) {
        suppressDoubleClickUntil = now + 500
        lastTap = null
        toggleZoomAt(point)
      } else {
        lastTap = { x: event.clientX, y: event.clientY, time: now }
      }
    }
  }
  tapStart = null
}

function onPointerCancel(event: PointerEvent) {
  pointers.delete(event.pointerId)
  pinchStart = null
  if (pointers.size === 1) {
    const remaining = [...pointers.values()][0]
    panStart = { x: remaining.x, y: remaining.y, offset: { ...offset.value } }
    return
  }
  panStart = null
  tapStart = null
  dragging.value = false
}

function onDoubleClick(event: MouseEvent) {
  if (Date.now() < suppressDoubleClickUntil) return
  event.preventDefault()
  toggleZoomAt(relativePoint(event.clientX, event.clientY))
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'ArrowLeft' && props.hasPrev) { event.preventDefault(); emit('prev'); return }
  if (event.key === 'ArrowRight' && props.hasNext) { event.preventDefault(); emit('next'); return }
  if (event.key === '+' || event.key === '=') { event.preventDefault(); zoomIn() }
  else if (event.key === '-' || event.key === '_') { event.preventDefault(); zoomOut() }
  else if (event.key === '0') { event.preventDefault(); resetView() }
}

function onImageLoad() {
  loaded.value = true
  failed.value = false
  clampOffsets()
}

function onImageError() {
  loaded.value = false
  failed.value = true
}

function makeFile(blob: Blob) {
  const type = blob.type || props.mime || 'image/png'
  return new File([blob], imageFileName(props.filename || props.alt, type), { type })
}

function normalizeFile(file: File) {
  const type = file.type || props.mime || 'image/png'
  const name = imageFileName(props.filename || file.name || props.alt, type)
  return name === file.name ? file : new File([file], name, { type })
}

function preload() {
  const token = ++prepareToken
  const local = props.file ? normalizeFile(props.file) : null
  prepared.value = local
  prepareTask = local ? Promise.resolve(local) : null
  if (local || !props.src) return
  const src = props.src
  prepareTask = (async () => {
    try {
      const response = await fetch(src, { cache: 'no-store' })
      if (!response.ok) throw new Error(`HTTP ${response.status}`)
      const blob = await response.blob()
      if (token !== prepareToken) return null
      const file = makeFile(blob)
      prepared.value = file
      return file
    } catch {
      return null
    }
  })()
}

async function loadFileNow() {
  if (props.file) return normalizeFile(props.file)
  const response = await fetch(props.src, { cache: 'no-store' })
  if (!response.ok) throw new Error(`HTTP ${response.status}`)
  const file = makeFile(await response.blob())
  prepared.value = file
  return file
}

function setSaveStatus(text: string, error = false) {
  if (statusTimer) clearTimeout(statusTimer)
  saveStatus.value = text
  saveStatusError.value = error
  if (!text) return
  statusTimer = setTimeout(() => { saveStatus.value = ''; saveStatusError.value = false }, 4000)
}

async function save() {
  if (saving.value) return
  saving.value = true
  setSaveStatus('')
  try {
    const file = prepared.value ?? await prepareTask ?? await loadFileNow()
    const result = await saveImageFile(file, { preferShare: isMobileDevice() })
    if (result === 'shared') setSaveStatus('已打开分享面板，可保存到相册')
    else if (result === 'downloaded') setSaveStatus(isMobileDevice() ? '已下载图片，可在“文件”中查看；长按图片也可存入相册' : '已开始下载图片')
  } catch {
    setSaveStatus('保存失败，请长按图片选择保存', true)
  } finally {
    saving.value = false
  }
}

function onWindowResize() {
  clampOffsets()
}

watch(() => props.src, () => {
  resetView()
  loaded.value = false
  failed.value = false
  pointers.clear()
  pinchStart = null
  panStart = null
  tapStart = null
  lastTap = null
  preload()
}, { immediate: true })

onMounted(() => window.addEventListener('resize', onWindowResize))
onBeforeUnmount(() => {
  window.removeEventListener('resize', onWindowResize)
  if (statusTimer) clearTimeout(statusTimer)
  prepareToken++
})
</script>

<template>
  <section class="image-viewer" :class="{ 'image-viewer-inline': !showHeader }" @keydown="onKeydown">
    <header v-if="showHeader" class="image-viewer-bar image-viewer-head">
      <h2 :id="headingId">图片预览<span v-if="filename" class="image-viewer-name"> · {{ filename }}</span></h2>
      <button v-if="showClose" class="image-viewer-close" type="button" aria-label="关闭图片预览" title="关闭" @click="emit('close')">×</button>
    </header>
    <div
      ref="stage"
      class="image-viewer-stage"
      :class="{ zoomed, dragging }"
      @pointerdown="onPointerDown"
      @pointermove="onPointerMove"
      @pointerup="onPointerUp"
      @pointercancel="onPointerCancel"
      @dblclick="onDoubleClick"
      @wheel.prevent="onWheel"
    >
      <img
        v-show="!failed"
        ref="image"
        class="fragment-image-preview image-viewer-image"
        :class="{ loaded }"
        :src="src"
        :alt="imageAlt"
        draggable="false"
        :style="imageStyle"
        @load="onImageLoad"
        @error="onImageError"
      >
      <p v-if="failed" class="image-viewer-error" role="alert">图片无法显示，可能已到期或格式不受支持。</p>
    </div>
    <footer class="image-viewer-bar image-viewer-tools">
      <div class="image-viewer-zoom" role="group" aria-label="图片缩放">
        <button class="image-viewer-zoom-out" type="button" aria-label="缩小" title="缩小" :disabled="!zoomed" @click="zoomOut">−</button>
        <button class="image-viewer-zoom-reset" type="button" :aria-label="zoomed ? '恢复适应大小' : '当前已适应窗口'" :title="zoomed ? '恢复适应大小' : '已适应窗口'" :disabled="!zoomed" @click="resetView">{{ zoomLabel }}</button>
        <button class="image-viewer-zoom-in" type="button" aria-label="放大" title="放大" :disabled="scale >= MAX_ZOOM" @click="zoomIn">＋</button>
      </div>
      <div v-if="hasPrev || hasNext" class="image-viewer-nav" role="group" aria-label="图片切换"><button type="button" aria-label="上一张" title="上一张" :disabled="!hasPrev" @click="emit('prev')">‹</button><button type="button" aria-label="下一张" title="下一张" :disabled="!hasNext" @click="emit('next')">›</button></div>
      <p class="image-viewer-hint" :class="{ 'image-viewer-status': saveStatus, error: saveStatusError }" role="status">{{ saveStatus || '双指缩放 · 双击放大 · 长按图片保存' }}</p>
      <button class="primary image-viewer-save" type="button" :disabled="saving" @click="save">{{ saving ? '正在保存…' : '保存图片' }}</button>
    </footer>
  </section>
</template>
