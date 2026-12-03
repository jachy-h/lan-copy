<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import AppDialog from './AppDialog.vue'
import ImageViewer from './ImageViewer.vue'
import type { ImageViewerItem } from '../ui/imageViewer'

const props = withDefaults(defineProps<{
  open: boolean
  src: string
  alt?: string
  filename?: string
  mime?: string
  file?: File | null
  items?: ImageViewerItem[]
  startIndex?: number
  headingId?: string
}>(), { alt: '', filename: '', mime: '', file: null, items: () => [], startIndex: 0, headingId: 'fragmentImagePreviewTitle' })
const emit = defineEmits<{ 'update:open': [value: boolean] }>()
const index = ref(0)
let pushed = false
const current = computed<ImageViewerItem>(() => {
  const list = props.items
  if (list.length) return list[Math.min(index.value, list.length - 1)]
  return { src: props.src, alt: props.alt, filename: props.filename, mime: props.mime, file: props.file }
})
watch(() => [props.open, props.items, props.startIndex] as const, ([open]) => {
  if (open) {
    index.value = Math.max(0, Math.min(props.startIndex, Math.max(0, props.items.length - 1)))
    if (!pushed) {
      history.pushState({ ...(history.state || {}), lanCopyImageViewer: true }, '', location.href)
      pushed = true
    }
  }
}, { immediate: true })
function step(delta: number) {
  const next = index.value + delta
  if (next < 0 || next >= props.items.length) return
  index.value = next
}
function closeWithoutHistory() {
  pushed = false
  emit('update:open', false)
}
function requestClose() {
  const cleanHistory = pushed && history.state?.lanCopyImageViewer
  pushed = false
  closeWithoutHistory()
  if (cleanHistory) { try { history.back() } catch {} }
}
function onPopState() {
  if (!props.open) return
  closeWithoutHistory()
}
onMounted(() => window.addEventListener('popstate', onPopState))
onBeforeUnmount(() => window.removeEventListener('popstate', onPopState))
</script>

<template>
  <AppDialog
    :open="open"
    dialog-class="fragment-image-preview-dialog"
    :labelledby="headingId"
    @update:open="(value) => value ? emit('update:open', true) : requestClose()"
  >
    <ImageViewer
      v-if="open"
      :src="current.src"
      :alt="current.alt || ''"
      :filename="current.filename || ''"
      :mime="current.mime || ''"
      :file="current.file || null"
      :heading-id="headingId"
      :has-prev="items.length > 1 && index > 0"
      :has-next="items.length > 1 && index < items.length - 1"
      show-header
      show-close
      @prev="step(-1)"
      @next="step(1)"
      @close="requestClose"
    />
  </AppDialog>
</template>
