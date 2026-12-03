import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import FilePreviewPane from './FilePreviewPane.vue'
import { mountPreview } from '../preview/engine'

vi.mock('../preview/engine', () => ({ mountPreview: vi.fn(() => ({ destroy: vi.fn() })) }))

beforeEach(() => {
  vi.clearAllMocks()
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', { configurable: true, value() { this.open = true } })
  Object.defineProperty(HTMLDialogElement.prototype, 'close', { configurable: true, value() { this.open = false; this.dispatchEvent(new Event('close')) } })
  vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')))
})
afterEach(() => vi.unstubAllGlobals())

describe('FilePreviewPane', () => {
  it('shows images in the original inline pane and opens the shared fullscreen viewer on click', async () => {
    const wrapper = mount(FilePreviewPane, { props: { path: 'album/photo.PNG' }, attachTo: document.body })
    await flushPromises()
    expect(vi.mocked(mountPreview)).not.toHaveBeenCalled()
    expect(wrapper.find('.preview-image-content').exists()).toBe(false)
    const image = wrapper.get('.preview-image')
    expect(image.attributes('src')).toBe('/preview-files/album%2Fphoto.PNG')
    expect(wrapper.get('#previewStatus').text()).toBe('点击图片全屏查看')
    expect(wrapper.get('#previewDownload').attributes('href')).toContain('/files/album%2Fphoto.PNG')

    await image.trigger('click')
    await flushPromises()
    expect(wrapper.get('.fragment-image-preview-dialog').attributes('open')).toBeDefined()
    expect(wrapper.get('.fragment-image-preview-dialog .fragment-image-preview').attributes('src')).toBe('/preview-files/album%2Fphoto.PNG')
    await wrapper.get('.image-viewer-close').trigger('click')
    await flushPromises()
    expect(wrapper.find('.fragment-image-preview-dialog').exists()).toBe(false)
    expect(document.activeElement).toBe(image.element)
    wrapper.unmount()
  })

  it('keeps the preview engine for non-image files', async () => {
    const wrapper = mount(FilePreviewPane, { props: { path: 'docs/report.pdf' }, attachTo: document.body })
    await flushPromises()
    expect(vi.mocked(mountPreview)).toHaveBeenCalledWith(expect.any(HTMLElement), 'docs/report.pdf')
    expect(wrapper.find('.preview-image').exists()).toBe(false)
    expect(wrapper.get('#previewStatus').text()).toBe('正在读取文件…')
    wrapper.unmount()
    expect(vi.mocked(mountPreview).mock.results.at(-1)?.value.destroy).toHaveBeenCalledOnce()
  })
})
