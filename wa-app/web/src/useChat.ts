import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError, apiFetch } from './api'
import type { ChatDetail, LiveEvent, MessageView, MessagesResponse, NewerResponse } from './api-types'
import { subscribeLive } from './live'
import { KEEP_LOADED, MAX_LOADED, mergePage, placeMessage } from './liveMessages'

type State = {
  detail: ChatDetail | null
  messages: MessageView[]
  hasMore: boolean
  /** Opened on a window around one message: newer messages exist that are not loaded (live arrivals are not added). */
  hasNewer: boolean
  status: 'loading' | 'ready' | 'missing' | 'error'
  loadingOlder: boolean
}

/** Most live events held during the first load; beyond it the chat refetches once instead. */
const MAX_BUFFERED = 200

/** Called when a message joined the chat over the live stream. `newest`: it is now the last message. */
export type OnArrival = (message: MessageView, newest: boolean) => void

/** The chat header data plus the newest page of messages, and a way to page further back. Live events keep it current. */
export function useChat(jid: string, onArrival?: OnArrival, around?: string | null) {
  const [state, setStateRaw] = useState<State>({
    detail: null,
    messages: [],
    hasMore: false,
    hasNewer: false,
    status: 'loading',
    loadingOlder: false,
  })
  // The latest state, readable from event handlers (a state updater must not have side effects).
  const latest = useRef(state)
  const setState = useCallback((update: State | ((s: State) => State)) => {
    latest.current = typeof update === 'function' ? update(latest.current) : update
    setStateRaw(latest.current)
  }, [])
  const [attempt, setAttempt] = useState(0)
  const busy = useRef(false)
  const missed = useRef(false) // a live message was left out because the window did not reach the newest ones
  // Live events that arrive while the first load is still running: applied when it finishes, not dropped.
  const buffered = useRef<LiveEvent[]>([])
  const handler = useRef<(event: LiveEvent) => void>(() => {})
  const arrival = useRef(onArrival)
  useEffect(() => {
    arrival.current = onArrival
  })
  const path = `/api/chats/${encodeURIComponent(jid)}`
  const target = useRef('')
  useEffect(() => {
    target.current = `${path} ${around ?? ''}`
  })

  useEffect(() => {
    let current = true
    buffered.current = []
    const messagesPath = around ? `${path}/messages?around=${encodeURIComponent(around)}` : `${path}/messages`
    Promise.all([apiFetch<ChatDetail>(path), apiFetch<MessagesResponse>(messagesPath)])
      .then(([detail, page]) => {
        if (!current) return
        setState({
          detail,
          messages: page.messages,
          hasMore: page.has_more,
          hasNewer: page.has_newer ?? false,
          status: 'ready',
          loadingOlder: false,
        })
        const waiting = buffered.current
        buffered.current = []
        for (const event of waiting) handler.current(event) // a duplicate of a loaded message only replaces it
      })
      .catch((err: unknown) => {
        if (current) setState((s) => ({ ...s, status: err instanceof ApiError && err.status === 404 ? 'missing' : 'error' }))
      })
    return () => {
      current = false
    }
  }, [path, attempt, around, setState])

  // Live events. The event's chat_jid is the one the chat list uses; the route may name another form of it.
  useEffect(() => {
    let alive = true
    const mine = (chatJid: string) => chatJid === jid || chatJid === latest.current.detail?.chat.jid

    /** Fetches one message again (an edit, a delete or a reaction changed it) and swaps it in. */
    async function refreshMessage(id: string) {
      try {
        const { message } = await apiFetch<{ message: MessageView }>(`${path}/messages/${encodeURIComponent(id)}`)
        if (!alive) return
        setState((s) => ({ ...s, messages: placeMessage(s.messages, message, s.hasMore).messages }))
      } catch {
        // A message that cannot be fetched keeps what it showed; the next event or reconnect refetches.
      }
    }

    /** After the stream was out of reach: refetch the newest page and merge it in, keeping what is loaded. */
    async function resync() {
      try {
        const [detail, page] = await Promise.all([
          apiFetch<ChatDetail>(path),
          apiFetch<MessagesResponse>(`${path}/messages`),
        ])
        if (!alive) return
        // A window around an old message has no newest page to merge into: only the header is refreshed.
        setState((s) => ({
          ...s,
          detail,
          messages: s.hasNewer ? s.messages : mergePage(s.messages, page.messages),
          status: 'ready',
        }))
      } catch {
        // Offline still: the next visibility change or reconnect tries again.
      }
    }

    function onEvent(event: LiveEvent) {
      if (latest.current.status === 'loading') {
        if (buffered.current.length < MAX_BUFFERED) buffered.current.push(event)
        else buffered.current = [{ name: 'resync', data: {} }] // too many to replay: refetch once instead
        return
      }
      if (latest.current.status !== 'ready') return
      if (event.name === 'message' && mine(event.data.chat_jid)) {
        if (latest.current.hasNewer) {
          missed.current = true // the window does not reach the newest messages: it would grow a gap
          return
        }
        const placed = placeMessage(latest.current.messages, event.data.message, latest.current.hasMore)
        setState((s) => ({ ...s, messages: placed.messages }))
        if (placed.added) arrival.current?.(event.data.message, placed.newest)
      } else if (event.name === 'message_changed' && mine(event.data.chat_jid)) {
        void refreshMessage(event.data.id)
      } else if (event.name === 'reaction' && mine(event.data.chat_jid)) {
        void refreshMessage(event.data.message_id)
      } else if (event.name === 'chat' && mine(event.data.chat.jid)) {
        const chat = event.data.chat
        setState((s) => (s.detail ? { ...s, detail: { ...s.detail, chat } } : s))
      } else if (event.name === 'resync') {
        void resync()
      }
    }
    handler.current = onEvent
    const unsubscribe = subscribeLive(onEvent)
    return () => {
      alive = false
      unsubscribe()
    }
  }, [jid, path, setState])

  const oldest = state.messages[0]?.timestamp_iso
  /** Loads the page before the oldest message; true only when a page arrived (false: not started, or it failed). */
  const loadOlder = useCallback(async (): Promise<boolean> => {
    if (busy.current || !state.hasMore || !oldest) return false
    busy.current = true
    const opened = target.current
    setState((s) => ({ ...s, loadingOlder: true }))
    try {
      const page = await apiFetch<MessagesResponse>(`${path}/messages?before=${encodeURIComponent(oldest)}`)
      if (opened !== target.current) {
        setState((s) => ({ ...s, loadingOlder: false })) // the chat jumped elsewhere meanwhile
        return false
      }
      setState((s) => {
        const known = new Set(s.messages.map((m) => `${m.chat_jid}/${m.id}`))
        const older = page.messages.filter((m) => !known.has(`${m.chat_jid}/${m.id}`))
        return { ...s, messages: [...older, ...s.messages], hasMore: page.has_more, loadingOlder: false }
      })
      return true
    } catch {
      setState((s) => ({ ...s, loadingOlder: false }))
      return false
    } finally {
      busy.current = false
    }
  }, [path, oldest, state.hasMore, setState])

  const newest = state.messages.at(-1)?.timestamp_iso
  /** In a window around an older message: loads the page after it. Once nothing newer is left, live messages join again. */
  const loadNewer = useCallback(async (): Promise<void> => {
    if (busy.current || !state.hasNewer || !newest) return
    busy.current = true
    missed.current = false
    const opened = target.current
    try {
      const page = await apiFetch<NewerResponse>(`${path}/messages?after=${encodeURIComponent(newest)}`)
      if (opened !== target.current) return // the chat jumped elsewhere meanwhile: this page does not join on
      setState((s) => {
        const known = new Set(s.messages.map((m) => `${m.chat_jid}/${m.id}`))
        const newer = page.messages.filter((m) => !known.has(`${m.chat_jid}/${m.id}`))
        // One that arrived during the request may not be in the page: then there is still something newer to load.
        // In the server's order: a page brings every message of its first instant, also those before the window.
        const messages = [...s.messages, ...newer].sort(
          (a, b) => Date.parse(a.timestamp_iso) - Date.parse(b.timestamp_iso) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0),
        )
        return { ...s, messages, hasNewer: page.has_newer || missed.current }
      })
    } catch {
      // The next scroll tries again.
    } finally {
      busy.current = false
    }
  }, [path, newest, state.hasNewer, setState])

  /** Lets go of the oldest messages of a long-open chat. Only for a reader at the bottom: it changes the height above. */
  const trim = useCallback(() => {
    if (busy.current) return
    setState((s) =>
      s.messages.length > MAX_LOADED ? { ...s, messages: s.messages.slice(-KEEP_LOADED), hasMore: true } : s,
    )
  }, [setState])

  const retry = useCallback(() => setAttempt((n) => n + 1), [])
  return { ...state, loadOlder, loadNewer, trim, retry }
}
