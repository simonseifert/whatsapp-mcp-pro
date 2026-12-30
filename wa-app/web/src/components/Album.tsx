import { memo, useState } from 'react'
import type { MessageView, ReactionView } from '../api-types'
import { mediaUrl } from '../api'
import { formatClock } from '../format'
import { useGestures } from '../useGestures'
import { Avatar } from './Avatar'
import { Icon } from './Icon'
import { MissingMedia } from './Media'
import { ReactionBar } from './ReactionBar'
import { Ticks } from './Ticks'
import { Viewer } from './Viewer'

const TILES = 4

type Props = {
  messages: MessageView[]
  showSender: boolean
  groupAvatar?: boolean
  tail: boolean
  rise?: boolean
  flashId?: string | null
  onMenu: (message: MessageView) => void
}

/** The album's reactions together: which photo each is on shows in that photo's own menu. */
function together(messages: MessageView[]): ReactionView[] {
  const sums = new Map<string, ReactionView>()
  for (const r of messages.flatMap((m) => m.reactions)) {
    const was = sums.get(r.emoji)
    sums.set(r.emoji, was ? { ...r, count: was.count + r.count, mine: was.mine || r.mine } : r)
  }
  return [...sums.values()].sort((a, b) => b.count - a.count)
}

/** The weakest state counts: "read" only once every photo is. */
function albumTicks(messages: MessageView[]): MessageView['ticks'] {
  const order: MessageView['ticks'][] = [null, 'sent', 'delivered', 'read']
  return order[Math.min(...messages.map((m) => order.indexOf(m.ticks)))]
}

function Tile({
  message: m,
  label,
  more,
  hidden,
  broken,
  flash,
  onOpen,
  onBroken,
  onMenu,
}: {
  message: MessageView
  label: string
  more: number
  /** Photos behind the "+N" of this tile, so a jump to one of them lands here. */
  hidden: MessageView[]
  broken: boolean
  flash: boolean
  onOpen: () => void
  onBroken: () => void
  onMenu: () => void
}) {
  const { handlers } = useGestures(undefined, onMenu)
  return (
    <div className={flash ? 'tile flash' : 'tile'} data-message-id={m.id} {...handlers}>
      <button type="button" className="tile-open" aria-label={label} onClick={onOpen}>
        {broken ? <Icon name="image" size={26} /> : <img src={mediaUrl(m.chat_jid, m.id, 'thumb')} alt="" loading="lazy" onError={onBroken} />}
        {more > 0 && (
          <span className="tile-more" aria-hidden="true">
            +{more}
          </span>
        )}
      </button>
      {m.starred && (
        <span className="tile-star">
          <Icon name="star" size={12} label="Starred" />
        </span>
      )}
      {hidden.map((h) => (
        <span key={h.id} data-message-id={h.id} />
      ))}
    </div>
  )
}

/** Photos sent in one go, as one bubble: up to four tiles, the rest behind "+N". */
export const Album = memo(
  function Album({ messages, showSender, groupAvatar = false, tail, rise = false, flashId, onMenu }: Props) {
    const [open, setOpen] = useState<number | null>(null)
    const [broken, setBroken] = useState<ReadonlySet<string>>(new Set())
    const first = messages[0]
    const last = messages[messages.length - 1]
    const side = first.from_me ? 'me' : 'them'
    const tiles = messages.slice(0, TILES)
    const rest = messages.slice(TILES)
    const mark = (id: string, bad: boolean) =>
      setBroken((was) => {
        const next = new Set(was)
        if (bad) next.add(id)
        else next.delete(id)
        return next
      })
    return (
      <div className={`msg ${side}${groupAvatar ? ' gav' : ''}${tail ? ' tail' : ' run'}${rise ? ' rise' : ''}`}>
        {!(showSender && first.sender_name) && (first.from_me || first.sender_name) && (
          <span className="sr-only">{first.from_me ? 'You' : first.sender_name}</span>
        )}
        <div className={groupAvatar ? 'brow' : undefined}>
          {groupAvatar && (
            <div className="bav">
              {tail && (
                <Avatar
                  name={first.sender_name ?? ''}
                  src={first.sender_jid ? `/api/avatar/${encodeURIComponent(first.sender_jid)}` : undefined}
                />
              )}
            </div>
          )}
          <div className="bubble media">
            {showSender && first.sender_name && (
              <div className="sender" dir="auto">
                {first.sender_name}
              </div>
            )}
            <div className={`album n${tiles.length}`} role="group" aria-label={`${messages.length} photos`}>
              {tiles.map((m, i) => {
                const more = i === TILES - 1 ? rest.length : 0
                return (
                  <Tile
                    key={m.id}
                    message={m}
                    label={`Open photo ${i + 1} of ${messages.length}`}
                    more={more}
                    hidden={more ? rest : []}
                    broken={broken.has(m.id)}
                    flash={m.id === flashId || (more > 0 && rest.some((r) => r.id === flashId))}
                    onOpen={() => setOpen(i)}
                    onBroken={() => mark(m.id, true)}
                    onMenu={() => onMenu(m)}
                  />
                )
              })}
            </div>
            <div className="meta">
              <time dateTime={last.timestamp_iso}>{formatClock(last.timestamp_iso)}</time>
              {last.from_me && <Ticks state={albumTicks(messages)} />}
            </div>
          </div>
        </div>
        <ReactionBar reactions={together(messages)} />
        {open !== null && (
          <Viewer
            photos={messages.map((m) => ({
              key: m.id,
              src: mediaUrl(m.chat_jid, m.id),
              instead: broken.has(m.id) ? (
                <MissingMedia chat={m.chat_jid} id={m.id} media={m.media!} onFound={() => mark(m.id, false)} />
              ) : undefined,
            }))}
            start={open}
            onClose={() => setOpen(null)}
            onMenu={(i) => {
              setOpen(null)
              onMenu(messages[i])
            }}
          />
        )}
      </div>
    )
  },
  (a, b) =>
    a.messages.length === b.messages.length &&
    a.messages.every((m, i) => m === b.messages[i]) &&
    a.showSender === b.showSender &&
    a.groupAvatar === b.groupAvatar &&
    a.tail === b.tail &&
    a.rise === b.rise &&
    a.flashId === b.flashId &&
    a.onMenu === b.onMenu,
)
