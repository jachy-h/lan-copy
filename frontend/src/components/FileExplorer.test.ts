import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import FileExplorer from './FileExplorer.vue'
import * as dialogs from '../ui/dialog'
import * as contextMenu from '../ui/contextMenu'
import { mountPreview } from '../preview/engine'

vi.mock('../ui/dialog', () => ({ confirm: vi.fn().mockResolvedValue(false), confirmText: vi.fn().mockResolvedValue(false) }))
vi.mock('../ui/contextMenu', () => ({ open: vi.fn(), close: vi.fn(), register: vi.fn(), registerPage: vi.fn() }))
vi.mock('../preview/engine', () => ({ mountPreview: vi.fn(() => ({ destroy: vi.fn() })) }))

const entries = [
  { name: 'zeta.txt', path: 'zeta.txt', directory: false, modified: '2026-10-25T00:00:00Z', size: 10 },
  { name: 'beta', path: 'beta', directory: true, modified: '2026-10-24T00:00:00Z', size: 0 },
  { name: 'alpha.txt', path: 'alpha.txt', directory: false, modified: '2026-10-23T00:00:00Z', size: 2 },
  { name: 'recent.pdf', path: 'recent.pdf', directory: false, previewType: 'application/pdf', modified: new Date().toISOString(), size: 2048 },
]
const response = (body: unknown, status = 200) => ({ ok: status >= 200 && status < 300, status, json: async () => body })
let fetchMock: ReturnType<typeof vi.fn>
let wrapper: ReturnType<typeof mount>

beforeEach(async () => {
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', { configurable: true, value() { this.open = true } })
  Object.defineProperty(HTMLDialogElement.prototype, 'close', { configurable: true, value() { this.open = false; this.dispatchEvent(new Event('close')) } })
  window.location.hash = ''
  localStorage.clear()
  class TestEventSource { static OPEN = 1; readyState = 0; onopen: (() => void) | null = null; onerror: (() => void) | null = null; addEventListener() {}; close() {} }
  vi.stubGlobal('EventSource', TestEventSource)
  Object.defineProperty(window, 'EventSource', { configurable: true, value: TestEventSource })
  fetchMock = vi.fn(async (url: string) => {
    if (url.startsWith('/api/filesystem?')) return response({ entries: url.includes('path=beta') ? [] : entries })
    return response({})
  })
  vi.stubGlobal('fetch', fetchMock)
  wrapper = mount(FileExplorer, { attachTo: document.body })
  await flushPromises()
})

afterEach(() => { wrapper?.unmount(); vi.unstubAllGlobals(); window.location.hash = '' })

describe('FileExplorer', () => {
  it('exposes upload and new-folder actions and opens the file picker', async () => {
    const click = vi.spyOn(HTMLInputElement.prototype, 'click').mockImplementation(() => {})
    try {
      expect(wrapper.find('.explorer-navigation input[type=file]').exists()).toBe(true)
      await wrapper.get('.upload-button').trigger('click')
      expect(click).toHaveBeenCalled()
      await wrapper.get('.new-folder-button').trigger('click')
      expect(document.body.querySelector('#entryName')).not.toBeNull()
    } finally { click.mockRestore() }
  })

  it.each(['alpha.txt', 'recent.pdf'])('downloads %s independently of preview support', async (path) => {
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      expect(this.getAttribute('href')).toBe(`/files/${encodeURIComponent(path)}`)
      expect(this.download).toBe(path)
      expect(this.isConnected).toBe(true)
    })
    try {
      await wrapper.get(`.explorer-row[data-path="${path}"] .row-menu-button`).trigger('click')
      const actions = vi.mocked(contextMenu.open).mock.calls.at(-1)![0]
      expect(actions.some(action => action.label === '预览')).toBe(path === 'recent.pdf')
      await actions.find(action => action.label === '下载')!.action!()
      expect(click).toHaveBeenCalledOnce()
      await new Promise(resolve => setTimeout(resolve, 0))
      expect(document.querySelector('a[download]')).toBeNull()
    } finally { click.mockRestore() }
  })

  it('marks a CSV and opens the inline table from its badge', async () => {
    wrapper.unmount()
    let marked = false
    const csv = { name: 'orders.csv', path: 'data/orders.csv', directory: false, modified: '2026-11-19T00:00:00Z', size: 20, previewType: 'text/csv', table: false }
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url.startsWith('/api/filesystem?')) return response({ entries: [{ ...csv, table: marked }] })
      if (url === '/api/tables/mark') {
        const body = JSON.parse(String(init?.body)) as { marked: boolean }
        marked = body.marked
        return response({ path: csv.path, marked })
      }
      if (url === '/api/tables/query') {
        return response({ path: csv.path, version: 'sha256:v1', columns: ['id', 'status'], rows: [{ _row: 1, values: { id: 'A', status: 'new' } }], total: 1, offset: 0, limit: 50, modified: csv.modified })
      }
      return response({})
    })
    wrapper = mount(FileExplorer, { attachTo: document.body })
    await flushPromises()

    await wrapper.get(`.explorer-row[data-path="${csv.path}"] .row-menu-button`).trigger('click')
    let actions = vi.mocked(contextMenu.open).mock.calls.at(-1)![0]
    expect(actions.some(action => action.label === '标记为智能表格')).toBe(true)
    expect(actions.some(action => action.label === '打开表格')).toBe(false)
    await actions.find(action => action.label === '标记为智能表格')!.action!()
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledWith('/api/tables/mark', expect.objectContaining({ method: 'POST' }))
    expect(wrapper.find(`.explorer-row[data-path="${csv.path}"] .table-tag`).exists()).toBe(true)

    await wrapper.get(`.explorer-row[data-path="${csv.path}"] .table-tag`).trigger('click')
    await flushPromises()
    expect(wrapper.find('.tables-inline').exists()).toBe(true)
    expect(wrapper.text()).toContain('A')

    await wrapper.get('#tableBack').trigger('click')
    expect(wrapper.find('.tables-inline').exists()).toBe(false)

    await wrapper.get(`.explorer-row[data-path="${csv.path}"] .row-menu-button`).trigger('click')
    actions = vi.mocked(contextMenu.open).mock.calls.at(-1)![0]
    expect(actions.some(action => action.label === '打开表格')).toBe(true)
    expect(actions.some(action => action.label === '预览原文件')).toBe(true)
    await actions.find(action => action.label === '取消表格标记')!.action!()
    await flushPromises()
    expect(wrapper.find(`.explorer-row[data-path="${csv.path}"] .table-tag`).exists()).toBe(false)
  })

  it('does not offer a file download for folders', async () => {
    await wrapper.get('.explorer-row[data-path="beta"] .row-menu-button').trigger('click')
    const actions = vi.mocked(contextMenu.open).mock.calls.at(-1)![0]
    expect(actions.some(action => action.label === '打开')).toBe(true)
    expect(actions.some(action => action.label === '下载')).toBe(false)
  })

  it('reserves the empty area on initial load and keeps it visible during revalidation', async () => {
    wrapper.unmount()
    // Drain jsdom's pending history event from the test setup before remounting.
    await flushPromises()
    let finish!: (value: ReturnType<typeof response>) => void
    fetchMock.mockImplementation(() => new Promise(resolve => { finish = resolve }))
    wrapper = mount(FileExplorer, { attachTo: document.body })
    expect(wrapper.get('.empty').isVisible()).toBe(true)
    expect(wrapper.get('.empty').text()).toContain('正在读取文件列表')
    finish(response({ entries: [] }))
    await flushPromises()
    const empty = wrapper.get('.empty').element
    expect(wrapper.get('.empty').text()).toContain('这个文件夹还是空的')
    const menu = vi.mocked(contextMenu.registerPage).mock.calls.at(-1)![0]()
    const refreshing = menu.find(item => item.label === '刷新文件列表')!.action!()
    await flushPromises()
    expect(wrapper.get('.empty').element).toBe(empty)
    expect(wrapper.get('.empty').isVisible()).toBe(true)
    expect(wrapper.get('.empty').text()).not.toContain('正在读取文件列表')
    finish(response({ entries: [] }))
    await refreshing
    await flushPromises()
    expect(wrapper.get('.empty').text()).toContain('这个文件夹还是空的')
  })

  it('loads rows with directories first, sorts by name, and navigates into a folder', async () => {
    const names = wrapper.findAll('.file-name').map(element => element.text())
    expect(names).toEqual(['beta', 'alpha.txt', 'recent.pdf', 'zeta.txt'])
    expect(wrapper.find('.recent-tag').text()).toBe('新')
    await wrapper.get('[data-sort="name"]').trigger('click')
    expect(wrapper.findAll('.file-name').map(element => element.text())).toEqual(['beta', 'zeta.txt', 'recent.pdf', 'alpha.txt'])
    await wrapper.get('.folder-name').trigger('click')
    await flushPromises()
    expect(fetchMock).toHaveBeenLastCalledWith(expect.stringContaining('path=beta'), expect.objectContaining({ cache: 'no-store' }))
    expect(wrapper.get('.breadcrumbs').text()).toContain('beta')
  })

  it('navigates and expands folders from the resource tree', async () => {
    const folder = wrapper.findAll('.tree-row .tree-label').find(label => label.text().includes('beta'))
    expect(folder).toBeTruthy()
    await folder!.trigger('click')
    await flushPromises()
    expect(location.hash).toContain('path=beta')
    expect(wrapper.get('.tree-row.active').text()).toContain('beta')
    expect(wrapper.get('.tree-status').text()).toBe('空文件夹')
  })

  it('collapses the current expanded folder when its tree label is clicked again', async () => {
    const folder = () => wrapper.findAll('.tree-row .tree-label').find(label => label.text().includes('beta'))!
    await folder().trigger('click')
    await flushPromises()
    expect(wrapper.get('.tree-status').text()).toBe('空文件夹')
    await folder().trigger('click')
    await flushPromises()
    expect(wrapper.find('.tree-status').exists()).toBe(false)
  })

  it('resizes the resource tree with the keyboard and saves the width', async () => {
    const handle = wrapper.get('.explorer-resizer')
    const initial = Number(handle.attributes('aria-valuenow'))
    await handle.trigger('keydown', { key: 'ArrowRight' })
    const width = Math.min(480, initial + 16)
    expect(wrapper.get('.explorer-resizer').attributes('aria-valuenow')).toBe(String(width))
    expect(localStorage.getItem('lan-copy.files.tree-width')).toBe(String(width))
    await wrapper.get('.explorer-resizer').trigger('dblclick')
    expect(wrapper.get('.explorer-resizer').attributes('aria-valuenow')).toBe(String(initial))
  })

  it('opens file previews in the inline pane and returns to the list', async () => {
    await wrapper.get('.explorer-row[data-path="recent.pdf"] .file-name').trigger('click')
    await flushPromises()
    expect(wrapper.find('.inline-preview').exists()).toBe(true)
    expect(wrapper.find('.explorer-navigation').exists()).toBe(false)
    expect(document.querySelector('#previewDialog')).toBeNull()
    expect(vi.mocked(mountPreview)).toHaveBeenCalledWith(expect.any(HTMLElement), 'recent.pdf')
    await wrapper.get('#previewBack').trigger('click')
    expect(wrapper.find('.inline-preview').exists()).toBe(false)
    expect(wrapper.find('.explorer-navigation').exists()).toBe(true)
  })

  it('clears row selection when clicking outside the file rows', async () => {
    const row = wrapper.get('.explorer-row[data-path="zeta.txt"]')
    await row.trigger('click')
    expect(row.classes()).toContain('selected')
    await wrapper.get('.explorer-navigation').trigger('click')
    expect(row.classes()).not.toContain('selected')
  })

  it('debounces recursive search and highlights matching names', async () => {
    vi.useFakeTimers()
    await wrapper.get('[aria-label="搜索当前文件夹及子文件夹"]').setValue('alpha')
    vi.advanceTimersByTime(220)
    await flushPromises()
    expect(fetchMock).toHaveBeenLastCalledWith(expect.stringContaining('q=alpha'), expect.objectContaining({ cache: 'no-store' }))
    expect(wrapper.get('mark').text()).toBe('alpha')
    vi.useRealTimers()
  })

  it('requires a second confirmation before recursively deleting a non-empty directory', async () => {
    vi.mocked(dialogs.confirm).mockResolvedValue(true)
    fetchMock.mockImplementationOnce(async () => response({ error: '目录包含内容', requiresConfirmation: true }, 409))
    fetchMock.mockImplementationOnce(async () => response({}))
    const row = wrapper.find('.explorer-row[data-path="beta"]').element
    const resolveMenu = vi.mocked(contextMenu.register).mock.calls[0][1]
    const actions = resolveMenu(new MouseEvent('contextmenu'), row)
    await actions.find(action => action.label === '删除')!.action?.()
    await flushPromises()
    const deleteCalls = fetchMock.mock.calls.filter(([url]) => url === '/api/filesystem/delete')
    expect(deleteCalls).toHaveLength(2)
    expect(JSON.parse(deleteCalls[0][1]?.body as string)).toEqual({ path: 'beta' })
    expect(JSON.parse(deleteCalls[1][1]?.body as string)).toEqual({ path: 'beta', recursive: true })
    expect(vi.mocked(dialogs.confirm)).toHaveBeenCalledTimes(2)
  })

  it('sends rename and mkdir operations with the existing API shape', async () => {
    await wrapper.get('.file-row').trigger('click')
    await wrapper.get('.row-menu-button').trigger('click')
    const resolver = vi.mocked(contextMenu.register).mock.calls[0][1]
    const item = wrapper.find('.explorer-row').element
    const menu = resolver(new MouseEvent('contextmenu'), item)
    const rename = menu.find((action: { label?: string }) => action.label === '重命名')
    expect(rename).toBeTruthy()
    await rename!.action?.()
    await flushPromises()
    const input = document.body.querySelector<HTMLInputElement>('#entryName')!
    input.value = 'renamed'; input.dispatchEvent(new Event('input', { bubbles: true }))
    document.body.querySelector('.fs-dialog form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledWith('/api/filesystem/rename', expect.objectContaining({ method: 'POST', body: JSON.stringify({ path: 'beta', destination: '', name: 'renamed' }) }))
  })
  it('copies named share links instead of raw paths', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })

    const fileRow = wrapper.get('.explorer-row[data-path="zeta.txt"]')
    await fileRow.get('.row-menu-button').trigger('click')
    const fileActions = vi.mocked(contextMenu.open).mock.calls.at(-1)![0]
    expect(fileActions.some(action => action.label === '复制路径')).toBe(false)
    await fileActions.find(action => action.label === '复制分享链接')!.action!()
    expect(writeText).toHaveBeenLastCalledWith(`zeta.txt： ${location.origin}/preview.html?path=zeta.txt`)

    const folderRow = wrapper.get('.explorer-row[data-path="beta"]')
    await folderRow.get('.row-menu-button').trigger('click')
    const folderActions = vi.mocked(contextMenu.open).mock.calls.at(-1)![0]
    await folderActions.find(action => action.label === '复制分享链接')!.action!()
    expect(writeText).toHaveBeenLastCalledWith(`beta： ${location.origin}/#path=beta`)

    await folderRow.trigger('click')
    await folderRow.trigger('keydown', { key: 'c', ctrlKey: true })
    await flushPromises()
    expect(writeText).toHaveBeenLastCalledWith(`beta： ${location.origin}/#path=beta`)
  })

  it('opens printing only from the supported single-file menu action', async () => {
    const row = wrapper.get('.explorer-row[data-path="recent.pdf"]')
    await row.trigger('click')
    expect(wrapper.emitted('print')).toBeUndefined()
    await row.get('.row-menu-button').trigger('click')
    const actions = vi.mocked(contextMenu.open).mock.calls.at(-1)![0]
    await actions.find(action => action.label === '打印')!.action!()
    expect(wrapper.emitted('print')).toEqual([['recent.pdf']])
    for (const path of ['alpha.txt', 'beta']) {
      await wrapper.get(`.explorer-row[data-path="${path}"] .row-menu-button`).trigger('click')
      expect(vi.mocked(contextMenu.open).mock.calls.at(-1)![0].some(action => action.label === '打印')).toBe(false)
    }
  })

})
