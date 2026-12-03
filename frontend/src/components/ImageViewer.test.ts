import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ImageViewer from './ImageViewer.vue'

afterEach(() => vi.unstubAllGlobals())

function mountInline() {
  vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')))
  return mount(ImageViewer, {
    props: { src: '/preview-files/photo.png', alt: 'photo.png', filename: 'photo.png', mime: 'image/png', showHeader: false },
    attachTo: document.body,
  })
}

describe('ImageViewer', () => {
  it('renders its own toolbar for embedded previews without duplicating the title header', async () => {
    const wrapper = mount(ImageViewer, {
      props: { src: '/preview-files/photo.png', filename: 'photo.png', showHeader: false },
      attachTo: document.body,
    })
    await flushPromises()
    expect(wrapper.classes()).toContain('image-viewer-inline')
    expect(wrapper.find('.image-viewer-head').exists()).toBe(false)
    expect(wrapper.get('.fragment-image-preview').attributes('src')).toBe('/preview-files/photo.png')
    expect(wrapper.find('.image-viewer-zoom-in').exists()).toBe(true)
    expect(wrapper.get('.image-viewer-save').text()).toBe('保存图片')
    wrapper.unmount()
  })

  it('shows a header and reports close only when the dialog options request it', async () => {
    const wrapper = mount(ImageViewer, {
      props: { src: '/preview-files/photo.png', filename: 'photo.png', showHeader: true, showClose: true },
      attachTo: document.body,
    })
    await flushPromises()
    expect(wrapper.get('#fragmentImagePreviewTitle').text()).toContain('photo.png')
    await wrapper.get('.image-viewer-close').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    wrapper.unmount()
  })

  it('zooms and resets inside an embedded pane', async () => {
    const wrapper = mountInline()
    await flushPromises()
    await wrapper.get('.image-viewer-zoom-in').trigger('click')
    expect(wrapper.get('.fragment-image-preview').attributes('style')).toContain('scale(1.5)')
    await wrapper.get('.image-viewer-zoom-reset').trigger('click')
    expect(wrapper.get('.fragment-image-preview').attributes('style')).toContain('scale(1)')
    wrapper.unmount()
  })
})
