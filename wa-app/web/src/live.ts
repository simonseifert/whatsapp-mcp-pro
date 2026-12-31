import type { LiveEvent } from './api-types'

export const BACKOFF_START_MS = 1000
export const BACKOFF_MAX_MS = 30000
/** While visible, ask listeners to refetch this often: covers what the server's poller cannot see. */
export const SAFETY_RESYNC_MS = 5 * 60 * 1000

const EVENT_NAMES = ['message', 'message_changed', 'reaction', 'chat', 'draft', 'reminder', 'resync'] as const

/** Delay before reconnect attempt number `attempt` (0 = first): 1 s, doubling, capped at 30 s. */
export function backoffDelay(attempt: number): number {
  return Math.min(BACKOFF_START_MS * 2 ** attempt, BACKOFF_MAX_MS)
}

type Source = {
  addEventListener(type: string, listener: (event: MessageEvent<string>) => void): void
  close(): void
  onerror: ((event: Event) => void) | null
}
export type SourceFactory = (url: string) => Source

const defaultFactory: SourceFactory = (url) => new EventSource(url, { withCredentials: true }) as unknown as Source

/**
 * Keeps the live stream open while the page is visible: reconnects with backoff and resumes from the last event id.
 * A hidden page has no stream and does no work (notifications come by push). Back in the foreground it reconnects at
 * once and the server replays what was missed, or asks for a refetch when it no longer can; after more than
 * SAFETY_RESYNC_MS without a refetch one is asked for anyway. Reports page visibility. Returns a stop function.
 */
export function connectLive(
  onEvent: (event: LiveEvent) => void,
  options: {
    factory?: SourceFactory
    report?: (client: string, visible: boolean, chat: string | null) => void
    chat?: () => string | null
  } = {},
): () => void {
  const factory = options.factory ?? defaultFactory
  const report = options.report ?? reportVisibility
  const currentChat = options.chat ?? (() => openChat)
  let source: Source | null = null
  let timer: ReturnType<typeof setTimeout> | null = null
  let attempt = 0
  let lastId = ''
  let client = ''
  let stopped = false
  let refetched = Date.now() // the screens load their own data as they mount

  function resync() {
    refetched = Date.now()
    onEvent({ name: 'resync', data: {} })
  }

  function close() {
    source?.close()
    source = null
    if (timer) clearTimeout(timer)
    timer = null
  }

  function open() {
    close()
    const next = factory(lastId ? `/api/live?last_event_id=${encodeURIComponent(lastId)}` : '/api/live')
    source = next
    next.addEventListener('hello', (e) => {
      if (e.lastEventId) lastId = e.lastEventId // the server's current cursor: a drop before any event still resumes
      attempt = 0
      client = (JSON.parse(e.data) as { client: string }).client
      report(client, document.visibilityState === 'visible', currentChat())
    })
    for (const name of EVENT_NAMES) {
      next.addEventListener(name, (e) => {
        if (e.lastEventId) lastId = e.lastEventId
        if (name === 'resync') refetched = Date.now()
        onEvent({ name, data: JSON.parse(e.data) } as LiveEvent)
      })
    }
    next.onerror = () => {
      if (stopped || source !== next) return
      next.close()
      source = null
      timer = setTimeout(() => {
        const resumable = lastId !== ''
        open()
        if (!resumable) resync() // nothing to resume from: refetch instead
      }, backoffDelay(attempt))
      attempt += 1
    }
  }

  let safety: ReturnType<typeof setInterval> | null = null
  function startSafety(visible: boolean) {
    if (safety) clearInterval(safety)
    safety = visible ? setInterval(resync, SAFETY_RESYNC_MS) : null
  }

  function onVisibility() {
    const visible = document.visibilityState === 'visible'
    if (client) report(client, visible, currentChat())
    startSafety(visible)
    if (!visible) {
      client = '' // its stream ends here; the next hello names a new one
      close()
      return
    }
    attempt = 0
    const resumable = lastId !== ''
    open() // the old stream may be dead without having said so
    if (!resumable || Date.now() - refetched >= SAFETY_RESYNC_MS) resync()
  }

  function onChat() {
    if (client) report(client, document.visibilityState === 'visible', currentChat())
  }

  chatWatchers.add(onChat)
  document.addEventListener('visibilitychange', onVisibility)
  startSafety(document.visibilityState === 'visible')
  if (document.visibilityState !== 'hidden') open() // opened in a background tab: connects when it is first shown
  return () => {
    stopped = true
    chatWatchers.delete(onChat)
    document.removeEventListener('visibilitychange', onVisibility)
    if (safety) clearInterval(safety)
    close()
  }
}

// The chat the user has open, reported with every visibility report so the server does not push for it while it is
// on screen. The open Chat sets its canonical jid; AppShell sets null when no chat is routed.
let openChat: string | null = null
const chatWatchers = new Set<() => void>()

export function setOpenChat(jid: string | null): void {
  if (jid === openChat) return
  openChat = jid
  chatWatchers.forEach((w) => w())
}

function reportVisibility(client: string, visible: boolean, chat: string | null) {
  void fetch('/api/live/visibility', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    credentials: 'same-origin',
    body: JSON.stringify({ client, visible, chat }),
    keepalive: true,
  }).catch(() => {})
}

// One shared connection for every screen: opened with the first subscriber, closed with the last.
const listeners = new Set<(event: LiveEvent) => void>()
let stop: (() => void) | null = null

export function subscribeLive(listener: (event: LiveEvent) => void): () => void {
  listeners.add(listener)
  stop ??= connectLive((event) => listeners.forEach((l) => l(event)))
  return () => {
    listeners.delete(listener)
    if (listeners.size === 0) {
      stop?.()
      stop = null
    }
  }
}
