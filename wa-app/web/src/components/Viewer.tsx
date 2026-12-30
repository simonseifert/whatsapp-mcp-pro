import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Icon } from './Icon'

const SWIPE_PX = 50

/** Full-screen photos: one, or an album to go through with the arrows, the arrow keys or a swipe. */
export function Viewer({
  photos,
  start = 0,
  onClose,
  onMenu,
}: {
  /** What each photo shows: its address, or something else in its place when the file is missing. */
  photos: { key: string; src: string; instead?: ReactNode }[]
  start?: number
  onClose: () => void
  /** Opens the message menu of the photo on screen. */
  onMenu?: (index: number) => void
}) {
  const [index, setIndex] = useState(start)
  const close = useRef<HTMLButtonElement>(null)
  const down = useRef<number | null>(null)
  const swiped = useRef(false) // the click that ends a swipe must not close the viewer
  const last = photos.length - 1
  const at = Math.min(index, last)
  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null
    close.current?.focus()
    return () => opener?.focus({ preventScroll: true })
  }, [])
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
      if (e.key === 'ArrowLeft') setIndex(Math.max(0, at - 1))
      if (e.key === 'ArrowRight') setIndex(Math.min(last, at + 1))
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose, at, last])
  const photo = photos[at]
  return (
    <div
      className="viewer"
      role="dialog"
      aria-modal="true"
      aria-label={last > 0 ? `Photo ${at + 1} of ${photos.length}` : 'Photo'}
      onClick={() => {
        if (!swiped.current) onClose()
        swiped.current = false
      }}
      // The viewer sits inside a message: its gestures (swipe to reply, long press) must not see these touches.
      onPointerDown={(e) => {
        e.stopPropagation()
        swiped.current = false
        down.current = e.isPrimary ? e.clientX : null
      }}
      onPointerUp={(e) => {
        e.stopPropagation()
        const dx = down.current === null ? 0 : e.clientX - down.current
        down.current = null
        if (last === 0 || Math.abs(dx) < SWIPE_PX) return
        swiped.current = true
        setIndex(dx > 0 ? Math.max(0, at - 1) : Math.min(last, at + 1))
      }}
      onPointerMove={(e) => e.stopPropagation()}
      onContextMenu={(e) => e.stopPropagation()}
    >
      {photo.instead ? (
        <div onClick={(e) => e.stopPropagation()}>{photo.instead}</div>
      ) : (
        <img key={photo.key} src={photo.src} alt="" draggable={false} onClick={(e) => !swiped.current && e.stopPropagation()} />
      )}
      <button type="button" className="viewer-btn viewer-close" ref={close} onClick={onClose} aria-label="Close photo">
        <Icon name="close" size={24} />
      </button>
      {onMenu && (
        <button
          type="button"
          className="viewer-btn viewer-menu"
          aria-label="Message options"
          onClick={(e) => {
            e.stopPropagation()
            onMenu(at)
          }}
        >
          <Icon name="more" size={22} />
        </button>
      )}
      {last > 0 && (
        <>
          <span className="viewer-count" aria-hidden="true">
            {at + 1} / {photos.length}
          </span>
          {at > 0 && (
            <button
              type="button"
              className="viewer-btn viewer-prev"
              aria-label="Previous photo"
              onClick={(e) => {
                e.stopPropagation()
                setIndex(at - 1)
              }}
            >
              <Icon name="back" size={24} />
            </button>
          )}
          {at < last && (
            <button
              type="button"
              className="viewer-btn viewer-next"
              aria-label="Next photo"
              onClick={(e) => {
                e.stopPropagation()
                setIndex(at + 1)
              }}
            >
              <Icon name="chevron" size={24} />
            </button>
          )}
        </>
      )}
    </div>
  )
}
