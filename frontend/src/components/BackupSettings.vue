<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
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

const roles = [{ id: 'sender', label: '作为发送方' }, { id: 'receiver', label: '作为接收方' }] as const
const activeRole = ref<(typeof roles)[number]['id']>('sender')
const state = ref<BackupView>()
const receiver = reactive<Receiver>({ path: '备份', keep: 7, enabled: false })
const task = reactive<Task>({ source: '', address: '', token: '', time: '02:00', zone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC', enabled: true })
const busy = ref(false)
const notice = ref('')
const error = ref('')
const versionList = ref<ReceivedVersions>()
const versionError = ref('')
const deleting = ref(false)
let versionRead = 0
let timer: ReturnType<typeof setInterval> | undefined

async function request<T = BackupView>(action = '', method = 'GET', input?: object) {
  return requestJSON<T>(`/api/settings/backup${action && '/' + action}`, {
    method, headers: { 'X-Lan-Copy-Action': 'backup', 'Content-Type': 'application/json' },
    body: input ? JSON.stringify(input) : undefined,
  })
}

async function refresh() {
  if (busy.value) return
  try {
    const current = await request()
    if (busy.value) return
    if (!state.value) {
      if (current.receiver.path) Object.assign(receiver, current.receiver)
      if (current.task.address) Object.assign(task, current.task, { token: '' })
    }
    state.value = current
  } catch (err) { error.value = err instanceof Error ? err.message : '无法读取备份设置' }
}

async function submit(action: string, method: string, input?: object) {
  if (busy.value) return
  busy.value = true
  error.value = ''; notice.value = ''
  try {
    const updated = await request(action, method, input)
    state.value = updated
    if (action === 'receiver') {
      Object.assign(receiver, updated.receiver)
      await refreshVersions()
    }
    if (action === 'task') Object.assign(task, updated.task, { token: '' })
    notice.value = action === 'test' ? '连接成功，接收方可以接收备份。' : action === 'run' ? '已开始备份。' : '已保存。'
  } catch (err) { error.value = err instanceof Error ? err.message : '操作失败' }
  finally { busy.value = false }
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
    void refresh()
    if (activeRole.value === 'receiver' && !busy.value) void refreshVersions()
  }, 3000)
})
onBeforeUnmount(() => { if (timer) clearInterval(timer) })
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
      aria-labelledby="backup-role-receiver" @submit.prevent="submit('receiver','PUT',receiver)">
      <label class="backup-switch"><input v-model="receiver.enabled" type="checkbox" :disabled="busy"> 启用接收</label>
      <label>接收目录<input v-model.trim="receiver.path" required :disabled="Boolean(state.receiver.path)||busy" placeholder="备份"></label>
      <p>填写共享目录下的相对路径。接收目录在文件页自动标记为「保护」。</p>
      <label>保留成功版本数<input v-model.number="receiver.keep" required type="number" min="1" max="90" :disabled="busy"></label>
      <label v-if="state.receiver.token">接收令牌<input :value="state.receiver.token" type="text" readonly spellcheck="false" autocomplete="off"></label>
      <div class="backup-actions">
        <button type="submit" class="primary" :disabled="busy||(!state.receiver.path&&!receiver.enabled)">保存接收设置</button>
        <button v-if="state.receiver.token" type="button" class="secondary" @click="copyToken(state.receiver.token)">复制令牌</button>
        <button v-if="state.receiver.token&&state.receiver.enabled" type="button" class="secondary" :disabled="busy||!receiver.enabled" @click="submit('receiver','PUT',{...receiver,rotate:true})">更换令牌</button>
      </div>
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
      aria-labelledby="backup-role-sender" @submit.prevent="submit('task','PUT',task)">
      <label class="backup-switch"><input v-model="task.enabled" type="checkbox" :disabled="busy||state.running"> 启用发送</label>
      <label>源目录<input v-model.trim="task.source" placeholder="留空备份整个共享目录" :disabled="busy||state.running"></label>
      <label>接收方地址<input v-model.trim="task.address" required placeholder="局域网或 Tailscale 地址与端口" :disabled="busy||state.running"></label>
      <label>接收令牌<input v-model.trim="task.token" type="text" autocomplete="off" autocapitalize="off" spellcheck="false" :placeholder="state.task.address ? '留空沿用已保存令牌' : '从接收方复制'" :disabled="busy||state.running"></label>
      <div class="backup-clock">
        <label>每日执行时间<input v-model="task.time" type="time" required :disabled="busy||state.running"></label>
        <label>时区<input v-model.trim="task.zone" required placeholder="Asia/Shanghai" :disabled="busy||state.running"></label>
      </div>
      <div class="backup-actions">
        <button type="submit" class="primary" :disabled="busy||state.running">保存发送设置</button>
        <button type="button" class="secondary" :disabled="busy||!task.address" @click="submit('test','POST',{address:task.address,token:task.token})">测试连接</button>
        <button type="button" class="secondary" :disabled="busy||state.running||!state.task.enabled||!task.enabled" @click="submit('run','POST')">立即备份</button>
      </div>
      <dl v-if="state.task.address" class="backup-summary">
        <div><dt>下次执行</dt><dd>{{ date(state.next) }}</dd></div>
        <div><dt>最近尝试</dt><dd>{{ date(state.status.lastAttempt) }}</dd></div>
        <div><dt>最近成功</dt><dd>{{ date(state.status.lastSuccess) }}</dd></div>
        <div v-if="state.status.lastAttempt"><dt>本轮上传</dt><dd>{{ state.status.uploaded }} 个文件 · 跳过 {{ state.status.skipped }} 项</dd></div>
      </dl>
      <p v-if="state.running" role="status">正在备份，任务完成后可保存设置。</p>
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
.backup-form input:not([type=checkbox]) { width: 100%; min-width: 0; padding: 7px 9px; border: 1px solid #cbd5e1; border-radius: 6px; }
.backup-form .backup-switch { display: flex; align-items: center; }
.backup-clock { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
.backup-actions { display: flex; gap: 8px; flex-wrap: wrap; }
.backup-version-management { display: grid; justify-items: start; gap: 8px; margin-top: 8px; border-top: 1px solid var(--line); padding-top: 12px; }
.backup-version-management h4, .backup-versions { margin: 0; }
.backup-versions { width: 100%; padding: 0; list-style: none; }
.backup-versions li { display: flex; justify-content: space-between; align-items: center; gap: 8px; padding: 8px 0; border-bottom: 1px solid var(--line); }
.backup-versions small { display: block; overflow-wrap: anywhere; }
.backup-summary { margin: 4px 0 0; }
.backup-summary div { display: grid; grid-template-columns: 6em 1fr; }
.backup-summary dd { margin: 0; }
</style>
