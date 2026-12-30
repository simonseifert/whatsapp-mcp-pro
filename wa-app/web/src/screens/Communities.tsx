import { useEffect, useState } from 'react'
import { apiFetch } from '../api'
import type { Community } from '../api-types'
import { Avatar } from '../components/Avatar'
import { ChatRow } from '../components/ChatRow'
import { keepSame } from '../keepSame'
import { subscribeLive } from '../live'

const LIVE_REFRESH_MS = 300

/** My communities, each with the groups I am in: announcements first, then the newest. */
export function Communities({ openJid }: { openJid?: string }) {
  const [communities, setCommunities] = useState<Community[] | null>(null)
  const [failed, setFailed] = useState(false)
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    let current = true
    apiFetch<{ communities: Community[] }>('/api/communities')
      .then((res) => {
        if (!current) return
        setFailed(false)
        setCommunities((prev) => keepSame(prev ?? [], res.communities, (c) => c.jid))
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
        <h1 className="large-title">Communities</h1>
      </header>
      {!communities && !failed && <p className="empty-state">Loading…</p>}
      {!communities && failed && (
        <div className="empty-state" role="alert">
          <p>Could not load your communities.</p>
          <button className="button-text" type="button" onClick={() => setAttempt((n) => n + 1)}>
            Try again
          </button>
        </div>
      )}
      {communities?.length === 0 && <p className="empty-state">You are not in any community.</p>}
      {communities?.map((community) => (
        <section key={community.jid} aria-labelledby={`community-${community.jid}`}>
          <div className="community">
            <Avatar name={community.name} src={community.avatar_url} kind="community" />
            <h2 id={`community-${community.jid}`} dir="auto">
              {community.name}
            </h2>
          </div>
          <ul className="ls">
            {community.chats.map((chat) => (
              <ChatRow key={chat.jid} chat={chat} open={chat.jid === openJid} />
            ))}
            {community.quiet.map((group) => (
              <li key={group.jid}>
                <div className="row quiet">
                  <Avatar name={group.name} src={`/api/avatar/${group.jid}`} kind={group.kind} />
                  <div className="body">
                    <span className="name" dir="auto">
                      {group.name}
                    </span>
                    <div className="prev">No messages yet</div>
                  </div>
                </div>
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  )
}
