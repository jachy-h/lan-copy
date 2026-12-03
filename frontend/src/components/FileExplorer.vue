<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, requestJSON } from '../api/client'
import { parsePluginDialogs, type PluginDialog } from '../api/plugins'
import { setTableMark as updateTableMark } from '../api/tables'
import { copyText, notify, notifyAction } from '../ui/fileUi'
import { isPrintableFile } from '../printing/document'
import { confirm as confirmDialog } from '../ui/dialog'
import { fromEntries, fromFiles, type UploadEntry } from '../upload/uploadTree'
import { beginUpload, cancelUpload, completeUpload, failUpload, prepareUpload, registerUploadAbort, startUpload, updateReading, updateUploadProgress, uploadProgress, waitForPlugin } from '../upload/progress'
import { close as closeContextMenu, open as openContextMenu, register as registerContextMenu, registerPage as registerPageContextMenu } from '../ui/contextMenu'
import EmptyState from './EmptyState.vue'
import FileBreadcrumbs from './FileBreadcrumbs.vue'
import FileListHeader from './FileListHeader.vue'
import FileTree from './FileTree.vue'
import FileExplorerRow, { type FileEntry } from './FileExplorerRow.vue'
import FilePreviewPane from './FilePreviewPane.vue'
import SmartTable from './SmartTable.vue'
import FileEditDialog from './FileEditDialog.vue'
import FileMoveDialog from './FileMoveDialog.vue'
import PluginDialogView from './PluginDialog.vue'

const emit = defineEmits<{ print: [path: string] }>()

interface FilesystemResult { entries: FileEntry[]; protected?: boolean }
interface MenuItem { label?: string; danger?: boolean; separator?: boolean; action?: () => void | Promise<void> }
type Mutation = 'mkdir' | 'move' | 'rename' | 'delete'

const initialParams = new URLSearchParams(location.hash.slice(1))
const currentPath = ref(initialParams.get('path') || '')
const previewPath = ref(initialParams.get('preview') || '')
const tablePath = ref(initialParams.get('table') || '')
const treeOpen = ref(false)
const treeToggle = ref<HTMLButtonElement | null>(null)
const fileTree = ref<InstanceType<typeof FileTree> | null>(null)
const SIDEBAR_MIN = 220
const SIDEBAR_MAX = 480
const sidebarWidth = ref(loadSidebarWidth())
const resizingSidebar = ref(false)
const search = ref(initialParams.get('q') || '')
const coarsePointer = ref(typeof window !== 'undefined' && window.matchMedia?.('(pointer: coarse)').matches)
const selectionMode = ref(false)
const uploadInput = ref<HTMLInputElement | null>(null)
const uploadInProgress = computed(() => ['reading', 'uploading', 'processing'].includes(uploadProgress.phase))
const movingItems = ref<FileEntry[]>([])
const entries = ref<FileEntry[]>([])
const protectedDirectory = ref(false)
const moveProtected = ref(false)
const selectedPaths = ref(new Set<string>())
const selectionAnchor = ref<string | null>(null)
const focusedPath = ref<string | null>(null)
const sortKey = ref<'name' | 'modified' | 'type' | 'size'>('name')
const sortDirection = ref<'ascending' | 'descending'>('ascending')
const hasLoaded = ref(false)
const loadError = ref('')
const summary = ref('正在读取…')
const now = ref(Date.now())
const mutationPending = ref(false)
const editOpen = ref(false)
const editError = ref('')
const editTitle = ref('新建文件夹')
const editValue = ref('')
const editExtension = ref('')
const editItem = ref<FileEntry | null>(null)
const editDirectory = ref('')
const moving = ref<FileEntry | null>(null)
const moveOpen = ref(false)
const movePath = ref('')
const moveFolders = ref<FileEntry[]>([])
const moveError = ref('')
const moveLoading = ref(false)
const movePending = ref(false)
const pluginDialogs = ref<PluginDialog[]>([])
const activePluginDialog = computed(() => pluginDialogs.value[0] ?? null)
const visibleItems = computed(() => {
  const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
  return [...entries.value].sort((a, b) => {
    if (a.directory !== b.directory) return a.directory ? -1 : 1
    let result = 0
    if (sortKey.value === 'modified') result = Date.parse(a.modified) - Date.parse(b.modified)
    else if (sortKey.value === 'size') result = (a.size || 0) - (b.size || 0)
    else if (sortKey.value === 'type') result = collator.compare(a.directory ? '文件夹' : (a.name.split('.').pop() || ''), b.directory ? '文件夹' : (b.name.split('.').pop() || ''))
    else result = collator.compare(a.name, b.name)
    return (sortDirection.value === 'ascending' ? 1 : -1) * (result || collator.compare(a.name, b.name))
  })
})
const mobileSort = computed({
  get: () => `${sortKey.value}:${sortDirection.value}`,
  set: (value: string) => {
    const [key, direction] = value.split(':') as ['name' | 'modified' | 'type' | 'size', 'ascending' | 'descending']
    sortKey.value = key
    sortDirection.value = direction
    try { localStorage.setItem('lan-copy.files.sort', key); localStorage.setItem('lan-copy.files.direction', direction) } catch {}
  },
})
const moveLabel = computed(() => movingItems.value.length > 1 ? `${movingItems.value.length} 个项目` : movingItems.value[0]?.name || '')
const folderCount = computed(() => entries.value.filter(item => item.directory).length)
const displaySummary = computed(() => search.value.trim() ? `${visibleItems.value.length} 个匹配项（含子文件夹）` : `${folderCount.value} 个文件夹 · ${entries.value.length - folderCount.value} 个文件`)
const breadcrumbs = computed(() => {
  const parts = currentPath.value ? currentPath.value.split('/') : []
  return [{ name: '全部文件', path: '' }, ...parts.map((name, index) => ({ name, path: parts.slice(0, index + 1).join('/') }))]
})
const moveBreadcrumbs = computed(() => {
  const parts = movePath.value ? movePath.value.split('/') : []
  return [{ name: '全部文件', path: '' }, ...parts.map((name, index) => ({ name, path: parts.slice(0, index + 1).join('/') }))]
})
const localhostAccess = ['localhost', '127.0.0.1', '::1', '[::1]'].includes(location.hostname)
const RECENT_WINDOW_MS = 4 * 60 * 60 * 1000
let searchTimer: ReturnType<typeof setTimeout> | undefined
let skipSearchLoad = false
let eventRefreshTimer: ReturnType<typeof setTimeout> | undefined
let fallbackRefreshTimer: ReturnType<typeof setInterval> | undefined
let freshTagTimer: ReturnType<typeof setInterval> | undefined
let directoryController: AbortController | null = null
let requestVersion = 0
let moveVersion = 0
let lastListing = ''
let events: EventSource | null = null
let stopped = false
let uploadActive = false
let lastUploadCollect: ((progress: (count: number) => void) => Promise<UploadEntry[]>) | null = null
let dragDepth = 0
let previewReturnFocus: HTMLElement | null = null
let tableReturnFocus: HTMLElement | null = null
let previewReturnPath = ''
let tableReturnPath = ''
let listScrollHref = ''
const LIST_SCROLL_KEY = 'lan-copy.files.list-scroll'
function listHref() { return `${location.pathname}${location.search}${location.hash}` }
type ScrollMap = Record<string, number>
function readScrollMap(): ScrollMap {
  try {
    const value = JSON.parse(sessionStorage.getItem(LIST_SCROLL_KEY) || 'null') as ScrollMap | { href?: string; top?: number } | null
    if (!value || typeof value !== 'object') return {}
    if ('href' in value && typeof value.href === 'string') return { [value.href]: Number(value.top) || 0 }
    return value as ScrollMap
  } catch { return {} }
}
function saveListScroll() {
  const list = document.querySelector<HTMLElement>('#entries')
  if (!list) return
  try {
    const map = readScrollMap()
    map[listScrollHref || listHref()] = list.scrollTop
    sessionStorage.setItem(LIST_SCROLL_KEY, JSON.stringify(map))
  } catch {}
}
function restoreListScroll() {
  const saved = readScrollMap()[listHref()]
  if (!Number.isFinite(saved)) return
  const list = document.querySelector<HTMLElement>('#entries')
  if (list) list.scrollTop = saved || 0
}
function stateHash(preview = previewPath.value, table = tablePath.value) {
  const params = new URLSearchParams()
  if (currentPath.value) params.set('path', currentPath.value)
  if (search.value.trim()) params.set('q', search.value.trim())
  if (preview) params.set('preview', preview)
  if (table) params.set('table', table)
  const value = params.toString()
  return value ? `#${value}` : ''
}
function replaceListUrl() {
  try { history.replaceState(history.state, '', `${location.pathname}${location.search}${stateHash()}`) } catch {}
}
function pushOverlayState() {
  try {
    history.pushState({ lanCopyOverlay: true, listScroll: document.querySelector<HTMLElement>('#entries')?.scrollTop || 0 }, '', `${location.pathname}${location.search}${stateHash()}`)
  } catch {}
}

function formatBytes(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  const unit = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), 4)
  return `${(bytes / 1024 ** unit).toFixed(1)} ${['B', 'KB', 'MB', 'GB', 'TB'][unit]}`
}
function isRecent(value: string) { const age = now.value - Date.parse(value); return Number.isFinite(Date.parse(value)) && age >= 0 && age < RECENT_WINDOW_MS }
function dateLabel(value: string) { return new Date(value).toLocaleString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' }) }
function highlightParts(name: string) {
  const query = search.value.trim()
  if (!query) return [{ text: name, mark: false }]
  const pattern = new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'giu')
  const parts: { text: string; mark: boolean }[] = []
  let position = 0
  for (const match of name.matchAll(pattern)) {
    if (match.index > position) parts.push({ text: name.slice(position, match.index), mark: false })
    parts.push({ text: match[0], mark: true }); position = match.index + match[0].length
  }
  if (!parts.length) return [{ text: name, mark: false }]
  if (position < name.length) parts.push({ text: name.slice(position), mark: false })
  return parts
}
function isSelected(item: FileEntry) { return selectedPaths.value.has(item.path) }
function entryType(item: FileEntry) { return item.directory ? '文件夹' : item.name.includes('.') ? `${item.name.split('.').pop()!.toUpperCase()} 文件` : '文件' }
function isCSVFile(item: FileEntry) { return !item.directory && /\.csv$/i.test(item.name) }
function entryIcon(item: FileEntry) { return item.directory ? '▱' : item.name.split('.').pop()?.slice(0, 4) || '文件' }
function previewHref(item: FileEntry) { const params = new URLSearchParams({ path: item.path, from: location.pathname + location.search + location.hash }); return `/preview.html?${params}` }
function shareHref(item: FileEntry) {
  if (item.directory) return new URL(`/#${new URLSearchParams({ path: item.path })}`, location.origin).href
  return new URL(`/preview.html?${new URLSearchParams({ path: item.path })}`, location.origin).href
}
function shareLinkText(items: FileEntry[]) { return items.map(item => `${item.name}： ${shareHref(item)}`).join('\n') }
async function copyShareLinks(items: FileEntry[]) {
  const copied = await copyText(shareLinkText(items))
  notify(copied ? `已复制${items.length > 1 ? `${items.length} 个` : ''}分享链接` : '无法访问剪贴板，请检查浏览器权限', !copied)
}
function thumbnailHref(item: FileEntry) { return `/thumbnails/${encodeURIComponent(item.path)}?${new URLSearchParams({ v: `${item.modified}-${item.size}` })}` }
function requestPath(path: string) { return `/api/filesystem?${new URLSearchParams({ path, q: search.value.trim() })}` }
function parentPath(path: string) { return path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '' }
function clampSidebarWidth(width: number) {
  return Math.max(SIDEBAR_MIN, Math.min(SIDEBAR_MAX, Math.round(width)))
}
function defaultSidebarWidth() {
  return Math.min(320, Math.max(240, Math.round(window.innerWidth * 0.17)))
}
function loadSidebarWidth() {
  try {
    const saved = Number(localStorage.getItem('lan-copy.files.tree-width'))
    if (Number.isFinite(saved) && saved > 0) return clampSidebarWidth(saved)
  } catch {}
  return defaultSidebarWidth()
}
function saveSidebarWidth() {
  try { localStorage.setItem('lan-copy.files.tree-width', String(sidebarWidth.value)) } catch {}
}
let resizePointerId: number | null = null
let resizeStartX = 0
let resizeStartWidth = 0
function startSidebarResize(event: PointerEvent) {
  if (event.button !== 0) return
  resizePointerId = event.pointerId
  resizeStartX = event.clientX
  resizeStartWidth = sidebarWidth.value
  resizingSidebar.value = true
  ;(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId)
  event.preventDefault()
}
function moveSidebarResize(event: PointerEvent) {
  if (!resizingSidebar.value || event.pointerId !== resizePointerId) return
  sidebarWidth.value = clampSidebarWidth(resizeStartWidth + event.clientX - resizeStartX)
}
function endSidebarResize(event: PointerEvent) {
  if (event.pointerId !== resizePointerId) return
  resizingSidebar.value = false
  resizePointerId = null
  try { (event.currentTarget as HTMLElement).releasePointerCapture(event.pointerId) } catch {}
  saveSidebarWidth()
}
function resetSidebarWidth() {
  sidebarWidth.value = defaultSidebarWidth()
  saveSidebarWidth()
}
function resizeSidebarBy(delta: number) {
  sidebarWidth.value = clampSidebarWidth(sidebarWidth.value + delta)
  saveSidebarWidth()
}
function onSidebarResizeKey(event: KeyboardEvent) {
  if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
    event.preventDefault()
    resizeSidebarBy(event.key === 'ArrowLeft' ? -16 : 16)
  } else if (event.key === 'Home' || event.key === 'End') {
    event.preventDefault()
    sidebarWidth.value = event.key === 'Home' ? SIDEBAR_MIN : SIDEBAR_MAX
    saveSidebarWidth()
  }
}

async function loadDirectory() {
  if (stopped || document.hidden) return
  if (searchTimer) clearTimeout(searchTimer)
  directoryController?.abort()
  const controller = new AbortController(); directoryController = controller
  const version = ++requestVersion
  loadError.value = ''
  try {
    const result = await requestJSON<FilesystemResult>(requestPath(currentPath.value), { cache: 'no-store', signal: controller.signal })
    if (version !== requestVersion || controller.signal.aborted) return
    hasLoaded.value = true
    if (events?.readyState === EventSource.OPEN) stopFallbackRefresh()
    const signature = JSON.stringify({ query: search.value.trim(), result })
    if (signature === lastListing) { window.dispatchEvent(new Event('lan-copy:data-updated')); return }
    lastListing = signature
    entries.value = result.entries
    protectedDirectory.value = Boolean(result.protected)
    const valid = new Set(entries.value.map(item => item.path))
    selectedPaths.value = new Set([...selectedPaths.value].filter(path => valid.has(path)))
    summary.value = displaySummary.value
    window.dispatchEvent(new Event('lan-copy:data-updated'))
    void nextTick(restoreListScroll)
  } catch (error) {
    if (version !== requestVersion || controller.signal.aborted || (error instanceof Error && error.name === 'AbortError')) return
    startFallbackRefresh()
    if (currentPath.value && error instanceof ApiError && error.status === 404) { notify('原文件夹已被移动，已返回全部文件'); navigate(''); return }
    window.dispatchEvent(new Event('lan-copy:data-failed'))
    lastListing = ''
    if (!hasLoaded.value) entries.value = []
    loadError.value = message(error, '读取失败，请重试')
    summary.value = hasLoaded.value ? '刷新失败，显示上次内容' : '读取失败，请重试'
    notify(loadError.value, true)
  } finally {
    if (directoryController === controller) directoryController = null
  }
}
function message(error: unknown, fallback: string) { if (error instanceof TypeError) return '网络连接中断，请检查局域网连接后重试'; return error instanceof Error ? error.message : fallback }
function selectorEscape(value: string) { return typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(value) : value.replace(/[\\"]/g, '\\$&') }
function navigate(path: string) {
  if (path === currentPath.value && !previewPath.value && !tablePath.value) return
  saveListScroll()
  closeContextMenu(false); directoryController?.abort()
  treeOpen.value = false
  selectionMode.value = false
  previewPath.value = ''
  tablePath.value = ''
  currentPath.value = path; lastListing = ''; hasLoaded.value = false; protectedDirectory.value = false; entries.value = []; selectedPaths.value.clear(); selectionAnchor.value = null; focusedPath.value = null; summary.value = '正在读取…'
  history.pushState(null, '', `${location.pathname}${location.search}${stateHash()}`)
  listScrollHref = listHref()
  void fileTree.value?.reveal(path)
  void loadDirectory()
}
function goParent() { navigate(currentPath.value.includes('/') ? currentPath.value.slice(0, currentPath.value.lastIndexOf('/')) : '') }
function setSort(key: 'name' | 'modified' | 'type' | 'size') {
  if (sortKey.value === key) sortDirection.value = sortDirection.value === 'ascending' ? 'descending' : 'ascending'
  else { sortKey.value = key; sortDirection.value = 'ascending' }
  try { localStorage.setItem('lan-copy.files.sort', key); localStorage.setItem('lan-copy.files.direction', sortDirection.value) } catch {}
}
function selectRow(item: FileEntry, event: MouseEvent | KeyboardEvent) {
  focusedPath.value = item.path
  const target = event.target instanceof Element ? event.target : null
  const actionTarget = Boolean(target?.closest('button,a,[role=button]'))
  if (coarsePointer.value && event instanceof MouseEvent && !event.ctrlKey && !event.metaKey && !event.shiftKey) {
    if (selectionMode.value) {
      toggleItemSelection(item)
      return
    }
    if (!actionTarget) { openEntry(item, event.currentTarget as HTMLElement); return }
    return
  }
  if (event.shiftKey && selectionAnchor.value) {
    const start = visibleItems.value.findIndex(entry => entry.path === selectionAnchor.value), end = visibleItems.value.findIndex(entry => entry.path === item.path)
    if (start >= 0 && end >= 0) {
      const selection = new Set(event.ctrlKey || event.metaKey ? selectedPaths.value : [])
      visibleItems.value.slice(Math.min(start, end), Math.max(start, end) + 1).forEach(entry => selection.add(entry.path)); selectedPaths.value = selection
    }
  } else if (event.ctrlKey || event.metaKey) {
    const selection = new Set(selectedPaths.value)
    selection.has(item.path) ? selection.delete(item.path) : selection.add(item.path)
    selectedPaths.value = selection; selectionAnchor.value = item.path
  } else { selectedPaths.value = new Set([item.path]); selectionAnchor.value = item.path }
}
function selectContextItem(item: FileEntry) {
  focusedPath.value = item.path
  if (!selectedPaths.value.has(item.path)) { selectedPaths.value = new Set([item.path]); selectionAnchor.value = item.path }
}
function clearSelection() { selectedPaths.value = new Set(); selectionAnchor.value = null }
function toggleTreeDrawer() {
  treeOpen.value = !treeOpen.value
  void nextTick(() => {
    if (treeOpen.value) document.querySelector<HTMLElement>('.explorer-sidebar .tree-row.active .tree-label, .explorer-sidebar .tree-label')?.focus()
    else treeToggle.value?.focus()
  })
}
function closeTreeDrawer() { treeOpen.value = false; void nextTick(() => treeToggle.value?.focus()) }
function onTreeKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') { event.preventDefault(); closeTreeDrawer(); return }
  if (event.key !== 'Tab' || !coarsePointer.value) return
  const focusable = [...document.querySelectorAll<HTMLElement>('.explorer-sidebar button, .explorer-sidebar [tabindex="0"]')].filter(el => !el.hasAttribute('disabled'))
  if (!focusable.length) return
  const first = focusable[0], last = focusable[focusable.length - 1]
  if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus() }
  else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus() }
}
const selectedItems = computed(() => entries.value.filter(item => selectedPaths.value.has(item.path)))

function openEntry(item: FileEntry, trigger: HTMLElement | null = document.activeElement as HTMLElement) {
  if (coarsePointer.value && selectionMode.value) { toggleItemSelection(item); return }
  if (item.directory) navigate(item.path)
  else if (item.table && !item.protected) openTable(item.path, trigger)
  else if (item.previewType) openPreview(item.path, trigger)
  else notify('该文件格式暂不支持预览')
}
function downloadEntry(item: FileEntry) {
  const link = document.createElement('a')
  link.href = `/files/${encodeURIComponent(item.path)}`
  link.download = item.name
  document.body.append(link)
  link.click()
  setTimeout(() => link.remove(), 0)
}

function chooseUpload() {
  if (uploadInProgress.value) { notify('正在上传，请等待本次完成后再选择文件', true); return }
  uploadInput.value?.click()
}
function retryUpload() { if (!uploadActive && lastUploadCollect) void uploadToFolder(lastUploadCollect) }
function onUploadPicked(event: Event) {
  const input = event.target as HTMLInputElement
  const files = [...(input.files || [])]
  input.value = ''
  if (files.length) void uploadToFolder(progress => Promise.resolve(fromFiles(files, false, progress)))
}
function createFolder() {
  if (protectedDirectory.value) return
  openEdit(null, currentPath.value)
}
function focusRow(path: string) {
  if (!path) { document.querySelector<HTMLElement>('.tree-row .tree-label')?.focus(); return }
  void nextTick(() => {
    const row = document.querySelector<HTMLElement>(`.explorer-row[data-path="${selectorEscape(path)}"]`)
    if (row) row.focus()
  })
}
function toggleSelectionMode() {
  selectionMode.value = !selectionMode.value
  if (!selectionMode.value && selectedPaths.value.size) clearSelection()
}
function toggleItemSelection(item: FileEntry) {
  const selection = new Set(selectedPaths.value)
  selection.has(item.path) ? selection.delete(item.path) : selection.add(item.path)
  selectedPaths.value = selection
  selectionAnchor.value = item.path
  focusedPath.value = item.path
}
function selectAllItems() {
  selectionMode.value = true
  selectedPaths.value = new Set(visibleItems.value.map(item => item.path))
  selectionAnchor.value = visibleItems.value[0]?.path || null
}
function openPreview(path: string, trigger: HTMLElement | null = document.activeElement as HTMLElement) {
  saveListScroll()
  const parent = parentPath(path)
  if (parent !== currentPath.value) {
    closeContextMenu(false); directoryController?.abort()
    currentPath.value = parent; lastListing = ''; hasLoaded.value = false; protectedDirectory.value = false; entries.value = []; selectedPaths.value.clear(); selectionAnchor.value = null; focusedPath.value = null; summary.value = '正在读取…'
    void loadDirectory()
  }
  treeOpen.value = false
  tablePath.value = ''
  previewReturnFocus = trigger
  previewReturnPath = (trigger as HTMLElement | null)?.dataset?.path || path
  previewPath.value = path
  pushOverlayState()
  void fileTree.value?.reveal(parent)
  void nextTick(() => document.querySelector<HTMLElement>('#previewBack')?.focus())
}
function closePreview(fromHistory = false) {
  if (!previewPath.value) return
  const cleanHistory = !fromHistory && history.state?.lanCopyOverlay
  previewPath.value = ''
  if (!fromHistory) replaceListUrl()
  listScrollHref = listHref()
  void nextTick(() => {
    if (previewReturnFocus?.isConnected) previewReturnFocus.focus({ preventScroll: true })
    else {
      const row = document.querySelector<HTMLElement>(`.explorer-row[data-path="${selectorEscape(previewReturnPath)}"]`)
      if (row) row.focus({ preventScroll: true })
      else document.querySelector<HTMLElement>('.tree-row .tree-label')?.focus({ preventScroll: true })
    }
    restoreListScroll()
    previewReturnFocus = null; previewReturnPath = ''
  })
  if (cleanHistory) { try { history.back() } catch {} }
}
function openTable(path: string, trigger: HTMLElement | null = document.activeElement as HTMLElement) {
  saveListScroll()
  const parent = parentPath(path)
  if (parent !== currentPath.value) {
    closeContextMenu(false); directoryController?.abort()
    currentPath.value = parent; lastListing = ''; hasLoaded.value = false; protectedDirectory.value = false; entries.value = []; selectedPaths.value.clear(); selectionAnchor.value = null; focusedPath.value = null; summary.value = '正在读取…'
    void loadDirectory()
  }
  treeOpen.value = false
  previewPath.value = ''
  tableReturnFocus = trigger
  tableReturnPath = (trigger as HTMLElement | null)?.dataset?.path || path
  tablePath.value = path
  pushOverlayState()
  void fileTree.value?.reveal(parent)
  void nextTick(() => document.querySelector<HTMLElement>('#tableBack')?.focus())
}
function closeTable(fromHistory = false) {
  if (!tablePath.value) return
  const cleanHistory = !fromHistory && history.state?.lanCopyOverlay
  tablePath.value = ''
  if (!fromHistory) replaceListUrl()
  listScrollHref = listHref()
  void nextTick(() => {
    if (tableReturnFocus?.isConnected) tableReturnFocus.focus({ preventScroll: true })
    else {
      const row = document.querySelector<HTMLElement>(`.explorer-row[data-path="${selectorEscape(tableReturnPath)}"]`)
      if (row) row.focus({ preventScroll: true })
      else document.querySelector<HTMLElement>('.tree-row .tree-label')?.focus({ preventScroll: true })
    }
    restoreListScroll()
    tableReturnFocus = null; tableReturnPath = ''
  })
  if (cleanHistory) { try { history.back() } catch {} }
}
function previewFromTable() {
  if (!tablePath.value) return
  openPreview(tablePath.value, tableReturnFocus)
}
function canChange(item: FileEntry) { return !item.protected && !item.containsProtected }
function protectedTarget(path: string) { return path === currentPath.value ? protectedDirectory.value : Boolean(itemAt(path)?.protected) }
function itemAt(path: string) { return entries.value.find(item => item.path === path) }
function fileMenuItems(trigger: HTMLElement | null): MenuItem[] {
  const items = selectedItems.value, item = items.length === 1 ? items[0] : null
  const actionTrigger = trigger?.matches('.explorer-row') ? trigger.querySelector<HTMLElement>('.row-menu-button') || trigger : trigger
  const actions: MenuItem[] = []
  if (item?.directory ? !item.protected : !protectedDirectory.value) actions.push({ label: item?.directory ? '在此文件夹中新建文件夹' : '新建文件夹', action: () => openEdit(null, item?.directory ? item.path : currentPath.value) })
  if (items.length === 1 && item) {
    const csv = isCSVFile(item)
    if (item.directory || item.table || item.previewType) {
      actions.push({ label: item.directory ? '打开' : item.table ? '打开表格' : '预览', action: () => openEntry(item, trigger) })
    }
    if (csv && !item.protected) {
      actions.push({ label: item.table ? '取消表格标记' : '标记为智能表格', action: () => setTableMark(item, !item.table) })
    }
    if (item.table) actions.push({ label: '预览原文件', action: () => openPreview(item.path, trigger) })
    if (!item.directory) actions.push({ label: '在新标签页打开', action: () => { window.open(previewHref(item), '_blank', 'noopener') } })
    if (!item.directory) actions.push({ label: '下载', action: () => downloadEntry(item) })
    if (!item.directory && isPrintableFile(item.path)) actions.push({ label: '打印', action: () => emit('print', item.path) })
    if (!item.directory && localhostAccess) actions.push({ label: '打开所在文件夹', action: () => openContainingFolder(item, actionTrigger) })
    if (canChange(item)) actions.push({ label: '移动…', action: () => openMove(item) }, { label: '重命名', action: () => openEdit(item) }, { label: '删除', danger: true, action: () => deleteEntry(item) })
  }
  if (items.length > 1 && items.some(canChange)) actions.push({ label: '移动所选…', action: () => openMoveSelected() }, { label: '删除所选', danger: true, action: () => deleteSelected() })
  actions.push({ label: items.length > 1 ? '复制所选分享链接' : '复制分享链接', action: () => copyShareLinks(items) })
  return actions
}
async function setTableMark(item: FileEntry, marked: boolean) {
  try {
    await updateTableMark(item.path, marked)
    notify(marked ? '已标记为智能表格' : '已取消表格标记')
    await loadDirectory()
    if (!marked && tablePath.value === item.path) closeTable()
  } catch (error) {
    notify(message(error, marked ? '标记智能表格失败' : '取消表格标记失败'), true)
  }
}
function pageMenuItems(): MenuItem[] {
  return [
    ...(!protectedDirectory.value ? [{ label: '上传文件…', action: chooseUpload }, { label: '新建文件夹', action: () => openEdit(null, currentPath.value) }, { separator: true }] : []),
    { label: selectionMode.value ? '完成选择' : '选择项目', action: toggleSelectionMode },
    { label: '全选', action: selectAllItems },
    { label: '刷新文件列表', action: loadDirectory },
    ...(currentPath.value ? [{ label: '返回全部文件', action: () => navigate('') }] : []),
    { label: '复制当前页面地址', action: async () => { const ok = await copyText(location.href); notify(ok ? '页面地址已复制' : '复制失败，请检查浏览器权限', !ok) } },
  ]
}
function openMoreMenu(event: MouseEvent) {
  event.stopPropagation()
  const button = event.currentTarget as HTMLElement, rect = button.getBoundingClientRect()
  openContextMenu(pageMenuItems(), rect.right, rect.bottom, button)
}
function openRowMenu(event: MouseEvent, item: FileEntry) {
  event.stopPropagation(); selectContextItem(item)
  const button = event.currentTarget as HTMLElement, rect = button.getBoundingClientRect()
  openContextMenu(fileMenuItems(button), rect.right, rect.bottom, button)
}
async function openContainingFolder(item: FileEntry, trigger: HTMLElement | null) {
  if (trigger instanceof HTMLButtonElement) trigger.disabled = true
  try {
    await requestJSON(`/api/files/${encodeURIComponent(item.path)}/folder`, { method: 'POST', headers: { 'X-Lan-Copy-Action': 'folder' } })
    notify('已打开文件所在文件夹')
  } catch (error) { notify(message(error, '无法打开文件所在文件夹'), true) }
  finally { if (trigger instanceof HTMLButtonElement) trigger.disabled = false }
}
async function mutate(action: Mutation, data: Record<string, unknown>, focusPath?: string) {
  if (mutationPending.value) return false
  mutationPending.value = true
  try {
    await requestJSON(`/api/filesystem/${action}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data) })
    notify({ mkdir: '文件夹已创建', move: '已移动', rename: '已重命名', delete: '已删除' }[action])
    if (action === 'move') {
      const source = String(data.path), destination = String(data.destination || ''), name = source.split('/').pop() || source
      const movedPath = destination ? `${destination}/${name}` : name
      const originalParent = source.includes('/') ? source.slice(0, source.lastIndexOf('/')) : ''
      notifyAction('已移动', '撤销', async () => {
        try { await requestJSON('/api/filesystem/move', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path: movedPath, destination: originalParent }) }); notify('已撤销移动'); await loadDirectory(); void fileTree.value?.refresh() }
        catch (error) { notify(message(error, '撤销失败'), true) }
      })
    }
    if (action === 'mkdir' && data.path !== currentPath.value) navigate(String(data.path))
    else { await loadDirectory(); if (focusPath) void nextTick(() => { if (!editOpen.value && !moveOpen.value) focusRow(focusPath) }) }
    void fileTree.value?.refresh()
    return true
  } catch (error) {
    if (editOpen.value) editError.value = message(error, '操作失败')
    if (moveOpen.value) moveError.value = message(error, '操作失败')
    notify(message(error, '操作失败'), true); return false
  } finally { mutationPending.value = false }
}
function openEdit(item: FileEntry | null = null, directory = currentPath.value) {
  if (item ? !canChange(item) : protectedTarget(directory)) return
  editItem.value = item; editDirectory.value = directory; editError.value = ''
  const dot = item && !item.directory ? item.name.lastIndexOf('.') : -1
  editExtension.value = dot > 0 ? item!.name.slice(dot) : ''
  editTitle.value = item ? '重命名' : directory ? `在“${directory.split('/').at(-1)}”中新建文件夹` : '新建文件夹'
  editValue.value = item ? item.name.slice(0, item.name.length - editExtension.value.length) : ''
  editOpen.value = true
}
function submitEdit() {
  const baseName = editValue.value.trim()
  if (!baseName || /[\\/:*?"<>|\x00-\x1f\x7f]/.test(baseName) || baseName === '.' || baseName === '..' || baseName.endsWith('.')) { editError.value = '请输入有效名称，不可包含斜线或特殊字符'; return }
  const name = baseName + editExtension.value, item = editItem.value
  if (item && name === item.name) { editOpen.value = false; return }
  const destination = item ? (item.path.includes('/') ? item.path.slice(0, item.path.lastIndexOf('/')) : '') : editDirectory.value
  const data = item ? { path: item.path, destination, name } : { path: editDirectory.value, name }
  const focusPath = destination ? `${destination}/${name}` : name
  void mutate(item ? 'rename' : 'mkdir', data, focusPath).then(ok => {
    if (!ok) return
    editOpen.value = false
    if (item) {
      const old = item
      notifyAction('已重命名', '撤销', async () => {
        try {
          await requestJSON('/api/filesystem/rename', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path: focusPath, destination: old.path.includes('/') ? old.path.slice(0, old.path.lastIndexOf('/')) : '', name: old.name }) })
          notify('已撤销重命名'); await loadDirectory(); focusRow(old.path)
        } catch (error) { notify(message(error, '撤销失败'), true) }
      })
    }
  })
}
function openMove(item: FileEntry) { openMoveItems([item]) }
function openMoveSelected() { openMoveItems(selectedItems.value) }
function openMoveItems(items: FileEntry[]) {
  const movable = items.filter(canChange)
  if (!movable.length) { notify('所选内容不能移动', true); return }
  movingItems.value = movable
  moving.value = movable[0]
  movePath.value = currentPath.value; moveError.value = ''; moveOpen.value = true
  void loadMoveFolders(movePath.value)
}
function pathInside(path: string, root: string) { return path === root || path.startsWith(root + '/') }
async function loadMoveFolders(path: string) {
  if (!movingItems.value.length) return
  const version = ++moveVersion; moveLoading.value = true; moveError.value = ''; movePath.value = path
  try {
    const result = await requestJSON<FilesystemResult>(`/api/filesystem?${new URLSearchParams({ path })}`, { cache: 'no-store' })
    if (version !== moveVersion) return
    moveProtected.value = Boolean(result.protected)
    moveFolders.value = result.entries.filter(item => item.directory && !item.protected && !movingItems.value.some(moving => pathInside(item.path, moving.path)))
  } catch (error) { if (version === moveVersion) moveError.value = message(error, '无法读取目标文件夹') }
  finally { if (version === moveVersion) moveLoading.value = false }
}
const moveParent = computed(() => {
  const parents = new Set(movingItems.value.map(item => parentPath(item.path)))
  return parents.size === 1 ? [...parents][0] : ''
})
const moveDisabled = computed(() => moveLoading.value || movePending.value || moveProtected.value || !movingItems.value.length || movePath.value === moveParent.value)
async function confirmMove() {
  if (!movingItems.value.length || moveDisabled.value) return
  movePending.value = true
  const items = [...movingItems.value]
  const destination = movePath.value
  try {
    let moved = 0
    for (const item of items) {
      await requestJSON('/api/filesystem/move', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path: item.path, destination }) })
      moved++
    }
    const undoMoves = items.map(item => ({ from: destination ? `${destination}/${item.name}` : item.name, to: parentPath(item.path) }))
    notifyAction(items.length > 1 ? `已移动 ${moved} 项` : '已移动', '撤销', async () => {
      try {
        for (const move of undoMoves) await requestJSON('/api/filesystem/move', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path: move.from, destination: move.to }) })
        notify('已撤销移动'); await loadDirectory(); void fileTree.value?.refresh()
      } catch (error) { notify(message(error, '撤销失败'), true) }
    })
    moveOpen.value = false
    movingItems.value = []; moving.value = null
    selectionMode.value = false; clearSelection()
    await loadDirectory(); void fileTree.value?.refresh()
    if (destination === currentPath.value && items[0]) focusRow(`${destination ? destination + '/' : ''}${items[0].name}`)
  } catch (error) {
    notify(message(error, '移动失败'), true); await loadDirectory()
  } finally { movePending.value = false }
}
function exitSelectionMode() { selectionMode.value = false; clearSelection() }
async function deleteSelected() {
  const items = selectedItems.value.filter(canChange)
  if (!items.length || mutationPending.value) return
  if (!await confirmDialog({
    title: items.length > 1 ? `删除 ${items.length} 个项目？` : '删除文件夹或文件？',
    message: `确定删除所选 ${items.length} 个项目吗？${items.some(item => !item.directory) ? '文件将从共享电脑中删除。' : ''}此操作无法恢复。`,
    confirmText: items.length > 1 ? `删除 ${items.length} 项` : '删除',
    danger: true,
  })) return
  mutationPending.value = true
  const failures: string[] = []
  const recursive: FileEntry[] = []
  try {
    for (const item of items) {
      try {
        await requestJSON('/api/filesystem/delete', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path: item.path }) })
      } catch (error) {
        if (item.directory && error instanceof ApiError && error.body.requiresConfirmation) recursive.push(item)
        else failures.push(item.name)
      }
    }
    let recursiveConfirmed = false
    if (recursive.length) {
      if (await confirmDialog({
        title: '删除整个文件夹？',
        message: `${recursive.length} 个文件夹包含内容。确定删除这些文件夹及其中所有文件和子文件夹吗？此操作无法恢复。`,
        confirmText: '删除全部内容',
        danger: true,
      })) {
        recursiveConfirmed = true
        for (const item of recursive) {
          try { await requestJSON('/api/filesystem/delete', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path: item.path, recursive: true }) }) }
          catch { failures.push(item.name) }
        }
      }
    }
    if (failures.length) notify(`部分项目删除失败：${failures.slice(0, 3).join('、')}${failures.length > 3 ? '…' : ''}`, true)
    else if (recursive.length && !recursiveConfirmed) notify(`已删除 ${items.length - recursive.length} 项；${recursive.length} 个文件夹未删除`, true)
    else notify(`已删除 ${items.length} 项`)
    exitSelectionMode()
    await loadDirectory(); void fileTree.value?.refresh()
    void nextTick(() => document.querySelector<HTMLElement>('#entries')?.focus())
  } finally { mutationPending.value = false }
}
async function deleteEntry(item: FileEntry) {
  if (mutationPending.value || !canChange(item)) return
  mutationPending.value = true
  try {
    if (!await confirmDialog({ title: '删除文件夹或文件？', message: `确定删除“${item.name}”吗？${item.directory ? '' : '文件将从共享电脑中删除。'}`, confirmText: '删除', danger: true })) return
    try { await requestJSON('/api/filesystem/delete', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path: item.path }) }) }
    catch (error) {
      if (!item.directory || !(error instanceof ApiError) || !error.body.requiresConfirmation) throw error
      if (!await confirmDialog({ title: '删除整个文件夹？', message: `“${item.name}”包含内容。确定删除整个文件夹及其中所有文件和子文件夹吗？此操作无法恢复。`, confirmText: '删除全部内容', danger: true })) return
      await requestJSON('/api/filesystem/delete', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path: item.path, recursive: true }) })
    }
    const index = visibleItems.value.findIndex(entry => entry.path === item.path)
    const next = visibleItems.value[index + 1] || visibleItems.value[index - 1]
    notify('已删除'); await loadDirectory(); focusRow(next?.path || '')
  } catch (error) { notify(message(error, '删除失败'), true); await loadDirectory() }
  finally { mutationPending.value = false }
}
function clearSearch() { search.value = ''; void nextTick(() => document.querySelector<HTMLInputElement>('.search-box input')?.focus()) }
watch(search, () => {
  if (skipSearchLoad) { skipSearchLoad = false; return }
  if (searchTimer) clearTimeout(searchTimer)
  directoryController?.abort(); ++requestVersion; hasLoaded.value = false; summary.value = '正在搜索…'
  searchTimer = setTimeout(() => { replaceListUrl(); void loadDirectory() }, 200)
})
function onRowKey(event: KeyboardEvent, item: FileEntry) {
  const index = visibleItems.value.findIndex(entry => entry.path === item.path)
  if (event.key === 'ArrowDown' || event.key === 'ArrowUp' || event.key === 'Home' || event.key === 'End') {
    event.preventDefault()
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? visibleItems.value.length - 1 : Math.max(0, Math.min(visibleItems.value.length - 1, index + (event.key === 'ArrowDown' ? 1 : -1)))
    focusedPath.value = visibleItems.value[next]?.path || null
    nextTick(() => document.querySelector<HTMLElement>(`.explorer-row[data-path="${selectorEscape(focusedPath.value || '')}"]`)?.focus())
  } else if (event.key === 'Enter' && !(event.target as Element).closest('button,a')) { event.preventDefault(); openEntry(item, event.currentTarget as HTMLElement) }
  else if (event.key === ' ' && !(event.target as Element).closest('button,a')) { event.preventDefault(); selectRow(item, { shiftKey: false, ctrlKey: true, metaKey: false } as KeyboardEvent) }
}
function onDocumentKey(event: KeyboardEvent) {
  const target = event.target as Element
  if (event.key === 'Escape' && treeOpen.value) { event.preventDefault(); closeTreeDrawer(); return }
  if (event.defaultPrevented || target.closest('input,textarea,select,[contenteditable=true],dialog') || !document.querySelector<HTMLElement>('#fileMenu')?.hidden) return
  const command = event.ctrlKey || event.metaKey
  if (event.key === 'Escape') {
    if (tablePath.value) { closeTable(); return }
    if (previewPath.value) { closePreview(); return }
    if (selectedPaths.value.size || selectionMode.value) exitSelectionMode()
    return
  }
  if (tablePath.value || previewPath.value || !target.closest('#entries,.explorer-row')) return
  if (command && event.key.toLowerCase() === 'a') { event.preventDefault(); selectedPaths.value = new Set(entries.value.map(item => item.path)); return }
  if (event.key === 'F2' && selectedItems.value.length === 1) { event.preventDefault(); openEdit(selectedItems.value[0]) }
  else if ((event.key === 'Delete' || (event.metaKey && event.key === 'Backspace')) && selectedItems.value.length) { event.preventDefault(); if (selectedItems.value.length > 1 || selectionMode.value) void deleteSelected(); else void deleteEntry(selectedItems.value[0]) }
  else if (command && event.key.toLowerCase() === 'c' && selectedItems.value.length) {
    event.preventDefault(); void copyShareLinks(selectedItems.value)
  }
}
function onDocumentClick(event: MouseEvent) {
  const target = event.target
  if (!(target instanceof Element) || target.closest('.explorer-row, #fileMenu, [role="menu"], .selection-bar, dialog[open]')) return
  if (selectionMode.value) { exitSelectionMode(); return }
  clearSelection()
}
function onPopState() {
  if (location.pathname === '/transfer-text') return
  saveListScroll()
  const params = new URLSearchParams(location.hash.slice(1))
  const path = params.get('path') || ''
  const query = params.get('q') || ''
  const preview = params.get('preview') || ''
  const table = params.get('table') || ''
  const pathChanged = path !== currentPath.value
  const searchChanged = query !== search.value
  if (searchChanged) { skipSearchLoad = true; search.value = query }
  listScrollHref = listHref()
  if (pathChanged || searchChanged || !hasLoaded.value) {
    previewPath.value = ''; tablePath.value = ''; currentPath.value = path; clearSelection(); focusedPath.value = null; lastListing = ''; hasLoaded.value = false; protectedDirectory.value = false; entries.value = []; summary.value = '正在读取…'
    void fileTree.value?.reveal(path)
    void loadDirectory()
  }
  if (preview) {
    previewPath.value = preview; tablePath.value = ''
    void nextTick(() => document.querySelector<HTMLElement>('#previewBack')?.focus())
    return
  }
  if (table) {
    tablePath.value = table; previewPath.value = ''
    void nextTick(() => document.querySelector<HTMLElement>('#tableBack')?.focus())
    return
  }
  if (previewPath.value) closePreview(true)
  if (tablePath.value) closeTable(true)
  void nextTick(restoreListScroll)
}
function scheduleDirectoryRefresh() {
  if (stopped || document.hidden) return
  if (searchTimer) clearTimeout(searchTimer); searchTimer = undefined
  if (eventRefreshTimer) clearTimeout(eventRefreshTimer)
  eventRefreshTimer = setTimeout(() => { eventRefreshTimer = undefined; void loadDirectory(); void fileTree.value?.refresh() }, 100)
}
function startFallbackRefresh() { if (!stopped && !document.hidden && !fallbackRefreshTimer) fallbackRefreshTimer = setInterval(scheduleDirectoryRefresh, 60000) }
function stopFallbackRefresh() { if (fallbackRefreshTimer) clearInterval(fallbackRefreshTimer); fallbackRefreshTimer = undefined }
function onVisibility() {
  if (document.hidden) { directoryController?.abort(); if (searchTimer) clearTimeout(searchTimer); if (eventRefreshTimer) clearTimeout(eventRefreshTimer); eventRefreshTimer = undefined; stopFallbackRefresh() }
  else if (!stopped) { now.value = Date.now(); if (!events || events.readyState !== EventSource.OPEN) startFallbackRefresh(); scheduleDirectoryRefresh() }
}
function onShutdown() { stopped = true; if (searchTimer) clearTimeout(searchTimer); if (eventRefreshTimer) clearTimeout(eventRefreshTimer); stopFallbackRefresh(); directoryController?.abort(); events?.close(); if (freshTagTimer) clearInterval(freshTagTimer) }
function onPageHide() { if (freshTagTimer) clearInterval(freshTagTimer) }
function connectEvents() {
  if (!window.EventSource) { startFallbackRefresh(); return }
  events?.close()
  events = new EventSource('/api/events')
  events.addEventListener('change', event => { let change: { files?: boolean }; try { change = JSON.parse((event as MessageEvent).data) } catch { change = { files: true } }; if (change.files) scheduleDirectoryRefresh() })
  events.onopen = () => { stopFallbackRefresh(); scheduleDirectoryRefresh() }
  events.onerror = startFallbackRefresh
}
function onPageShow(event: PageTransitionEvent) { if (!event.persisted) return; now.value = Date.now(); if (!freshTagTimer) freshTagTimer = setInterval(() => { if (!document.hidden) now.value = Date.now() }, 60000); if (!events || events.readyState === EventSource.CLOSED) connectEvents(); else scheduleDirectoryRefresh() }

function directoryTarget(path: string) { const item = itemAt(path); return !item || item.directory }
function internalDragOver(event: DragEvent, target: string) {
  if (protectedTarget(target) || !directoryTarget(target)) return
  const types = event.dataTransfer?.types || []
  if (!types.includes('application/x-lan-copy-path') && !types.includes('Files')) return
  event.preventDefault(); if (event.dataTransfer) event.dataTransfer.dropEffect = types.includes('Files') ? 'copy' : 'move'
  ;(event.currentTarget as HTMLElement).classList.add('drop-target')
}
function internalDragLeave(event: DragEvent) { (event.currentTarget as HTMLElement).classList.remove('drop-target') }
function droppedUpload(event: DragEvent): ((progress: (count: number) => void) => Promise<UploadEntry[]>) | null {
  const data = event.dataTransfer
  if (!data) return null
  const items = [...(data.items || [])].filter(item => item.kind === 'file')
  const roots = items.map(item => (item as DataTransferItem & { getAsEntry?: () => FileSystemEntry | null; webkitGetAsEntry?: () => FileSystemEntry | null }).getAsEntry?.() || (item as DataTransferItem & { webkitGetAsEntry?: () => FileSystemEntry | null }).webkitGetAsEntry?.())
  const files = [...(data.files || [])]
  if (roots.some(Boolean) && !roots.every(Boolean)) { notify('部分拖入内容无法读取，请检查权限后重试', true); return null }
  return progress => roots.length && roots.every(Boolean) ? fromEntries(roots as FileSystemEntry[], progress) : Promise.resolve(fromFiles(files, false, progress))
}
function internalDrop(event: DragEvent, target: string) {
  const types = event.dataTransfer?.types || []
  if (!types.includes('application/x-lan-copy-path') && !types.includes('Files')) return
  if (!directoryTarget(target)) return
  event.preventDefault(); event.stopPropagation(); (event.currentTarget as HTMLElement).classList.remove('drop-target')
  dragDepth = 0; document.querySelector('.explorer')?.classList.remove('upload-dragging')
  if (protectedTarget(target)) return
  if (types.includes('Files')) {
    const collect = droppedUpload(event)
    if (collect) void uploadToFolder(collect, target)
    return
  }
  const source = event.dataTransfer?.getData('application/x-lan-copy-path')
  if (source && (!itemAt(source) || canChange(itemAt(source)!))) void mutate('move', { path: source, destination: target })
}
function externalFiles(event: DragEvent) { return event.dataTransfer?.types.includes('Files') }
function resetExternalDrag() { dragDepth = 0; document.querySelector('.explorer')?.classList.remove('upload-dragging') }
function onExternalDragEnter(event: DragEvent) { if (!externalFiles(event)) return; event.preventDefault(); if (protectedDirectory.value) return; dragDepth++; document.querySelector('.explorer')?.classList.add('upload-dragging') }
function onExternalDragOver(event: DragEvent) { if (externalFiles(event)) { event.preventDefault(); if (event.dataTransfer) event.dataTransfer.dropEffect = protectedDirectory.value ? 'none' : 'copy' } }
function onExternalDragLeave(event: DragEvent) { if (!externalFiles(event)) return; if (--dragDepth <= 0) resetExternalDrag() }
function onExternalDrop(event: DragEvent) {
  if (!externalFiles(event)) return
  event.preventDefault(); resetExternalDrag()
  if (protectedDirectory.value) return
  const collect = droppedUpload(event)
  if (collect) void uploadToFolder(collect)
}
function enqueuePluginDialogs(value: unknown) {
  const parsed = parsePluginDialogs(value)
  if (parsed.length) pluginDialogs.value.push(...parsed)
  return parsed.length
}
function closePluginDialog() { pluginDialogs.value.shift() }
function completePluginDialog(message: string, refresh: boolean) {
  pluginDialogs.value.shift()
  if (message) notify(message)
  if (refresh) { void loadDirectory(); void fileTree.value?.refresh() }
}

async function uploadToFolder(collect: (progress: (count: number) => void) => Promise<UploadEntry[]>, targetPath = currentPath.value) {
  if (protectedDirectory.value) return
  if (uploadActive || uploadInProgress.value) { notify('正在上传，请等待本次完成后再拖入', true); return }
  uploadActive = true; const uploadPath = targetPath
  lastUploadCollect = collect
  beginUpload()
  try {
    const uploadEntries = await collect(count => updateReading(count))
    if (uploadProgress.phase === 'cancelled') return
    if (!uploadEntries.length) throw new Error('未读取到文件或文件夹，请检查浏览器权限后重试')
    const fileCount = uploadEntries.filter(entry => !entry.directory).length, folderCount = uploadEntries.length - fileCount
    const description = `${fileCount} 个文件${folderCount ? `、${folderCount} 个文件夹` : ''}`, replace = new Set<string>()
    const send = async (): Promise<Record<string, unknown>> => {
      prepareUpload('正在检查同名文件…')
      let preflight: Response
      try {
        preflight = await fetch(`/api/upload-tree/preflight?${new URLSearchParams({ path: uploadPath })}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ entries: uploadEntries.map(({ path, directory }) => ({ path, directory })) }) })
      } catch { throw new Error('网络连接中断，请检查局域网连接后重试') }
      const checked = await preflight.json()
      if (!preflight.ok) throw new Error(checked.error || '无法检查上传目标')
      if (uploadProgress.phase === 'cancelled') throw new Error('已取消上传')
      const unresolved = (checked.conflicts || []).filter((name: string) => !replace.has(name))
      if (unresolved.length) {
        await fetch(`/api/upload-tree/session/${encodeURIComponent(checked.session)}`, { method: 'DELETE' })
        const error = new Error(checked.error || '目标位置已存在同名文件或文件夹') as Error & { conflicts?: string[] }; error.conflicts = unresolved; throw error
      }
      const form = new FormData()
      form.append('manifest', JSON.stringify({ entries: uploadEntries.map(({ path, directory }) => ({ path, directory })), replace: [...replace] }))
      uploadEntries.forEach((entry, index) => { if (!entry.directory && entry.file) form.append(`file-${index}`, entry.file, entry.file.name) })
      startUpload(`正在上传 ${description}到 ${uploadPath || '全部文件'}`)
      return await new Promise<Record<string, unknown>>((resolve, reject) => {
        const xhr = new XMLHttpRequest()
        registerUploadAbort(() => xhr.abort())
        xhr.upload.addEventListener('progress', event => {
          if (!event.lengthComputable) return
          updateUploadProgress(event.loaded, event.total)
          if (event.total > 0 && event.loaded >= event.total) waitForPlugin('文件已上传，正在等待插件处理…')
        })
        xhr.addEventListener('load', () => {
          if (xhr.status >= 200 && xhr.status < 300) {
            let body: Record<string, unknown> = {}
            try { body = JSON.parse(xhr.responseText) as Record<string, unknown> } catch {}
            resolve(body)
            return
          }
          let errorMessage = '上传失败，请重试', conflicts: string[] | undefined
          try { const body = JSON.parse(xhr.responseText); errorMessage = body.error || errorMessage; conflicts = body.conflicts } catch {}
          const error = new Error(errorMessage) as Error & { conflicts?: string[] }
          if (xhr.status === 409 && Array.isArray(conflicts) && conflicts.length) error.conflicts = conflicts
          reject(error)
        })
        xhr.addEventListener('error', () => reject(new Error('网络中断，请重新拖入文件或文件夹重试')))
        xhr.addEventListener('abort', () => reject(new Error('上传已中止，请重新上传')))
        xhr.open('POST', `/api/upload-tree?${new URLSearchParams({ path: uploadPath, session: checked.session })}`); xhr.send(form)
      }).finally(() => {
        registerUploadAbort(null)
        void fetch(`/api/upload-tree/session/${encodeURIComponent(checked.session)}`, { method: 'DELETE' }).catch(() => {})
      })
    }
    let uploaded: Record<string, unknown> = {}
    for (;;) {
      try { uploaded = await send(); break }
      catch (error) {
        const conflicts = (error as Error & { conflicts?: string[] }).conflicts
        if (!conflicts) throw error
        prepareUpload('目标位置存在同名内容，等待确认…')
        for (const name of conflicts) {
          const folder = uploadEntries.some(entry => entry.path.startsWith(name + '/') || (entry.path === name && entry.directory))
          if (!await confirmDialog({ title: '替换同名内容？', message: `目标位置已存在“${name}”，是否替换？${folder ? '\n将替换整个同名文件或文件夹，原有内容将被删除。' : '\n原文件或同名文件夹将被替换。'}\n取消将停止本次上传，保留原有内容。`, confirmText: '替换', danger: true })) {
            cancelUpload('已取消上传，原有内容已保留'); notify('已取消上传'); return
          }
          replace.add(name)
        }
      }
    }
    lastUploadCollect = null
    completeUpload(`${description}已上传到 ${uploadPath || '全部文件'}`)
    const dialogCount = enqueuePluginDialogs(uploaded.pluginDialogs)
    notify(dialogCount ? '上传完成，请在弹窗中确认' : '上传完成')
    await loadDirectory(); void fileTree.value?.refresh()
    const firstFile = uploadEntries.find(entry => !entry.directory)?.path
    if (firstFile) focusRow(uploadPath ? `${uploadPath}/${firstFile}` : firstFile)
  } catch (error) {
    if (uploadProgress.phase === 'cancelled') { lastUploadCollect = null; notify('已取消上传，原有内容已保留'); return }
    const failure = message(error, '无法读取文件夹，请检查权限后重试')
    failUpload(failure); notify(failure, true)
  } finally { uploadActive = false }
}

const menuCleanup: (() => void)[] = []
onMounted(() => {
  listScrollHref = listHref()
  try {
    const savedSort = localStorage.getItem('lan-copy.files.sort'), savedDirection = localStorage.getItem('lan-copy.files.direction')
    if (['name', 'modified', 'type', 'size'].includes(savedSort || '')) sortKey.value = savedSort as 'name' | 'modified' | 'type' | 'size'
    if (['ascending', 'descending'].includes(savedDirection || '')) sortDirection.value = savedDirection as typeof sortDirection.value
  } catch {}
  const unregisterRows = registerContextMenu('.explorer-row', (event, row) => {
    const item = itemAt((row as HTMLElement).dataset.path || '')
    if (!item) return []
    selectContextItem(item); return fileMenuItems(row as HTMLElement)
  })
  const unregisterPage = registerPageContextMenu(pageMenuItems)
  menuCleanup.push(unregisterRows, unregisterPage)
  document.addEventListener('keydown', onDocumentKey); document.addEventListener('click', onDocumentClick); document.addEventListener('visibilitychange', onVisibility)
  window.addEventListener('popstate', onPopState); window.addEventListener('lan-copy:shutdown', onShutdown); window.addEventListener('pagehide', onPageHide, { once: true }); window.addEventListener('pageshow', onPageShow)
  connectEvents()
  document.addEventListener('dragenter', onExternalDragEnter); document.addEventListener('dragover', onExternalDragOver); document.addEventListener('dragleave', onExternalDragLeave); document.addEventListener('drop', onExternalDrop)
  window.addEventListener('dragend', resetExternalDrag); window.addEventListener('blur', resetExternalDrag); window.addEventListener('lan-copy:upload-retry', retryUpload)
  void loadDirectory(); freshTagTimer = setInterval(() => { if (!document.hidden) now.value = Date.now() }, 60000)
})
onBeforeUnmount(() => {
  menuCleanup.forEach(cleanup => cleanup?.())
  document.removeEventListener('keydown', onDocumentKey); document.removeEventListener('click', onDocumentClick); document.removeEventListener('visibilitychange', onVisibility)
  window.removeEventListener('popstate', onPopState); window.removeEventListener('lan-copy:shutdown', onShutdown); window.removeEventListener('pagehide', onPageHide); window.removeEventListener('pageshow', onPageShow)
  document.removeEventListener('dragenter', onExternalDragEnter); document.removeEventListener('dragover', onExternalDragOver); document.removeEventListener('dragleave', onExternalDragLeave); document.removeEventListener('drop', onExternalDrop)
  window.removeEventListener('dragend', resetExternalDrag); window.removeEventListener('blur', resetExternalDrag); window.removeEventListener('lan-copy:upload-retry', retryUpload)
  saveListScroll()
  if (searchTimer) clearTimeout(searchTimer); if (eventRefreshTimer) clearTimeout(eventRefreshTimer); stopFallbackRefresh(); if (freshTagTimer) clearInterval(freshTagTimer)
  directoryController?.abort(); events?.close()
})
</script>

<template>
  <h2 class="vh">内网空间文件</h2>
  <section class="files-section explorer explorer-workspace" :class="{ 'tree-open': treeOpen, 'preview-active': Boolean(previewPath || tablePath), 'table-active': Boolean(tablePath), 'resizing-sidebar': resizingSidebar }" :style="{ '--sidebar-width': `${sidebarWidth}px` }" aria-label="内网空间文件列表">
    <aside class="explorer-sidebar" aria-label="内网资源目录" @keydown="onTreeKeydown">
      <div class="explorer-sidebar-head">
        <strong>内网资源</strong>
        <button class="secondary tree-close" type="button" aria-label="关闭资源目录" @click="closeTreeDrawer">×</button>
      </div>
      <FileTree ref="fileTree" :active-path="previewPath ? null : currentPath" label="内网空间目录树" @navigate="navigate" @open="(path, trigger) => openPreview(path, trigger)" />
    </aside>
    <div class="explorer-resizer" role="separator" aria-orientation="vertical" aria-label="调整资源目录宽度" :aria-valuemin="SIDEBAR_MIN" :aria-valuemax="SIDEBAR_MAX" :aria-valuenow="sidebarWidth" tabindex="0" @pointerdown="startSidebarResize" @pointermove="moveSidebarResize" @pointerup="endSidebarResize" @pointercancel="endSidebarResize" @dblclick="resetSidebarWidth" @keydown="onSidebarResizeKey" />
    <div v-if="treeOpen" class="tree-backdrop" aria-hidden="true" @click="closeTreeDrawer" />
    <div class="explorer-main" :inert="coarsePointer && treeOpen ? true : undefined">
      <SmartTable v-if="tablePath" :key="tablePath" :path="tablePath" @close="closeTable" @preview="previewFromTable" />
      <FilePreviewPane v-else-if="previewPath" :key="previewPath" :path="previewPath" @close="closePreview" />
      <template v-else>
        <div class="explorer-navigation">
          <button ref="treeToggle" class="secondary tree-toggle" type="button" aria-label="打开资源目录" :aria-expanded="treeOpen" @click="toggleTreeDrawer">☰ 目录</button>
          <button class="secondary" type="button" aria-label="返回上一级" :disabled="!currentPath" @click="goParent">↑ 上一级</button>
          <button class="secondary upload-button" type="button" aria-label="上传文件" :disabled="uploadInProgress || protectedDirectory" @click="chooseUpload">{{ uploadInProgress ? '上传中…' : '上传' }}</button>
          <button class="secondary new-folder-button" type="button" aria-label="新建文件夹" :disabled="protectedDirectory" @click="createFolder">新建</button>
          <input ref="uploadInput" class="hidden" type="file" multiple aria-label="选择要上传的文件" @change="onUploadPicked">
          <FileBreadcrumbs :items="breadcrumbs" current @navigate="navigate" @dragover="internalDragOver" @dragleave="internalDragLeave" @drop="internalDrop" />
          <span v-if="protectedDirectory" class="file-tag protection-tag">保护</span>
          <button class="secondary more-button" type="button" aria-label="更多操作" aria-haspopup="menu" @click="openMoreMenu">⋯</button>
          <span class="nav-break" aria-hidden="true"></span>
          <select v-if="coarsePointer" v-model="mobileSort" class="mobile-sort" aria-label="排序方式">
            <option value="name:ascending">名称 A→Z</option>
            <option value="name:descending">名称 Z→A</option>
            <option value="modified:descending">最近修改</option>
            <option value="modified:ascending">最早修改</option>
            <option value="type:ascending">类型 A→Z</option>
            <option value="type:descending">类型 Z→A</option>
            <option value="size:descending">从大到小</option>
            <option value="size:ascending">从小到大</option>
          </select>
          <div class="search-box"><input v-model="search" type="search" placeholder="搜索当前文件夹及子文件夹…" aria-label="搜索当前文件夹及子文件夹" enterkeyhint="search"><button class="search-clear" type="button" aria-label="清除搜索" :hidden="!search.trim()" @click="clearSearch">×</button></div>
        </div>
        <div v-if="selectionMode || selectedItems.length > 1" class="selection-bar" role="status" aria-live="polite">
          <strong>已选择 {{ selectedItems.length }} 项</strong>
          <button class="secondary" type="button" @click="selectAllItems">全选</button>
          <button class="secondary" type="button" :disabled="!selectedItems.length" @click="copyShareLinks(selectedItems)">复制链接</button>
          <button class="secondary" type="button" :disabled="!selectedItems.length" @click="openMoveSelected">移动…</button>
          <button class="secondary danger" type="button" :disabled="!selectedItems.length || mutationPending" @click="deleteSelected">删除</button>
          <button class="secondary" type="button" @click="exitSelectionMode">取消</button>
        </div>
        <div class="file-grid" role="grid" aria-label="共享文件列表" aria-describedby="entrySummary" aria-multiselectable="true" :aria-rowcount="visibleItems.length + 1">
          <FileListHeader :sort-key="sortKey" :sort-direction="sortDirection" @sort="setSort" />
          <div id="entries" class="file-list" role="rowgroup" tabindex="0" :aria-busy="!hasLoaded">
            <FileExplorerRow v-for="(item,index) in visibleItems" :key="item.path" :item="item" :selected="isSelected(item)" :tabindex="item.path===focusedPath||(!focusedPath&&index===0)?0:-1" :search-result="Boolean(search.trim())" :recent="isRecent(item.modified)" :icon="entryIcon(item)" :type="entryType(item)" :date="dateLabel(item.modified)" :size-label="item.directory?'—':formatBytes(item.size)" :preview-url="previewHref(item)" :thumbnail-url="thumbnailHref(item)" :parts="highlightParts(item.name)" :selection-mode="coarsePointer && selectionMode" @select="selectRow" @open="openEntry" @navigate="navigate" @menu="openRowMenu" @key="onRowKey" @table="(item,trigger)=>openTable(item.path,trigger)" @dragstart="(event,entry)=>event.dataTransfer?.setData('application/x-lan-copy-path',entry.path)" @dragover="(event,entry)=>internalDragOver(event,entry.path)" @dragleave="internalDragLeave" @drop="(event,entry)=>internalDrop(event,entry.path)" />
          </div>
        </div>
        <EmptyState :loaded="hasLoaded" loading-title="正在读取文件列表" :empty-title="search.trim()?'没有匹配的文件或文件夹':'这个文件夹还是空的'" :empty-description="protectedDirectory ? '版本由备份任务写入' : '使用上方“上传”添加文件，或拖入文件上传'" icon="▱" :hidden="visibleItems.length>0||Boolean(loadError)" />
        <p v-if="loadError" class="file-meta" role="alert"><span>{{ loadError }}</span> <button class="secondary" type="button" @click="loadDirectory">重试</button></p>
        <p class="explorer-hint"><span>{{ protectedDirectory ? '此目录由备份任务管理，可浏览和下载' : '上传文件，或拖动已共享内容到文件夹即可移动' }}</span><span id="entrySummary" aria-live="polite">{{ summary }}</span></p>
      </template>
    </div>
    <div class="upload-drop-message" aria-hidden="true">松开文件或文件夹，上传到当前文件夹</div>
  </section>
  <Teleport to="body">
    <FileEditDialog v-model:open="editOpen" v-model:value="editValue" :title="editTitle" :extension="editExtension" :error="editError" :pending="mutationPending" @submit="submitEdit" />
    <FileMoveDialog v-model:open="moveOpen" :item-name="moveLabel" :breadcrumbs="moveBreadcrumbs" :folders="moveFolders" :loading="moveLoading" :error="moveError" :disabled="moveDisabled" :pending="movePending" @navigate="loadMoveFolders" @confirm="confirmMove" />
    <PluginDialogView v-if="activePluginDialog" :key="activePluginDialog.url" :dialog="activePluginDialog" @close="closePluginDialog" @complete="completePluginDialog" />
  </Teleport>
</template>
