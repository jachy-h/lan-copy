#!/usr/bin/env node
// Local development supervisor: runs Air (backend) and Vite (frontend) together.
// `make dev` starts both in the foreground; `make dev-stop` cleans up from any terminal.
import { spawn, spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import net from 'node:net'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const pidFile = join(root, 'tmp', 'dev.pid')
const backendPort = 8080
const frontendURL = 'http://127.0.0.1:5173/'
const backendURL = `http://127.0.0.1:${backendPort}/`

function toPid(value) {
  const pid = Number(value)
  return Number.isInteger(pid) && pid > 1 ? pid : 0
}

function parseRecord(raw) {
  try {
    const data = JSON.parse(raw)
    if (!data || typeof data !== 'object' || Array.isArray(data)) return null
    const record = {
      supervisor: toPid(data.supervisor),
      backend: toPid(data.backend),
      frontend: toPid(data.frontend),
      startedAt: typeof data.startedAt === 'string' ? data.startedAt : '',
    }
    if (!record.supervisor && !record.backend && !record.frontend) return null
    return record
  } catch {
    return null
  }
}

function readRecord() {
  if (!existsSync(pidFile)) return null
  const record = parseRecord(readFileSync(pidFile, 'utf8'))
  if (!record) {
    rmSync(pidFile, { force: true })
    console.warn(`已忽略无法解析的进程记录 ${pidFile}`)
    return null
  }
  return record
}

function writeRecord(record) {
  mkdirSync(dirname(pidFile), { recursive: true })
  writeFileSync(pidFile, JSON.stringify(record, null, 2) + '\n')
}

function removeRecord() {
  rmSync(pidFile, { force: true })
}

function isAlive(pid) {
  if (!pid) return false
  try {
    process.kill(pid, 0)
    return true
  } catch (error) {
    return error.code === 'EPERM'
  }
}

function commandOf(pid) {
  const result = spawnSync('ps', ['-p', String(pid), '-o', 'command='], { encoding: 'utf8' })
  if (result.error || result.status !== 0) return null
  return result.stdout.trim()
}

// A reused PID must never be signalled: only act when the command still looks like ours.
function looksLike(pid, pattern) {
  const command = commandOf(pid)
  return command === null || pattern.test(command)
}

function signal(pid, name) {
  try {
    process.kill(-pid, name)
    return true
  } catch {
    try {
      process.kill(pid, name)
      return true
    } catch {
      return false
    }
  }
}

function delay(ms) {
  return new Promise(resolveDelay => setTimeout(resolveDelay, ms))
}

async function waitForExit(pids, timeout) {
  const deadline = Date.now() + timeout
  while (Date.now() < deadline) {
    if (!pids.some(isAlive)) return true
    await delay(100)
  }
  return !pids.some(isAlive)
}

async function stopGroups(pids, pattern) {
  const targets = pids.filter(pid => pid && isAlive(pid) && looksLike(pid, pattern))
  for (const pid of targets) signal(pid, 'SIGINT')
  if (!(await waitForExit(targets, 6000))) {
    for (const pid of targets) if (isAlive(pid)) signal(pid, 'SIGKILL')
    await waitForExit(targets, 2000)
  }
  return targets
}

function portInUse(port) {
  return new Promise(resolveCheck => {
    const socket = net.connect({ host: '127.0.0.1', port })
    const finish = inUse => {
      socket.removeAllListeners()
      socket.destroy()
      resolveCheck(inUse)
    }
    socket.setTimeout(500, () => finish(false))
    socket.once('connect', () => finish(true))
    socket.once('error', () => finish(false))
  })
}

function npmCommand() {
  return process.platform === 'win32' ? 'npm.cmd' : 'npm'
}

function printAddresses() {
  console.log(`  后端 / backend : ${backendURL}`)
  console.log(`  前端 / frontend: ${frontendURL}（以 Vite 输出为准 / see Vite output）`)
}

function describeExit(code, signal) {
  if (signal) return `信号 ${signal}`
  return `退出码 ${code}`
}

async function stop() {
  const record = readRecord()
  if (!record) {
    console.log('没有正在运行的开发服务 / no development service is running.')
    return 0
  }
  const supervisorOurs = record.supervisor && isAlive(record.supervisor) && looksLike(record.supervisor, /dev\.mjs/)
  const children = [record.backend, record.frontend]
  if (!supervisorOurs && !children.some(isAlive)) {
    removeRecord()
    console.log('未发现运行中的进程，已清理记录 / stale record removed.')
    return 0
  }

  if (supervisorOurs) {
    console.log(`正在停止开发服务（PID ${record.supervisor}）… / stopping development service`)
    signal(record.supervisor, 'SIGTERM')
    if (!(await waitForExit([record.supervisor], 12000))) {
      signal(record.supervisor, 'SIGKILL')
      await waitForExit([record.supervisor], 2000)
    }
  }

  // The supervisor normally cleans its children; this covers a hard-killed supervisor.
  await stopGroups(children, /air|vite|npm|node/i)
  removeRecord()
  console.log('开发服务已停止 / development service stopped.')
  return 0
}

async function run() {
  const stale = readRecord()
  if (stale) {
    if (stale.supervisor && isAlive(stale.supervisor) && looksLike(stale.supervisor, /dev\.mjs/)) {
      console.log(`开发服务已在运行（PID ${stale.supervisor}）/ already running`)
      printAddresses()
      console.log('执行 make dev-stop 可停止 / run make dev-stop to stop.')
      return 0
    }
    if ([stale.backend, stale.frontend].some(pid => pid && isAlive(pid) && looksLike(pid, /air|vite|npm|node/i))) {
      console.error('检测到上次未清理的开发进程 / stale development processes found:')
      console.error(`  ${pidFile}`)
      console.error('请先执行 make dev-stop 清理后重试 / run make dev-stop first.')
      return 1
    }
    removeRecord()
  }

  if (spawnSync('sh', ['-c', 'command -v air'], { stdio: 'ignore' }).status !== 0) {
    console.error('未找到 air / air not found. Install it with:')
    console.error('  go install github.com/air-verse/air@latest')
    return 1
  }
  if (!existsSync(join(root, 'frontend', 'node_modules'))) {
    console.error('未找到 frontend/node_modules / frontend dependencies are missing. Run:')
    console.error('  cd frontend && npm ci')
    return 1
  }
  if (await portInUse(backendPort)) {
    console.error(`后端端口 ${backendPort} 已被占用 / backend port ${backendPort} is in use.`)
    console.error(`请先关闭占用进程（lsof -nP -iTCP:${backendPort} -sTCP:LISTEN）或执行 make dev-stop。`)
    console.error('Close the process above or run make dev-stop.')
    return 1
  }

  console.log('启动开发服务 / starting development service…')
  const backend = spawn('air', [], {
    cwd: root,
    detached: true,
    stdio: 'inherit',
    env: process.env,
  })
  const frontend = spawn(npmCommand(), ['run', 'dev', '--', '--host'], {
    cwd: join(root, 'frontend'),
    detached: true,
    stdio: 'inherit',
    env: process.env,
  })
  const children = [
    { name: '后端 / backend', process: backend },
    { name: '前端 / frontend', process: frontend },
  ]

  let shuttingDown = false
  let exitCode = 0

  const shutdown = async code => {
    if (shuttingDown) {
      for (const child of children) if (child.process.pid) signal(child.process.pid, 'SIGKILL')
      removeRecord()
      process.exit(130)
    }
    shuttingDown = true
    exitCode = code
    console.log('\n正在停止前后端服务 / stopping both services…')
    for (const child of children) if (child.process.pid) signal(child.process.pid, 'SIGINT')
    const pids = children.map(child => child.process.pid).filter(Boolean)
    if (!(await waitForExit(pids, 8000))) {
      for (const pid of pids) if (isAlive(pid)) signal(pid, 'SIGKILL')
      await waitForExit(pids, 2000)
    }
    removeRecord()
    process.exit(exitCode)
  }

  for (const child of children) {
    child.process.on('error', error => {
      if (shuttingDown) return
      console.error(`启动${child.name}失败 / failed to start ${child.name}: ${error.message}`)
      shutdown(1)
    })
    child.process.on('exit', (code, signal) => {
      if (shuttingDown) return
      console.error(`\n${child.name}已退出（${describeExit(code, signal)}）/ exited, stopping the other service…`)
      shutdown(code === 0 ? 0 : 1)
    })
  }

  for (const event of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
    process.on(event, () => shutdown(0))
  }

  writeRecord({
    supervisor: process.pid,
    backend: backend.pid || 0,
    frontend: frontend.pid || 0,
    startedAt: new Date().toISOString(),
  })
  console.log('开发服务已启动 / development service started')
  printAddresses()
  console.log('Ctrl-C 停止；另一个终端可执行 make dev-stop / press Ctrl-C or run make dev-stop')
  return new Promise(() => {})
}

const args = process.argv.slice(2)
if (args.includes('--help') || args.includes('-h')) {
  console.log('用法 / usage: node scripts/dev.mjs [--stop]')
  console.log('  默认同时启动 air 与 Vite；--stop 停止由它启动的服务。')
  console.log('  Start air and Vite together by default; --stop stops the running pair.')
  process.exit(0)
}

const code = args.includes('--stop') ? await stop() : await run()
if (Number.isInteger(code)) process.exit(code)
