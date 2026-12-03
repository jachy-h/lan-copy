import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import PreviewPage from './PreviewPage.vue'
import { mountPreview } from '../preview/engine'

vi.mock('../preview/engine', () => ({ mountPreview: vi.fn(() => ({ destroy: vi.fn() })) }))

beforeEach(() => {
  vi.clearAllMocks()
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', { configurable: true, value() { this.open = true } })
  Object.defineProperty(HTMLDialogElement.prototype, 'close', { configurable: true, value() { this.open = false; this.dispatchEvent(new Event('close')) } })
  vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')))
})
afterEach(() => {
  vi.unstubAllGlobals()
  window.history.replaceState(null, '', '/')
})

describe('PreviewPage', () => {
  it('preserves the preview query, download URL, and transfer return destination', async () => {
    window.history.replaceState(null, '', '/preview.html?path=folder%2Fone%20%23.pdf&from=transfer')
    const wrapper = mount(PreviewPage, { attachTo: document.body })
    await flushPromises()
    expect(wrapper.get('#previewTitle').text()).toBe('one #.pdf')
    expect(wrapper.get('#previewBack').attributes('href')).toBe('/transfer-text')
    expect(wrapper.get('#previewDownload').attributes('href')).toContain('/files/folder%2Fone%20%23.pdf')
    expect(vi.mocked(mountPreview)).toHaveBeenCalledWith(expect.any(HTMLElement), 'folder/one #.pdf')
    const engine = vi.mocked(mountPreview).mock.results.at(-1)?.value
    wrapper.unmount()
    expect(engine.destroy).toHaveBeenCalledOnce()
  })

  it('shows images inline and opens the shared viewer from the image', async () => {
    window.history.replaceState(null, '', '/preview.html?path=album%2Fphoto.PNG')
    const wrapper = mount(PreviewPage, { attachTo: document.body })
    await flushPromises()
    expect(vi.mocked(mountPreview)).not.toHaveBeenCalled()
    const image = wrapper.get('.preview-content .preview-image')
    expect(image.attributes('src')).toBe('/preview-files/album%2Fphoto.PNG')
    expect(wrapper.get('#previewStatus').text()).toBe('点击图片全屏查看')
    expect(wrapper.get('#previewDownload').attributes('href')).toContain('/files/album%2Fphoto.PNG')
    await image.trigger('click')
    await flushPromises()
    expect(wrapper.get('.fragment-image-preview-dialog').attributes('open')).toBeDefined()
    expect(wrapper.get('.fragment-image-preview-dialog .fragment-image-preview').attributes('src')).toBe('/preview-files/album%2Fphoto.PNG')
    wrapper.unmount()
  })
})
