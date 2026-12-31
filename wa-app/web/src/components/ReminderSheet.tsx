import { useEffect, useRef, useState } from 'react'
import { ApiError, createReminder, fetchReminders } from '../api'
import { formatDue } from '../format'
import { localInput, reminderChoices } from '../reminderTimes'
import { Icon } from './Icon'
import { useDialog } from './useDialog'

/** "Remind me": a few ready times or one of my own, for a chat or one of its messages. */
export function ReminderSheet({ jid, messageId, onClose }: { jid: string; messageId?: string; onClose: () => void }) {
  const [opened] = useState(() => new Date()) // the times on offer stay put while the sheet is open
  const [own, setOwn] = useState('')
  const [push, setPush] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const dialog = useRef<HTMLDivElement>(null)
  useDialog(dialog, onClose)

  useEffect(() => {
    let live = true
    fetchReminders()
      .then((res) => live && setPush(res.push))
      .catch(() => undefined) // only the hint depends on it
    return () => {
      live = false
    }
  }, [])

  async function save(at: Date) {
    setSaving(true)
    setError(null)
    try {
      await createReminder(jid, Math.floor(at.getTime() / 1000), messageId)
      onClose()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Couldn't save the reminder")
      setSaving(false)
    }
  }

  const ownTime = own ? new Date(own) : null
  return (
    <div className="menu-wrap sheet-wrap">
      <button className="menu-backdrop" type="button" aria-label="Close" onClick={onClose} tabIndex={-1} />
      <div className="sheet" role="dialog" aria-modal="true" aria-label="Remind me" ref={dialog}>
        <header className="sheet-head">
          <h2>Remind me</h2>
          <button className="iconbtn" type="button" aria-label="Close" onClick={onClose}>
            <Icon name="close" size={20} />
          </button>
        </header>
        {!push && <p className="sheet-warning">Notifications are off on all your devices. The reminder will only show above your chats.</p>}
        <div className="remind-choices">
          {reminderChoices(opened).map((choice) => (
            <button key={choice.label} className="remind-choice" type="button" disabled={saving} onClick={() => void save(choice.at)}>
              <span>{choice.label}</span>
              <span className="when">{formatDue(choice.at.getTime() / 1000, opened)}</span>
            </button>
          ))}
        </div>
        <form
          className="remind-own"
          onSubmit={(e) => {
            e.preventDefault()
            if (ownTime) void save(ownTime)
          }}
        >
          <label className="sheet-field">
            <span>Another time</span>
            <input type="datetime-local" value={own} min={localInput(opened)} onChange={(e) => setOwn(e.target.value)} />
          </label>
          <button className="sheet-save" type="submit" disabled={saving || !ownTime}>
            Set reminder
          </button>
        </form>
        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
      </div>
    </div>
  )
}
