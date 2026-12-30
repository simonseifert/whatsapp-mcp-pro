import { describe, expect, it } from 'vitest'
import type { MessageView } from './api-types'
import { toItems } from './chatItems'

const base: MessageView = {
  id: '', chat_jid: 'c', sender_jid: 'a', sender_name: 'Ana', from_me: false, timestamp_iso: '', text: 'x', media: null,
  reply_to: null, forwarded: false, edited: false, deleted: false, system: false, reactions: [], poll: null,
  contact_cards: null, actionable: true, ticks: null,
}
const msg = (id: string, at: Date, extra: Partial<MessageView> = {}): MessageView => ({
  ...base, id, timestamp_iso: at.toISOString(), ...extra,
})
const now = new Date(2026, 10, 22, 12, 0)

const photo = (id: string, minute: number, extra: Partial<MessageView> = {}): MessageView =>
  msg(id, new Date(2026, 10, 22, 9, minute), {
    text: null,
    media: { type: 'image', filename: null, duration_s: null, has_file: true, downloadable: false, size_bytes: null },
    ...extra,
  })
const shape = (messages: MessageView[]) =>
  toItems(messages, true, now).flatMap((i) =>
    i.kind === 'album' ? [i.messages.map((m) => m.id).join('+')] : i.kind === 'message' ? [i.message.id] : [],
  )

describe('albums', () => {
  it('joins photos sent together, with the sender and the tail of the whole run', () => {
    const items = toItems([msg('0', new Date(2026, 10, 22, 9, 0)), photo('1', 1), photo('2', 1), photo('3', 2)], true, now)
    expect(items.at(-1)).toMatchObject({ kind: 'album', showSender: false, tail: true })
    expect(shape([photo('1', 1), photo('2', 1), photo('3', 2)])).toEqual(['1+2+3'])
  })

  it('leaves a single photo, and one with anything of its own, as a message', () => {
    expect(shape([photo('1', 1)])).toEqual(['1'])
    expect(shape([photo('1', 1), photo('2', 1, { text: 'caption' }), photo('3', 1)])).toEqual(['1', '2', '3'])
    expect(shape([photo('1', 1), photo('2', 1, { deleted: true })])).toEqual(['1', '2'])
    expect(shape([photo('1', 1), photo('2', 1, { forwarded: true })])).toEqual(['1', '2'])
  })

  it('splits at another sender, a gap over five minutes, and photos that cannot be loaded', () => {
    expect(shape([photo('1', 1), photo('2', 1), photo('3', 1, { sender_jid: 'b' }), photo('4', 1, { sender_jid: 'b' })])).toEqual(['1+2', '3+4'])
    expect(shape([photo('1', 1), photo('2', 7), photo('3', 8)])).toEqual(['1', '2+3'])
    const lost = photo('2', 1)
    expect(shape([photo('1', 1), { ...lost, media: { ...lost.media!, has_file: false } }])).toEqual(['1', '2'])
  })
})

describe('toItems', () => {
  it('puts the tail on the last of a run, the sender on the first, and separators between days', () => {
    const items = toItems(
      [
        msg('1', new Date(2026, 10, 21, 19, 0)),
        msg('2', new Date(2026, 10, 21, 19, 1)),
        msg('3', new Date(2026, 10, 21, 19, 2), { sender_jid: 'b', sender_name: 'Bo' }),
        msg('4', new Date(2026, 10, 22, 9, 0), { sender_jid: 'b', sender_name: 'Bo' }),
        msg('5', new Date(2026, 10, 22, 9, 1), { from_me: true, sender_jid: 'me1' }),
        msg('6', new Date(2026, 10, 22, 9, 2), { from_me: true, sender_jid: 'me2' }),
      ],
      true,
      now,
    )
    expect(items.map((i) => (i.kind === 'day' ? i.label : i.kind === 'message' ? i.message.id : 'sys'))).toEqual([
      'Yesterday', '1', '2', '3', 'Today', '4', '5', '6',
    ])
    const m = (id: string) => items.find((i) => i.kind === 'message' && i.message.id === id)
    expect(m('1')).toMatchObject({ showSender: true, tail: false })
    expect(m('2')).toMatchObject({ showSender: false, tail: true })
    expect(m('3')).toMatchObject({ showSender: true, tail: true }) // day change ends the run
    expect(m('4')).toMatchObject({ showSender: true, tail: true })
    expect(m('5')).toMatchObject({ showSender: false, tail: false }) // own messages: one run across JID forms
    expect(m('6')).toMatchObject({ showSender: false, tail: true })
  })

  it('shows no sender names in a private chat and keeps system notes out of runs', () => {
    const items = toItems(
      [msg('1', new Date(2026, 10, 22, 9, 0)), msg('2', new Date(2026, 10, 22, 9, 1), { system: true })],
      false,
      now,
    )
    expect(items.find((i) => i.kind === 'message')).toMatchObject({ showSender: false, tail: true })
    expect(items.some((i) => i.kind === 'system')).toBe(true)
  })
})
