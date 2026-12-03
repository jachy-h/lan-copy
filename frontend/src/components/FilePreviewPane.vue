<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { mountPreview } from '../preview/engine'
import { previewImageMime } from '../ui/imageViewer'
import ImageViewerDialog from './ImageViewerDialog.vue'

const props = defineProps<{ path: string }>()
const emit = defineEmits<{ close: [] }>()
const root = ref<HTMLElement | null>(null)
const imageElement = ref<HTMLImageElement | null>(null)
const imageOpen = ref(false)
let preview: { destroy(): void } | null = null
const title = computed(() => props.path.split('/').pop() || props.path)
const downloadHref = computed(() => `/files/${encodeURIComponent(props.path)}`)
const imageMime = computed(() => previewImageMime(props.path))
const imageSrc = computed(() => `/preview-files/${encodeURIComponent(props.path)}`)

function openImage() {
  if (imageMime.value) imageOpen.value = true
}
function onImageOpen(value: boolean) {
  imageOpen.value = value
  if (!value) void nextTick(() => imageElement.value?.focus())
}

onMounted(() => {
  if (root.value && props.path && !imageMime.value) preview = mountPreview(root.value, props.path)
})
onBeforeUnmount(() => { preview?.destroy(); preview = null })
</script>

<template>
  <section ref="root" class="inline-preview" aria-label="文件预览">
    <header class="preview-toolbar preview-pane-toolbar">
      <button id="previewBack" class="secondary" type="button" aria-label="返回列表" @click="emit('close')">← 返回列表</button>
      <h2 id="previewTitle" :title="path">{{ title }}</h2>
      <p id="previewStatus" class="preview-status" role="status">{{ imageMime ? '点击图片全屏查看' : '正在读取文件…' }}</p>
      <div id="previewTools" class="preview-toolbar-tools"></div>
      <div id="textTools" class="preview-text-tools hidden">
        <label for="textEncoding">文本编码</label>
        <select id="textEncoding" aria-label="文本编码"><option value="utf-8">UTF-8</option><option value="gb18030">GB18030 / GBK</option><option value="utf-16le">UTF-16 LE</option><option value="utf-16be">UTF-16 BE</option></select>
      </div>
      <a id="previewDownload" class="secondary" :href="downloadHref" :download="title">下载</a>
      <button id="previewClose" class="secondary preview-close" type="button" aria-label="关闭预览" @click="emit('close')">×</button>
    </header>
    <section v-if="imageMime" id="previewContent" class="preview-content" aria-label="图片内容" tabindex="0">
      <img
        ref="imageElement"
        class="preview-image"
        :src="imageSrc"
        :alt="title"
        tabindex="0"
        role="button"
        :aria-label="`${title}，全屏查看`"
        @click="openImage"
        @keydown.enter.prevent="openImage"
        @keydown.space.prevent="openImage"
      >
    </section>
    <section v-else id="previewContent" class="preview-content" aria-label="文件内容" tabindex="0"></section>
    <div id="previewFooter" class="preview-footer"></div>
    <ImageViewerDialog
      :open="imageOpen"
      :src="imageSrc"
      :alt="title"
      :filename="title"
      :mime="imageMime || ''"
      @update:open="onImageOpen"
    />
  </section>
</template>
