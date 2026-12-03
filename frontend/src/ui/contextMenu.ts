export interface MenuItem { label?: string; danger?: boolean; disabled?: boolean; separator?: boolean; action?: () => void | Promise<void> }
type Provider = { selector: string; resolve: (event: MouseEvent, row: Element) => MenuItem[] }
const ignored = "input,textarea,select,[contenteditable]:not([contenteditable='false']),a,dialog,iframe,video,audio,canvas"
let menu: HTMLElement | null = null
let returnFocus: Element | null = null
let providers: Provider[] = []
let pageProvider: (() => MenuItem[]) | null = null
let listenersInstalled = false
let longPressTimer: ReturnType<typeof setTimeout> | undefined
let longPressStart: { x: number; y: number; row: Element; provider: Provider } | null = null
let suppressClicksUntil = 0
let stableMenu = false

function ensureMenu() { if (!menu?.isConnected) menu = document.querySelector<HTMLElement>('#fileMenu'); return menu }
export function close(restore = true) {
  const node = ensureMenu()
  if (!node || node.hidden) return
  node.hidden = true
  stableMenu = false
  if (restore && returnFocus?.isConnected && !returnFocus.matches('body')) (returnFocus as HTMLElement).focus()
}
function cancelLongPress() {
  if (longPressTimer) clearTimeout(longPressTimer)
  longPressTimer = undefined
  longPressStart = null
}

export function open(items: MenuItem[], x: number, y: number, trigger: Element | null) {
  const node = ensureMenu()
  if (!node || !items?.length) return
  close(false); returnFocus = trigger
  stableMenu = trigger instanceof Element && trigger.classList.contains('more-button')
  node.replaceChildren()
  for (const item of items) {
    if (item.separator) { const separator = document.createElement('div'); separator.className = 'context-menu-separator'; separator.setAttribute('role', 'separator'); node.append(separator); continue }
    const button = document.createElement('button'); button.type = 'button'; button.className = 'file-menu-item'; button.setAttribute('role', 'menuitem'); button.textContent = item.label || ''; button.disabled = Boolean(item.disabled)
    if (item.danger) button.classList.add('danger')
    button.addEventListener('click', () => { close(true); void item.action?.() })
    node.append(button)
  }
  node.hidden = false; node.style.left = '0px'; node.style.top = '0px'
  const rect = node.getBoundingClientRect()
  node.style.left = `${Math.max(8, Math.min(x, innerWidth - rect.width - 8))}px`
  node.style.top = `${Math.max(8, Math.min(y, innerHeight - rect.height - 8))}px`
  node.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus()
}
export function register(selector: string, resolve: Provider['resolve']) {
  const provider = { selector, resolve }
  providers = [...providers.filter(item => item.selector !== selector), provider]
  return () => { providers = providers.filter(item => item !== provider) }
}
export function registerPage(resolve: () => MenuItem[]) { pageProvider = resolve; return () => { if (pageProvider === resolve) pageProvider = null } }
function install() {
  if (listenersInstalled || typeof document === 'undefined') return
  listenersInstalled = true
  document.addEventListener('pointerdown', event => {
    if (event.pointerType !== 'touch' || !event.isPrimary) return
    const target = event.target
    if (!(target instanceof Element) || target.closest('button, input, textarea, select, .text-content, #fileMenu')) return
    for (const provider of providers) {
      const row = target.closest(provider.selector)
      if (!row) continue
      cancelLongPress()
      longPressStart = { x: event.clientX, y: event.clientY, row, provider }
      longPressTimer = setTimeout(() => {
        if (!longPressStart) return
        const { row: currentRow, provider: currentProvider, x, y } = longPressStart
        longPressTimer = undefined; longPressStart = null
        suppressClicksUntil = Date.now() + 900
        currentRow.classList.add('long-pressing')
        setTimeout(() => currentRow.classList.remove('long-pressing'), 400)
        const items = currentProvider.resolve(new MouseEvent('contextmenu', { clientX: x, clientY: y }), currentRow)
        if (items?.length) open(items, x, y, currentRow)
      }, 520)
      return
    }
  }, { passive: true })
  document.addEventListener('pointermove', event => {
    if (!longPressStart || event.pointerType !== 'touch') return
    if (Math.hypot(event.clientX - longPressStart.x, event.clientY - longPressStart.y) > 12) cancelLongPress()
  }, { passive: true })
  document.addEventListener('pointerup', cancelLongPress, { passive: true })
  document.addEventListener('pointercancel', cancelLongPress, { passive: true })
  document.addEventListener('contextmenu', event => {
    if (Date.now() < suppressClicksUntil) { event.preventDefault(); return }
    const target = event.target
    if (!(target instanceof Element) || getSelection()?.toString()) return
    for (const provider of providers) {
      const row = target.closest(provider.selector)
      if (!row) continue
      const items = provider.resolve(event, row)
      if (items?.length) {
        event.preventDefault()
        const rect = row.getBoundingClientRect()
        const x = event.clientX || rect.left + 8
        const y = event.clientY || rect.bottom - 4
        open(items, x, y, row)
      }
      return
    }
    if (target.closest(ignored) || target.closest('#fileMenu') || !pageProvider) return
    const items = pageProvider()
    if (items.length) { event.preventDefault(); const rect = (target.closest('.explorer-main') as HTMLElement | null)?.getBoundingClientRect(); open(items, event.clientX || (rect ? rect.left + 12 : 8), event.clientY || (rect ? rect.top + 80 : 8), null) }
  })
  document.addEventListener('click', event => {
    const insideMenu = event.target instanceof Element && Boolean(event.target.closest('#fileMenu'))
    if (Date.now() < suppressClicksUntil && !insideMenu) { event.preventDefault(); event.stopPropagation(); return }
    if (event.target instanceof Element && !insideMenu) close(false)
  }, true)
  document.addEventListener('keydown', event => {
    const node = ensureMenu(); if (!node || node.hidden) return
    const items = [...node.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')], active = items.indexOf(document.activeElement as HTMLButtonElement)
    if (event.key === 'Escape') { event.preventDefault(); close(true) }
    else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); items[(active + (event.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length]?.focus() }
    else if (event.key === 'Home') { event.preventDefault(); items[0]?.focus() }
    else if (event.key === 'End') { event.preventDefault(); items.at(-1)?.focus() }
  })
  window.addEventListener('scroll', () => { cancelLongPress(); close(false) }, true); window.addEventListener('blur', () => { cancelLongPress(); close(false) }); window.addEventListener('lan-copy:data-updated', () => { if (!stableMenu) close(false) }); window.addEventListener('lan-copy:context-menu-close', () => close(false))
}
install()
