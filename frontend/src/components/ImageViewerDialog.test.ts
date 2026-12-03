import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ImageViewerDialog from './ImageViewerDialog.vue'

const image = new File([new Uint8Array([137, 80, 78, 71])], '截图.png', { type: 'image/png' })
let wrapper: ReturnType<typeof mount>
let originalUserAgent: string
const share = vi.fn()

beforeEach(() => {
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', { configurable: true, value() { this.open = true } })
  Object.defineProperty(HTMLDialogElement.prototype, 'close', { configurable: true, value() { this.open = false; this.dispatchEvent(new Event('close')) } })
  Object.defineProperty(HTMLAnchorElement.prototype, 'click', { configurable: true, value: vi.fn() })
  originalUserAgent = navigator.userAgent
  Object.defineProperty(navigator, 'userAgent', { configurable: true, value: 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)' })
  Object.defineProperty(navigator, 'canShare', { configurable: true, value: () => true })
  Object.defineProperty(navigator, 'share', { configurable: true, value: share })
  Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: vi.fn(() => 'blob:image') })
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() })
  share.mockResolvedValue(undefined)
})

afterEach(() => {
  wrapper?.unmount()
  vi.clearAllMocks()
  Object.defineProperty(navigator, 'userAgent', { configurable: true, value: originalUserAgent })
  delete (navigator as unknown as { canShare?: unknown }).canShare
  delete (navigator as unknown as { share?: unknown }).share
})

function mountViewer() {
  wrapper = mount(ImageViewerDialog, {
    props: { open: true, src: '/api/texts/0011223344556677/images/0', alt: '截图', filename: '截图.png', mime: 'image/png', file: image },
    attachTo: document.body,
  })
  return wrapper
}

describe('ImageViewerDialog', () => {
  it('opens a fullscreen preview with the image name', async () => {
    mountViewer()
    await flushPromises()
    expect(wrapper.get('.fragment-image-preview-dialog').attributes('open')).toBeDefined()
    expect(wrapper.get('.fragment-image-preview').attributes('src')).toBe('/api/texts/0011223344556677/images/0')
    expect(wrapper.get('#fragmentImagePreviewTitle').text()).toContain('截图.png')
  })

  it('zooms with the toolbar and resets to fit', async () => {
    mountViewer()
    await flushPromises()
    await wrapper.get('.image-viewer-zoom-in').trigger('click')
    expect(wrapper.get('.fragment-image-preview').attributes('style')).toContain('scale(1.5)')
    expect(wrapper.get('.image-viewer-zoom-reset').text()).toBe('1.5×')
    await wrapper.get('.image-viewer-zoom-reset').trigger('click')
    expect(wrapper.get('.fragment-image-preview').attributes('style')).toContain('scale(1)')
    expect(wrapper.get('.image-viewer-zoom-reset').text()).toBe('适应')
  })

  it('zooms on double click and reports load errors', async () => {
    mountViewer()
    await flushPromises()
    await wrapper.get('.image-viewer-stage').trigger('dblclick', { clientX: 10, clientY: 10 })
    expect(wrapper.get('.fragment-image-preview').attributes('style')).toContain('scale(2.5)')
    await wrapper.get('.fragment-image-preview').trigger('error')
    expect(wrapper.get('.image-viewer-error').text()).toContain('图片无法显示')
  })

  it('closes from the toolbar button', async () => {
    mountViewer()
    await flushPromises()
    await wrapper.get('.image-viewer-close').trigger('click')
    expect(wrapper.emitted('update:open')?.[0]).toEqual([false])
  })

  it('shares the prepared image on mobile', async () => {
    mountViewer()
    await flushPromises()
    await wrapper.get('.image-viewer-save').trigger('click')
    await flushPromises()
    expect(share).toHaveBeenCalledWith({ files: [image], title: '截图.png' })
    expect(wrapper.get('.image-viewer-hint').text()).toBe('已打开分享面板，可保存到相册')
  })

  it('falls back to a download when sharing fails', async () => {
    share.mockRejectedValue(new Error('share failed'))
    mountViewer()
    await flushPromises()
    await wrapper.get('.image-viewer-save').trigger('click')
    await flushPromises()
    expect(wrapper.get('.image-viewer-hint').text()).toBe('已下载图片，可在“文件”中查看；长按图片也可存入相册')
  })

  it('shows save failures inside the viewer', async () => {
    share.mockRejectedValue(new Error('share failed'))
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: () => { throw new Error('cannot create blob URL') } })
    mountViewer()
    await flushPromises()
    await wrapper.get('.image-viewer-save').trigger('click')
    await flushPromises()
    expect(wrapper.get('.image-viewer-hint').text()).toBe('保存失败，请长按图片选择保存')
    expect(wrapper.get('.image-viewer-hint').classes()).toContain('error')
  })
})
