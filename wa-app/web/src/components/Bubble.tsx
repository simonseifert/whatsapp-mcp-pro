import { memo, useRef, useState, type PointerEvent } from 'react'
import type { SendResult } from '../api'
import type { MessageView } from '../api-types'
import { formatBytes, formatClock } from '../format'
import { ContactCard } from './ContactCard'
import { Avatar } from './Avatar'
import { Icon } from './Icon'
import { Media } from './Media'
import { Poll } from './Poll'
import { ReactionBar } from './ReactionBar'
import { RichText } from './RichText'
import { Ticks } from './Ticks'
import { Translation } from './Translation'

/** An outgoing text this device is still sending, or could not send. */
function UploadRow({ upload, state }: { upload: NonNullable<Delivery['upload']>; state: Delivery['state'] }) {
  const percent = Math.round(upload.progress * 100)
  return (
    <div className="uprow">
      <Icon name="attach" size={20} />
      <div className="upinfo">
        <span className="upname" dir="auto">
          {upload.name}
        </span>
        <span className="upsize">{formatBytes(upload.size)}</span>
        {state === 'sending' && (
          <progress className="upbar" max={100} value={percent} aria-label={`Uploading, ${percent}%`} />
        )}
      </div>
    </div>
  )
}

export type Delivery = {
  state: 'sending' | 'sent' | 'failed'
  error?: string
  retryable?: boolean
  /** A file going out: its row and how much has left this device (0 to 1). */
  upload?: { name: string; size: number; progress: number }
}

/** What a bubble can do, by message: one object for the whole chat, the same on every render. */
export type BubbleActions = {
  retry: (message: MessageView) => void
  dismiss: (message: MessageView) => void
  reply: (message: MessageView) => void
  menu: (message: MessageView) => void
  vote: (message: MessageView, options: string[]) => Promise<SendResult>
}

type Props = {
  message: MessageView
  showSender: boolean
  /** Incoming message in a group: reserve the avatar column, filled on the last bubble of a run. */
  groupAvatar?: boolean
  tail: boolean
  rise?: boolean
  /** Briefly highlighted: the message a search result or jump brought into view. */
  flash?: boolean
  delivery?: Delivery
  /** The user asked for this message in another language. */
  translate?: boolean
  onRetry?: () => void
  onDismiss?: () => void
  /** Swipe right or the hover button. Absent where a reply is not possible. */
  onReply?: () => void
  /** Long press or right click. */
  onMenu?: () => void
  /** Votes on the poll in this message. Absent: the poll can only be read. */
  onVote?: (options: string[]) => Promise<SendResult>
}

const LONG_PRESS_MS = 450
const SWIPE_PX = 56
const SLOP_PX = 8

/** Swipe right to reply, long press to open the menu: touch only, so mouse selection and scrolling are untouched. */
function useGestures(onReply?: () => void, onMenu?: () => void) {
  const [offset, setOffset] = useState(0)
  const start = useRef<{ x: number; y: number } | null>(null)
  const timer = useRef<number | undefined>(undefined)
  const reset = () => {
    window.clearTimeout(timer.current)
    start.current = null
    setOffset(0)
  }
  const handlers = {
    onPointerDown(e: PointerEvent) {
      if (e.pointerType === 'mouse') return
      start.current = { x: e.clientX, y: e.clientY }
      if (onMenu)
        timer.current = window.setTimeout(() => {
          start.current = null
          onMenu()
        }, LONG_PRESS_MS)
    },
    onPointerMove(e: PointerEvent) {
      const s = start.current
      if (!s) return
      const dx = e.clientX - s.x
      const dy = e.clientY - s.y
      if (Math.abs(dx) > SLOP_PX || Math.abs(dy) > SLOP_PX) window.clearTimeout(timer.current)
      if (onReply && dx > 0 && dx > Math.abs(dy)) setOffset(Math.min(dx, 72) * 0.7)
    },
    onPointerUp(e: PointerEvent) {
      const s = start.current
      const swiped = s && onReply && e.clientX - s.x >= SWIPE_PX && Math.abs(e.clientY - s.y) < SWIPE_PX / 2
      reset()
      if (swiped) onReply()
    },
    onPointerCancel: reset,
    onContextMenu(e: React.MouseEvent) {
      if (!onMenu) return
      e.preventDefault()
      onMenu()
    },
  }
  return { handlers, offset }
}

/** One message: bubble (tail on the last of a run), and its reactions beneath. */
export function Bubble({
  message: m,
  showSender,
  groupAvatar = false,
  tail,
  rise = false,
  flash = false,
  delivery,
  translate = false,
  onRetry,
  onDismiss,
  onReply,
  onMenu,
  onVote,
}: Props) {
  const side = m.from_me ? 'me' : 'them'
  const gestures = useGestures(onReply, onMenu)
  const hasMedia = m.media !== null
  const inline = !hasMedia && !m.deleted && !!m.text && !translate
  const classes = ['bubble', m.deleted ? 'deleted' : '', hasMedia ? 'media' : '', inline ? 'inl' : ''].filter(Boolean).join(' ')
  const metaContent = (
    <>
      {m.starred && !m.deleted && <Icon name="star" size={12} label="Starred" />}
      {m.edited && <span>Edited</span>}
      {delivery?.state === 'sending' ? (
        <span>Sending…</span>
      ) : delivery?.state === 'failed' ? (
        <span>Not sent</span>
      ) : (
        <>
          <time dateTime={m.timestamp_iso}>{formatClock(m.timestamp_iso)}</time>
          {m.from_me && <Ticks state={m.ticks} />}
        </>
      )}
    </>
  )
  const avatar = groupAvatar && (
    <div className="bav">{tail && <Avatar name={m.sender_name ?? ''} src={m.sender_jid ? `/api/avatar/${encodeURIComponent(m.sender_jid)}` : undefined} />}</div>
  )
  return (
    <div
      className={`msg ${side}${groupAvatar ? ' gav' : ''}${tail ? ' tail' : ' run'}${rise ? ' rise' : ''}${flash ? ' flash' : ''}${delivery ? ` ${delivery.state}` : ''}`}
      data-message-id={m.id}
      {...gestures.handlers}
    >
      {/* Side and colour say who wrote it; a screen reader needs the word. */}
      {!(showSender && m.sender_name) && (m.from_me || m.sender_name) && (
        <span className="sr-only">{m.from_me ? 'You' : m.sender_name}</span>
      )}
      <div className={groupAvatar ? 'brow' : undefined}>
      {avatar}
      <div className={classes} style={gestures.offset ? { transform: `translateX(${gestures.offset}px)` } : undefined}>
        {showSender && m.sender_name && (
          <div className="sender" dir="auto">
            {m.sender_name}
          </div>
        )}
        {m.deleted ? (
          <div className="del">
            <Icon name="ban" size={15} />
            {m.from_me ? 'You deleted this message' : 'Message deleted'}
          </div>
        ) : (
          <>
            {m.forwarded && (
              <div className="fwd">
                <Icon name="forward" size={14} />
                Forwarded
              </div>
            )}
            {m.reply_to && (
              <div className="quote">
                {m.reply_to.sender_name && <b dir="auto">{m.reply_to.sender_name}</b>}
                <span dir="auto">{m.reply_to.preview}</span>
              </div>
            )}
            {m.media && <Media chat={m.chat_jid} id={m.id} media={m.media} />}
            {delivery?.upload && <UploadRow upload={delivery.upload} state={delivery.state} />}
            {m.poll && <Poll poll={m.poll} onVote={onVote} />}
            {m.contact_cards?.map((card, i) => (
              <ContactCard key={i} card={card} />
            ))}
            {m.text && <RichText text={m.text} />}
            {m.text && translate && <Translation chat={m.chat_jid} id={m.id} text={m.text} />}
            {inline && (
              <span className="mspace" aria-hidden="true">
                {metaContent}
              </span>
            )}
          </>
        )}
        <div className="meta">{metaContent}</div>
      </div>
      </div>
      {onReply && (
        // Not a tab stop of its own: the options beside it start with Reply, and one stop per message is enough.
        <button className="reply-hover" type="button" aria-label="Reply" tabIndex={-1} onClick={onReply}>
          <Icon name="reply" size={18} />
        </button>
      )}
      {onMenu && (
        <button className="menu-hover" type="button" aria-label="Message options" aria-haspopup="dialog" onClick={onMenu}>
          <Icon name="more" size={18} />
        </button>
      )}
      {delivery?.state === 'failed' && (
        <div className="failline" role="alert">
          <span dir="auto">{delivery.error}</span>
          {delivery.retryable !== false && (
            <button className="button-text" type="button" onClick={onRetry}>
              Retry
            </button>
          )}
          <button className="button-text quiet" type="button" onClick={onDismiss}>
            Discard
          </button>
        </div>
      )}
      {!m.deleted && <ReactionBar reactions={m.reactions} />}
    </div>
  )
}

type ItemProps = Omit<Props, 'onRetry' | 'onDismiss' | 'onReply' | 'onMenu' | 'onVote'> & { actions: BubbleActions }

/** A bubble in a chat, memoized: a new message must not redraw the hundreds already on screen. */
export const ChatBubble = memo(function ChatBubble({ actions, message: m, delivery, ...rest }: ItemProps) {
  return (
    <Bubble
      {...rest}
      message={m}
      delivery={delivery}
      onRetry={delivery && (() => actions.retry(m))}
      onDismiss={delivery && (() => actions.dismiss(m))}
      onReply={m.actionable ? () => actions.reply(m) : undefined}
      onVote={m.poll && m.actionable ? (options) => actions.vote(m, options) : undefined}
      onMenu={delivery ? undefined : () => actions.menu(m)}
    />
  )
})
