<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { requestJSON } from '../api/client'
import { confirm as confirmDialog } from '../ui/dialog'
import { copyText } from '../ui/fileUi'

interface Receiver { path: string; keep: number; enabled: boolean; token?: string }
interface Task { source: string; address: string; token?: string; time: string; zone: string; enabled: boolean }
interface ReceivedVersion { name: string; path: string; created: string }
interface ReceivedVersions { receiving: boolean; busy: boolean; versions: ReceivedVersion[] }
interface BackupView {
  receiver: Receiver; task: Task; running: boolean; next?: string; retentionError?: string
  status: { lastAttempt?: string; lastSuccess?: string; error?: string; skipped: number; uploaded: number }
}

type Role = 'receiver' | 'sender'

const roles = [{ id: 'sender', label: '作为发送方' }, { id: 'receiver', label: '作为接收方' }] as const
const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const commonZones = ['Asia/Shanghai', 'Asia/Hong_Kong', 'Asia/Taipei', 'Asia/Tokyo', 'Asia/Singapore', 'UTC']
const activeRole = ref<(typeof roles)[number]['id']>('sender')
const state = ref<BackupView>()
const receiver = reactive<Receiver>({ path: '备份', keep: 7, enabled: false })
const task = reactive<Task>({ source: '', address: '', token: '', time: '02:00', zone: localZone, enabled: false })
const busy = ref(false)
const notice = ref('')
const error = ref('')
const versionList = ref<ReceivedVersions>()
const versionError = ref('')
const deleting = ref(false)
const saveText = reactive<Record<Role, string>>({ receiver: '', sender: '' })
const saveError = reactive<Record<Role, string>>({ receiver: '', sender: '' })
let versionRead = 0
let stateRead = 0
let timer: ReturnType<typeof setInterval> | undefined
const saveTimers: Record<Role, ReturnType<typeof setTimeout> | undefined> = { receiver: undefined, sender: undefined }
const pendingSave: Record<Role, boolean> = { receiver: false, sender: false }
const activeSave: Record<Role, boolean> = { receiver: false, sender: false }
let lastSavedReceiver: Receiver | undefined
let lastSavedTask: Task | undefined

const zoneOptions = computed(() => {
  const values = new Set<string>()
  try {
    const supported = (Intl as unknown as { supportedValuesOf?: (key: string) => string[] }).supportedValuesOf?.('timeZone') || []
    for (const zone of supported) values.add(zone)
  } catch { /* 旧浏览器回退到常用时区 */ }
  for (const zone of commonZones) values.add(zone)
  const priority = [localZone, task.zone, state.value?.task.zone].filter((zone): zone is string => Boolean(zone))
  for (const zone of priority) values.add(zone)
  return [...priority.filter((zone, index) => priority.indexOf(zone) === index), ...[...values].filter(zone => !priority.includes(zone))]
})

async function request<T = BackupView>(action = '', method = 'GET', input?: object) {
  return requestJSON<T>(`/api/settings/backup${action && '/' + action}`, {
    method, headers: { 'X-Lan-Copy-Action': 'backup', 'Content-Type': 'application/json' },
    body: input ? JSON.stringify(input) : undefined,
  })
}

function loadInitial(current: BackupView) {
  if (current.receiver.path) {
    Object.assign(receiver, current.receiver)
    lastSavedReceiver = { ...current.receiver }
  } else {
    receiver.path = '备份'
    receiver.keep = 7
    receiver.enabled = false
  }
  if (current.task.address) {
    Object.assign(task, current.task, { token: '' })
    lastSavedTask = { ...current.task, token: '' }
  } else {
    task.enabled = false
  }
}

async function refresh() {
  if (busy.value || activeSave.receiver || activeSave.sender) return
  const read = ++stateRead
  try {
    const current = await request()
    if (read !== stateRead || busy.value || activeSave.receiver || activeSave.sender) return
    if (!state.value) loadInitial(current)
    state.value = current
  } catch (err) { error.value = err instanceof Error ? err.message : '无法读取备份设置' }
}

async function submit(action: string, method: string, input?: object, message?: string) {
  if (busy.value) return
  busy.value = true
  error.value = ''; notice.value = ''
  try {
    const updated = await request(action, method, input)
    ++stateRead
    state.value = updated
    if (action === 'receiver') {
      lastSavedReceiver = { ...updated.receiver }
      Object.assign(receiver, updated.receiver)
      await refreshVersions()
    }
    if (action === 'task') {
      lastSavedTask = { ...updated.task, token: '' }
      Object.assign(task, updated.task, { token: '' })
    }
    notice.value = message || (action === 'test' ? '连接成功，接收方可以接收备份。' : action === 'run' ? '已开始备份。' : '已保存。')
  } catch (err) { error.value = err instanceof Error ? err.message : '操作失败' }
  finally { busy.value = false }
}

function normalizeAddress(value: string) {
  const raw = value.trim()
  if (!raw) return ''
  const withScheme = raw.includes('://') ? raw : `http://${raw}`
  try {
    const parsed = new URL(withScheme)
    return `${parsed.protocol}//${parsed.host}`.toLowerCase()
  } catch { return withScheme.toLowerCase() }
}

function hasSavedToken() {
  const saved = state.value?.task
  return saved !== undefined && Boolean(saved.address) && normalizeAddress(task.address) === normalizeAddress(saved.address)
}

function receiverPayload(): Receiver | undefined {
  const path = receiver.path.trim()
  if (!path || typeof receiver.keep !== 'number' || !Number.isInteger(receiver.keep) || receiver.keep < 1 || receiver.keep > 90) return
  return { path, keep: receiver.keep, enabled: receiver.enabled }
}

function senderPayload(): Task | undefined {
  const address = task.address.trim()
  const token = task.token?.trim() || ''
  if (!address || !task.time || !task.zone) return
  if (!token && !hasSavedToken()) return
  return { source: task.source.trim(), address, token, time: task.time, zone: task.zone, enabled: task.enabled }
}

function receiverHint() {
  if (!receiver.path.trim()) return '填写接收目录后自动保存。'
  if (typeof receiver.keep !== 'number' || !Number.isInteger(receiver.keep) || receiver.keep < 1 || receiver.keep > 90) return '保留成功版本数需为 1–90 的整数。'
  return ''
}

function senderHint() {
  if (!task.address.trim()) return '填写接收方地址后自动保存。'
  if (!task.token?.trim() && !hasSavedToken()) return '填写接收令牌后自动保存。'
  if (!task.time) return '选择每日执行时间后自动保存。'
  return ''
}

function sameAsSaved(role: Role, input: Receiver | Task) {
  if (role === 'receiver') {
    const saved = lastSavedReceiver
    const next = input as Receiver
    return saved !== undefined && saved.path === next.path && saved.keep === next.keep && saved.enabled === next.enabled
  }
  const saved = lastSavedTask
  const next = input as Task
  return saved !== undefined
    && saved.source === next.source
    && normalizeAddress(saved.address) === normalizeAddress(next.address)
    && saved.time === next.time
    && saved.zone === next.zone
    && saved.enabled === next.enabled
    && !next.token
}

function scheduleSave(role: Role, delay = 600) {
  if (saveTimers[role]) clearTimeout(saveTimers[role])
  if (role === 'receiver') {
    if (!receiverPayload()) {
      pendingSave.receiver = false
      saveText.receiver = receiver.enabled ? receiverHint() : ''
      saveError.receiver = ''
      return
    }
  } else {
    if (!senderPayload()) {
      pendingSave.sender = false
      saveText.sender = task.enabled ? senderHint() : ''
      saveError.sender = ''
      return
    }
  }
  pendingSave[role] = true
  saveText[role] = '正在保存…'
  saveError[role] = ''
  saveTimers[role] = setTimeout(() => {
    saveTimers[role] = undefined
    void flushSave(role)
  }, delay)
}

async function flushSave(role: Role) {
  if (activeSave[role] || !state.value || !pendingSave[role]) return
  if (saveTimers[role]) {
    clearTimeout(saveTimers[role])
    saveTimers[role] = undefined
  }
  const input = role === 'receiver' ? receiverPayload() : senderPayload()
  if (!input) {
    pendingSave[role] = false
    return
  }
  if (sameAsSaved(role, input)) {
    pendingSave[role] = false
    saveText[role] = '已自动保存。'
    return
  }
  pendingSave[role] = false
  activeSave[role] = true
  saveText[role] = '正在保存…'
  saveError[role] = ''
  try {
    const updated = await request(role === 'receiver' ? 'receiver' : 'task', 'PUT', input)
    ++stateRead
    state.value = updated
    if (role === 'receiver') lastSavedReceiver = { ...updated.receiver }
    else lastSavedTask = { ...updated.task, token: '' }
    saveText[role] = '已自动保存。'
  } catch (err) {
    saveError[role] = err instanceof Error ? err.message : '自动保存失败'
    saveText[role] = ''
  } finally {
    activeSave[role] = false
    if (pendingSave[role]) void flushSave(role)
  }
}

function onReceiverToggle() {
  if (receiver.enabled) {
    if (!receiver.path.trim()) receiver.path = '备份'
    void nextTick(() => document.getElementById('backup-receiver-path')?.focus())
    scheduleSave('receiver', state.value?.receiver.path ? 200 : 700)
    return
  }
  if (receiverPayload() && state.value?.receiver.path) {
    scheduleSave('receiver', 0)
    return
  }
  if (lastSavedReceiver) {
    Object.assign(receiver, lastSavedReceiver, { enabled: false })
    scheduleSave('receiver', 0)
    return
  }
  if (saveTimers.receiver) clearTimeout(saveTimers.receiver)
  pendingSave.receiver = false
  saveText.receiver = ''
  saveError.receiver = ''
}

function onTaskToggle() {
  if (task.enabled) {
    scheduleSave('sender', 200)
    return
  }
  if (lastSavedTask) {
    Object.assign(task, lastSavedTask, { token: '', enabled: false })
    scheduleSave('sender', 0)
    return
  }
  if (senderPayload()) {
    scheduleSave('sender', 0)
    return
  }
  if (saveTimers.sender) clearTimeout(saveTimers.sender)
  pendingSave.sender = false
  saveText.sender = ''
  saveError.sender = ''
}

function editSave(role: Role, delay = 600) {
  saveError[role] = ''
  scheduleSave(role, delay)
}

function rotateReceiver() {
  const input = receiverPayload()
  if (!input || busy.value) return
  if (saveTimers.receiver) clearTimeout(saveTimers.receiver)
  pendingSave.receiver = false
  void submit('receiver', 'PUT', { ...input, rotate: true }, '已更换接收令牌。')
}

async function refreshVersions() {
  const read = ++versionRead
  try {
    const list = await request<ReceivedVersions>('versions')
    if (read !== versionRead) return
    versionList.value = list
    versionError.value = ''
  } catch (err) {
    if (read !== versionRead) return
    versionList.value = undefined
    versionError.value = err instanceof Error ? err.message : '无法读取已接收的备份'
  }
}

function versionDate(version: ReceivedVersion) {
  return new Date(version.created).toLocaleString('zh-CN')
}

function versionLink(version: ReceivedVersion) {
  return `/#${new URLSearchParams({ path: version.path })}`
}

async function deleteVersions(version?: ReceivedVersion) {
  if (deleting.value || busy.value || !versionList.value || versionList.value.busy) return
  const all = versionList.value.versions.map(item => item.name)
  if (!version && (versionList.value.receiving || all.length === 0)) return
  deleting.value = true
  try {
    const confirmed = await confirmDialog({
      title: version ? '删除这个备份版本？' : '删除全部已接收备份？',
      message: version
        ? `将永久删除 ${versionDate(version)} 的备份（${version.name}）。`
        : `将永久删除本机收到的 ${all.length} 个备份版本。接收目录和设置会保留。`,
      confirmText: version ? '删除版本' : '删除全部',
      danger: true,
    })
    if (!confirmed) return
    busy.value = true
    ++versionRead
    notice.value = ''; error.value = ''
    try {
      ++stateRead
      state.value = await request('versions', 'DELETE', version ? { version: version.name } : { all })
      notice.value = version ? '已删除备份版本。' : '已删除全部已接收备份。'
    } catch (err) {
      error.value = err instanceof Error ? err.message : '删除备份失败'
    } finally {
      await refreshVersions()
      busy.value = false
    }
  } finally {
    deleting.value = false
  }
}

async function copyToken(token: string) {
  notice.value = (await copyText(token)) ? '已复制接收令牌。' : '无法访问剪贴板，请手动复制令牌。'
}

function onRoleKey(event: KeyboardEvent, index: number) {
  const target = {
    ArrowLeft: 1 - index,
    ArrowRight: 1 - index,
    Home: 0,
    End: 1,
  }[event.key]
  if (target === undefined) return
  event.preventDefault()
  activeRole.value = roles[target].id
  void nextTick(() => document.getElementById(`backup-role-${activeRole.value}`)?.focus())
}

function date(value?: string) { return value ? new Date(value).toLocaleString('zh-CN', { timeZone: state.value?.task.zone || undefined }) : '—' }

watch(activeRole, role => { if (role === 'receiver') void refreshVersions() })
onMounted(() => {
  void refresh()
  timer = setInterval(() => {
    if (document.hidden) return
    void refresh()
    if (activeRole.value === 'receiver' && !busy.value) void refreshVersions()
  }, 3000)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
  for (const role of ['receiver', 'sender'] as const) {
    if (saveTimers[role]) { clearTimeout(saveTimers[role]); saveTimers[role] = undefined }
    if (pendingSave[role]) void flushSave(role)
  }
})
</script>

<template>
  <h3>定时备份</h3>
  <div class="backup-role-tabs" role="tablist" aria-label="备份角色">
    <button v-for="(role, index) in roles" :id="`backup-role-${role.id}`" :key="role.id" type="button" role="tab"
      :aria-controls="`backup-panel-${role.id}`" :aria-selected="activeRole === role.id"
      :tabindex="activeRole === role.id ? 0 : -1" @click="activeRole = role.id" @keydown="onRoleKey($event, index)">
      {{ role.label }}
    </button>
  </div>
  <p v-if="!state && !error" role="status">正在读取备份设置…</p>
  <div v-if="state" class="backup-settings">
    <form v-show="activeRole === 'receiver'" id="backup-panel-receiver" class="backup-form" role="tabpanel"
      aria-labelledby="backup-role-receiver" @submit.prevent>
      <label class="backup-switch"><input v-model="receiver.enabled" type="checkbox" :disabled="busy||state.running" @change="onReceiverToggle"> 启用接收</label>
      <p v-if="!receiver.enabled" class="backup-hint">勾选后设置接收目录、保留成功版本数和接收令牌。</p>
      <template v-if="receiver.enabled">
        <label>接收目录<input id="backup-receiver-path" v-model.trim="receiver.path" required :disabled="Boolean(state.receiver.path)||busy||state.running" placeholder="备份" @input="editSave('receiver', 700)" @change="editSave('receiver', 0)"></label>
        <p>填写共享目录下的相对路径。接收目录在文件页自动标记为「保护」。</p>
        <label>保留成功版本数<input v-model.number="receiver.keep" required type="number" min="1" max="90" :disabled="busy||state.running" @input="editSave('receiver', 700)" @change="editSave('receiver', 0)"></label>
        <label v-if="state.receiver.token">接收令牌<input :value="state.receiver.token" type="text" readonly spellcheck="false" autocomplete="off"></label>
        <div v-if="state.receiver.token" class="backup-actions">
          <button type="button" class="secondary" @click="copyToken(state.receiver.token)">复制令牌</button>
          <button v-if="state.receiver.enabled" type="button" class="secondary" :disabled="busy||!receiver.enabled" @click="rotateReceiver">更换令牌</button>
        </div>
      </template>
      <p v-if="saveError.receiver" role="alert">{{ saveError.receiver }}</p>
      <p v-else-if="saveText.receiver" class="backup-save-status" role="status">{{ saveText.receiver }}</p>
      <div class="backup-version-management">
        <h4>已接收的备份</h4>
        <p v-if="versionError" role="alert">{{ versionError }}</p>
        <p v-else-if="!versionList">正在读取备份版本…</p>
        <p v-else-if="versionList.versions.length === 0">暂无已接收的备份。</p>
        <p v-else-if="versionList.busy">正在接收备份，完成后可删除版本。</p>
        <ul v-if="versionList?.versions.length" class="backup-versions">
          <li v-for="version in versionList.versions" :key="version.name">
            <div>
              <a :href="versionLink(version)" target="_blank" rel="noopener">{{ versionDate(version) }}</a>
              <small>{{ version.path }}</small>
            </div>
            <button type="button" class="secondary danger" :disabled="busy||deleting||versionList.busy"
              :aria-label="`删除备份版本 ${version.name}`" @click="deleteVersions(version)">删除</button>
          </li>
        </ul>
        <button v-if="!state.receiver.enabled" type="button" class="primary danger"
          :disabled="busy||deleting||!versionList?.versions.length||versionList.receiving||versionList.busy"
          @click="deleteVersions()">删除全部已接收备份</button>
      </div>
      <p v-if="state.retentionError" role="alert">版本清理失败：{{ state.retentionError }}</p>
    </form>
    <form v-show="activeRole === 'sender'" id="backup-panel-sender" class="backup-form" role="tabpanel"
      aria-labelledby="backup-role-sender" @submit.prevent>
      <label class="backup-switch"><input v-model="task.enabled" type="checkbox" :disabled="busy||state.running" @change="onTaskToggle"> 启用发送</label>
      <p v-if="!task.enabled" class="backup-hint">勾选后设置源目录、接收方地址、令牌和执行时间。</p>
      <template v-if="task.enabled">
        <label>源目录<input v-model.trim="task.source" placeholder="留空备份整个共享目录" :disabled="busy||state.running" @input="editSave('sender', 700)" @change="editSave('sender', 0)"></label>
        <label>接收方地址<input v-model.trim="task.address" required placeholder="局域网或 Tailscale 地址与端口" :disabled="busy||state.running" @input="editSave('sender', 700)" @change="editSave('sender', 0)"></label>
        <label>接收令牌<input v-model.trim="task.token" type="text" autocomplete="off" autocapitalize="off" spellcheck="false" :placeholder="state.task.address ? '留空沿用已保存令牌' : '从接收方复制'" :disabled="busy||state.running" @input="editSave('sender', 700)" @change="editSave('sender', 0)"></label>
        <div class="backup-clock">
          <label>每日执行时间<input v-model="task.time" type="time" required :disabled="busy||state.running" @change="editSave('sender', 0)"></label>
          <label>时区<select v-model="task.zone" :disabled="busy||state.running" @change="editSave('sender', 0)">
            <option v-for="zone in zoneOptions" :key="zone" :value="zone">{{ zone === localZone ? `${zone}（本机）` : zone }}</option>
          </select></label>
        </div>
        <div class="backup-actions">
          <button type="button" class="secondary" :disabled="busy||!task.address" @click="submit('test','POST',{address:task.address,token:task.token})">测试连接</button>
          <button type="button" class="primary" :disabled="busy||state.running||!state.task.enabled||!task.enabled" @click="submit('run','POST')">立即备份</button>
        </div>
      </template>
      <p v-if="saveError.sender" role="alert">{{ saveError.sender }}</p>
      <p v-else-if="saveText.sender" class="backup-save-status" role="status">{{ saveText.sender }}</p>
      <dl v-if="state.task.address" class="backup-summary">
        <div><dt>下次执行</dt><dd>{{ date(state.next) }}</dd></div>
        <div><dt>最近尝试</dt><dd>{{ date(state.status.lastAttempt) }}</dd></div>
        <div><dt>最近成功</dt><dd>{{ date(state.status.lastSuccess) }}</dd></div>
        <div v-if="state.status.lastAttempt"><dt>本轮上传</dt><dd>{{ state.status.uploaded }} 个文件 · 跳过 {{ state.status.skipped }} 项</dd></div>
      </dl>
      <p v-if="state.running" role="status">正在备份，任务完成后可修改设置。</p>
      <p v-if="state.status.error" role="alert">{{ state.status.error }}</p>
    </form>
  </div>
  <p v-if="error" role="alert">{{ error }}</p>
  <p v-if="notice" role="status">{{ notice }}</p>
</template>

<style scoped>
.backup-role-tabs { display: flex; gap: 8px; margin-bottom: 16px; border-bottom: 1px solid var(--line); }
.backup-role-tabs button { padding: 8px 12px; background: transparent; border: 0; border-bottom: 2px solid transparent; color: inherit; font: inherit; cursor: pointer; }
.backup-role-tabs button[aria-selected="true"] { color: var(--blue-dark); border-bottom-color: currentColor; font-weight: 600; }
.backup-form { display: grid; gap: 10px; }
.backup-form p { margin: 0; }
.backup-form label { display: grid; gap: 4px; min-width: 0; }
.backup-form input:not([type=checkbox]), .backup-form select { width: 100%; min-width: 0; padding: 7px 9px; border: 1px solid #cbd5e1; border-radius: 6px; background: #fff; }
.backup-form .backup-switch { display: flex; align-items: center; }
.backup-form .backup-hint { color: var(--muted); }
.backup-clock { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
.backup-actions { display: flex; gap: 8px; flex-wrap: wrap; }
.backup-actions .primary, .backup-actions .secondary { min-height: 32px; margin: 0; padding: 6px 14px; border-radius: 8px; font-size: 12px; line-height: 1.2; box-shadow: none; }
.backup-save-status { color: var(--muted); }
.backup-version-management { display: grid; justify-items: start; gap: 8px; margin-top: 8px; border-top: 1px solid var(--line); padding-top: 12px; }
.backup-version-management h4, .backup-versions { margin: 0; }
.backup-versions { width: 100%; padding: 0; list-style: none; }
.backup-versions li { display: flex; justify-content: space-between; align-items: center; gap: 8px; padding: 8px 0; border-bottom: 1px solid var(--line); }
.backup-versions small { display: block; overflow-wrap: anywhere; }
.backup-summary { margin: 4px 0 0; }
.backup-summary div { display: grid; grid-template-columns: 6em 1fr; }
.backup-summary dd { margin: 0; }
</style>
