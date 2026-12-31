import { useState } from 'react'
import { Link } from 'react-router'
import { deleteReminder } from '../api'
import type { Reminder } from '../api-types'
import { Icon } from '../components/Icon'
import { formatDue } from '../format'
import { useReminders } from '../useReminders'

/** All reminders, due ones first. A row opens its chat, at the message when there is one; the button removes it. */
export function Reminders() {
  const { reminders, error, reload } = useReminders()
  const [failed, setFailed] = useState(false)

  async function remove(reminder: Reminder) {
    setFailed(false)
    try {
      await deleteReminder(reminder.id)
    } catch {
      setFailed(true)
    }
    reload()
  }

  return (
    <div className="pane-scroll">
      <header className="lhead">
        <Link className="back" to="/">
          <Icon name="back" size={22} />
          <span>Chats</span>
        </Link>
        <h1 className="large-title">Reminders</h1>
      </header>
      {!reminders && !error && <p className="empty-state">Loading…</p>}
      {!reminders && error && (
        <div className="empty-state" role="alert">
          <p>Could not load reminders.</p>
          <button className="button-text" type="button" onClick={reload}>
            Try again
          </button>
        </div>
      )}
      {failed && (
        <p className="row-error" role="alert">
          Couldn&apos;t remove the reminder.
        </p>
      )}
      {reminders?.length === 0 && (
        <p className="empty-state">No reminders. Open a chat&apos;s menu, or press and hold a message, and pick Remind me.</p>
      )}
      <ul className="ls">
        {reminders?.map((r) => (
          <li key={r.id} className="remind-row">
            <Link
              className="row shit"
              to={`/chat/${encodeURIComponent(r.chat_jid)}${r.message_id && r.about ? `?around=${encodeURIComponent(r.message_id)}` : ''}`}
            >
              <div className="body">
                <div className="top">
                  <span className="name" dir="auto">
                    {r.chat_name}
                  </span>
                  <time className="time" dateTime={new Date(r.due_at * 1000).toISOString()}>
                    {r.due ? <b>Due</b> : null} {formatDue(r.due_at)}
                  </time>
                </div>
                <div className="prev">
                  <span dir="auto">{r.about ?? (r.message_id ? 'This message is no longer there' : 'Come back to this chat')}</span>
                </div>
              </div>
            </Link>
            <button className="iconbtn" type="button" aria-label={`Remove reminder for ${r.chat_name}`} onClick={() => void remove(r)}>
              <Icon name={r.due ? 'check' : 'close'} size={20} />
            </button>
          </li>
        ))}
      </ul>
    </div>
  )
}
