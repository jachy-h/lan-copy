<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { mountPreview } from '../preview/engine'
import { previewImageMime } from '../ui/imageViewer'
import ImageViewerDialog from './ImageViewerDialog.vue'

const params = new URLSearchParams(location.search)
const path = params.get('path') || ''
const title = path.split('/').pop() || '文件预览'
const parentPath = path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : ''
const from = params.get('from') || ''
const backHref = from === 'transfer' ? '/transfer-text' : /^\/(?![\\/])/.test(from) ? from : `/#${new URLSearchParams({ path: parentPath })}`
const downloadHref = path ? `/files/${encodeURIComponent(path)}` : undefined
const imageMime = computed(() => previewImageMime(path))
const imageSrc = computed(() => `/preview-files/${encodeURIComponent(path)}`)
const imageOpen = ref(false)
const root = ref<HTMLElement | null>(null)
const imageElement = ref<HTMLImageElement | null>(null)
let preview: { destroy(): void } | null = null

function openImage() {
  if (imageMime.value) imageOpen.value = true
}
function onImageOpen(value: boolean) {
  imageOpen.value = value
  if (!value) void nextTick(() => imageElement.value?.focus())
}

onMounted(() => {
  document.title = `${title} · Lan Copy`
  if (root.value && path && !imageMime.value) preview = mountPreview(root.value, path)
})
onBeforeUnmount(() => { preview?.destroy(); preview = null })
</script>

<template>
  <main ref="root" class="preview-shell">
    <header class="preview-toolbar">
      <a id="previewBack" class="secondary" :href="backHref">← 返回列表</a>
      <h1 id="previewTitle">{{ title }}</h1>
      <p id="previewStatus" class="preview-status" role="status">{{ imageMime ? '点击图片全屏查看' : '正在读取文件…' }}</p>
      <div id="previewTools" class="preview-toolbar-tools"></div>
      <div id="textTools" class="preview-text-tools hidden">
        <label for="textEncoding">文本编码</label>
        <select id="textEncoding" aria-label="文本编码"><option value="utf-8">UTF-8</option><option value="gb18030">GB18030 / GBK</option><option value="utf-16le">UTF-16 LE</option><option value="utf-16be">UTF-16 BE</option></select>
      </div>
      <a id="previewDownload" class="secondary" :class="{hidden:!downloadHref}" :href="downloadHref" :download="title">下载</a>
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
    <p class="preview-footnote">文件通过局域网直接读取 · 预览失败时可下载原文件</p>
    <ImageViewerDialog
      :open="imageOpen"
      :src="imageSrc"
      :alt="title"
      :filename="title"
      :mime="imageMime || ''"
      @update:open="onImageOpen"
    />
  </main>
</template>
