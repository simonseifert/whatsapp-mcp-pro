import { useEffect, useState } from 'react'
import { apiFetch } from '../api'
import type { ChatSummary } from '../api-types'
import { ChatRow } from '../components/ChatRow'
import { keepSame } from '../keepSame'
import { subscribeLive } from '../live'

const LIVE_REFRESH_MS = 300

/** The channels I follow, newest post first. The chat list leaves them out, as WhatsApp's does. */
export function Channels({ openJid }: { openJid?: string }) {
  const [channels, setChannels] = useState<ChatSummary[] | null>(null)
  const [failed, setFailed] = useState(false)
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    let current = true
    apiFetch<{ channels: ChatSummary[] }>('/api/channels')
      .then((res) => {
        if (!current) return
        setFailed(false)
        setChannels((prev) => keepSame(prev ?? [], res.channels, (c) => c.jid))
      })
      .catch(() => current && setFailed(true))
    return () => {
      current = false
    }
  }, [attempt])

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | null = null
    const unsubscribe = subscribeLive((event) => {
      if (event.name !== 'chat' && event.name !== 'resync') return
      timer ??= setTimeout(() => {
        timer = null
        setAttempt((n) => n + 1)
      }, LIVE_REFRESH_MS)
    })
    return () => {
      unsubscribe()
      if (timer) clearTimeout(timer)
    }
  }, [])

  return (
    <div className="pane-scroll">
      <header className="lhead">
        <h1 className="large-title">Channels</h1>
      </header>
      {!channels && !failed && <p className="empty-state">Loading…</p>}
      {!channels && failed && (
        <div className="empty-state" role="alert">
          <p>Could not load your channels.</p>
          <button className="button-text" type="button" onClick={() => setAttempt((n) => n + 1)}>
            Try again
          </button>
        </div>
      )}
      {channels?.length === 0 && <p className="empty-state">You do not follow any channel.</p>}
      <ul className="ls">
        {channels?.map((chat) => (
          <ChatRow key={chat.jid} chat={chat} open={chat.jid === openJid} />
        ))}
      </ul>
    </div>
  )
}
