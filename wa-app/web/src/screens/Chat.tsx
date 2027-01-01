import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { apiFetch, editMessage, markNoReply, revokeMessage, starMessage, votePoll } from '../api'
import { setOpenChat } from '../live'
import type { ChatDetail, DraftView, MessageView, QuoteView } from '../api-types'
import { Avatar } from '../components/Avatar'
import { Album } from '../components/Album'
import { ChatBubble, type BubbleActions } from '../components/Bubble'
import { ChatInfoSheet } from '../components/ChatInfoSheet'
import { ChatMenu } from '../components/ChatMenu'
import { SummarySheet } from '../components/SummarySheet'
import { PollSheet } from '../components/PollSheet'
import { ListSheet } from '../components/ListSheet'
import { DateSheet } from '../components/DateSheet'
import { ReminderSheet } from '../components/ReminderSheet'
import { ChatAiSheet } from '../components/ChatAiSheet'
import { ChatSearchBar } from '../components/ChatSearchBar'
import { AttachSheet } from '../components/AttachSheet'
import { Composer, type ComposerHandle } from '../components/Composer'
import { DraftCard } from '../components/DraftCard'
import { ForwardSheet } from '../components/ForwardSheet'
import { MessageMenu } from '../components/MessageMenu'
import { Icon } from '../components/Icon'
import { toItems } from '../chatItems'
import { dayKey } from '../format'
import {
  clearNotice,
  dismiss,
  getBox,
  myReaction,
  pendingId,
  pendingView,
  quoteOf,
  react,
  reconcile,
  retry,
  sendFile,
  sendText,
  undoSend,
  useOutbox,
  withReactions,
} from '../outbox'
import { useChat } from '../useChat'
import { useChatState } from '../useChatState'
import { useDraft } from '../useDraft'
import { useMarkRead } from '../useMarkRead'

const GROUP_KINDS = ['group', 'community_group', 'announcement']
const LOAD_OLDER_AT_PX = 160
const LOAD_NEWER_AT_PX = 600 // further ahead: nothing holds the view in place while reading on
const AT_BOTTOM_PX = 80 // within this of the end counts as "at the bottom"
const FLASH_MS = 1800 // how long a jumped-to message stays highlighted

/** A quoted message as a minimal message, so a draft's quote can become the composer's reply-to. */
function viewFromQuote(q: QuoteView, chatJid: string): MessageView {
  return {
    id: q.id,
    chat_jid: chatJid,
    sender_jid: null,
    sender_name: q.sender_name,
    from_me: false,
    timestamp_iso: new Date(0).toISOString(),
    text: q.preview,
    media: null,
    reply_to: null,
    forwarded: false,
    edited: false,
    deleted: false,
    system: false,
    reactions: [],
    poll: null,
    contact_cards: null,
    actionable: true,
    ticks: null,
  }
}

/** `active` is false while the pane slides out after the URL left the chat: nothing there may be marked read then. */
export function Chat({ jid, active = true, backTo = '/' }: { jid: string; active?: boolean; backTo?: string }) {
  const scroller = useRef<HTMLDivElement>(null)
  const atBottom = useRef(true)
  const stickToEnd = useRef(false)
  const [riseKey, setRiseKey] = useState<string | null>(null)
  const [unseen, setUnseen] = useState(false)
  const [heard, setHeard] = useState('') // the newest arrival, for screen readers
  const [bottom, setBottom] = useState(true)

  // Only a message that is now the newest of the chat moves the view: it rises in when the reader is at the bottom,
  // otherwise a "New messages" pill offers the jump. History arriving above it, or anywhere older, does neither.
  const aliases = useRef<Record<string, string>>({})
  const trimRef = useRef(() => {})
  const onArrival = useCallback((message: MessageView, newest: boolean) => {
    if (!newest) return
    if (!message.from_me) setHeard(`${message.sender_name ?? 'New message'}: ${message.text ?? message.media?.type ?? 'new message'}`)
    if (atBottom.current) {
      stickToEnd.current = true
      trimRef.current()
    }
    if (aliases.current[message.id]) return // the bubble I sent is already there: it takes over in place, no rise
    if (atBottom.current) setRiseKey(`${message.chat_jid}/${message.id}`)
    else setUnseen(true)
  }, [])
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const around = params.get('around')
  const { detail, messages, hasMore, hasNewer, status, loadingOlder, loadOlder, loadNewer, trim, retry: reload } = useChat(jid, onArrival, around)
  useEffect(() => {
    trimRef.current = trim
  }, [trim])
  const box = useOutbox(jid)
  useEffect(() => {
    aliases.current = box.aliases
  }, [box.aliases])
  const [replyTo, setReplyToState] = useState<MessageView | null>(null)
  // A private reply: the group the quote comes from. Any other reply, or none, clears it.
  const [replyChat, setReplyChat] = useState<string | null>(null)
  const setReplyTo = useCallback((m: MessageView | null) => {
    setReplyToState(m)
    setReplyChat(null)
  }, [])
  const replyNow = useRef(replyTo) // replyTo, readable from the bubble actions, which never change
  useEffect(() => {
    replyNow.current = replyTo
  }, [replyTo])
  const privateReply = params.get('reply') && params.get('from') ? { id: params.get('reply')!, from: params.get('from')! } : null
  const [menuId, setMenuId] = useState<string | null>(null)
  // Message actions: the message being edited, the one about to be deleted for everyone, the ones being forwarded,
  // my star taps not yet seen in the loaded messages, and the last failure.
  const [editingId, setEditingId] = useState<string | null>(null)
  const [revoking, setRevoking] = useState<string | null>(null)
  // Message id -> its text when I asked for a translation: an edit since then must not be sent off by itself.
  const [translating, setTranslating] = useState<Record<string, string>>({})
  const [forwardIds, setForwardIds] = useState<string[] | null>(null)
  const [starOverride, setStarOverride] = useState<Record<string, boolean>>({})
  const [actionError, setActionError] = useState<string | null>(null)
  const chatJid = detail?.chat.jid ?? jid
  // Report the canonical jid, not the route's (a "Reply privately" link carries an LID), so this chat does not push.
  useEffect(() => {
    if (active) setOpenChat(chatJid)
  }, [active, chatJid])
  const composer = useRef<ComposerHandle>(null)
  const { draft, error: draftError, request: requestDraft, dismiss: dismissDraft } = useDraft(jid)
  // The draft whose text is in the composer: the next send carries its id as a hint, until the box is emptied.
  // Its card is hidden (not dismissed) so the server can still learn from the outcome.
  const [usedDraft, setUsedDraft] = useState<number | null>(null)
  const usedNow = useRef<number | null>(null) // usedDraft, readable inside the same event as a send
  const [hiddenDraft, setHiddenDraft] = useState<number | null>(null)
  const [replacing, setReplacing] = useState<{ draft: DraftView; text: string } | null>(null)
  const [menuOpen, setMenuOpen] = useState(false)
  const [aiOpen, setAiOpen] = useState(false)
  const [listsOpen, setListsOpen] = useState(false)
  const [reminding, setReminding] = useState<{ message?: string } | null>(null)
  const [infoOpen, setInfoOpen] = useState(false)
  const [dateOpen, setDateOpen] = useState(false)
  const [pollOpen, setPollOpen] = useState(false)
  const [summaryOpen, setSummaryOpen] = useState(false)
  // Opening a chat marks it read, so what was new is remembered from the first load.
  const [unreadAtOpen, setUnreadAtOpen] = useState<number | null>(null)
  if (unreadAtOpen === null && detail) setUnreadAtOpen(detail.chat.unread)
  const [attached, setAttached] = useState<{ file: File; caption?: string } | null>(null)
  const [searching, setSearching] = useState(false)
  const [flashId, setFlashId] = useState<string | null>(null)
  const flashTimer = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearTimeout(flashTimer.current), [])
  const card = draft && draft.id !== hiddenDraft && ['pending', 'ready', 'failed'].includes(draft.status) ? draft : null
  useEffect(() => reconcile(jid, messages), [jid, messages])
  // The loaded messages with my optimistic reactions applied, then the texts still on their way out.
  const shown = useMemo(
    () => [
      ...messages.map((m) => {
        const withStar = m.id in starOverride ? { ...m, starred: starOverride[m.id] } : m
        return withReactions(withStar, box.reactions[m.id])
      }),
      // Once the real message is loaded it takes the optimistic bubble's place: never both (same key, one frame).
      ...box.pending
        .filter((p) => !(p.messageId && messages.some((m) => m.id === p.messageId)))
        .map((p) => pendingView(p, chatJid)),
    ],
    [messages, box.reactions, box.pending, chatJid, starOverride],
  )
  /** Scrolls a loaded message to the middle of the view and highlights it for a moment. False when it is not loaded. */
  const reveal = useCallback((id: string): boolean => {
    const nodes = Array.from(scroller.current?.querySelectorAll<HTMLElement>('[data-message-id]') ?? [])
    const el = nodes.find((e) => e.dataset.messageId === id)
    if (!el) return false
    el.scrollIntoView?.({ block: 'center' })
    window.clearTimeout(flashTimer.current)
    setFlashId(id)
    flashTimer.current = window.setTimeout(() => setFlashId(null), FLASH_MS)
    return true
  }, [])
  /** Search hits: show the message here when it is loaded, else reopen the chat on a window around it. */
  const jumpTo = useCallback(
    (id: string) => {
      if (!reveal(id)) setParams({ around: id }, { replace: true })
    },
    [reveal, setParams],
  )
  // Arriving with ?around=: once its window has loaded, bring that message into view (once per target).
  // Before the paint, and before the view is measured below: what lies under it must not count as read.
  const revealed = useRef<string | null>(null)
  useLayoutEffect(() => {
    if (!around) {
      revealed.current = null
      return
    }
    if (status === 'ready' && revealed.current !== around && reveal(around)) revealed.current = around
  }, [around, status, messages, reveal])
  /** In a window around an older message: fetches the messages after it before the reader gets there. */
  const readOn = useCallback(() => {
    const el = scroller.current
    if (!el || !hasNewer || (around && revealed.current !== around)) return // not yet at the message it opened on
    if (el.scrollHeight - el.scrollTop - el.clientHeight <= LOAD_NEWER_AT_PX) void loadNewer()
  }, [around, hasNewer, loadNewer])
  // A window shorter than the screen never scrolls, so each load checks again.
  useEffect(() => {
    if (status === 'ready') readOn()
  }, [status, messages, readOn])
  // A star tap is shown at once; once the loaded message agrees (live event or refetch) the override is dropped.
  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- settles local overrides against the loaded messages
    setStarOverride((o) => {
      const keep = Object.entries(o).filter(([id, v]) => messages.find((m) => m.id === id)?.starred !== v)
      return keep.length === Object.keys(o).length ? o : Object.fromEntries(keep)
    })
  }, [messages])
  // Stable for the life of the screen, so a bubble redraws only for its own message.
  const actions = useMemo<BubbleActions>(() => {
    const keyOf = (m: MessageView) => getBox(jid).pending.find((p) => pendingId(p.key) === m.id)?.key
    return {
      retry: (m) => {
        const key = keyOf(m)
        if (key) void retry(jid, key)
      },
      dismiss: (m) => {
        const key = keyOf(m)
        if (key) dismiss(jid, key)
      },
      undo: (m) => {
        const key = keyOf(m)
        const p = key ? undoSend(jid, key) : null
        if (!p || p.upload?.kind === 'voice') return // already on its way, or a recording: it is just gone
        if (p.replyTo && !replyNow.current) {
          setReplyTo(viewFromQuote(p.replyTo, chatJid))
          setReplyChat(p.replyChat ?? null)
        }
        if (p.upload) {
          setAttached({ file: p.upload.file, caption: p.text })
          return
        }
        if (p.draftId != null && usedNow.current === null) {
          usedNow.current = p.draftId
          setUsedDraft(p.draftId)
        }
        composer.current?.restore(p.text)
      },
      reply: setReplyTo,
      menu: (m) => setMenuId(m.id),
      vote: (m, options) => votePoll(chatJid, m.id, options, crypto.randomUUID()),
    }
  }, [jid, chatJid, setReplyTo])
  const pendingByKey = new Map(box.pending.map((p) => [pendingId(p.key), p]))
  const menuMessage = menuId ? shown.find((m) => m.id === menuId) : undefined

  async function toggleStar(m: MessageView) {
    const next = !m.starred
    setActionError(null)
    setStarOverride((o) => ({ ...o, [m.id]: next }))
    const result = await starMessage(jid, m.id, next)
    if (!result.ok) {
      setStarOverride((o) => Object.fromEntries(Object.entries(o).filter(([id]) => id !== m.id)))
      setActionError(result.error)
    }
  }
  async function saveEdit(m: MessageView, text: string) {
    setActionError(null)
    const result = await editMessage(jid, m.id, text, crypto.randomUUID())
    if (result.ok) setEditingId(null) // the bubble updates from the live "changed" event
    else setActionError(result.error)
  }
  async function revoke(m: MessageView) {
    setRevoking(null)
    setActionError(null)
    const result = await revokeMessage(jid, m.id, crypto.randomUUID())
    if (!result.ok) setActionError(result.error)
  }
  const editing = editingId ? (shown.find((m) => m.id === editingId) ?? null) : null
  const revokingMessage = revoking ? shown.find((m) => m.id === revoking) : undefined

  function send(text: string) {
    const reply = replyTo
    setReplyTo(null)
    const fromDraft = usedDraft
    usedNow.current = null
    setUsedDraft(null)
    if (hasNewer) setParams({}, { replace: true }) // a window around an old message: land at the bottom, as WhatsApp does
    void sendText(jid, text, reply ? quoteOf(reply) : null, fromDraft, reply ? replyChat : null)
    const key = pendingId(getBox(jid).pending.at(-1)?.key ?? '')
    stickToEnd.current = true
    atBottom.current = true
    setRiseKey(key)
    setUnseen(false)
  }
  function sendAttachment(file: File, caption: string, quote: QuoteView | null, kind: 'file' | 'voice' = 'file') {
    setAttached(null)
    setReplyTo(null)
    if (hasNewer) setParams({}, { replace: true })
    void sendFile(jid, file, caption, quote, kind, quote ? replyChat : null)
    const key = pendingId(getBox(jid).pending.at(-1)?.key ?? '')
    stickToEnd.current = true
    atBottom.current = true
    setRiseKey(key)
    setUnseen(false)
  }
  /** "Use" on a draft row: fills the box (and replies to the quoted message in groups). It never sends. */
  function applyDraft(d: DraftView, text: string) {
    setReplacing(null)
    usedNow.current = d.id
    setUsedDraft(d.id)
    setHiddenDraft(d.id)
    if (d.quote) setReplyTo(messages.find((m) => m.id === d.quote?.id) ?? viewFromQuote(d.quote, chatJid))
    composer.current?.fill(text)
  }
  function chooseDraft(d: DraftView, text: string) {
    if ((composer.current?.getText() ?? '').trim()) setReplacing({ draft: d, text })
    else applyDraft(d, text)
  }
  // Arriving from "Reply privately": the quote is the group message, labelled with the group's name.
  const privateKey = privateReply ? `${privateReply.from}/${privateReply.id}` : null
  useEffect(() => {
    if (status !== 'ready' || !privateKey) return
    const [from, id] = [privateKey.slice(0, privateKey.indexOf('/')), privateKey.slice(privateKey.indexOf('/') + 1)]
    let current = true
    void Promise.all([
      apiFetch<{ message: MessageView }>(`/api/chats/${encodeURIComponent(from)}/messages/${encodeURIComponent(id)}`),
      apiFetch<ChatDetail>(`/api/chats/${encodeURIComponent(from)}`),
    ])
      .then(([{ message }, group]) => {
        if (!current) return
        const who = message.sender_name ?? detail?.chat.name ?? 'Reply'
        setReplyToState({ ...message, sender_name: `${who} · ${group.chat.name}` })
        setReplyChat(from)
        setParams({}, { replace: true })
      })
      .catch(() => {
        if (current) setParams({}, { replace: true }) // the message is gone: open the chat without a quote
      })
    return () => {
      current = false
    }
  }, [status, privateKey, detail?.chat.name, setParams])

  const anchor = useRef<{ height: number; top: number } | null>(null)
  const firstId = messages[0]?.id
  const lastId = messages[messages.length - 1]?.id
  const pendingCount = box.pending.length
  const settled = useRef(false)
  const prevFirstId = useRef<string | undefined>(undefined)
  const last = messages[messages.length - 1]
  useMarkRead({
    active,
    jid,
    ready: status === 'ready' && !hasNewer, // a window around an old message is not the end of the chat
    newestKey: last ? `${last.chat_jid}/${last.id}` : undefined,
    upTo: last?.timestamp_iso,
    unread: detail?.chat.unread,
    markedUnread: detail?.chat.marked_unread ?? false,
    atBottom: bottom,
  })

  // Open at the newest message. When older messages arrive above (the first id changes), put the reader's view back
  // where it was: Safari has no native scroll anchoring. Not keyed on loadingOlder, which would consume the anchor
  // before the page has arrived.
  useLayoutEffect(() => {
    const el = scroller.current
    if (!el) return
    if (stickToEnd.current) {
      el.scrollTop = el.scrollHeight
      stickToEnd.current = false
    } else if (anchor.current && prevFirstId.current && firstId !== prevFirstId.current) {
      el.scrollTop = anchor.current.top + (el.scrollHeight - anchor.current.height)
      anchor.current = null
    } else if (!settled.current && lastId) {
      if (!around) el.scrollTop = el.scrollHeight
      settled.current = true
    }
    prevFirstId.current = firstId
  }, [firstId, lastId, pendingCount, around])

  // A load that ended without new messages on top (a failed request, or a page of known messages) leaves no
  // reason to keep the anchor; a stale one would block every later load.
  useLayoutEffect(() => {
    if (!loadingOlder && anchor.current && firstId === prevFirstId.current) anchor.current = null
  }, [loadingOlder, firstId])

  const measure = useCallback(() => {
    const el = scroller.current
    if (!el) return
    atBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight <= AT_BOTTOM_PX
    setBottom(atBottom.current)
  }, [])
  // Messages added below do not scroll the view, so no scroll event says that the reader is no longer at the end.
  useLayoutEffect(measure, [measure, messages, status, pendingCount])

  async function onScroll() {
    const el = scroller.current
    if (!el) return
    measure()
    if (atBottom.current) setUnseen(false)
    readOn()
    if (!hasMore || loadingOlder || anchor.current || el.scrollTop > LOAD_OLDER_AT_PX) return
    anchor.current = { height: el.scrollHeight, top: el.scrollTop }
    // Nothing started, or the request failed: forget the anchor so the next scroll can try again.
    if (!(await loadOlder())) anchor.current = null
  }

  const state = useChatState(detail?.chat)
  const chat = state.chat
  const inGroup = chat ? GROUP_KINDS.includes(chat.kind) : false
  const today = dayKey(new Date().toISOString())
  // eslint-disable-next-line react-hooks/exhaustive-deps -- `today` relabels the day separators when the date changes
  const items = useMemo(() => toItems(shown, inGroup), [shown, inGroup, today])
  return (
    <section className="chatpane" aria-label={chat?.name ?? 'Chat'}>
      <header className="chead">
        <Link className="iconbtn back-btn" to={backTo} aria-label="Back to chats">
          <Icon name="back" size={24} />
        </Link>
        <div className="who-wrap">
          {chat && <Avatar name={chat.name} src={chat.avatar_url} kind={chat.kind} />}
          <div className="who">
            <h1 className="gname" dir="auto">
              {chat?.name ?? ''}
            </h1>
            {detail?.members_line && <div className="mem">{detail.members_line}</div>}
          </div>
          {chat && (
            <button
              className="who-btn"
              type="button"
              aria-label="Chat info"
              aria-haspopup="dialog"
              onClick={() => setInfoOpen(true)}
            />
          )}
        </div>
        {chat && (
          <button className="iconbtn head-search" type="button" aria-label="Search in chat" onClick={() => setSearching(true)}>
            <Icon name="search" size={22} />
          </button>
        )}
        {chat && (
          <button
            className="iconbtn"
            type="button"
            aria-label="Chat menu"
            aria-haspopup="dialog"
            onClick={() => setMenuOpen(true)}
          >
            <Icon name="more" size={22} />
          </button>
        )}
      </header>
      <p className="sr-only" role="status">
        {heard}
      </p>
      {searching && (
        <ChatSearchBar
          chat={chatJid}
          onJump={jumpTo}
          onDate={() => setDateOpen(true)}
          onClose={() => {
            setSearching(false)
            setFlashId(null)
          }}
        />
      )}
      {loadingOlder && <p className="older">Loading older messages…</p>}
      {status === 'loading' && <p className="empty-state">Loading…</p>}
      {status === 'missing' && (
        <p className="empty-state">
          {privateReply ? "Can't reply privately to this person yet." : 'This chat does not exist.'}
        </p>
      )}
      {status === 'error' && (
        <div className="empty-state" role="alert">
          <p>Could not load this chat.</p>
          <button className="button-text" type="button" onClick={reload}>
            Try again
          </button>
        </div>
      )}
      {status === 'ready' && (
        <div className="msgs" ref={scroller} onScroll={() => void onScroll()}>
          {messages.length === 0 && <p className="empty-state">No messages yet.</p>}
          {items.map((item) => {
            if (item.kind === 'day')
              return (
                <div className="day" key={item.key}>
                  {item.label}
                </div>
              )
            if (item.kind === 'system')
              return (
                <div className="sysmsg" key={item.key} dir="auto">
                  {item.message.text}
                </div>
              )
            if (item.kind === 'album')
              return (
                <Album
                  key={item.key}
                  messages={item.messages}
                  showSender={item.showSender}
                  groupAvatar={inGroup && !item.messages[0].from_me}
                  tail={item.tail}
                  rise={item.messages.some((m) => `${m.chat_jid}/${m.id}` === riseKey)}
                  flashId={flashId}
                  onMenu={actions.menu}
                />
              )
            const m = item.message
            const pending = pendingByKey.get(m.id)
            // The real message that replaces my optimistic bubble keeps its key: same element, nothing flickers.
            const key = pending ? m.id : (box.aliases[m.id] ?? item.key)
            return (
              <ChatBubble
                key={key}
                message={m}
                showSender={item.showSender}
                groupAvatar={inGroup && !m.from_me}
                tail={item.tail}
                rise={key === riseKey}
                flash={m.id === flashId}
                translate={!!m.text && translating[m.id] === m.text}
                delivery={
                  pending && {
                    state: pending.status,
                    error: pending.error,
                    retryable: pending.retryable,
                    upload: pending.upload && {
                      name: pending.upload.name,
                      size: pending.upload.size,
                      progress: pending.upload.progress,
                    },
                  }
                }
                actions={actions}
              />
            )
          })}
        </div>
      )}
      {attached && (
        <AttachSheet
          file={attached.file}
          caption={attached.caption}
          replyTo={replyTo ? quoteOf(replyTo) : null}
          onSend={sendAttachment}
          onClose={() => setAttached(null)}
        />
      )}
      {menuOpen && (
        <ChatMenu
          state={chat}
          onChange={(patch) => {
            setMenuOpen(false)
            void state.change(patch)
          }}
          onClose={() => setMenuOpen(false)}
          onInfo={() => {
            setMenuOpen(false)
            setInfoOpen(true)
          }}
          onSearch={() => {
            setMenuOpen(false)
            setSearching(true)
          }}
          onDate={() => {
            setMenuOpen(false)
            setDateOpen(true)
          }}
          onRemind={() => {
            setMenuOpen(false)
            setReminding({})
          }}
          onNoReply={
            chat?.waiting
              ? () => {
                  setMenuOpen(false)
                  markNoReply(chatJid).catch(() => setActionError("Couldn't mark the chat"))
                }
              : undefined
          }
          onPoll={() => {
            setMenuOpen(false)
            setPollOpen(true)
          }}
          onLists={() => {
            setMenuOpen(false)
            setListsOpen(true)
          }}
          onSummary={() => {
            setMenuOpen(false)
            setSummaryOpen(true)
          }}
          onAi={() => {
            setMenuOpen(false)
            setAiOpen(true)
          }}
        />
      )}
      {infoOpen && (
        <ChatInfoSheet
          jid={chatJid}
          onClose={() => setInfoOpen(false)}
          onPhoto={(id) => {
            setInfoOpen(false)
            void jumpTo(id)
          }}
        />
      )}
      {dateOpen && (
        <DateSheet
          jid={chatJid}
          onClose={() => setDateOpen(false)}
          onJump={(id) => {
            setDateOpen(false)
            jumpTo(id)
          }}
        />
      )}
      {pollOpen && <PollSheet jid={chatJid} onClose={() => setPollOpen(false)} />}
      {summaryOpen && (
        <SummarySheet
          jid={chatJid}
          unread={unreadAtOpen ?? 0}
          onClose={() => setSummaryOpen(false)}
          onJump={(id) => {
            setSummaryOpen(false)
            jumpTo(id)
          }}
        />
      )}
      {reminding && <ReminderSheet jid={chatJid} messageId={reminding.message} onClose={() => setReminding(null)} />}
      {listsOpen && <ListSheet jid={chatJid} onClose={() => setListsOpen(false)} />}
      {aiOpen && <ChatAiSheet jid={chatJid} onClose={() => setAiOpen(false)} />}
      {menuMessage && (
        <MessageMenu
          message={menuMessage}
          mine={myReaction(menuMessage, box.reactions[menuMessage.id])}
          onClose={() => setMenuId(null)}
          onReact={(emoji) => {
            setMenuId(null)
            void react(jid, menuMessage, emoji)
          }}
          onReply={() => {
            setMenuId(null)
            setReplyTo(menuMessage)
          }}
          onReplyPrivately={
            inGroup && !menuMessage.from_me && menuMessage.sender_jid
              ? () => {
                  setMenuId(null)
                  void navigate(
                    `/chat/${encodeURIComponent(menuMessage.sender_jid!)}?reply=${encodeURIComponent(menuMessage.id)}&from=${encodeURIComponent(chatJid)}`,
                  )
                }
              : undefined
          }
          onCopy={() => {
            setMenuId(null)
            void navigator.clipboard?.writeText(menuMessage.text ?? '')
          }}
          onStar={() => {
            setMenuId(null)
            void toggleStar(menuMessage)
          }}
          translated={!!menuMessage.text && translating[menuMessage.id] === menuMessage.text}
          onTranslate={() => {
            setMenuId(null)
            const { id, text } = menuMessage
            setTranslating((was) => ({ ...was, [id]: was[id] === text ? '' : (text ?? '') }))
          }}
          onRemind={() => {
            setMenuId(null)
            setReminding({ message: menuMessage.id })
          }}
          onForward={() => {
            setMenuId(null)
            setForwardIds([menuMessage.id])
          }}
          onEdit={() => {
            setMenuId(null)
            setReplyTo(null)
            setEditingId(menuMessage.id)
          }}
          onRevoke={() => {
            setMenuId(null)
            setRevoking(menuMessage.id)
          }}
        />
      )}
      {forwardIds && <ForwardSheet fromChat={chatJid} messageIds={forwardIds} onClose={() => setForwardIds(null)} />}
      {revokingMessage && (
        <p className="draft-confirm" role="alertdialog" aria-label="Delete for everyone?">
          <span>Delete this message for everyone?</span>
          <button className="button-text" type="button" onClick={() => void revoke(revokingMessage)}>
            Delete
          </button>
          <button className="button-text quiet" type="button" onClick={() => setRevoking(null)}>
            Keep
          </button>
        </p>
      )}
      {state.error && (
        <p className="notice" role="alert">
          <span dir="auto">{state.error}</span>
          <button className="button-text" type="button" onClick={state.dismissError}>
            Dismiss
          </button>
        </p>
      )}
      {actionError && (
        <p className="notice" role="alert">
          <span dir="auto">{actionError}</span>
          <button className="button-text" type="button" onClick={() => setActionError(null)}>
            Dismiss
          </button>
        </p>
      )}
      {hasNewer && status === 'ready' && (
        <button className="newpill" type="button" onClick={() => setParams({}, { replace: true })}>
          Jump to latest
        </button>
      )}
      {unseen && (
        <button
          className="newpill"
          type="button"
          onClick={() => {
            const el = scroller.current
            if (el) el.scrollTop = el.scrollHeight
            atBottom.current = true
            setBottom(true)
            setUnseen(false)
          }}
        >
          New messages
        </button>
      )}
      {box.notice && (
        <p className="notice" role="alert">
          <span dir="auto">{box.notice}</span>
          <button className="button-text" type="button" onClick={() => clearNotice(jid)}>
            Dismiss
          </button>
        </p>
      )}
      {status === 'ready' && card && (
        <div className="draft-slot">
          <DraftCard
            key={card.id}
            draft={card}
            name={chat?.name ?? ''}
            onUse={(text) => chooseDraft(card, text)}
            onDismiss={() => {
              usedNow.current = null
              setUsedDraft(null)
              setReplacing(null)
              dismissDraft()
            }}
            onRetry={() => void requestDraft(card.trigger_id)}
          />
          {replacing && replacing.draft.id === card.id && (
            <p className="draft-confirm" role="alertdialog" aria-label="Replace your text?">
              <span>Replace your text?</span>
              <button className="button-text" type="button" onClick={() => applyDraft(replacing.draft, replacing.text)}>
                Replace
              </button>
              <button className="button-text quiet" type="button" onClick={() => setReplacing(null)}>
                Keep mine
              </button>
            </p>
          )}
        </div>
      )}
      {draftError && (
        <p className="notice" role="alert">
          <span dir="auto">{draftError}</span>
        </p>
      )}
      {status === 'ready' && chat?.kind === 'newsletter' && <p className="read-only">Only the channel's admins can post here.</p>}
      {status === 'ready' && chat?.kind !== 'newsletter' && (
        <Composer
          ref={composer}
          replyTo={replyTo}
          onCancelReply={() => setReplyTo(null)}
          onSend={send}
          onAttach={(file) => setAttached({ file })}
          onVoice={(file) => sendAttachment(file, '', replyTo ? quoteOf(replyTo) : null, 'voice')}
          onTextChange={(t) => {
            if (t.trim() !== '') return
            // The box was emptied by hand (not by a send or a dismiss): the draft's card may come back.
            if (usedNow.current !== null) setHiddenDraft(null)
            usedNow.current = null
            setUsedDraft(null)
          }}
          onDraft={() => void requestDraft()}
          drafting={card?.status === 'pending'}
          editing={editing}
          onSaveEdit={(text) => editing && void saveEdit(editing, text)}
          onCancelEdit={() => {
            setEditingId(null)
            setActionError(null)
          }}
        />
      )}
    </section>
  )
}
