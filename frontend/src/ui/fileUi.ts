type ToastElement = HTMLElement & { showPopover?: () => void; hidePopover?: () => void }

let toastTimer: ReturnType<typeof setTimeout> | undefined
let toastCloseTimer: ReturnType<typeof setTimeout> | undefined
let toastVisible = false

function toastElement() { return document.querySelector<ToastElement>('#toast') }

function showToastLayer(toast: ToastElement) {
  if (typeof toast.showPopover !== 'function') { toastVisible = true; return }
  if (toastVisible) { try { toast.hidePopover?.() } catch {} }
  try {
    toast.showPopover()
    toastVisible = true
  } catch { toastVisible = false }
}

function hideToastLayer(toast: ToastElement) {
  if (!toastVisible) return
  toastVisible = false
  if (typeof toast.hidePopover === 'function') { try { toast.hidePopover() } catch {} }
}

/** Keep an active toast above a dialog that just entered the top layer. */
export function raiseToast() {
  const toast = toastElement()
  if (!toast || !toastVisible) return
  showToastLayer(toast)
}

export function notify(message: string, error = false) {
  const toast = toastElement()
  if (!toast) return
  if (!toast.dataset.dismissBound) {
    toast.dataset.dismissBound = 'true'
    toast.addEventListener('click', dismissToast)
  }
  if (toastCloseTimer) { clearTimeout(toastCloseTimer); toastCloseTimer = undefined }
  showToastLayer(toast)
  toast.textContent = message
  toast.className = `toast show${error ? ' error' : ''}`
  toast.setAttribute('role', error ? 'alert' : 'status')
  toast.setAttribute('aria-live', error ? 'assertive' : 'polite')
  toast.title = '点击关闭'
  if (toastTimer) clearTimeout(toastTimer)
  const delay = error ? 8000 : 3000
  toastTimer = setTimeout(() => {
    toast.className = 'toast'
    toastCloseTimer = setTimeout(() => {
      toastCloseTimer = undefined
      hideToastLayer(toast)
    }, 240)
  }, delay)
}

export function dismissToast() {
  const toast = toastElement()
  if (!toast) return
  if (toastTimer) clearTimeout(toastTimer)
  if (toastCloseTimer) clearTimeout(toastCloseTimer)
  toastTimer = toastCloseTimer = undefined
  toast.className = 'toast'
  toastCloseTimer = setTimeout(() => {
    toastCloseTimer = undefined
    hideToastLayer(toast)
  }, 240)
}


export function notifyAction(message: string, label: string, action: () => void | Promise<void>) {
  const toast = toastElement()
  if (!toast) return
  if (!toast.dataset.dismissBound) {
    toast.dataset.dismissBound = 'true'
    toast.addEventListener('click', dismissToast)
  }
  if (toastCloseTimer) { clearTimeout(toastCloseTimer); toastCloseTimer = undefined }
  showToastLayer(toast)
  const text = document.createElement('span')
  text.textContent = message
  const button = document.createElement('button')
  button.type = 'button'
  button.className = 'toast-action'
  button.textContent = label
  button.addEventListener('click', async event => {
    event.stopPropagation()
    dismissToast()
    try { await action() } catch {}
  })
  toast.replaceChildren(text, button)
  toast.className = 'toast show action'
  toast.setAttribute('role', 'status')
  toast.setAttribute('aria-live', 'polite')
  toast.title = '点击关闭'
  if (toastTimer) clearTimeout(toastTimer)
  toastTimer = setTimeout(() => {
    toast.className = 'toast'
    toastCloseTimer = setTimeout(() => {
      toastCloseTimer = undefined
      hideToastLayer(toast)
    }, 240)
  }, 6000)
}

export async function copyText(content: string) {
  const previous = document.activeElement as HTMLElement | null
  let copied = false
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(content)
      copied = true
    }
  } catch {}
  if (!copied) {
    const helper = document.createElement('textarea')
    helper.value = content
    helper.setAttribute('readonly', '')
    helper.style.position = 'fixed'
    helper.style.top = '0'
    helper.style.left = '-9999px'
    helper.style.opacity = '0'
    document.body.append(helper)
    helper.focus()
    helper.select()
    helper.setSelectionRange(0, content.length)
    try { copied = document.execCommand('copy') } catch { copied = false }
    helper.remove()
  }
  if (previous?.isConnected) previous.focus()
  return copied
}
