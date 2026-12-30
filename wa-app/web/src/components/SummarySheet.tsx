import { useEffect, useRef, useState } from 'react'
import { summarizeChat } from '../api'
import type { ChatSummaryResponse } from '../api-types'
import { formatClock, formatListTime } from '../format'
import { Icon } from './Icon'
import { useDialog } from './useDialog'

const MIN = 2
const MAX = 200 // the server's limit

/** "10:05" today, else "yesterday 10:05", "Monday 10:05" or "28.12. 10:05". */
function since(iso: string): string {
  const [day, clock] = [formatListTime(iso), formatClock(iso)]
  return day === clock ? clock : `${day === 'Yesterday' ? 'yesterday' : day} ${clock}`
}

/** "Catch me up": pick how far back, then read the points. Nothing goes to the AI before a choice is tapped. */
export function SummarySheet({
  jid,
  unread,
  onClose,
  onJump,
}: {
  jid: string
  /** Messages that were unread when the chat was opened. */
  unread: number
  onClose: () => void
  onJump: (messageId: string) => void
}) {
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<ChatSummaryResponse | null>(null)
  const [error, setError] = useState<string | null>(null)
  const dialog = useRef<HTMLDivElement>(null)
  const open = useRef(true)
  useDialog(dialog, onClose)
  useEffect(() => {
    open.current = true
    return () => {
      open.current = false
    }
  }, [])

  async function run(count: number) {
    setBusy(true)
    setError(null)
    try {
      const next = await summarizeChat(jid, count)
      if (open.current) setResult(next)
    } catch (err) {
      if (open.current) setError(err instanceof Error && err.message ? err.message : "Couldn't sum up this chat")
    } finally {
      if (open.current) setBusy(false)
    }
  }

  const fresh = Math.min(unread, MAX)
  const choices = [
    ...(fresh >= MIN ? [{ label: unread > MAX ? `Newest ${MAX} of ${unread} unread` : `${fresh} unread`, count: fresh }] : []),
    { label: 'Last 50 messages', count: 50 },
    { label: `Last ${MAX} messages`, count: MAX },
  ]
  return (
    <div className="menu-wrap sheet-wrap">
      <button className="menu-backdrop" type="button" aria-label="Close" onClick={onClose} tabIndex={-1} />
      <div className="sheet" role="dialog" aria-modal="true" aria-label="Catch me up" aria-busy={busy} ref={dialog}>
        <header className="sheet-head">
          <h2>Catch me up</h2>
          <button className="iconbtn" type="button" aria-label="Close" onClick={onClose}>
            <Icon name="close" size={20} />
          </button>
        </header>
        {result ? (
          <>
            <ul className="summary">
              {result.points.map((point, i) => {
                const id = point.message_id
                const content = (
                  <>
                    {point.for_me && <b>Waiting for you</b>}
                    <span dir="auto">{point.text}</span>
                  </>
                )
                return (
                  <li key={i}>
                    {id ? (
                      <button className="summary-point" type="button" onClick={() => onJump(id)}>
                        {content}
                      </button>
                    ) : (
                      <div className="summary-point">{content}</div>
                    )}
                  </li>
                )
              })}
            </ul>
            <p className="settings-about">
              {result.messages} messages since {since(result.since_iso)}. AI can get
              things wrong: tap a point to see the message.
            </p>
          </>
        ) : (
          <>
            <div className="summary-choices">
              {choices.map((choice) => (
                <button key={choice.label} className="sheet-save" type="button" disabled={busy} onClick={() => void run(choice.count)}>
                  {choice.label}
                </button>
              ))}
            </div>
            <p className="settings-about" role="status">
              {busy ? 'Reading…' : 'This chat’s AI reads these messages. Nothing is sent to the chat.'}
            </p>
          </>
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
