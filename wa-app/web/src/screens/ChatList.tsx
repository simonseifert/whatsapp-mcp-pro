import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { fetchChatFilters } from '../api'
import type { FilterChip } from '../api-types'
import { ChatRow } from '../components/ChatRow'
import { FilterChips, type Filter } from '../components/FilterChips'
import { Icon } from '../components/Icon'
import { dayKey, fold } from '../format'
import { MIN_QUERY } from '../snippet'
import { useChats } from '../useChats'
import { useReminders } from '../useReminders'

const SEARCH_DEBOUNCE_MS = 250

export function ChatList({ archived = false, openJid }: { archived?: boolean; openJid?: string }) {
  const [picked, setFilter] = useState<Filter>('all')
  const [chips, setChips] = useState<FilterChip[] | null>(null)
  const [text, setText] = useState('')
  const [query, setQuery] = useState('')
  // A list deleted since it was chosen is gone from the chips: show All instead.
  const filter = chips && !chips.some((c) => c.id === picked) ? 'all' : picked
  const { data, error, loadedQuery, retry, loadMore } = useChats(filter, archived, query)
  const { reminders } = useReminders()
  const sentinel = useRef<HTMLDivElement>(null)
  const navigate = useNavigate()
  const messageSearch = `/search?q=${encodeURIComponent(text.trim())}`
  const canSearchMessages = !archived && text.trim().length >= MIN_QUERY

  // The chips come from the server (built-ins, then custom lists in saved order); a failed load keeps the built-ins.
  useEffect(() => {
    let live = true
    fetchChatFilters()
      .then((loaded) => live && setChips(loaded))
      .catch(() => undefined)
    return () => {
      live = false
    }
  }, [])
  useEffect(() => {
    const id = window.setTimeout(() => setQuery(text.trim()), SEARCH_DEBOUNCE_MS)
    return () => window.clearTimeout(id)
  }, [text])

  // Instant client-side narrowing, only while the debounced server query for this text is still on its way.
  // Once the server has answered, its result stands (it also matches by number, which names do not show);
  // all-digit text is never filtered here for the same reason.
  const chats = useMemo(() => {
    const trimmed = text.trim()
    const all = data?.chats ?? []
    if (!trimmed || loadedQuery === trimmed || /^[+\d\s()-]+$/.test(trimmed)) return all
    const needle = fold(trimmed)
    return all.filter((c) => fold(c.name).includes(needle))
  }, [data, text, loadedQuery])

  // Older chats load when the end of the list nears the screen. Re-observing after each page also covers a page that
  // is still too short to fill the screen (the observer reports once on start).
  const loaded = data?.chats.length ?? 0
  const hasMore = data?.has_more ?? false
  useEffect(() => {
    const el = sentinel.current
    if (!el || !hasMore || typeof IntersectionObserver === 'undefined') return
    const observer = new IntersectionObserver((entries) => entries.some((e) => e.isIntersecting) && loadMore(), {
      rootMargin: '600px 0px',
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [hasMore, loaded, loadMore])

  const today = dayKey(new Date().toISOString())
  const showArchivedRow = !archived && filter === 'all' && text.trim() === '' && (data?.archived_count ?? 0) > 0

  const due = reminders?.filter((r) => r.due).length ?? 0
  // Reminders come due whatever the filter shows; the ones still ahead only sit above the plain list.
  const showReminders = !archived && text.trim() === '' && (due > 0 || (filter === 'all' && (reminders?.length ?? 0) > 0))

  return (
    <div className="pane-scroll">
      <header className="lhead">
        {archived && (
          <Link className="back" to="/">
            <Icon name="back" size={22} />
            <span>Chats</span>
          </Link>
        )}
        <h1 className="large-title">{archived ? 'Archived' : 'Chats'}</h1>
        <form
          role="search"
          className="search-form"
          onSubmit={(e) => {
            e.preventDefault()
            if (canSearchMessages) void navigate(messageSearch)
          }}
        >
          <label className="search">
            <Icon name="search" size={19} />
            <span className="sr">Search chats</span>
            <input
              type="search"
              placeholder="Search"
              value={text}
              onChange={(e) => setText(e.target.value)}
              autoComplete="off"
              enterKeyHint="search"
            />
          </label>
        </form>
      </header>
      {!archived && <FilterChips chips={chips} value={filter} onChange={setFilter} />}
      {error && !data && (
        <div className="empty-state" role="alert">
          <p>Could not load chats.</p>
          <button className="button-text" type="button" onClick={retry}>
            Try again
          </button>
        </div>
      )}
      {data && (
        <ul className="ls">
          {showReminders && (
            <li>
              <Link className="row arch" to="/reminders">
                <div className="av" aria-hidden="true">
                  <Icon name="bell" size={24} />
                </div>
                <div className="body">
                  <span>Reminders</span>
                  <span className="cnt">
                    {due > 0 ? <b className="remind-due">{due} due</b> : reminders?.length}
                    <Icon name="chevron" size={16} />
                  </span>
                </div>
              </Link>
            </li>
          )}
          {showArchivedRow && (
            <li>
              <Link className="row arch" to="/archived">
                <div className="av" aria-hidden="true">
                  <Icon name="archive" size={24} />
                </div>
                <div className="body">
                  <span>Archived</span>
                  <span className="cnt">
                    {data.archived_count}
                    <Icon name="chevron" size={16} />
                  </span>
                </div>
              </Link>
            </li>
          )}
          {canSearchMessages && (
            <li>
              <Link className="row arch" to={messageSearch}>
                <div className="av" aria-hidden="true">
                  <Icon name="search" size={24} />
                </div>
                <div className="body">
                  <span dir="auto">Search messages for “{text.trim()}”</span>
                  <span className="cnt">
                    <Icon name="chevron" size={16} />
                  </span>
                </div>
              </Link>
            </li>
          )}
          {chats.map((chat) => (
            <ChatRow key={chat.jid} chat={chat} today={today} open={chat.jid === openJid} />
          ))}
        </ul>
      )}
      {hasMore && <div ref={sentinel} className="more-sentinel" aria-hidden="true" />}
      {data && chats.length === 0 && (
        <p className="empty-state">{text.trim() ? 'No chats match your search.' : archived ? 'No archived chats.' : filter === 'waiting' ? 'Nobody is waiting for your reply.' : 'No chats here.'}</p>
      )}
    </div>
  )
}
