<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, onUpdated, ref, useId, watch } from 'vue'

const props = defineProps<{ label: string; disabled?: boolean; align?: 'start' | 'end' }>()
const id = `drive-menu-${useId().replace(/[^\w-]/g, '')}`
const trigger = ref<HTMLButtonElement | null>(null)
const popup = ref<HTMLElement | null>(null)
const group = ref<HTMLElement | null>(null)
const open = ref(false)
const hasPopover = 'popover' in HTMLElement.prototype
const hasCommands = hasPopover && 'commandForElement' in HTMLButtonElement.prototype
const hasFocusgroup = 'focusGroup' in HTMLElement.prototype
const hasAnchor = typeof CSS !== 'undefined' && CSS.supports('position-area: block-end')
const needsNamedAnchor = hasAnchor && (!hasCommands || typeof ToggleEvent === 'undefined' || !('source' in ToggleEvent.prototype))
const anchor = `--${id}`
let enterOnOpen = false
// 原生 toggle 事件会合并并异步投递，交互判断直接读取当前弹层状态。
const isOpen = () => hasPopover ? !!popup.value?.matches(':popover-open') : open.value

const items = () => Array.from(group.value?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? [])
const focusItem = (item?: HTMLButtonElement) => {
  if (!item) return
  if (!hasFocusgroup) for (const button of items()) button.tabIndex = button === item ? 0 : -1
  item.focus({ preventScroll: true })
}
const syncFallbackItems = () => {
  if (hasFocusgroup) return
  for (const button of items()) {
    button.setAttribute('role', 'menuitem')
    button.tabIndex = button === document.activeElement ? 0 : -1
  }
}
const positionFallback = () => {
  if (hasAnchor || !trigger.value || !popup.value) return
  const bounds = trigger.value.getBoundingClientRect()
  const menu = popup.value.getBoundingClientRect()
  const left = props.align === 'end' ? bounds.right - menu.width : bounds.left
  const top = bounds.bottom + 6 + menu.height > innerHeight ? bounds.top - menu.height - 6 : bounds.bottom + 6
  popup.value.style.left = `${Math.max(8, Math.min(left, innerWidth - menu.width - 8))}px`
  popup.value.style.top = `${Math.max(8, Math.min(top, innerHeight - menu.height - 8))}px`
}
const afterOpen = () => {
  if (!isOpen()) { enterOnOpen = false; return }
  // 没有原生 focusgroup 的 WebView 保留同样的菜单语义和一个 Tab 停靠点。
  syncFallbackItems()
  positionFallback()
  if (enterOnOpen) focusItem(items()[0])
  enterOnOpen = false
}
const close = (restoreFocus = false) => {
  if (!isOpen()) return
  if (restoreFocus) trigger.value?.focus({ preventScroll: true })
  if (hasPopover) popup.value?.hidePopover()
  else open.value = false
}
const toggle = (event: MouseEvent) => {
  enterOnOpen = event.detail === 0
  if (hasCommands) return
  if (isOpen()) { close(); return }
  if (hasPopover) popup.value?.showPopover()
  else { open.value = true; void nextTick(afterOpen) }
}
const onToggle = (event: Event) => {
  open.value = hasPopover ? !!popup.value?.matches(':popover-open') : (event as ToggleEvent).newState === 'open'
  if (open.value) afterOpen()
}
const triggerKey = (event: KeyboardEvent) => {
  if (event.key === 'Tab' && isOpen()) { close(); return }
  if (event.key !== 'ArrowDown' || props.disabled) return
  event.preventDefault(); event.stopPropagation()
  if (isOpen()) focusItem(items()[0])
  else trigger.value?.click()
}
const menuKey = (event: KeyboardEvent) => {
  if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(true); return }
  if (event.key === 'Tab') {
    // 退出整个菜单，不能把焦点留在已经关闭的弹层里。
    const controls = Array.from(document.querySelectorAll<HTMLElement>('button:not(:disabled), a[href], input, select, textarea, [tabindex="0"]'))
      .filter(element => !popup.value?.contains(element) && !element.closest('[inert]') && element.getClientRects().length)
    const next = event.shiftKey ? trigger.value : controls[controls.indexOf(trigger.value!) + 1]
    event.preventDefault(); event.stopPropagation(); close()
    ;(next ?? trigger.value)?.focus({ preventScroll: true })
    return
  }
  if (!['Home', 'End', 'ArrowDown', 'ArrowUp'].includes(event.key)) return
  if (hasFocusgroup && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) { event.stopPropagation(); return }
  event.preventDefault(); event.stopPropagation()
  const buttons = items(), index = buttons.indexOf(document.activeElement as HTMLButtonElement)
  const next = event.key === 'Home' ? 0 : event.key === 'End' ? buttons.length - 1 : (index + (event.key === 'ArrowUp' ? -1 : 1) + buttons.length) % buttons.length
  focusItem(buttons[next])
}
const activate = (event: MouseEvent) => {
  const item = (event.target as HTMLElement).closest<HTMLButtonElement>('button')
  if (item && !item.disabled) close(true)
}
const outsideFocus = (event: FocusEvent) => {
  if (isOpen() && !popup.value?.contains(event.target as Node) && event.target !== trigger.value) close()
}
const dismissOnMove = () => close()
watch(() => props.disabled, disabled => { if (disabled) close(true) })
onUpdated(() => {
  // 异步读回的本地入口可能在菜单打开后出现，补齐语义但不移动已有焦点。
  if (!isOpen()) return
  syncFallbackItems()
  positionFallback()
})
onMounted(() => {
  document.addEventListener('focusin', outsideFocus)
  window.addEventListener('resize', dismissOnMove)
  window.addEventListener('scroll', dismissOnMove, true)
})
onBeforeUnmount(() => {
  close()
  document.removeEventListener('focusin', outsideFocus)
  window.removeEventListener('resize', dismissOnMove)
  window.removeEventListener('scroll', dismissOnMove, true)
})
</script>

<template>
  <div class="drive-menu">
    <button :id="id + '-trigger'" ref="trigger" class="drive-menu-trigger" type="button" :aria-label="label" aria-haspopup="menu"
      :aria-expanded="open" :disabled="disabled" :commandfor="hasCommands ? id : undefined" :command="hasCommands ? 'toggle-popover' : undefined"
      :style="needsNamedAnchor ? { anchorName: anchor } : undefined" @click="toggle" @keydown="triggerKey"><slot name="trigger" /></button>
    <div :id="id" ref="popup" class="drive-menu-popup" :class="{ 'align-end': align === 'end' }" :popover="hasPopover ? 'auto' : undefined"
      :hidden="!hasPopover && !open" :style="needsNamedAnchor ? { positionAnchor: anchor } : undefined" @toggle="onToggle">
      <div ref="group" class="drive-menu-items" focusgroup="menu nomemory" :role="hasFocusgroup ? undefined : 'menu'" :aria-labelledby="id + '-trigger'"
        @keydown="menuKey" @click.capture="activate" @pointermove="focusItem(($event.target as HTMLElement).closest<HTMLButtonElement>('button') ?? undefined)"><slot /></div>
    </div>
  </div>
</template>
