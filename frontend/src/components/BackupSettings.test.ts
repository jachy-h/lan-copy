import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import BackupSettings from './BackupSettings.vue'

interface View {
  receiver: { path: string; keep: number; enabled: boolean; token?: string }
  task: { source: string; address: string; token?: string; time: string; zone: string; enabled: boolean }
  running: boolean
  status: { skipped: number; uploaded: number }
}

const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const response = (body: unknown) => ({ ok: true, status: 200, json: async () => body })
let view: View
let fetchMock: ReturnType<typeof vi.fn>
let wrapper: ReturnType<typeof mount>

function backupView(): View {
  return {
    receiver: { path: '', keep: 7, enabled: false },
    task: { source: '', address: '', token: '', time: '02:00', zone: localZone, enabled: false },
    running: false,
    status: { skipped: 0, uploaded: 0 },
  }
}

beforeEach(() => {
  vi.useFakeTimers()
  view = backupView()
  fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/versions')) return response({ receiving: false, busy: false, versions: [] })
    if (init?.method === 'PUT' && url.endsWith('/receiver')) {
      const input = JSON.parse(String(init.body))
      view.receiver = { ...input, token: input.enabled ? (view.receiver.token || 'receiver-token') : view.receiver.token }
      return response(view)
    }
    if (init?.method === 'PUT' && url.endsWith('/task')) {
      const input = JSON.parse(String(init.body))
      view.task = { ...input, token: '' }
      return response(view)
    }
    return response(view)
  })
  vi.stubGlobal('fetch', fetchMock)
  wrapper = mount(BackupSettings)
})

afterEach(() => {
  wrapper?.unmount()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

async function settle(delay = 800) {
  vi.advanceTimersByTime(delay)
  await flushPromises()
}

function writes(path: string) {
  return fetchMock.mock.calls.filter(([url, init]) => String(url).endsWith(path) && (init as RequestInit | undefined)?.method === 'PUT')
}

describe('BackupSettings', () => {
  it('starts with sender and receiver disabled and hides configuration', async () => {
    await flushPromises()
    const sender = wrapper.get('#backup-panel-sender')
    const receiver = wrapper.get('#backup-panel-receiver')
    expect((sender.get('input[type=checkbox]').element as HTMLInputElement).checked).toBe(false)
    expect((receiver.get('input[type=checkbox]').element as HTMLInputElement).checked).toBe(false)
    expect(sender.find('input[placeholder="局域网或 Tailscale 地址与端口"]').exists()).toBe(false)
    expect(sender.findAll('button').map(button => button.text())).not.toContain('测试连接')
    expect(receiver.find('input#backup-receiver-path').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('保存发送设置')
    expect(wrapper.text()).not.toContain('保存接收设置')
    expect(writes('/receiver')).toHaveLength(0)
    expect(writes('/task')).toHaveLength(0)
  })

  it('auto-saves receiver settings when enabled and disabled', async () => {
    await flushPromises()
    const receiver = wrapper.get('#backup-panel-receiver')
    await receiver.get('input[type=checkbox]').setValue(true)
    expect(receiver.find('input#backup-receiver-path').exists()).toBe(true)
    await settle(800)
    expect(writes('/receiver')).toHaveLength(1)
    expect(JSON.parse(String((writes('/receiver')[0][1] as RequestInit).body))).toMatchObject({ path: '备份', keep: 7, enabled: true })
    expect(receiver.get('input[readonly]').attributes('value')).toBe('receiver-token')
    expect(receiver.text()).toContain('已自动保存。')

    await receiver.get('input[type=checkbox]').setValue(false)
    await settle(0)
    expect(writes('/receiver')).toHaveLength(2)
    expect(JSON.parse(String((writes('/receiver')[1][1] as RequestInit).body))).toMatchObject({ path: '备份', enabled: false })
    expect(receiver.find('input#backup-receiver-path').exists()).toBe(false)
  })

  it('waits for required sender fields, then auto-saves with a timezone select', async () => {
    await flushPromises()
    const sender = wrapper.get('#backup-panel-sender')
    await sender.get('input[type=checkbox]').setValue(true)
    expect(sender.find('input[placeholder="局域网或 Tailscale 地址与端口"]').exists()).toBe(true)
    expect(sender.find('input[placeholder="Asia/Shanghai"]').exists()).toBe(false)
    const zones = sender.get('select')
    expect(zones.findAll('option').map(option => option.attributes('value'))).toContain(localZone)

    await sender.get('input[placeholder="局域网或 Tailscale 地址与端口"]').setValue('192.168.1.2:8080')
    await settle()
    expect(writes('/task')).toHaveLength(0)
    expect(sender.text()).toContain('填写接收令牌后自动保存。')

    await sender.get('input[placeholder="从接收方复制"]').setValue('sender-token')
    await settle()
    expect(writes('/task')).toHaveLength(1)
    expect(JSON.parse(String((writes('/task')[0][1] as RequestInit).body))).toMatchObject({
      address: '192.168.1.2:8080', token: 'sender-token', time: '02:00', zone: localZone, enabled: true,
    })
    expect(sender.text()).toContain('已自动保存。')
  })
})
