import type { MessageView } from './api-types'
import { dayKey, formatDayLabel } from './format'

export type Item =
  | { kind: 'day'; key: string; label: string }
  | { kind: 'system'; key: string; message: MessageView }
  | { kind: 'album'; key: string; messages: MessageView[]; showSender: boolean; tail: boolean }
  | { kind: 'message'; key: string; message: MessageView; showSender: boolean; tail: boolean }

// Our own messages can be filed under either JID form, so for them "same sender" is just "from me".
const sameRun = (a: MessageView, b: MessageView) =>
  !a.system &&
  !b.system &&
  dayKey(a.timestamp_iso) === dayKey(b.timestamp_iso) &&
  (a.from_me ? b.from_me : !b.from_me && a.sender_jid === b.sender_jid)

const ALBUM_GAP_MS = 5 * 60_000

/** A photo with nothing else to show: no caption, quote or note of its own. Only those can be a tile. */
const isTile = (m: MessageView) =>
  m.media?.type === 'image' &&
  (m.media.has_file || m.media.downloadable) &&
  !m.text &&
  !m.reply_to &&
  !m.forwarded &&
  !m.deleted &&
  !m.system

const sameAlbum = (a: MessageView, b: MessageView) =>
  isTile(a) && isTile(b) && sameRun(a, b) && Date.parse(b.timestamp_iso) - Date.parse(a.timestamp_iso) <= ALBUM_GAP_MS

/** Messages (oldest first) to day separators, system notes and bubbles; the tail goes on the last of a run and the
 *  sender name on the first, in groups only. Photos sent in one go become one album. */
export function toItems(messages: MessageView[], inGroup: boolean, now: Date = new Date()): Item[] {
  const items: Item[] = []
  let album: Extract<Item, { kind: 'album' }> | null = null
  messages.forEach((m, i) => {
    const prev = messages[i - 1]
    const next = messages[i + 1]
    if (!prev || dayKey(prev.timestamp_iso) !== dayKey(m.timestamp_iso)) {
      items.push({ kind: 'day', key: `day-${dayKey(m.timestamp_iso)}`, label: formatDayLabel(m.timestamp_iso, now) })
    }
    const key = `${m.chat_jid}/${m.id}`
    if (m.system) {
      items.push({ kind: 'system', key, message: m })
      return
    }
    const tail = !(next && sameRun(m, next))
    if (album && prev && sameAlbum(prev, m)) {
      album.messages.push(m)
      album.tail = tail
      return
    }
    album = null
    const showSender = inGroup && !m.from_me && !(prev && sameRun(prev, m))
    if (next && sameAlbum(m, next)) {
      album = { kind: 'album', key: `album-${key}`, messages: [m], showSender, tail }
      items.push(album)
      return
    }
    items.push({
      kind: 'message',
      key,
      message: m,
      showSender,
      tail,
    })
  })
  return items
}
