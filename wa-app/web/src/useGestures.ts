import { useRef, useState, type MouseEvent, type PointerEvent } from 'react'

const LONG_PRESS_MS = 450
const SWIPE_PX = 56
const SLOP_PX = 8

/** Swipe right to reply, long press to open the menu: touch only, so mouse selection and scrolling are untouched. */
export function useGestures(onReply?: () => void, onMenu?: () => void) {
  const [offset, setOffset] = useState(0)
  const start = useRef<{ x: number; y: number } | null>(null)
  const timer = useRef<number | undefined>(undefined)
  const reset = () => {
    window.clearTimeout(timer.current)
    start.current = null
    setOffset(0)
  }
  const handlers = {
    onPointerDown(e: PointerEvent) {
      if (e.pointerType === 'mouse') return
      start.current = { x: e.clientX, y: e.clientY }
      if (onMenu)
        timer.current = window.setTimeout(() => {
          start.current = null
          onMenu()
        }, LONG_PRESS_MS)
    },
    onPointerMove(e: PointerEvent) {
      const s = start.current
      if (!s) return
      const dx = e.clientX - s.x
      const dy = e.clientY - s.y
      if (Math.abs(dx) > SLOP_PX || Math.abs(dy) > SLOP_PX) window.clearTimeout(timer.current)
      if (onReply && dx > 0 && dx > Math.abs(dy)) setOffset(Math.min(dx, 72) * 0.7)
    },
    onPointerUp(e: PointerEvent) {
      const s = start.current
      const swiped = s && onReply && e.clientX - s.x >= SWIPE_PX && Math.abs(e.clientY - s.y) < SWIPE_PX / 2
      reset()
      if (swiped) onReply()
    },
    onPointerCancel: reset,
    onContextMenu(e: MouseEvent) {
      if (!onMenu) return
      e.preventDefault()
      onMenu()
    },
  }
  return { handlers, offset }
}
