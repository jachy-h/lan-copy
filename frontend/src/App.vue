<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import AppHeader from './components/AppHeader.vue'
import FileExplorer from './components/FileExplorer.vue'
import FragmentTransfer from './components/FragmentTransfer.vue'
import PluginManager from './components/PluginManager.vue'
import PrintQueue from './components/PrintQueue.vue'
import UploadProgress from './components/UploadProgress.vue'
import { close as closeContextMenu } from './ui/contextMenu'

type Page = 'files' | 'transfer' | 'print' | 'plugins'
type NavPage = Exclude<Page, 'plugins'>
function currentPage(): Page {
  if (location.pathname === '/print-queue' || location.pathname === '/print.html') return 'print'
  if (location.pathname === '/transfer-text' || location.pathname === '/transfer.html') return 'transfer'
  if (location.pathname === '/plugins' || location.pathname === '/plugins.html' || location.pathname.startsWith('/plugins/')) return 'plugins'
  return 'files'
}
const page = ref<Page>(currentPage())
const mainEl = ref<HTMLElement | null>(null)
const SCROLL_PREFIX = 'lan-copy.scroll.'
let lastPageKey = ''
function pageKey() { return `${location.pathname}${location.search}${location.hash}` }
function readScroll(key: string) {
  try { return Number(sessionStorage.getItem(SCROLL_PREFIX + key)) || 0 } catch { return 0 }
}
function saveScroll(key: string) {
  if (!key) return
  try { sessionStorage.setItem(SCROLL_PREFIX + key, String(window.scrollY)) } catch {}
}
function restoreScroll(key: string) {
  const top = readScroll(key)
  if (window.scrollY === top) return
  try { window.scrollTo({ top, left: 0, behavior: 'auto' }) } catch {}
}
function returnFilesHref() {
  const from = new URLSearchParams(location.search).get('from') || ''
  return /^\/(?:[?#]|$)/.test(from) ? from : '/'
}
const filesHref = ref(page.value === 'files' ? location.pathname + location.search + location.hash : returnFilesHref())
const sharedPrintPath = ref(new URLSearchParams(location.search).get('file') || '')
const draft = ref('')
let shutdown = false
function onShutdown() { shutdown = true }
function updateTitle() { document.title = `${{files:'内网空间', transfer:'碎片快传', print:'打印队列', plugins:'插件服务'}[page.value]} · Lan Copy` }
async function syncRoute() {
  closeContextMenu(false)
  saveScroll(lastPageKey)
  const previousPage = page.value
  page.value = currentPage()
  sharedPrintPath.value = page.value === 'print' ? new URLSearchParams(location.search).get('file') || '' : ''
  if (page.value === 'files') filesHref.value = location.pathname + location.search + location.hash
  updateTitle()
  await nextTick()
  lastPageKey = pageKey()
  restoreScroll(lastPageKey)
  if (previousPage !== page.value) mainEl.value?.focus({ preventScroll: true })
  if (shutdown) window.dispatchEvent(new Event('lan-copy:shutdown'))
}
function navigate(event: MouseEvent, target: NavPage) {
  if (event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return
  event.preventDefault()
  if (page.value === target) return
  saveScroll(pageKey())
  if (page.value === 'files') filesHref.value = location.pathname + location.search + location.hash
  history.pushState(null, '', target === 'files' ? filesHref.value : target === 'print' ? '/print-queue' : '/transfer-text')
  void syncRoute()
}
function printSharedFile(path: string) {
  saveScroll(pageKey())
  if (page.value === 'files') filesHref.value = location.pathname + location.search + location.hash
  history.pushState(null, '', `/print-queue?${new URLSearchParams({ file: path, from: filesHref.value })}`)
  void syncRoute()
}
function clearSharedPrintFile() {
  const url = new URL(location.href)
  url.searchParams.delete('file')
  history.replaceState(null, '', url.pathname + url.search + url.hash)
  sharedPrintPath.value = ''
}
onMounted(() => {
  updateTitle()
  lastPageKey = pageKey()
  if ('scrollRestoration' in history) history.scrollRestoration = 'manual'
  window.addEventListener('scroll', onScroll, { passive: true })
  window.addEventListener('popstate', syncRoute)
  window.addEventListener('lan-copy:shutdown', onShutdown)
})
onBeforeUnmount(() => {
  saveScroll(pageKey())
  window.removeEventListener('scroll', onScroll)
  window.removeEventListener('popstate', syncRoute)
  window.removeEventListener('lan-copy:shutdown', onShutdown)
})
let scrollFrame = 0
function onScroll() {
  if (scrollFrame) return
  scrollFrame = requestAnimationFrame(() => {
    scrollFrame = 0
    saveScroll(lastPageKey)
  })
}
</script>

<template>
  <a class="skip-link" href="#main-content">跳到主要内容</a>
  <AppHeader :page="page" :files-href="filesHref" @navigate="navigate" />
  <UploadProgress />
  <main id="main-content" ref="mainEl" class="shell" tabindex="-1" :class="{ 'shell-transfer': page === 'transfer', 'shell-print': page === 'print', 'shell-plugins': page === 'plugins' }">
    <FileExplorer v-if="page === 'files'" @print="printSharedFile" />
    <FragmentTransfer v-else-if="page === 'transfer'" v-model="draft" />
    <PrintQueue v-else-if="page === 'print'" :shared-path="sharedPrintPath" @local-file="clearSharedPrintFile" />
    <PluginManager v-else />
  </main>
  <div id="fileMenu" class="file-menu" role="menu" hidden></div>
  <div class="toast" id="toast" role="status" aria-live="polite" aria-atomic="true" popover="manual"></div>
</template>
