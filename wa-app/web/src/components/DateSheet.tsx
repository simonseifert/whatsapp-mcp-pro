import { useEffect, useRef, useState } from 'react'
import { ApiError, findDate } from '../api'
import type { DateTarget } from '../api-types'
import { formatDayLabel } from '../format'
import { localInput } from '../reminderTimes'
import { Icon } from './Icon'
import { useDialog } from './useDialog'

const dayOf = (d: Date) => localInput(d).slice(0, 10)

/** "Go to date": pick a day and land on its first message, or on the next one after it when that day has none. */
export function DateSheet({ jid, onJump, onClose }: { jid: string; onJump: (messageId: string) => void; onClose: () => void }) {
  const [today] = useState(() => dayOf(new Date()))
  const [day, setDay] = useState('')
  const [first, setFirst] = useState<DateTarget | null>(null)
  const [looking, setLooking] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const dialog = useRef<HTMLDivElement>(null)
  useDialog(dialog, onClose)

  useEffect(() => {
    let live = true
    findDate(jid)
      .then((found) => live && setFirst(found))
      .catch(() => undefined) // only the shortcut and the earliest day depend on it
    return () => {
      live = false
    }
  }, [jid])

  async function go() {
    setLooking(true)
    setError(null)
    try {
      onJump((await findDate(jid, new Date(`${day}T00:00`))).id) // the start of that day where the reader is
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Couldn't look up that day")
      setLooking(false)
    }
  }

  return (
    <div className="menu-wrap sheet-wrap">
      <button className="menu-backdrop" type="button" aria-label="Close" onClick={onClose} tabIndex={-1} />
      <div className="sheet" role="dialog" aria-modal="true" aria-label="Go to date" ref={dialog}>
        <header className="sheet-head">
          <h2>Go to date</h2>
          <button className="iconbtn" type="button" aria-label="Close" onClick={onClose}>
            <Icon name="close" size={20} />
          </button>
        </header>
        <form
          className="remind-own"
          onSubmit={(e) => {
            e.preventDefault()
            if (day) void go()
          }}
        >
          <label className="sheet-field">
            <span>Day</span>
            <input
              type="date"
              value={day}
              min={first ? dayOf(new Date(first.timestamp_iso)) : undefined}
              max={today}
              onChange={(e) => setDay(e.target.value)}
            />
          </label>
          <button className="sheet-save" type="submit" disabled={looking || !day}>
            Go
          </button>
        </form>
        {first && (
          <button className="remind-choice" type="button" onClick={() => onJump(first.id)}>
            <span>First message</span>
            <span className="when">{formatDayLabel(first.timestamp_iso)}</span>
          </button>
        )}
        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
      </div>
    </div>
  )
}
