import type { Directive } from 'vue'

/**
 * 弹出窗口鼠标拖拽：弹窗根元素加 `v-drag-window` 后即可用鼠标按住移动。
 * - `handle`：只在指定把手（通常是标题栏）内按下才拖动；不传则整个弹窗空白处都可以拖；
 * - `preserveSize`：拖拽时固定当前宽高（用于 right/bottom 定位的侧栏面板）；
 * - 弹窗内的按钮、输入框、下拉框、链接等交互元素不会触发拖拽，不影响正常操作；
 * - 拖拽后弹窗改为 fixed 定位并限制在视口内，至少保留一部分可见，方便找回。
 */
export interface DragWindowOptions {
  handle?: string
  preserveSize?: boolean
}

/* 交互元素选择器：指针落在这些元素上时不启动拖拽 */
const INTERACTIVE = 'button,input,textarea,select,option,a,label,[contenteditable="true"],[data-drag-ignore]'

function attachDrag(el: HTMLElement, options: DragWindowOptions): () => void {
  const handle = options.handle ? el.querySelector<HTMLElement>(options.handle) : el
  if (!handle) return () => {}
  handle.style.cursor = 'move'
  handle.style.userSelect = 'none'
  let origin: { pointerX: number; pointerY: number; left: number; top: number } | null = null

  function onPointerDown(event: PointerEvent) {
    if (event.button !== 0) return
    const target = event.target as Element | null
    if (!target || target.closest(INTERACTIVE)) return
    const rect = el.getBoundingClientRect()
    el.style.position = 'fixed'
    el.style.margin = '0'
    el.style.left = `${rect.left}px`
    el.style.top = `${rect.top}px`
    el.style.right = 'auto'
    el.style.bottom = 'auto'
    if (options.preserveSize) {
      el.style.width = `${rect.width}px`
      el.style.height = `${rect.height}px`
    }
    origin = { pointerX: event.clientX, pointerY: event.clientY, left: rect.left, top: rect.top }
    document.addEventListener('pointermove', onPointerMove)
    document.addEventListener('pointerup', stop)
    document.addEventListener('pointercancel', stop)
    event.preventDefault()
  }

  function onPointerMove(event: PointerEvent) {
    if (!origin) return
    const rect = el.getBoundingClientRect()
    const vw = window.innerWidth
    const vh = window.innerHeight
    /* 横向至少保留 120px、纵向至少保留标题栏（40px）在视口内 */
    const keepX = Math.min(120, rect.width)
    const keepY = Math.min(40, rect.height)
    const left = Math.min(Math.max(origin.left + event.clientX - origin.pointerX, keepX - rect.width), vw - keepX)
    const top = Math.min(Math.max(origin.top + event.clientY - origin.pointerY, 0), Math.max(0, vh - keepY))
    el.style.left = `${left}px`
    el.style.top = `${top}px`
  }

  function stop() {
    origin = null
    document.removeEventListener('pointermove', onPointerMove)
    document.removeEventListener('pointerup', stop)
    document.removeEventListener('pointercancel', stop)
  }

  handle.addEventListener('pointerdown', onPointerDown)
  return () => {
    handle.removeEventListener('pointerdown', onPointerDown)
    stop()
  }
}

const cleanups = new WeakMap<HTMLElement, () => void>()

export const dragWindow: Directive<HTMLElement, DragWindowOptions | undefined> = {
  mounted(el, binding) {
    cleanups.set(el, attachDrag(el, binding.value || {}))
  },
  unmounted(el) {
    cleanups.get(el)?.()
    cleanups.delete(el)
  },
}
