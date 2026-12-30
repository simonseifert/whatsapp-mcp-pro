import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router'
import { fetchCalls } from '../api'
import type { CallItem } from '../api-types'
import { Avatar } from '../components/Avatar'
import { Icon } from '../components/Icon'
import { dayKey, formatClock, formatListTime } from '../format'

const OUTCOMES: Record<string, string> = { missed: 'Missed', answered: 'Answered', rejected: 'Declined' }
/** "Missed" and the like are only true of a call to me; one of unknown direction may be one I placed. */
function label(call: CallItem): string {
  if (call.direction === 'outgoing') return 'Outgoing'
  if (call.direction === 'incoming') return OUTCOMES[call.outcome] ?? 'Incoming'
  return call.outcome === 'missed' ? 'Not answered' : 'Call'
}

type Line = { call: CallItem; count: number }

/** Calls in a row from the same person, on the same day and with the same outcome, are one line with a count. */
export function toLines(calls: CallItem[]): Line[] {
  const lines: Line[] = []
  for (const call of calls) {
    const last = lines.at(-1)
    const same =
      last &&
      last.call.chat_jid === call.chat_jid &&
      last.call.outcome === call.outcome &&
      last.call.direction === call.direction &&
      last.call.video === call.video &&
      dayKey(last.call.started_iso) === dayKey(call.started_iso)
    if (same) last.count += 1
    else lines.push({ call, count: 1 })
  }
  return lines
}

/** The call log. Reading only: calls are placed and answered on the phone. */
export function Calls() {
  const [calls, setCalls] = useState<CallItem[]>([])
  const [next, setNext] = useState<string | null>(null)
  const [status, setStatus] = useState<'loading' | 'done' | 'error'>('loading')
  const [loadingMore, setLoadingMore] = useState(false)
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    let current = true
    fetchCalls()
      .then((res) => {
        if (!current) return
        setCalls(res.calls)
        setNext(res.next)
        setStatus('done')
      })
      .catch(() => current && setStatus('error'))
    return () => {
      current = false
    }
  }, [attempt])

  const more = useCallback(async () => {
    if (!next || loadingMore) return
    setLoadingMore(true)
    try {
      const res = await fetchCalls(next)
      setCalls((prev) => [...prev, ...res.calls])
      setNext(res.next)
    } catch {
      setStatus('error')
    } finally {
      setLoadingMore(false)
    }
  }, [next, loadingMore])

  const today = dayKey(new Date().toISOString()) // today's rows already show the clock on the right
  return (
    <div className="pane-scroll">
      <header className="lhead">
        <h1 className="large-title">Calls</h1>
        <p className="hint">Answer and call from your phone. Calls you place there usually don't show here.</p>
      </header>
      {status === 'loading' && <p className="empty-state">Loading…</p>}
      {status === 'error' && (
        <div className="empty-state" role="alert">
          <p>Could not load your calls.</p>
          <button
            className="button-text"
            type="button"
            onClick={() => {
              setStatus('loading')
              setAttempt((n) => n + 1)
            }}
          >
            Try again
          </button>
        </div>
      )}
      {status === 'done' && calls.length === 0 && <p className="empty-state">No calls yet.</p>}
      <ul className="ls">
        {toLines(calls).map(({ call, count }) => (
          <li key={call.id}>
            <Link className="row" to={`/chat/${encodeURIComponent(call.chat_jid)}`}>
              <Avatar name={call.name} src={call.avatar_url} kind={call.kind} />
              <div className="body">
                <div className="top">
                  <span className="name" dir="auto">
                    {call.name}
                  </span>
                  <time className="time" dateTime={call.started_iso}>
                    {formatListTime(call.started_iso)}
                  </time>
                </div>
                <div className={call.direction === 'incoming' && call.outcome === 'missed' ? 'prev missed' : 'prev'}>
                  <Icon name={call.video ? 'video' : 'phone'} size={14} label={call.video ? 'Video call' : 'Voice call'} />
                  {label(call)}
                  {count > 1 && ` (${count})`}
                  {dayKey(call.started_iso) !== today && ` · ${formatClock(call.started_iso)}`}
                </div>
              </div>
            </Link>
          </li>
        ))}
      </ul>
      {next && status === 'done' && (
        <button className="button-text more-results" type="button" disabled={loadingMore} onClick={() => void more()}>
          {loadingMore ? 'Loading…' : 'Show more'}
        </button>
      )}
    </div>
  )
}
